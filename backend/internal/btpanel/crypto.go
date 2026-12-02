// Package btpanel implements a pure-stdlib Baota Panel (宝塔面板) API bridge
// client and AES-256-GCM at-rest encryption for per-host API keys.
package btpanel

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const encPrefixV1 = "v1:"

var (
	// ErrMissingSecretKey indicates OHP_SECRET_KEY is not configured.
	ErrMissingSecretKey = errors.New("OHP_SECRET_KEY is not configured")
	// ErrInvalidSecretKey indicates OHP_SECRET_KEY is not a valid 32-byte key.
	ErrInvalidSecretKey = errors.New("OHP_SECRET_KEY must be a 64-character hex string (32 bytes)")
)

// LoadSecretKeyFromEnv parses the 32-byte AES-256 key from OHP_SECRET_KEY.
func LoadSecretKeyFromEnv() ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv("OHP_SECRET_KEY"))
	return ParseSecretKey(raw)
}

// ParseSecretKey decodes a 32-byte AES-256 key from a 64-char hex string.
func ParseSecretKey(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, ErrMissingSecretKey
	}
	key, err := hex.DecodeString(raw)
	if err != nil || len(key) != 32 {
		return nil, ErrInvalidSecretKey
	}
	return key, nil
}

// EncryptAPIKey encrypts plaintext using AES-256-GCM with a random 12-byte nonce.
func EncryptAPIKey(key []byte, plaintext string) (string, error) {
	if len(key) != 32 {
		return "", ErrInvalidSecretKey
	}
	if plaintext == "" {
		return "", errors.New("api key plaintext is empty")
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("init gcm: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate gcm nonce: %w", err)
	}

	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefixV1 + base64.StdEncoding.EncodeToString(ciphertext), nil
}

// DecryptAPIKey decrypts a v1 AES-256-GCM payload produced by EncryptAPIKey.
func DecryptAPIKey(key []byte, encoded string) (string, error) {
	if len(key) != 32 {
		return "", ErrInvalidSecretKey
	}
	if !strings.HasPrefix(encoded, encPrefixV1) {
		return "", errors.New("unsupported encrypted api key format")
	}

	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, encPrefixV1))
	if err != nil {
		return "", fmt.Errorf("decode encrypted api key: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("init gcm: %w", err)
	}

	nonceSize := gcm.NonceSize()
	if len(raw) <= nonceSize {
		return "", errors.New("encrypted api key payload is truncated")
	}
	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt api key: %w", err)
	}
	return string(plaintext), nil
}

// MaskAPIKey returns a safe display mask (e.g. "dU63...ase5") that never reveals
// the full Baota API secret.
func MaskAPIKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) <= 4 {
		return "****"
	}
	if len(s) <= 10 {
		return s[:2] + "..." + s[len(s)-2:]
	}
	return s[:4] + "..." + s[len(s)-4:]
}
