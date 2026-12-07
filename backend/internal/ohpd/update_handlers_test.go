package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"one-host-pilot/backend/internal/probe"
	"one-host-pilot/backend/internal/protocol"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.1", "0.1.2", -1},
		{"v0.1.1", "v0.1.10", -1},
		{"0.1.1", "0.1.1", 0},
		{"0.2.0", "0.1.99", 1},
		{"ohp-probe 0.3.1", "0.3.2", -1},
		{"ohp-probe 0.3.2", "v0.3.2", 0},
		{"1.0.0", "0.9.9", 1},
		{"invalid", "0.1.1", 0},
	}
	for _, tc := range cases {
		if got := compareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("compareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestSystemUpdateCheck_CacheDetectionAndOutdatedProbes(t *testing.T) {
	var hits atomic.Int32
	mode := "newer"
	ghTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch mode {
		case "newer":
			_, _ = w.Write([]byte(`{
				"tag_name": "v9.9.9",
				"name": "v9.9.9 — 新版本测试",
				"html_url": "https://github.com/ZhuAndiliba/one-host-pilot/releases/tag/v9.9.9",
				"body": "### 更新内容\n- 测试发布说明",
				"published_at": "2026-12-06T12:00:00Z",
				"draft": false,
				"prerelease": false
			}`))
		case "prerelease":
			_, _ = w.Write([]byte(`{"tag_name":"v9.9.10-beta.1","prerelease":true}`))
		case "error":
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer ghTS.Close()

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.UpdateCheckURL = ghTS.URL
	cfg.DefaultProbeServerURL = "http://203.0.113.10:19114"
	srv := NewServer(cfg, store)
	now := time.Date(2026, 12, 6, 12, 30, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	// Seed master Docker host (only ohp-api + ohp-web running; ohp-claude intentionally stopped).
	regMaster := registerAndReportHost(t, store, now, "host-master", "主控宿主机", probe.ProbeVersion, []protocol.ProbeDockerContainer{
		{ID: "c1", Name: "ohp-api", Image: "ghcr.io/zhuandiliba/one-host-pilot-api:latest", ComposeProject: "one-host-pilot", ComposeService: "ohp-api", ComposeWorkdir: "/opt/one-host-pilot", State: "running", Health: "healthy"},
		{ID: "c2", Name: "ohp-web", Image: "ghcr.io/zhuandiliba/one-host-pilot-web:latest", ComposeProject: "one-host-pilot", ComposeService: "ohp-web", ComposeWorkdir: "/opt/one-host-pilot", State: "running", Health: "healthy"},
		{ID: "c3", Name: "ohp-claude", Image: "ghcr.io/zhuandiliba/one-host-pilot-claude:latest", ComposeProject: "one-host-pilot", ComposeService: "ohp-claude", ComposeWorkdir: "/opt/one-host-pilot", State: "exited", Health: "none"},
	})
	_ = regMaster
	if _, err := store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID:  "host-master",
		SSHHost: "host.docker.internal",
		SSHPort: 22,
		SSHUser: "root",
	}, now); err != nil {
		t.Fatalf("seed master ssh config: %v", err)
	}

	// Seed an outdated remote host without SSH configured + one with SSH configured.
	registerAndReportHost(t, store, now, "host-old-ssh", "新加坡旧探针", "0.3.1", nil)
	if _, err := store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID:  "host-old-ssh",
		SSHHost: "198.51.100.20",
		SSHPort: 22,
		SSHUser: "root",
	}, now); err != nil {
		t.Fatalf("seed remote ssh config: %v", err)
	}
	registerAndReportHost(t, store, now, "host-old-nossh", "法兰克福无SSH", "0.2.9", nil)

	// 1. First request hits GitHub and caches result.
	rec1 := doJSONReq(t, srv, http.MethodGet, "/api/v1/system/update-check", nil, nil)
	if rec1.Code != http.StatusOK {
		t.Fatalf("GET /system/update-check failed: %d %s", rec1.Code, rec1.Body.String())
	}
	var resp protocol.SystemUpdateCheckResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal update-check: %v", err)
	}
	if !resp.HasUpdate || resp.LatestVersion != "9.9.9" || resp.LatestTag != "v9.9.9" {
		t.Fatalf("expected HasUpdate=true v9.9.9, got %+v", resp)
	}
	if !resp.CanSelfUpgrade || resp.SelfUpgradeHostID != "host-master" || resp.ComposeWorkdir != "/opt/one-host-pilot" {
		t.Fatalf("expected CanSelfUpgrade on host-master /opt/one-host-pilot, got %+v", resp)
	}
	// Stopped ohp-claude MUST NOT be included in runningServices.
	if len(resp.RunningServices) != 2 || resp.RunningServices[0] != "ohp-api" || resp.RunningServices[1] != "ohp-web" {
		t.Fatalf("expected only running services [ohp-api ohp-web], got %v", resp.RunningServices)
	}
	if len(resp.OutdatedProbeHosts) != 2 {
		t.Fatalf("expected 2 outdated probe hosts, got %+v", resp.OutdatedProbeHosts)
	}
	if resp.EmbeddedProbeVersion != cleanVersionNumber(probe.ProbeVersion) {
		t.Fatalf("unexpected embeddedProbeVersion: %q", resp.EmbeddedProbeVersion)
	}

	// 2. Second request within cache TTL must NOT call GitHub again.
	rec2 := doJSONReq(t, srv, http.MethodGet, "/api/v1/system/update-check", nil, nil)
	if rec2.Code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("expected cached response with hits=1, got status=%d hits=%d", rec2.Code, hits.Load())
	}

	// 3. ?refresh=1 forces a new call; upstream 502 keeps HTTP 200 with checkError + previous cached latest.
	mode = "error"
	rec3 := doJSONReq(t, srv, http.MethodGet, "/api/v1/system/update-check?refresh=1", nil, nil)
	if rec3.Code != http.StatusOK || hits.Load() != 2 {
		t.Fatalf("expected forced refresh hits=2, got status=%d hits=%d", rec3.Code, hits.Load())
	}
	var resp3 protocol.SystemUpdateCheckResponse
	_ = json.Unmarshal(rec3.Body.Bytes(), &resp3)
	if resp3.CheckError == "" || resp3.LatestVersion != "9.9.9" {
		t.Fatalf("expected graceful fallback preserving cached latest + checkError, got %+v", resp3)
	}
}

func TestSystemSelfUpgrade_TwoPhaseRollbackAndConfirmGate(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.UpdateCheckDisabled = true
	srv := NewServer(cfg, store)
	now := time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	registerAndReportHost(t, store, now, "host-master", "主控宿主机", probe.ProbeVersion, []protocol.ProbeDockerContainer{
		{ID: "c1", Name: "ohp-api", Image: "ghcr.io/zhuandiliba/one-host-pilot-api:latest", ComposeProject: "one-host-pilot", ComposeService: "ohp-api", ComposeWorkdir: "/opt/one-host-pilot", State: "running", Health: "healthy"},
		{ID: "c2", Name: "ohp-web", Image: "ghcr.io/zhuandiliba/one-host-pilot-web:latest", ComposeProject: "one-host-pilot", ComposeService: "ohp-web", ComposeWorkdir: "/opt/one-host-pilot", State: "running", Health: "healthy"},
	})
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID:  "host-master",
		SSHHost: "host.docker.internal",
		SSHPort: 22,
		SSHUser: "root",
	}, now)

	// 1. Missing viaConfirmation MUST be blocked with 400 + audit.
	blocked := doJSONReq(t, srv, http.MethodPost, "/api/v1/system/self-upgrade", protocol.SystemSelfUpgradeRequest{
		TargetTag:       "0.1.2",
		ViaConfirmation: false,
	}, nil)
	if blocked.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed self-upgrade, got %d %s", blocked.Code, blocked.Body.String())
	}

	// 2. Shell metacharacter in targetTag MUST be rejected.
	badTag := doJSONReq(t, srv, http.MethodPost, "/api/v1/system/self-upgrade", protocol.SystemSelfUpgradeRequest{
		TargetTag:       "0.1.2; rm -rf /",
		ViaConfirmation: true,
	}, nil)
	if badTag.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on malicious targetTag, got %d", badTag.Code)
	}

	// 3. Phase 1 pull failure returns stage="pull" with zero restart and records failed audit.
	failPull := true
	var capturedScripts []string
	var capturedCmds []string
	srv.sshExec.Runner = func(_ context.Context, stdin []byte, _ string, args ...string) ([]byte, error) {
		capturedScripts = append(capturedScripts, string(stdin))
		capturedCmds = append(capturedCmds, args[len(args)-1])
		if failPull && len(capturedScripts) == 1 {
			return []byte("pull access denied"), errors.New("exit status 1")
		}
		return []byte("ok"), nil
	}

	recFail := doJSONReq(t, srv, http.MethodPost, "/api/v1/system/self-upgrade", protocol.SystemSelfUpgradeRequest{
		TargetTag:       "v0.1.2",
		ViaConfirmation: true,
	}, nil)
	var failResp protocol.SystemSelfUpgradeResponse
	_ = json.Unmarshal(recFail.Body.Bytes(), &failResp)
	if failResp.OK || failResp.Stage != "pull" || len(capturedScripts) != 1 {
		t.Fatalf("expected phase 1 pull failure without launching phase 2, got %+v calls=%d", failResp, len(capturedScripts))
	}

	// 4. Both Phase 1 (pull) and Phase 2 (detached systemd-run / rollback apply) succeed -> 202 restarting.
	failPull = false
	capturedScripts = nil
	capturedCmds = nil
	recOK := doJSONReq(t, srv, http.MethodPost, "/api/v1/system/self-upgrade", protocol.SystemSelfUpgradeRequest{
		TargetTag:       "v0.1.2",
		ViaConfirmation: true,
	}, nil)
	if recOK.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted on self-upgrade launch, got %d %s", recOK.Code, recOK.Body.String())
	}
	var okResp protocol.SystemSelfUpgradeResponse
	_ = json.Unmarshal(recOK.Body.Bytes(), &okResp)
	if !okResp.OK || okResp.Stage != "restarting" || okResp.TargetVersion != "0.1.2" {
		t.Fatalf("unexpected self-upgrade response: %+v", okResp)
	}
	if len(capturedScripts) != 2 {
		t.Fatalf("expected 2 SSH calls (pull + detached apply), got %d", len(capturedScripts))
	}
	if !strings.Contains(capturedScripts[0], "ohp-rollback/") || !strings.Contains(capturedScripts[0], "pull \"${SERVICES[@]}\"") {
		t.Fatalf("phase 1 script missing rollback snapshot or pull: %s", capturedScripts[0])
	}
	if !strings.Contains(capturedScripts[1], "rollback_previous") || !strings.Contains(capturedScripts[1], "--pull never") {
		t.Fatalf("phase 2 script missing automatic rollback logic: %s", capturedScripts[1])
	}
	if !strings.Contains(capturedCmds[1], "systemd-run") || !strings.Contains(capturedCmds[1], "setsid nohup") {
		t.Fatalf("phase 2 launcher missing detached execution: %s", capturedCmds[1])
	}
}

func TestRemoteUpgradeProbe_UpgradeOnlyAndProbePortIsolation(t *testing.T) {
	tmpDir := t.TempDir()
	fakeScript := filepath.Join(tmpDir, "install-probe.sh")
	if err := os.WriteFile(fakeScript, []byte("#!/usr/bin/env bash\necho upgraded\n"), 0o700); err != nil {
		t.Fatalf("write fake script: %v", err)
	}

	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.InstallScriptPath = fakeScript
	cfg.UpdateCheckDisabled = true
	srv := NewServer(cfg, store)
	now := time.Date(2026, 12, 6, 13, 30, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return now })

	reg := registerAndReportHost(t, store, now, "host-remote", "新加坡节点", "0.3.1", nil)
	_, _ = store.UpsertHostSSHConfig(context.Background(), HostSSHConfigRecord{
		HostID:  "host-remote",
		SSHHost: "198.51.100.30",
		SSHPort: 22,
		SSHUser: "root",
	}, now)

	// 1. Unconfirmed request must be blocked with 400.
	unconf := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-remote/probe/upgrade", protocol.RemoteUpgradeProbeRequest{
		ViaConfirmation: false,
	}, nil)
	if unconf.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed probe upgrade, got %d", unconf.Code)
	}

	// 2. Confirmed upgrade executes --upgrade-only over SSH and MUST NOT rotate credentials.
	var gotRemoteCmd string
	srv.sshExec.Runner = func(_ context.Context, stdin []byte, _ string, args ...string) ([]byte, error) {
		gotRemoteCmd = args[len(args)-1]
		return []byte("ohp-probe upgraded cleanly"), nil
	}

	okRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/host-remote/probe/upgrade", protocol.RemoteUpgradeProbeRequest{
		ViaConfirmation: true,
		Actor:           "ops-admin",
	}, nil)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on probe upgrade, got %d %s", okRec.Code, okRec.Body.String())
	}
	var upResp protocol.RemoteUpgradeProbeResponse
	_ = json.Unmarshal(okRec.Body.Bytes(), &upResp)
	if !upResp.OK || upResp.FromVersion != "0.3.1" || !strings.Contains(gotRemoteCmd, "--upgrade-only") {
		t.Fatalf("unexpected probe upgrade result: %+v cmd=%q", upResp, gotRemoteCmd)
	}
	// Verify credential was NOT rotated.
	creds, err := store.ListHostCredentials(context.Background(), "host-remote")
	if err != nil || len(creds) != 1 || creds[0].CredentialID != reg.CredentialID {
		t.Fatalf("probe upgrade must preserve existing credential %q, got %+v err=%v", reg.CredentialID, creds, err)
	}

	// 3. Security boundary: :19114 probe-only handler MUST return 404 for all update endpoints.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/system/update-check"},
		{http.MethodPost, "/api/v1/system/self-upgrade"},
		{http.MethodPost, "/api/v1/hosts/host-remote/probe/upgrade"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		srv.ProbeOnlyHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("SECURITY VIOLATION: ProbeOnlyHandler allowed %s %s (got %d, want 404)", tc.method, tc.path, rec.Code)
		}
	}
}

func registerAndReportHost(
	t *testing.T,
	store *MemStore,
	now time.Time,
	hostID, name, probeVer string,
	containers []protocol.ProbeDockerContainer,
) protocol.RegisterHostResponse {
	t.Helper()
	cred, err := GenerateCredential(hostID)
	if err != nil {
		t.Fatalf("GenerateCredential: %v", err)
	}
	reg, err := store.RegisterHost(context.Background(), protocol.RegisterHostRequest{
		ID:       hostID,
		Name:     name,
		Hostname: hostID,
		IP:       "198.51.100.10",
	}, cred, now)
	if err != nil {
		t.Fatalf("RegisterHost(%s): %v", hostID, err)
	}
	report := protocol.ProbeReport{
		HostID:        hostID,
		CredentialID:  cred.CredentialID,
		ProbeVersion:  probeVer,
		Seq:           1,
		CollectedAt:   now,
		PayloadDigest: "sha256:" + hostID,
		Inventory: &protocol.ProbeInventory{
			DockerContainers: containers,
		},
	}
	if _, err := store.IngestProbeReport(context.Background(), IngestReportParams{
		HostID:          hostID,
		CredentialID:    cred.CredentialID,
		Report:          report,
		Digest:          report.PayloadDigest,
		ReceivedAt:      now,
		StaleThreshold:  DefaultStaleThreshold,
		NextIntervalSec: 15,
	}); err != nil {
		t.Fatalf("IngestProbeReport(%s): %v", hostID, err)
	}
	return reg
}

func TestBuildSelfUpgradeApplyScript_PrunesReplacedAndDanglingImagesAfterHealthOK(t *testing.T) {
	script := buildSelfUpgradeApplyScript("/opt/one-host-pilot", []string{"ohp-api", "ohp-web", "ohp-claude"})

	healthCheckIdx := strings.Index(script, `if [[ "${HEALTH_OK}" -ne 1 ]]; then`)
	oldIdsIdx := strings.Index(script, `OLD_IMG_IDS=()`)
	rmiOldIdx := strings.Index(script, `docker rmi "${old_id}"`)
	pruneIdx := strings.Index(script, `docker image prune -f --filter "until=24h"`)
	okIdx := strings.Index(script, `UPGRADE_OK`)

	if healthCheckIdx < 0 || oldIdsIdx < 0 || rmiOldIdx < 0 || pruneIdx < 0 || okIdx < 0 {
		t.Fatalf("expected post-health image cleanup steps in apply script, got:\n%s", script)
	}
	if !(healthCheckIdx < oldIdsIdx && oldIdsIdx < rmiOldIdx && rmiOldIdx < pruneIdx && pruneIdx < okIdx) {
		t.Fatalf("cleanup steps must execute only after health check passes and before UPGRADE_OK")
	}
}
