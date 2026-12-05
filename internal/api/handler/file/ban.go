package file

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/guregu/null/v6"

	"ffhub-filestore/internal/api/httpx"
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/platform/db"
	"ffhub-filestore/internal/service/fileban"
	"ffhub-filestore/internal/service/filemeta"
)

type banFileReq struct {
	UserID   null.Int64 `json:"user_id"`
	Comment  string     `json:"comment"`
	BannedAt null.Time  `json:"banned_at"`
}

func banFileHandler(c *gin.Context) *errs.Error {
	slug := pathSlug(c)
	if !strings.HasPrefix(slug, "/") {
		return errs.BadRequestError().AppendDetails("无效的 Slug")
	}

	var req banFileReq
	if err := httpx.BindJSON(c, &req); err != nil {
		return err
	}

	ctx := c.Request.Context()
	meta, err := filemeta.GetFileMetaBySlug(ctx, slug)
	if err != nil {
		return err
	}

	bannedAt := time.Now()
	if req.BannedAt.Valid {
		bannedAt = req.BannedAt.Time
	}

	ban := &model.FileBan{
		FileID:   meta.ID,
		UserID:   req.UserID,
		Comment:  req.Comment,
		BannedAt: bannedAt,
	}
	if err := fileban.Ban(ctx, db.R, ban); err != nil {
		return err
	}

	c.JSON(http.StatusOK, gin.H{
		"banned": true,
		"ban":    ban,
	})
	return nil
}

func unbanFileHandler(c *gin.Context) *errs.Error {
	slug := pathSlug(c)
	if !strings.HasPrefix(slug, "/") {
		return errs.BadRequestError().AppendDetails("无效的 Slug")
	}

	ctx := c.Request.Context()
	meta, err := filemeta.GetFileMetaBySlug(ctx, slug)
	if err != nil {
		return err
	}

	unbanned, err := fileban.Unban(ctx, meta.ID)
	if err != nil {
		return err
	}
	if !unbanned {
		return errs.NotFoundError().AppendDetails("文件未被封禁")
	}

	c.JSON(http.StatusOK, gin.H{"banned": false})
	return nil
}
