package storage

import (
	"fmt"
	"os"
	"path/filepath"

	"ffhub-filestore/internal/platform/cfg"
)

var StorageDir = "./storage"
var FileDir = filepath.Join(StorageDir, "files")

func EnsureDir() error {
	if err := os.MkdirAll(FileDir, 0o755); err != nil {
		return fmt.Errorf("storage: create dir: %w", err)
	}
	return nil
}

// EnsureUploadDir 创建用户上传使用的临时目录。
func EnsureUploadDir() error {
	if err := os.MkdirAll(cfg.C.UploadDir, 0o755); err != nil {
		return fmt.Errorf("storage: create upload dir: %w", err)
	}
	return nil
}

func FilePath(sha512 string) string {
	return filepath.Join(FileDir, sha512[:2], sha512)
}
