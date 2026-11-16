package file

import (
	"errors"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/middleware"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/service/fileban"
	"ffhub-filestore/internal/service/filemeta"
	"ffhub-filestore/internal/service/storage"
	fileutils "ffhub-filestore/internal/util/file"
	"ffhub-filestore/internal/util/handling"

	"github.com/gin-gonic/gin"
)

func pathSlug(c *gin.Context) string {
	return c.Param("slug")
}

func InitPublicRoutes(api *gin.RouterGroup) {
	authed := api.Group("", middleware.RequireHMAC(pathSlug, model.TokenTypeDownload))

	authed.GET("/file/*slug", handling.Wrap("文件访问失败", serveFile))
	authed.GET("/info/*slug", handling.Wrap("文件访问失败", fileInfo))
}

func InitInternalRoutes(internal *gin.RouterGroup) {
	authed := internal.Group("", middleware.RequireHMAC(pathSlug, model.TokenTypeUpload))

	authed.DELETE("/file/*slug", handling.Wrap("文件删除失败", deleteFileHandler))
	authed.PATCH("/info/*slug", handling.Wrap("文件数据修改失败", updateFileMetaHandler))
	authed.POST("/ban/*slug", handling.Wrap("文件封禁失败", banFileHandler))
	authed.DELETE("/ban/*slug", handling.Wrap("文件解封失败", unbanFileHandler))
}

type fileInfoResponse struct {
	*model.FileMetadata
	Ban *model.FileBan `json:"ban"`
}

func fileInfo(c *gin.Context) *errs.Error {
	meta, err := filemeta.GetFileMetaBySlug(c.Request.Context(), pathSlug(c))
	if err != nil {
		return err
	}

	ban, banErr := fileban.GetActiveBan(c.Request.Context(), meta.ID)
	if banErr != nil {
		return banErr
	}

	exists, statErr := fileutils.BlobExists(meta.SHA512)
	if statErr != nil {
		return errs.CreateAndLogInternalError(statErr, "Failed to stat blob", "sha512", meta.SHA512).
			AppendDetails("文件读取失败")
	}
	if !exists {
		removeMissingFileMeta(c, meta)
		return errs.NotFoundError().AppendDetails("文件不存在")
	}

	c.JSON(http.StatusOK, fileInfoResponse{FileMetadata: meta, Ban: ban})
	return nil
}

func serveFile(c *gin.Context) *errs.Error {
	slug := pathSlug(c)
	meta, err := filemeta.GetFileMetaBySlug(c.Request.Context(), slug)
	if err != nil {
		return err
	}

	ban, banErr := fileban.GetActiveBan(c.Request.Context(), meta.ID)
	if banErr != nil {
		return banErr
	}
	if ban != nil {
		details := []string{"文件已被封禁"}
		if ban.Comment != "" {
			details = append(details, ban.Comment)
		}
		return errs.ForbiddenError().AppendDetails(details...).Seal()
	}

	f, openErr := os.Open(storage.FilePath(meta.SHA512))
	if openErr != nil {
		if errors.Is(openErr, fs.ErrNotExist) {
			removeMissingFileMeta(c, meta)
			return errs.NotFoundError().AppendDetails("文件不存在")
		}
		return errs.CreateAndLogInternalError(openErr, "Failed to open blob", "sha512", meta.SHA512).
			AppendDetails("文件读取失败")
	}
	defer func(f *os.File) {
		if err := f.Close(); err != nil {
			slog.Warn("Failed to close file", "error", err)
		}
	}(f)

	disposition := "inline"
	if download := c.Query("download"); download == "1" || download == "true" {
		disposition = "attachment"
	}

	c.Header("Content-Type", meta.ContentType)
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": meta.Filename}))

	http.ServeContent(c.Writer, c.Request, meta.Filename, meta.UpdatedAt, f)
	return nil
}

func removeMissingFileMeta(c *gin.Context, meta *model.FileMetadata) {
	if err := filemeta.DeleteFileMeta(c.Request.Context(), meta.ID); err != nil {
		slog.Warn("Failed to delete file meta with missing blob",
			"id", meta.ID, "slug", meta.Slug, "sha512", meta.SHA512, "error", err.Info)
		return
	}
	slog.Warn("Deleted file meta with missing blob",
		"id", meta.ID, "slug", meta.Slug, "sha512", meta.SHA512)
}
