package upload

import (
	"context"
	"errors"
	"os"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/guregu/null/v6"

	"ffhub-filestore/internal/api/httpx"
	"ffhub-filestore/internal/api/middleware"
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/platform/cfg"
	fileutils "ffhub-filestore/internal/platform/fileutils"
	"ffhub-filestore/internal/platform/storage"
	"ffhub-filestore/internal/service/filemeta"
	"ffhub-filestore/internal/service/orphan"
)

// InitRoutes 注册内部上传接口；端点级失败文案由 httpx.Wrap 统一追加。
func InitRoutes(internal *gin.RouterGroup) {
	internal.POST("/upload/store", httpx.Wrap("文件上传失败", storeFileHandler))
}

// storeFileReq 有两种模式：带 file_path 时从共享卷读取文件，否则仅凭 sha512 复用已有 blob。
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
	MaxBytes     int64       `json:"max_bytes"` // 复用模式下允许的最大 blob 大小，0 表示不限制
}

func storeFileHandler(c *gin.Context) *errs.Error {
	var req storeFileReq
	if err := httpx.BindJSON(c, &req); err != nil {
		return err
	}
	if !strings.HasPrefix(req.Slug, "/") {
		return errs.BadRequestError().AppendDetails("无效的Slug")
	}

	if authErr := middleware.VerifyHMAC(c, req.Slug, model.TokenTypeUpload); authErr != nil {
		return authErr
	}
	if strings.TrimSpace(req.FilePath) == "" {
		return storeExistingBlob(c, &req)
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

	referenced, sErr := filemeta.CheckSHA512Exists(c.Request.Context(), sha512)
	if sErr != nil {
		return sErr
	}

	// 处于延迟删除宽限期内的 blob 仍在磁盘上：取消删除计划并直接复用，省去一次完整写入。
	reused := orphan.CancelOrphanBlobRemoval(sha512)

	if !referenced && !reused {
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
		Managed:     true,
		SizeBytes:   info.Size(),
	}

	if creationErr := saveFileMeta(c.Request.Context(), meta, req.ShouldUpsert); creationErr != nil {
		return creationErr
	}

	httpx.RespondOK(c)
	return nil
}

// storeExistingBlob 只凭 SHA-512 复用已在存储中的 blob，不读取共享卷文件。
// blob 不存在时返回 400 blob_missing，由调用方上传文件后改走带 file_path 的模式。
func storeExistingBlob(c *gin.Context, req *storeFileReq) *errs.Error {
	if !req.SHA512.Valid || !fileutils.ValidSHA512(req.SHA512.String) {
		return errs.BadRequestError().AppendDetails("无效的SHA512")
	}

	size, ok, statErr := orphan.ReusableBlob(req.SHA512.String)
	if statErr != nil {
		return errs.CreateAndLogInternalError(statErr, "Failed to stat blob", "sha512", req.SHA512.String).
			AppendDetails("文件读取失败")
	}
	if !ok {
		return errs.BlobMissingError().AppendDetails("目标文件不存在，需要上传").Seal()
	}
	if req.MaxBytes > 0 && size > req.MaxBytes {
		// 复用失败，把取回的删除计划放回去，避免 blob 无人清理。
		orphan.ScheduleOrphanBlobRemoval(req.SHA512.String)
		return errs.BlobTooLargeError().AppendDetails("文件大小超出限制").Seal()
	}

	blobPath := storage.FilePath(req.SHA512.String)
	detected, err := fileutils.DetectContentType(blobPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errs.BlobMissingError().AppendDetails("目标文件不存在，需要上传").Seal()
		}
		orphan.ScheduleOrphanBlobRemoval(req.SHA512.String)
		return errs.CreateAndLogInternalError(err, "Failed to detect content type").AppendDetails("内容类型检测失败")
	}
	if !req.ContentType.Valid {
		req.ContentType = null.StringFrom(detected)
	} else if req.ContentType.String != detected {
		// 复用路径没有上传的字节可供调用方嗅探，这里按 blob 实际内容复核声明的类型。
		orphan.ScheduleOrphanBlobRemoval(req.SHA512.String)
		return errs.UnsupportedMediaTypeError().AppendDetails("文件内容与声明的类型不一致").Seal()
	}

	fileName := req.FileName
	if fileName == "" {
		fileName = path.Base(req.Slug)
	}

	meta := &model.FileMetadata{
		Slug:        req.Slug,
		SHA512:      req.SHA512.String,
		Filename:    fileName,
		Description: req.Description,
		ContentType: req.ContentType.String,
		UserID:      req.UserID,
		AppID:       req.AppID,
		Managed:     true,
		SizeBytes:   size,
	}

	if creationErr := saveFileMeta(c.Request.Context(), meta, req.ShouldUpsert); creationErr != nil {
		return creationErr
	}

	httpx.RespondOK(c)
	return nil
}

// saveFileMeta 写入文件元数据，并在失败/换绑时维护 blob 的延迟删除计划。
func saveFileMeta(ctx context.Context, meta *model.FileMetadata, shouldUpsert bool) *errs.Error {
	if shouldUpsert {
		oldSHA512, creationErr := filemeta.UpsertFileMetaBySlug(ctx, meta)
		if creationErr != nil {
			orphan.ScheduleOrphanBlobRemoval(meta.SHA512)
			return creationErr
		}
		orphan.ScheduleOrphanBlobRemoval(oldSHA512)
		return nil
	}

	if creationErr := filemeta.CreateFileMeta(ctx, meta); creationErr != nil {
		orphan.ScheduleOrphanBlobRemoval(meta.SHA512)
		return creationErr
	}
	return nil
}
