package ohpd

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// GeneratedCredential holds a newly minted per-host credential.
// Plaintext Token is returned once to the operator/caller and MUST NEVER be persisted.
type GeneratedCredential struct {
	CredentialID string
	Token        string
	TokenHash    string
}

// GenerateCredential generates a per-host credential_id and a 32-byte (256-bit)
// cryptographically random bearer token along with its SHA-256 hex digest.
func GenerateCredential(hostID string) (GeneratedCredential, error) {
	var tokenBytes [32]byte
	if _, err := rand.Read(tokenBytes[:]); err != nil {
		return GeneratedCredential{}, fmt.Errorf("generate credential token: %w", err)
	}

	var idSuffix [4]byte
	if _, err := rand.Read(idSuffix[:]); err != nil {
		return GeneratedCredential{}, fmt.Errorf("generate credential id: %w", err)
	}

	slug := sanitizeCredSlug(hostID)
	credID := fmt.Sprintf("cred_%s_%s", slug, hex.EncodeToString(idSuffix[:]))
	token := "ohp_" + base64.RawURLEncoding.EncodeToString(tokenBytes[:])

	return GeneratedCredential{
		CredentialID: credID,
		Token:        token,
		TokenHash:    HashToken(token),
	}, nil
}

// HashToken returns the lowercase SHA-256 hex digest of token.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// VerifyTokenHash compares the SHA-256 hash of plaintext token against storedHash
// in constant time.
func VerifyTokenHash(storedHash, token string) bool {
	if storedHash == "" || token == "" {
		return false
	}
	candidate := HashToken(token)
	if len(storedHash) != len(candidate) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(storedHash), []byte(candidate)) == 1
}

// ParseBearerToken extracts the bearer token from an Authorization header value.
func ParseBearerToken(authHeader string) (string, bool) {
	authHeader = strings.TrimSpace(authHeader)
	if len(authHeader) < 7 {
		return "", false
	}
	if !strings.EqualFold(authHeader[:7], "Bearer ") {
		return "", false
	}
	token := strings.TrimSpace(authHeader[7:])
	if token == "" {
		return "", false
	}
	return token, true
}

// NewID generates a compact unique ID with the given prefix (e.g. "aud", "anom").
func NewID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(b[:]))
}

func sanitizeCredSlug(hostID string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(hostID)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() >= 12 {
				break
			}
		}
	}
	if b.Len() == 0 {
		return "host"
	}
	return b.String()
}
