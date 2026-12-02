package ohpd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

func newSettingsTestServer(t *testing.T, distDir, pubkeyPath, installScriptPath string) (*Server, *MemStore) {
	t.Helper()
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg.DistDir = distDir
	cfg.MasterSSHPubkeyPath = pubkeyPath
	cfg.InstallScriptPath = installScriptPath
	srv := NewServer(cfg, store)
	return srv, store
}

func TestInstallDistributionAllowlistAndTraversalRejection(t *testing.T) {
	tmp := t.TempDir()
	distDir := filepath.Join(tmp, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}

	probeBin := []byte("ELF-FAKE-OHP-PROBE-AMD64")
	sumsTxt := []byte("deadbeef  ohp-probe-linux-amd64\n")
	if err := os.WriteFile(filepath.Join(distDir, "ohp-probe-linux-amd64"), probeBin, 0o644); err != nil {
		t.Fatalf("write probe bin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "sha256sums.txt"), sumsTxt, 0o644); err != nil {
		t.Fatalf("write sha256sums: %v", err)
	}
	// Non-allowlisted secret file sitting in distDir must NEVER be served.
	if err := os.WriteFile(filepath.Join(distDir, "ohp_ed25519"), []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nSECRET"), 0o600); err != nil {
		t.Fatalf("write private key decoy: %v", err)
	}
	scriptPath := filepath.Join(tmp, "install-probe.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/usr/bin/env bash\necho ok\n"), 0o755); err != nil {
		t.Fatalf("write install script: %v", err)
	}

	srv, _ := newSettingsTestServer(t, distDir, filepath.Join(tmp, "missing.pub"), scriptPath)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// 1. GET /install/probe.sh
	resp, err := http.Get(ts.URL + "/install/probe.sh")
	if err != nil {
		t.Fatalf("GET /install/probe.sh: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for /install/probe.sh, got %d: %s", resp.StatusCode, string(body))
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/x-shellscript") {
		t.Fatalf("unexpected Content-Type for probe.sh: %q", resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(string(body), "#!/usr/bin/env bash") {
		t.Fatalf("unexpected script body: %q", string(body))
	}

	// 2. GET & HEAD allowed artifact ohp-probe-linux-amd64 + sha256sums.txt
	resp, err = http.Get(ts.URL + "/install/bin/ohp-probe-linux-amd64")
	if err != nil {
		t.Fatalf("GET binary: %v", err)
	}
	binBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(binBody) != string(probeBin) {
		t.Fatalf("unexpected binary response: code=%d body=%q", resp.StatusCode, string(binBody))
	}

	headResp, err := http.Head(ts.URL + "/install/bin/sha256sums.txt")
	if err != nil {
		t.Fatalf("HEAD sha256sums: %v", err)
	}
	headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on HEAD sha256sums.txt, got %d", headResp.StatusCode)
	}

	// 3. Missing allowlisted artifact -> 404
	missResp, err := http.Get(ts.URL + "/install/bin/ohp-probe-linux-arm64")
	if err != nil {
		t.Fatalf("GET missing artifact: %v", err)
	}
	missResp.Body.Close()
	if missResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for missing arm64 artifact, got %d", missResp.StatusCode)
	}

	// 4. Reject non-allowlisted files & path traversal attacks with HTTP 400 (never 200, never 301).
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	badPaths := []string{
		"/install/bin/ohp_ed25519",
		"/install/bin/..%2F..%2Fetc%2Fpasswd",
		"/install/bin/..%5C..%5Cetc%5Cpasswd",
		"/install/bin/ohp-probe-linux-amd64.bak",
	}
	for _, p := range badPaths {
		r, err := client.Get(ts.URL + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d (body=%s)", p, r.StatusCode, string(b))
		}
		if strings.Contains(string(b), "PRIVATE KEY") {
			t.Fatalf("SECURITY VIOLATION: private key leaked for %s", p)
		}
	}
}

func TestKernelInfo_ValidPubkeyAndRefusesPrivateKey(t *testing.T) {
	tmp := t.TempDir()
	distDir := filepath.Join(tmp, "dist")
	_ = os.MkdirAll(distDir, 0o755)
	_ = os.WriteFile(filepath.Join(distDir, "ohp-probe-linux-amd64"), []byte("bin"), 0o644)
	_ = os.WriteFile(filepath.Join(distDir, "sha256sums.txt"), []byte("abc"), 0o644)
	_ = os.WriteFile(filepath.Join(distDir, "secret.txt"), []byte("ignore-me"), 0o644)

	pubPath := filepath.Join(tmp, "ohp_ed25519.pub")
	pubContent := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestMasterPublicKey1234567890 ohp-master@one-host-pilot"
	if err := os.WriteFile(pubPath, []byte(pubContent+"\n"), 0o644); err != nil {
		t.Fatalf("write pubkey: %v", err)
	}

	srv, _ := newSettingsTestServer(t, distDir, pubPath, filepath.Join(tmp, "install.sh"))
	rec := doJSONReq(t, srv, http.MethodGet, "/api/v1/kernel/info", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/v1/kernel/info, got %d: %s", rec.Code, rec.Body.String())
	}

	var info protocol.KernelInfoResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode kernel info: %v", err)
	}
	if info.MasterPublicKey != pubContent {
		t.Fatalf("masterPublicKey mismatch: got %q", info.MasterPublicKey)
	}
	if !strings.Contains(info.AddPubkeyCommand, "grep -qxF '"+pubContent+"'") || !strings.Contains(info.AddPubkeyCommand, `printf '\n%s\n' '`+pubContent+`'`) {
		t.Fatalf("addPubkeyCommand missing idempotent grep + leading-newline printf snippet: %q", info.AddPubkeyCommand)
	}
	if len(info.AvailableArtifacts) != 2 || info.AvailableArtifacts[0] != "ohp-probe-linux-amd64" || info.AvailableArtifacts[1] != "sha256sums.txt" {
		t.Fatalf("expected only allowlisted artifacts, got %+v", info.AvailableArtifacts)
	}

	// SECURITY TEST: pointing MasterSSHPubkeyPath at a private key MUST be refused and NEVER leak contents.
	privPath := filepath.Join(tmp, "ohp_ed25519")
	privContent := "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAACm5vbmU=\n-----END OPENSSH PRIVATE KEY-----\n"
	if err := os.WriteFile(privPath, []byte(privContent), 0o600); err != nil {
		t.Fatalf("write privkey: %v", err)
	}
	srvPriv, _ := newSettingsTestServer(t, distDir, privPath, filepath.Join(tmp, "install.sh"))
	privRec := doJSONReq(t, srvPriv, http.MethodGet, "/api/v1/kernel/info", nil, nil)
	if privRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 refusal when pubkey path contains PRIVATE KEY, got %d: %s", privRec.Code, privRec.Body.String())
	}
	if strings.Contains(privRec.Body.String(), "BEGIN OPENSSH") || strings.Contains(privRec.Body.String(), "b3BlbnNza") {
		t.Fatalf("SECURITY VIOLATION: private key content leaked in /api/v1/kernel/info response!")
	}
}

func TestHostRegisterMinimalPatchMetadataAndCredentialRotation(t *testing.T) {
	tmp := t.TempDir()
	srv, store := newSettingsTestServer(t, tmp, filepath.Join(tmp, "missing.pub"), filepath.Join(tmp, "install.sh"))
	t0 := time.Date(2026, 12, 1, 21, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return t0 })

	// 1. Minimal web registration (id + name only -> OS defaults to 待探针上报)
	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "srv-tokyo-1",
		Name: "Tokyo Node",
	}, nil)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("minimal register failed: %d %s", regRec.Code, regRec.Body.String())
	}
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)
	if reg.Token == "" || reg.CredentialID == "" {
		t.Fatalf("expected one-time token & credentialId, got %+v", reg)
	}

	hostRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/srv-tokyo-1", nil, nil)
	var host protocol.ServerNode
	_ = json.Unmarshal(hostRec.Body.Bytes(), &host)
	if host.OS != "待探针上报" || host.Hostname != "srv-tokyo-1" {
		t.Fatalf("expected default os='待探针上报' & hostname='srv-tokyo-1', got os=%q hostname=%q", host.OS, host.Hostname)
	}

	// 2. PATCH /api/v1/hosts/{id} updates metadata + writes host_update audit
	patchRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/hosts/srv-tokyo-1", protocol.UpdateHostRequest{
		Name:     "Tokyo Edge Node",
		Region:   "ap-northeast-1",
		Provider: "Vultr",
		Role:     "Edge Ingress",
		IP:       "203.0.113.10",
		Actor:    "lin-admin",
	}, nil)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH host failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	var patched protocol.ServerNode
	_ = json.Unmarshal(patchRec.Body.Bytes(), &patched)
	if patched.Name != "Tokyo Edge Node" || patched.Region != "ap-northeast-1" || patched.IP != "203.0.113.10" {
		t.Fatalf("unexpected patched host: %+v", patched)
	}

	// 3. GET /api/v1/hosts/{id}/credentials MUST NEVER expose raw token or token_hash
	credListRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/srv-tokyo-1/credentials", nil, nil)
	if credListRec.Code != http.StatusOK {
		t.Fatalf("list credentials failed: %d %s", credListRec.Code, credListRec.Body.String())
	}
	rawCredJSON := credListRec.Body.String()
	if strings.Contains(rawCredJSON, reg.Token) || strings.Contains(rawCredJSON, HashToken(reg.Token)) || strings.Contains(rawCredJSON, "tokenHash") || strings.Contains(rawCredJSON, "token_hash") {
		t.Fatalf("SECURITY VIOLATION: credential list leaked token or hash: %s", rawCredJSON)
	}
	var creds []protocol.HostCredentialSummary
	_ = json.Unmarshal(credListRec.Body.Bytes(), &creds)
	if len(creds) != 1 || !creds[0].Active || creds[0].CredentialID != reg.CredentialID {
		t.Fatalf("unexpected credential list: %+v", creds)
	}

	// 4. Rotate without viaConfirmation -> 400 + blocked audit log
	blockRot := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/srv-tokyo-1/credentials/rotate", protocol.RotateCredentialRequest{
		Label:           "紧急轮换",
		RevokeExisting:  true,
		ViaConfirmation: false,
	}, nil)
	if blockRot.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when viaConfirmation=false, got %d: %s", blockRot.Code, blockRot.Body.String())
	}

	// 5. Rotate with viaConfirmation=true & revokeExisting=true -> revokes old cred, mints new working cred
	t1 := t0.Add(2 * time.Minute)
	srv.SetClock(func() time.Time { return t1 })
	rotRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/srv-tokyo-1/credentials/rotate", protocol.RotateCredentialRequest{
		Label:           "2026-12 常规轮换",
		RevokeExisting:  true,
		ViaConfirmation: true,
		Actor:           "lin-admin",
	}, nil)
	if rotRec.Code != http.StatusOK {
		t.Fatalf("rotate credential failed: %d %s", rotRec.Code, rotRec.Body.String())
	}
	var rot protocol.RotateCredentialResponse
	_ = json.Unmarshal(rotRec.Body.Bytes(), &rot)
	if !rot.OK || rot.Token == "" || rot.CredentialID == reg.CredentialID {
		t.Fatalf("unexpected rotate response: %+v", rot)
	}

	// Old token must be immediately rejected (401) on /api/v1/probe/report
	report := protocol.ProbeReport{
		HostID:        "srv-tokyo-1",
		CredentialID:  reg.CredentialID,
		Seq:           1,
		CollectedAt:   t1,
		PayloadDigest: "sha256:d1",
	}
	oldRep := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg))
	if oldRep.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked credential to be rejected 401, got %d", oldRep.Code)
	}

	// New token must be accepted (200)
	report.CredentialID = rot.CredentialID
	newReg := protocol.RegisterHostResponse{
		HostID:       "srv-tokyo-1",
		CredentialID: rot.CredentialID,
		Token:        rot.Token,
	}
	newRep := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(newReg))
	if newRep.Code != http.StatusOK {
		t.Fatalf("expected rotated credential to be accepted 200, got %d: %s", newRep.Code, newRep.Body.String())
	}

	// Verify audit trail contains host_update, blocked credential_rotate, and success credential_rotate (and ZERO raw tokens)
	audits, _ := store.ListAuditLogs(context.Background(), "srv-tokyo-1", 20)
	var sawHostUpdate, sawBlockedRot, sawSuccessRot bool
	for _, a := range audits {
		if strings.Contains(a.Detail, reg.Token) || strings.Contains(a.Detail, rot.Token) {
			t.Fatalf("SECURITY VIOLATION: raw token leaked in audit log: %+v", a)
		}
		if a.Action == "host_update" && a.Result == protocol.AuditResultSuccess {
			sawHostUpdate = true
		}
		if a.Action == "credential_rotate" && a.Result == protocol.AuditResultBlocked {
			sawBlockedRot = true
		}
		if a.Action == "credential_rotate" && a.Result == protocol.AuditResultSuccess && a.ViaConfirmation {
			sawSuccessRot = true
		}
	}
	if !sawHostUpdate || !sawBlockedRot || !sawSuccessRot {
		t.Fatalf("missing expected audit logs: hostUpdate=%v blockedRot=%v successRot=%v", sawHostUpdate, sawBlockedRot, sawSuccessRot)
	}
}

func TestHostSSHConfigCRUDAndValidation(t *testing.T) {
	tmp := t.TempDir()
	pubPath := filepath.Join(tmp, "ohp_ed25519.pub")
	pubKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAISSHConfigTestKey ohp-master@one-host-pilot"
	_ = os.WriteFile(pubPath, []byte(pubKey+"\n"), 0o644)

	srv, store := newSettingsTestServer(t, tmp, pubPath, filepath.Join(tmp, "install.sh"))
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:   "srv-ssh-1",
		Name: "SSH Target Host",
		IP:   "198.51.100.22",
	}, nil)

	// 1. GET defaults before save -> sshHost=host.IP, sshPort=22, sshUser=root + masterPublicKey
	getRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/srv-ssh-1/ssh-config", nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET ssh-config failed: %d %s", getRec.Code, getRec.Body.String())
	}
	var cfg protocol.HostSSHConfig
	_ = json.Unmarshal(getRec.Body.Bytes(), &cfg)
	if cfg.SSHHost != "198.51.100.22" || cfg.SSHPort != 22 || cfg.SSHUser != "root" || cfg.MasterPublicKey != pubKey || cfg.AddPubkeyCommand == "" {
		t.Fatalf("unexpected default ssh-config: %+v", cfg)
	}

	// 2. PUT invalid port -> 400
	badPort := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/srv-ssh-1/ssh-config", protocol.UpsertHostSSHConfigRequest{
		SSHHost: "198.51.100.22",
		SSHPort: 70000,
		SSHUser: "ops",
	}, nil)
	if badPort.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on port 70000, got %d", badPort.Code)
	}

	// 3. PUT valid SSH config -> saved + audit log
	putRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/srv-ssh-1/ssh-config", protocol.UpsertHostSSHConfigRequest{
		SSHHost:         "ssh.example.com",
		SSHPort:         2222,
		SSHUser:         "deploy",
		PubkeyInstalled: true,
		Actor:           "lin-admin",
	}, nil)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT ssh-config failed: %d %s", putRec.Code, putRec.Body.String())
	}
	var saved protocol.HostSSHConfig
	_ = json.Unmarshal(putRec.Body.Bytes(), &saved)
	if saved.SSHHost != "ssh.example.com" || saved.SSHPort != 2222 || saved.SSHUser != "deploy" || !saved.PubkeyInstalled || saved.MasterPublicKey != pubKey {
		t.Fatalf("unexpected saved ssh-config: %+v", saved)
	}

	audits, _ := store.ListAuditLogs(context.Background(), "srv-ssh-1", 10)
	foundAudit := false
	for _, a := range audits {
		if a.Action == "host_ssh_config_save" && a.Result == protocol.AuditResultSuccess {
			foundAudit = true
		}
	}
	if !foundAudit {
		t.Fatalf("expected host_ssh_config_save audit log, got %+v", audits)
	}
}

func TestPluginSettingsAESGCMEncryptMaskRetainClearAndDisablePreservesData(t *testing.T) {
	tmp := t.TempDir()
	srv, store := newSettingsTestServer(t, tmp, filepath.Join(tmp, "missing.pub"), filepath.Join(tmp, "install.sh"))

	// Unknown plugin -> 404
	notFound := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/nonexistent-plugin/settings", nil, nil)
	if notFound.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown plugin, got %d", notFound.Code)
	}

	// 1. Save config + secret for claude plugin
	secretVal := "sk-ant-api03-SUPER-SECRET-TEST-KEY-9876543210"
	putRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/claude/settings", protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{
			"model":    "claude-sonnet-4-20250514",
			"endpoint": "https://api.anthropic.com",
		},
		Secrets: map[string]string{
			"apiKey": secretVal,
		},
		Actor: "lin-admin",
	}, nil)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT plugin settings failed: %d %s", putRec.Code, putRec.Body.String())
	}
	if strings.Contains(putRec.Body.String(), secretVal) {
		t.Fatalf("SECURITY VIOLATION: PUT response leaked raw secret: %s", putRec.Body.String())
	}

	// Verify encrypted at rest with AES-256-GCM ("v1:" prefix) and decrypts to exact secret
	stored, err := store.GetPluginSettings(context.Background(), "claude")
	if err != nil {
		t.Fatalf("GetPluginSettings failed: %v", err)
	}
	encVal := stored.SecretsEnc["apiKey"]
	if !strings.HasPrefix(encVal, "v1:") || strings.Contains(encVal, secretVal) {
		t.Fatalf("expected AES-256-GCM ciphertext with v1: prefix, got %q", encVal)
	}
	key, _ := btpanel.ParseSecretKey(srv.cfg.SecretKeyHex)
	decrypted, err := btpanel.DecryptAPIKey(key, encVal)
	if err != nil || decrypted != secretVal {
		t.Fatalf("decrypt plugin secret mismatch: err=%v got=%q", err, decrypted)
	}

	// 2. GET returns ONLY masked secret, NEVER plaintext or ciphertext
	getRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins/claude/settings", nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET plugin settings failed: %d %s", getRec.Code, getRec.Body.String())
	}
	if strings.Contains(getRec.Body.String(), secretVal) || strings.Contains(getRec.Body.String(), encVal) {
		t.Fatalf("SECURITY VIOLATION: GET plugin settings leaked plaintext or ciphertext: %s", getRec.Body.String())
	}
	var dto protocol.PluginSettingsDTO
	_ = json.Unmarshal(getRec.Body.Bytes(), &dto)
	if dto.Config["model"] != "claude-sonnet-4-20250514" || dto.SecretsMasked["apiKey"] == "" {
		t.Fatalf("unexpected plugin settings DTO: %+v", dto)
	}

	// 3. Subsequent PUT with empty secret retains existing encrypted secret
	put2 := doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/claude/settings", protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{
			"model": "claude-opus-4-20250514",
		},
		Secrets: map[string]string{
			"apiKey": "",
		},
	}, nil)
	if put2.Code != http.StatusOK {
		t.Fatalf("second PUT failed: %d %s", put2.Code, put2.Body.String())
	}
	stored2, _ := store.GetPluginSettings(context.Background(), "claude")
	if stored2.SecretsEnc["apiKey"] != encVal {
		t.Fatalf("expected empty secret field to retain existing encrypted secret")
	}

	// 4. Disabling plugin NEVER deletes plugin_settings
	disRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/claude", map[string]any{"enabled": false}, nil)
	if disRec.Code != http.StatusOK {
		t.Fatalf("disable claude plugin failed: %d", disRec.Code)
	}
	storedAfterDisable, err := store.GetPluginSettings(context.Background(), "claude")
	if err != nil || storedAfterDisable.SecretsEnc["apiKey"] != encVal || storedAfterDisable.Config["model"] != "claude-opus-4-20250514" {
		t.Fatalf("disabling plugin must NEVER delete plugin_settings: err=%v rec=%+v", err, storedAfterDisable)
	}

	// 5. clearSecrets removes secret explicitly
	clearRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/plugins/claude/settings", protocol.UpdatePluginSettingsRequest{
		ClearSecrets: []string{"apiKey"},
	}, nil)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("clearSecrets PUT failed: %d %s", clearRec.Code, clearRec.Body.String())
	}
	stored3, _ := store.GetPluginSettings(context.Background(), "claude")
	if _, exists := stored3.SecretsEnc["apiKey"]; exists {
		t.Fatalf("expected apiKey to be cleared from secrets_enc")
	}
	if _, exists := stored3.SecretsMasked["apiKey"]; exists {
		t.Fatalf("expected apiKey to be cleared from secrets_masked")
	}

	// 6. Verify audit logs recorded plugin_settings_save without ever logging raw secret
	audits, _ := store.ListAuditLogs(context.Background(), "", 20)
	sawSave := false
	for _, a := range audits {
		if strings.Contains(a.Detail, secretVal) {
			t.Fatalf("SECURITY VIOLATION: raw plugin secret leaked in audit log: %+v", a)
		}
		if a.Action == "plugin_settings_save" && a.TargetLabel == "claude" {
			sawSave = true
		}
	}
	if !sawSave {
		t.Fatalf("expected plugin_settings_save audit log")
	}
}
