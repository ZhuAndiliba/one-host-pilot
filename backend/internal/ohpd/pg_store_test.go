package ohpd

import (
	"context"
	"encoding/json"
	"errors"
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
	testDomainName := "test-pg-" + strings.ToLower(NewID("d")) + ".example.com"
	testTCDomainName := "test-pg-tc-" + strings.ToLower(NewID("d")) + ".cn"
	testDPDomainName := "test-pg-dp-" + strings.ToLower(NewID("d")) + ".cn"
	testAccountID := "test-pg-acc-" + NewID("a")
	testTCAccountID := "test-pg-tc-" + NewID("a")
	testDPAccountID := "test-pg-dp-" + NewID("a")
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		if _, err := pool.Exec(cleanCtx, `DELETE FROM hosts WHERE id = $1`, hostID); err != nil {
			t.Errorf("cleanup test host %s: %v", hostID, err)
		}
		if _, err := pool.Exec(cleanCtx, `DELETE FROM registered_domains WHERE domain IN ($1, $2, $3)`, testDomainName, testTCDomainName, testDPDomainName); err != nil {
			t.Errorf("cleanup test domains: %v", err)
		}
		if _, err := pool.Exec(cleanCtx, `DELETE FROM dns_provider_accounts WHERE id IN ($1, $2, $3)`, testAccountID, testTCAccountID, testDPAccountID); err != nil {
			t.Errorf("cleanup test dns_provider_accounts %s/%s/%s: %v", testAccountID, testTCAccountID, testDPAccountID, err)
		}
		if _, err := pool.Exec(cleanCtx, `DELETE FROM plugin_settings WHERE plugin_id = $1`, testPluginID); err != nil {
			t.Errorf("cleanup test plugin_settings %s: %v", testPluginID, err)
		}
		if _, err := pool.Exec(cleanCtx, `DELETE FROM plugin_configs WHERE id = $1`, testPluginID); err != nil {
			t.Errorf("cleanup test plugin_configs %s: %v", testPluginID, err)
		}
		if _, err := pool.Exec(cleanCtx, `DELETE FROM audit_logs WHERE host_id = $1 OR actor = 'ohpd-pg-test'`, hostID); err != nil {
			t.Errorf("cleanup test audit logs for %s: %v", hostID, err)
		}
	})

	store := NewPGStore(pool)
	// 受理或确认不等于业务成功；实际数据库必须允许这些独立的审计结果。
	for _, phase := range []protocol.AuditResult{protocol.AuditResultConfirmed, protocol.AuditResultAccepted, protocol.AuditResultUnconfirmed} {
		entry, err := store.AppendAuditLog(ctx, AuditLogInput{
			CreatedAt: time.Now().UTC(), Actor: "ohpd-pg-test", HostID: hostID,
			TargetType: "host", TargetLabel: "fixture", Action: "fixture_operation_phase", Result: phase,
		})
		if err != nil || entry.Result != phase {
			t.Fatalf("persist audit phase %s: %+v %v", phase, entry, err)
		}
	}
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

	// 5. Verify 11 seeded plugins exist (including bt-panel and web-ssh) and PG bt_bindings CRUD works.
	pRec := doJSONReq(t, srv, http.MethodGet, "/api/v1/plugins", nil, nil)
	var plugins []protocol.PluginConfig
	_ = json.Unmarshal(pRec.Body.Bytes(), &plugins)
	if len(plugins) != 11 {
		t.Fatalf("expected 11 seeded plugins in PG, got %d", len(plugins))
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

	// Phase 14: EnsurePluginConfig (ON CONFLICT DO NOTHING) + multi-scope plugin_settings CRUD.
	if err := store.EnsurePluginConfig(ctx, PluginManifest{
		ID:             testPluginID,
		Name:           "PG Test Auto Plugin",
		Category:       "integration",
		CategoryLabel:  "第三方桥接",
		DefaultEnabled: false,
		SortOrder:      99,
	}, clock); err != nil {
		t.Fatalf("PG EnsurePluginConfig (1st) failed: %v", err)
	}
	if _, err := store.SetPluginEnabled(ctx, testPluginID, true, "ohpd-pg-test", clock); err != nil {
		t.Fatalf("PG SetPluginEnabled(%s=true) failed: %v", testPluginID, err)
	}
	if err := store.EnsurePluginConfig(ctx, PluginManifest{
		ID:             testPluginID,
		Name:           "PG Test Auto Plugin",
		Category:       "integration",
		CategoryLabel:  "第三方桥接",
		DefaultEnabled: false,
		SortOrder:      99,
	}, clock); err != nil {
		t.Fatalf("PG EnsurePluginConfig (2nd) failed: %v", err)
	}
	if stillEn, err := store.IsPluginEnabled(ctx, testPluginID); err != nil || !stillEn {
		t.Fatalf("PG EnsurePluginConfig must preserve user enabled=true, got %v err=%v", stillEn, err)
	}

	// 设置与审计同事务：审计被数据库拒绝时，保存和清除都必须回滚。
	rejected := AuditLogInput{CreatedAt: clock, Actor: "ohpd-pg-test", HostID: hostID, TargetType: "plugin", TargetLabel: testPluginID, Action: "plugin_settings_save", Result: "not-a-result"}
	if _, err := store.UpsertPluginSettingAudited(ctx, PluginSettingsRecord{PluginID: testPluginID, ScopeHostID: hostID, Config: map[string]string{"mode": "audited"}}, clock, rejected); err == nil {
		t.Fatal("PG UpsertPluginSettingAudited accepted a rejected audit")
	}
	if _, err := store.GetPluginSetting(ctx, testPluginID, hostID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("PG setting survived a rejected audit: %v", err)
	}
	accepted := rejected
	accepted.Result = protocol.AuditResultSuccess
	if _, err := store.UpsertPluginSettingAudited(ctx, PluginSettingsRecord{PluginID: testPluginID, ScopeHostID: hostID, Config: map[string]string{"mode": "audited"}}, clock, accepted); err != nil {
		t.Fatalf("PG UpsertPluginSettingAudited: %v", err)
	}
	if err := store.DeletePluginSettingAudited(ctx, testPluginID, hostID, rejected); err == nil {
		t.Fatal("PG DeletePluginSettingAudited accepted a rejected audit")
	}
	if kept, err := store.GetPluginSetting(ctx, testPluginID, hostID); err != nil || kept.Config["mode"] != "audited" {
		t.Fatalf("PG delete was kept without an audit: %+v %v", kept, err)
	}
	accepted.Action = "plugin_settings_delete"
	if err := store.DeletePluginSettingAudited(ctx, testPluginID, hostID, accepted); err != nil {
		t.Fatalf("PG DeletePluginSettingAudited: %v", err)
	}

	if _, err := store.UpsertPluginSetting(ctx, PluginSettingsRecord{
		PluginID:        testPluginID,
		ScopeHostID:     hostID,
		EncryptedConfig: "v1:pg-scoped-cipher",
		UpdatedBy:       "ohpd-pg-test",
	}, clock); err != nil {
		t.Fatalf("PG UpsertPluginSetting(host) failed: %v", err)
	}
	scopedLoaded, err := store.GetPluginSetting(ctx, testPluginID, hostID)
	if err != nil || scopedLoaded.ScopeHostID != hostID || scopedLoaded.EncryptedConfig != "v1:pg-scoped-cipher" {
		t.Fatalf("PG GetPluginSetting(host) mismatch: %+v err=%v", scopedLoaded, err)
	}
	listedSettings, err := store.ListPluginSettings(ctx, testPluginID)
	if err != nil || len(listedSettings) != 2 {
		t.Fatalf("PG ListPluginSettings expected 2 scopes, got %d err=%v", len(listedSettings), err)
	}
	if err := store.DeletePluginSetting(ctx, testPluginID, hostID); err != nil {
		t.Fatalf("PG DeletePluginSetting(host) failed: %v", err)
	}
	if _, err := store.GetPluginSetting(ctx, testPluginID, hostID); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound after PG DeletePluginSetting(host), got %v", err)
	}

	// 7. P2 Stage 2 + Multi-Account DNS Providers: account CRUD (including note), domain ownership, rename propagation, and detach-on-delete in real PostgreSQL.
	savedAcc, err := store.UpsertDNSProviderAccount(ctx, DNSProviderAccountRecord{
		ID:            testAccountID,
		Provider:      "cloudflare",
		Name:          "PG Test CF Account",
		Note:          "pg-test@example.com 初始备注",
		Enabled:       true,
		SecretsEnc:    map[string]string{"cloudflareApiToken": "v1:pg-test-cf"},
		SecretsMasked: map[string]string{"cloudflareApiToken": "cf_t...1234"},
	}, clock)
	if err != nil || savedAcc.ID != testAccountID || savedAcc.Name != "PG Test CF Account" || savedAcc.Note != "pg-test@example.com 初始备注" {
		t.Fatalf("PG UpsertDNSProviderAccount failed: %+v err=%v", savedAcc, err)
	}
	if err := store.UpdateDNSProviderAccountTestResult(ctx, testAccountID, clock, true, "1 zone"); err != nil {
		t.Fatalf("PG UpdateDNSProviderAccountTestResult failed: %v", err)
	}

	autoRenew := true
	dnssec := true
	expAt := clock.Add(180 * 24 * time.Hour)
	syncedDom, err := store.UpsertSyncedDomain(ctx, SyncedDomainUpsert{
		Domain:              testDomainName,
		Provider:            "cloudflare",
		ProviderAccountID:   testAccountID,
		ProviderAccountName: "PG Test CF Account",
		ProviderZoneID:      "pg-zone-1",
		Registrar:           "Cloudflare Registrar",
		AutoRenew:           &autoRenew,
		ExpiresAt:           &expAt,
		Nameservers:         []string{"ns1.example.com"},
		DNSSEC:              &dnssec,
		Status:              "active",
		SyncedAt:            clock,
	}, clock)
	if err != nil || syncedDom.Provider != "cloudflare" || syncedDom.ProviderZoneID != "pg-zone-1" || syncedDom.ProviderAccountID != testAccountID {
		t.Fatalf("PG UpsertSyncedDomain failed: %+v err=%v", syncedDom, err)
	}
	proxied := true
	if _, err := store.ReplaceDomainDNSRecords(ctx, syncedDom.ID, "cloudflare", []protocol.DNSRecord{
		{
			RegisteredDomainID: syncedDom.ID,
			Provider:           "cloudflare",
			ProviderRecordID:   "pg-rec-1",
			FQDN:               "app." + testDomainName,
			RR:                 "app",
			Type:               "A",
			Content:            "203.0.113.10",
			TTL:                1,
			Proxied:            &proxied,
			Status:             "active",
		},
	}, clock); err != nil {
		t.Fatalf("PG ReplaceDomainDNSRecords failed: %v", err)
	}
	recs, err := store.ListDomainDNSRecords(ctx, syncedDom.ID)
	if err != nil || len(recs) != 1 || recs[0].FQDN != "app."+testDomainName {
		t.Fatalf("PG ListDomainDNSRecords mismatch: %+v err=%v", recs, err)
	}
	reloadedDom, err := store.GetRegisteredDomain(ctx, syncedDom.ID, clock)
	if err != nil || reloadedDom.RecordCount != 1 || reloadedDom.ProviderAccountName != "PG Test CF Account" {
		t.Fatalf("PG GetRegisteredDomain expected recordCount=1 & accountName, got %+v err=%v", reloadedDom, err)
	}

	// Verify ListDNSProviderAccounts counts bound domains & preserves note, then rename + update/clear note.
	listedAccs, domCounts, err := store.ListDNSProviderAccounts(ctx)
	if err != nil || domCounts[testAccountID] != 1 {
		t.Fatalf("PG ListDNSProviderAccounts expected domainCount=1 for %s, got %v err=%v", testAccountID, domCounts[testAccountID], err)
	}
	foundTestAccNote := ""
	for _, a := range listedAccs {
		if a.ID == testAccountID {
			foundTestAccNote = a.Note
		}
	}
	if foundTestAccNote != "pg-test@example.com 初始备注" {
		t.Fatalf("PG ListDNSProviderAccounts note mismatch: got %q", foundTestAccNote)
	}
	updatedAcc, err := store.UpsertDNSProviderAccount(ctx, DNSProviderAccountRecord{
		ID:            testAccountID,
		Provider:      "cloudflare",
		Name:          "PG Test CF Renamed",
		Note:          "已更新备注",
		Enabled:       true,
		SecretsEnc:    map[string]string{"cloudflareApiToken": "v1:pg-test-cf"},
		SecretsMasked: map[string]string{"cloudflareApiToken": "cf_t...1234"},
	}, clock)
	if err != nil || updatedAcc.Note != "已更新备注" {
		t.Fatalf("PG rename+note UpsertDNSProviderAccount failed: %+v err=%v", updatedAcc, err)
	}
	clearedAcc, err := store.UpsertDNSProviderAccount(ctx, DNSProviderAccountRecord{
		ID:            testAccountID,
		Provider:      "cloudflare",
		Name:          "PG Test CF Renamed",
		Note:          "",
		Enabled:       true,
		SecretsEnc:    map[string]string{"cloudflareApiToken": "v1:pg-test-cf"},
		SecretsMasked: map[string]string{"cloudflareApiToken": "cf_t...1234"},
	}, clock)
	if err != nil || clearedAcc.Note != "" {
		t.Fatalf("PG clear note UpsertDNSProviderAccount failed: %+v err=%v", clearedAcc, err)
	}
	renamedDom, err := store.GetRegisteredDomain(ctx, syncedDom.ID, clock)
	if err != nil || renamedDom.ProviderAccountName != "PG Test CF Renamed" {
		t.Fatalf("PG rename propagation mismatch: %+v err=%v", renamedDom, err)
	}

	// DeleteDNSProviderAccount detaches domain and purges its records without deleting registered_domains!
	if err := store.DeleteDNSProviderAccount(ctx, testAccountID, clock); err != nil {
		t.Fatalf("PG DeleteDNSProviderAccount failed: %v", err)
	}
	detachedDom, err := store.GetRegisteredDomain(ctx, syncedDom.ID, clock)
	if err != nil || detachedDom.Provider != "" || detachedDom.ProviderAccountID != "" || detachedDom.RecordCount != 0 {
		t.Fatalf("PG detached domain mismatch: %+v err=%v", detachedDom, err)
	}

	// Verify TencentCloud API 3.0 & legacy DNSPod Token accounts + synced domains + records
	// persist cleanly in PostgreSQL (migration 022), paused status normalizes to 'active',
	// and DNS-only registrar labels never clobber real registrars.
	for _, tc := range []struct {
		id        string
		provider  string
		name      string
		domain    string
		registrar string
		status    string
		enc       map[string]string
		masked    map[string]string
	}{
		{
			id:        testTCAccountID,
			provider:  "tencentcloud",
			name:      "PG Test TencentCloud",
			domain:    testTCDomainName,
			registrar: "腾讯云 DNS",
			status:    "paused", // must clamp safely to 'active' against PG CHECK constraint
			enc:       map[string]string{"tencentCloudSecretId": "v1:pg-tc-id", "tencentCloudSecretKey": "v1:pg-tc-key"},
			masked:    map[string]string{"tencentCloudSecretId": "AKID...1234", "tencentCloudSecretKey": "tcSk...5678"},
		},
		{
			id:        testDPAccountID,
			provider:  "dnspod",
			name:      "PG Test DNSPod",
			domain:    testDPDomainName,
			registrar: "DNSPod",
			status:    "active",
			enc:       map[string]string{"dnspodTokenId": "v1:pg-dp-id", "dnspodToken": "v1:pg-dp-tok"},
			masked:    map[string]string{"dnspodTokenId": "12...56", "dnspodToken": "dpTk...9999"},
		},
	} {
		saved, err := store.UpsertDNSProviderAccount(ctx, DNSProviderAccountRecord{
			ID:            tc.id,
			Provider:      tc.provider,
			Name:          tc.name,
			Enabled:       true,
			SecretsEnc:    tc.enc,
			SecretsMasked: tc.masked,
		}, clock)
		if err != nil || saved.Provider != tc.provider || saved.Name != tc.name {
			t.Fatalf("PG UpsertDNSProviderAccount(%s) failed: %+v err=%v", tc.provider, saved, err)
		}

		// Seed real registrar first, then sync with DNS-only registrar to verify preservation.
		if _, err := store.UpsertSyncedDomain(ctx, SyncedDomainUpsert{
			Domain:    tc.domain,
			Registrar: "阿里云（万网）",
			Status:    "active",
			SyncedAt:  clock,
		}, clock); err != nil {
			t.Fatalf("PG seed real registrar for %s failed: %v", tc.domain, err)
		}
		dom, err := store.UpsertSyncedDomain(ctx, SyncedDomainUpsert{
			Domain:              tc.domain,
			Provider:            tc.provider,
			ProviderAccountID:   tc.id,
			ProviderAccountName: tc.name,
			ProviderZoneID:      "pg-zone-" + tc.provider,
			Registrar:           tc.registrar,
			Nameservers:         []string{"f1g1ns1.dnspod.net", "f1g1ns2.dnspod.net"},
			Status:              tc.status,
			SyncedAt:            clock,
		}, clock)
		if err != nil {
			t.Fatalf("PG UpsertSyncedDomain(%s) failed: %v", tc.provider, err)
		}
		if dom.Provider != tc.provider || dom.Status != "active" || dom.Registrar != "阿里云（万网）" || dom.ExpiresAt != "" {
			t.Fatalf("PG synced domain mismatch for %s: %+v", tc.provider, dom)
		}
		if _, err := store.ReplaceDomainDNSRecords(ctx, dom.ID, tc.provider, []protocol.DNSRecord{
			{
				RegisteredDomainID: dom.ID,
				Provider:           tc.provider,
				ProviderRecordID:   "pg-txt-1",
				FQDN:               "_acme-challenge." + tc.domain,
				RR:                 "_acme-challenge",
				Type:               "TXT",
				Content:            "pg-acme-token",
				TTL:                600,
				Line:               "默认",
				Status:             "active",
			},
		}, clock); err != nil {
			t.Fatalf("PG ReplaceDomainDNSRecords(%s) failed: %v", tc.provider, err)
		}
		if err := store.DeleteDNSProviderAccount(ctx, tc.id, clock); err != nil {
			t.Fatalf("PG DeleteDNSProviderAccount(%s) failed: %v", tc.provider, err)
		}
		detached, err := store.GetRegisteredDomain(ctx, dom.ID, clock)
		if err != nil || detached.Provider != "" || detached.RecordCount != 0 {
			t.Fatalf("PG detached %s domain mismatch: %+v err=%v", tc.provider, detached, err)
		}
	}
}

func TestPGStore_NginxSiteSSLPathsHTTPPersistence(t *testing.T) {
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
	t.Cleanup(pool.Close)

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate db: %v", err)
	}

	hostID := "test-pg-nginx-ssl-" + NewID("h")
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		if _, err := pool.Exec(cleanCtx, `DELETE FROM hosts WHERE id = $1`, hostID); err != nil {
			t.Errorf("cleanup test host %s: %v", hostID, err)
		}
		if _, err := pool.Exec(cleanCtx, `DELETE FROM audit_logs WHERE host_id = $1`, hostID); err != nil {
			t.Errorf("cleanup test audit logs for %s: %v", hostID, err)
		}
	})

	store := NewPGStore(pool)
	cfg := DefaultConfig()
	cfg.StaleThreshold = 120 * time.Second
	cfg.DisconnectThreshold = 180 * time.Second
	srv := NewServer(cfg, store)

	assertNginxSiteSSLPathsHTTPPersistence(t, srv, hostID)
}
