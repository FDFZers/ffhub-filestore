package file

import (
	"bytes"
	"encoding/json/v2"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/guregu/null/v6"

	"ffhub-filestore/internal/api/dto"
	"ffhub-filestore/internal/api/httpx"
	"ffhub-filestore/internal/api/middleware"
	"ffhub-filestore/internal/authz"
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/platform/cfg"
	"ffhub-filestore/internal/platform/crypto"
	fileutils "ffhub-filestore/internal/platform/fileutils"
	"ffhub-filestore/internal/platform/storage"
	"ffhub-filestore/internal/service/filemeta"
	"ffhub-filestore/internal/service/orphan"
	"ffhub-filestore/internal/service/studentid"
	"ffhub-filestore/internal/validation"
)

// Optional 区分 JSON 字段「未提供」与「显式 null」：
type Optional[T any] struct {
	Present bool
	Null    bool
	Value   T
}

func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	o.Present = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		o.Null = true
		var zero T
		o.Value = zero
		return nil
	}
	return json.Unmarshal(trimmed, &o.Value)
}

// unifiedUpdateFileReq 是唯一修改端点的请求体；字段权限由令牌类型决定。
type unifiedUpdateFileReq struct {
	NewSlug     Optional[string] `json:"new_slug"`
	Filename    Optional[string] `json:"filename"`
	Description Optional[string] `json:"description"`
	ContentType Optional[string] `json:"content_type"`
	SHA512      Optional[string] `json:"sha512"`
	UserID      Optional[int64]  `json:"user_id"`
	AppID       Optional[int64]  `json:"app_id"`
	Managed     Optional[bool]   `json:"managed"`
	Visibility  Optional[string] `json:"visibility"`
}

// updateFileHandler 是 PATCH /api/v1/files/file/*slug 的统一入口：
//   - HMAC upload：修改 managed 文件；
//   - user token + files.update：管理端修改任意文件；
//   - user/oauth token + file.update：修改自己的 unmanaged 文件。
func updateFileHandler(c *gin.Context) *errs.Error {
	slug := pathSlug(c)
	if err := validation.ValidateSlug(slug); err != nil {
		return errs.BadRequestError().AppendDetails("无效的 Slug")
	}

	raw, isJWT, authErr := requestAuth(c)
	if authErr != nil {
		return authErr
	}

	var req unifiedUpdateFileReq
	if err := httpx.BindJSON(c, &req); err != nil {
		return err
	}

	if !isJWT {
		if err := verifyUploadToken(slug, raw); err != nil {
			return err
		}
		return updateManagedFile(c, slug, &req)
	}

	ctx, authErr := parseJWTContext(c, raw)
	if authErr != nil {
		return authErr
	}

	meta, err := filemeta.GetFileMetaBySlug(c.Request.Context(), slug)
	if err != nil {
		return err
	}

	if ctx.TokenType == studentid.TokenTypeUser && ctx.HasPermission(studentid.PermissionFilesUpdate) {
		return applyAdminUpdate(c, meta, &req)
	}
	if !ctx.HasPermission(studentid.PermissionFileUpdate) {
		return errs.PermissionDeniedError().AppendDetails("权限不足").Seal()
	}
	if hasAdminOnlyUpdateFields(&req) {
		return errs.PermissionDeniedError().
			AppendDetails("普通用户只能修改 filename、description、visibility").Seal()
	}
	if err := authz.AuthorizeFileOwner(ctx, meta); err != nil {
		return err
	}
	return applyUserUpdate(c, meta, &req)
}

// deleteFileHandler 是 DELETE /api/v1/files/file/*slug 的统一入口：
//   - HMAC upload：删除 managed 文件；
//   - user token + files.update：管理端删除任意文件；
//   - user/oauth token + file.delete：删除自己的 unmanaged 文件。
func deleteFileHandler(c *gin.Context) *errs.Error {
	slug := pathSlug(c)
	if err := validation.ValidateSlug(slug); err != nil {
		return errs.BadRequestError().AppendDetails("无效的 Slug")
	}

	raw, isJWT, authErr := requestAuth(c)
	if authErr != nil {
		return authErr
	}

	if !isJWT {
		if err := verifyUploadToken(slug, raw); err != nil {
			return err
		}
		meta, err := filemeta.GetFileMetaBySlug(c.Request.Context(), slug)
		if err != nil {
			return err
		}
		if !meta.Managed {
			return errs.ForbiddenError().AppendDetails("用户文件请使用用户令牌删除").Seal()
		}
		return deleteFileMeta(c, meta)
	}

	ctx, authErr := parseJWTContext(c, raw)
	if authErr != nil {
		return authErr
	}

	meta, err := filemeta.GetFileMetaBySlug(c.Request.Context(), slug)
	if err != nil {
		return err
	}

	// 管理端没有单独的 files.delete 权限，删除视为修改能力的一部分。
	if ctx.TokenType == studentid.TokenTypeUser && ctx.HasPermission(studentid.PermissionFilesUpdate) {
		return deleteFileMeta(c, meta)
	}
	if !ctx.HasPermission(studentid.PermissionFileDelete) {
		return errs.PermissionDeniedError().AppendDetails("权限不足").Seal()
	}
	if err := authz.AuthorizeFileOwner(ctx, meta); err != nil {
		return err
	}
	return deleteFileMeta(c, meta)
}

func updateManagedFile(c *gin.Context, slug string, req *unifiedUpdateFileReq) *errs.Error {
	if req.Managed.Present || req.Visibility.Present {
		return errs.BadRequestError().AppendDetails("managed 文件不支持 managed/visibility 字段")
	}

	meta, err := filemeta.GetFileMetaBySlug(c.Request.Context(), slug)
	if err != nil {
		return err
	}
	if !meta.Managed {
		return errs.ForbiddenError().AppendDetails("用户文件请使用用户令牌修改").Seal()
	}
	return applyManagedUpdate(c, meta, req)
}

func applyManagedUpdate(c *gin.Context, meta *model.FileMetadata, req *unifiedUpdateFileReq) *errs.Error {
	oldSHA512 := meta.SHA512
	restoreOrphanRemoval := func() {}
	committed := false
	defer func() {
		if !committed {
			restoreOrphanRemoval()
		}
	}()

	if req.NewSlug.Present {
		if req.NewSlug.Null || validation.ValidateSlug(req.NewSlug.Value) != nil {
			return errs.BadRequestError().AppendDetails("无效的新 Slug")
		}
		meta.Slug = req.NewSlug.Value
	}
	if req.Filename.Present {
		if req.Filename.Null {
			return errs.BadRequestError().AppendDetails("无效的文件名")
		}
		meta.Filename = req.Filename.Value
	}
	if req.Description.Present {
		if req.Description.Null {
			return errs.BadRequestError().AppendDetails("无效的文件描述")
		}
		meta.Description = req.Description.Value
	}
	if req.ContentType.Present {
		if req.ContentType.Null {
			return errs.BadRequestError().AppendDetails("无效的内容类型")
		}
		if _, _, parseErr := mime.ParseMediaType(req.ContentType.Value); parseErr != nil {
			return errs.BadRequestError().AppendDetails("无效的内容类型")
		}
		meta.ContentType = req.ContentType.Value
	}
	if req.UserID.Present {
		if req.UserID.Null {
			meta.UserID = null.Int64{}
		} else {
			meta.UserID = null.IntFrom(req.UserID.Value)
		}
	}
	if req.AppID.Present {
		if req.AppID.Null {
			meta.AppID = null.Int64{}
		} else {
			meta.AppID = null.IntFrom(req.AppID.Value)
		}
	}

	restoreSHA, shaErr := prepareSHAUpdate(meta, req.SHA512)
	if shaErr != nil {
		return shaErr
	}
	restoreOrphanRemoval = restoreSHA

	if err := filemeta.UpdateFileMeta(c.Request.Context(), meta); err != nil {
		return err
	}
	committed = true

	if oldSHA512 != meta.SHA512 {
		orphan.ScheduleOrphanBlobRemoval(oldSHA512)
	}

	c.JSON(http.StatusOK, dto.AdminFileJSON(meta))
	return nil
}

func applyAdminUpdate(c *gin.Context, meta *model.FileMetadata, req *unifiedUpdateFileReq) *errs.Error {
	oldSHA512 := meta.SHA512
	restoreOrphanRemoval := func() {}
	committed := false
	defer func() {
		if !committed {
			restoreOrphanRemoval()
		}
	}()

	if req.NewSlug.Present {
		if req.NewSlug.Null || validation.ValidateSlug(req.NewSlug.Value) != nil {
			return errs.BadRequestError().AppendDetails("无效的新 Slug")
		}
		meta.Slug = req.NewSlug.Value
	}
	if req.Filename.Present {
		if req.Filename.Null {
			return errs.BadRequestError().AppendDetails("无效的文件名")
		}
		filename := validation.SanitizeFilename(req.Filename.Value)
		if err := validation.ValidateFilename(filename); err != nil {
			return errs.BadRequestError().AppendDetails("无效的文件名")
		}
		meta.Filename = filename
	}
	if req.Description.Present {
		if req.Description.Null {
			return errs.BadRequestError().AppendDetails("无效的文件描述")
		}
		if err := validation.ValidateDescription(req.Description.Value); err != nil {
			return errs.BadRequestError().AppendDetails("无效的文件描述")
		}
		meta.Description = req.Description.Value
	}
	if req.ContentType.Present {
		if req.ContentType.Null || validation.ValidateContentType(req.ContentType.Value) != nil {
			return errs.BadRequestError().AppendDetails("无效的内容类型")
		}
		meta.ContentType = req.ContentType.Value
	}
	if req.UserID.Present {
		if req.UserID.Null {
			meta.UserID = null.Int64{}
		} else {
			meta.UserID = null.IntFrom(req.UserID.Value)
		}
	}
	if req.AppID.Present {
		if req.AppID.Null {
			meta.AppID = null.Int64{}
		} else {
			meta.AppID = null.IntFrom(req.AppID.Value)
		}
	}
	if req.Managed.Present {
		if req.Managed.Null {
			return errs.BadRequestError().AppendDetails("无效的 managed")
		}
		meta.Managed = req.Managed.Value
	}
	if req.Visibility.Present {
		if req.Visibility.Null {
			meta.Visibility = ""
		} else {
			visibility, visErr := validation.ParseVisibility(req.Visibility.Value)
			if visErr != nil || visibility == "" {
				return errs.BadRequestError().AppendDetails("无效的可见性")
			}
			meta.Visibility = visibility
		}
	}

	restoreSHA, shaErr := prepareSHAUpdate(meta, req.SHA512)
	if shaErr != nil {
		return shaErr
	}
	restoreOrphanRemoval = restoreSHA

	if meta.Managed {
		if req.Visibility.Present && !req.Visibility.Null {
			return errs.BadRequestError().AppendDetails("managed 文件不能设置可见性")
		}
		meta.Visibility = ""
	} else {
		if !meta.Visibility.IsValid() {
			return errs.BadRequestError().AppendDetails("unmanaged 文件必须设置 public/private 可见性")
		}
		if !meta.UserID.Valid || meta.UserID.Int64 <= 0 {
			return errs.BadRequestError().AppendDetails("unmanaged 文件必须有所有者")
		}
	}

	if err := filemeta.UpdateFileMeta(c.Request.Context(), meta); err != nil {
		return err
	}
	committed = true

	if oldSHA512 != meta.SHA512 {
		orphan.ScheduleOrphanBlobRemoval(oldSHA512)
	}

	c.JSON(http.StatusOK, dto.AdminFileJSON(meta))
	return nil
}

func applyUserUpdate(c *gin.Context, meta *model.FileMetadata, req *unifiedUpdateFileReq) *errs.Error {
	if req.Filename.Present {
		if req.Filename.Null {
			return errs.BadRequestError().AppendDetails("无效的文件名")
		}
		filename := validation.SanitizeFilename(req.Filename.Value)
		if err := validation.ValidateFilename(filename); err != nil {
			return errs.BadRequestError().AppendDetails("无效的文件名")
		}
		meta.Filename = filename
	}
	if req.Description.Present {
		if req.Description.Null {
			return errs.BadRequestError().AppendDetails("无效的文件描述")
		}
		if err := validation.ValidateDescription(req.Description.Value); err != nil {
			return errs.BadRequestError().AppendDetails("无效的文件描述")
		}
		meta.Description = req.Description.Value
	}
	if req.Visibility.Present {
		if req.Visibility.Null {
			return errs.BadRequestError().AppendDetails("无效的可见性")
		}
		visibility, visErr := validation.ParseVisibility(req.Visibility.Value)
		if visErr != nil || visibility == "" {
			return errs.BadRequestError().AppendDetails("无效的可见性")
		}
		meta.Visibility = visibility
	}

	if err := filemeta.UpdateFileMeta(c.Request.Context(), meta); err != nil {
		return err
	}

	c.JSON(http.StatusOK, dto.UserFileJSON(meta))
	return nil
}

func deleteFileMeta(c *gin.Context, meta *model.FileMetadata) *errs.Error {
	if err := filemeta.DeleteFileMeta(c.Request.Context(), meta.ID); err != nil {
		return err
	}
	orphan.ScheduleOrphanBlobRemoval(meta.SHA512)
	httpx.RespondOK(c)
	return nil
}

// prepareSHAUpdate 处理 sha512 字段，并在失败时恢复被取消的延迟删除计划。
func prepareSHAUpdate(meta *model.FileMetadata, sha Optional[string]) (func(), *errs.Error) {
	if !sha.Present {
		if meta.SizeBytes == 0 && fileutils.ValidSHA512(meta.SHA512) {
			if info, statErr := os.Stat(storage.FilePath(meta.SHA512)); statErr == nil {
				meta.SizeBytes = info.Size()
			}
		}
		return func() {}, nil
	}

	if sha.Null || !fileutils.ValidSHA512(sha.Value) {
		return func() {}, errs.BadRequestError().AppendDetails("无效的 SHA512")
	}

	restore := func() {}
	if orphan.CancelOrphanBlobRemoval(sha.Value) {
		restore = func() {
			orphan.ScheduleOrphanBlobRemoval(sha.Value)
		}
	}

	exists, statErr := fileutils.BlobExists(sha.Value)
	if statErr != nil {
		restore()
		return func() {}, errs.CreateAndLogInternalError(statErr, "Failed to stat blob", "sha512", sha.Value).
			AppendDetails("文件读取失败")
	}
	if !exists {
		restore()
		return func() {}, errs.NotFoundError().AppendDetails("目标文件不存在")
	}

	info, statErr := os.Stat(storage.FilePath(sha.Value))
	if statErr != nil {
		restore()
		return func() {}, errs.CreateAndLogInternalError(statErr, "Failed to stat blob", "sha512", sha.Value).
			AppendDetails("文件读取失败")
	}

	meta.SHA512 = sha.Value
	meta.SizeBytes = info.Size()
	return restore, nil
}

func hasAdminOnlyUpdateFields(req *unifiedUpdateFileReq) bool {
	return req.NewSlug.Present ||
		req.ContentType.Present ||
		req.SHA512.Present ||
		req.UserID.Present ||
		req.AppID.Present ||
		req.Managed.Present
}

// requestAuth 从 ?token 或 Authorization 中取出令牌；?token 固定按 HMAC 处理。
func requestAuth(c *gin.Context) (raw string, isJWT bool, err *errs.Error) {
	if token := strings.TrimSpace(c.Query("token")); token != "" {
		return token, false, nil
	}
	raw, ok := middleware.BearerToken(c)
	if !ok || strings.TrimSpace(raw) == "" {
		return "", false, errs.InvalidTokenError().AppendDetails("未提供令牌", "鉴权失败").Seal()
	}
	return raw, looksLikeJWT(raw), nil
}

func parseJWTContext(c *gin.Context, raw string) (*studentid.UserContext, *errs.Error) {
	token, err := studentid.VerifyToken(c.Request.Context(), raw)
	if err != nil {
		return nil, err
	}
	return studentid.GetContext(c.Request.Context(), token)
}

func verifyUploadToken(slug, token string) *errs.Error {
	if !crypto.VerifySlugToken(cfg.C.HMACSecret, slug, model.TokenTypeUpload, token, time.Now(), cfg.C.HMACWindow) {
		return errs.InvalidTokenError().AppendDetails("令牌无效或已过期", "鉴权失败").Seal()
	}
	return nil
}
