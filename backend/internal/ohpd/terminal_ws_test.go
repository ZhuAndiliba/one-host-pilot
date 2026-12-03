package ohpd

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"one-host-pilot/backend/internal/protocol"
)

type testSSHKeyPair struct {
	privateKeyPath string
	signer         ssh.Signer
	authorizedPub  ssh.PublicKey
}

func generateTestEd25519Key(t *testing.T, dir, filename string) testSSHKeyPair {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	pemBlock, err := ssh.MarshalPrivateKey(priv, "ohp-test")
	if err != nil {
		t.Fatalf("marshal ssh private key: %v", err)
	}
	keyPath := filepath.Join(dir, filename)
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(pemBlock), 0o600); err != nil {
		t.Fatalf("write private key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer from key: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("ssh pubkey: %v", err)
	}
	return testSSHKeyPair{
		privateKeyPath: keyPath,
		signer:         signer,
		authorizedPub:  sshPub,
	}
}

type testSSHPTYEvent struct {
	cols uint32
	rows uint32
}

type testInProcessSSHServer struct {
	host       string
	port       int
	hostKey    ssh.PublicKey
	listener   net.Listener
	mu         sync.Mutex
	ptySize    testSSHPTYEvent
	resizes    []testSSHPTYEvent
	wg         sync.WaitGroup
}

func startTestInProcessSSHServer(t *testing.T, authorizedPub ssh.PublicKey, hostSigners ...ssh.Signer) *testInProcessSSHServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen test ssh server: %v", err)
	}
	host, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split ssh addr: %v", err)
	}
	port, _ := strconv.Atoi(portStr)

	authKeyBytes := authorizedPub.Marshal()
	srvCfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), authKeyBytes) {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("unauthorized key")
		},
	}
	for _, hs := range hostSigners {
		srvCfg.AddHostKey(hs)
	}

	ts := &testInProcessSSHServer{
		host:     host,
		port:     port,
		hostKey:  hostSigners[0].PublicKey(),
		listener: ln,
	}

	ts.wg.Add(1)
	go func() {
		defer ts.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			ts.wg.Add(1)
			go func(c net.Conn) {
				defer ts.wg.Done()
				ts.handleConn(c, srvCfg)
			}(conn)
		}
	}()

	t.Cleanup(func() {
		_ = ln.Close()
		ts.wg.Wait()
	})
	return ts
}

func (ts *testInProcessSSHServer) handleConn(raw net.Conn, cfg *ssh.ServerConfig) {
	defer raw.Close()
	sconn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		return
	}
	defer sconn.Close()

	go func() {
		for req := range reqs {
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		}
	}()

	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, "unknown channel type")
			continue
		}
		ch, creqs, err := newChan.Accept()
		if err != nil {
			continue
		}
		go ts.handleSession(ch, creqs)
	}
}

func (ts *testInProcessSSHServer) handleSession(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()

	shellStarted := make(chan struct{})
	var startOnce sync.Once
	go func() {
		for req := range reqs {
			switch req.Type {
			case "pty-req":
				// payload: string term, uint32 cols, uint32 rows, ...
				if len(req.Payload) >= 4 {
					termLen := int(binary.BigEndian.Uint32(req.Payload[:4]))
					off := 4 + termLen
					if len(req.Payload) >= off+8 {
						cols := binary.BigEndian.Uint32(req.Payload[off : off+4])
						rows := binary.BigEndian.Uint32(req.Payload[off+4 : off+8])
						ts.mu.Lock()
						ts.ptySize = testSSHPTYEvent{cols: cols, rows: rows}
						ts.mu.Unlock()
					}
				}
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
			case "window-change":
				if len(req.Payload) >= 8 {
					cols := binary.BigEndian.Uint32(req.Payload[0:4])
					rows := binary.BigEndian.Uint32(req.Payload[4:8])
					ts.mu.Lock()
					ts.resizes = append(ts.resizes, testSSHPTYEvent{cols: cols, rows: rows})
					ts.mu.Unlock()
				}
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
			case "shell":
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
				startOnce.Do(func() { close(shellStarted) })
			default:
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
			}
		}
	}()

	<-shellStarted
	_, _ = io.WriteString(ch, "OHP_TEST_SHELL_READY\r\n")

	reader := bufio.NewReader(ch)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(line)
			if trimmed == "exit" {
				_, _ = io.WriteString(ch, "BYE\r\n")
				var status [4]byte
				binary.BigEndian.PutUint32(status[:], 0)
				_, _ = ch.SendRequest("exit-status", false, status[:])
				return
			}
			_, _ = io.WriteString(ch, "ECHO:"+trimmed+"\r\n")
		}
		if err != nil {
			return
		}
	}
}

func TestWebSSHTerminal_FullPTYResizeAuditAndSecurityGuards(t *testing.T) {
	tmp := t.TempDir()
	clientKey := generateTestEd25519Key(t, tmp, "ohp_ed25519")
	hostKey := generateTestEd25519Key(t, tmp, "host_ed25519")
	otherHostKey := generateTestEd25519Key(t, tmp, "other_host_ed25519")
	knownHostsPath := filepath.Join(tmp, "known_hosts")

	sshSrv := startTestInProcessSSHServer(t, clientKey.authorizedPub, hostKey.signer)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.LocalHostID = "none"
	cfg.AdminKey = "test-admin-secret-key-999"
	cfg.MasterSSHKeyPath = clientKey.privateKeyPath
	cfg.MasterSSHKnownHosts = knownHostsPath
	cfg.CORSAllowedOrigins = []string{"http://localhost:5173"}
	srv := NewServer(cfg, store)

	now := time.Date(2026, 12, 3, 5, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	authHeaders := map[string]string{"X-OHP-Admin-Key": cfg.AdminKey}

	// Register online host & disconnected host.
	regOnline := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID: "host-term-1", Name: "Term Node 1", IP: sshSrv.host,
	}, authHeaders)
	var onlineCred protocol.RegisterHostResponse
	_ = json.Unmarshal(regOnline.Body.Bytes(), &onlineCred)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-term-1", CredentialID: onlineCred.CredentialID, ProbeVersion: "0.3.2",
		Seq: 1, CollectedAt: now, PayloadDigest: "sha256:term-1",
	}, probeHeaders(onlineCred))

	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID: "host-term-off", Name: "Offline Node", IP: sshSrv.host,
	}, authHeaders)

	// 1. Unauthenticated requests -> 401; ProbeOnlyHandler (:19114) -> 404.
	unauthPre := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-term-1/terminal/preflight", nil, nil)
	if unauthPre.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauth preflight, got %d", unauthPre.Code)
	}
	unauthWS := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-term-1/terminal/ws", nil, nil)
	if unauthWS.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauth ws, got %d", unauthWS.Code)
	}
	for _, p := range []string{"/api/v1/hosts/host-term-1/terminal/preflight", "/api/v1/hosts/host-term-1/terminal/ws"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		srv.ProbeOnlyHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on ProbeOnlyHandler for %s, got %d", p, rec.Code)
		}
	}

	// 2. Preflight before SSH config -> ok=false, reason=ssh_not_configured.
	preNoSSH := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-term-1/terminal/preflight", nil, authHeaders)
	if preNoSSH.Code != http.StatusOK {
		t.Fatalf("preflight failed: %d %s", preNoSSH.Code, preNoSSH.Body.String())
	}
	var preNoSSHResp protocol.TerminalPreflightResponse
	_ = json.Unmarshal(preNoSSH.Body.Bytes(), &preNoSSHResp)
	if preNoSSHResp.OK || preNoSSHResp.Reason != "ssh_not_configured" || !preNoSSHResp.KeyReady {
		t.Fatalf("unexpected preflight without ssh config: %+v", preNoSSHResp)
	}

	// Configure SSH for both hosts pointing to our in-process SSH server.
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID: "host-term-1", SSHHost: sshSrv.host, SSHPort: sshSrv.port, SSHUser: "root", PubkeyInstalled: true,
	}, now)
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID: "host-term-off", SSHHost: sshSrv.host, SSHPort: sshSrv.port, SSHUser: "root", PubkeyInstalled: true,
	}, now)

	// 3. Disconnected host -> preflight host_disconnected; /ws -> 409 + blocked audit.
	preOff := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-term-off/terminal/preflight", nil, authHeaders)
	var preOffResp protocol.TerminalPreflightResponse
	_ = json.Unmarshal(preOff.Body.Bytes(), &preOffResp)
	if preOffResp.OK || preOffResp.Reason != "host_disconnected" {
		t.Fatalf("expected host_disconnected preflight, got %+v", preOffResp)
	}
	wsOff := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-term-off/terminal/ws", nil, authHeaders)
	if wsOff.Code != http.StatusConflict {
		t.Fatalf("expected 409 on disconnected host ws, got %d: %s", wsOff.Code, wsOff.Body.String())
	}
	offAudits, _ := store.ListAuditLogs(context.Background(), "host-term-off", 10)
	if len(offAudits) == 0 || offAudits[0].Action != "web_ssh_open" || offAudits[0].Result != protocol.AuditResultBlocked {
		t.Fatalf("expected blocked web_ssh_open audit log, got %+v", offAudits)
	}

	// 4. Preflight ready for online host with SSH configured.
	preOK := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-term-1/terminal/preflight", nil, authHeaders)
	var preOKResp protocol.TerminalPreflightResponse
	_ = json.Unmarshal(preOK.Body.Bytes(), &preOKResp)
	if !preOKResp.OK || !preOKResp.SSHConfigured || !preOKResp.KeyReady || preOKResp.SSHPort != sshSrv.port || preOKResp.Reason != "" {
		t.Fatalf("expected ready preflight, got %+v", preOKResp)
	}

	// 5. Real HTTP server for WebSocket dialing tests.
	httpSrv := httptest.NewServer(srv)
	defer httpSrv.Close()
	wsBase := "ws" + strings.TrimPrefix(httpSrv.URL, "http")

	// 5a. Cross-origin mismatch -> 403 Forbidden.
	badOriginHdr := http.Header{
		"X-OHP-Admin-Key": []string{cfg.AdminKey},
		"Origin":          []string{"https://evil.example"},
	}
	_, badResp, err := websocket.DefaultDialer.Dial(wsBase+"/api/v1/hosts/host-term-1/terminal/ws", badOriginHdr)
	if err == nil || badResp == nil || badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on mismatched Origin, got err=%v resp=%v", err, badResp)
	}

	// 5b. Full interactive PTY echo + resize + ping/pong + clean exit + TOFU known_hosts + audit logs!
	sameOriginHdr := http.Header{
		"X-OHP-Admin-Key": []string{cfg.AdminKey},
		"Origin":          []string{httpSrv.URL},
	}
	wsConn, resp, err := websocket.DefaultDialer.Dial(wsBase+"/api/v1/hosts/host-term-1/terminal/ws?cols=110&rows=34", sameOriginHdr)
	if err != nil {
		t.Fatalf("dial terminal ws failed: %v resp=%v", err, resp)
	}

	// Expect JSON "ready" frame first.
	msgType, raw, err := wsConn.ReadMessage()
	if err != nil || msgType != websocket.TextMessage {
		t.Fatalf("expected ready text frame, got type=%d err=%v", msgType, err)
	}
	var readyMsg terminalServerMessage
	_ = json.Unmarshal(raw, &readyMsg)
	if readyMsg.Type != "ready" || readyMsg.SessionID == "" || !strings.Contains(readyMsg.SSHTarget, "root@127.0.0.1:") {
		t.Fatalf("unexpected ready message: %+v", readyMsg)
	}

	// Send resize + ping + secret input + exit, collecting binary PTY output & exit frame.
	const typedSecret = "SUPER_SECRET_PASSWORD_DO_NOT_AUDIT_12345"
	if err := wsConn.WriteJSON(terminalClientMessage{Type: "resize", Cols: 140, Rows: 44}); err != nil {
		t.Fatalf("write resize: %v", err)
	}
	if err := wsConn.WriteJSON(terminalClientMessage{Type: "ping"}); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	if err := wsConn.WriteJSON(terminalClientMessage{Type: "input", Data: typedSecret + "\n"}); err != nil {
		t.Fatalf("write input: %v", err)
	}

	var ptyBuf strings.Builder
	var sawPong bool
	var sawExit bool
	exitSent := false
	_ = wsConn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for !sawExit {
		mt, data, rerr := wsConn.ReadMessage()
		if rerr != nil {
			t.Fatalf("read ws frame before exit: %v (pty=%q)", rerr, ptyBuf.String())
		}
		if mt == websocket.BinaryMessage {
			ptyBuf.Write(data)
			if !exitSent && strings.Contains(ptyBuf.String(), "ECHO:"+typedSecret) {
				exitSent = true
				_ = wsConn.WriteJSON(terminalClientMessage{Type: "input", Data: "exit\n"})
			}
		} else if mt == websocket.TextMessage {
			var sm terminalServerMessage
			_ = json.Unmarshal(data, &sm)
			switch sm.Type {
			case "pong":
				sawPong = true
			case "exit":
				if sm.Code == nil || *sm.Code != 0 {
					t.Fatalf("expected exit code 0, got %+v", sm)
				}
				sawExit = true
			case "error":
				t.Fatalf("unexpected server error frame: %+v", sm)
			}
		}
	}
	_ = wsConn.Close()

	if !sawPong || !strings.Contains(ptyBuf.String(), "OHP_TEST_SHELL_READY") || !strings.Contains(ptyBuf.String(), "BYE") {
		t.Fatalf("missing expected PTY output or pong: pong=%v pty=%q", sawPong, ptyBuf.String())
	}

	// Verify SSH server received initial PTY size (110x34) and window-change (140x44).
	sshSrv.mu.Lock()
	gotInit := sshSrv.ptySize
	gotResizes := append([]testSSHPTYEvent(nil), sshSrv.resizes...)
	sshSrv.mu.Unlock()
	if gotInit.cols != 110 || gotInit.rows != 34 {
		t.Fatalf("expected initial PTY 110x34, got %+v", gotInit)
	}
	if len(gotResizes) == 0 || gotResizes[0].cols != 140 || gotResizes[0].rows != 44 {
		t.Fatalf("expected resize 140x44, got %+v", gotResizes)
	}

	// Verify TOFU wrote known_hosts with 0600 permissions.
	khInfo, err := os.Stat(knownHostsPath)
	if err != nil {
		t.Fatalf("expected known_hosts created by TOFU: %v", err)
	}
	if khInfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected known_hosts mode 0600, got %o", khInfo.Mode().Perm())
	}

	// Wait briefly for server handler defer to write web_ssh_close audit entry.
	var sawOpen, sawClose bool
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		audits, _ := store.ListAuditLogs(context.Background(), "host-term-1", 20)
		sawOpen, sawClose = false, false
		for _, a := range audits {
			if strings.Contains(a.Detail, typedSecret) {
				t.Fatalf("SECURITY VIOLATION: typed terminal input leaked into audit log: %+v", a)
			}
			if a.Action == "web_ssh_open" && a.Result == protocol.AuditResultSuccess {
				sawOpen = true
			}
			if a.Action == "web_ssh_close" && a.Result == protocol.AuditResultSuccess {
				sawClose = true
			}
		}
		if sawOpen && sawClose {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !sawOpen || !sawClose {
		t.Fatalf("expected web_ssh_open + web_ssh_close audit logs, got open=%v close=%v", sawOpen, sawClose)
	}

	// 6. known_hosts mismatch -> REJECTED with error frame + failed web_ssh_open audit!
	tamperedLine := knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort(sshSrv.host, strconv.Itoa(sshSrv.port)))}, otherHostKey.signer.PublicKey())
	if err := os.WriteFile(knownHostsPath, []byte(tamperedLine+"\n"), 0o600); err != nil {
		t.Fatalf("overwrite known_hosts: %v", err)
	}
	wsMismatch, _, err := websocket.DefaultDialer.Dial(wsBase+"/api/v1/hosts/host-term-1/terminal/ws", sameOriginHdr)
	if err != nil {
		t.Fatalf("dial ws for mismatch check: %v", err)
	}
	_ = wsMismatch.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, errRaw, rerr := wsMismatch.ReadMessage()
	_ = wsMismatch.Close()
	if rerr != nil {
		t.Fatalf("expected JSON error frame on known_hosts mismatch, got read err=%v", rerr)
	}
	var errMsg terminalServerMessage
	_ = json.Unmarshal(errRaw, &errMsg)
	if errMsg.Type != "error" || !strings.Contains(errMsg.Message, "known_hosts") {
		t.Fatalf("expected known_hosts mismatch error frame, got %+v", errMsg)
	}

	// 7. Disabling web-ssh plugin blocks BOTH /preflight and /ws with 403 plugin_disabled!
	dis := false
	_ = doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/web-ssh", protocol.PatchPluginRequest{Enabled: &dis}, authHeaders)
	for _, p := range []string{"/api/v1/hosts/host-term-1/terminal/preflight", "/api/v1/hosts/host-term-1/terminal/ws"} {
		rec := doJSONReq(t, srv, http.MethodGet, p, nil, authHeaders)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"plugin_disabled"`) {
			t.Fatalf("expected 403 plugin_disabled for %s, got %d: %s", p, rec.Code, rec.Body.String())
		}
	}
}

func TestWebSSHTerminal_MultiHostKeyAlgorithmPreferenceMatchesKnownHosts(t *testing.T) {
	tmp := t.TempDir()
	clientKey := generateTestEd25519Key(t, tmp, "ohp_ed25519")
	hostEd25519 := generateTestEd25519Key(t, tmp, "host_ed25519")

	ecdsaPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa key: %v", err)
	}
	hostECDSA, err := ssh.NewSignerFromKey(ecdsaPriv)
	if err != nil {
		t.Fatalf("ecdsa signer: %v", err)
	}

	// Server offers BOTH ECDSA P-256 and Ed25519 (like Ubuntu sshd).
	sshSrv := startTestInProcessSSHServer(t, clientKey.authorizedPub, hostECDSA, hostEd25519.signer)
	addr := net.JoinHostPort(sshSrv.host, strconv.Itoa(sshSrv.port))
	normHost := knownhosts.Normalize(addr)

	knownHostsPath := filepath.Join(tmp, "known_hosts")

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.LocalHostID = "none"
	cfg.MasterSSHKeyPath = clientKey.privateKeyPath
	cfg.MasterSSHKnownHosts = knownHostsPath
	srv := NewServer(cfg, store)

	now := time.Date(2026, 12, 3, 5, 10, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID: "host-multi-key", Name: "Multi-Key SSH Node", IP: sshSrv.host,
	}, nil)
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: "host-multi-key", CredentialID: reg.CredentialID, ProbeVersion: "0.3.2",
		Seq: 1, CollectedAt: now, PayloadDigest: "sha256:mk-1",
	}, probeHeaders(reg))
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID: "host-multi-key", SSHHost: sshSrv.host, SSHPort: sshSrv.port, SSHUser: "root", PubkeyInstalled: true,
	}, now)

	httpSrv := httptest.NewServer(srv)
	defer httpSrv.Close()
	wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/api/v1/hosts/host-multi-key/terminal/ws"

	dialAndExpectReady := func(label string) {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		if err != nil {
			t.Fatalf("[%s] dial ws failed: %v", label, err)
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("[%s] read ready failed: %v", label, err)
		}
		var msg terminalServerMessage
		_ = json.Unmarshal(raw, &msg)
		if msg.Type != "ready" {
			t.Fatalf("[%s] expected ready frame, got %+v", label, msg)
		}
		_ = conn.WriteJSON(terminalClientMessage{Type: "input", Data: "exit\n"})
	}

	// Case 1: known_hosts contains ONLY plain ssh-ed25519 (OpenSSH default).
	// Go x/crypto/ssh MUST negotiate ssh-ed25519 instead of ecdsa-sha2-nistp256!
	edLine := knownhosts.Line([]string{normHost}, hostEd25519.signer.PublicKey())
	if err := os.WriteFile(knownHostsPath, []byte(edLine+"\n"), 0o600); err != nil {
		t.Fatalf("write ed25519 known_hosts: %v", err)
	}
	dialAndExpectReady("plain-ed25519")

	// Case 2: known_hosts contains ONLY a hashed |1|... ecdsa-sha2-nistp256 entry!
	// preferredHostKeyAlgorithms MUST detect the hashed entry and negotiate ecdsa-sha2-nistp256!
	hashedHost := knownhosts.HashHostname(normHost)
	ecdsaLine := knownhosts.Line([]string{hashedHost}, hostECDSA.PublicKey())
	if err := os.WriteFile(knownHostsPath, []byte(ecdsaLine+"\n"), 0o600); err != nil {
		t.Fatalf("write hashed ecdsa known_hosts: %v", err)
	}
	dialAndExpectReady("hashed-ecdsa")
}

func TestPreferredHostKeyAlgorithmsSinglePass(t *testing.T) {
	tmp := t.TempDir()
	edKey := generateTestEd25519Key(t, tmp, "ed_host")

	ecdsaPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa: %v", err)
	}
	ecdsaSigner, err := ssh.NewSignerFromKey(ecdsaPriv)
	if err != nil {
		t.Fatalf("ecdsa signer: %v", err)
	}

	knownHostsPath := filepath.Join(tmp, "known_hosts")
	hashedNon22 := knownhosts.HashHostname("[10.20.30.40]:2222")
	content := strings.Join([]string{
		"# comment line",
		"not-a-valid-known-hosts-line",
		"@revoked 10.20.30.40 " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(edKey.signer.PublicKey()))),
		knownhosts.Line([]string{"10.20.30.41"}, edKey.signer.PublicKey()),
		knownhosts.Line([]string{hashedNon22}, ecdsaSigner.PublicKey()),
	}, "\n") + "\n"
	if err := os.WriteFile(knownHostsPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write known_hosts: %v", err)
	}

	cfg := DefaultConfig()
	cfg.MasterSSHKnownHosts = knownHostsPath
	srv := NewServer(cfg, NewMemStore())

	// Plain port 22 entry -> ssh-ed25519 promoted first.
	algosPlain := srv.preferredHostKeyAlgorithms("10.20.30.41:22")
	if len(algosPlain) == 0 || algosPlain[0] != ssh.KeyAlgoED25519 {
		t.Fatalf("expected ssh-ed25519 first for plain port-22 host, got %v", algosPlain)
	}

	// Hashed non-22 entry -> ecdsa-sha2-nistp256 promoted first!
	algosHashed := srv.preferredHostKeyAlgorithms("10.20.30.40:2222")
	if len(algosHashed) == 0 || algosHashed[0] != ssh.KeyAlgoECDSA256 {
		t.Fatalf("expected ecdsa-sha2-nistp256 first for hashed [host]:2222 entry, got %v", algosHashed)
	}

	// Revoked line is ignored -> falls back cleanly to default order.
	algosRevoked := srv.preferredHostKeyAlgorithms("10.20.30.40:22")
	if len(algosRevoked) == 0 || algosRevoked[0] != defaultSSHHostKeyAlgorithms[0] {
		t.Fatalf("expected default order for revoked/unknown host, got %v", algosRevoked)
	}
}
