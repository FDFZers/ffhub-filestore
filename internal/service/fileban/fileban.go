package fileban

import (
	"context"
	"fmt"
	"time"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/platform/db"
)

const FileBanCacheDuration = 5 * time.Minute

func FileBanCacheKey(fileID int64) string {
	return fmt.Sprintf("filestore:fileban:file:%d", fileID)
}

// ---------------------------------------------------------------------------
// 查询当前生效的封禁
// ---------------------------------------------------------------------------

const getActiveBanSQL = `
SELECT id, file_id, user_id, comment, banned_at
FROM file_bans
WHERE file_id = $1 AND deleted_at IS NULL
`

func GetActiveBan(ctx context.Context, fileID int64) (*model.FileBan, *errs.Error) {
	ban, err := db.GetCached(
		ctx,
		"文件封禁信息",
		FileBanCacheKey(fileID),
		FileBanCacheDuration,
		func() (*model.FileBan, error) {
			var b model.FileBan
			if err := db.R.QueryRow(ctx, getActiveBanSQL, fileID).Scan(
				&b.ID, &b.FileID, &b.UserID, &b.Comment, &b.BannedAt,
			); err != nil {
				return nil, err
			}
			return &b, nil
		},
	)
	if err != nil {
		return nil, err.AppendDetails("文件封禁信息获取失败")
	}
	return ban, nil
}

// ---------------------------------------------------------------------------
// 封禁
// ---------------------------------------------------------------------------

const closeActiveBanSQL = `
UPDATE file_bans
SET deleted_at = now()
WHERE file_id = $1 AND deleted_at IS NULL
`

const insertBanSQL = `
INSERT INTO file_bans (file_id, user_id, comment, banned_at)
VALUES ($1, $2, $3, $4)
RETURNING id, banned_at
`

// Ban 在当前生效封禁之上写入新封禁记录；调用方通过 dh 传入连接或事务句柄。
func Ban(ctx context.Context, dh db.Handle, b *model.FileBan) *errs.Error {
	if b.BannedAt.IsZero() {
		b.BannedAt = time.Now()
	}

	tx, err := dh.Begin(ctx)
	if err != nil {
		return errs.CreatePGError(err, "文件封禁信息", "Failed to begin ban transaction").AppendDetails("文件封禁失败")
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if _, err := tx.Exec(ctx, closeActiveBanSQL, b.FileID); err != nil {
		return errs.CreatePGError(err, "文件封禁信息", "Failed to close previous ban").AppendDetails("文件封禁失败")
	}
	if err := tx.QueryRow(ctx, insertBanSQL, b.FileID, b.UserID, b.Comment, b.BannedAt).
		Scan(&b.ID, &b.BannedAt); err != nil {
		return errs.CreatePGError(err, "文件封禁信息", "Failed to insert ban").AppendDetails("文件封禁失败")
	}
	if err := tx.Commit(ctx); err != nil {
		return errs.CreatePGError(err, "文件封禁信息", "Failed to commit ban transaction").AppendDetails("文件封禁失败")
	}

	db.R.Del(ctx, FileBanCacheKey(b.FileID))

	return nil
}

// ---------------------------------------------------------------------------
// 解封
// ---------------------------------------------------------------------------

const unbanSQL = `
UPDATE file_bans
SET deleted_at = now()
WHERE file_id = $1 AND deleted_at IS NULL
`

func Unban(ctx context.Context, fileID int64) (bool, *errs.Error) {
	tag, err := db.R.Exec(ctx, unbanSQL, fileID)
	if err != nil {
		return false, errs.CreatePGError(err, "文件封禁信息", "Failed to unban file").AppendDetails("文件解封失败")
	}

	db.R.Del(ctx, FileBanCacheKey(fileID))

	return tag.RowsAffected() > 0, nil
}
