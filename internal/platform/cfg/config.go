package cfg

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var C *Config

type Config struct {
	PostgresURL    string
	RedisURL       string
	HMACSecret     string
	HMACWindow     time.Duration
	TrustedProxies []string
	SharedDir      string
	UploadDir      string

	// student-id 用户/OAuth 令牌校验与权限解析。
	StudentIDAPIBaseURL string
	StudentIDIssuer     string
	StudentIDJWKSURL    string
	StudentIDClaimsURL  string
	StudentIDTimeout    time.Duration
	StudentIDJWKSTTL    time.Duration
	StudentIDClaimsTTL  time.Duration

	// 用户上传文件的固定 slug 前缀，例如 /uploads。
	UserFileSlugPrefix string
}

func LoadConfig() error {
	cfg := &Config{}
	var err error

	if cfg.PostgresURL, err = requireEnv("POSTGRESQL_URL"); err != nil {
		return err
	}
	if cfg.RedisURL, err = requireEnv("REDIS_URL"); err != nil {
		return err
	}

	cfg.SharedDir = env("SHARED_DIR", "./shared")
	cfg.UploadDir = env("UPLOAD_DIR", filepath.Join(cfg.SharedDir, "uploads"))

	if cfg.HMACSecret, err = requireEnv("HMAC_SECRET"); err != nil {
		return err
	} else if len(cfg.HMACSecret) == 0 {
		return fmt.Errorf("HMAC secret not set")
	}

	cfg.HMACWindow = envDur("HMAC_WINDOW", 5*time.Minute)
	if cfg.HMACWindow <= 0 {
		return fmt.Errorf("HMAC window must be positive")
	}

	cfg.StudentIDAPIBaseURL = strings.TrimRight(env("STUDENT_ID_API_BASE_URL", "https://student-id.fdfz.top"), "/")
	cfg.StudentIDIssuer = env("STUDENT_ID_ISSUER", "fdfz-student-id")
	cfg.StudentIDJWKSURL = env("STUDENT_ID_JWKS_URL", cfg.StudentIDAPIBaseURL+"/api/v1/auth/jwks")
	cfg.StudentIDClaimsURL = env("STUDENT_ID_CLAIMS_URL", cfg.StudentIDAPIBaseURL+"/api/v1/auth/claims")
	cfg.StudentIDTimeout = envDur("STUDENT_ID_TIMEOUT", 10*time.Second)
	cfg.StudentIDJWKSTTL = envDur("STUDENT_ID_JWKS_TTL", 10*time.Minute)
	cfg.StudentIDClaimsTTL = envDur("STUDENT_ID_CLAIMS_TTL", time.Minute)
	for name, d := range map[string]time.Duration{
		"STUDENT_ID_TIMEOUT":    cfg.StudentIDTimeout,
		"STUDENT_ID_JWKS_TTL":   cfg.StudentIDJWKSTTL,
		"STUDENT_ID_CLAIMS_TTL": cfg.StudentIDClaimsTTL,
	} {
		if d <= 0 {
			return fmt.Errorf("load env: %s must be positive", name)
		}
	}
	if cfg.StudentIDAPIBaseURL == "" {
		return fmt.Errorf("load env: STUDENT_ID_API_BASE_URL must not be empty")
	}

	cfg.UserFileSlugPrefix = strings.TrimRight(env("USER_FILE_SLUG_PREFIX", "/uploads"), "/")
	if cfg.UserFileSlugPrefix == "" || !strings.HasPrefix(cfg.UserFileSlugPrefix, "/") {
		return fmt.Errorf("load env: USER_FILE_SLUG_PREFIX must start with '/'")
	}

	for p := range strings.SplitSeq(env("TRUSTED_PROXIES", ""), ",") {
		if p = strings.TrimSpace(p); p != "" {
			cfg.TrustedProxies = append(cfg.TrustedProxies, p)
		}
	}

	C = cfg
	return nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func requireEnv(key string) (string, error) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return "", fmt.Errorf("load env: %s is required", key)
	}
	return v, nil
}
