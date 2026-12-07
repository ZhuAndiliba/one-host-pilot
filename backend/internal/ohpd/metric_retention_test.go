package ohpd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

func TestLoadConfigFromEnv_MetricRetentionDays(t *testing.T) {
	t.Setenv("OHP_METRIC_RETENTION_DAYS", "")
	cfg, err := LoadConfigFromEnv()
	if err != nil {
		t.Fatalf("default LoadConfigFromEnv failed: %v", err)
	}
	if cfg.MetricRetentionDays != DefaultMetricRetentionDays {
		t.Fatalf("default MetricRetentionDays = %d, want %d", cfg.MetricRetentionDays, DefaultMetricRetentionDays)
	}

	t.Setenv("OHP_METRIC_RETENTION_DAYS", "0")
	cfg, err = LoadConfigFromEnv()
	if err != nil {
		t.Fatalf("OHP_METRIC_RETENTION_DAYS=0 should be valid, got: %v", err)
	}
	if cfg.MetricRetentionDays != 0 {
		t.Fatalf("MetricRetentionDays = %d, want 0", cfg.MetricRetentionDays)
	}

	t.Setenv("OHP_METRIC_RETENTION_DAYS", "7")
	cfg, err = LoadConfigFromEnv()
	if err != nil {
		t.Fatalf("OHP_METRIC_RETENTION_DAYS=7 failed: %v", err)
	}
	if cfg.MetricRetentionDays != 7 {
		t.Fatalf("MetricRetentionDays = %d, want 7", cfg.MetricRetentionDays)
	}

	t.Setenv("OHP_METRIC_RETENTION_DAYS", "-5")
	if _, err := LoadConfigFromEnv(); err == nil {
		t.Fatalf("expected error for negative OHP_METRIC_RETENTION_DAYS")
	}
}

func TestPruneMetricsNow_DeletesExpiredAndPreservesLatestPerHost(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	store := NewMemStore()

	// Host 1: active host with 3 expired snapshots (>30d) + 2 recent snapshots (<30d)
	regActive := registerAndReportHost(t, store, now.Add(-45*24*time.Hour), "host-active", "active-01", "0.3.0", nil)
	ingestAt := func(hostID, credID string, ts time.Time, seq int64) {
		t.Helper()
		_, err := store.IngestProbeReport(context.Background(), IngestReportParams{
			HostID:       hostID,
			CredentialID: credID,
			Report: protocol.ProbeReport{
				HostID:        hostID,
				CredentialID:  credID,
				ProbeVersion:  "0.3.0",
				Seq:           seq,
				CollectedAt:   ts,
				PayloadDigest: "sha256:seq",
			},
			Digest:          "sha256:seq",
			ReceivedAt:      ts,
			StaleThreshold:  DefaultStaleThreshold,
			NextIntervalSec: 15,
		})
		if err != nil {
			t.Fatalf("IngestProbeReport(%s, seq=%d): %v", hostID, seq, err)
		}
	}
	ingestAt("host-active", regActive.CredentialID, now.Add(-40*24*time.Hour), 2)
	ingestAt("host-active", regActive.CredentialID, now.Add(-31*24*time.Hour), 3)
	ingestAt("host-active", regActive.CredentialID, now.Add(-5*24*time.Hour), 4)
	ingestAt("host-active", regActive.CredentialID, now.Add(-1*time.Hour), 5)

	// Host 2: long-disconnected host whose ALL 3 snapshots are older than 30 days.
	// Pruning MUST preserve its latest frozen snapshot!
	regOffline := registerAndReportHost(t, store, now.Add(-60*24*time.Hour), "host-offline", "offline-01", "0.3.0", nil)
	ingestAt("host-offline", regOffline.CredentialID, now.Add(-50*24*time.Hour), 2)
	ingestAt("host-offline", regOffline.CredentialID, now.Add(-35*24*time.Hour), 3)

	cfg := DefaultConfig()
	cfg.MetricRetentionDays = 30
	srv := NewServer(cfg, store)
	srv.SetClock(func() time.Time { return now })

	deleted, err := srv.PruneMetricsNow(context.Background())
	if err != nil {
		t.Fatalf("PruneMetricsNow failed: %v", err)
	}
	// Expect 3 expired from host-active + 2 older expired from host-offline = 5 deleted.
	if deleted != 5 {
		t.Fatalf("deleted = %d, want 5", deleted)
	}
	if got := len(store.snapshots["host-active"]); got != 2 {
		t.Fatalf("host-active remaining snapshots = %d, want 2", got)
	}
	if got := len(store.snapshots["host-offline"]); got != 1 {
		t.Fatalf("host-offline remaining snapshots = %d, want 1 (latest frozen snapshot preserved)", got)
	}
	if !store.snapshots["host-offline"][0].ReceivedAt.Equal(now.Add(-35 * 24 * time.Hour)) {
		t.Fatalf("host-offline preserved snapshot = %s, want latest (-35d)", store.snapshots["host-offline"][0].ReceivedAt)
	}

	// RetentionDays = 0 must disable pruning completely.
	cfgDisabled := DefaultConfig()
	cfgDisabled.MetricRetentionDays = 0
	srvDisabled := NewServer(cfgDisabled, store)
	srvDisabled.SetClock(func() time.Time { return now.Add(365 * 24 * time.Hour) })
	deletedDisabled, err := srvDisabled.PruneMetricsNow(context.Background())
	if err != nil || deletedDisabled != 0 {
		t.Fatalf("disabled retention deleted=%d err=%v, want 0 nil", deletedDisabled, err)
	}
}

func TestMetricRetentionEndpoints_UpdatePruneAndProbePortIsolation(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	store := NewMemStore()

	reg := registerAndReportHost(t, store, now.Add(-20*24*time.Hour), "host-1", "node-01", "0.3.0", nil)
	_, err := store.IngestProbeReport(context.Background(), IngestReportParams{
		HostID:       "host-1",
		CredentialID: reg.CredentialID,
		Report: protocol.ProbeReport{
			HostID:        "host-1",
			CredentialID:  reg.CredentialID,
			ProbeVersion:  "0.3.0",
			Seq:           2,
			CollectedAt:   now.Add(-2 * time.Hour),
			PayloadDigest: "sha256:fresh",
		},
		Digest:          "sha256:fresh",
		ReceivedAt:      now.Add(-2 * time.Hour),
		StaleThreshold:  DefaultStaleThreshold,
		NextIntervalSec: 15,
	})
	if err != nil {
		t.Fatalf("IngestProbeReport: %v", err)
	}

	cfg := DefaultConfig()
	cfg.MetricRetentionDays = 30
	srv := NewServer(cfg, store)
	srv.SetClock(func() time.Time { return now })

	// 1. GET /api/v1/kernel/info returns env default (30) and storage stats (2 rows).
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/kernel/info", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/kernel/info = %d %s", rec.Code, rec.Body.String())
	}
	var info protocol.KernelInfoResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("unmarshal kernel info: %v", err)
	}
	if info.MetricRetentionDays != 30 || info.MetricRetentionSource != "env" || info.MetricSnapshotRows != 2 {
		t.Fatalf("unexpected initial kernel info: %+v", info)
	}

	// 2. PUT /api/v1/system/metrics/retention updates override to 7 days.
	putBody, _ := json.Marshal(protocol.UpdateMetricRetentionRequest{RetentionDays: 7, Actor: "admin"})
	putRec := httptest.NewRecorder()
	srv.ServeHTTP(putRec, httptest.NewRequest(http.MethodPut, "/api/v1/system/metrics/retention", bytes.NewReader(putBody)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT retention = %d %s", putRec.Code, putRec.Body.String())
	}
	var putResp protocol.UpdateMetricRetentionResponse
	_ = json.Unmarshal(putRec.Body.Bytes(), &putResp)
	if !putResp.OK || putResp.MetricRetentionDays != 7 || putResp.MetricRetentionSource != "db" {
		t.Fatalf("unexpected put response: %+v", putResp)
	}

	// 3. POST /api/v1/system/metrics/prune without confirmation must be rejected (400).
	noConfirmBody, _ := json.Marshal(protocol.PruneMetricSnapshotsRequest{ViaConfirmation: false})
	noConfirmRec := httptest.NewRecorder()
	srv.ServeHTTP(noConfirmRec, httptest.NewRequest(http.MethodPost, "/api/v1/system/metrics/prune", bytes.NewReader(noConfirmBody)))
	if noConfirmRec.Code != http.StatusBadRequest {
		t.Fatalf("prune without confirmation = %d, want 400", noConfirmRec.Code)
	}

	// 4. POST /api/v1/system/metrics/prune with confirmation deletes the 20d-old snapshot and keeps the 2h-old one.
	confirmBody, _ := json.Marshal(protocol.PruneMetricSnapshotsRequest{ViaConfirmation: true, Actor: "admin"})
	pruneRec := httptest.NewRecorder()
	srv.ServeHTTP(pruneRec, httptest.NewRequest(http.MethodPost, "/api/v1/system/metrics/prune", bytes.NewReader(confirmBody)))
	if pruneRec.Code != http.StatusOK {
		t.Fatalf("prune with confirmation = %d %s", pruneRec.Code, pruneRec.Body.String())
	}
	var pruneResp protocol.PruneMetricSnapshotsResponse
	_ = json.Unmarshal(pruneRec.Body.Bytes(), &pruneResp)
	if !pruneResp.OK || pruneResp.DeletedRows != 1 || pruneResp.MetricSnapshotRows != 1 || pruneResp.RetentionDays != 7 {
		t.Fatalf("unexpected prune response: %+v", pruneResp)
	}

	// 5. Security boundary: :19114 ProbeOnlyHandler MUST return 404 for both endpoints.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPut, "/api/v1/system/metrics/retention"},
		{http.MethodPost, "/api/v1/system/metrics/prune"},
	} {
		pRec := httptest.NewRecorder()
		srv.ProbeOnlyHandler().ServeHTTP(pRec, httptest.NewRequest(tc.method, tc.path, nil))
		if pRec.Code != http.StatusNotFound {
			t.Fatalf("SECURITY VIOLATION: ProbeOnlyHandler allowed %s %s (got %d, want 404)", tc.method, tc.path, pRec.Code)
		}
	}
}
