package file

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/http"
	"strings"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/service/filemeta"
	fileutils "ffhub-filestore/internal/util/file"

	"github.com/gin-gonic/gin"
	"github.com/guregu/null/v6"
)

// Optional 区分 JSON 字段「未提供」与「显式 null」：
type Optional[T any] struct {
	Present bool
	Null    bool
	Value   T
}

func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	o.Present = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		o.Null = true
		var zero T
		o.Value = zero
		return nil
	}
	return json.Unmarshal(trimmed, &o.Value)
}

type updateFileReq struct {
	NewSlug     Optional[string] `json:"new_slug"`
	Filename    Optional[string] `json:"filename"`
	Description Optional[string] `json:"description"`
	ContentType Optional[string] `json:"content_type"`
	SHA512      Optional[string] `json:"sha512"`
	UserID      Optional[int64]  `json:"user_id"`
	AppID       Optional[int64]  `json:"app_id"`
}

func updateFileMetaHandler(c *gin.Context) {
	slug := pathSlug(c)
	if !strings.HasPrefix(slug, "/") {
		errs.BadRequestError().AppendDetails("无效的 Slug", "文件数据修改失败").Respond(c)
		return
	}

	var req updateFileReq
	if err := c.ShouldBindJSON(&req); err != nil {
		errs.BadRequestError().AppendDetails("请求解析失败", "文件数据修改失败").Respond(c)
		return
	}

	ctx := c.Request.Context()
	meta, err := filemeta.GetFileMetaBySlug(ctx, slug)
	if err != nil {
		err.AppendDetails("文件数据修改失败").Respond(c)
		return
	}

	fail := func(e *errs.Error) {
		e.AppendDetails("文件数据修改失败").Respond(c)
	}

	oldSHA512 := meta.SHA512

	if req.NewSlug.Present {
		if req.NewSlug.Null || !strings.HasPrefix(req.NewSlug.Value, "/") {
			fail(errs.BadRequestError().AppendDetails("无效的新 Slug"))
			return
		}
		meta.Slug = req.NewSlug.Value
	}

	if req.Filename.Present {
		if req.Filename.Null {
			fail(errs.BadRequestError().AppendDetails("无效的文件名"))
			return
		}
		meta.Filename = req.Filename.Value
	}

	if req.Description.Present {
		if req.Description.Null {
			fail(errs.BadRequestError().AppendDetails("无效的文件描述"))
			return
		}
		meta.Description = req.Description.Value
	}

	if req.ContentType.Present {
		if req.ContentType.Null {
			fail(errs.BadRequestError().AppendDetails("无效的内容类型"))
			return
		}
		if _, _, parseErr := mime.ParseMediaType(req.ContentType.Value); parseErr != nil {
			fail(errs.BadRequestError().AppendDetails("无效的内容类型"))
			return
		}
		meta.ContentType = req.ContentType.Value
	}

	if req.SHA512.Present {
		if req.SHA512.Null || !fileutils.ValidSHA512(req.SHA512.Value) {
			fail(errs.BadRequestError().AppendDetails("无效的 SHA512"))
			return
		}
		exists, statErr := fileutils.BlobExists(req.SHA512.Value)
		if statErr != nil {
			errs.CreateAndLogInternalError(statErr, "Failed to stat blob", "sha512", req.SHA512.Value).
				AppendDetails("文件数据修改失败").Respond(c)
			return
		}
		if !exists {
			fail(errs.NotFoundError().AppendDetails("目标文件不存在"))
			return
		}
		meta.SHA512 = req.SHA512.Value
	}

	if req.UserID.Present {
		if req.UserID.Null {
			meta.UserID = null.Int64{}
		} else {
			meta.UserID = null.IntFrom(req.UserID.Value)
		}
	}

	if req.AppID.Present {
		if req.AppID.Null {
			meta.AppID = null.Int64{}
		} else {
			meta.AppID = null.IntFrom(req.AppID.Value)
		}
	}

	if err := filemeta.UpdateFileMeta(ctx, meta); err != nil {
		err.AppendDetails("文件数据修改失败").Respond(c)
		return
	}

	if oldSHA512 != meta.SHA512 {
		fileutils.RemoveOrphanBlob(oldSHA512)
	}

	c.JSON(http.StatusOK, meta)
}

func deleteFileHandler(c *gin.Context) {
	slug := pathSlug(c)
	if !strings.HasPrefix(slug, "/") {
		errs.BadRequestError().AppendDetails("无效的 Slug", "文件删除失败").Respond(c)
		return
	}

	ctx := c.Request.Context()
	meta, err := filemeta.GetFileMetaBySlug(ctx, slug)
	if err != nil {
		err.AppendDetails("文件删除失败").Respond(c)
		return
	}

	if err := filemeta.DeleteFileMeta(ctx, meta.ID); err != nil {
		err.AppendDetails("文件删除失败").Respond(c)
		return
	}

	fileutils.RemoveOrphanBlob(meta.SHA512)

	c.JSON(http.StatusOK, gin.H{})
}
