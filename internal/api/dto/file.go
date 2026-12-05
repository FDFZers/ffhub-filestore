package dto

import (
	"time"

	"github.com/guregu/null/v6"

	"ffhub-filestore/internal/model"
)

// UserFile 是用户/OAuth 视角的文件元数据。
type UserFile struct {
	ID          int64                `json:"id"`
	Slug        string               `json:"slug"`
	Filename    string               `json:"filename"`
	Description string               `json:"description"`
	ContentType string               `json:"content_type"`
	SizeBytes   int64                `json:"size_bytes"`
	Visibility  model.FileVisibility `json:"visibility,omitempty"`
	UserID      null.Int64           `json:"user_id"`
	CreatedAt   time.Time            `json:"created_at"`
	UpdatedAt   time.Time            `json:"updated_at"`
}

// UserFileInfo 是用户/OAuth 视角的文件信息，包含封禁信息。
type UserFileInfo struct {
	ID          int64                `json:"id"`
	Slug        string               `json:"slug"`
	Filename    string               `json:"filename"`
	Description string               `json:"description"`
	ContentType string               `json:"content_type"`
	SizeBytes   int64                `json:"size_bytes"`
	Visibility  model.FileVisibility `json:"visibility,omitempty"`
	UserID      null.Int64           `json:"user_id"`
	Banned      bool                 `json:"banned"`
	CreatedAt   time.Time            `json:"created_at"`
	UpdatedAt   time.Time            `json:"updated_at"`
	Ban         *model.FileBan       `json:"ban"`
}

// FullFileInfo 是管理端/managed HMAC 视角的完整文件信息。
type FullFileInfo struct {
	ID          int64                `json:"id"`
	Slug        string               `json:"slug"`
	SHA512      string               `json:"sha512"`
	Filename    string               `json:"filename"`
	Description string               `json:"description"`
	ContentType string               `json:"content_type"`
	SizeBytes   int64                `json:"size_bytes"`
	Visibility  model.FileVisibility `json:"visibility,omitempty"`
	UserID      null.Int64           `json:"user_id"`
	AppID       null.Int64           `json:"app_id"`
	Managed     bool                 `json:"managed"`
	Banned      bool                 `json:"banned"`
	CreatedAt   time.Time            `json:"created_at"`
	UpdatedAt   time.Time            `json:"updated_at"`
	Ban         *model.FileBan       `json:"ban"`
}

// AdminFile 是管理端列表/修改返回的文件元数据。
type AdminFile struct {
	ID          int64                `json:"id"`
	Slug        string               `json:"slug"`
	SHA512      string               `json:"sha512"`
	Filename    string               `json:"filename"`
	Description string               `json:"description"`
	ContentType string               `json:"content_type"`
	SizeBytes   int64                `json:"size_bytes"`
	Visibility  model.FileVisibility `json:"visibility,omitempty"`
	UserID      null.Int64           `json:"user_id"`
	AppID       null.Int64           `json:"app_id"`
	Managed     bool                 `json:"managed"`
	CreatedAt   time.Time            `json:"created_at"`
	UpdatedAt   time.Time            `json:"updated_at"`
}

// UserFileJSON 构造用户视角的文件元数据。
func UserFileJSON(meta *model.FileMetadata) UserFile {
	return UserFile{
		ID:          meta.ID,
		Slug:        meta.Slug,
		Filename:    meta.Filename,
		Description: meta.Description,
		ContentType: meta.ContentType,
		SizeBytes:   meta.SizeBytes,
		Visibility:  meta.Visibility,
		UserID:      meta.UserID,
		CreatedAt:   meta.CreatedAt,
		UpdatedAt:   meta.UpdatedAt,
	}
}

// UserFileInfoJSON 构造用户视角的文件信息。
func UserFileInfoJSON(meta *model.FileMetadata, ban *model.FileBan) UserFileInfo {
	return UserFileInfo{
		ID:          meta.ID,
		Slug:        meta.Slug,
		Filename:    meta.Filename,
		Description: meta.Description,
		ContentType: meta.ContentType,
		SizeBytes:   meta.SizeBytes,
		Visibility:  meta.Visibility,
		UserID:      meta.UserID,
		Banned:      ban != nil,
		CreatedAt:   meta.CreatedAt,
		UpdatedAt:   meta.UpdatedAt,
		Ban:         ban,
	}
}

// FullFileInfoJSON 构造完整文件信息。
func FullFileInfoJSON(meta *model.FileMetadata, ban *model.FileBan) FullFileInfo {
	return FullFileInfo{
		ID:          meta.ID,
		Slug:        meta.Slug,
		SHA512:      meta.SHA512,
		Filename:    meta.Filename,
		Description: meta.Description,
		ContentType: meta.ContentType,
		SizeBytes:   meta.SizeBytes,
		Visibility:  meta.Visibility,
		UserID:      meta.UserID,
		AppID:       meta.AppID,
		Managed:     meta.Managed,
		Banned:      ban != nil,
		CreatedAt:   meta.CreatedAt,
		UpdatedAt:   meta.UpdatedAt,
		Ban:         ban,
	}
}

// AdminFileJSON 构造管理端文件元数据。
func AdminFileJSON(meta *model.FileMetadata) AdminFile {
	return AdminFile{
		ID:          meta.ID,
		Slug:        meta.Slug,
		SHA512:      meta.SHA512,
		Filename:    meta.Filename,
		Description: meta.Description,
		ContentType: meta.ContentType,
		SizeBytes:   meta.SizeBytes,
		Visibility:  meta.Visibility,
		UserID:      meta.UserID,
		AppID:       meta.AppID,
		Managed:     meta.Managed,
		CreatedAt:   meta.CreatedAt,
		UpdatedAt:   meta.UpdatedAt,
	}
}
