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
