package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"github.com/lmittmann/tint"
	sloggin "github.com/samber/slog-gin"

	"ffhub-filestore/internal/api/router"
	"ffhub-filestore/internal/platform/cfg"
	"ffhub-filestore/internal/platform/db"
	"ffhub-filestore/internal/platform/storage"
	"ffhub-filestore/internal/service/studentid"
)

func main() {
	// 初始化日志记录器
	var logger *slog.Logger

	if cfg.IsProd {
		logger = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		}))
		gin.SetMode(gin.ReleaseMode)
	} else {
		logger = slog.New(tint.NewTextHandler(os.Stdout, &tint.Options{
			Level:      slog.LevelDebug,
			TimeFormat: "2006-01-02 15:04:05",
			NoColor:    false,
		}))
	}

	slog.SetDefault(logger)

	slog.Info("Starting filestore backend", "commit", cfg.Commit, "build_time", cfg.BuildTime, "is_prod", cfg.IsProd)

	// 读取 .env
	if !cfg.IsProd {
		if err := godotenv.Load(); err != nil {
			slog.Warn("Error loading .env file", "error", err)
		}
	}

	// 加载环境变量
	if err := cfg.LoadConfig(); err != nil {
		slog.Error("Error loading config", "error", err)
		os.Exit(1)
	}

	// 初始化 student-id 客户端（JWKS/claims 在首次使用时拉取）。
	studentid.Init()

	// 初始化存储目录
	if err := storage.EnsureDir(); err != nil {
		slog.Error("Error initializing storage directory", "error", err)
		os.Exit(1)
	}
	if err := storage.EnsureUploadDir(); err != nil {
		slog.Error("Error initializing upload directory", "error", err)
		os.Exit(1)
	}

	// 初始化数据库
	pdb, err := db.NewDB()
	if err != nil {
		slog.Error("Error initializing PostgreSQL database", "error", err)
		os.Exit(1)
	}
	slog.Info("PostgreSQL database initialized")

	rdb, err := db.NewRDB()
	if err != nil {
		slog.Error("Error initializing Redis database", "error", err)
		os.Exit(1)
	}
	slog.Info("Redis database initialized")

	db.R = &db.Repo{
		PDB: pdb,
		RDB: rdb,
	}

	// 运行数据库迁移
	if err := db.RunMigrations(); err != nil {
		slog.Error("Error running database migrations", "error", err)
		os.Exit(1)
	}
	slog.Info("Database migrations completed")

	// 公网服务
	publicR := gin.New()
	publicR.Use(sloggin.New(logger))
	router.InitPublicRouter(publicR)

	// 内网服务
	internalR := gin.New()
	internalR.Use(sloggin.New(logger))
	_ = internalR.SetTrustedProxies(nil)
	router.InitInternalRouter(internalR)

	// Docker 健康检查
	healthcheckR := gin.New()
	_ = healthcheckR.SetTrustedProxies(nil)
	router.InitHealthCheckRouter(healthcheckR)

	if proxies := cfg.C.TrustedProxies; len(proxies) > 0 {
		if err := publicR.SetTrustedProxies(proxies); err != nil {
			slog.Error("Error setting trusted proxies", "error", err)
		}
		if err := internalR.SetTrustedProxies(proxies); err != nil {
			slog.Error("Error setting internal trusted proxies", "error", err)
		}
	} else {
		if err := publicR.SetTrustedProxies(nil); err != nil {
			slog.Error("Error setting trusted proxies", "error", err)
		}
		if err := internalR.SetTrustedProxies(nil); err != nil {
			slog.Error("Error setting internal trusted proxies", "error", err)
		}
	}

	publicSrv := &http.Server{
		Addr:    ":11410",
		Handler: publicR,
	}

	internalSrv := &http.Server{
		Addr:    ":11411",
		Handler: internalR,
	}

	healthcheckSrv := &http.Server{
		Addr:    ":8080",
		Handler: healthcheckR,
	}

	go func() {
		slog.Info("Starting public server on port 11410")
		if err := publicSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("Public server startup failed", "error", err)
			os.Exit(1)
		}
	}()

	go func() {
		slog.Info("Starting internal server on 11411")
		if err := internalSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("Internal server startup failed", "error", err)
			os.Exit(1)
		}
	}()

	if cfg.IsProd {
		go func() {
			slog.Info("Starting healthcheck server on port 8080")
			if err := healthcheckSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("Healthcheck server startup failed", "error", err)
			}
		}()
	}

	// 优雅关闭服务器
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	slog.Info("Filestore backend shutting down")

	slog.Info("Waiting for active connections to close")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := publicSrv.Shutdown(ctx); err != nil {
		slog.Error("Error shutting down public server", "error", err)
	}
	if err := internalSrv.Shutdown(ctx); err != nil {
		slog.Error("Error shutting down internal server", "error", err)
	}
	slog.Info("Server shutdown completed")

	if err := healthcheckSrv.Shutdown(ctx); err != nil {
		slog.Error("Error shutting down healthcheck server", "error", err)
	}
	slog.Info("Healthcheck server shutdown completed")

	pdb.Close()
	slog.Info("PostgreSQL database connection pool closed")

	if err := rdb.Close(); err != nil {
		slog.Error("Error closing Redis connection pool", "error", err)
	}
	slog.Info("Redis database connection pool closed")

	slog.Info("Server exited gracefully")
}
