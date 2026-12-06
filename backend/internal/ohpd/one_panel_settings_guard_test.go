package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"one-host-pilot/backend/internal/protocol"
)

func TestOnePanelSettingsDistinguishNamedHostFromOmittedScope(t *testing.T) {
	srv, _ := newOnePanelTestRequest(t)
	reg := protocol.RegisterHostRequest{ID: "global", Name: "fixture global host"}
	if res := onePanelAdminRequest(t, srv, http.MethodPost, "/api/v1/hosts/register", reg); res.Code != http.StatusCreated {
		t.Fatalf("register fixture host: %d %s", res.Code, res.Body)
	}
	settings := "/api/v1/plugins/one-panel/settings"
	cfg := protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{"panelUrl": "https://example.test", "apiVersion": "v1"}, Secrets: map[string]string{"apiKey": "test-fixture-secret"},
	}
	if res := onePanelAdminRequest(t, srv, http.MethodPut, settings+"?hostId=global", cfg); res.Code != http.StatusOK {
		t.Fatalf("explicit host: %d %s", res.Code, res.Body)
	}
	for _, suffix := range []string{"", "?hostId=", "?hostId=global&hostId="} {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			res := onePanelAdminRequest(t, srv, method, settings+suffix, cfg)
			if res.Code != http.StatusBadRequest {
				t.Fatalf("ambiguous scope %s %q: %d %s", method, suffix, res.Code, res.Body)
			}
		}
	}
	rec, err := srv.store.GetPluginSetting(context.Background(), onePanelPluginID, "global")
	if err != nil || rec.Config["panelUrl"] != cfg.Config["panelUrl"] || rec.SecretsEnc["apiKey"] == "" {
		t.Fatal("omitted scope changed the named host binding")
	}
}

func TestOnePanelRejectsAndHidesAddressesWithCredentials(t *testing.T) {
	srv, request := newOnePanelTestRequest(t)
	const embedded = "fixture-url-password"
	const badAddress = "https://user:" + embedded + "@example.test"
	bad := protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{"panelUrl": badAddress, "apiVersion": "v1"}, Secrets: map[string]string{"apiKey": "test-fixture-secret"},
	}
	if res := request(http.MethodPut, onePanelTestConfig, bad, http.StatusBadRequest); strings.Contains(res.Body.String(), embedded) {
		t.Fatal("invalid address was echoed during first bind")
	}
	good := protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{"panelUrl": "https://example.test", "apiVersion": "v1"}, Secrets: map[string]string{"apiKey": "old-fixture-secret"},
	}
	request(http.MethodPut, onePanelTestConfig, good, http.StatusOK)
	if res := request(http.MethodPut, onePanelTestConfig, bad, http.StatusBadRequest); strings.Contains(res.Body.String(), embedded) {
		t.Fatal("invalid address was echoed alongside key rotation")
	}
	ctx := context.Background()
	rec, err := srv.store.GetPluginSetting(ctx, onePanelPluginID, "panel-host")
	if err != nil || rec.Config["panelUrl"] != good.Config["panelUrl"] {
		t.Fatal("invalid address was persisted")
	}
	// 模拟旧版本留下的配置，不向该地址发请求。
	rec.Config["panelUrl"] = badAddress
	if _, err := srv.store.UpsertPluginSetting(ctx, *rec, srv.now()); err != nil {
		t.Fatal(err)
	}
	if res := request(http.MethodGet, onePanelTestConfig, nil, http.StatusOK); strings.Contains(res.Body.String(), embedded) {
		t.Fatal("stored, invalid legacy address appeared in the DTO")
	}
}

func TestOnePanelSettingsAcceptOnlyConnectionFields(t *testing.T) {
	srv, request := newOnePanelTestRequest(t)
	const misplaced = "fixture-misplaced-key"
	for name, body := range map[string]protocol.UpdatePluginSettingsRequest{
		"key in plain config": {Config: map[string]string{"panelUrl": "https://example.test", "apiVersion": "v1", "apiKey": misplaced}},
		"extra secret":        {Config: map[string]string{"panelUrl": "https://example.test", "apiVersion": "v1"}, Secrets: map[string]string{"apiKey": "fixture-key", "token": misplaced}},
		"encrypted settings":  {Config: map[string]string{"panelUrl": "https://example.test", "apiVersion": "v1"}, Settings: map[string]any{"apiKey": misplaced}},
		"invalid key id":      {Config: map[string]string{"panelUrl": "https://example.test", "apiVersion": "v2", "keyId": "has space"}},
	} {
		t.Run(name, func(t *testing.T) {
			if res := request(http.MethodPut, onePanelTestConfig, body, http.StatusBadRequest); strings.Contains(res.Body.String(), misplaced) {
				t.Fatal("rejected value was echoed")
			}
		})
	}
	if _, err := srv.store.GetPluginSetting(context.Background(), onePanelPluginID, "panel-host"); err == nil {
		t.Fatal("rejected settings were persisted")
	}

	// 旧版本可能把凭据存在明文配置或额外字段里；回显只保留连接字段。
	request(http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{"panelUrl": "https://example.test", "apiVersion": "v1"}, Secrets: map[string]string{"apiKey": "fixture-key"},
	}, http.StatusOK)
	rec, err := srv.store.GetPluginSetting(context.Background(), onePanelPluginID, "panel-host")
	if err != nil {
		t.Fatal(err)
	}
	rec.Config["apiKey"] = misplaced
	rec.SecretsMasked["token"] = misplaced
	if _, err := srv.store.UpsertPluginSetting(context.Background(), *rec, srv.now()); err != nil {
		t.Fatal(err)
	}
	res := request(http.MethodGet, onePanelTestConfig, nil, http.StatusOK)
	var dto protocol.PluginSettingsDTO
	if err := json.Unmarshal(res.Body.Bytes(), &dto); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Body.String(), misplaced) || dto.Config["panelUrl"] != "https://example.test" || dto.SecretsMasked["apiKey"] == "" {
		t.Fatalf("unexpected settings DTO: %s", res.Body)
	}
}

func TestPluginSettingsChangesRequireAnAuditRecord(t *testing.T) {
	srv, request := newOnePanelTestRequest(t)
	store := srv.store.(*MemStore)
	good := protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{"panelUrl": "https://example.test", "apiVersion": "v1"}, Secrets: map[string]string{"apiKey": "fixture-key"},
	}
	request(http.MethodPut, onePanelTestConfig, good, http.StatusOK)
	before, err := store.GetPluginSetting(context.Background(), onePanelPluginID, "panel-host")
	if err != nil {
		t.Fatal(err)
	}
	store.failAuditsWith(errors.New("audit unavailable"))
	changed := good
	changed.Config = map[string]string{"panelUrl": "https://other.example.test", "apiVersion": "v1"}
	changed.Secrets = map[string]string{"apiKey": "fixture-other-key"}
	request(http.MethodPut, onePanelTestConfig, changed, http.StatusInternalServerError)
	request(http.MethodDelete, onePanelTestConfig, nil, http.StatusInternalServerError)
	after, err := store.GetPluginSetting(context.Background(), onePanelPluginID, "panel-host")
	if err != nil || after.Config["panelUrl"] != before.Config["panelUrl"] || after.SecretsEnc["apiKey"] != before.SecretsEnc["apiKey"] {
		t.Fatal("settings changed without an audit record")
	}
}

func TestOnePanelLegacyFieldsDoNotBlockSaving(t *testing.T) {
	srv, request := newOnePanelTestRequest(t)
	const leftover = "fixture-legacy-value"
	good := protocol.UpdatePluginSettingsRequest{
		Config: map[string]string{"panelUrl": "https://example.test", "apiVersion": "v1"}, Secrets: map[string]string{"apiKey": "fixture-key"},
	}
	request(http.MethodPut, onePanelTestConfig, good, http.StatusOK)
	ctx := context.Background()
	rec, err := srv.store.GetPluginSetting(ctx, onePanelPluginID, "panel-host")
	if err != nil {
		t.Fatal(err)
	}
	apiKey := rec.SecretsEnc["apiKey"]
	// 模拟旧版本留下、当前界面既看不到也清不掉的字段，包括无法解密的加密设置。
	rec.Config["apiKey"] = leftover
	rec.SecretsEnc["token"] = leftover
	rec.SecretsMasked["token"] = leftover
	rec.EncryptedConfig = "unreadable-" + leftover
	if _, err := srv.store.UpsertPluginSetting(ctx, *rec, srv.now()); err != nil {
		t.Fatal(err)
	}
	if res := request(http.MethodGet, onePanelTestConfig, nil, http.StatusOK); strings.Contains(res.Body.String(), leftover) {
		t.Fatalf("legacy value appeared in the DTO: %s", res.Body)
	}

	// 界面只会提交连接字段；这次保存应成功，并清掉旧字段，密钥不变。
	resave := protocol.UpdatePluginSettingsRequest{Config: good.Config}
	if res := request(http.MethodPut, onePanelTestConfig, resave, http.StatusOK); strings.Contains(res.Body.String(), leftover) {
		t.Fatalf("legacy value appeared in the save response: %s", res.Body)
	}
	saved, err := srv.store.GetPluginSetting(ctx, onePanelPluginID, "panel-host")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := saved.Config["apiKey"]; ok || len(saved.SecretsEnc) != 1 || saved.SecretsEnc["apiKey"] != apiKey || len(saved.SecretsMasked) != 1 || saved.EncryptedConfig != "" {
		t.Fatalf("legacy fields survived the save: %+v", saved)
	}
	logs, err := srv.store.ListAuditLogs(ctx, "panel-host", 10)
	if err != nil || len(logs) == 0 {
		t.Fatalf("audit logs = %v, %v", logs, err)
	}
	detail := logs[0].Detail
	for _, key := range []string{"config.apiKey", "secrets.token", "settings"} {
		if !strings.Contains(detail, key) {
			t.Fatalf("audit detail %q does not name removed key %s", detail, key)
		}
	}
	if strings.Contains(detail, leftover) {
		t.Fatal("audit detail recorded a legacy value")
	}

	// 新请求仍不得带入白名单之外的字段。
	request(http.MethodPut, onePanelTestConfig, protocol.UpdatePluginSettingsRequest{
		Config: good.Config, Secrets: map[string]string{"token": leftover},
	}, http.StatusBadRequest)
}
