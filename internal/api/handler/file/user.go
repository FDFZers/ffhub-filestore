package file

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	sq "github.com/Masterminds/squirrel"
	"github.com/gin-gonic/gin"
	"github.com/guregu/null/v6"

	"ffhub-filestore/internal/api/dto"
	"ffhub-filestore/internal/api/httpx"
	"ffhub-filestore/internal/api/middleware"
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/platform/cfg"
	fileutils "ffhub-filestore/internal/platform/fileutils"
	"ffhub-filestore/internal/platform/storage"
	"ffhub-filestore/internal/service/filemeta"
	"ffhub-filestore/internal/service/orphan"
	"ffhub-filestore/internal/service/search"
	"ffhub-filestore/internal/service/studentid"
	"ffhub-filestore/internal/validation"
)

const (
	defaultPageLimit = int64(20)
	maxPageLimit     = int64(500)
	maxFormFieldSize = int64(4096)
	maxParts         = 32
	maxUploadBody    = int64(1<<63 - 1)
)

var fileSearchBaseConfig = search.SearchConfig{
	Table: "file_metas",
	Item:  "文件",
	Fields: []search.Field{
		{ID: "filename", Column: "filename"},
		{ID: "description", Column: "description"},
		{ID: "slug", Column: "slug"},
		{ID: "content_type", Column: "content_type"},
	},
	MatchMethods: []search.MatchMethod{
		search.MatchMethodContains,
		search.MatchMethodExact,
		search.MatchMethodPrefix,
		search.MatchMethodSuffix,
		search.MatchMethodFuzzy,
	},
	SortableFields: []search.Field{
		{ID: "created_at", Column: "created_at"},
		{ID: "updated_at", Column: "updated_at"},
		{ID: "filename", Column: "filename"},
		{ID: "size_bytes", Column: "size_bytes", Numeric: true},
	},
	Columns: []string{
		"id", "slug", "filename", "description", "content_type",
		"size_bytes", "visibility", "user_id", "created_at", "updated_at",
	},
	DefaultSortColumn: "id DESC",
}

func currentUserContext(c *gin.Context) *studentid.UserContext {
	return middleware.GetStudentIDContext(c)
}

// ---------------------------------------------------------------------------
// 上传
// ---------------------------------------------------------------------------

func uploadUserFileHandler(c *gin.Context) *errs.Error {
	ctx := currentUserContext(c)
	if ctx == nil {
		return errs.InvalidTokenError().AppendDetails("未提供令牌").Seal()
	}
	if err := storage.EnsureUploadDir(); err != nil {
		return errs.CreateAndLogInternalError(err, "Failed to create upload directory").AppendDetails("上传目录创建失败")
	}

	// 用户文件不设单文件大小上限；解除默认 1 MiB body limit，改为流式落盘。
	httpx.InstallBodyLimitReader(c, maxUploadBody)

	reader, err := c.Request.MultipartReader()
	if err != nil {
		return errs.BadRequestError().AppendDetails("请求解析失败")
	}

	var (
		tempPath    string
		partName    string
		filename    string
		description string
		visibility  string
		sha512Hex   string
		sizeBytes   int64
		hasFile     bool
	)

	cleanup := func() {
		if tempPath != "" {
			if err := os.Remove(tempPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				slog.Warn("Failed to remove upload temp file", "error", err)
			}
		}
	}
	defer cleanup()

	for partIndex := 0; ; partIndex++ {
		part, partErr := reader.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			return errs.BadRequestError().AppendDetails("请求解析失败")
		}
		if partIndex >= maxParts {
			_ = part.Close()
			return errs.BadRequestError().AppendDetails("表单字段过多")
		}

		name := part.FormName()
		switch name {
		case "file":
			if hasFile {
				_ = part.Close()
				return errs.BadRequestError().AppendDetails("只能上传一个文件")
			}
			hasFile = true
			partName = part.FileName()

			tmp, createErr := os.CreateTemp(cfg.C.UploadDir, "upload-*")
			if createErr != nil {
				_ = part.Close()
				return errs.CreateAndLogInternalError(createErr, "Failed to create upload temp file").AppendDetails("临时文件创建失败")
			}
			tempPath = tmp.Name()

			hasher := sha512.New()
			written, copyErr := io.Copy(io.MultiWriter(tmp, hasher), part)
			closeErr := tmp.Close()
			_ = part.Close()
			if copyErr != nil {
				return errs.CreateAndLogInternalError(copyErr, "Failed to write upload temp file").AppendDetails("文件写入失败")
			}
			if closeErr != nil {
				return errs.CreateAndLogInternalError(closeErr, "Failed to close upload temp file").AppendDetails("文件写入失败")
			}
			sizeBytes = written
			sha512Hex = hex.EncodeToString(hasher.Sum(nil))
		case "filename":
			value, readErr := readFormField(part, 512)
			_ = part.Close()
			if readErr != nil {
				return readErr
			}
			filename = value
		case "description":
			value, readErr := readFormField(part, maxFormFieldSize)
			_ = part.Close()
			if readErr != nil {
				return readErr
			}
			description = value
		case "visibility":
			value, readErr := readFormField(part, 32)
			_ = part.Close()
			if readErr != nil {
				return readErr
			}
			visibility = value
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, maxFormFieldSize))
			_ = part.Close()
		}
	}

	if !hasFile || tempPath == "" {
		return errs.BadRequestError().AppendDetails("未提供文件")
	}
	if sizeBytes <= 0 {
		return errs.BadRequestError().AppendDetails("文件为空")
	}

	detected, detectErr := fileutils.DetectContentType(tempPath)
	if detectErr != nil {
		return errs.CreateAndLogInternalError(detectErr, "Failed to detect content type").AppendDetails("内容类型检测失败")
	}
	detected = validation.NormalizeMIMEType(detected)
	if err := validation.ValidateDetectedMIMEType(detected); err != nil {
		return errs.UnsupportedMediaTypeError().AppendDetails("文件类型不受支持")
	}

	if filename == "" {
		filename = partName
	}
	filename = validation.SanitizeFilename(filename)
	if err := validation.ValidateFilename(filename); err != nil {
		return errs.BadRequestError().AppendDetails("无效的文件名")
	}
	if err := validation.ValidateDescription(description); err != nil {
		return errs.BadRequestError().AppendDetails("无效的文件描述")
	}
	vis, visErr := validation.ParseVisibility(visibility)
	if visErr != nil {
		return errs.BadRequestError().AppendDetails("无效的可见性")
	}
	if vis == "" {
		vis = model.FileVisibilityPrivate
	}

	slug, slugErr := generateUserSlug()
	if slugErr != nil {
		return errs.CreateAndLogInternalError(slugErr, "Failed to generate file slug").AppendDetails("文件路径生成失败")
	}

	referenced, checkErr := filemeta.CheckSHA512Exists(c.Request.Context(), sha512Hex)
	if checkErr != nil {
		return checkErr
	}
	reused := orphan.CancelOrphanBlobRemoval(sha512Hex)
	if !referenced && !reused {
		dst := storage.FilePath(sha512Hex)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return errs.CreateAndLogInternalError(err, "Failed to create blob directory").AppendDetails("目录创建失败")
		}
		if err := fileutils.MoveFile(tempPath, dst); err != nil {
			return errs.CreateAndLogInternalError(err, "Failed to move upload blob").AppendDetails("文件保存失败")
		}
		tempPath = ""
	} else {
		if err := os.Remove(tempPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errs.CreateAndLogInternalError(err, "Failed to remove reused upload temp").AppendDetails("临时文件清理失败")
		}
		tempPath = ""
	}

	appID := null.Int64{}
	if ctx.TokenType == studentid.TokenTypeOAuth && ctx.AppID != "" {
		if parsed, err := strconv.ParseInt(ctx.AppID, 10, 64); err == nil {
			appID = null.IntFrom(parsed)
		} else {
			slog.Warn("Invalid oauth app id on upload", "app_id", ctx.AppID, "user_id", ctx.UserID)
		}
	}

	meta := &model.FileMetadata{
		Slug:        slug,
		SHA512:      sha512Hex,
		Filename:    filename,
		Description: description,
		ContentType: detected,
		UserID:      null.IntFrom(ctx.UserID),
		AppID:       appID,
		Managed:     false,
		Visibility:  vis,
		SizeBytes:   sizeBytes,
	}
	if err := filemeta.CreateFileMeta(c.Request.Context(), meta); err != nil {
		// 孤儿清理会重新检查引用，因此 referenced/reused/moved 三种情况都可以安全登记。
		orphan.ScheduleOrphanBlobRemoval(sha512Hex)
		return err
	}

	c.JSON(http.StatusOK, dto.UserFileJSON(meta))
	return nil
}

func readFormField(part *multipart.Part, limit int64) (string, *errs.Error) {
	body, err := io.ReadAll(io.LimitReader(part, limit+1))
	if err != nil {
		return "", errs.BadRequestError().AppendDetails("请求解析失败")
	}
	if int64(len(body)) > limit {
		return "", errs.BadRequestError().AppendDetails("表单字段过长")
	}
	return string(body), nil
}

func generateUserSlug() (string, error) {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return "", err
	}
	return cfg.C.UserFileSlugPrefix + "/" + hex.EncodeToString(buffer[:]), nil
}

// ---------------------------------------------------------------------------
// 列表与占用
// ---------------------------------------------------------------------------

func listUserFilesHandler(c *gin.Context) *errs.Error {
	ctx := currentUserContext(c)
	if ctx == nil {
		return errs.InvalidTokenError().AppendDetails("未提供令牌").Seal()
	}
	limit, offset := parsePagination(c)

	var visibility model.FileVisibility
	if raw := strings.TrimSpace(c.Query("visibility")); raw != "" {
		parsed, err := validation.ParseVisibility(raw)
		if err != nil {
			return errs.BadRequestError().AppendDetails("无效的可见性")
		}
		visibility = parsed
	}

	files, count, err := filemeta.ListUserFiles(c.Request.Context(), ctx.UserID, visibility, limit, offset)
	if err != nil {
		return err
	}
	data := make([]dto.UserFile, 0, len(files))
	for _, meta := range files {
		data = append(data, dto.UserFileJSON(meta))
	}
	httpx.RespondList(c, count, data)
	return nil
}

func userStorageHandler(c *gin.Context) *errs.Error {
	ctx := currentUserContext(c)
	if ctx == nil {
		return errs.InvalidTokenError().AppendDetails("未提供令牌").Seal()
	}
	usage, err := filemeta.GetUserStorageUsage(c.Request.Context(), ctx.UserID)
	if err != nil {
		return err
	}
	c.JSON(http.StatusOK, gin.H{
		"used_bytes":    usage.UsedBytes,
		"file_count":    usage.FileCount,
		"public_bytes":  usage.PublicBytes,
		"private_bytes": usage.PrivateBytes,
	})
	return nil
}

// ---------------------------------------------------------------------------
// 搜索
// ---------------------------------------------------------------------------

func fileSearchInfoHandler(c *gin.Context) *errs.Error {
	c.JSON(http.StatusOK, search.GetInfo(&fileSearchBaseConfig))
	return nil
}

func fileSearchQueryHandler(c *gin.Context) *errs.Error {
	var req search.SearchRequest
	if err := httpx.BindJSON(c, &req); err != nil {
		return err
	}

	ctx := currentUserContext(c)
	cfg, err := fileSearchConfig(ctx)
	if err != nil {
		return err
	}
	result, err := search.ExecSearch[model.FileMetadata](c.Request.Context(), cfg, &req)
	if err != nil {
		return err
	}

	data := make([]dto.UserFile, 0, len(result.Data))
	for _, meta := range result.Data {
		data = append(data, dto.UserFileJSON(meta))
	}
	httpx.RespondList(c, result.Count, data)
	return nil
}

func fileSearchConfig(ctx *studentid.UserContext) (*search.SearchConfig, *errs.Error) {
	if ctx == nil {
		return nil, errs.InvalidTokenError().AppendDetails("未提供令牌").Seal()
	}

	where := []sq.Sqlizer{
		sq.Eq{"managed": false},
		sq.Expr(`NOT EXISTS (
			SELECT 1 FROM file_bans fb
			WHERE fb.file_id = file_metas.id AND fb.deleted_at IS NULL
		)`),
	}

	if ctx.HasPermission(studentid.PermissionFilesRead) {
		// 管理端：全部 unmanaged。
	} else {
		own := ctx.HasPermission(studentid.PermissionFileRead)
		allowed := ctx.HasPermission(studentid.PermissionFilesReadAllowed)
		switch {
		case own && allowed:
			where = append(where, sq.Or{
				sq.Eq{"user_id": ctx.UserID},
				sq.Eq{"visibility": "public"},
			})
		case own:
			where = append(where, sq.Eq{"user_id": ctx.UserID})
		case allowed:
			where = append(where, sq.And{
				sq.Eq{"visibility": "public"},
				sq.Expr("user_id <> ?", ctx.UserID),
			})
		default:
			return nil, errs.PermissionDeniedError().AppendDetails("权限不足").Seal()
		}
	}

	cfg := fileSearchBaseConfig
	cfg.AdditionalWhere = where
	return &cfg, nil
}

// ---------------------------------------------------------------------------
// 工具
// ---------------------------------------------------------------------------

func parsePagination(c *gin.Context) (limit, offset int64) {
	limit = defaultPageLimit
	if raw := c.Query("limit"); raw != "" {
		if value, err := strconv.ParseInt(raw, 10, 64); err == nil {
			limit = value
		}
	}
	if limit <= 0 {
		limit = defaultPageLimit
	} else if limit > maxPageLimit {
		limit = maxPageLimit
	}
	if raw := c.Query("offset"); raw != "" {
		if value, err := strconv.ParseInt(raw, 10, 64); err == nil {
			offset = value
		}
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}
