package crypto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"ffhub-filestore/internal/model"
)

const (
	TokenSeparator     = "."
	DefaultTokenWindow = 5 * time.Minute
)

func tokenMessage(slug string, tokenType model.TokenType, timestamp int64) []byte {
	msg := make([]byte, 0, len(slug)+len(tokenType)+2+20)
	msg = append(msg, slug...)
	msg = append(msg, '\n')
	msg = append(msg, tokenType...)
	msg = append(msg, '\n')
	msg = strconv.AppendInt(msg, timestamp, 10)
	return msg
}

func sign(secret string, msg []byte) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(msg)
	return mac.Sum(nil)
}

func SignSlugToken(secret, slug string, tokenType model.TokenType, timestamp int64) string {
	return hex.EncodeToString(sign(secret, tokenMessage(slug, tokenType, timestamp)))
}

func BuildSlugToken(secret, slug string, tokenType model.TokenType, timestamp int64) string {
	return strconv.FormatInt(timestamp, 10) + TokenSeparator + SignSlugToken(secret, slug, tokenType, timestamp)
}

func VerifySlugToken(secret, slug string, tokenType model.TokenType, token string, now time.Time, window time.Duration) bool {
	timestampPart, signature, found := strings.Cut(token, TokenSeparator)
	if !found || timestampPart == "" || signature == "" {
		return false
	}

	timestamp, err := strconv.ParseInt(timestampPart, 10, 64)
	if err != nil {
		return false
	}

	if window <= 0 {
		window = DefaultTokenWindow
	}
	delta := now.Unix() - timestamp
	if delta > int64(window/time.Second) || delta < -int64(window/time.Second) {
		return false
	}

	got, err := hex.DecodeString(signature)
	if err != nil || len(got) != sha256.Size {
		return false
	}

	return hmac.Equal(got, sign(secret, tokenMessage(slug, tokenType, timestamp)))
}
