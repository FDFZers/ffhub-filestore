package file

import (
	"net/http"
	"strings"
	"time"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/service/fileban"
	"ffhub-filestore/internal/service/filemeta"

	"github.com/gin-gonic/gin"
	"github.com/guregu/null/v6"
)

type banFileReq struct {
	UserID   null.Int64 `json:"user_id"`
	Comment  string     `json:"comment"`
	BannedAt null.Time  `json:"banned_at"`
}

func banFileHandler(c *gin.Context) {
	slug := pathSlug(c)
	if !strings.HasPrefix(slug, "/") {
		errs.BadRequestError().AppendDetails("无效的 Slug", "文件封禁失败").Respond(c)
		return
	}

	var req banFileReq
	if err := c.ShouldBindJSON(&req); err != nil {
		errs.BadRequestError().AppendDetails("请求解析失败", "文件封禁失败").Respond(c)
		return
	}

	ctx := c.Request.Context()
	meta, err := filemeta.GetFileMetaBySlug(ctx, slug)
	if err != nil {
		err.AppendDetails("文件封禁失败").Respond(c)
		return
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
	if err := fileban.Ban(ctx, ban); err != nil {
		err.AppendDetails("文件封禁失败").Respond(c)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"banned": true,
		"ban":    ban,
	})
}

func unbanFileHandler(c *gin.Context) {
	slug := pathSlug(c)
	if !strings.HasPrefix(slug, "/") {
		errs.BadRequestError().AppendDetails("无效的 Slug", "文件解封失败").Respond(c)
		return
	}

	ctx := c.Request.Context()
	meta, err := filemeta.GetFileMetaBySlug(ctx, slug)
	if err != nil {
		err.AppendDetails("文件解封失败").Respond(c)
		return
	}

	unbanned, err := fileban.Unban(ctx, meta.ID)
	if err != nil {
		err.AppendDetails("文件解封失败").Respond(c)
		return
	}
	if !unbanned {
		errs.NotFoundError().AppendDetails("文件未被封禁", "文件解封失败").Respond(c)
		return
	}

	c.JSON(http.StatusOK, gin.H{"banned": false})
}
