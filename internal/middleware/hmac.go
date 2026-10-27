package middleware

import (
	"strings"
	"time"

	"ffhub-filestore/internal/cfg"
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/util/crypto"

	"github.com/gin-gonic/gin"
)

func VerifyHMAC(c *gin.Context, slug string) *errs.Error {
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		return errs.InvalidTokenError().AppendDetails("未提供令牌", "鉴权失败")
	}
	if !crypto.VerifySlugToken(cfg.C.HMACSecret, slug, token, time.Now(), cfg.C.HMACWindow) {
		return errs.InvalidTokenError().AppendDetails("令牌无效或已过期", "鉴权失败")
	}
	return nil
}

func RequireHMAC(getSlug func(*gin.Context) string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if e := VerifyHMAC(c, getSlug(c)); e != nil {
			e.Abort(c)
			return
		}
		c.Next()
	}
}
