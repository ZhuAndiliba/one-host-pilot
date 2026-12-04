package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"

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

func init() {
	RegisterPlugin(webSSHPlugin{})
}

type webSSHPlugin struct{}

func (webSSHPlugin) Manifest() PluginManifest {
	return PluginManifest{
		ID:            webSSHPluginID,
		Name:          "SSH 网页终端",
		ShortDesc:     "复用主控专用 Ed25519 SSH 密钥与主机 SSH 配置，在单机详情页提供交互式浏览器 SSH 终端会话并记录完整连接审计。",
		Category:      "security",
		CategoryLabel: "安全",
		Scope:         PluginScopeHost,
		DefaultEnabled: true,
		DisableImpactNote: "停用后隐藏单机「SSH 终端」页签并阻断网页终端连接接口，不影响宿主机 sshd 服务与已保存的主机 SSH 配置。",
		Contributes: protocol.PluginContributions{
			HostTabs: []string{"SSH 终端"},
		},
		SortOrder: 11,
		Author:    "One-Host Pilot",
		Version:   "1.0.0",
	}
}

func (webSSHPlugin) RegisterRoutes(mux *http.ServeMux, s *Server) {
	mux.HandleFunc("GET /api/v1/hosts/{id}/terminal/preflight", s.handleHostTerminalPreflight)
	mux.HandleFunc("GET /api/v1/hosts/{id}/terminal/ws", s.handleHostTerminalWS)
}

func (webSSHPlugin) RuntimeProvider() RuntimeProvider {
	return nil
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
	return s.requirePluginEnabledWithMessage(w, r, webSSHPluginID, "插件 SSH 网页终端 已停用")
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

	sshClient, err := s.dialSSHAddress(r.Context(), sshHost, sshPort, sshUser, signer, terminalSSHDialTimeout)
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
