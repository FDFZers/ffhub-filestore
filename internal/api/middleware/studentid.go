package middleware

import (
	"github.com/gin-gonic/gin"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/service/studentid"
)

const (
	studentIDTokenKey   = "studentid_token"
	studentIDContextKey = "studentid_context"
	studentIDErrorKey   = "studentid_token_error"
)

// ParseStudentIDToken 可选解析 Authorization: Bearer 中的 student-id JWT。
// 解析失败时只记录错误，不中止请求，方便公开路由继续处理。
func ParseStudentIDToken() gin.HandlerFunc {
	return func(c *gin.Context) {
		raw, ok := BearerToken(c)
		if !ok {
			return
		}

		token, err := studentid.VerifyToken(c.Request.Context(), raw)
		if err != nil {
			c.Set(studentIDErrorKey, err)
			return
		}
		c.Set(studentIDTokenKey, token)
	}
}

// RequireStudentIDToken 要求请求携带有效的 student-id JWT，否则以 401/503 中止。
func RequireStudentIDToken() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.IsAborted() {
			return
		}
		if _, exists := c.Get(studentIDTokenKey); exists {
			return
		}
		if value, ok := c.Get(studentIDErrorKey); ok {
			if err, ok := value.(*errs.Error); ok && err != nil {
				err.Abort(c)
				return
			}
		}
		errs.InvalidTokenError().AppendDetails("未提供令牌").Abort(c)
	}
}

// RequireUserToken 要求令牌类型为 user，拒绝 OAuth 与 stepup 令牌。
func RequireUserToken() gin.HandlerFunc {
	return func(c *gin.Context) {
		RequireStudentIDToken()(c)
		if c.IsAborted() {
			return
		}
		token := GetStudentIDToken(c)
		if token == nil || token.TokenType != studentid.TokenTypeUser {
			errs.InvalidTokenError().AppendDetails("令牌类型错误").Abort(c)
		}
	}
}

// RequirePermission 要求当前令牌拥有全部指定权限。
func RequirePermission(permissions ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		RequireStudentIDToken()(c)
		if c.IsAborted() {
			return
		}
		ctx, err := getStudentIDContext(c)
		if err != nil {
			err.Abort(c)
			return
		}
		if !ctx.HasAllPermissions(permissions...) {
			errs.PermissionDeniedError().AppendDetails("权限不足").Abort(c)
		}
	}
}

// RequireAnyPermission 要求当前令牌拥有任意一个指定权限。
func RequireAnyPermission(permissions ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		RequireStudentIDToken()(c)
		if c.IsAborted() {
			return
		}
		ctx, err := getStudentIDContext(c)
		if err != nil {
			err.Abort(c)
			return
		}
		if !ctx.HasAnyPermission(permissions...) {
			errs.PermissionDeniedError().AppendDetails("权限不足").Abort(c)
		}
	}
}

// GetStudentIDToken 返回可选解析阶段得到的令牌。
func GetStudentIDToken(c *gin.Context) *studentid.Token {
	value, ok := c.Get(studentIDTokenKey)
	if !ok {
		return nil
	}
	token, _ := value.(*studentid.Token)
	return token
}

// GetStudentIDContext 返回已加载的权限上下文。
func GetStudentIDContext(c *gin.Context) *studentid.UserContext {
	value, ok := c.Get(studentIDContextKey)
	if !ok {
		return nil
	}
	ctx, _ := value.(*studentid.UserContext)
	return ctx
}

// getStudentIDContext 懒加载令牌权限上下文并写入 gin context。
func getStudentIDContext(c *gin.Context) (*studentid.UserContext, *errs.Error) {
	if ctx := GetStudentIDContext(c); ctx != nil {
		return ctx, nil
	}
	token := GetStudentIDToken(c)
	if token == nil {
		return nil, errs.InvalidTokenError().AppendDetails("未提供令牌").Seal()
	}
	ctx, err := studentid.GetContext(c.Request.Context(), token)
	if err != nil {
		return nil, err
	}
	c.Set(studentIDContextKey, ctx)
	return ctx, nil
}
