package fileutils

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"ffhub-filestore/internal/service/filemeta"
	"ffhub-filestore/internal/service/storage"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const sha512Size = sha512.Size

// CopyFile 复制 src 到 dst：先写入同目录的临时文件，成功后再原子重命名，避免产生半成品 dst。
// 任一步失败都会清理临时文件；不保留源文件的权限位。
func CopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func(in *os.File) {
		err := in.Close()
		if err != nil {
			slog.Warn("Failed to close file", "error", err)
		}
	}(in)

	// 在目标目录创建临时文件，保证后续 rename 不跨文件系统
	out, err := os.CreateTemp(filepath.Dir(dst), ".dst-*")
	if err != nil {
		return err
	}
	tmpOut := out.Name()

	removeTemp := func() {
		if err := os.Remove(tmpOut); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("Failed to remove temp file", "error", err)
		}
	}
	abort := func(op string, err error) error {
		if e := out.Close(); e != nil {
			slog.Warn("Failed to close temp file", "error", e)
		}
		removeTemp()
		return fmt.Errorf("%s: %w", op, err)
	}

	// 复制内容，失败时关闭并删除临时文件
	if _, err := io.Copy(out, in); err != nil {
		return abort("copy", err)
	}
	// 落盘，避免断电后文件名可见但内容为空
	if err := out.Sync(); err != nil {
		return abort("sync", err)
	}
	if err := out.Close(); err != nil {
		removeTemp()
		return fmt.Errorf("close: %w", err)
	}
	if err := os.Rename(tmpOut, dst); err != nil {
		removeTemp()
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// MoveFile 优先用 rename 移动文件；rename 失败（如跨文件系统）时退化为复制后删除源文件。
// 注意：删除源文件失败只记录日志，不影响返回值。
func MoveFile(src, dst string) error {
	if err := os.Rename(src, dst); err != nil {
		if err := CopyFile(src, dst); err != nil {
			return fmt.Errorf("copy to dst: %w", err)
		}
		if err := os.Remove(src); err != nil {
			slog.Warn("Failed to remove temp file", "error", err)
		}
	}
	return nil
}

func ComputeSHA512(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func(f *os.File) {
		err := f.Close()
		if err != nil {
			slog.Warn("Failed to close file", "error", err)
		}
	}(f)

	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func DetectContentType(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func(f *os.File) {
		err := f.Close()
		if err != nil {
			slog.Warn("Failed to close file", "error", err)
		}
	}(f)

	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	return http.DetectContentType(head[:n]), nil
}

func ValidSHA512(sha512 string) bool {
	if len(sha512) != 2*sha512Size {
		return false
	}
	_, err := hex.DecodeString(sha512)
	return err == nil
}

func BlobExists(sha512 string) (bool, error) {
	if !ValidSHA512(sha512) {
		return false, nil
	}
	if _, err := os.Stat(storage.FilePath(sha512)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func RemoveOrphanBlob(sha512 string) {
	if !ValidSHA512(sha512) {
		return
	}
	path := storage.FilePath(sha512)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	referenced, err := filemeta.CheckSHA512Exists(ctx, sha512)
	if err != nil {
		slog.Warn("Failed to check blob reference", "error", err, "sha512", sha512)
		return
	}
	if referenced {
		return
	}

	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("Failed to remove orphan blob", "error", err, "sha512", sha512)
	}
}

func SafeJoin(base, rel string) (string, error) {
	if rel == "" {
		return "", errors.New("empty path")
	}
	if strings.ContainsRune(rel, 0) {
		return "", errors.New("NUL byte in path")
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") ||
		(len(rel) >= 2 && rel[1] == ':') {
		return "", errors.New("absolute path not allowed")
	}

	cleanBase, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(cleanBase, filepath.FromSlash(rel))
	cleanJoined, err := filepath.Abs(joined)
	if err != nil {
		return "", err
	}

	relCheck, err := filepath.Rel(cleanBase, cleanJoined)
	if err != nil || relCheck == ".." ||
		strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes base directory")
	}
	return cleanJoined, nil
}

func ResolveUploadPath(uploadDir, filePath string) (string, error) {
	if filePath == "" {
		return "", errors.New("empty path")
	}
	cleaned := path.Clean(filePath)
	rel := strings.TrimPrefix(cleaned, "uploads/")
	if rel == "" || rel == "." {
		return "", errors.New("empty file name")
	}
	return SafeJoin(uploadDir, rel)
}
