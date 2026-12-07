package ohpd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

type fakeExecutor struct {
	lastAction protocol.HostActionRequest
	actionRes  ActionExecResult
	actionErr  error

	unitFileResp protocol.SystemdUnitFileResponse
	unitReadErr  error

	unitWriteRes UnitFileWriteResult
	unitWriteErr error
}

func (f *fakeExecutor) RunHostAction(_ context.Context, _ string, req protocol.HostActionRequest) (ActionExecResult, error) {
	f.lastAction = req
	if f.actionErr != nil {
		return f.actionRes, f.actionErr
	}
	if f.actionRes.Output == "" {
		return ActionExecResult{Output: "fake-exec-ok"}, nil
	}
	return f.actionRes, nil
}

func (f *fakeExecutor) ReadSystemdUnitFile(_ context.Context, hostID, unit string) (protocol.SystemdUnitFileResponse, error) {
	if f.unitReadErr != nil {
		return protocol.SystemdUnitFileResponse{}, f.unitReadErr
	}
	if f.unitFileResp.Content != "" {
		return f.unitFileResp, nil
	}
	return protocol.SystemdUnitFileResponse{
		HostID:    hostID,
		Unit:      unit,
		Path:      "/etc/systemd/system/" + unit,
		Content:   "[Unit]\nDescription=Test\n",
		Editable:  true,
		BackupDir: DefaultSystemdBackupDir,
	}, nil
}

func (f *fakeExecutor) WriteSystemdUnitFile(_ context.Context, _ string, unit string, req protocol.UpdateSystemdUnitFileRequest) (UnitFileWriteResult, error) {
	if f.unitWriteErr != nil {
		return f.unitWriteRes, f.unitWriteErr
	}
	if f.unitWriteRes.Path != "" {
		return f.unitWriteRes, nil
	}
	return UnitFileWriteResult{
		Path:       "/etc/systemd/system/" + unit,
		BackupPath: "/var/lib/ohp/backups/systemd/" + unit + ".20261201-080000.bak",
		Reloaded:   req.DaemonReload,
		Restarted:  req.RestartUnit,
		Output:     "unit updated",
	}, nil
}

func (f *fakeExecutor) ReadDockerLogs(_ context.Context, hostID, container string, tail int) (protocol.DockerLogsResponse, error) {
	return protocol.DockerLogsResponse{
		HostID:    hostID,
		Container: container,
		Tail:      tail,
		Lines:     []string{"2026-12-01T08:00:00Z started " + container},
		FetchedAt: "2026-12-01T08:00:00Z",
	}, nil
}

func (f *fakeExecutor) InspectDockerContainer(_ context.Context, hostID, container string) (protocol.DockerInspectSummary, error) {
	return protocol.DockerInspectSummary{
		HostID:             hostID,
		Container:          container,
		ID:                 "abc123def456",
		Image:              "app:latest",
		State:              "running",
		Status:             "running (healthy)",
		StartedAt:          "2026-12-01T00:00:00Z",
		RestartCount:       0,
		RestartPolicy:      "unless-stopped",
		Networks:           []string{"bridge"},
		Ports:              []string{"8080->80/tcp"},
		Mounts:             []protocol.DockerMount{{Type: "bind", Source: "/data", Destination: "/app/data", RW: true}},
		EnvKeys:            []string{"API_KEY", "PORT"},
		ComposeProject:     "codex2api",
		ComposeService:     container,
		ComposeWorkdir:     "/opt/codex2api",
		ComposeConfigFiles: []string{"/opt/codex2api/docker-compose.yml"},
	}, nil
}

func (f *fakeExecutor) ReadComposeFile(_ context.Context, hostID, project string) (protocol.ComposeFileResponse, error) {
	return protocol.ComposeFileResponse{
		HostID:    hostID,
		Project:   project,
		Path:      "/opt/" + project + "/docker-compose.yml",
		Content:   "services:\n  app:\n    image: app:latest\n",
		Editable:  true,
		BackupDir: DefaultComposeBackupDir,
	}, nil
}

func (f *fakeExecutor) WriteComposeFile(_ context.Context, _ string, project string, req protocol.UpdateComposeFileRequest) (ComposeFileWriteResult, error) {
	return ComposeFileWriteResult{
		Path:       "/opt/" + project + "/docker-compose.yml",
		BackupPath: "/var/lib/ohp/backups/compose/" + project + ".20261201-080000.yml.bak",
		Applied:    req.ApplyUp,
		Output:     "compose ok",
	}, nil
}

func (f *fakeExecutor) ListHostProcesses(_ context.Context, hostID string) (protocol.HostProcessListResponse, error) {
	return protocol.HostProcessListResponse{
		HostID:    hostID,
		Source:    "live",
		Processes: []protocol.HostProcess{},
		FetchedAt: "2026-12-01T08:00:00Z",
	}, nil
}

func (f *fakeExecutor) InspectHostProcess(_ context.Context, hostID string, pid int) (protocol.HostProcessDetail, error) {
	return protocol.HostProcessDetail{
		HostID: hostID,
		Process: protocol.HostProcess{
			PID:            pid,
			PPID:           1,
			User:           "root",
			Name:           "fake-proc",
			State:          "Ssl",
			ListeningPorts: []string{},
		},
		EnvKeys:   []string{"APP_ENV"},
		Children:  []protocol.HostProcessChild{},
		FetchedAt: "2026-12-01T08:00:00Z",
	}, nil
}

func (f *fakeExecutor) ListListeningPortProcesses(_ context.Context, _ string) ([]protocol.ProbeListeningPort, error) {
	return nil, nil
}

func (f *fakeExecutor) ReadLiveNetworkState(_ context.Context, hostID string) (protocol.NetworkLiveResponse, error) {
	return protocol.NetworkLiveResponse{
		HostID:         hostID,
		ListeningPorts: []protocol.ListeningPort{},
		FirewallRules:  []protocol.FirewallRule{},
		FirewallActive: true,
		Source:         "live",
		FetchedAt:      "2026-12-01T08:00:00Z",
	}, nil
}

func newTestServer(t *testing.T, stale, disconnect time.Duration) (*Server, *MemStore, *time.Time) {
	t.Helper()
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.StaleThreshold = stale
	cfg.DisconnectThreshold = disconnect
	srv := NewServer(cfg, store)
	srv.SetExecutor(&fakeExecutor{})

	clock := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })
	return srv, store, &clock
}

func doJSONReq(t *testing.T, srv http.Handler, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func registerTestHost(t *testing.T, srv http.Handler, id, name string) protocol.RegisterHostResponse {
	t.Helper()
	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:     id,
		Name:   name,
		Region: "hk",
		IP:     "10.0.0.10",
		OS:     "Ubuntu 24.04",
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register host status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp protocol.RegisterHostResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode register resp: %v", err)
	}
	return resp
}

func probeHeaders(reg protocol.RegisterHostResponse) map[string]string {
	return map[string]string{
		protocol.HeaderProbeHostID:   reg.HostID,
		protocol.HeaderProbeCredID:   reg.CredentialID,
		protocol.HeaderAuthorization: "Bearer " + reg.Token,
	}
}

func TestAuth_CredentialHashVerificationAndRevocation(t *testing.T) {
	srv, store, _ := newTestServer(t, 120*time.Second, 180*time.Second)
	reg := registerTestHost(t, srv, "hk-prod-01", "HK Prod 01")

	// Verify only SHA-256 hash is stored, never plaintext token.
	storedCred := store.creds[reg.CredentialID]
	if storedCred == nil {
		t.Fatalf("expected credential %s to be stored", reg.CredentialID)
	}
	if storedCred.TokenHash == reg.Token {
		t.Fatalf("plaintext token MUST NOT be stored")
	}
	if storedCred.TokenHash != HashToken(reg.Token) {
		t.Fatalf("stored hash mismatch")
	}

	report := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		ProbeVersion:  "0.3.2",
		PayloadDigest: "sha256:aaa111",
		Metrics:       protocol.ProbeMetrics{CPUPct: protocol.Float64Ptr(25.5)},
	}

	// 1. Missing headers -> 401
	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on missing headers, got %d", rec.Code)
	}

	// 2. Wrong bearer token -> 401
	badHeaders := probeHeaders(reg)
	badHeaders[protocol.HeaderAuthorization] = "Bearer wrong-token-value"
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, badHeaders)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token, got %d", rec.Code)
	}

	// 3. Mismatched host header -> 401
	badHostHeaders := probeHeaders(reg)
	badHostHeaders[protocol.HeaderProbeHostID] = "other-host"
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, badHostHeaders)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong host id, got %d", rec.Code)
	}

	// 4. Valid credential -> 200 and response has ZERO remote execution fields
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid report, got %d: %s", rec.Code, rec.Body.String())
	}
	var rawResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rawResp); err != nil {
		t.Fatalf("decode raw response: %v", err)
	}
	allowedKeys := map[string]bool{
		"ok":                true,
		"next_interval_sec": true,
		"server_time":       true,
		"probe_status":      true,
	}
	if len(rawResp) != len(allowedKeys) {
		t.Fatalf("unexpected probe response keys: %v", rawResp)
	}
	for k := range rawResp {
		if !allowedKeys[k] {
			t.Fatalf("forbidden key %q in probe response (Zero Remote Execution violation)", k)
		}
	}

	// 5. Revoke credential -> subsequent report MUST be rejected with 401
	revRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/credentials/"+reg.CredentialID+"/revoke", nil, nil)
	if revRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on revoke, got %d: %s", revRec.Code, revRec.Body.String())
	}
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revocation, got %d", rec.Code)
	}
}

func TestSemanticRule1_NullMetricPreservation(t *testing.T) {
	srv, _, _ := newTestServer(t, 120*time.Second, 180*time.Second)
	reg := registerTestHost(t, srv, "sg-edge-01", "SG Edge 01")

	report := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:nulltest",
		Metrics: protocol.ProbeMetrics{
			CPUPct:     protocol.Float64Ptr(31.2),
			MemUsedGB:  nil, // missing -> MUST stay null
			MemTotalGB: protocol.Float64Ptr(8.0),
			Load1:      protocol.Float64Ptr(0.45),
			DiskMaxPct: nil, // missing -> MUST stay null
			NetRxMbps:  protocol.Float64Ptr(12.4),
			NetTxMbps:  nil, // missing -> MUST stay null (NOT 0!)
			UptimeDays: protocol.Float64Ptr(14.0),
		},
	}

	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg))
	if rec.Code != http.StatusOK {
		t.Fatalf("report failed: %d %s", rec.Code, rec.Body.String())
	}

	// Inspect raw JSON from GET /api/v1/hosts/{id} to confirm explicit JSON null (not 0).
	hostRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID, nil, nil)
	if hostRec.Code != http.StatusOK {
		t.Fatalf("get host failed: %d", hostRec.Code)
	}
	var rawHost map[string]any
	if err := json.Unmarshal(hostRec.Body.Bytes(), &rawHost); err != nil {
		t.Fatalf("decode raw host: %v", err)
	}
	metricsMap := rawHost["metrics"].(map[string]any)
	for _, nullField := range []string{"memUsedGb", "diskMaxPct", "netTxMbps"} {
		v, exists := metricsMap[nullField]
		if !exists {
			t.Fatalf("expected key %q to exist in metrics JSON", nullField)
		}
		if v != nil {
			t.Fatalf("expected %q to be JSON null (缺测 != 0%%), got %#v", nullField, v)
		}
	}
	if metricsMap["cpuPct"].(float64) != 31.2 {
		t.Fatalf("expected cpuPct=31.2, got %v", metricsMap["cpuPct"])
	}

	// Inspect detail sampleHistory: memPct MUST be null because memUsedGb is null.
	detailRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("get detail failed: %d", detailRec.Code)
	}
	var detail protocol.HostDetailBundle
	if err := json.Unmarshal(detailRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if len(detail.SampleHistory) != 1 {
		t.Fatalf("expected 1 sample history point, got %d", len(detail.SampleHistory))
	}
	if detail.SampleHistory[0].MemPct != nil {
		t.Fatalf("expected MemPct=nil when MemUsedGB is nil, got %v", *detail.SampleHistory[0].MemPct)
	}
	if detail.SampleHistory[0].NetTxMbps != nil {
		t.Fatalf("expected NetTxMbps=nil, got %v", *detail.SampleHistory[0].NetTxMbps)
	}
}

func TestSemanticRule2_RepeatedDigestBecomesStaleWithoutAdvancingChangedAt(t *testing.T) {
	srv, _, clock := newTestServer(t, 120*time.Second, 180*time.Second)
	reg := registerTestHost(t, srv, "jp-node-01", "JP Node 01")

	t0 := *clock
	report := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:digest-v1",
		Metrics:       protocol.ProbeMetrics{CPUPct: protocol.Float64Ptr(18.0)},
	}

	// First report at t0 -> online, lastSampleChangedAt = t0
	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg))
	if rec.Code != http.StatusOK {
		t.Fatalf("first report failed: %d", rec.Code)
	}
	var resp protocol.ProbeReportResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.ProbeStatus != protocol.ProbeStatusOnline {
		t.Fatalf("expected online at t0, got %s", resp.ProbeStatus)
	}

	// Repeated report at t0 + 60s (within 120s threshold) -> still online, lastSampleChangedAt unchanged!
	*clock = t0.Add(60 * time.Second)
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg))
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.ProbeStatus != protocol.ProbeStatusOnline {
		t.Fatalf("expected online at +60s, got %s", resp.ProbeStatus)
	}

	// Repeated report at t0 + 130s (> 120s threshold) -> MUST transition to stale & isRepeatedSample=true,
	// while lastSampleAt advances to t0+130s and lastSampleChangedAt stays pinned at t0!
	*clock = t0.Add(130 * time.Second)
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg))
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.ProbeStatus != protocol.ProbeStatusStale {
		t.Fatalf("expected stale at +130s with repeated digest, got %s", resp.ProbeStatus)
	}

	hostRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID, nil, nil)
	var host protocol.ServerNode
	_ = json.Unmarshal(hostRec.Body.Bytes(), &host)
	if host.ProbeStatus != protocol.ProbeStatusStale {
		t.Fatalf("expected host.ProbeStatus=stale, got %s", host.ProbeStatus)
	}
	if !host.IsRepeatedSample {
		t.Fatalf("expected host.IsRepeatedSample=true")
	}
	if host.LastSampleAt != t0.Add(130*time.Second).Format(time.RFC3339) {
		t.Fatalf("expected lastSampleAt=%s, got %s", t0.Add(130*time.Second).Format(time.RFC3339), host.LastSampleAt)
	}
	if host.LastSampleChangedAt != t0.Format(time.RFC3339) {
		t.Fatalf("lastSampleChangedAt MUST NOT advance on repeated digest: want %s, got %s", t0.Format(time.RFC3339), host.LastSampleChangedAt)
	}
	if host.SampleAgeSec != 130 {
		t.Fatalf("expected sampleAgeSec=130, got %d", host.SampleAgeSec)
	}

	// Fresh report with NEW digest at t0 + 150s -> recovers to online and advances lastSampleChangedAt.
	*clock = t0.Add(150 * time.Second)
	report.PayloadDigest = "sha256:digest-v2"
	report.Metrics.CPUPct = protocol.Float64Ptr(22.5)
	rec = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg))
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.ProbeStatus != protocol.ProbeStatusOnline {
		t.Fatalf("expected online after new digest, got %s", resp.ProbeStatus)
	}
	hostRec = doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID, nil, nil)
	_ = json.Unmarshal(hostRec.Body.Bytes(), &host)
	if host.IsRepeatedSample {
		t.Fatalf("expected isRepeatedSample=false after new digest")
	}
	if host.LastSampleChangedAt != t0.Add(150*time.Second).Format(time.RFC3339) {
		t.Fatalf("expected lastSampleChangedAt to advance to +150s, got %s", host.LastSampleChangedAt)
	}
}

func TestSemanticRule3_DisconnectPreservesAnomaliesAndBlocksWriteActions(t *testing.T) {
	srv, _, clock := newTestServer(t, 120*time.Second, 180*time.Second)
	reg := registerTestHost(t, srv, "us-prod-01", "US Prod 01")

	t0 := *clock
	// Send report with real disk critical anomaly + failed systemd unit + exited docker container.
	report := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:anomalies-1",
		Metrics: protocol.ProbeMetrics{
			CPUPct:     protocol.Float64Ptr(64.0),
			DiskMaxPct: protocol.Float64Ptr(93.5),
		},
		Disks: []protocol.ProbeDisk{
			{
				MountPoint: "/var/lib/docker",
				Device:     "/dev/vdb1",
				FSType:     "ext4",
				UsedGB:     protocol.Float64Ptr(187.0),
				TotalGB:    protocol.Float64Ptr(200.0),
				UsedPct:    protocol.Float64Ptr(93.5),
			},
		},
		Inventory: &protocol.ProbeInventory{
			SystemdUnits: []protocol.ProbeSystemdUnit{
				{Name: "worker-billing.service", ActiveState: "failed", SubState: "failed"},
			},
			DockerContainers: []protocol.ProbeDockerContainer{
				{ID: "c1", Name: "api-worker", Image: "app:1.0", State: "exited", Health: "none"},
			},
		},
	}

	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", report, probeHeaders(reg))
	if rec.Code != http.StatusOK {
		t.Fatalf("report failed: %d %s", rec.Code, rec.Body.String())
	}

	// Online confirmed action -> 200 OK + 'success' audit log.
	actRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/actions", protocol.HostActionRequest{
		Actor:           "lin-admin",
		TargetType:      "docker",
		TargetLabel:     "api-worker",
		ActionCode:      "docker.restart",
		Reason:          "recover exited worker",
		ViaConfirmation: true,
	}, nil)
	if actRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on online confirmed action, got %d: %s", actRec.Code, actRec.Body.String())
	}

	// Online UNCONFIRMED action -> 400 Bad Request + 'blocked' audit log.
	unconfRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/actions", protocol.HostActionRequest{
		TargetType:      "docker",
		TargetLabel:     "api-worker",
		ActionCode:      "docker.restart",
		ViaConfirmation: false,
	}, nil)
	if unconfRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed action, got %d", unconfRec.Code)
	}

	// Advance clock past disconnect threshold (180s -> 200s) and run sweeper.
	*clock = t0.Add(200 * time.Second)
	n, err := srv.SweepNow(context.Background())
	if err != nil {
		t.Fatalf("sweep error: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 host marked disconnected, got %d", n)
	}

	// Verify host is disconnected, last metrics are FROZEN, and ALL 3 anomalies are PRESERVED with persistedBeforeDisconnect=true!
	hostRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID, nil, nil)
	var host protocol.ServerNode
	_ = json.Unmarshal(hostRec.Body.Bytes(), &host)
	if host.ProbeStatus != protocol.ProbeStatusDisconnected {
		t.Fatalf("expected disconnected, got %s", host.ProbeStatus)
	}
	if host.Metrics.CPUPct == nil || *host.Metrics.CPUPct != 64.0 {
		t.Fatalf("expected frozen CPU metric 64.0, got %v", host.Metrics.CPUPct)
	}
	if len(host.Anomalies) != 3 {
		t.Fatalf("expected all 3 anomalies preserved on disconnect (断联 != 故障恢复), got %d", len(host.Anomalies))
	}
	for _, a := range host.Anomalies {
		if !a.PersistedBeforeDisconnect {
			t.Fatalf("expected anomaly %s (%s) to have persistedBeforeDisconnect=true", a.ID, a.TargetObjectID)
		}
	}

	// Attempt write action on DISCONNECTED host -> MUST return 409 Conflict and write audit log with result='blocked'!
	blkRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/actions", protocol.HostActionRequest{
		Actor:           "lin-admin",
		TargetType:      "systemd",
		TargetLabel:     "worker-billing.service",
		ActionCode:      "systemd.restart",
		ConfirmToken:    "confirmed-by-user",
		ViaConfirmation: true,
	}, nil)
	if blkRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for disconnected host action, got %d: %s", blkRec.Code, blkRec.Body.String())
	}
	var blkResp protocol.HostActionResponse
	_ = json.Unmarshal(blkRec.Body.Bytes(), &blkResp)
	if blkResp.OK || blkResp.Result != protocol.AuditResultBlocked {
		t.Fatalf("expected blocked action response, got %+v", blkResp)
	}
	if blkResp.AuditLog.Result != protocol.AuditResultBlocked {
		t.Fatalf("expected audit log result=blocked, got %s", blkResp.AuditLog.Result)
	}

	// Verify /api/v1/audit contains the blocked entry for this host.
	auditRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/audit?hostId="+reg.HostID, nil, nil)
	if auditRec.Code != http.StatusOK {
		t.Fatalf("audit list failed: %d", auditRec.Code)
	}
	var audits []protocol.AuditLogEntry
	_ = json.Unmarshal(auditRec.Body.Bytes(), &audits)
	if len(audits) == 0 || audits[0].Result != protocol.AuditResultBlocked || audits[0].Action != "systemd.restart" {
		t.Fatalf("expected newest audit entry to be blocked systemd.restart, got %+v", audits)
	}
}

func TestAnomalyEngine_NullDataNeverClearsExistingAnomalies(t *testing.T) {
	srv, _, clock := newTestServer(t, 120*time.Second, 180*time.Second)
	reg := registerTestHost(t, srv, "eu-01", "EU 01")

	// Report 1: disk warning (86%) + nginx cert expiring (10d)
	r1 := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:r1",
		Disks: []protocol.ProbeDisk{
			{MountPoint: "/", Device: "/dev/vda1", FSType: "ext4", UsedPct: protocol.Float64Ptr(86.0)},
		},
		Inventory: &protocol.ProbeInventory{
			NginxSites: []protocol.ProbeNginxSite{
				{Name: "api.example.com", Status: "ok", TLSDaysLeft: protocol.IntPtr(10)},
			},
		},
	}
	doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", r1, probeHeaders(reg))

	// Report 2: disk used_pct is NULL and inventory is OMITTED -> MUST NOT clear either anomaly!
	*clock = clock.Add(15 * time.Second)
	r2 := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:r2",
		Disks: []protocol.ProbeDisk{
			{MountPoint: "/", Device: "/dev/vda1", FSType: "ext4", UsedPct: nil},
		},
		Inventory: nil,
	}
	doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", r2, probeHeaders(reg))

	hostRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID, nil, nil)
	var host protocol.ServerNode
	_ = json.Unmarshal(hostRec.Body.Bytes(), &host)
	if len(host.Anomalies) != 2 {
		t.Fatalf("expected both anomalies preserved when data is null/omitted, got %d: %+v", len(host.Anomalies), host.Anomalies)
	}

	// Report 3: explicit healthy disk (50%) -> resolves disk anomaly while nginx remains.
	*clock = clock.Add(15 * time.Second)
	r3 := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:r3",
		Disks: []protocol.ProbeDisk{
			{MountPoint: "/", Device: "/dev/vda1", FSType: "ext4", UsedPct: protocol.Float64Ptr(50.0)},
		},
	}
	doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", r3, probeHeaders(reg))

	hostRec = doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID, nil, nil)
	_ = json.Unmarshal(hostRec.Body.Bytes(), &host)
	if len(host.Anomalies) != 1 || host.Anomalies[0].PluginID != "nginx" {
		t.Fatalf("expected only nginx anomaly left after disk recovered, got %+v", host.Anomalies)
	}
}

func TestPluginsToggleAndCORSAndCleanArrays(t *testing.T) {
	srv, _, _ := newTestServer(t, 120*time.Second, 180*time.Second)

	// 1. CORS preflight for Vite dev server
	optRec := doJSONReq(t, srv, http.MethodOptions, "/api/v1/plugins", nil, map[string]string{
		"Origin": "http://localhost:5173",
	})
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on OPTIONS preflight, got %d", optRec.Code)
	}
	if got := optRec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("expected CORS origin http://localhost:5173, got %q", got)
	}

	// 2. GET /api/v1/plugins -> 11 plugins (9 functional enabled including web-ssh, looseleaf-theme & bt-panel disabled)
	pRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins", nil, nil)
	if pRec.Code != http.StatusOK {
		t.Fatalf("GET plugins failed: %d", pRec.Code)
	}
	var plugins []protocol.PluginConfig
	_ = json.Unmarshal(pRec.Body.Bytes(), &plugins)
	if len(plugins) != 11 {
		t.Fatalf("expected 11 plugins, got %d", len(plugins))
	}

	// 3. PATCH /api/v1/plugins/looseleaf-theme -> enable and write audit log
	en := true
	patchRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/looseleaf-theme", protocol.PatchPluginRequest{
		Enabled: &en,
		Actor:   "lin-admin",
	}, nil)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH plugin failed: %d %s", patchRec.Code, patchRec.Body.String())
	}
	var updated protocol.PluginConfig
	_ = json.Unmarshal(patchRec.Body.Bytes(), &updated)
	if !updated.Enabled {
		t.Fatalf("expected looseleaf-theme enabled=true")
	}

	auditRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/audit", nil, nil)
	var audits []protocol.AuditLogEntry
	_ = json.Unmarshal(auditRec.Body.Bytes(), &audits)
	if len(audits) == 0 || audits[0].TargetType != "plugin" {
		t.Fatalf("expected plugin toggle audit log, got %+v", audits)
	}

	// 4. Health, Services, Domains, and empty HostDetail return clean non-null JSON arrays
	hRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/health", nil, nil)
	if hRec.Code != http.StatusOK {
		t.Fatalf("health failed: %d", hRec.Code)
	}
	sRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/services", nil, nil)
	if sRec.Code != http.StatusOK {
		t.Fatalf("services failed: %d", sRec.Code)
	}
	var svcMap map[string]any
	_ = json.Unmarshal(sRec.Body.Bytes(), &svcMap)
	for _, k := range []string{"projects", "services"} {
		if _, ok := svcMap[k].([]any); !ok {
			t.Fatalf("expected /api/v1/services %q to be JSON array [], got %#v", k, svcMap[k])
		}
	}

	dRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/domains", nil, nil)
	if dRec.Code != http.StatusOK {
		t.Fatalf("domains failed: %d", dRec.Code)
	}
	var domMap map[string]any
	_ = json.Unmarshal(dRec.Body.Bytes(), &domMap)
	for _, k := range []string{"domains", "endpoints"} {
		if _, ok := domMap[k].([]any); !ok {
			t.Fatalf("expected /api/v1/domains %q to be JSON array [], got %#v", k, domMap[k])
		}
	}

	// Register a fresh host with no snapshots yet and confirm every HostDetailBundle slice is JSON [] (not null).
	reg := registerTestHost(t, srv, "empty-detail-01", "Empty Detail 01")
	detRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	if detRec.Code != http.StatusOK {
		t.Fatalf("detail failed: %d", detRec.Code)
	}
	var detMap map[string]any
	_ = json.Unmarshal(detRec.Body.Bytes(), &detMap)
	for _, k := range []string{
		"sampleHistory", "systemdUnits", "disks", "dockerContainers",
		"listeningPorts", "firewallRules", "nginxSites", "sshKeys",
	} {
		if _, ok := detMap[k].([]any); !ok {
			t.Fatalf("expected /api/v1/hosts/{id}/detail %q to be JSON array [], got %#v", k, detMap[k])
		}
	}

	// Confirm disk.id matches disk anomaly targetObjectId for frontend focus links.
	rep := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:disk-focus-id",
		Disks: []protocol.ProbeDisk{
			{MountPoint: "/var/lib/docker", Device: "/dev/vdb1", FSType: "ext4", UsedPct: protocol.Float64Ptr(92.0)},
		},
	}
	doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))
	detRec = doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	var detail protocol.HostDetailBundle
	_ = json.Unmarshal(detRec.Body.Bytes(), &detail)
	if len(detail.Disks) != 1 || len(detail.Host.Anomalies) != 1 {
		t.Fatalf("expected 1 disk and 1 anomaly")
	}
	if detail.Disks[0].ID != detail.Host.Anomalies[0].TargetObjectID {
		t.Fatalf("disk.id (%q) MUST match anomaly.targetObjectId (%q)", detail.Disks[0].ID, detail.Host.Anomalies[0].TargetObjectID)
	}
}

func TestPhase4_CollectorStatusComposeAndSystemdUnitGuards(t *testing.T) {
	srv, _, clock := newTestServer(t, 120*time.Second, 180*time.Second)
	reg := registerTestHost(t, srv, "host-main", "Main Host")

	t0 := *clock
	rep := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:p4-inv",
		Inventory: &protocol.ProbeInventory{
			DockerContainers: []protocol.ProbeDockerContainer{
				{
					ID:             "abc123",
					Name:           "api-svc",
					Image:          "ghcr.io/org/api:1.0",
					ComposeProject: "prod-stack",
					ComposeService: "api",
					ComposeWorkdir: "/opt/prod-stack",
					State:          "running",
					Health:         "healthy",
				},
			},
			CollectorStatuses: map[string]protocol.CollectorState{
				"docker":   {Status: protocol.CollectorStatusOK},
				"firewall": {Status: protocol.CollectorStatusRestricted, Reason: "ufw requires read ACL"},
			},
		},
	}
	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))
	if rec.Code != http.StatusOK {
		t.Fatalf("report failed: %d %s", rec.Code, rec.Body.String())
	}

	// 1. Verify collectorStatus & compose fields appear in HostDetailBundle.
	detRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	if detRec.Code != http.StatusOK {
		t.Fatalf("detail failed: %d", detRec.Code)
	}
	var detail protocol.HostDetailBundle
	_ = json.Unmarshal(detRec.Body.Bytes(), &detail)
	if len(detail.DockerContainers) != 1 || detail.DockerContainers[0].ComposeService != "api" || detail.DockerContainers[0].ComposeWorkdir != "/opt/prod-stack" {
		t.Fatalf("expected compose metadata passthrough, got %+v", detail.DockerContainers)
	}
	if detail.CollectorStatuses["firewall"].Status != protocol.CollectorStatusRestricted {
		t.Fatalf("expected restricted firewall collectorStatus, got %+v", detail.CollectorStatuses)
	}

	// 2. Real HTTP server check for encoded path traversal (..%2F..%2Fetc%2Fpasswd -> 400, NOT 301/404!).
	ts := httptest.NewServer(srv)
	defer ts.Close()
	client := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	travResp, err := client.Get(ts.URL + "/api/v1/hosts/" + reg.HostID + "/systemd/..%2F..%2Fetc%2Fpasswd/file")
	if err != nil {
		t.Fatalf("traversal request error: %v", err)
	}
	_ = travResp.Body.Close()
	if travResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 on ..%%2F..%%2Fetc%%2Fpasswd traversal, got %d", travResp.StatusCode)
	}

	// 3. Valid GET unit file -> 200.
	getRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/systemd/ohp-probe.service/file", nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid unit GET, got %d: %s", getRec.Code, getRec.Body.String())
	}

	// 4. PUT unit file with viaConfirmation=false -> 400 + blocked audit.
	unconfPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/systemd/ohp-probe.service/file", protocol.UpdateSystemdUnitFileRequest{
		Content:         "[Unit]\nDescription=Changed\n",
		DaemonReload:    true,
		ViaConfirmation: false,
	}, nil)
	if unconfPut.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed unit PUT, got %d: %s", unconfPut.Code, unconfPut.Body.String())
	}
	var putResp protocol.UpdateSystemdUnitFileResponse
	_ = json.Unmarshal(unconfPut.Body.Bytes(), &putResp)
	if putResp.AuditLog.Result != protocol.AuditResultBlocked {
		t.Fatalf("expected blocked audit on unconfirmed PUT, got %+v", putResp.AuditLog)
	}

	// 5. PUT unit file with viaConfirmation=true on online host -> 200 + backupPath + success audit.
	okPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/systemd/ohp-probe.service/file", protocol.UpdateSystemdUnitFileRequest{
		Content:         "[Unit]\nDescription=Changed\n",
		DaemonReload:    true,
		RestartUnit:     false,
		Reason:          "tune restart delay",
		ViaConfirmation: true,
	}, nil)
	if okPut.Code != http.StatusOK {
		t.Fatalf("expected 200 on confirmed unit PUT, got %d: %s", okPut.Code, okPut.Body.String())
	}
	_ = json.Unmarshal(okPut.Body.Bytes(), &putResp)
	if !putResp.OK || putResp.BackupPath == "" || !putResp.Reloaded || putResp.AuditLog.Result != protocol.AuditResultSuccess {
		t.Fatalf("unexpected confirmed PUT response: %+v", putResp)
	}

	// 6. Disconnect host -> PUT unit file MUST return 409 + blocked audit!
	*clock = t0.Add(200 * time.Second)
	discPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/systemd/ohp-probe.service/file", protocol.UpdateSystemdUnitFileRequest{
		Content:         "[Unit]\nDescription=ShouldBlock\n",
		DaemonReload:    true,
		ViaConfirmation: true,
	}, nil)
	if discPut.Code != http.StatusConflict {
		t.Fatalf("expected 409 on disconnected unit PUT, got %d: %s", discPut.Code, discPut.Body.String())
	}
	_ = json.Unmarshal(discPut.Body.Bytes(), &putResp)
	if putResp.OK || putResp.AuditLog.Result != protocol.AuditResultBlocked {
		t.Fatalf("expected blocked audit on disconnected PUT, got %+v", putResp)
	}
}

func TestPhase5_NginxConfigPathStoppedNoAnomalyAndRoundedMemPct(t *testing.T) {
	srv, _, _ := newTestServer(t, 120*time.Second, 180*time.Second)
	reg := registerTestHost(t, srv, "host-p5", "Phase 5 Host")

	// 7.6 / 23.43 * 100 = 32.43704652155356 -> MUST round cleanly to 32.4.
	rep := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:p5-nginx-mem",
		Metrics: protocol.ProbeMetrics{
			CPUPct:     protocol.Float64Ptr(4.2),
			MemUsedGB:  protocol.Float64Ptr(7.6),
			MemTotalGB: protocol.Float64Ptr(23.43),
		},
		Inventory: &protocol.ProbeInventory{
			NginxSites: []protocol.ProbeNginxSite{
				{
					Name:           "app.example.org",
					ServerNames:    []string{"app.example.org"},
					ListenPorts:    []int{80, 443},
					RootOrUpstream: "/www/server/stop",
					Status:         "stopped",
					TLSDaysLeft:    protocol.IntPtr(5), // intentionally stopped site -> must NOT raise false anomaly
					ConfigPath:     "/www/server/panel/vhost/nginx/app.example.org.conf",
					ConfigExcerpt:  "server { ... }",
				},
				{
					Name:           "media.example.org",
					ServerNames:    []string{"media.example.org"},
					ListenPorts:    []int{443},
					RootOrUpstream: "http://127.0.0.1:18080",
					Status:         "ok",
					ConfigPath:     "/www/server/panel/vhost/nginx/media.example.org.conf",
					ConfigExcerpt:  "server { ... }",
				},
			},
		},
	}

	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))
	if rec.Code != http.StatusOK {
		t.Fatalf("report failed: %d %s", rec.Code, rec.Body.String())
	}

	detRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	if detRec.Code != http.StatusOK {
		t.Fatalf("detail failed: %d", detRec.Code)
	}
	var detail protocol.HostDetailBundle
	if err := json.Unmarshal(detRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}

	// 1. SampleHistory memPct rounded to 1 decimal place (32.4).
	if len(detail.SampleHistory) != 1 || detail.SampleHistory[0].MemPct == nil {
		t.Fatalf("expected 1 sample history point with non-nil memPct")
	}
	if got := *detail.SampleHistory[0].MemPct; got != 32.4 {
		t.Fatalf("expected rounded memPct=32.4, got %v", got)
	}

	// 2. Nginx ConfigPath preserved and stopped status preserved with ZERO anomalies.
	if len(detail.NginxSites) != 2 {
		t.Fatalf("expected 2 nginx sites, got %d", len(detail.NginxSites))
	}
	if detail.NginxSites[0].Status != "stopped" {
		t.Fatalf("expected app.example.org status=stopped, got %q", detail.NginxSites[0].Status)
	}
	if detail.NginxSites[0].ConfigPath != "/www/server/panel/vhost/nginx/app.example.org.conf" {
		t.Fatalf("expected real ConfigPath, got %q", detail.NginxSites[0].ConfigPath)
	}
	if detail.NginxSites[1].ConfigPath != "/www/server/panel/vhost/nginx/media.example.org.conf" {
		t.Fatalf("expected real ConfigPath on second site, got %q", detail.NginxSites[1].ConfigPath)
	}
	if detail.Host == nil || len(detail.Host.Anomalies) != 0 {
		t.Fatalf("stopped nginx site MUST NOT raise anomalies, got %+v", detail.Host.Anomalies)
	}
}

func TestPhase6_BtPanelPluginGateBindingOverviewActionsAndFirewallEnrichment(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cfg.StaleThreshold = 120 * time.Second
	cfg.DisconnectThreshold = 180 * time.Second
	srv := NewServer(cfg, store)
	srv.SetExecutor(&fakeExecutor{})

	clock := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	reg := registerTestHost(t, srv, "host-bt", "BT Host")
	// Send initial probe report with an uncommented 5432/tcp UFW rule so host is online.
	rep := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:bt-fw-1",
		Inventory: &protocol.ProbeInventory{
			FirewallRules: []protocol.ProbeFirewallRule{
				{Engine: "ufw", Direction: "in", PortProto: "5432/tcp", Source: "Anywhere", Action: "allow", Comment: "", Enabled: true},
			},
		},
	}
	doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))

	// Mock Baota Panel server.
	const rawBtKey = "dU63TestSecretBaotaApiKey9988ase5"
	btMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/system":
			_, _ = w.Write([]byte(`{"system":"Ubuntu 20.04","version":"11.0.1","memTotal":24000,"memRealUsed":8000}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "sites":
			_, _ = w.Write([]byte(`{"data":[{"id":1,"name":"site.local","path":"/www/wwwroot/site","status":"1","ps":"测试站","addtime":"2026-01-01","edate":"0000-00-00","project_type":"PHP"}]}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "firewall":
			_, _ = w.Write([]byte(`{"data":[{"id":7,"port":"5432","ps":"PgSQL数据库端口放行","addtime":"2026-01-02","status":1}]}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "crontab":
			_, _ = w.Write([]byte(`{"data":[{"id":3,"name":"日志轮转","type":"day","where_hour":4,"where_minute":0,"status":1,"addtime":"2026-01-03","echo":"logrot"}]}`))
		case r.URL.Path == "/data" && r.URL.Query().Get("table") == "databases":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.URL.Path == "/site" && r.URL.Query().Get("action") == "SiteStop":
			_, _ = w.Write([]byte(`{"status":true,"msg":"站点已停用"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer btMock.Close()

	// 1. Plugin disabled by default -> MUST return HTTP 403 plugin_disabled.
	disRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/bt/binding", nil, nil)
	if disRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when bt-panel disabled, got %d: %s", disRec.Code, disRec.Body.String())
	}
	if !bytes.Contains(disRec.Body.Bytes(), []byte(`"plugin_disabled"`)) {
		t.Fatalf("expected plugin_disabled error body, got %s", disRec.Body.String())
	}

	// 2. Enable bt-panel plugin.
	en := true
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/bt-panel", protocol.PatchPluginRequest{Enabled: &en}, nil)

	// 3. Unbound host returns bound=false.
	unbRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/bt/binding", nil, nil)
	if unbRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on unbound GET, got %d", unbRec.Code)
	}
	var bindDTO protocol.BtPanelBinding
	_ = json.Unmarshal(unbRec.Body.Bytes(), &bindDTO)
	if bindDTO.Bound {
		t.Fatalf("expected bound=false initially")
	}

	// 4. Bind host with raw API key -> stored encrypted, NEVER returned raw.
	putRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/bt/binding", protocol.UpsertBtBindingRequest{
		PanelURL:      btMock.URL,
		APIKey:        rawBtKey,
		SkipTLSVerify: false,
		Actor:         "lin-admin",
	}, nil)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT binding failed: %d %s", putRec.Code, putRec.Body.String())
	}
	if bytes.Contains(putRec.Body.Bytes(), []byte(rawBtKey)) {
		t.Fatalf("raw Baota API key MUST NEVER appear in PUT response")
	}
	_ = json.Unmarshal(putRec.Body.Bytes(), &bindDTO)
	if !bindDTO.Bound || bindDTO.APIKeyMasked != "dU63...ase5" {
		t.Fatalf("unexpected binding DTO: %+v", bindDTO)
	}

	// 5. Update panelUrl with empty apiKey -> retains existing encrypted key!
	putKeepRec := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/bt/binding", protocol.UpsertBtBindingRequest{
		PanelURL:      btMock.URL + "/",
		APIKey:        "",
		SkipTLSVerify: true,
	}, nil)
	if putKeepRec.Code != http.StatusOK {
		t.Fatalf("PUT retain key failed: %d %s", putKeepRec.Code, putKeepRec.Body.String())
	}

	// 6. Test connection & fetch overview.
	testRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/bt/test", nil, nil)
	if testRec.Code != http.StatusOK {
		t.Fatalf("POST bt/test failed: %d %s", testRec.Code, testRec.Body.String())
	}
	var testResp protocol.BtTestConnectionResponse
	_ = json.Unmarshal(testRec.Body.Bytes(), &testResp)
	if !testResp.OK || testResp.BtVersion != "11.0.1" {
		t.Fatalf("unexpected bt/test resp: %+v", testResp)
	}

	ovRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/bt/overview", nil, nil)
	if ovRec.Code != http.StatusOK {
		t.Fatalf("GET bt/overview failed: %d %s", ovRec.Code, ovRec.Body.String())
	}
	if bytes.Contains(ovRec.Body.Bytes(), []byte(rawBtKey)) {
		t.Fatalf("raw Baota API key MUST NEVER appear in overview response")
	}
	var ov protocol.BtPanelOverview
	_ = json.Unmarshal(ovRec.Body.Bytes(), &ov)
	if len(ov.Sites) != 1 || len(ov.FirewallRules) != 1 || len(ov.Crontabs) != 1 || ov.Databases == nil || ov.Warnings == nil {
		t.Fatalf("unexpected overview payload: %+v", ov)
	}

	// 7. GET /api/v1/hosts/{id}/detail enriches empty UFW 5432/tcp comment from cached Baota remark.
	detRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	var detail protocol.HostDetailBundle
	_ = json.Unmarshal(detRec.Body.Bytes(), &detail)
	if len(detail.FirewallRules) != 1 || detail.FirewallRules[0].Comment != "PgSQL数据库端口放行" {
		t.Fatalf("expected enriched firewall remark on 5432/tcp, got %+v", detail.FirewallRules)
	}

	// 8. Action confirmation gate: viaConfirmation=false -> 400 + blocked audit.
	unconfAct := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/bt/actions", protocol.BtPanelActionRequest{
		Action:          "bt_site_stop",
		TargetID:        "1",
		TargetLabel:     "site.local",
		ViaConfirmation: false,
	}, nil)
	if unconfAct.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed bt action, got %d", unconfAct.Code)
	}

	// Confirmed online action -> 200 + success audit.
	okAct := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/bt/actions", protocol.BtPanelActionRequest{
		Action:          "bt_site_stop",
		TargetID:        "1",
		TargetLabel:     "site.local",
		ViaConfirmation: true,
	}, nil)
	if okAct.Code != http.StatusOK {
		t.Fatalf("expected 200 on confirmed bt action, got %d: %s", okAct.Code, okAct.Body.String())
	}

	// 9. Disabling bt-panel blocks /bt/overview (403) while preserving binding in DB!
	dis := false
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/bt-panel", protocol.PatchPluginRequest{Enabled: &dis}, nil)
	ovDisRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/bt/overview", nil, nil)
	if ovDisRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after disabling bt-panel, got %d", ovDisRec.Code)
	}
	if _, err := store.GetBtBinding(context.Background(), reg.HostID); err != nil {
		t.Fatalf("disabling bt-panel MUST NOT delete host_bt_bindings row: %v", err)
	}

	// Re-enable -> disconnect host -> action returns 409 + blocked audit!
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/bt-panel", protocol.PatchPluginRequest{Enabled: &en}, nil)
	clock = clock.Add(200 * time.Second)
	discAct := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/bt/actions", protocol.BtPanelActionRequest{
		Action:          "bt_site_stop",
		TargetID:        "1",
		TargetLabel:     "site.local",
		ViaConfirmation: true,
	}, nil)
	if discAct.Code != http.StatusConflict {
		t.Fatalf("expected 409 on disconnected host bt action, got %d: %s", discAct.Code, discAct.Body.String())
	}

	// 10. DELETE binding succeeds and clears stored binding.
	delRec := doJSONReq(t, srv, http.MethodDelete, "/api/v1/hosts/"+reg.HostID+"/bt/binding", nil, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE binding failed: %d", delRec.Code)
	}
	if _, err := store.GetBtBinding(context.Background(), reg.HostID); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound after DELETE binding, got %v", err)
	}
}

func TestPhase7_DockerV2EndpointsPluginGateAndGuards(t *testing.T) {
	srv, _, clock := newTestServer(t, 120*time.Second, 180*time.Second)
	reg := registerTestHost(t, srv, "host-dk2", "Docker V2 Host")

	t0 := *clock
	doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:dk2-online",
		Metrics:       protocol.ProbeMetrics{CPUPct: protocol.Float64Ptr(10.0)},
	}, probeHeaders(reg))

	// 1. Logs & Inspect succeed when docker plugin is enabled.
	logsRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/docker/new-api/logs?tail=25", nil, nil)
	if logsRec.Code != http.StatusOK {
		t.Fatalf("GET docker logs failed: %d %s", logsRec.Code, logsRec.Body.String())
	}
	var logsResp protocol.DockerLogsResponse
	_ = json.Unmarshal(logsRec.Body.Bytes(), &logsResp)
	if logsResp.Tail != 25 || len(logsResp.Lines) != 1 {
		t.Fatalf("unexpected logs resp: %+v", logsResp)
	}

	inspRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/docker/new-api/inspect", nil, nil)
	if inspRec.Code != http.StatusOK {
		t.Fatalf("GET docker inspect failed: %d %s", inspRec.Code, inspRec.Body.String())
	}
	var inspResp protocol.DockerInspectSummary
	_ = json.Unmarshal(inspRec.Body.Bytes(), &inspResp)
	if len(inspResp.EnvKeys) != 2 || inspResp.ComposeProject != "codex2api" {
		t.Fatalf("unexpected inspect resp: %+v", inspResp)
	}

	// 2. Traversal in project query param & container name -> HTTP 400.
	badProjRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/docker/compose/file?project=..%2Fetc", nil, nil)
	if badProjRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal project param, got %d: %s", badProjRec.Code, badProjRec.Body.String())
	}

	// 3. Valid GET compose file -> 200.
	compGet := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/docker/compose/file?project=codex2api", nil, nil)
	if compGet.Code != http.StatusOK {
		t.Fatalf("GET compose file failed: %d %s", compGet.Code, compGet.Body.String())
	}

	// 4. Unconfirmed PUT compose file -> 400 + blocked audit.
	unconfPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/docker/compose/file?project=codex2api", protocol.UpdateComposeFileRequest{
		Content:         "services:\n  app:\n    image: app:2\n",
		ApplyUp:         false,
		ViaConfirmation: false,
	}, nil)
	if unconfPut.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unconfirmed compose PUT, got %d: %s", unconfPut.Code, unconfPut.Body.String())
	}
	var compPutResp protocol.UpdateComposeFileResponse
	_ = json.Unmarshal(unconfPut.Body.Bytes(), &compPutResp)
	if compPutResp.AuditLog.Result != protocol.AuditResultBlocked {
		t.Fatalf("expected blocked audit on unconfirmed compose PUT, got %+v", compPutResp.AuditLog)
	}

	// 5. Confirmed PUT compose file on online host -> 200 + backupPath + success audit.
	okPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/docker/compose/file?project=codex2api", protocol.UpdateComposeFileRequest{
		Content:         "services:\n  app:\n    image: app:2\n",
		ApplyUp:         true,
		Reason:          "upgrade image",
		ViaConfirmation: true,
	}, nil)
	if okPut.Code != http.StatusOK {
		t.Fatalf("expected 200 on confirmed compose PUT, got %d: %s", okPut.Code, okPut.Body.String())
	}
	_ = json.Unmarshal(okPut.Body.Bytes(), &compPutResp)
	if !compPutResp.OK || compPutResp.BackupPath == "" || !compPutResp.Applied || compPutResp.AuditLog.Action != "docker_compose_file_update" {
		t.Fatalf("unexpected confirmed compose PUT resp: %+v", compPutResp)
	}

	// 6. Disabling docker plugin -> ALL Docker V2 endpoints MUST return 403 plugin_disabled!
	dis := false
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/docker", protocol.PatchPluginRequest{Enabled: &dis}, nil)
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/hosts/" + reg.HostID + "/docker/new-api/logs", nil},
		{http.MethodGet, "/api/v1/hosts/" + reg.HostID + "/docker/new-api/inspect", nil},
		{http.MethodGet, "/api/v1/hosts/" + reg.HostID + "/docker/compose/file?project=codex2api", nil},
		{http.MethodPut, "/api/v1/hosts/" + reg.HostID + "/docker/compose/file?project=codex2api", protocol.UpdateComposeFileRequest{Content: "a: b", ViaConfirmation: true}},
		{http.MethodPost, "/api/v1/hosts/" + reg.HostID + "/actions", protocol.HostActionRequest{ActionCode: "docker_compose_restart", TargetObjectID: "codex2api", ViaConfirmation: true}},
	} {
		rec := doJSONReq(t, srv, tc.method, tc.path, tc.body, nil)
		if rec.Code != http.StatusForbidden || !bytes.Contains(rec.Body.Bytes(), []byte(`"plugin_disabled"`)) {
			t.Fatalf("expected 403 plugin_disabled for %s %s when docker disabled, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 7. Re-enable docker plugin, disconnect host -> PUT compose file & compose restart MUST return 409 + blocked audit!
	en := true
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/docker", protocol.PatchPluginRequest{Enabled: &en}, nil)
	*clock = t0.Add(200 * time.Second)

	discPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/docker/compose/file?project=codex2api", protocol.UpdateComposeFileRequest{
		Content:         "services:\n  app:\n    image: app:3\n",
		ViaConfirmation: true,
	}, nil)
	if discPut.Code != http.StatusConflict {
		t.Fatalf("expected 409 on disconnected compose PUT, got %d: %s", discPut.Code, discPut.Body.String())
	}
	discAct := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+reg.HostID+"/actions", protocol.HostActionRequest{
		ActionCode:      "docker_compose_restart",
		TargetObjectID:  "codex2api",
		ViaConfirmation: true,
	}, nil)
	if discAct.Code != http.StatusConflict {
		t.Fatalf("expected 409 on disconnected docker_compose_restart, got %d: %s", discAct.Code, discAct.Body.String())
	}
}

func TestBtFirewallRemarkCache_NegativeBackoffAndInFlightGuard(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	srv := NewServer(cfg, store)
	srv.SetExecutor(&fakeExecutor{})

	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	reg := registerTestHost(t, srv, "host-backoff", "Backoff Host")
	doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		PayloadDigest: "sha256:fw-backoff",
		Inventory: &protocol.ProbeInventory{
			FirewallRules: []protocol.ProbeFirewallRule{
				{Engine: "ufw", Direction: "in", PortProto: "5432/tcp", Source: "Anywhere", Action: "allow", Comment: "", Enabled: true},
			},
		},
	}, probeHeaders(reg))

	en := true
	doJSONReq(t, srv, http.MethodPatch, "/api/v1/plugins/bt-panel", protocol.PatchPluginRequest{Enabled: &en}, nil)

	var hits int
	failPanel := true
	btMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if failPanel {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status":false,"msg":"panel busy"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/safe/firewall/get_rules_list" {
			_, _ = w.Write([]byte(`[{"id":1,"ports":"5432","protocol":"tcp","types":"accept","brief":"PgSQL数据库端口放行"}]`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer btMock.Close()

	doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+reg.HostID+"/bt/binding", protocol.UpsertBtBindingRequest{
		PanelURL: btMock.URL,
		APIKey:   "dU63TestBackoffSecretKey9988ase5",
	}, nil)

	// 1. First /detail call hits Baota once and fails -> triggers 60s error backoff.
	doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	firstHits := hits
	if firstHits == 0 {
		t.Fatalf("expected initial fetch attempt against Baota")
	}

	// 2. Subsequent 10s polls within 60s backoff MUST NOT hammer Baota!
	for _, offset := range []time.Duration{10 * time.Second, 20 * time.Second, 45 * time.Second} {
		clock = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).Add(offset)
		doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	}
	if hits != firstHits {
		t.Fatalf("negative-cache backoff violated: hits grew from %d to %d within 60s", firstHits, hits)
	}

	// 3. Past 60s backoff, Baota recovers -> /detail refreshes and caches remark for 5m!
	failPanel = false
	clock = time.Date(2026, 12, 1, 12, 1, 5, 0, time.UTC)
	detRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	var detail protocol.HostDetailBundle
	_ = json.Unmarshal(detRec.Body.Bytes(), &detail)
	if len(detail.FirewallRules) != 1 || detail.FirewallRules[0].Comment != "PgSQL数据库端口放行" {
		t.Fatalf("expected enriched remark after backoff expiry, got %+v", detail.FirewallRules)
	}
	hitsAfterRecover := hits

	// 4. Within 5m success TTL (e.g. +3m), /detail serves from cache with ZERO calls to Baota.
	clock = clock.Add(3 * time.Minute)
	doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	if hits != hitsAfterRecover {
		t.Fatalf("5m success cache violated: hits grew from %d to %d", hitsAfterRecover, hits)
	}

	// 5. In-flight guard prevents concurrent stampede for the same hostID.
	if !srv.btFwCache.tryStartRefresh(reg.HostID) {
		t.Fatalf("expected first tryStartRefresh to succeed")
	}
	if srv.btFwCache.tryStartRefresh(reg.HostID) {
		t.Fatalf("expected second concurrent tryStartRefresh to be skipped")
	}
	srv.btFwCache.finishRefresh(reg.HostID)
	if !srv.btFwCache.tryStartRefresh(reg.HostID) {
		t.Fatalf("expected tryStartRefresh to succeed after finishRefresh")
	}
	srv.btFwCache.finishRefresh(reg.HostID)

	// 6. When binding LastStatus == "error", /detail MUST NOT call Baota in the background even after cache expiry.
	if err := store.UpdateBtBindingStatus(context.Background(), reg.HostID, "", "error", "密钥校验失败", clock); err != nil {
		t.Fatalf("set binding error status: %v", err)
	}
	srv.btFwCache.invalidate(reg.HostID)
	hitsBeforeErrorPoll := hits
	clock = clock.Add(10 * time.Minute)
	doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	if hits != hitsBeforeErrorPoll {
		t.Fatalf("expected ZERO background Baota calls when binding LastStatus=='error', got +%d", hits-hitsBeforeErrorPoll)
	}
}

func TestOrphanedAnomalyResolution_UpholdsAllThreeSemanticIronRules(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.StaleThreshold = 60 * time.Second
	cfg.DisconnectThreshold = 120 * time.Second
	srv := NewServer(cfg, store)

	clock := time.Date(2026, 12, 3, 8, 30, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID: "host-orphan-test", Name: "Orphan Test Host", IP: "10.0.0.55",
	}, nil)
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)

	getAnomalies := func() []protocol.HostAnomaly {
		t.Helper()
		rec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID, nil, nil)
		var node protocol.ServerNode
		_ = json.Unmarshal(rec.Body.Bytes(), &node)
		return node.Anomalies
	}

	// 1. Report an exited temp Docker Compose container (8f030bbcb31a_ohp-web) + a healthy container.
	rep1 := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		ProbeVersion:  "0.3.2",
		Seq:           1,
		CollectedAt:   clock,
		PayloadDigest: "sha256:orphan-1",
		Inventory: &protocol.ProbeInventory{
			DockerContainers: []protocol.ProbeDockerContainer{
				{ID: "8f030bbcb31a", Name: "8f030bbcb31a_ohp-web", Image: "ohp-web:local", State: "exited"},
				{ID: "alive1", Name: "ohp-web", Image: "ohp-web:local", State: "running"},
			},
			CollectorStatuses: map[string]protocol.CollectorState{
				"docker": {Status: protocol.CollectorStatusOK},
			},
		},
	}
	if rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep1, probeHeaders(reg)); rec.Code != http.StatusOK {
		t.Fatalf("rep1 failed: %d %s", rec.Code, rec.Body.String())
	}
	if anoms := getAnomalies(); len(anoms) != 1 || anoms[0].TargetObjectID != "8f030bbcb31a_ohp-web" {
		t.Fatalf("expected 1 exited container anomaly, got %+v", anoms)
	}

	// 2. Iron Rule #1 (缺测 ≠ 恢复): container absent when docker collector status is "error", "restricted", or omitted -> MUST preserve anomaly!
	for i, cs := range []map[string]protocol.CollectorState{
		{"docker": {Status: protocol.CollectorStatusError, Reason: "proxy unreachable"}},
		{"docker": {Status: protocol.CollectorStatusRestricted, Reason: "permission_denied"}},
		nil,
	} {
		clock = clock.Add(15 * time.Second)
		repDegraded := protocol.ProbeReport{
			HostID:        reg.HostID,
			CredentialID:  reg.CredentialID,
			ProbeVersion:  "0.3.2",
			Seq:           int64(2 + i),
			CollectedAt:   clock,
			PayloadDigest: fmt.Sprintf("sha256:orphan-degraded-%d", i),
			Inventory: &protocol.ProbeInventory{
				DockerContainers:  []protocol.ProbeDockerContainer{{ID: "alive1", Name: "ohp-web", State: "running"}},
				CollectorStatuses: cs,
			},
		}
		_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", repDegraded, probeHeaders(reg))
		if anoms := getAnomalies(); len(anoms) != 1 {
			t.Fatalf("case %d: degraded/omitted docker collector MUST NOT auto-clear anomaly, got %+v", i, anoms)
		}
	}

	// 3. Iron Rule #2 (重复旧样本 ≠ 新采样): repeated payload_digest past staleThreshold -> MUST NOT resolve!
	clock = clock.Add(90 * time.Second)
	repRepeated := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		ProbeVersion:  "0.3.2",
		Seq:           5,
		CollectedAt:   clock,
		PayloadDigest: "sha256:orphan-degraded-2", // same digest as previous report -> stale / isRepeated=true!
		Inventory: &protocol.ProbeInventory{
			DockerContainers: []protocol.ProbeDockerContainer{{ID: "alive1", Name: "ohp-web", State: "running"}},
			CollectorStatuses: map[string]protocol.CollectorState{
				"docker": {Status: protocol.CollectorStatusOK},
			},
		},
	}
	repRepRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", repRepeated, probeHeaders(reg))
	var repRepResp protocol.ProbeReportResponse
	_ = json.Unmarshal(repRepRec.Body.Bytes(), &repRepResp)
	if repRepResp.ProbeStatus != protocol.ProbeStatusStale {
		t.Fatalf("expected stale probe status on repeated digest, got %s", repRepResp.ProbeStatus)
	}
	if anoms := getAnomalies(); len(anoms) != 1 {
		t.Fatalf("repeated/stale sample MUST NOT resolve orphaned anomaly, got %+v", anoms)
	}

	// 4. Iron Rule #3 (断联 ≠ 故障恢复): disconnect sweep -> MUST preserve anomaly!
	clock = clock.Add(150 * time.Second)
	if _, err := srv.SweepNow(context.Background()); err != nil {
		t.Fatalf("SweepNow: %v", err)
	}
	if anoms := getAnomalies(); len(anoms) != 1 || !anoms[0].PersistedBeforeDisconnect {
		t.Fatalf("disconnect sweep MUST preserve anomaly with persistedBeforeDisconnect=true, got %+v", anoms)
	}

	// 5. Fresh (!isRepeated) report with collector_status.docker.status == "ok" and 8f030bbcb31a_ohp-web absent -> AUTO-RESOLVES!
	clock = clock.Add(15 * time.Second)
	repFresh := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		ProbeVersion:  "0.3.2",
		Seq:           6,
		CollectedAt:   clock,
		PayloadDigest: "sha256:orphan-fresh-clean",
		Inventory: &protocol.ProbeInventory{
			DockerContainers: []protocol.ProbeDockerContainer{
				{ID: "alive1", Name: "ohp-web", Image: "ohp-web:local", State: "running"},
			},
			CollectorStatuses: map[string]protocol.CollectorState{
				"docker": {Status: protocol.CollectorStatusOK},
			},
		},
	}
	if rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", repFresh, probeHeaders(reg)); rec.Code != http.StatusOK {
		t.Fatalf("repFresh failed: %d %s", rec.Code, rec.Body.String())
	}
	if anoms := getAnomalies(); len(anoms) != 0 {
		t.Fatalf("expected deleted container anomaly auto-resolved on fresh authoritative ok report, got %+v", anoms)
	}

	// 6. Empty non-nil DockerContainers slice ([]ProbeDockerContainer{}) with docker status == "ok" ALSO resolves all orphaned docker anomalies!
	clock = clock.Add(15 * time.Second)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: reg.HostID, CredentialID: reg.CredentialID, ProbeVersion: "0.3.2", Seq: 7, CollectedAt: clock, PayloadDigest: "sha256:orphan-exited-2",
		Inventory: &protocol.ProbeInventory{
			DockerContainers:  []protocol.ProbeDockerContainer{{ID: "tmp2", Name: "temp_dead_ctr", State: "dead"}},
			CollectorStatuses: map[string]protocol.CollectorState{"docker": {Status: protocol.CollectorStatusOK}},
		},
	}, probeHeaders(reg))
	if anoms := getAnomalies(); len(anoms) != 1 {
		t.Fatalf("expected 1 dead container anomaly, got %+v", anoms)
	}
	clock = clock.Add(15 * time.Second)
	_ = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", protocol.ProbeReport{
		HostID: reg.HostID, CredentialID: reg.CredentialID, ProbeVersion: "0.3.2", Seq: 8, CollectedAt: clock, PayloadDigest: "sha256:orphan-zero-ctrs",
		Inventory: &protocol.ProbeInventory{
			DockerContainers:  []protocol.ProbeDockerContainer{},
			CollectorStatuses: map[string]protocol.CollectorState{"docker": {Status: protocol.CollectorStatusOK}},
		},
	}, probeHeaders(reg))
	if anoms := getAnomalies(); len(anoms) != 0 {
		t.Fatalf("expected 0 anomalies when authoritative ok report has empty container slice, got %+v", anoms)
	}
}

func assertNginxSiteSSLPathsHTTPPersistence(t *testing.T, srv *Server, hostID string) {
	t.Helper()

	clock := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	reg := registerTestHost(t, srv, hostID, "Nginx SSL Path Host")

	rep := protocol.ProbeReport{
		HostID:        reg.HostID,
		CredentialID:  reg.CredentialID,
		ProbeVersion:  "0.4.0-test",
		Seq:           1,
		CollectedAt:   clock,
		PayloadDigest: "sha256:nginx-ssl-paths-v1",
		Metrics: protocol.ProbeMetrics{
			CPUPct:     protocol.Float64Ptr(8.5),
			MemUsedGB:  protocol.Float64Ptr(2.5),
			MemTotalGB: protocol.Float64Ptr(8.0),
		},
		Inventory: &protocol.ProbeInventory{
			NginxSites: []protocol.ProbeNginxSite{
				{
					Name:                  "app.example.com",
					ServerNames:           []string{"app.example.com", "www.example.com"},
					ListenPorts:           []int{80, 443},
					RootOrUpstream:        "http://127.0.0.1:18080",
					Status:                "ok",
					TLSCertDomain:         "app.example.com",
					TLSDaysLeft:           protocol.IntPtr(55),
					SSLCertificatePath:    "/etc/letsencrypt/live/app.example.com/fullchain.pem",
					SSLCertificateKeyPath: "/etc/letsencrypt/live/app.example.com/privkey.pem",
					ConfigPath:            "/etc/nginx/sites-enabled/app.example.com.conf",
					ConfigExcerpt:         "server { listen 443 ssl; }",
				},
				{
					Name:                  "missing-cert.example.com",
					ServerNames:           []string{"missing-cert.example.com"},
					ListenPorts:           []int{443},
					RootOrUpstream:        "/var/www/missing",
					Status:                "ok",
					TLSCertDomain:         "",
					TLSDaysLeft:           nil,
					SSLCertificatePath:    "/etc/nginx/ssl/my site/fullchain.pem",
					SSLCertificateKeyPath: "/etc/nginx/ssl/my site/privkey.pem",
					ConfigPath:            "/etc/nginx/sites-enabled/missing-cert.conf",
					ConfigExcerpt:         "server { listen 443 ssl; }",
				},
				{
					Name:           "plain.example.com",
					ServerNames:    []string{"plain.example.com"},
					ListenPorts:    []int{80},
					RootOrUpstream: "/var/www/plain",
					Status:         "ok",
					TLSDaysLeft:    nil,
					ConfigPath:     "/etc/nginx/sites-enabled/plain.conf",
					ConfigExcerpt:  "server { listen 80; }",
				},
			},
			CollectorStatuses: map[string]protocol.CollectorState{
				"nginx": {Status: protocol.CollectorStatusOK},
			},
		},
	}

	rec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))
	if rec.Code != http.StatusOK {
		t.Fatalf("probe report v1 failed: %d %s", rec.Code, rec.Body.String())
	}

	detRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	if detRec.Code != http.StatusOK {
		t.Fatalf("host detail v1 failed: %d %s", detRec.Code, detRec.Body.String())
	}

	var detail protocol.HostDetailBundle
	if err := json.Unmarshal(detRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode host detail v1: %v", err)
	}
	if len(detail.NginxSites) != 3 {
		t.Fatalf("expected 3 nginx sites, got %d", len(detail.NginxSites))
	}

	byName := make(map[string]protocol.NginxSite, len(detail.NginxSites))
	for _, s := range detail.NginxSites {
		byName[s.Name] = s
	}

	appSite := byName["app.example.com"]
	if appSite.SSLCertificatePath != "/etc/letsencrypt/live/app.example.com/fullchain.pem" ||
		appSite.SSLCertificateKeyPath != "/etc/letsencrypt/live/app.example.com/privkey.pem" {
		t.Fatalf("app.example.com SSL paths mismatch: cert=%q key=%q", appSite.SSLCertificatePath, appSite.SSLCertificateKeyPath)
	}
	if appSite.TLSCertDomain != "app.example.com" || appSite.TLSDaysLeft == nil || *appSite.TLSDaysLeft != 55 {
		t.Fatalf("app.example.com TLS observation mismatch: domain=%q days=%v", appSite.TLSCertDomain, appSite.TLSDaysLeft)
	}

	missingSite := byName["missing-cert.example.com"]
	if missingSite.SSLCertificatePath != "/etc/nginx/ssl/my site/fullchain.pem" ||
		missingSite.SSLCertificateKeyPath != "/etc/nginx/ssl/my site/privkey.pem" {
		t.Fatalf("missing-cert.example.com SSL paths mismatch: cert=%q key=%q", missingSite.SSLCertificatePath, missingSite.SSLCertificateKeyPath)
	}
	if missingSite.TLSDaysLeft != nil || missingSite.TLSCertDomain != "" {
		t.Fatalf("missing-cert.example.com must preserve nil tlsDaysLeft, got domain=%q days=%v", missingSite.TLSCertDomain, missingSite.TLSDaysLeft)
	}

	plainSite := byName["plain.example.com"]
	if plainSite.SSLCertificatePath != "" || plainSite.SSLCertificateKeyPath != "" {
		t.Fatalf("plain.example.com expected empty SSL paths, got cert=%q key=%q", plainSite.SSLCertificatePath, plainSite.SSLCertificateKeyPath)
	}
	if plainSite.TLSDaysLeft != nil {
		t.Fatalf("plain.example.com expected nil tlsDaysLeft, got %v", *plainSite.TLSDaysLeft)
	}

	// Verify raw JSON wire contract (camelCase keys, omitted when empty, explicit null for missing tlsDaysLeft).
	var rawDetail map[string]any
	if err := json.Unmarshal(detRec.Body.Bytes(), &rawDetail); err != nil {
		t.Fatalf("unmarshal raw detail: %v", err)
	}
	rawSites, ok := rawDetail["nginxSites"].([]any)
	if !ok || len(rawSites) != 3 {
		t.Fatalf("expected 3 raw nginxSites, got %#v", rawDetail["nginxSites"])
	}
	rawByName := make(map[string]map[string]any, len(rawSites))
	for _, item := range rawSites {
		m := item.(map[string]any)
		rawByName[m["name"].(string)] = m
	}
	if rawByName["app.example.com"]["sslCertificatePath"] != "/etc/letsencrypt/live/app.example.com/fullchain.pem" ||
		rawByName["app.example.com"]["sslCertificateKeyPath"] != "/etc/letsencrypt/live/app.example.com/privkey.pem" {
		t.Fatalf("unexpected raw JSON for app.example.com: %#v", rawByName["app.example.com"])
	}
	if val, exists := rawByName["missing-cert.example.com"]["tlsDaysLeft"]; !exists || val != nil {
		t.Fatalf("expected explicit JSON null tlsDaysLeft for missing-cert.example.com, got exists=%v val=%#v", exists, val)
	}
	if _, exists := rawByName["plain.example.com"]["sslCertificatePath"]; exists {
		t.Fatalf("expected sslCertificatePath omitted for plain HTTP site: %#v", rawByName["plain.example.com"])
	}
	if _, exists := rawByName["plain.example.com"]["sslCertificateKeyPath"]; exists {
		t.Fatalf("expected sslCertificateKeyPath omitted for plain HTTP site: %#v", rawByName["plain.example.com"])
	}

	// Subsequent report updating SSL paths must persist and be returned intact.
	clock = clock.Add(30 * time.Second)
	rep.Seq = 2
	rep.CollectedAt = clock
	rep.PayloadDigest = "sha256:nginx-ssl-paths-v2"
	rep.Inventory.NginxSites[0].SSLCertificatePath = "/etc/nginx/ssl/app.example.com/fullchain.pem"
	rep.Inventory.NginxSites[0].SSLCertificateKeyPath = "/etc/nginx/ssl/app.example.com/privkey.pem"

	rec2 := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))
	if rec2.Code != http.StatusOK {
		t.Fatalf("probe report v2 failed: %d %s", rec2.Code, rec2.Body.String())
	}

	detRec2 := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+reg.HostID+"/detail", nil, nil)
	if detRec2.Code != http.StatusOK {
		t.Fatalf("host detail v2 failed: %d %s", detRec2.Code, detRec2.Body.String())
	}
	var detail2 protocol.HostDetailBundle
	if err := json.Unmarshal(detRec2.Body.Bytes(), &detail2); err != nil {
		t.Fatalf("decode host detail v2: %v", err)
	}
	for _, s := range detail2.NginxSites {
		if s.Name == "app.example.com" {
			if s.SSLCertificatePath != "/etc/nginx/ssl/app.example.com/fullchain.pem" ||
				s.SSLCertificateKeyPath != "/etc/nginx/ssl/app.example.com/privkey.pem" {
				t.Fatalf("updated SSL paths not persisted: cert=%q key=%q", s.SSLCertificatePath, s.SSLCertificateKeyPath)
			}
			return
		}
	}
	t.Fatalf("app.example.com missing from v2 host detail")
}

func TestNginxSiteSSLPathsHTTPPersistenceMemStore(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.StaleThreshold = 120 * time.Second
	cfg.DisconnectThreshold = 180 * time.Second
	srv := NewServer(cfg, store)

	assertNginxSiteSSLPathsHTTPPersistence(t, srv, "host-nginx-ssl-mem")
}
