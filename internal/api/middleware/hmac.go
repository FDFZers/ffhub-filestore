package middleware

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/platform/cfg"
	"ffhub-filestore/internal/platform/crypto"
)

const bearerPrefix = "Bearer "

func BearerToken(c *gin.Context) (string, bool) {
	auth := c.GetHeader("Authorization")
	if len(auth) <= len(bearerPrefix) {
		return "", false
	}
	token, ok := strings.CutPrefix(auth, bearerPrefix)
	if !ok || token == "" {
		return "", false
	}
	return token, true
}

func VerifyHMAC(c *gin.Context, slug string, tokenType model.TokenType) *errs.Error {
	token, ok := BearerToken(c)
	if !ok {
		token = strings.TrimSpace(c.Query("token"))
	}
	if token == "" {
		return errs.InvalidTokenError().AppendDetails("未提供令牌", "鉴权失败")
	}
	if !crypto.VerifySlugToken(cfg.C.HMACSecret, slug, tokenType, token, time.Now(), cfg.C.HMACWindow) {
		return errs.InvalidTokenError().AppendDetails("令牌无效或已过期", "鉴权失败")
	}
	return nil
}

func RequireHMAC(getSlug func(*gin.Context) string, tokenType model.TokenType) gin.HandlerFunc {
	return func(c *gin.Context) {
		if e := VerifyHMAC(c, getSlug(c), tokenType); e != nil {
			e.Abort(c)
			return
		}
		c.Next()
	}
}
