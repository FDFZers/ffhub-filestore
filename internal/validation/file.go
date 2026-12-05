package validation

import (
	"errors"
	"mime"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"ffhub-filestore/internal/model"
)

const (
	maxSlugLength        = 512
	maxFilenameRunes     = 255
	maxDescriptionRunes  = 2000
	maxContentTypeLength = 255
)

// ValidateSlug 校验文件 slug：以 / 开头、无空段、无 . / .. 段、无控制字符。
func ValidateSlug(slug string) error {
	if slug == "" || !strings.HasPrefix(slug, "/") {
		return errors.New("slug must start with /")
	}
	if len(slug) > maxSlugLength {
		return errors.New("slug too long")
	}
	if slug == "/" {
		return errors.New("slug must not be root")
	}
	if strings.HasSuffix(slug, "/") || strings.Contains(slug, "//") {
		return errors.New("slug has empty segment")
	}
	for _, r := range slug {
		if r == 0 || unicode.IsControl(r) {
			return errors.New("slug contains control character")
		}
	}
	for _, segment := range strings.Split(strings.TrimPrefix(slug, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." {
			return errors.New("slug has invalid segment")
		}
	}
	return nil
}

// NormalizePrefix 规范化管理端的前缀参数；根前缀返回 "/"。
func NormalizePrefix(prefix string) (string, error) {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return "/", nil
	}
	if !strings.HasPrefix(prefix, "/") {
		return "", errors.New("prefix must start with /")
	}
	if prefix == "/" {
		return "/", nil
	}
	prefix = strings.TrimSuffix(prefix, "/")
	if strings.Contains(prefix, "//") {
		return "", errors.New("prefix has empty segment")
	}
	for _, r := range prefix {
		if r == 0 || unicode.IsControl(r) {
			return "", errors.New("prefix contains control character")
		}
	}
	for _, segment := range strings.Split(strings.TrimPrefix(prefix, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", errors.New("prefix has invalid segment")
		}
	}
	// path.Clean 用于兜底，不改变合法前缀。
	if cleaned := path.Clean(prefix); cleaned != prefix {
		return "", errors.New("prefix is not clean")
	}
	return prefix, nil
}

// SanitizeFilename 清洗展示文件名：去掉路径分隔符与控制字符，限制长度。
func SanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.Map(func(r rune) rune {
		switch {
		case r == 0 || unicode.IsControl(r):
			return -1
		case r == '/' || r == '\\':
			return '_'
		default:
			return r
		}
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "file"
	}
	if utf8.RuneCountInString(name) > maxFilenameRunes {
		runes := []rune(name)
		name = string(runes[:maxFilenameRunes])
	}
	return name
}

// ValidateFilename 校验展示文件名。
func ValidateFilename(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("filename is empty")
	}
	if utf8.RuneCountInString(name) > maxFilenameRunes {
		return errors.New("filename too long")
	}
	for _, r := range name {
		if r == 0 || unicode.IsControl(r) {
			return errors.New("filename contains control character")
		}
	}
	return nil
}

// ValidateDescription 校验描述长度与控制字符。
func ValidateDescription(description string) error {
	if utf8.RuneCountInString(description) > maxDescriptionRunes {
		return errors.New("description too long")
	}
	for _, r := range description {
		if r == 0 || (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') {
			return errors.New("description contains control character")
		}
	}
	return nil
}

// ParseVisibility 解析 public/private；空字符串返回空值。
func ParseVisibility(value string) (model.FileVisibility, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	return model.ParseFileVisibility(value)
}

// ValidateContentType 校验 Content-Type 语法与长度。
func ValidateContentType(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("content type is empty")
	}
	if len(value) > maxContentTypeLength {
		return errors.New("content type too long")
	}
	if _, _, err := mime.ParseMediaType(value); err != nil {
		return errors.New("invalid content type")
	}
	return nil
}
