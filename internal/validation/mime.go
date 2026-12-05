package validation

import (
	"errors"
	"strings"
)

// deniedMIMETypes 是用户上传禁止的类型：浏览器可在源站直接执行的内容。
var deniedMIMETypes = map[string]struct{}{
	"text/html":              {},
	"image/svg+xml":          {},
	"text/javascript":        {},
	"application/javascript": {},
	"application/xhtml+xml":  {},
}

// NormalizeMIMEType 去掉 DetectContentType 返回的 charset 等参数。
func NormalizeMIMEType(value string) string {
	value = strings.TrimSpace(value)
	if base, _, ok := strings.Cut(value, ";"); ok {
		value = strings.TrimSpace(base)
	}
	return value
}

// ValidateDetectedMIMEType 校验嗅探出的 MIME 类型。
func ValidateDetectedMIMEType(value string) error {
	value = NormalizeMIMEType(value)
	if value == "" || value == "application/octet-stream" {
		return nil
	}
	if _, denied := deniedMIMETypes[value]; denied {
		return errors.New("unsupported content type")
	}
	return nil
}

// IsSafeInlineMIMEType 判断是否允许在浏览器中 inline 展示。
func IsSafeInlineMIMEType(value string) bool {
	value = NormalizeMIMEType(value)
	if value == "text/plain" {
		return true
	}
	if strings.HasPrefix(value, "image/") {
		return value != "image/svg+xml"
	}
	return strings.HasPrefix(value, "video/") || strings.HasPrefix(value, "audio/")
}
