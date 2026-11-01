package router

import (
	"ffhub-filestore/internal/handler/file"
	"ffhub-filestore/internal/handler/healthcheck"
	"ffhub-filestore/internal/handler/misc"
	"ffhub-filestore/internal/handler/upload"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

func InitPublicRouter(r *gin.Engine) {
	r.Use(cors.New(cors.Config{
		AllowAllOrigins: true,
		AllowMethods:    []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"},
		AllowHeaders:    []string{"Origin", "Content-Length", "Content-Type", "Authorization"},
		MaxAge:          12 * time.Hour,
	}))

	api := r.Group("/api/v1")
	misc.InitPublicRoutes(api)
	file.InitPublicRoutes(api)
}

func InitInternalRouter(r *gin.Engine) {
	internal := r.Group("/api/internal")
	upload.InitRoutes(internal)
	file.InitInternalRoutes(internal)
}

func InitHealthCheckRouter(r *gin.Engine) {
	healthcheck.RegisterHealthCheckRoutes(r)
}
