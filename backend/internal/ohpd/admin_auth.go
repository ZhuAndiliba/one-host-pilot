package ohpd

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	SessionCookieName         = "ohp_session"
	HeaderAdminKey            = "X-OHP-Admin-Key"
	loginRateLimitMaxFailures = 10
	loginRateLimitWindow      = 5 * time.Minute

	adminKeyHashScheme     = "pbkdf2-sha256-v1"
	adminKeyHashIterations = 210000
	adminKeyHashSaltBytes  = 16
	adminKeyHashKeyBytes   = 32
)

// loginRateLimiter tracks failed admin login attempts per client IP over a
// sliding time window to defend against online brute-force guessing.
type loginRateLimiter struct {
	mu          sync.Mutex
	maxFailures int
	window      time.Duration
	failures    map[string][]time.Time
}

func newLoginRateLimiter(maxFailures int, window time.Duration) *loginRateLimiter {
	return &loginRateLimiter{
		maxFailures: maxFailures,
		window:      window,
		failures:    make(map[string][]time.Time),
	}
}

func (l *loginRateLimiter) pruneLocked(ip string, now time.Time) []time.Time {
	cutoff := now.Add(-l.window)
	list := l.failures[ip]
	if len(list) == 0 {
		return nil
	}
	kept := list[:0]
	for _, ts := range list {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) == 0 {
		delete(l.failures, ip)
		return nil
	}
	l.failures[ip] = kept
	return kept
}

func (l *loginRateLimiter) isLimited(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.pruneLocked(ip, now)) >= l.maxFailures
}

func (l *loginRateLimiter) recordFailure(ip string, now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.pruneLocked(ip, now)
	kept = append(kept, now)
	l.failures[ip] = kept
	return len(kept)
}

func (l *loginRateLimiter) clear(ip string) {
	l.mu.Lock()
	delete(l.failures, ip)
	l.mu.Unlock()
}

func hashAdminKey(plaintext string) (string, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return "", fmt.Errorf("admin key cannot be empty")
	}
	salt := make([]byte, adminKeyHashSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate admin key salt: %w", err)
	}
	dk, err := pbkdf2.Key(sha256.New, plaintext, salt, adminKeyHashIterations, adminKeyHashKeyBytes)
	if err != nil {
		return "", fmt.Errorf("derive admin key hash: %w", err)
	}
	return fmt.Sprintf("%s$%d$%s$%s",
		adminKeyHashScheme,
		adminKeyHashIterations,
		hex.EncodeToString(salt),
		hex.EncodeToString(dk),
	), nil
}

func verifyAdminKeyHash(encodedHash, candidate string) bool {
	encodedHash = strings.TrimSpace(encodedHash)
	candidate = strings.TrimSpace(candidate)
	if encodedHash == "" || candidate == "" {
		return false
	}
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 4 || parts[0] != adminKeyHashScheme {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 10000 || iter > 5000000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	wantDK, err := hex.DecodeString(parts[3])
	if err != nil || len(wantDK) != adminKeyHashKeyBytes {
		return false
	}
	gotDK, err := pbkdf2.Key(sha256.New, candidate, salt, iter, len(wantDK))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(gotDK, wantDK) == 1
}

func isForceEnvAdminKeyEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("OHP_FORCE_ENV_ADMIN_KEY"))) {
	case "true", "1":
		return true
	default:
		return false
	}
}

// activeAdminKeySource resolves which admin key currently governs auth:
//   - "env": OHP_FORCE_ENV_ADMIN_KEY=true/1 emergency escape hatch (when env key is set),
//     or no DB hash stored while env key is set.
//   - "db":  DB-stored PBKDF2 hash overrides .env OHP_ADMIN_KEY.
//   - "none": admin authentication is disabled.
func (s *Server) activeAdminKeySource() (source, dbHash, envKey string) {
	envKey = strings.TrimSpace(s.cfg.AdminKey)
	if isForceEnvAdminKeyEnabled() && envKey != "" {
		return "env", "", envKey
	}
	dbHash = s.cachedDBAdminKeyHash()
	if dbHash != "" {
		return "db", dbHash, envKey
	}
	if envKey != "" {
		return "env", "", envKey
	}
	return "none", "", ""
}

func (s *Server) adminAuthEnabled() bool {
	source, _, _ := s.activeAdminKeySource()
	return source != "none"
}

// adminSessionSigningKey derives a dedicated 32-byte HMAC-SHA256 signing key
// from OHP_SECRET_KEY (or falls back to the active key fingerprint when unset in tests).
// Binding the active key fingerprint (DB admin_key_hash when active, else env OHP_ADMIN_KEY)
// into the derivation guarantees that rotating the admin key immediately invalidates
// all previously issued session cookies.
func (s *Server) adminSessionSigningKey() []byte {
	source, dbHash, envKey := s.activeAdminKeySource()
	activeFingerprint := envKey
	if source == "db" {
		activeFingerprint = dbHash
	}
	seed := strings.TrimSpace(s.cfg.SecretKeyHex)
	if seed == "" {
		seed = activeFingerprint
	}
	sum := sha256.Sum256([]byte("ohp-admin-session-v1:" + seed + ":" + activeFingerprint))
	return sum[:]
}

func (s *Server) verifyAdminKey(candidate string) bool {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return false
	}
	source, dbHash, envKey := s.activeAdminKeySource()
	switch source {
	case "db":
		return verifyAdminKeyHash(dbHash, candidate)
	case "env":
		if envKey == "" {
			return false
		}
		hExpected := sha256.Sum256([]byte(envKey))
		hCandidate := sha256.Sum256([]byte(candidate))
		return subtle.ConstantTimeCompare(hExpected[:], hCandidate[:]) == 1
	default:
		return false
	}
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, now time.Time) (time.Time, error) {
	ttl := s.cfg.SessionTTL
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	expiresAt := now.UTC().Add(ttl)
	token, err := s.signSessionToken(expiresAt)
	if err != nil {
		return time.Time{}, err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   isRequestHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
	return expiresAt, nil
}

func (s *Server) signSessionToken(expiresAt time.Time) (string, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", fmt.Errorf("generate session nonce: %w", err)
	}
	payload := fmt.Sprintf("v1.%d.%s", expiresAt.UTC().Unix(), hex.EncodeToString(nonce[:]))
	mac := hmac.New(sha256.New, s.adminSessionSigningKey())
	_, _ = mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return payload + "." + sig, nil
}

func (s *Server) verifySessionToken(token string, now time.Time) (bool, time.Time) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 4 || parts[0] != "v1" || parts[2] == "" || parts[3] == "" {
		return false, time.Time{}
	}
	expUnix, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || expUnix <= 0 {
		return false, time.Time{}
	}
	gotSig, err := hex.DecodeString(parts[3])
	if err != nil || len(gotSig) != sha256.Size {
		return false, time.Time{}
	}
	payload := parts[0] + "." + parts[1] + "." + parts[2]
	mac := hmac.New(sha256.New, s.adminSessionSigningKey())
	_, _ = mac.Write([]byte(payload))
	expectedSig := mac.Sum(nil)
	if !hmac.Equal(gotSig, expectedSig) {
		return false, time.Time{}
	}
	expTime := time.Unix(expUnix, 0).UTC()
	if !expTime.After(now.UTC()) {
		return false, time.Time{}
	}
	return true, expTime
}

func (s *Server) authenticateAdminRequest(r *http.Request, now time.Time) (bool, *time.Time) {
	if !s.adminAuthEnabled() {
		return true, nil
	}

	// 1. Check HttpOnly signed session cookie.
	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		if ok, exp := s.verifySessionToken(cookie.Value, now); ok {
			return true, &exp
		}
	}

	// 2. Check alternative Bearer token or X-OHP-Admin-Key header for CLI / curl automation.
	if bearer, ok := ParseBearerToken(r.Header.Get(protocol.HeaderAuthorization)); ok {
		if s.verifyAdminKey(bearer) {
			return true, nil
		}
	}
	if headerKey := strings.TrimSpace(r.Header.Get(HeaderAdminKey)); headerKey != "" {
		if s.verifyAdminKey(headerKey) {
			return true, nil
		}
	}

	return false, nil
}

func isPublicRouteWithoutAdminAuth(r *http.Request) bool {
	p := r.URL.Path
	switch {
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && p == "/api/v1/health":
		return true
	case r.Method == http.MethodGet && p == "/api/v1/auth/status":
		return true
	case r.Method == http.MethodPost && p == "/api/v1/auth/login":
		return true
	case r.Method == http.MethodPost && p == "/api/v1/auth/logout":
		return true
	case r.Method == http.MethodPost && p == "/api/v1/probe/report":
		// Protected independently by per-host SHA-256 probe bearer credentials.
		return true
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && (p == "/install/probe.sh" || strings.HasPrefix(p, "/install/bin/")):
		// Strictly read-only allowlisted probe installer & static binaries.
		return true
	default:
		return false
	}
}

func isRequestHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		return true
	}
	return false
}

func extractClientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if first != "" {
			return first
		}
	}
	if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
		return realIP
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	if r.RemoteAddr != "" {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return "unknown"
}

// adminAuthMiddleware enforces default-deny single-key admin authentication on
// all non-public routes whenever OHP_ADMIN_KEY is configured.
func (s *Server) adminAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.adminAuthEnabled() || isPublicRouteWithoutAdminAuth(r) {
			next.ServeHTTP(w, r)
			return
		}
		// Short-lived per-run X-OHP-Run-Token authenticates ONLY POST /api/v1/mcp
		// for live ohp-claude container tool calls (NEVER any other admin route!).
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/mcp" {
			if runTok := strings.TrimSpace(r.Header.Get(HeaderClaudeRunToken)); runTok != "" {
				if s.lookupClaudeRunBinding(runTok) != nil {
					next.ServeHTTP(w, r)
					return
				}
			}
		}
		if ok, _ := s.authenticateAdminRequest(r, s.now().UTC()); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"ok":      false,
				"error":   "unauthorized",
				"message": "请先输入管理密钥登录",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if !s.adminAuthEnabled() {
		writeJSON(w, http.StatusOK, protocol.AuthStatusResponse{
			AuthEnabled:   false,
			Authenticated: true,
		})
		return
	}

	ok, exp := s.authenticateAdminRequest(r, s.now().UTC())
	resp := protocol.AuthStatusResponse{
		AuthEnabled:   true,
		Authenticated: ok,
	}
	if ok && exp != nil {
		resp.ExpiresAt = exp.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if !s.adminAuthEnabled() {
		writeJSON(w, http.StatusOK, protocol.AuthLoginResponse{
			OK:            true,
			Authenticated: true,
			Message:       "当前未启用管理密钥鉴权",
		})
		return
	}

	now := s.now().UTC()
	ip := extractClientIP(r)

	if s.loginLimiter.isLimited(ip, now) {
		w.Header().Set("Retry-After", strconv.Itoa(int(loginRateLimitWindow.Seconds())))
		writeJSON(w, http.StatusTooManyRequests, protocol.AuthLoginResponse{
			OK:            false,
			Authenticated: false,
			Message:       "尝试过于频繁，请稍后再试",
		})
		return
	}

	var req protocol.AuthLoginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, protocol.AuthLoginResponse{
			OK:            false,
			Authenticated: false,
			Message:       "请求格式无效",
		})
		return
	}

	if !s.verifyAdminKey(req.Key) {
		s.loginLimiter.recordFailure(ip, now)
		_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           "anonymous",
			HostID:          "global",
			TargetType:      "kernel",
			TargetLabel:     "admin-auth",
			Action:          "auth_login",
			Result:          protocol.AuditResultBlocked,
			Detail:          fmt.Sprintf("管理密钥校验失败（来源 %s）。", ip),
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusUnauthorized, protocol.AuthLoginResponse{
			OK:            false,
			Authenticated: false,
			Message:       "密钥错误",
		})
		return
	}

	s.loginLimiter.clear(ip)

	expiresAt, err := s.setSessionCookie(w, r, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to issue admin session")
		return
	}

	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           "admin",
		HostID:          "global",
		TargetType:      "kernel",
		TargetLabel:     "admin-auth",
		Action:          "auth_login",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("单密钥管理登录成功（来源 %s）。", ip),
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, protocol.AuthLoginResponse{
		OK:            true,
		Authenticated: true,
		ExpiresAt:     expiresAt.Format(time.RFC3339),
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	now := s.now().UTC()
	wasAuth, _ := s.authenticateAdminRequest(r, now)

	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0).UTC(),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isRequestHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})

	if s.adminAuthEnabled() && wasAuth {
		ip := extractClientIP(r)
		_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           "admin",
			HostID:          "global",
			TargetType:      "kernel",
			TargetLabel:     "admin-auth",
			Action:          "auth_logout",
			Result:          protocol.AuditResultSuccess,
			Detail:          fmt.Sprintf("已主动退出管理登录（来源 %s）。", ip),
			ViaConfirmation: false,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
	})
}
