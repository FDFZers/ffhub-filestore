package upload

import (
	"errors"
	"ffhub-filestore/internal/cfg"
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/middleware"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/service/filemeta"
	"ffhub-filestore/internal/service/storage"
	fileutils "ffhub-filestore/internal/util/file"
	"ffhub-filestore/internal/util/handling"
	"os"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/guregu/null/v6"
)

// InitRoutes 注册内部上传接口；端点级失败文案由 handling.Wrap 统一追加。
func InitRoutes(internal *gin.RouterGroup) {
	internal.POST("/upload/store", handling.Wrap("文件上传失败", storeFileHandler))
}

type storeFileReq struct {
	Slug         string      `json:"slug"`
	FilePath     string      `json:"file_path"`
	FileName     string      `json:"file_name"`
	Description  string      `json:"description"`
	ContentType  null.String `json:"content_type"`
	SHA512       null.String `json:"sha512"`
	ShouldUpsert bool        `json:"should_upsert"`
	ShouldCopy   bool        `json:"should_copy"`
	UserID       null.Int64  `json:"user_id"`
	AppID        null.Int64  `json:"app_id"`
}

func storeFileHandler(c *gin.Context) *errs.Error {
	var req storeFileReq
	if err := handling.BindJSON(c, &req); err != nil {
		return err
	}
	if !strings.HasPrefix(req.Slug, "/") {
		return errs.BadRequestError().AppendDetails("无效的Slug")
	}

	if authErr := middleware.VerifyHMAC(c, req.Slug, model.TokenTypeUpload); authErr != nil {
		return authErr
	}
	if strings.TrimSpace(req.FilePath) == "" {
		return errs.BadRequestError().AppendDetails("无效的文件路径")
	}
	if req.SHA512.Valid && !fileutils.ValidSHA512(req.SHA512.String) {
		return errs.BadRequestError().AppendDetails("无效的SHA512")
	}

	// 只允许读取 UploadDir
	src, err := fileutils.ResolveUploadPath(cfg.C.UploadDir, req.FilePath)
	if err != nil {
		return errs.BadRequestError().AppendDetails("无效的文件路径")
	}

	info, statErr := os.Stat(src)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return errs.NotFoundError().AppendDetails("无法找到文件")
		}
		return errs.CreateAndLogInternalError(statErr, "Failed to stat source file").
			AppendDetails("文件读取失败")
	}
	if !info.Mode().IsRegular() {
		return errs.BadRequestError().AppendDetails("无效的文件路径")
	}

	var sha512 string
	if !req.SHA512.Valid {
		sha512, err = fileutils.ComputeSHA512(src)
		if err != nil {
			return errs.CreateAndLogInternalError(err, "Failed to compute SHA512").AppendDetails("SHA512 计算失败")
		}
	} else {
		sha512 = req.SHA512.String
	}

	if !req.ContentType.Valid {
		contentType, err := fileutils.DetectContentType(src)
		if err != nil {
			return errs.CreateAndLogInternalError(err, "Failed to detect content type").AppendDetails("内容类型检测失败")
		}
		req.ContentType = null.StringFrom(contentType)
	}

	fileName := req.FileName
	if fileName == "" {
		fileName = path.Base(src)
	}

	exists, sErr := filemeta.CheckSHA512Exists(c.Request.Context(), sha512)
	if sErr != nil {
		return sErr
	}

	if !exists {
		dst := storage.FilePath(sha512)
		if err := os.MkdirAll(path.Dir(dst), 0o755); err != nil {
			return errs.CreateAndLogInternalError(err, "Failed to create directory").AppendDetails("目录创建失败")
		}
		if req.ShouldCopy {
			if err := fileutils.CopyFile(src, dst); err != nil {
				return errs.CreateAndLogInternalError(err, "Failed to copy file").AppendDetails("文件复制失败")
			}
		} else {
			if err := fileutils.MoveFile(src, dst); err != nil {
				return errs.CreateAndLogInternalError(err, "Failed to move file").AppendDetails("文件移动失败")
			}
		}
	}

	meta := &model.FileMetadata{
		Slug:        req.Slug,
		SHA512:      sha512,
		Filename:    fileName,
		Description: req.Description,
		ContentType: req.ContentType.String,
		UserID:      req.UserID,
		AppID:       req.AppID,
	}

	if req.ShouldUpsert {
		oldSHA512, creationErr := filemeta.UpsertFileMetaBySlug(c.Request.Context(), meta)
		if creationErr != nil {
			fileutils.RemoveOrphanBlob(sha512)
			return creationErr
		}
		fileutils.RemoveOrphanBlob(oldSHA512)
	} else {
		if creationErr := filemeta.CreateFileMeta(c.Request.Context(), meta); creationErr != nil {
			fileutils.RemoveOrphanBlob(sha512)
			return creationErr
		}
	}

	handling.RespondOK(c)
	return nil
}
