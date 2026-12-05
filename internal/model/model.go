//go:generate go tool go-enum --names --values --marshal --sql
package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/guregu/null/v6"
)

// ENUM(upload, download)
type TokenType string

// FileVisibility 是 unmanaged 文件的可见性。
// managed 文件没有可见性概念，数据库中为 NULL，Go 侧对应空字符串。
type FileVisibility string

const (
	FileVisibilityPublic  FileVisibility = "public"
	FileVisibilityPrivate FileVisibility = "private"
)

// IsValid 判断可见性取值是否合法。
func (v FileVisibility) IsValid() bool {
	return v == FileVisibilityPublic || v == FileVisibilityPrivate
}

// ParseFileVisibility 解析可见性字符串。
func ParseFileVisibility(v string) (FileVisibility, error) {
	visibility := FileVisibility(v)
	if !visibility.IsValid() {
		return "", fmt.Errorf("invalid file visibility %q", v)
	}
	return visibility, nil
}

// Scan 实现 sql.Scanner，兼容数据库中的 NULL/空串（managed 文件）。
func (v *FileVisibility) Scan(value any) error {
	switch item := value.(type) {
	case nil:
		*v = ""
		return nil
	case string:
		*v = FileVisibility(item)
		return nil
	case []byte:
		*v = FileVisibility(item)
		return nil
	default:
		return errors.New("invalid type for FileVisibility")
	}
}

// Value 实现 driver.Valuer；空串将由 SQL 的 NULLIF 转成 NULL。
func (v FileVisibility) Value() (driver.Value, error) {
	return string(v), nil
}

type FileMetadata struct {
	ID          int64          `json:"id" db:"id"`
	Slug        string         `json:"slug" db:"slug"`
	SHA512      string         `json:"sha512" db:"sha512"`
	Filename    string         `json:"filename" db:"filename"`
	Description string         `json:"description" db:"description"`
	ContentType string         `json:"content_type" db:"content_type"`
	UserID      null.Int64     `json:"user_id" db:"user_id"`
	AppID       null.Int64     `json:"app_id" db:"app_id"`
	Managed     bool           `json:"managed" db:"managed"`
	Visibility  FileVisibility `json:"visibility,omitempty" db:"visibility"`
	SizeBytes   int64          `json:"size_bytes" db:"size_bytes"`
	CreatedAt   time.Time      `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at" db:"updated_at"`
}

type FileBan struct {
	ID       int64      `json:"id"`
	FileID   int64      `json:"file_id"`
	UserID   null.Int64 `json:"user_id"`
	Comment  string     `json:"comment"`
	BannedAt time.Time  `json:"banned_at"`
}
