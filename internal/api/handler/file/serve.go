package file

import (
	"errors"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/platform/storage"
	"ffhub-filestore/internal/service/filemeta"
	"ffhub-filestore/internal/validation"
)

type serveOptions struct {
	// managedHMAC 为 true 时沿用既有 managed 行为：默认 inline，不额外加安全头。
	managedHMAC bool
	// forceAttachment 为 true 时始终 attachment（管理端）。
	forceAttachment bool
}

func serveBlob(c *gin.Context, meta *model.FileMetadata, options serveOptions) *errs.Error {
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
	if options.forceAttachment {
		disposition = "attachment"
	}
	if download := c.Query("download"); download == "1" || download == "true" {
		disposition = "attachment"
	}
	if !options.managedHMAC && !options.forceAttachment && !validation.IsSafeInlineMIMEType(meta.ContentType) {
		disposition = "attachment"
	}

	c.Header("Content-Type", meta.ContentType)
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": meta.Filename}))
	if !options.managedHMAC {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
		c.Header("Cache-Control", "private, max-age=0")
	}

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
