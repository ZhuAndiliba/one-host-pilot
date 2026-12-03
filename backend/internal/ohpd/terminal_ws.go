package ohpd

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"one-host-pilot/backend/internal/protocol"
)

const (
	webSSHPluginID             = "web-ssh"
	maxTerminalSessionsPerHost = 6

	terminalDefaultCols = 100
	terminalDefaultRows = 32
	terminalMinCols     = 20
	terminalMaxCols     = 500
	terminalMinRows     = 5
	terminalMaxRows     = 200

	terminalWSMaxReadBytes  = 256 * 1024
	terminalWSWriteTimeout  = 15 * time.Second
	terminalWSPingInterval  = 25 * time.Second
	terminalWSPongWait      = 90 * time.Second
	terminalSSHKeepalive    = 30 * time.Second
	terminalSSHDialTimeout  = 10 * time.Second
	terminalAuditWriteLimit = 5 * time.Second
)

// TerminalSSHDialer dials an SSH client connection for interactive Web SSH sessions.
// Injectable on Server for deterministic unit tests.
type TerminalSSHDialer func(ctx context.Context, addr string, config *ssh.ClientConfig) (*ssh.Client, error)

// SetTerminalSSHDialer overrides the SSH dialer used by Web SSH terminal sessions.
func (s *Server) SetTerminalSSHDialer(fn TerminalSSHDialer) {
	s.terminalSSHDialer = fn
}

type terminalClientMessage struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

type terminalServerMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId,omitempty"`
	SSHTarget string `json:"sshTarget,omitempty"`
	Code      *int   `json:"code,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Message   string `json:"message,omitempty"`
}

func defaultTerminalSSHDialer(ctx context.Context, addr string, config *ssh.ClientConfig) (*ssh.Client, error) {
	dialer := &net.Dialer{Timeout: terminalSSHDialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}

	// Bound the SSH handshake to the dial timeout so stalled TCP endpoints never hang.
	_ = conn.SetDeadline(time.Now().Add(terminalSSHDialTimeout))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

func clampTerminalSize(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = terminalDefaultCols
	}
	if cols < terminalMinCols {
		cols = terminalMinCols
	}
	if cols > terminalMaxCols {
		cols = terminalMaxCols
	}
	if rows <= 0 {
		rows = terminalDefaultRows
	}
	if rows < terminalMinRows {
		rows = terminalMinRows
	}
	if rows > terminalMaxRows {
		rows = terminalMaxRows
	}
	return cols, rows
}

func parsePositiveQueryInt(r *http.Request, key string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

func (s *Server) requireWebSSHPluginEnabled(w http.ResponseWriter, r *http.Request) bool {
	enabled, err := s.store.IsPluginEnabled(r.Context(), webSSHPluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify web-ssh plugin state")
		return false
	}
	if !enabled {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":       false,
			"error":    "plugin_disabled",
			"pluginId": webSSHPluginID,
			"message":  "插件 SSH 网页终端 已停用",
		})
		return false
	}
	return true
}

// isAllowedWSOrigin enforces strict Origin validation on WebSocket upgrades:
//   - empty Origin allowed for non-browser CLI/tests
//   - same-origin against r.Host or X-Forwarded-Host allowed
//   - configured CORSAllowedOrigins allowed
//   - all other cross-origin browser requests rejected (403)
func (s *Server) isAllowedWSOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}

	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return false
	}

	reqHost := strings.TrimSpace(r.Host)
	if reqHost != "" && strings.EqualFold(parsed.Host, reqHost) {
		return true
	}

	if fwdHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwdHost != "" {
		if idx := strings.IndexByte(fwdHost, ','); idx >= 0 {
			fwdHost = strings.TrimSpace(fwdHost[:idx])
		}
		if fwdHost != "" && strings.EqualFold(parsed.Host, fwdHost) {
			return true
		}
	}

	normalizedOrigin := strings.TrimRight(origin, "/")
	for _, allowed := range s.cfg.CORSAllowedOrigins {
		allowed = strings.TrimSpace(allowed)
		if allowed == "*" {
			return true
		}
		if allowed != "" && strings.EqualFold(strings.TrimRight(allowed, "/"), normalizedOrigin) {
			return true
		}
	}
	return false
}

func (s *Server) loadMasterSSHSigner() (ssh.Signer, error) {
	keyPath := strings.TrimSpace(s.cfg.MasterSSHKeyPath)
	if keyPath == "" {
		keyPath = DefaultMasterSSHKeyPath
	}
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read master SSH private key: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("parse master SSH private key: %w", err)
	}
	return signer, nil
}

var (
	dummyProbeKeyOnce sync.Once
	dummyProbeKey     ssh.PublicKey

	defaultSSHHostKeyAlgorithms = []string{
		ssh.KeyAlgoED25519,
		ssh.KeyAlgoECDSA256,
		ssh.KeyAlgoECDSA384,
		ssh.KeyAlgoECDSA521,
		ssh.KeyAlgoRSASHA512,
		ssh.KeyAlgoRSASHA256,
		ssh.KeyAlgoRSA,
	}
)

func getDummyProbeKey() ssh.PublicKey {
	dummyProbeKeyOnce.Do(func() {
		pub, _ := ssh.NewPublicKey(ed25519.PublicKey(make([]byte, ed25519.PublicKeySize)))
		dummyProbeKey = pub
	})
	return dummyProbeKey
}

// preferredHostKeyAlgorithms mirrors OpenSSH's HostKeyAlgorithms preference by
// querying known_hosts (plain and hashed |1|... entries) for targetAddr and
// placing any recorded key algorithms first, followed by standard defaults.
// This prevents Go's x/crypto/ssh from negotiating ecdsa-sha2-nistp256 when
// known_hosts already holds ssh-ed25519 (or vice versa), while preserving
// strict MITM rejection when the actual key material differs.
func (s *Server) preferredHostKeyAlgorithms(targetAddr string) []string {
	knownHostsPath := strings.TrimSpace(s.cfg.MasterSSHKnownHosts)
	if knownHostsPath == "" {
		knownHostsPath = DefaultMasterSSHKnownHosts
	}

	seen := make(map[string]struct{}, len(defaultSSHHostKeyAlgorithms)+4)
	algos := make([]string, 0, len(defaultSSHHostKeyAlgorithms)+4)
	addAlgo := func(a string) {
		if a == "" {
			return
		}
		if _, exists := seen[a]; exists {
			return
		}
		seen[a] = struct{}{}
		algos = append(algos, a)
	}

	s.knownHostsMu.Lock()
	if _, statErr := os.Stat(knownHostsPath); statErr == nil {
		if cb, err := knownhosts.New(knownHostsPath); err == nil {
			probeErr := cb(targetAddr, &net.TCPAddr{IP: net.IPv4zero, Port: 0}, getDummyProbeKey())
			var keyErr *knownhosts.KeyError
			if errors.As(probeErr, &keyErr) {
				for _, want := range keyErr.Want {
					if want.Key == nil {
						continue
					}
					kt := want.Key.Type()
					if kt == ssh.KeyAlgoRSA {
						addAlgo(ssh.KeyAlgoRSASHA512)
						addAlgo(ssh.KeyAlgoRSASHA256)
						addAlgo(ssh.KeyAlgoRSA)
					} else {
						addAlgo(kt)
					}
				}
			}
		}
	}
	s.knownHostsMu.Unlock()

	for _, fallback := range defaultSSHHostKeyAlgorithms {
		addAlgo(fallback)
	}
	return algos
}

// buildTOFUHostKeyCallback validates remote SSH host keys against
// s.cfg.MasterSSHKnownHosts with OpenSSH StrictHostKeyChecking=accept-new semantics:
//   - known & matching host key -> accept
//   - known & mismatched host key -> REJECT with explicit error
//   - unknown new host key -> atomically persist to known_hosts (0600) under mutex & accept
func (s *Server) buildTOFUHostKeyCallback() ssh.HostKeyCallback {
	knownHostsPath := strings.TrimSpace(s.cfg.MasterSSHKnownHosts)
	if knownHostsPath == "" {
		knownHostsPath = DefaultMasterSSHKnownHosts
	}

	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		s.knownHostsMu.Lock()
		defer s.knownHostsMu.Unlock()

		var checkErr error
		if _, statErr := os.Stat(knownHostsPath); statErr == nil {
			cb, err := knownhosts.New(knownHostsPath)
			if err != nil {
				return fmt.Errorf("解析 known_hosts 失败: %w", err)
			}
			checkErr = cb(hostname, remote, key)
			if checkErr == nil {
				return nil
			}
			var keyErr *knownhosts.KeyError
			if !errors.As(checkErr, &keyErr) {
				return fmt.Errorf("校验 SSH 主机指纹失败: %w", checkErr)
			}
			if len(keyErr.Want) > 0 {
				return fmt.Errorf("SSH 主机指纹与 known_hosts 不匹配（%s），可能存在中间人攻击或主机已重装，已拒绝连接", knownhosts.Normalize(hostname))
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("读取 known_hosts 失败: %w", statErr)
		}

		// Unknown host key -> TOFU accept-new: persist atomically with 0600 permissions.
		line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
		if err := appendKnownHostsAtomic(knownHostsPath, line); err != nil {
			return fmt.Errorf("写入 known_hosts 失败: %w", err)
		}
		return nil
	}
}

func appendKnownHostsAtomic(path, line string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	var buf strings.Builder
	buf.Write(existing)
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		buf.WriteByte('\n')
	}
	buf.WriteString(strings.TrimSpace(line))
	buf.WriteByte('\n')

	tmp, err := os.CreateTemp(dir, ".known_hosts.tmp.*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(buf.String()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

func (s *Server) acquireTerminalSlot(hostID string) bool {
	s.terminalMu.Lock()
	defer s.terminalMu.Unlock()
	if s.terminalSessions == nil {
		s.terminalSessions = make(map[string]int)
	}
	if s.terminalSessions[hostID] >= maxTerminalSessionsPerHost {
		return false
	}
	s.terminalSessions[hostID]++
	return true
}

func (s *Server) releaseTerminalSlot(hostID string) {
	s.terminalMu.Lock()
	defer s.terminalMu.Unlock()
	if s.terminalSessions[hostID] <= 1 {
		delete(s.terminalSessions, hostID)
	} else {
		s.terminalSessions[hostID]--
	}
}

func (s *Server) resolveHostTerminalTarget(ctx context.Context, hostID string) (sshHost string, sshPort int, sshUser string, configured bool, err error) {
	rec, err := s.store.GetHostSSHConfig(ctx, hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", 22, "root", false, nil
		}
		return "", 0, "", false, err
	}
	sshHost = strings.TrimSpace(rec.SSHHost)
	sshPort = rec.SSHPort
	if sshPort <= 0 {
		sshPort = 22
	}
	sshUser = strings.TrimSpace(rec.SSHUser)
	if sshUser == "" {
		sshUser = "root"
	}
	if sshHost == "" {
		return "", sshPort, sshUser, false, nil
	}
	if ValidateSSHTarget(sshHost, sshPort, sshUser) != nil {
		return sshHost, sshPort, sshUser, false, nil
	}
	return sshHost, sshPort, sshUser, true, nil
}

// ============================================================================
// GET /api/v1/hosts/{id}/terminal/preflight
// ============================================================================

func (s *Server) handleHostTerminalPreflight(w http.ResponseWriter, r *http.Request) {
	if !s.requireWebSSHPluginEnabled(w, r) {
		return
	}

	hostID := strings.TrimSpace(r.PathValue("id"))
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "host id is required")
		return
	}

	host, err := s.store.GetHost(r.Context(), hostID, s.now().UTC())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	sshHost, sshPort, sshUser, sshConfigured, err := s.resolveHostTerminalTarget(r.Context(), hostID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host ssh config failed: %v", err))
		return
	}

	_, keyErr := s.loadMasterSSHSigner()
	keyReady := keyErr == nil

	resp := protocol.TerminalPreflightResponse{
		OK:            true,
		HostID:        host.ID,
		HostName:      host.Name,
		HostStatus:    string(host.ProbeStatus),
		PluginEnabled: true,
		SSHConfigured: sshConfigured,
		SSHHost:       sshHost,
		SSHPort:       sshPort,
		SSHUser:       sshUser,
		KeyReady:      keyReady,
		Reason:        "",
		Message:       "",
	}

	switch {
	case host.ProbeStatus == protocol.ProbeStatusDisconnected:
		resp.OK = false
		resp.Reason = "host_disconnected"
		resp.Message = "主机当前处于断联状态，已禁止打开 SSH 网页终端"
	case !sshConfigured:
		resp.OK = false
		resp.Reason = "ssh_not_configured"
		resp.Message = sshMissingConfigMessage
	case !keyReady:
		resp.OK = false
		resp.Reason = "master_key_missing"
		resp.Message = "主控端 SSH 私钥不可用或未挂载，请检查 /etc/ohp/ssh 密钥配置"
	}

	writeJSON(w, http.StatusOK, resp)
}

// ============================================================================
// GET /api/v1/hosts/{id}/terminal/ws
// ============================================================================

func (s *Server) handleHostTerminalWS(w http.ResponseWriter, r *http.Request) {
	if !s.requireWebSSHPluginEnabled(w, r) {
		return
	}

	if !s.isAllowedWSOrigin(r) {
		writeError(w, http.StatusForbidden, "origin not allowed for WebSocket terminal")
		return
	}

	hostID := strings.TrimSpace(r.PathValue("id"))
	if hostID == "" {
		writeError(w, http.StatusBadRequest, "host id is required")
		return
	}

	now := s.now().UTC()
	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	actor := strings.TrimSpace(r.URL.Query().Get("actor"))
	if actor == "" {
		actor = "lin-admin"
	}

	// Kernel safety gate: disconnected hosts MUST NOT open interactive terminals.
	if host.ProbeStatus == protocol.ProbeStatusDisconnected {
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     fmt.Sprintf("%s (%s)", host.Name, hostID),
			Action:          "web_ssh_open",
			Result:          protocol.AuditResultBlocked,
			Detail:          "打开 SSH 网页终端被内核拦截：目标主机当前处于断联状态（disconnected）。",
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusConflict, map[string]any{
			"ok":       false,
			"error":    "host_disconnected",
			"message":  "主机处于断联状态，已禁止打开 SSH 网页终端",
			"auditLog": auditEntry,
		})
		return
	}

	sshHost, sshPort, sshUser, sshConfigured, err := s.resolveHostTerminalTarget(r.Context(), hostID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host ssh config failed: %v", err))
		return
	}
	if !sshConfigured {
		writeError(w, http.StatusBadRequest, sshMissingConfigMessage)
		return
	}

	signer, err := s.loadMasterSSHSigner()
	if err != nil {
		writeError(w, http.StatusBadRequest, "主控端 SSH 私钥不可用，请检查密钥挂载配置")
		return
	}

	if !s.acquireTerminalSlot(hostID) {
		_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     fmt.Sprintf("%s (%s)", host.Name, hostID),
			Action:          "web_ssh_open",
			Result:          protocol.AuditResultBlocked,
			Detail:          fmt.Sprintf("打开 SSH 网页终端被拦截：主机并发终端会话数已达上限（%d）。", maxTerminalSessionsPerHost),
			ViaConfirmation: false,
		})
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("该主机并发 SSH 终端会话数已达上限（%d）", maxTerminalSessionsPerHost))
		return
	}
	defer s.releaseTerminalSlot(hostID)

	cols, rows := clampTerminalSize(
		parsePositiveQueryInt(r, "cols", terminalDefaultCols),
		parsePositiveQueryInt(r, "rows", terminalDefaultRows),
	)

	upgrader := websocket.Upgrader{
		ReadBufferSize:  16 * 1024,
		WriteBufferSize: 16 * 1024,
		CheckOrigin:     s.isAllowedWSOrigin,
	}
	wsConn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer wsConn.Close()

	// CRITICAL: Clear any inherited http.Server ReadTimeout/WriteTimeout deadlines
	// on the hijacked TCP connection so long-lived SSH sessions never drop after 30s.
	if rawConn := wsConn.UnderlyingConn(); rawConn != nil {
		_ = rawConn.SetDeadline(time.Time{})
	}

	var writeMu sync.Mutex
	writeTextJSON := func(msg terminalServerMessage) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = wsConn.SetWriteDeadline(time.Now().Add(terminalWSWriteTimeout))
		return wsConn.WriteJSON(msg)
	}
	writeBinary := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = wsConn.SetWriteDeadline(time.Now().Add(terminalWSWriteTimeout))
		return wsConn.WriteMessage(websocket.BinaryMessage, data)
	}
	writeControl := func(msgType int, payload []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return wsConn.WriteControl(msgType, payload, time.Now().Add(terminalWSWriteTimeout))
	}

	targetAddr := net.JoinHostPort(sshHost, strconv.Itoa(sshPort))
	targetStr := fmt.Sprintf("%s@%s:%d", sshUser, sshHost, sshPort)
	targetLabel := fmt.Sprintf("%s (%s)", host.Name, targetStr)

	failAfterUpgrade := func(userMsg string, detailMsg string) {
		_ = writeTextJSON(terminalServerMessage{
			Type:    "error",
			Message: userMsg,
		})
		_ = writeControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "ssh_error"))
		auditCtx, cancel := context.WithTimeout(context.Background(), terminalAuditWriteLimit)
		defer cancel()
		_, _ = s.store.AppendAuditLog(auditCtx, AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       s.now().UTC(),
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     targetLabel,
			Action:          "web_ssh_open",
			Result:          protocol.AuditResultFailed,
			Detail:          detailMsg,
			ViaConfirmation: false,
		})
	}

	sshCfg := &ssh.ClientConfig{
		User:              sshUser,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   s.buildTOFUHostKeyCallback(),
		HostKeyAlgorithms: s.preferredHostKeyAlgorithms(targetAddr),
		Timeout:           terminalSSHDialTimeout,
	}

	dialFn := s.terminalSSHDialer
	if dialFn == nil {
		dialFn = defaultTerminalSSHDialer
	}
	dialCtx, cancelDial := context.WithTimeout(r.Context(), terminalSSHDialTimeout)
	sshClient, err := dialFn(dialCtx, targetAddr, sshCfg)
	cancelDial()
	if err != nil {
		msg := fmt.Sprintf("SSH 连接失败（%s）：%s", targetStr, truncateString(err.Error(), 240))
		failAfterUpgrade(msg, msg)
		return
	}
	defer sshClient.Close()

	session, err := sshClient.NewSession()
	if err != nil {
		msg := fmt.Sprintf("创建 SSH 会话失败（%s）：%s", targetStr, truncateString(err.Error(), 200))
		failAfterUpgrade(msg, msg)
		return
	}
	defer session.Close()

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		msg := fmt.Sprintf("请求 PTY 终端失败（%s）：%s", targetStr, truncateString(err.Error(), 200))
		failAfterUpgrade(msg, msg)
		return
	}

	stdinPipe, err := session.StdinPipe()
	if err != nil {
		msg := fmt.Sprintf("绑定 SSH stdin 失败：%s", truncateString(err.Error(), 200))
		failAfterUpgrade(msg, msg)
		return
	}
	stdoutPipe, err := session.StdoutPipe()
	if err != nil {
		msg := fmt.Sprintf("绑定 SSH stdout 失败：%s", truncateString(err.Error(), 200))
		failAfterUpgrade(msg, msg)
		return
	}
	stderrPipe, err := session.StderrPipe()
	if err != nil {
		msg := fmt.Sprintf("绑定 SSH stderr 失败：%s", truncateString(err.Error(), 200))
		failAfterUpgrade(msg, msg)
		return
	}

	if err := session.Shell(); err != nil {
		msg := fmt.Sprintf("启动远程 Shell 失败（%s）：%s", targetStr, truncateString(err.Error(), 200))
		failAfterUpgrade(msg, msg)
		return
	}

	sessionID := NewID("term")
	openedAt := s.now().UTC()
	{
		auditCtx, cancel := context.WithTimeout(context.Background(), terminalAuditWriteLimit)
		_, _ = s.store.AppendAuditLog(auditCtx, AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       openedAt,
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     targetLabel,
			Action:          "web_ssh_open",
			Result:          protocol.AuditResultSuccess,
			Detail:          fmt.Sprintf("已打开 SSH 网页终端会话（%s，session=%s，初始尺寸=%dx%d）。", targetStr, sessionID, cols, rows),
			ViaConfirmation: false,
		})
		cancel()
	}

	if err := writeTextJSON(terminalServerMessage{
		Type:      "ready",
		SessionID: sessionID,
		SSHTarget: targetStr,
	}); err != nil {
		return
	}

	wsConn.SetReadLimit(terminalWSMaxReadBytes)
	_ = wsConn.SetReadDeadline(time.Now().Add(terminalWSPongWait))
	wsConn.SetPongHandler(func(string) error {
		_ = wsConn.SetReadDeadline(time.Now().Add(terminalWSPongWait))
		return nil
	})

	done := make(chan struct{})
	var closeOnce sync.Once
	closeDone := func() {
		closeOnce.Do(func() { close(done) })
	}
	var closeStdinOnce sync.Once
	closeStdin := func() {
		closeStdinOnce.Do(func() { _ = stdinPipe.Close() })
	}

	var reasonMu sync.Mutex
	closeReason := "closed"
	setReason := func(r string) {
		reasonMu.Lock()
		if closeReason == "closed" && r != "" {
			closeReason = r
		}
		reasonMu.Unlock()
	}
	getReason := func() string {
		reasonMu.Lock()
		defer reasonMu.Unlock()
		return closeReason
	}

	// Drain stdout & stderr into WS binary frames; wait on pipeWG before emitting
	// the final exit frame so trailing command output is never truncated.
	var pipeWG sync.WaitGroup
	streamPipe := func(rd io.Reader) {
		defer pipeWG.Done()
		buf := make([]byte, 8192)
		for {
			n, readErr := rd.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				if err := writeBinary(chunk); err != nil {
					setReason("ws_write_error")
					closeDone()
					return
				}
			}
			if readErr != nil {
				return
			}
		}
	}
	pipeWG.Add(2)
	go streamPipe(stdoutPipe)
	go streamPipe(stderrPipe)

	var auxWG sync.WaitGroup

	// Keepalive loop: WS Ping every 25s + SSH keepalive every 30s.
	auxWG.Add(1)
	go func() {
		defer auxWG.Done()
		wsTicker := time.NewTicker(terminalWSPingInterval)
		sshTicker := time.NewTicker(terminalSSHKeepalive)
		defer wsTicker.Stop()
		defer sshTicker.Stop()
		for {
			select {
			case <-done:
				return
			case <-wsTicker.C:
				if err := writeControl(websocket.PingMessage, nil); err != nil {
					setReason("ws_ping_timeout")
					closeDone()
					return
				}
			case <-sshTicker.C:
				if _, _, err := sshClient.SendRequest("keepalive@openssh.com", true, nil); err != nil {
					setReason("ssh_keepalive_failed")
					closeDone()
					return
				}
			}
		}
	}()

	// WS -> SSH PTY reader loop (SECURITY: NEVER log typed input/passwords).
	auxWG.Add(1)
	go func() {
		defer auxWG.Done()
		defer closeStdin()
		for {
			msgType, payload, readErr := wsConn.ReadMessage()
			if readErr != nil {
				setReason("client_disconnected")
				closeDone()
				return
			}
			_ = wsConn.SetReadDeadline(time.Now().Add(terminalWSPongWait))

			switch msgType {
			case websocket.TextMessage:
				var msg terminalClientMessage
				if err := json.Unmarshal(payload, &msg); err != nil {
					continue
				}
				switch msg.Type {
				case "input":
					if msg.Data != "" {
						if _, err := io.WriteString(stdinPipe, msg.Data); err != nil {
							setReason("ssh_stdin_closed")
							closeDone()
							return
						}
					}
				case "resize":
					c, rw := clampTerminalSize(msg.Cols, msg.Rows)
					_ = session.WindowChange(rw, c)
				case "ping":
					_ = writeTextJSON(terminalServerMessage{Type: "pong"})
				}
			case websocket.BinaryMessage:
				if len(payload) > 0 {
					if _, err := stdinPipe.Write(payload); err != nil {
						setReason("ssh_stdin_closed")
						closeDone()
						return
					}
				}
			}
		}
	}()

	// Wait for remote shell exit in a dedicated goroutine so either side closing
	// cleanly tears down the other.
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- session.Wait()
	}()

	select {
	case waitErr := <-waitCh:
		// Wait briefly for stdout/stderr readers to flush remaining output.
		pipeDone := make(chan struct{})
		go func() {
			pipeWG.Wait()
			close(pipeDone)
		}()
		select {
		case <-pipeDone:
		case <-time.After(2 * time.Second):
		}

		exitCode := 0
		exitReason := "shell_exit"
		if waitErr != nil {
			var sshExit *ssh.ExitError
			if errors.As(waitErr, &sshExit) {
				exitCode = sshExit.ExitStatus()
				exitReason = "shell_exit"
			} else {
				exitCode = -1
				exitReason = "ssh_closed"
			}
		}
		setReason(exitReason)
		_ = writeTextJSON(terminalServerMessage{
			Type:   "exit",
			Code:   &exitCode,
			Reason: exitReason,
		})
		_ = writeControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, exitReason))
		closeDone()

	case <-done:
		closeStdin()
		_ = session.Close()
		_ = sshClient.Close()
		<-waitCh
	}

	// Ensure all sockets & sessions are closed before waiting on goroutines so zero
	// goroutines leak after handler return.
	_ = session.Close()
	_ = sshClient.Close()
	_ = wsConn.Close()
	pipeWG.Wait()
	auxWG.Wait()

	closedAt := s.now().UTC()
	dur := closedAt.Sub(openedAt).Round(time.Second)
	if dur < 0 {
		dur = 0
	}
	auditCtx, cancelAudit := context.WithTimeout(context.Background(), terminalAuditWriteLimit)
	defer cancelAudit()
	_, _ = s.store.AppendAuditLog(auditCtx, AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       closedAt,
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     targetLabel,
		Action:          "web_ssh_close",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("SSH 网页终端会话已关闭（%s，session=%s，时长=%s，原因=%s）。", targetStr, sessionID, dur, getReason()),
		ViaConfirmation: false,
	})
}
