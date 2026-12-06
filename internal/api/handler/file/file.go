package file

import (
	"strings"

	"github.com/gin-gonic/gin"

	"ffhub-filestore/internal/api/httpx"
	"ffhub-filestore/internal/api/middleware"
	"ffhub-filestore/internal/authz"
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	fileutils "ffhub-filestore/internal/platform/fileutils"
	"ffhub-filestore/internal/service/filemeta"
	"ffhub-filestore/internal/service/studentid"
)

func pathSlug(c *gin.Context) string {
	return c.Param("slug")
}

// InitPublicRoutes 注册统一的文件读取、修改、删除接口。
func InitPublicRoutes(api *gin.RouterGroup) {
	api.GET("/file/*slug", httpx.Wrap("文件访问失败", func(c *gin.Context) *errs.Error {
		return dispatchFile(c, false)
	}))
	api.GET("/info/*slug", httpx.Wrap("文件信息获取失败", func(c *gin.Context) *errs.Error {
		return dispatchFile(c, true)
	}))
	api.PATCH("/files/file/*slug", httpx.Wrap("文件数据修改失败", updateFileHandler))
	api.DELETE("/files/file/*slug", httpx.Wrap("文件删除失败", deleteFileHandler))
}

// InitUserRoutes 注册用户/OAuth 的文件管理接口。
func InitUserRoutes(api *gin.RouterGroup) {
	group := api.Group("/files", middleware.ParseStudentIDToken(), middleware.RequireStudentIDToken())

	group.POST("", middleware.RequirePermission(studentid.PermissionFileUpload), httpx.Wrap("文件上传失败", uploadUserFileHandler))
	group.GET("", middleware.RequirePermission(studentid.PermissionFileRead), httpx.Wrap("文件列表获取失败", listUserFilesHandler))
	group.GET("/storage", middleware.RequirePermission(studentid.PermissionFileRead), httpx.Wrap("文件占用获取失败", userStorageHandler))
	group.GET("/search/info", middleware.RequireAnyPermission(
		studentid.PermissionFileRead,
		studentid.PermissionFilesReadAllowed,
		studentid.PermissionFilesRead,
	), httpx.Wrap("文件搜索信息获取失败", fileSearchInfoHandler))
	group.POST("/search/query", middleware.RequireAnyPermission(
		studentid.PermissionFileRead,
		studentid.PermissionFilesReadAllowed,
		studentid.PermissionFilesRead,
	), httpx.Wrap("文件搜索失败", fileSearchQueryHandler))
}

// InitAdminRoutes 注册仅 user token 可访问的管理端接口。
func InitAdminRoutes(internal *gin.RouterGroup) {
	group := internal.Group("", middleware.ParseStudentIDToken(), middleware.RequireStudentIDToken(), middleware.RequireUserToken())
	group.GET("/files", middleware.RequirePermission(studentid.PermissionFilesList), httpx.Wrap("文件列表获取失败", adminListFilesHandler))
}

// InitInternalRoutes 注册既有的 HMAC 管理接口。
func InitInternalRoutes(internal *gin.RouterGroup) {
	authed := internal.Group("", middleware.RequireHMAC(pathSlug, model.TokenTypeUpload))

	authed.POST("/ban/*slug", httpx.Wrap("文件封禁失败", banFileHandler))
	authed.DELETE("/ban/*slug", httpx.Wrap("文件解封失败", unbanFileHandler))
}

// dispatchFile 根据 token 分派 HMAC managed 或 JWT 访问。
func dispatchFile(c *gin.Context, wantInfo bool) *errs.Error {
	slug := pathSlug(c)
	if !strings.HasPrefix(slug, "/") {
		return errs.BadRequestError().AppendDetails("无效的 Slug")
	}

	if token := strings.TrimSpace(c.Query("token")); token != "" {
		return serveManagedFile(c, slug, token, wantInfo)
	}

	raw, ok := middleware.BearerToken(c)
	if !ok || strings.TrimSpace(raw) == "" {
		return errs.InvalidTokenError().AppendDetails("未提供令牌", "鉴权失败").Seal()
	}
	if looksLikeJWT(raw) {
		return serveUserFile(c, slug, raw, wantInfo)
	}
	return serveManagedFile(c, slug, raw, wantInfo)
}

// serveManagedFile 处理 app-managed 文件的 HMAC 访问。
func serveManagedFile(c *gin.Context, slug, token string, wantInfo bool) *errs.Error {
	if err := verifyDownloadToken(slug, token); err != nil {
		return err
	}

	meta, err := filemeta.GetFileMetaBySlug(c.Request.Context(), slug)
	if err != nil {
		return err
	}
	if !meta.Managed {
		return errs.ForbiddenError().AppendDetails("用户文件请使用用户令牌访问").Seal()
	}

	ban, banErr := getActiveBan(c, meta.ID)
	if banErr != nil {
		return banErr
	}
	if wantInfo {
		if err := ensureBlobExists(c, meta); err != nil {
			return err
		}
		respondFileInfo(c, meta, ban, true)
		return nil
	}
	if ban != nil {
		return bannedError(ban)
	}
	return serveBlob(c, meta, serveOptions{managedHMAC: true})
}

// serveUserFile 处理 user/OAuth JWT 对 unmanaged 文件的访问。
func serveUserFile(c *gin.Context, slug, raw string, wantInfo bool) *errs.Error {
	token, err := studentid.VerifyToken(c.Request.Context(), raw)
	if err != nil {
		return err
	}
	ctx, err := studentid.GetContext(c.Request.Context(), token)
	if err != nil {
		return err
	}

	meta, metaErr := filemeta.GetFileMetaBySlug(c.Request.Context(), slug)
	if metaErr != nil {
		return metaErr
	}
	full, authErr := authz.AuthorizeFileRead(ctx, meta)
	if authErr != nil {
		return authErr
	}

	ban, banErr := getActiveBan(c, meta.ID)
	if banErr != nil {
		return banErr
	}
	if wantInfo {
		if err := ensureBlobExists(c, meta); err != nil {
			return err
		}
		respondFileInfo(c, meta, ban, full)
		return nil
	}
	if ban != nil {
		return bannedError(ban)
	}
	return serveBlob(c, meta, serveOptions{forceAttachment: full})
}

func ensureBlobExists(c *gin.Context, meta *model.FileMetadata) *errs.Error {
	exists, statErr := fileutils.BlobExists(meta.SHA512)
	if statErr != nil {
		return errs.CreateAndLogInternalError(statErr, "Failed to stat blob", "sha512", meta.SHA512).
			AppendDetails("文件读取失败")
	}
	if !exists {
		removeMissingFileMeta(c, meta)
		return errs.NotFoundError().AppendDetails("文件不存在")
	}
	return nil
}
