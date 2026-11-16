package file

import (
	"bytes"
	"encoding/json/v2"
	"mime"
	"net/http"
	"strings"

	"ffhub-filestore/internal/errs"
	"ffhub-filestore/internal/service/filemeta"
	fileutils "ffhub-filestore/internal/util/file"
	"ffhub-filestore/internal/util/handling"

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

func updateFileMetaHandler(c *gin.Context) *errs.Error {
	slug := pathSlug(c)
	if !strings.HasPrefix(slug, "/") {
		return errs.BadRequestError().AppendDetails("无效的 Slug")
	}

	var req updateFileReq
	if err := handling.BindJSON(c, &req); err != nil {
		return err
	}

	ctx := c.Request.Context()
	meta, err := filemeta.GetFileMetaBySlug(ctx, slug)
	if err != nil {
		return err
	}

	oldSHA512 := meta.SHA512

	if req.NewSlug.Present {
		if req.NewSlug.Null || !strings.HasPrefix(req.NewSlug.Value, "/") {
			return errs.BadRequestError().AppendDetails("无效的新 Slug")
		}
		meta.Slug = req.NewSlug.Value
	}

	if req.Filename.Present {
		if req.Filename.Null {
			return errs.BadRequestError().AppendDetails("无效的文件名")
		}
		meta.Filename = req.Filename.Value
	}

	if req.Description.Present {
		if req.Description.Null {
			return errs.BadRequestError().AppendDetails("无效的文件描述")
		}
		meta.Description = req.Description.Value
	}

	if req.ContentType.Present {
		if req.ContentType.Null {
			return errs.BadRequestError().AppendDetails("无效的内容类型")
		}
		if _, _, parseErr := mime.ParseMediaType(req.ContentType.Value); parseErr != nil {
			return errs.BadRequestError().AppendDetails("无效的内容类型")
		}
		meta.ContentType = req.ContentType.Value
	}

	if req.SHA512.Present {
		if req.SHA512.Null || !fileutils.ValidSHA512(req.SHA512.Value) {
			return errs.BadRequestError().AppendDetails("无效的 SHA512")
		}
		exists, statErr := fileutils.BlobExists(req.SHA512.Value)
		if statErr != nil {
			return errs.CreateAndLogInternalError(statErr, "Failed to stat blob", "sha512", req.SHA512.Value).
				AppendDetails("文件读取失败")
		}
		if !exists {
			return errs.NotFoundError().AppendDetails("目标文件不存在")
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
		return err
	}

	if oldSHA512 != meta.SHA512 {
		fileutils.RemoveOrphanBlob(oldSHA512)
	}

	c.JSON(http.StatusOK, meta)
	return nil
}

func deleteFileHandler(c *gin.Context) *errs.Error {
	slug := pathSlug(c)
	if !strings.HasPrefix(slug, "/") {
		return errs.BadRequestError().AppendDetails("无效的 Slug")
	}

	ctx := c.Request.Context()
	meta, err := filemeta.GetFileMetaBySlug(ctx, slug)
	if err != nil {
		return err
	}

	if err := filemeta.DeleteFileMeta(ctx, meta.ID); err != nil {
		return err
	}

	fileutils.RemoveOrphanBlob(meta.SHA512)

	handling.RespondOK(c)
	return nil
}
