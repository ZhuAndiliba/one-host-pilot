package ohpd

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

// 插件设置的保存与清除必须与审计同事务：审计写不进去时，设置保持原样并返回错误。
func TestPluginSettingsChangesAreKeptOnlyWithAnAuditRecord(t *testing.T) {
	store := NewMemStore()
	cfg := DefaultConfig()
	cfg.SecretKeyHex = testPluginSecretKeyHex
	cfg.AdminKey = "super-admin-test-key"
	srv := NewServer(cfg, store)
	srv.SetClock(func() time.Time { return time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC) })
	if err := srv.SyncRegisteredPlugins(context.Background()); err != nil {
		t.Fatal(err)
	}
	admin := map[string]string{HeaderAdminKey: cfg.AdminKey}
	const path = "/api/v1/plugins/bt-panel/settings?hostId=audit-host"

	saved := doJSONReq(t, srv, http.MethodPut, path, map[string]any{"config": map[string]string{"mode": "before"}}, admin)
	if saved.Code != http.StatusOK {
		t.Fatalf("initial save: %d %s", saved.Code, saved.Body)
	}
	logs, err := store.ListAuditLogs(context.Background(), "audit-host", 10)
	if err != nil || len(logs) != 1 || logs[0].Action != "plugin_settings_save" {
		t.Fatalf("save audit = %+v, %v", logs, err)
	}

	store.failAuditsWith(errors.New("audit unavailable"))
	if res := doJSONReq(t, srv, http.MethodPut, path, map[string]any{"config": map[string]string{"mode": "after"}}, admin); res.Code != http.StatusInternalServerError {
		t.Fatalf("save without audit: %d %s", res.Code, res.Body)
	}
	if res := doJSONReq(t, srv, http.MethodDelete, path, nil, admin); res.Code != http.StatusInternalServerError {
		t.Fatalf("delete without audit: %d %s", res.Code, res.Body)
	}
	rec, err := store.GetPluginSetting(context.Background(), "bt-panel", "audit-host")
	if err != nil || rec.Config["mode"] != "before" {
		t.Fatalf("settings changed without an audit record: %+v, %v", rec, err)
	}

	store.failAuditsWith(nil)
	if res := doJSONReq(t, srv, http.MethodDelete, path, nil, admin); res.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", res.Code, res.Body)
	}
	if _, err := store.GetPluginSetting(context.Background(), "bt-panel", "audit-host"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete kept the setting: %v", err)
	}
	if logs, _ := store.ListAuditLogs(context.Background(), "audit-host", 10); len(logs) != 2 || logs[0].Action != "plugin_settings_delete" {
		t.Fatalf("delete audit = %+v", logs)
	}
}
