package file

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"ffhub-filestore/internal/api/dto"
	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/model"
	"ffhub-filestore/internal/service/filemeta"
	"ffhub-filestore/internal/validation"
)

// ---------------------------------------------------------------------------
// 管理端按 slug 前缀列出
// ---------------------------------------------------------------------------

func adminListFilesHandler(c *gin.Context) *errs.Error {
	prefix, err := validation.NormalizePrefix(c.DefaultQuery("prefix", "/"))
	if err != nil {
		return errs.BadRequestError().AppendDetails("无效的 Slug 前缀")
	}

	recursive, err := parseBoolQuery(c, "recursive", false)
	if err != nil {
		return errs.BadRequestError().AppendDetails("无效的 recursive")
	}

	var managed *bool
	if raw := strings.TrimSpace(c.Query("managed")); raw != "" {
		value, parseErr := strconv.ParseBool(raw)
		if parseErr != nil {
			return errs.BadRequestError().AppendDetails("无效的 managed")
		}
		managed = &value
	}

	var visibility model.FileVisibility
	if raw := strings.TrimSpace(c.Query("visibility")); raw != "" {
		value, parseErr := validation.ParseVisibility(raw)
		if parseErr != nil {
			return errs.BadRequestError().AppendDetails("无效的 visibility")
		}
		visibility = value
	}

	var userID *int64
	if raw := strings.TrimSpace(c.Query("user_id")); raw != "" {
		value, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || value <= 0 {
			return errs.BadRequestError().AppendDetails("无效的 user_id")
		}
		userID = &value
	}

	limit, offset := parsePagination(c)
	files, children, count, listErr := filemeta.ListFilesByPrefix(
		c.Request.Context(), prefix, recursive, managed, visibility, userID, limit, offset,
	)
	if listErr != nil {
		return listErr
	}

	data := make([]dto.AdminFile, 0, len(files))
	for _, meta := range files {
		data = append(data, dto.AdminFileJSON(meta))
	}

	c.JSON(http.StatusOK, gin.H{
		"prefix":   prefix,
		"count":    count,
		"data":     data,
		"children": children,
	})
	return nil
}

func parseBoolQuery(c *gin.Context, key string, defaultValue bool) (bool, error) {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return defaultValue, nil
	}
	return strconv.ParseBool(raw)
}
