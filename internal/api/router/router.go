package router

import (
	"ffhub-filestore/internal/errs"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"

	"ffhub-filestore/internal/api/handler/file"
	"ffhub-filestore/internal/api/handler/healthcheck"
	"ffhub-filestore/internal/api/handler/misc"
	"ffhub-filestore/internal/api/handler/upload"
	"ffhub-filestore/internal/api/middleware"
	"ffhub-filestore/internal/platform/cfg"
)

func InitPublicRouter(r *gin.Engine) {
	r.Use(cors.New(cors.Config{
		AllowAllOrigins: true,
		AllowMethods:    []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"},
		AllowHeaders:    []string{"Origin", "Content-Length", "Content-Type", "Authorization"},
		MaxAge:          12 * time.Hour,
	}))

	api := r.Group("/api/v1", middleware.DefaultLimitSize())
	misc.InitPublicRoutes(api)
	file.InitPublicRoutes(api)
	file.InitUserRoutes(api)
}

func InitInternalRouter(r *gin.Engine) {
	r.Use(cors.New(cors.Config{
		AllowOriginFunc: func(origin string) bool {
			if origin == "https://fdfz.top" {
				return true
			}
			if !cfg.IsProd && (strings.HasPrefix(origin, "http://localhost:") ||
				origin == "http://localhost" ||
				strings.HasPrefix(origin, "http://127.0.0.1:") ||
				origin == "http://127.0.0.1") {
				return true
			}
			return strings.HasPrefix(origin, "https://") && strings.HasSuffix(origin, ".fdfz.top")
		},
		AllowMethods: []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"},
		AllowHeaders: []string{"Origin", "Content-Length", "Content-Type", "Authorization"},
		MaxAge:       12 * time.Hour,
	}))

	internal := r.Group("/api/internal", middleware.DefaultLimitSize())
	misc.InitInternalRoutes(internal)
	upload.InitRoutes(internal)
	file.InitInternalRoutes(internal)
	file.InitAdminRoutes(internal)

	r.NoRoute(func(c *gin.Context) {
		c.JSON(404, errs.ErrorInfo{Error: "not_found"})
	})
}

func InitHealthCheckRouter(r *gin.Engine) {
	healthcheck.RegisterHealthCheckRoutes(r)
}
