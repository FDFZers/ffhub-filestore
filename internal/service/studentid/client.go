// Package studentid 负责校验 fdfz-student-id 签发的用户/OAuth 访问令牌，
// 并通过 /api/v1/auth/claims 把令牌中的权限 ID 还原为权限串。
package studentid

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/platform/cfg"
	"ffhub-filestore/internal/platform/db"
)

const maxResponseBytes = 1 << 20

// Config 是 student-id 客户端的连接参数。
type Config struct {
	JWKSURL   string
	ClaimsURL string
	Issuer    string
	Timeout   time.Duration
	JWKSTTL   time.Duration
	ClaimsTTL time.Duration
}

// Token 是本地验签通过的 student-id 身份信息。
type Token struct {
	UserID    int64
	TokenType string
	AppID     string
	ExpiresAt time.Time
	IssuedAt  time.Time
	ID        string
	Raw       string
}

// IsOAuth 判断是否为 OAuth 应用令牌。
func (t *Token) IsOAuth() bool {
	return t != nil && t.TokenType == TokenTypeOAuth
}

// UserContext 是 student-id claims 接口返回的权限上下文。
type UserContext struct {
	UserID      int64     `json:"user_id"`
	TokenType   string    `json:"token_type"`
	AppID       string    `json:"app_id,omitempty"`
	Permissions []string  `json:"permissions"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// HasPermission 判断上下文是否拥有指定权限。
func (c *UserContext) HasPermission(permission string) bool {
	return c != nil && slices.Contains(c.Permissions, permission)
}

// HasAnyPermission 判断上下文是否拥有任意一个指定权限。
func (c *UserContext) HasAnyPermission(permissions ...string) bool {
	if c == nil {
		return false
	}
	for _, permission := range permissions {
		if slices.Contains(c.Permissions, permission) {
			return true
		}
	}
	return false
}

// HasAllPermissions 判断上下文是否拥有全部指定权限。
func (c *UserContext) HasAllPermissions(permissions ...string) bool {
	if c == nil {
		return false
	}
	for _, permission := range permissions {
		if !slices.Contains(c.Permissions, permission) {
			return false
		}
	}
	return true
}

// Client 缓存 student-id 的 JWKS，并负责校验令牌与解析权限。
type Client struct {
	httpClient *http.Client
	cfg        Config

	mu        sync.Mutex
	keys      map[string]*rsa.PublicKey
	fetchedAt time.Time
}

var defaultClient *Client

// Init 使用全局配置初始化默认客户端；不发起网络请求。
func Init() {
	defaultClient = New(Config{
		JWKSURL:   cfg.C.StudentIDJWKSURL,
		ClaimsURL: cfg.C.StudentIDClaimsURL,
		Issuer:    cfg.C.StudentIDIssuer,
		Timeout:   cfg.C.StudentIDTimeout,
		JWKSTTL:   cfg.C.StudentIDJWKSTTL,
		ClaimsTTL: cfg.C.StudentIDClaimsTTL,
	})
}

// New 创建 student-id 客户端，便于测试注入。
func New(config Config) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// student-id 是内部/可信服务，显式禁用系统代理，避免 HTTP_PROXY 干扰。
	transport.Proxy = nil
	return &Client{
		httpClient: &http.Client{Timeout: config.Timeout, Transport: transport},
		cfg:        config,
	}
}

// VerifyToken 校验 RS512 签名、签发者、有效期与令牌类型。
func VerifyToken(ctx context.Context, raw string) (*Token, *errs.Error) {
	if defaultClient == nil {
		return nil, errs.ServiceUnavailableError().AppendDetails("student-id 客户端未初始化").Seal()
	}
	return defaultClient.VerifyToken(ctx, raw)
}

// GetContext 获取令牌对应的权限上下文。
func GetContext(ctx context.Context, token *Token) (*UserContext, *errs.Error) {
	if defaultClient == nil {
		return nil, errs.ServiceUnavailableError().AppendDetails("student-id 客户端未初始化").Seal()
	}
	return defaultClient.GetContext(ctx, token)
}

// VerifyToken 校验并解析一个 student-id 访问令牌。
func (c *Client) VerifyToken(ctx context.Context, raw string) (*Token, *errs.Error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errs.InvalidTokenError().AppendDetails("未提供令牌").Seal()
	}

	kid, alg, err := peekHeader(raw)
	if err != nil {
		return nil, errs.InvalidTokenError().AppendDetails("student-id 令牌格式错误").Seal()
	}
	if alg != jwt.SigningMethodRS512.Alg() {
		return nil, errs.InvalidTokenError().AppendDetails("student-id 令牌签名算法错误").Seal()
	}

	key, keyErr := c.key(ctx, kid, true)
	if keyErr != nil {
		return nil, keyErr
	}

	claims := &rawClaims{}
	token, e := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if t.Method.Alg() != jwt.SigningMethodRS512.Alg() {
			return nil, fmt.Errorf("unexpected signing method: %s", t.Method.Alg())
		}
		return key, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodRS512.Alg()}),
		jwt.WithIssuer(c.cfg.Issuer),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(5*time.Second),
	)
	if e != nil {
		if errors.Is(e, jwt.ErrTokenExpired) {
			return nil, errs.TokenExpiredError().AppendDetails("student-id 令牌已过期").Seal()
		}
		return nil, errs.InvalidTokenError().AppendDetails("student-id 令牌无效").Seal()
	}
	if !token.Valid {
		return nil, errs.InvalidTokenError().AppendDetails("student-id 令牌无效").Seal()
	}
	if claims.UserID <= 0 {
		return nil, errs.InvalidTokenError().AppendDetails("student-id 令牌缺少用户信息").Seal()
	}
	if claims.TokenType != TokenTypeUser && claims.TokenType != TokenTypeOAuth {
		return nil, errs.InvalidTokenError().AppendDetails("student-id 令牌类型错误").Seal()
	}
	if claims.TokenType == TokenTypeOAuth && strings.TrimSpace(claims.AppID) == "" {
		return nil, errs.InvalidTokenError().AppendDetails("student-id 令牌缺少应用信息").Seal()
	}

	result := &Token{
		UserID:    claims.UserID,
		TokenType: claims.TokenType,
		AppID:     claims.AppID,
		ID:        claims.ID,
		Raw:       raw,
	}
	if claims.ExpiresAt != nil {
		result.ExpiresAt = claims.ExpiresAt.Time
	}
	if claims.IssuedAt != nil {
		result.IssuedAt = claims.IssuedAt.Time
	}
	return result, nil
}

// GetContext 读取并校验权限上下文，优先使用 Redis 缓存。
func (c *Client) GetContext(ctx context.Context, token *Token) (*UserContext, *errs.Error) {
	if token == nil || token.Raw == "" {
		return nil, errs.InvalidTokenError().AppendDetails("未提供令牌").Seal()
	}

	cacheKey := claimsCacheKey(token.Raw)
	if cached, err := getCachedContext(ctx, cacheKey); err != nil {
		slog.Warn("Failed to read student-id claims cache", "error", err.Info)
	} else if cached != nil && time.Now().Before(cached.ExpiresAt) {
		if cached.UserID == token.UserID && cached.TokenType == token.TokenType &&
			(token.TokenType != TokenTypeOAuth || cached.AppID == token.AppID) {
			return cached, nil
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.ClaimsURL, nil)
	if err != nil {
		return nil, errs.CreateAndLogInternalError(err, "Failed to create student-id claims request").AppendDetails("student-id 权限获取失败").Seal()
	}
	req.Header.Set("Authorization", "Bearer "+token.Raw)
	req.Header.Set("Accept", "application/json")

	res, err := c.httpClient.Do(req)
	if err != nil {
		slog.Error("Failed to request student-id claims", "error", err, "url", c.cfg.ClaimsURL)
		return nil, errs.ServiceUnavailableError().AppendDetails("student-id 服务不可用").Seal()
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			slog.Warn("Failed to close student-id claims response", "error", err)
		}
	}()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return nil, errs.CreateAndLogInternalError(err, "Failed to read student-id claims response").AppendDetails("student-id 权限获取失败").Seal()
	}

	if res.StatusCode != http.StatusOK {
		if res.StatusCode == http.StatusUnauthorized {
			var info errs.ErrorInfo
			if e := json.Unmarshal(body, &info); e == nil {
				if info.Error == "token_expired" {
					return nil, errs.TokenExpiredError().AppendDetails(info.Details...).Seal()
				}
				if len(info.Details) > 0 {
					return nil, errs.InvalidTokenError().AppendDetails(info.Details...).Seal()
				}
			}
			return nil, errs.InvalidTokenError().AppendDetails("student-id 令牌无效").Seal()
		}
		slog.Error("Unexpected student-id claims status", "status", res.StatusCode, "url", c.cfg.ClaimsURL)
		return nil, errs.ServiceUnavailableError().AppendDetails("student-id 权限获取失败").Seal()
	}

	var response claimsResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, errs.CreateAndLogInternalError(err, "Failed to parse student-id claims response").AppendDetails("student-id 权限解析失败").Seal()
	}
	if response.UserID != token.UserID || response.TokenType != token.TokenType {
		return nil, errs.InvalidTokenError().AppendDetails("student-id 权限响应与令牌不匹配").Seal()
	}
	if token.TokenType == TokenTypeOAuth && response.AppID != token.AppID {
		return nil, errs.InvalidTokenError().AppendDetails("student-id 权限响应与令牌不匹配").Seal()
	}
	if response.Permissions == nil {
		response.Permissions = []string{}
	}

	expiresAt := token.ExpiresAt
	if response.ExpiresAt > 0 {
		expiresAt = time.Unix(response.ExpiresAt, 0)
	}
	result := &UserContext{
		UserID:      response.UserID,
		TokenType:   response.TokenType,
		AppID:       response.AppID,
		Permissions: response.Permissions,
		ExpiresAt:   expiresAt,
	}

	if ttl := c.claimsCacheTTL(result); ttl > 0 {
		if err := setCachedContext(ctx, cacheKey, result, ttl); err != nil {
			slog.Warn("Failed to write student-id claims cache", "error", err.Info)
		}
	}
	return result, nil
}

func (c *Client) claimsCacheTTL(context *UserContext) time.Duration {
	ttl := c.cfg.ClaimsTTL
	if ttl <= 0 {
		return 0
	}
	if !context.ExpiresAt.IsZero() {
		remaining := time.Until(context.ExpiresAt) - 5*time.Second
		if remaining <= 0 {
			return 0
		}
		if remaining < ttl {
			ttl = remaining
		}
	}
	return ttl
}

// claimsCacheKey 只保存令牌哈希，不把原始令牌写入 Redis。
func claimsCacheKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return "filestore:studentid:claims:" + hex.EncodeToString(sum[:])
}

func getCachedContext(ctx context.Context, key string) (*UserContext, *errs.Error) {
	if db.R == nil {
		return nil, nil
	}
	value, found, err := db.GetRedisFound[UserContext](ctx, key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	return value, nil
}

func setCachedContext(ctx context.Context, key string, value *UserContext, ttl time.Duration) *errs.Error {
	if db.R == nil {
		return nil
	}
	return db.SetRedis(ctx, key, value, ttl)
}

// rawClaims 是本地验签需要的 student-id JWT 声明。
type rawClaims struct {
	UserID      int64   `json:"user_id"`
	TokenType   string  `json:"token_type"`
	AppID       string  `json:"app_id"`
	Permissions []int64 `json:"permissions"`
	jwt.RegisteredClaims
}

// claimsResponse 是 /api/v1/auth/claims 的响应。
type claimsResponse struct {
	UserID      int64    `json:"user_id"`
	TokenType   string   `json:"token_type"`
	AppID       string   `json:"app_id"`
	Permissions []string `json:"permissions"`
	ExpiresAt   int64    `json:"exp"`
}

// ---------------------------------------------------------------------------
// JWKS
// ---------------------------------------------------------------------------

// peekHeader 只解码 JWT 头部，读取 kid 与 alg。
func peekHeader(raw string) (kid, alg string, err error) {
	parts := strings.SplitN(raw, ".", 3)
	if len(parts) != 3 {
		return "", "", errors.New("malformed jwt")
	}
	payload, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		return "", "", e
	}
	var header struct {
		Kid string `json:"kid"`
		Alg string `json:"alg"`
	}
	if e := json.Unmarshal(payload, &header); e != nil {
		return "", "", e
	}
	return header.Kid, header.Alg, nil
}

// key 返回 kid 对应的公钥；本地没有该 kid 时按需刷新 JWKS。
func (c *Client) key(ctx context.Context, kid string, allowRefresh bool) (*rsa.PublicKey, *errs.Error) {
	keys, err := c.publicKeys(ctx, false)
	if err != nil {
		return nil, err
	}
	if key, ok := lookupKey(keys, kid); ok {
		return key, nil
	}
	if !allowRefresh {
		return nil, errs.InvalidTokenError().AppendDetails("student-id 令牌签名密钥未找到").Seal()
	}
	keys, err = c.publicKeys(ctx, true)
	if err != nil {
		return nil, err
	}
	if key, ok := lookupKey(keys, kid); ok {
		return key, nil
	}
	return nil, errs.InvalidTokenError().AppendDetails("student-id 令牌签名密钥未找到").Seal()
}

func lookupKey(keys map[string]*rsa.PublicKey, kid string) (*rsa.PublicKey, bool) {
	if key, ok := keys[kid]; ok {
		return key, true
	}
	if kid == "" && len(keys) == 1 {
		for _, key := range keys {
			return key, true
		}
	}
	return nil, false
}

// publicKeys 返回缓存的公钥集；force 为 true 时忽略缓存重新拉取。
func (c *Client) publicKeys(ctx context.Context, force bool) (map[string]*rsa.PublicKey, *errs.Error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !force && c.keys != nil && time.Since(c.fetchedAt) < c.cfg.JWKSTTL {
		return c.keys, nil
	}

	keys, err := c.fetchKeys(ctx)
	if err != nil {
		if c.keys != nil {
			slog.Warn("Failed to refresh student-id JWKS, using cached keys", "error", err.Info)
			return c.keys, nil
		}
		return nil, err
	}
	c.keys = keys
	c.fetchedAt = time.Now()
	return keys, nil
}

func (c *Client) fetchKeys(ctx context.Context) (map[string]*rsa.PublicKey, *errs.Error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.JWKSURL, nil)
	if err != nil {
		return nil, errs.CreateAndLogInternalError(err, "Failed to create student-id JWKS request").AppendDetails("student-id 公钥获取失败").Seal()
	}

	res, err := c.httpClient.Do(req)
	if err != nil {
		slog.Error("Failed to fetch student-id JWKS", "error", err, "url", c.cfg.JWKSURL)
		return nil, errs.ServiceUnavailableError().AppendDetails("student-id 服务不可用").Seal()
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			slog.Warn("Failed to close student-id JWKS response", "error", err)
		}
	}()
	if res.StatusCode != http.StatusOK {
		slog.Error("Unexpected student-id JWKS status", "status", res.StatusCode, "url", c.cfg.JWKSURL)
		return nil, errs.ServiceUnavailableError().AppendDetails("student-id 公钥获取失败").Seal()
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return nil, errs.CreateAndLogInternalError(err, "Failed to read student-id JWKS").AppendDetails("student-id 公钥获取失败").Seal()
	}

	keys, e := parseJWKS(body)
	if e != nil {
		return nil, errs.CreateAndLogInternalError(e, "Failed to parse student-id JWKS").AppendDetails("student-id 公钥解析失败").Seal()
	}
	if len(keys) == 0 {
		return nil, errs.CreateAndLogInternalError(errors.New("empty jwks"), "Empty student-id JWKS").AppendDetails("student-id 公钥集为空").Seal()
	}
	return keys, nil
}

type jwksDoc struct {
	Keys []struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		N   string `json:"n"`
		E   string `json:"e"`
		Alg string `json:"alg"`
		Use string `json:"use"`
	} `json:"keys"`
}

func parseJWKS(body []byte) (map[string]*rsa.PublicKey, error) {
	var doc jwksDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}

	keys := make(map[string]*rsa.PublicKey, len(doc.Keys))
	for _, item := range doc.Keys {
		if item.Kty != "RSA" {
			continue
		}
		if item.Use != "" && item.Use != "sig" {
			continue
		}
		if item.Alg != "" && item.Alg != jwt.SigningMethodRS512.Alg() {
			continue
		}
		key, err := parseRSAPublicKey(item.N, item.E)
		if err != nil {
			slog.Warn("Skipping invalid student-id JWK", "kid", item.Kid, "error", err)
			continue
		}
		keys[item.Kid] = key
	}
	return keys, nil
}

func parseRSAPublicKey(encodedN, encodedE string) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(encodedN)
	if err != nil {
		return nil, fmt.Errorf("decode modulus: %w", err)
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(encodedE)
	if err != nil {
		return nil, fmt.Errorf("decode exponent: %w", err)
	}
	if len(nBytes) == 0 || len(eBytes) == 0 || len(eBytes) > 4 {
		return nil, errors.New("invalid rsa key")
	}

	exponent := 0
	for _, b := range eBytes {
		exponent = exponent<<8 + int(b)
	}
	if exponent < 3 || exponent%2 == 0 {
		return nil, errors.New("invalid rsa exponent")
	}

	modulus := new(big.Int).SetBytes(nBytes)
	if modulus.Sign() <= 0 {
		return nil, errors.New("invalid rsa modulus")
	}
	return &rsa.PublicKey{N: modulus, E: exponent}, nil
}
