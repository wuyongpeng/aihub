// Package auth 负责产品 API Key 的生成、哈希，以及从请求里取出凭证和 request id。
// Key 只存 SHA-256，明文只在创建时返回一次。
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

func HashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func NewKey() (plain, prefix, hash string, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", "", err
	}
	plain = "sk-gw-" + hex.EncodeToString(buf)
	prefix = plain[:12]
	hash = HashKey(plain)
	return plain, prefix, hash, nil
}

// ExtractKey 按协议取凭证。Messages 同时接受 x-api-key 和 Authorization: Bearer。
func ExtractKey(r *http.Request, protocol string) string {
	if protocol == "messages" {
		if k := strings.TrimSpace(r.Header.Get("x-api-key")); k != "" {
			return k
		}
	}
	h := r.Header.Get("Authorization")
	const p = "bearer "
	if len(h) >= len(p) && strings.EqualFold(h[:len(p)], p) {
		return strings.TrimSpace(h[len(p):])
	}
	return ""
}

// RequestID 优先用客户端的 X-Request-Id。空值、过长或含控制字符时改由网关生成 UUID。
func RequestID(r *http.Request) string {
	id := strings.TrimSpace(r.Header.Get("X-Request-Id"))
	if id != "" && len(id) <= 128 && printable(id) {
		return id
	}
	return uuid.NewString()
}

func printable(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) || r == ' ' {
			return false
		}
	}
	return true
}
