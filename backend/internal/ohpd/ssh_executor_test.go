package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func TestShellQuoteAndSSHTargetValidation(t *testing.T) {
	if got := ShellQuote("hello"); got != "'hello'" {
		t.Fatalf("ShellQuote simple: got %q", got)
	}
	if got := ShellQuote("it's;rm -rf /"); got != `'it'\''s;rm -rf /'` {
		t.Fatalf("ShellQuote single-quote escape: got %q", got)
	}

	validCases := []struct {
		host string
		port int
		user string
	}{
		{"10.0.0.5", 22, "root"},
		{"kr-a.example.com", 2222, "ubuntu"},
		{"2001:db8::1", 22, "ops_user-1"},
	}
	for _, tc := range validCases {
		if err := ValidateSSHTarget(tc.host, tc.port, tc.user); err != nil {
			t.Fatalf("expected valid target %+v, got %v", tc, err)
		}
	}

	invalidCases := []struct {
		name string
		host string
		port int
		user string
	}{
		{"option injection host", "-oProxyCommand=id", 22, "root"},
		{"shell semicolon host", "1.2.3.4;id", 22, "root"},
		{"space in host", "1.2.3.4 5.6.7.8", 22, "root"},
		{"empty host", "", 22, "root"},
		{"option injection user", "1.2.3.4", 22, "-root"},
		{"shell user", "1.2.3.4", 22, "root;id"},
		{"port 0", "1.2.3.4", 0, "root"},
		{"port 70000", "1.2.3.4", 70000, "root"},
	}
	for _, tc := range invalidCases {
		if err := ValidateSSHTarget(tc.host, tc.port, tc.user); err == nil {
			t.Fatalf("%s: expected validation error, got nil", tc.name)
		}
	}
}

func TestHostSSHConfig_IsLocalHostAndOptionInjectionRejected(t *testing.T) {
	tmp := t.TempDir()
	pubPath := filepath.Join(tmp, "ohp_ed25519.pub")
	_ = os.WriteFile(pubPath, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIP12TestKey ohp-master@test\n"), 0o644)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.LocalHostID = "host-ubuntu-main"
	cfg.DefaultProbeServerURL = "http://203.0.113.10:19114"
	cfg.MasterSSHPubkeyPath = pubPath
	srv := NewServer(cfg, store)

	// Register master host and remote host.
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-ubuntu-main", Name: "Master", IP: "10.0.0.10"}, nil)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{ID: "host-kra", Name: "krA"}, nil)

	// Kernel info exposes defaultProbeServerUrl.
	kRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/kernel/info", nil, nil)
	var kInfo protocol.KernelInfoResponse
	_ = json.Unmarshal(kRec.Body.Bytes(), &kInfo)
	if kInfo.DefaultProbeServerURL != "http://203.0.113.10:19114" {
		t.Fatalf("expected defaultProbeServerUrl, got %q", kInfo.DefaultProbeServerURL)
	}

	// Master host returns isLocalHost=true and local test OK without SSH.
	mRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-ubuntu-main/ssh-config", nil, nil)
	var mCfg protocol.HostSSHConfig
	_ = json.Unmarshal(mRec.Body.Bytes(), &mCfg)
	if !mCfg.IsLocalHost {
		t.Fatalf("expected isLocalHost=true for master host")
	}
	mTest := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ubuntu-main/ssh-config/test", nil, nil)
	if mTest.Code != http.StatusOK {
		t.Fatalf("expected 200 on local host ssh test, got %d", mTest.Code)
	}
	var mTestResp protocol.TestHostSSHResponse
	_ = json.Unmarshal(mTest.Body.Bytes(), &mTestResp)
	if !mTestResp.OK || mTestResp.SSHTarget != "local" {
		t.Fatalf("unexpected local ssh test resp: %+v", mTestResp)
	}

	// Remote host returns isLocalHost=false and rejects OpenSSH option injection with 400.
	rRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-kra/ssh-config", nil, nil)
	var rCfg protocol.HostSSHConfig
	_ = json.Unmarshal(rRec.Body.Bytes(), &rCfg)
	if rCfg.IsLocalHost {
		t.Fatalf("expected isLocalHost=false for remote host")
	}

	badPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/host-kra/ssh-config", protocol.UpsertHostSSHConfigRequest{
		SSHHost: "-oProxyCommand=id",
		SSHPort: 22,
		SSHUser: "root",
	}, nil)
	if badPut.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on -oProxyCommand=id, got %d (%s)", badPut.Code, badPut.Body.String())
	}
}

func TestRouterExecutor_RoutesLocalVsRemoteAndSSHArgsAndEnvSanitization(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.LocalHostID = "host-ubuntu-main"
	cfg.MasterSSHKeyPath = "/etc/ohp/ssh/ohp_ed25519"
	cfg.MasterSSHKnownHosts = "/etc/ohp/ssh/known_hosts"

	t0 := time.Date(2026, 12, 1, 22, 20, 0, 0, time.UTC)
	cred, _ := GenerateCredential("host-kra")
	_, _ = store.RegisterHost(context.Background(), protocol.RegisterHostRequest{ID: "host-kra", Name: "krA"}, cred, t0)
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID:  "host-kra",
		SSHHost: "203.0.113.55",
		SSHPort: 2222,
		SSHUser: "ubuntu",
	}, t0)

	var localCalled bool
	localExec := NewLocalExecutor()
	localExec.Runner = func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		localCalled = true
		return []byte("local-ok"), nil
	}

	var sshCalls [][]string
	sshExec := NewSSHExecutor(cfg, store)
	sshExec.Runner = func(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
		sshCalls = append(sshCalls, append([]string{name}, args...))
		remoteCmd := args[len(args)-1]
		if strings.Contains(remoteCmd, "docker inspect") {
			return []byte(`[{"Id":"abc","Name":"/app","Image":"nginx:latest","State":{"Status":"running"},"Config":{"Image":"nginx:latest","Env":["DB_PASSWORD=TOP_SECRET_VALUE","APP_ENV=prod"]}}]`), nil
		}
		return []byte("remote-ok"), nil
	}

	router := NewRouterExecutor("host-ubuntu-main", localExec, sshExec)

	// 1. Local host routes to LocalExecutor.
	if _, err := router.RunHostAction(context.Background(), "host-ubuntu-main", protocol.HostActionRequest{
		ActionCode:     "docker_restart",
		TargetObjectID: "web",
	}); err != nil {
		t.Fatalf("local action failed: %v", err)
	}
	if !localCalled || len(sshCalls) != 0 {
		t.Fatalf("expected local host to invoke LocalExecutor only")
	}

	// 2. Remote host routes to SSHExecutor with strict OpenSSH flags and sudo -n (non-root user ubuntu).
	if _, err := router.RunHostAction(context.Background(), "host-kra", protocol.HostActionRequest{
		ActionCode:     "ufw_allow",
		TargetObjectID: "18091/tcp",
		Params:         map[string]string{"port": "18091", "proto": "tcp", "comment": "probe"},
	}); err != nil {
		t.Fatalf("remote ufw_allow failed: %v", err)
	}
	if len(sshCalls) != 1 {
		t.Fatalf("expected 1 ssh call, got %d", len(sshCalls))
	}
	call := sshCalls[0]
	joined := strings.Join(call, " ")
	if call[0] != "/usr/bin/ssh" ||
		!strings.Contains(joined, "-i /etc/ohp/ssh/ohp_ed25519") ||
		!strings.Contains(joined, "-p 2222") ||
		!strings.Contains(joined, "BatchMode=yes") ||
		!strings.Contains(joined, "IdentitiesOnly=yes") ||
		!strings.Contains(joined, "StrictHostKeyChecking=accept-new") ||
		!strings.Contains(joined, "-- ubuntu@203.0.113.55") ||
		!strings.Contains(call[len(call)-1], "sudo -n ufw 'allow' '18091/tcp' 'comment' 'probe'") {
		t.Fatalf("unexpected SSH invocation: %#v", call)
	}

	// 3. Remote InspectDockerContainer strips Env VALUES strictly on Go side.
	summary, err := router.InspectDockerContainer(context.Background(), "host-kra", "app")
	if err != nil {
		t.Fatalf("remote docker inspect failed: %v", err)
	}
	summaryBytes, _ := json.Marshal(summary)
	if strings.Contains(string(summaryBytes), "TOP_SECRET_VALUE") {
		t.Fatalf("SECURITY VIOLATION: env value leaked in remote docker inspect: %s", string(summaryBytes))
	}
	if len(summary.EnvKeys) != 2 || summary.EnvKeys[0] != "APP_ENV" || summary.EnvKeys[1] != "DB_PASSWORD" {
		t.Fatalf("unexpected remote envKeys: %+v", summary.EnvKeys)
	}
}

func TestSSHConnectivityTestAndRemoteProbeInstallWithTokenRedaction(t *testing.T) {
	tmp := t.TempDir()
	scriptPath := filepath.Join(tmp, "install-probe.sh")
	scriptBody := "#!/usr/bin/env bash\necho installing\n"
	_ = os.WriteFile(scriptPath, []byte(scriptBody), 0o755)
	pubPath := filepath.Join(tmp, "ohp_ed25519.pub")
	_ = os.WriteFile(pubPath, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIRemoteInstallKey ohp-master@test\n"), 0o644)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.LocalHostID = "host-ubuntu-main"
	cfg.DefaultProbeServerURL = "http://203.0.113.10:19114"
	cfg.InstallScriptPath = scriptPath
	cfg.MasterSSHPubkeyPath = pubPath
	srv := NewServer(cfg, store)

	// Register brand-new disconnected remote host krA (no IP yet).
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "host-kra",
		Name: "krA Seoul",
	}, nil)

	var capturedStdin []byte
	var capturedRemoteCmd string
	srv.SetSSHRunner(func(_ context.Context, stdin []byte, _ string, args ...string) ([]byte, error) {
		remoteCmd := args[len(args)-1]
		if strings.Contains(remoteCmd, "uname -m") {
			return []byte("krA-node\nx86_64\nUbuntu 22.04.4 LTS\n"), nil
		}
		if strings.Contains(remoteCmd, "mktemp /tmp/ohp-install.XXXXXX.sh") {
			capturedStdin = append([]byte(nil), stdin...)
			capturedRemoteCmd = remoteCmd
			// Simulate noisy output accidentally echoing the --token value to verify redaction!
			idx := strings.Index(remoteCmd, "--token '")
			leaked := ""
			if idx >= 0 {
				rest := remoteCmd[idx+len("--token '"):]
				if end := strings.IndexByte(rest, '\''); end > 0 {
					leaked = rest[:end]
				}
			}
			return []byte("OHP install complete. debug_echo=" + leaked + "\n"), nil
		}
		return nil, errors.New("unexpected command")
	})

	// 1. Test SSH connectivity with inline sshHost override -> saves pubkeyInstalled=true & backfills host IP.
	testRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-kra/ssh-config/test", protocol.TestHostSSHRequest{
		SSHHost: "198.51.100.88",
		SSHPort: 22,
		SSHUser: "root",
	}, nil)
	if testRec.Code != http.StatusOK {
		t.Fatalf("ssh-config/test failed: %d %s", testRec.Code, testRec.Body.String())
	}
	var testResp protocol.TestHostSSHResponse
	_ = json.Unmarshal(testRec.Body.Bytes(), &testResp)
	if !testResp.OK || testResp.RemoteHostname != "krA-node" || testResp.RemoteArch != "x86_64" || testResp.RemoteOS != "Ubuntu 22.04.4 LTS" {
		t.Fatalf("unexpected ssh test response: %+v", testResp)
	}

	hostRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-kra", nil, nil)
	var hostNode protocol.ServerNode
	_ = json.Unmarshal(hostRec.Body.Bytes(), &hostNode)
	if hostNode.IP != "198.51.100.88" {
		t.Fatalf("expected hosts.ip to be backfilled to 198.51.100.88, got %q", hostNode.IP)
	}

	// 2. Remote probe install without viaConfirmation -> 400 + blocked audit.
	unconfRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-kra/probe/remote-install", protocol.RemoteInstallProbeRequest{
		ServerURL:       "http://203.0.113.10:19114",
		ViaConfirmation: false,
	}, nil)
	if unconfRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when viaConfirmation=false, got %d (%s)", unconfRec.Code, unconfRec.Body.String())
	}

	// 3. Remote probe install with viaConfirmation=true SUCCEEDS even while host-kra is disconnected!
	instRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-kra/probe/remote-install", protocol.RemoteInstallProbeRequest{
		ViaConfirmation: true,
		Actor:           "lin-admin",
	}, nil)
	if instRec.Code != http.StatusOK {
		t.Fatalf("remote-install failed: %d %s", instRec.Code, instRec.Body.String())
	}
	var instResp protocol.RemoteInstallProbeResponse
	_ = json.Unmarshal(instRec.Body.Bytes(), &instResp)
	if !instResp.OK || instResp.CredentialID == "" || instResp.ServerURL != "http://203.0.113.10:19114" {
		t.Fatalf("unexpected remote-install resp: %+v", instResp)
	}
	if string(capturedStdin) != scriptBody {
		t.Fatalf("expected install-probe.sh piped via stdin, got %q", string(capturedStdin))
	}
	if strings.Contains(capturedRemoteCmd, "sudo -n bash") {
		t.Fatalf("expected root user NOT to prefix sudo -n, got %q", capturedRemoteCmd)
	}
	if !strings.Contains(capturedRemoteCmd, `trap 'rm -f "$tmp"' EXIT`) || !strings.Contains(capturedRemoteCmd, `bash "$tmp"`) || !strings.HasSuffix(capturedRemoteCmd, `</dev/null`) {
		t.Fatalf("expected temp-file execution with trap cleanup and </dev/null, got %q", capturedRemoteCmd)
	}

	// Verify token was REDACTED from output and never leaked in HTTP response or audit logs!
	if !strings.Contains(instResp.Output, "debug_echo=[REDACTED]") {
		t.Fatalf("expected token to be redacted in output, got %q", instResp.Output)
	}
	idx := strings.Index(capturedRemoteCmd, "--token '")
	rawToken := capturedRemoteCmd[idx+len("--token '"):]
	rawToken = rawToken[:strings.IndexByte(rawToken, '\'')]
	if rawToken == "" || strings.Contains(instRec.Body.String(), rawToken) {
		t.Fatalf("SECURITY VIOLATION: raw probe token leaked in remote-install response!")
	}
	audits, _ := store.ListAuditLogs(context.Background(), "host-kra", 20)
	var sawSSHTest, sawBlockedInst, sawSuccessInst bool
	for _, a := range audits {
		if strings.Contains(a.Detail, rawToken) {
			t.Fatalf("SECURITY VIOLATION: raw probe token leaked in audit log: %+v", a)
		}
		if a.Action == "ssh_test" && a.Result == protocol.AuditResultSuccess {
			sawSSHTest = true
		}
		if a.Action == "probe_remote_install" && a.Result == protocol.AuditResultBlocked {
			sawBlockedInst = true
		}
		if a.Action == "probe_remote_install" && a.Result == protocol.AuditResultSuccess {
			sawSuccessInst = true
		}
	}
	if !sawSSHTest || !sawBlockedInst || !sawSuccessInst {
		t.Fatalf("missing expected audit logs: sshTest=%v blockedInst=%v successInst=%v", sawSSHTest, sawBlockedInst, sawSuccessInst)
	}
}

func TestContainerMode_DisableLocalHostRoutesAllHostsViaSSH(t *testing.T) {
	// 1. LoadConfigFromEnv parses none / disabled / - (case-insensitive) into DisableLocalExec=true.
	for _, raw := range []string{"none", "NONE", "disabled", "Disabled", "-"} {
		t.Setenv("OHP_LOCAL_HOST_ID", raw)
		cfg, err := LoadConfigFromEnv()
		if err != nil {
			t.Fatalf("LoadConfigFromEnv(%q): %v", raw, err)
		}
		if !cfg.DisableLocalExec || cfg.LocalHostID != "" {
			t.Fatalf("OHP_LOCAL_HOST_ID=%q expected DisableLocalExec=true & LocalHostID=\"\", got disable=%v id=%q", raw, cfg.DisableLocalExec, cfg.LocalHostID)
		}
	}

	// Unset env var preserves backward-compatible DefaultLocalHostID.
	t.Setenv("OHP_LOCAL_HOST_ID", "")
	if err := os.Unsetenv("OHP_LOCAL_HOST_ID"); err != nil {
		t.Fatalf("unset OHP_LOCAL_HOST_ID: %v", err)
	}
	defaultCfg, err := LoadConfigFromEnv()
	if err != nil {
		t.Fatalf("LoadConfigFromEnv(unset): %v", err)
	}
	if defaultCfg.DisableLocalExec || defaultCfg.LocalHostID != DefaultLocalHostID {
		t.Fatalf("expected unset OHP_LOCAL_HOST_ID to default to %q, got disable=%v id=%q", DefaultLocalHostID, defaultCfg.DisableLocalExec, defaultCfg.LocalHostID)
	}

	// 2. Server constructed with LocalHostID="none" disables local execution even for host-ubuntu-main.
	tmp := t.TempDir()
	pubPath := filepath.Join(tmp, "ohp_ed25519.pub")
	_ = os.WriteFile(pubPath, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIContainerModeKey ohp-master@docker\n"), 0o644)

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.LocalHostID = "none"
	cfg.MasterSSHPubkeyPath = pubPath
	srv := NewServer(cfg, store)

	if srv.isLocalHost("host-ubuntu-main") {
		t.Fatalf("expected isLocalHost(host-ubuntu-main)==false when LocalHostID=none")
	}

	now := time.Date(2026, 12, 2, 11, 10, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "host-ubuntu-main",
		Name: "Ubuntu Docker Host",
		IP:   "203.0.113.10",
	}, nil)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register host failed: %d %s", regRec.Code, regRec.Body.String())
	}
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)

	// Mark host online so host actions pass the disconnect gate.
	repRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        "host-ubuntu-main",
		CredentialID:  reg.CredentialID,
		ProbeVersion:  "0.2.0",
		Seq:           1,
		CollectedAt:   now,
		PayloadDigest: "sha256:container-mode-1",
	}, probeHeaders(reg))
	if repRec.Code != http.StatusOK {
		t.Fatalf("probe report failed: %d %s", repRec.Code, repRec.Body.String())
	}

	// GET ssh-config explicitly serializes "isLocalHost":false in raw JSON.
	getRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/host-ubuntu-main/ssh-config", nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET ssh-config failed: %d %s", getRec.Code, getRec.Body.String())
	}
	if !strings.Contains(getRec.Body.String(), `"isLocalHost":false`) {
		t.Fatalf("expected explicit isLocalHost:false in JSON, got %s", getRec.Body.String())
	}

	// PUT ssh-config accepts host.docker.internal and keeps isLocalHost:false.
	putRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/host-ubuntu-main/ssh-config", protocol.UpsertHostSSHConfigRequest{
		SSHHost:         "host.docker.internal",
		SSHPort:         22,
		SSHUser:         "root",
		PubkeyInstalled: true,
	}, nil)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT ssh-config for host.docker.internal failed: %d %s", putRec.Code, putRec.Body.String())
	}
	if !strings.Contains(putRec.Body.String(), `"isLocalHost":false`) {
		t.Fatalf("expected explicit isLocalHost:false after PUT, got %s", putRec.Body.String())
	}

	// Wire fake SSH runner to verify BOTH ssh-config/test and host actions route via SSHExecutor!
	var sshCalls [][]string
	srv.SetSSHRunner(func(_ context.Context, _ []byte, name string, args ...string) ([]byte, error) {
		sshCalls = append(sshCalls, append([]string{name}, args...))
		remoteCmd := args[len(args)-1]
		if strings.Contains(remoteCmd, "uname -m") {
			return []byte("ubuntu-main\naarch64\nUbuntu 22.04.5 LTS\n"), nil
		}
		return []byte("web\n"), nil
	})

	testRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ubuntu-main/ssh-config/test", nil, nil)
	if testRec.Code != http.StatusOK {
		t.Fatalf("POST ssh-config/test failed: %d %s", testRec.Code, testRec.Body.String())
	}
	var testResp protocol.TestHostSSHResponse
	_ = json.Unmarshal(testRec.Body.Bytes(), &testResp)
	if !testResp.OK || testResp.SSHTarget != "root@host.docker.internal:22" || testResp.RemoteHostname != "ubuntu-main" {
		t.Fatalf("expected SSH test via root@host.docker.internal:22 (NOT local shortcut), got %+v", testResp)
	}

	actRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-ubuntu-main/actions", protocol.HostActionRequest{
		ActionCode:      "docker_restart",
		TargetType:      "docker",
		TargetObjectID:  "web",
		TargetLabel:     "web",
		ViaConfirmation: true,
		Actor:           "lin-admin",
	}, nil)
	if actRec.Code != http.StatusOK {
		t.Fatalf("host action via SSHExecutor failed: %d %s", actRec.Code, actRec.Body.String())
	}
	if len(sshCalls) != 2 {
		t.Fatalf("expected 2 SSH calls (1 test + 1 docker_restart), got %d", len(sshCalls))
	}
	actionCall := strings.Join(sshCalls[1], " ")
	if !strings.Contains(actionCall, "-- root@host.docker.internal") || !strings.Contains(actionCall, "docker restart 'web'") {
		t.Fatalf("expected host-ubuntu-main action routed via SSHExecutor to host.docker.internal, got %q", actionCall)
	}
}

func TestFormatSSHTestFailureMessage_Diagnostics(t *testing.T) {
	cases := []struct {
		name           string
		raw            string
		wantContains   []string
		wantNotContain []string
	}{
		{
			name: "password-only permission denied strips known_hosts warning",
			raw: "Warning: Permanently added '203.0.113.10' (ED25519) to the list of known hosts.\r\n" +
				"root@203.0.113.10: Permission denied (password).",
			wantContains: []string{
				"目标机 SSH 服务端未开启公钥认证（仅允许密码登录）",
				"PubkeyAuthentication yes",
				"（原始信息：root@203.0.113.10: Permission denied (password).）",
			},
			wantNotContain: []string{"Permanently added"},
		},
		{
			name: "keyboard-interactive only without publickey",
			raw:  "root@203.0.113.10: Permission denied (keyboard-interactive).",
			wantContains: []string{
				"目标机 SSH 服务端未开启公钥认证（仅允许密码登录）",
				"sshd -T",
			},
		},
		{
			name: "publickey rejected",
			raw: "Warning: Permanently added '[203.0.113.10]:2222' (ED25519) to the list of known hosts.\n" +
				"root@203.0.113.10: Permission denied (publickey,password).",
			wantContains: []string{
				"目标机未接受主控公钥",
				"~/.ssh/authorized_keys",
				"--ssh-pubkey",
				"（原始信息：root@203.0.113.10: Permission denied (publickey,password).）",
			},
			wantNotContain: []string{"Permanently added"},
		},
		{
			name: "host key identification changed",
			raw:  "@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\n@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\nHost key verification failed.",
			wantContains: []string{
				"目标主机 SSH 指纹已变更",
				"known_hosts",
			},
		},
		{
			name: "connection refused",
			raw:  "ssh: connect to host 203.0.113.10 port 22: Connection refused",
			wantContains: []string{
				"无法连接到目标主机的 SSH 端口",
				"Connection refused",
			},
		},
		{
			name: "connection timed out",
			raw:  "ssh: connect to host 203.0.113.10 port 22: Connection timed out",
			wantContains: []string{
				"无法连接到目标主机的 SSH 端口",
				"Connection timed out",
			},
		},
		{
			name: "no route to host",
			raw:  "ssh: connect to host 203.0.113.10 port 22: No route to host",
			wantContains: []string{
				"无法连接到目标主机的 SSH 端口",
				"No route to host",
			},
		},
		{
			name:         "fallback generic error",
			raw:          "kex_exchange_identification: Connection closed by remote host",
			wantContains: []string{"SSH 连通失败：kex_exchange_identification: Connection closed by remote host"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatSSHTestFailureMessage(tc.raw)
			for _, sub := range tc.wantContains {
				if !strings.Contains(got, sub) {
					t.Fatalf("expected diagnosis to contain %q, got %q", sub, got)
				}
			}
			for _, bad := range tc.wantNotContain {
				if strings.Contains(got, bad) {
					t.Fatalf("expected diagnosis NOT to contain %q, got %q", bad, got)
				}
			}
		})
	}
}

func TestHandleTestHostSSH_FormatsPasswordOnlyFailure(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "ohp_ed25519")
	pubPath := filepath.Join(dir, "ohp_ed25519.pub")
	if err := os.WriteFile(keyPath, []byte("dummy-key"), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	if err := os.WriteFile(pubPath, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestDiagKey ohp-master\n"), 0o644); err != nil {
		t.Fatalf("write pub: %v", err)
	}

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.MasterSSHKeyPath = keyPath
	cfg.MasterSSHPubkeyPath = pubPath
	cfg.MasterSSHKnownHosts = filepath.Join(dir, "known_hosts")
	cfg.LocalHostID = "none"
	cfg.DisableLocalExec = true
	srv := NewServer(cfg, store)

	t0 := time.Date(2026, 12, 7, 3, 20, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return t0 })

	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "host-diag-1",
		Name: "Diag Node",
		IP:   "203.0.113.10",
	}, nil)

	srv.SetSSHRunner(func(_ context.Context, _ []byte, _ string, _ ...string) ([]byte, error) {
		return []byte("Warning: Permanently added '203.0.113.10' (ED25519) to the list of known hosts.\nroot@203.0.113.10: Permission denied (password).\n"), errors.New("exit status 255")
	})

	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-diag-1/ssh-config/test", protocol.TestHostSSHRequest{
		SSHHost: "203.0.113.10",
		SSHPort: 22,
		SSHUser: "root",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on ssh-config/test failure response, got %d %s", rec.Code, rec.Body.String())
	}
	var resp protocol.TestHostSSHResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.OK {
		t.Fatalf("expected ok=false, got %+v", resp)
	}
	if !strings.Contains(resp.Message, "目标机 SSH 服务端未开启公钥认证（仅允许密码登录）") || strings.Contains(resp.Message, "Permanently added") {
		t.Fatalf("unexpected formatted diagnosis message: %q", resp.Message)
	}
}
