package file

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"ffhub-filestore/internal/api/dto"
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/platform/cfg"
	"ffhub-filestore/internal/platform/crypto"
	"ffhub-filestore/internal/service/fileban"
)

func getActiveBan(c *gin.Context, fileID int64) (*model.FileBan, *errs.Error) {
	return fileban.GetActiveBan(c.Request.Context(), fileID)
}

func bannedError(ban *model.FileBan) *errs.Error {
	details := []string{"文件已被封禁"}
	if ban != nil && ban.Comment != "" {
		details = append(details, ban.Comment)
	}
	return errs.ForbiddenError().AppendDetails(details...).Seal()
}

func respondFileInfo(c *gin.Context, meta *model.FileMetadata, ban *model.FileBan, full bool) {
	if full {
		c.JSON(200, dto.FullFileInfoJSON(meta, ban))
		return
	}
	c.JSON(200, dto.UserFileInfoJSON(meta, ban))
}

// looksLikeJWT 通过点号数量区分 JWT 与 HMAC 令牌。
func looksLikeJWT(token string) bool {
	return strings.Count(token, ".") == 2
}

// verifyDownloadToken 校验 managed 文件的下载 token。
func verifyDownloadToken(slug, token string) *errs.Error {
	if !crypto.VerifySlugToken(cfg.C.HMACSecret, slug, model.TokenTypeDownload, token, time.Now(), cfg.C.HMACWindow) {
		return errs.InvalidTokenError().AppendDetails("令牌无效或已过期", "鉴权失败").Seal()
	}
	return nil
}
