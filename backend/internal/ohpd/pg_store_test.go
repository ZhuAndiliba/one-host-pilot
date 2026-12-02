package ohpd

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"one-host-pilot/backend/internal/db"
	"one-host-pilot/backend/internal/protocol"
)

// TestPGStore_Integration verifies PGStore end-to-end against a real PostgreSQL
// database when OHP_DATABASE_URL is configured, cleaning up all synthetic test rows.
func TestPGStore_Integration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("OHP_DATABASE_URL"))
	if dsn == "" {
		t.Skip("OHP_DATABASE_URL not set; skipping live PostgreSQL integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	// Register pool.Close BEFORE the row-deletion cleanup so LIFO order deletes
	// synthetic rows while the pool is still open, then closes the pool.
	t.Cleanup(pool.Close)

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate db: %v", err)
	}

	hostID := "test-pg-" + NewID("h")
	testPluginID := "test-pg-plugin-" + NewID("p")
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		if _, err := pool.Exec(cleanCtx, `DELETE FROM hosts WHERE id = $1`, hostID); err != nil {
			t.Errorf("cleanup test host %s: %v", hostID, err)
		}
		if _, err := pool.Exec(cleanCtx, `DELETE FROM plugin_settings WHERE plugin_id = $1`, testPluginID); err != nil {
			t.Errorf("cleanup test plugin_settings %s: %v", testPluginID, err)
		}
		if _, err := pool.Exec(cleanCtx, `DELETE FROM audit_logs WHERE host_id = $1 OR actor = 'ohpd-pg-test'`, hostID); err != nil {
			t.Errorf("cleanup test audit logs for %s: %v", hostID, err)
		}
	})

	store := NewPGStore(pool)
	cfg := DefaultConfig()
	cfg.StaleThreshold = 10 * time.Second
	cfg.DisconnectThreshold = 20 * time.Second
	srv := NewServer(cfg, store)

	clock := time.Now().UTC().Truncate(time.Second)
	srv.SetClock(func() time.Time { return clock })

	// 1. Register host via API
	regRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/register", protocol.RegisterHostRequest{
		ID:     hostID,
		Name:   "PG Integration Test Host",
		Region: "local",
		IP:     "127.0.0.1",
		OS:     "Debian 12",
		Actor:  "ohpd-pg-test",
	}, nil)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register host failed: %d %s", regRec.Code, regRec.Body.String())
	}
	var reg protocol.RegisterHostResponse
	_ = json.Unmarshal(regRec.Body.Bytes(), &reg)

	// 2. Send report with net_tx_mbps: null and a disk >= 90% anomaly
	t0 := clock
	rep := protocol.ProbeReport{
		HostID:        hostID,
		CredentialID:  reg.CredentialID,
		ProbeVersion:  "0.2.0-test",
		Seq:           1,
		CollectedAt:   t0,
		PayloadDigest: "sha256:pg-digest-1",
		Metrics: protocol.ProbeMetrics{
			CPUPct:     protocol.Float64Ptr(12.5),
			MemUsedGB:  protocol.Float64Ptr(2.0),
			MemTotalGB: protocol.Float64Ptr(8.0),
			NetRxMbps:  protocol.Float64Ptr(5.1),
			NetTxMbps:  nil, // MUST remain SQL NULL and JSON null
		},
		Disks: []protocol.ProbeDisk{
			{MountPoint: "/data", Device: "/dev/vdb", FSType: "ext4", UsedPct: protocol.Float64Ptr(92.0)},
		},
		Inventory: &protocol.ProbeInventory{
			CollectorStatuses: map[string]protocol.CollectorState{
				"docker": {Status: protocol.CollectorStatusOK},
				"nginx":  {Status: protocol.CollectorStatusRestricted, Reason: "no acl"},
			},
		},
	}
	repRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))
	if repRec.Code != http.StatusOK {
		t.Fatalf("probe report failed: %d %s", repRec.Code, repRec.Body.String())
	}

	// Verify SQL NULL directly in PostgreSQL.
	var dbNetTx *float64
	err = pool.QueryRow(ctx, `
		SELECT net_tx_mbps FROM host_metric_snapshots WHERE host_id = $1 ORDER BY id DESC LIMIT 1
	`, hostID).Scan(&dbNetTx)
	if err != nil {
		t.Fatalf("query snapshot: %v", err)
	}
	if dbNetTx != nil {
		t.Fatalf("expected SQL NULL for net_tx_mbps, got %v", *dbNetTx)
	}

	// 3. Repeated digest after staleThreshold -> stale, last_sample_changed_at unchanged
	clock = t0.Add(15 * time.Second)
	rep.Seq = 2
	repRec = doJSONReq(t, srv, http.MethodPost, "/api/v1/probe/report", rep, probeHeaders(reg))
	var repResp protocol.ProbeReportResponse
	_ = json.Unmarshal(repRec.Body.Bytes(), &repResp)
	if repResp.ProbeStatus != protocol.ProbeStatusStale {
		t.Fatalf("expected stale in PGStore, got %s", repResp.ProbeStatus)
	}

	// 4. Disconnect sweep -> disconnected + anomaly preserved + write blocked (409)
	clock = t0.Add(45 * time.Second)
	n, err := srv.SweepNow(ctx)
	if err != nil {
		t.Fatalf("sweep failed: %v", err)
	}
	if n < 1 {
		t.Fatalf("expected host to be swept disconnected")
	}

	detailRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+hostID+"/detail", nil, nil)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("detail failed: %d %s", detailRec.Code, detailRec.Body.String())
	}
	var detail protocol.HostDetailBundle
	_ = json.Unmarshal(detailRec.Body.Bytes(), &detail)
	if detail.Host == nil || detail.Host.ProbeStatus != protocol.ProbeStatusDisconnected {
		t.Fatalf("expected disconnected host in detail, got %+v", detail.Host)
	}
	if len(detail.Host.Anomalies) != 1 || !detail.Host.Anomalies[0].PersistedBeforeDisconnect {
		t.Fatalf("expected preserved anomaly with persistedBeforeDisconnect=true, got %+v", detail.Host.Anomalies)
	}
	if detail.CollectorStatuses["docker"].Status != protocol.CollectorStatusOK ||
		detail.CollectorStatuses["nginx"].Status != protocol.CollectorStatusRestricted {
		t.Fatalf("expected persisted collectorStatus in PGStore, got %+v", detail.CollectorStatuses)
	}

	actRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+hostID+"/actions", protocol.HostActionRequest{
		Actor:           "ohpd-pg-test",
		TargetType:      "host",
		TargetLabel:     hostID,
		ActionCode:      "host.reboot",
		ViaConfirmation: true,
	}, nil)
	if actRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on disconnected PG host, got %d: %s", actRec.Code, actRec.Body.String())
	}

	// 5. Verify 10 seeded plugins exist (including bt-panel) and PG bt_bindings CRUD works.
	pRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins", nil, nil)
	var plugins []protocol.PluginConfig
	_ = json.Unmarshal(pRec.Body.Bytes(), &plugins)
	if len(plugins) != 10 {
		t.Fatalf("expected 10 seeded plugins in PG, got %d", len(plugins))
	}

	savedBind, err := store.UpsertBtBinding(ctx, BtBindingRecord{
		HostID:       hostID,
		PanelURL:     "http://127.0.0.1:8888",
		APIKeyEnc:    "v1:test-enc",
		APIKeyMasked: "test...1234",
		LastStatus:   "unknown",
	}, clock)
	if err != nil || savedBind.PanelURL != "http://127.0.0.1:8888" {
		t.Fatalf("PG UpsertBtBinding failed: %+v err=%v", savedBind, err)
	}
	if err := store.UpdateBtBindingStatus(ctx, hostID, "11.0.0", "ok", "", clock); err != nil {
		t.Fatalf("PG UpdateBtBindingStatus failed: %v", err)
	}
	loadedBind, err := store.GetBtBinding(ctx, hostID)
	if err != nil || loadedBind.LastStatus != "ok" || loadedBind.BtVersion != "11.0.0" {
		t.Fatalf("PG GetBtBinding mismatch: %+v err=%v", loadedBind, err)
	}
	if err := store.DeleteBtBinding(ctx, hostID); err != nil {
		t.Fatalf("PG DeleteBtBinding failed: %v", err)
	}

	// 6. Phase 9 (P0): Host metadata PATCH, credential list/rotate, host_ssh_configs, plugin_settings.
	patchRec := doJSONReq(t, srv, http.MethodPatch, "/api/v1/hosts/"+hostID, protocol.UpdateHostRequest{
		Name:   "PG Integration Host Renamed",
		Region: "cn-shanghai",
		Actor:  "ohpd-pg-test",
	}, nil)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PG PATCH host failed: %d %s", patchRec.Code, patchRec.Body.String())
	}

	rotRec := doJSONReq(t, srv, http.MethodPost, "/api/v1/hosts/"+hostID+"/credentials/rotate", protocol.RotateCredentialRequest{
		Label:           "pg-test-rotation",
		RevokeExisting:  true,
		ViaConfirmation: true,
		Actor:           "ohpd-pg-test",
	}, nil)
	if rotRec.Code != http.StatusOK {
		t.Fatalf("PG rotate credential failed: %d %s", rotRec.Code, rotRec.Body.String())
	}
	var rotResp protocol.RotateCredentialResponse
	_ = json.Unmarshal(rotRec.Body.Bytes(), &rotResp)

	credsRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+hostID+"/credentials", nil, nil)
	if credsRec.Code != http.StatusOK {
		t.Fatalf("PG list credentials failed: %d %s", credsRec.Code, credsRec.Body.String())
	}
	var creds []protocol.HostCredentialSummary
	_ = json.Unmarshal(credsRec.Body.Bytes(), &creds)
	if len(creds) != 2 {
		t.Fatalf("expected 2 credentials (1 revoked, 1 active), got %+v", creds)
	}
	if strings.Contains(credsRec.Body.String(), rotResp.Token) {
		t.Fatalf("SECURITY VIOLATION: PG credential list leaked rotated token")
	}

	sshPut := doJSONReq(t, srv, http.MethodPut, "/api/v1/hosts/"+hostID+"/ssh-config", protocol.UpsertHostSSHConfigRequest{
		SSHHost:         "10.10.0.5",
		SSHPort:         2202,
		SSHUser:         "ops",
		PubkeyInstalled: true,
		Actor:           "ohpd-pg-test",
	}, nil)
	if sshPut.Code != http.StatusOK {
		t.Fatalf("PG PUT ssh-config failed: %d %s", sshPut.Code, sshPut.Body.String())
	}
	sshGet := doJSONReq(t, srv, http.MethodGet, "/api/v1/hosts/"+hostID+"/ssh-config", nil, nil)
	if sshGet.Code != http.StatusOK {
		t.Fatalf("PG GET ssh-config failed: %d %s", sshGet.Code, sshGet.Body.String())
	}
	var sshCfg protocol.HostSSHConfig
	_ = json.Unmarshal(sshGet.Body.Bytes(), &sshCfg)
	if sshCfg.SSHHost != "10.10.0.5" || sshCfg.SSHPort != 2202 || !sshCfg.PubkeyInstalled {
		t.Fatalf("unexpected PG ssh-config: %+v", sshCfg)
	}

	if ok, err := store.PluginExists(ctx, "kernel"); err != nil || !ok {
		t.Fatalf("expected PluginExists(kernel)=true, got %v err=%v", ok, err)
	}
	if ok, err := store.PluginExists(ctx, "claude"); err != nil || !ok {
		t.Fatalf("expected PluginExists(claude)=true, got %v err=%v", ok, err)
	}
	savedSettings, err := store.UpsertPluginSettings(ctx, PluginSettingsRecord{
		PluginID:      testPluginID,
		Config:        map[string]string{"mode": "readonly"},
		SecretsEnc:    map[string]string{"apiKey": "v1:pg-test-cipher"},
		SecretsMasked: map[string]string{"apiKey": "sk-a...1234"},
		UpdatedBy:     "ohpd-pg-test",
	}, clock)
	if err != nil || savedSettings.Config["mode"] != "readonly" || savedSettings.SecretsMasked["apiKey"] != "sk-a...1234" {
		t.Fatalf("PG UpsertPluginSettings failed: %+v err=%v", savedSettings, err)
	}
	loadedSettings, err := store.GetPluginSettings(ctx, testPluginID)
	if err != nil || loadedSettings.SecretsEnc["apiKey"] != "v1:pg-test-cipher" {
		t.Fatalf("PG GetPluginSettings mismatch: %+v err=%v", loadedSettings, err)
	}
}
