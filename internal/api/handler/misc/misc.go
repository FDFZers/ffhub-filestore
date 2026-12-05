package misc

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"ffhub-filestore/internal/platform/cfg"
)

func InitPublicRoutes(api *gin.RouterGroup) {
	api.GET("/", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"message": "欢迎来到 FDFZHub File Store，寻宝而来的收藏家！",
		})
	})

	api.GET("/version", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"commit":     cfg.Commit,
			"build_time": cfg.BuildTime,
			"is_prod":    cfg.IsProd,
		})
	})
}

func InitInternalRoutes(internal *gin.RouterGroup) {
	internal.GET("/", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"message": "你来这里做什么？！",
		})
	})
}
