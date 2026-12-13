// Package cryptox 用 AES-GCM 加密供应商 API Key。主密钥来自环境变量，不入库、不写死。
package cryptox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

type Box struct {
	aead cipher.AEAD
}

func New(master string) (*Box, error) {
	key, err := decodeKey(master)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

func decodeKey(master string) ([]byte, error) {
	if master == "" {
		return nil, errors.New("empty master key")
	}
	if b, err := hex.DecodeString(master); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.StdEncoding.DecodeString(master); err == nil && len(b) == 32 {
		return b, nil
	}
	if len(master) == 32 {
		return []byte(master), nil
	}
	return nil, fmt.Errorf("master key must be 32 bytes (raw, hex, or base64)")
}

// Seal 输出 nonce || ciphertext。nonce 随机，因此同一明文每次密文不同。
func (b *Box) Seal(plain string) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, []byte(plain), nil), nil
}

func (b *Box) Open(blob []byte) (string, error) {
	ns := b.aead.NonceSize()
	if len(blob) < ns {
		return "", errors.New("ciphertext too short")
	}
	plain, err := b.aead.Open(nil, blob[:ns], blob[ns:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func Mask(secret string) string {
	if secret == "" {
		return ""
	}
	if len(secret) <= 4 {
		return "****"
	}
	return "****" + secret[len(secret)-4:]
}
