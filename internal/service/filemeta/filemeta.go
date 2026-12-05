package filemeta

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	sq "github.com/Masterminds/squirrel"
	"github.com/jackc/pgx/v5"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/platform/db"
)

const (
	FileMetaCacheDuration = 5 * time.Minute

	// 缓存键升版，避免旧版本缓存的 FileMetadata 缺少 managed 等字段。
	fileMetaCachePrefix     = "filestore:filemeta:v2:id:"
	fileMetaSlugCachePrefix = "filestore:filemeta:v2:slug:"
)

const fileMetaColumns = `id, user_id, app_id, slug, sha512, filename, description, content_type,
	managed, COALESCE(visibility, '') AS visibility, size_bytes, created_at, updated_at`

var fileMetaColumnList = []string{
	"id", "user_id", "app_id", "slug", "sha512", "filename", "description", "content_type",
	"managed", "COALESCE(visibility, '') AS visibility", "size_bytes", "created_at", "updated_at",
}

var psql = sq.StatementBuilder.PlaceholderFormat(sq.Dollar)

// UserStorageUsage 是单个用户 unmanaged 文件的占用统计。
type UserStorageUsage struct {
	UsedBytes    int64
	FileCount    int64
	PublicBytes  int64
	PrivateBytes int64
}

func FileMetaCacheKey(id int64) string {
	return fmt.Sprintf("%s%d", fileMetaCachePrefix, id)
}

func FileMetaSlugCacheKey(slug string) string {
	return fileMetaSlugCachePrefix + slug
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanFileMeta(row rowScanner) (*model.FileMetadata, error) {
	var f model.FileMetadata
	var visibility string
	if err := row.Scan(
		&f.ID, &f.UserID, &f.AppID, &f.Slug, &f.SHA512, &f.Filename,
		&f.Description, &f.ContentType, &f.Managed, &visibility, &f.SizeBytes,
		&f.CreatedAt, &f.UpdatedAt,
	); err != nil {
		return nil, err
	}
	f.Visibility = model.FileVisibility(visibility)
	return &f, nil
}

// ---------------------------------------------------------------------------
// 创建文件元数据
// ---------------------------------------------------------------------------

const createFileMetaSQL = `
INSERT INTO file_metas (slug, sha512, filename, description, content_type, user_id, app_id, managed, visibility, size_bytes)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''), $10)
RETURNING id, created_at, updated_at
`

func CreateFileMeta(ctx context.Context, f *model.FileMetadata) *errs.Error {
	err := db.R.QueryRow(ctx, createFileMetaSQL,
		f.Slug, f.SHA512, f.Filename, f.Description, f.ContentType, f.UserID, f.AppID,
		f.Managed, string(f.Visibility), f.SizeBytes,
	).Scan(&f.ID, &f.CreatedAt, &f.UpdatedAt)
	if err != nil {
		return errs.CreatePGError(err, "文件元数据", "Failed to create file meta").AppendDetails("文件元数据记录失败")
	}

	db.SetRedis(ctx, FileMetaCacheKey(f.ID), f, FileMetaCacheDuration)
	db.SetRedis(ctx, FileMetaSlugCacheKey(f.Slug), f.ID, FileMetaCacheDuration)

	return nil
}

// ---------------------------------------------------------------------------
// 获取文件元数据（按 ID）
// ---------------------------------------------------------------------------

const getFileMetaByIDSQL = `SELECT ` + fileMetaColumns + `
FROM file_metas
WHERE id = $1
`

func GetFileMetaByID(ctx context.Context, id int64) (*model.FileMetadata, *errs.Error) {
	meta, err := db.GetCached(
		ctx,
		"文件元数据",
		FileMetaCacheKey(id),
		FileMetaCacheDuration,
		func() (*model.FileMetadata, error) {
			return scanFileMeta(db.R.QueryRow(ctx, getFileMetaByIDSQL, id))
		},
	)
	if err != nil {
		return nil, err.AppendDetails("文件元数据获取失败")
	}
	return meta, nil
}

// ---------------------------------------------------------------------------
// 获取文件元数据（按 Slug）
// ---------------------------------------------------------------------------

const getFileMetaIDBySlugSQL = `
SELECT id FROM file_metas
WHERE slug = $1
`

func GetFileMetaBySlug(ctx context.Context, slug string) (*model.FileMetadata, *errs.Error) {
	id, err := db.GetCached(
		ctx,
		"文件元数据 ID",
		FileMetaSlugCacheKey(slug),
		FileMetaCacheDuration,
		func() (*int64, error) {
			var id int64
			err := db.R.QueryRow(ctx, getFileMetaIDBySlugSQL, slug).Scan(&id)
			if err != nil {
				return nil, err
			}
			return &id, nil
		},
	)
	if err != nil {
		return nil, err.AppendDetails("文件元数据 ID 获取失败")
	}
	if id == nil {
		return nil, errs.NotFoundError().AppendDetails("文件不存在")
	}

	meta, err := GetFileMetaByID(ctx, *id)
	if err != nil {
		return nil, err
	}
	if meta == nil {
		return nil, errs.NotFoundError().AppendDetails("文件不存在")
	}
	return meta, nil
}

// ---------------------------------------------------------------------------
// 更新文件元数据（按 ID）
// ---------------------------------------------------------------------------

const updateFileMetaSQL = `
UPDATE file_metas
SET slug          = $2,
    sha512        = $3,
    filename      = $4,
    description   = $5,
    content_type  = $6,
    user_id       = $7,
    app_id        = $8,
    managed       = $9,
    visibility    = NULLIF($10, ''),
    size_bytes    = $11,
    updated_at    = now()
WHERE id = $1
RETURNING created_at, updated_at
`

func UpdateFileMeta(ctx context.Context, f *model.FileMetadata) *errs.Error {
	oldMeta, getErr := GetFileMetaByID(ctx, f.ID)
	if getErr != nil {
		return getErr.AppendDetails("文件元数据更新失败")
	}
	if oldMeta == nil {
		return errs.NotFoundError().AppendDetails("文件不存在", "文件元数据更新失败")
	}

	if err := db.R.QueryRow(ctx, updateFileMetaSQL,
		f.ID, f.Slug, f.SHA512, f.Filename, f.Description, f.ContentType,
		f.UserID, f.AppID, f.Managed, string(f.Visibility), f.SizeBytes,
	).Scan(&f.CreatedAt, &f.UpdatedAt); err != nil {
		return errs.CreatePGError(err, "文件元数据", "Failed to update file meta").AppendDetails("文件元数据更新失败")
	}

	db.R.Del(ctx, FileMetaCacheKey(f.ID))
	db.R.Del(ctx, FileMetaSlugCacheKey(f.Slug))
	if oldMeta.Slug != f.Slug {
		db.R.Del(ctx, FileMetaSlugCacheKey(oldMeta.Slug))
	}

	return nil
}

// ---------------------------------------------------------------------------
// Upsert 文件元数据（按 Slug，仅 managed）
// ---------------------------------------------------------------------------

const getFileMetaLifecycleBySlugSQL = `
SELECT managed, sha512 FROM file_metas
WHERE slug = $1
`

const upsertFileMetaBySlugSQL = `
INSERT INTO file_metas (slug, sha512, filename, description, content_type, user_id, app_id, managed, visibility, size_bytes)
VALUES ($1, $2, $3, $4, $5, $6, $7, TRUE, NULL, $8)
ON CONFLICT (slug) DO UPDATE SET
    sha512       = EXCLUDED.sha512,
    content_type = EXCLUDED.content_type,
    filename     = EXCLUDED.filename,
    description  = EXCLUDED.description,
    user_id      = COALESCE(EXCLUDED.user_id, file_metas.user_id),
    app_id       = COALESCE(EXCLUDED.app_id,  file_metas.app_id),
    size_bytes   = EXCLUDED.size_bytes,
    updated_at   = now()
WHERE file_metas.managed = TRUE
RETURNING id, created_at, updated_at
`

func UpsertFileMetaBySlug(ctx context.Context, f *model.FileMetadata) (string, *errs.Error) {
	if f.Slug == "" {
		return "", errs.BadRequestError().AppendDetails("未提供 Slug", "文件元数据设置失败")
	}

	var oldManaged bool
	var oldSHA512 string
	err := db.R.QueryRow(ctx, getFileMetaLifecycleBySlugSQL, f.Slug).Scan(&oldManaged, &oldSHA512)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", errs.CreatePGError(err, "文件元数据", "Failed to query old file meta").AppendDetails("文件元数据设置失败")
	}
	if err == nil && !oldManaged {
		return "", errs.ConflictError().AppendDetails("文件由用户管理，不能覆盖").Seal()
	}

	if err := db.R.QueryRow(ctx, upsertFileMetaBySlugSQL,
		f.Slug, f.SHA512, f.Filename, f.Description, f.ContentType, f.UserID, f.AppID, f.SizeBytes,
	).Scan(&f.ID, &f.CreatedAt, &f.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errs.ConflictError().AppendDetails("文件由用户管理，不能覆盖").Seal()
		}
		return "", errs.CreatePGError(err, "文件元数据", "Failed to upsert file meta by slug").AppendDetails("文件元数据设置失败")
	}

	db.R.Del(ctx, FileMetaCacheKey(f.ID))
	db.R.Del(ctx, FileMetaSlugCacheKey(f.Slug))

	if oldSHA512 == f.SHA512 {
		return "", nil
	}
	return oldSHA512, nil
}

// ---------------------------------------------------------------------------
// 删除文件元数据
// ---------------------------------------------------------------------------

const deleteFileMetaSQL = `
DELETE FROM file_metas
WHERE id = $1
RETURNING slug
`

func DeleteFileMeta(ctx context.Context, id int64) *errs.Error {
	var slug string
	err := db.R.QueryRow(ctx, deleteFileMetaSQL, id).Scan(&slug)
	if err != nil {
		return errs.CreatePGError(err, "文件元数据", "Failed to delete file meta").AppendDetails("文件元数据删除失败")
	}

	db.R.Del(ctx, FileMetaCacheKey(id))
	db.R.Del(ctx, FileMetaSlugCacheKey(slug))

	return nil
}

// ---------------------------------------------------------------------------
// 校验 SHA512 是否存在
// ---------------------------------------------------------------------------

const checkSHA512ExistsSQL = `
SELECT EXISTS(SELECT 1 FROM file_metas WHERE sha512 = $1)
`

func CheckSHA512Exists(ctx context.Context, sha512 string) (bool, *errs.Error) {
	var exists bool
	if err := db.R.QueryRow(ctx, checkSHA512ExistsSQL, sha512).Scan(&exists); err != nil {
		return false, errs.CreatePGError(err, "文件元数据", "Failed to check SHA512 existence").AppendDetails("SHA512 存在性检查失败")
	}
	return exists, nil
}

// ---------------------------------------------------------------------------
// 用户文件列表与占用
// ---------------------------------------------------------------------------

const countUserFilesSQL = `
SELECT count(*) FROM file_metas
WHERE user_id = $1 AND managed = FALSE AND ($2 = '' OR visibility = $2)
`

const listUserFilesSQL = `SELECT ` + fileMetaColumns + `
FROM file_metas
WHERE user_id = $1 AND managed = FALSE AND ($2 = '' OR visibility = $2)
ORDER BY created_at DESC, id DESC
LIMIT $3 OFFSET $4
`

// ListUserFiles 分页列出某个用户自己的 unmanaged 文件。
func ListUserFiles(ctx context.Context, userID int64, visibility model.FileVisibility, limit, offset int64) ([]*model.FileMetadata, int64, *errs.Error) {
	var count int64
	if err := db.R.QueryRow(ctx, countUserFilesSQL, userID, string(visibility)).Scan(&count); err != nil {
		return nil, 0, errs.CreatePGError(err, "文件元数据", "Failed to count user files")
	}

	rows, err := db.R.Query(ctx, listUserFilesSQL, userID, string(visibility), limit, offset)
	if err != nil {
		return nil, 0, errs.CreatePGError(err, "文件元数据", "Failed to list user files")
	}
	defer rows.Close()

	result := make([]*model.FileMetadata, 0)
	for rows.Next() {
		meta, e := scanFileMeta(rows)
		if e != nil {
			return nil, 0, errs.CreatePGError(e, "文件元数据", "Failed to scan user file")
		}
		result = append(result, meta)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, errs.CreatePGError(err, "文件元数据", "Failed to iterate user files")
	}
	return result, count, nil
}

const userStorageUsageSQL = `
SELECT
    COALESCE(SUM(size_bytes), 0),
    count(*),
    COALESCE(SUM(size_bytes) FILTER (WHERE visibility = 'public'), 0),
    COALESCE(SUM(size_bytes) FILTER (WHERE visibility = 'private'), 0)
FROM file_metas
WHERE user_id = $1 AND managed = FALSE
`

func GetUserStorageUsage(ctx context.Context, userID int64) (*UserStorageUsage, *errs.Error) {
	var usage UserStorageUsage
	if err := db.R.QueryRow(ctx, userStorageUsageSQL, userID).Scan(
		&usage.UsedBytes, &usage.FileCount, &usage.PublicBytes, &usage.PrivateBytes,
	); err != nil {
		return nil, errs.CreatePGError(err, "文件元数据", "Failed to get user storage usage")
	}
	return &usage, nil
}

// ---------------------------------------------------------------------------
// 管理端按 slug 前缀列出
// ---------------------------------------------------------------------------

// ListFilesByPrefix 按 slug 前缀列出文件；recursive=false 时只返回直接子级，
// 并通过 children 返回还有更深层文件的直接子 slug。
func ListFilesByPrefix(
	ctx context.Context,
	prefix string,
	recursive bool,
	managed *bool,
	visibility model.FileVisibility,
	userID *int64,
	limit, offset int64,
) ([]*model.FileMetadata, []string, int64, *errs.Error) {
	conditions := make([]sq.Sqlizer, 0, 5)
	root := prefix == "/"

	if root {
		if recursive {
			conditions = append(conditions, sq.Expr("slug LIKE '/%'"))
		} else {
			conditions = append(conditions, sq.Expr("slug NOT LIKE '/%/%'"))
		}
	} else {
		pattern := escapeLike(prefix) + "/%"
		if recursive {
			conditions = append(conditions, sq.Or{
				sq.Eq{"slug": prefix},
				sq.Expr(`slug LIKE ? ESCAPE '\'`, pattern),
			})
		} else {
			conditions = append(conditions, sq.And{
				sq.Or{
					sq.Eq{"slug": prefix},
					sq.Expr(`slug LIKE ? ESCAPE '\'`, pattern),
				},
				sq.Expr(`slug NOT LIKE ? ESCAPE '\'`, escapeLike(prefix)+"/%/%"),
			})
		}
	}

	if managed != nil {
		conditions = append(conditions, sq.Eq{"managed": *managed})
	}
	if visibility != "" {
		conditions = append(conditions, sq.Eq{"visibility": string(visibility)})
	}
	if userID != nil {
		conditions = append(conditions, sq.Eq{"user_id": *userID})
	}

	where := sq.And(conditions)

	countSQL, countArgs, err := psql.Select("count(*)").From("file_metas").Where(where).ToSql()
	if err != nil {
		return nil, nil, 0, errs.CreateAndLogInternalError(err, "Failed to build file prefix count query")
	}
	var count int64
	if err := db.R.QueryRow(ctx, countSQL, countArgs...).Scan(&count); err != nil {
		return nil, nil, 0, errs.CreatePGError(err, "文件元数据", "Failed to count files by prefix")
	}

	dataSQL, dataArgs, err := psql.Select(fileMetaColumnList...).From("file_metas").Where(where).
		OrderBy("slug ASC", "id ASC").Limit(uint64(limit)).Offset(uint64(offset)).ToSql()
	if err != nil {
		return nil, nil, 0, errs.CreateAndLogInternalError(err, "Failed to build file prefix query")
	}
	rows, err := db.R.Query(ctx, dataSQL, dataArgs...)
	if err != nil {
		return nil, nil, 0, errs.CreatePGError(err, "文件元数据", "Failed to list files by prefix")
	}
	defer rows.Close()

	files := make([]*model.FileMetadata, 0)
	for rows.Next() {
		meta, e := scanFileMeta(rows)
		if e != nil {
			return nil, nil, 0, errs.CreatePGError(e, "文件元数据", "Failed to scan file by prefix")
		}
		files = append(files, meta)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, 0, errs.CreatePGError(err, "文件元数据", "Failed to iterate files by prefix")
	}

	children := make([]string, 0)
	if !recursive {
		var childErr *errs.Error
		children, childErr = listChildPrefixes(ctx, prefix)
		if childErr != nil {
			return nil, nil, 0, childErr
		}
	}
	return files, children, count, nil
}

func listChildPrefixes(ctx context.Context, prefix string) ([]string, *errs.Error) {
	var query string
	var args []any
	if prefix == "/" {
		query = `SELECT DISTINCT split_part(substr(slug, 2), '/', 1) AS child
FROM file_metas
WHERE slug LIKE '/%' AND position('/' in substr(slug, 2)) > 0
ORDER BY child
LIMIT 100`
	} else {
		query = `SELECT DISTINCT split_part(substr(slug, $1), '/', 1) AS child
FROM file_metas
WHERE slug LIKE $2 ESCAPE '\' AND position('/' in substr(slug, $1)) > 0
ORDER BY child
LIMIT 100`
		args = []any{utf8.RuneCountInString(prefix) + 2, escapeLike(prefix) + "/%"}
	}

	rows, err := db.R.Query(ctx, query, args...)
	if err != nil {
		return nil, errs.CreatePGError(err, "文件元数据", "Failed to list child prefixes")
	}
	defer rows.Close()

	children := make([]string, 0)
	for rows.Next() {
		var child string
		if err := rows.Scan(&child); err != nil {
			return nil, errs.CreatePGError(err, "文件元数据", "Failed to scan child prefix")
		}
		if prefix == "/" {
			child = "/" + child
		} else {
			child = prefix + "/" + child
		}
		children = append(children, child)
	}
	if err := rows.Err(); err != nil {
		return nil, errs.CreatePGError(err, "文件元数据", "Failed to iterate child prefixes")
	}
	return children, nil
}

func escapeLike(s string) string {
	r := strings.NewReplacer(
		`\`, `\\`,
		`%`, `\%`,
		`_`, `\_`,
	)
	return r.Replace(s)
}
