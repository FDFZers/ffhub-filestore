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

	"github.com/gin-gonic/gin"
)

func pathSlug(c *gin.Context) string {
	return c.Param("slug")
}

func InitPublicRoutes(api *gin.RouterGroup) {
	authed := api.Group("", middleware.RequireHMAC(pathSlug, model.TokenTypeDownload))

	authed.GET("/file/*slug", func(c *gin.Context) {
		serveFile(c, c.Param("slug"))
	})
	authed.GET("/info/*slug", func(c *gin.Context) {
		fileInfo(c, c.Param("slug"))
	})
}

func InitInternalRoutes(internal *gin.RouterGroup) {
	authed := internal.Group("", middleware.RequireHMAC(pathSlug, model.TokenTypeUpload))

	authed.DELETE("/file/*slug", deleteFileHandler)
	authed.PATCH("/info/*slug", updateFileMetaHandler)
	authed.POST("/ban/*slug", banFileHandler)
	authed.DELETE("/ban/*slug", unbanFileHandler)
}

type fileInfoResponse struct {
	*model.FileMetadata
	Ban *model.FileBan `json:"ban"`
}

func fileInfo(c *gin.Context, slug string) {
	meta, err := filemeta.GetFileMetaBySlug(c.Request.Context(), slug)
	if err != nil {
		err.AppendDetails("文件访问失败").Respond(c)
		return
	}

	ban, banErr := fileban.GetActiveBan(c.Request.Context(), meta.ID)
	if banErr != nil {
		banErr.AppendDetails("文件访问失败").Respond(c)
		return
	}

	exists, statErr := fileutils.BlobExists(meta.SHA512)
	if statErr != nil {
		errs.CreateAndLogInternalError(statErr, "Failed to stat blob", "sha512", meta.SHA512).
			AppendDetails("文件读取失败", "文件访问失败").Respond(c)
		return
	}
	if !exists {
		removeMissingFileMeta(c, meta)
		errs.NotFoundError().AppendDetails("文件不存在", "文件访问失败").Respond(c)
		return
	}

	c.JSON(http.StatusOK, fileInfoResponse{FileMetadata: meta, Ban: ban})
}

func serveFile(c *gin.Context, slug string) {
	meta, err := filemeta.GetFileMetaBySlug(c.Request.Context(), slug)
	if err != nil {
		err.AppendDetails("文件访问失败").Respond(c)
		return
	}

	ban, banErr := fileban.GetActiveBan(c.Request.Context(), meta.ID)
	if banErr != nil {
		banErr.AppendDetails("文件访问失败").Respond(c)
		return
	}
	if ban != nil {
		details := []string{"文件已被封禁"}
		if ban.Comment != "" {
			details = append(details, ban.Comment)
		}
		details = append(details, "文件访问失败")
		errs.ForbiddenError().AppendDetails(details...).Respond(c)
		return
	}

	f, openErr := os.Open(storage.FilePath(meta.SHA512))
	if openErr != nil {
		if errors.Is(openErr, fs.ErrNotExist) {
			removeMissingFileMeta(c, meta)
			errs.NotFoundError().AppendDetails("文件不存在", "文件访问失败").Respond(c)
			return
		}
		errs.CreateAndLogInternalError(openErr, "Failed to open blob", "sha512", meta.SHA512).
			AppendDetails("文件读取失败", "文件访问失败").Respond(c)
		return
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
