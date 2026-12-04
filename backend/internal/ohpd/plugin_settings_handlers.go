package ohpd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

const maxPluginScopeHostIDLen = 128

func parsePluginSettingsScope(r *http.Request) (string, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("hostId"))
	if raw == "" {
		return PluginSettingsScopeGlobal, nil
	}
	if len(raw) > maxPluginScopeHostIDLen {
		return "", errors.New("hostId exceeds maximum length")
	}
	if strings.Contains(raw, "..") || strings.ContainsAny(raw, "/\\ \t\r\n") {
		return "", errors.New("invalid hostId parameter")
	}
	return raw, nil
}

func (s *Server) decryptPluginSettingsJSON(enc string) (map[string]any, error) {
	if strings.TrimSpace(enc) == "" {
		return map[string]any{}, nil
	}
	key, err := s.btSecretKey()
	if err != nil {
		return nil, errors.New("OHP_SECRET_KEY is not configured; cannot decrypt plugin settings")
	}
	plain, err := btpanel.DecryptAPIKey(key, enc)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt plugin settings: %w", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(plain), &parsed); err != nil {
		return nil, fmt.Errorf("corrupted plugin settings payload: %w", err)
	}
	if parsed == nil {
		parsed = map[string]any{}
	}
	return parsed, nil
}

// handleGetPluginSettings serves GET /api/v1/plugins/{id}/settings?hostId=<scope>.
func (s *Server) handleGetPluginSettings(w http.ResponseWriter, r *http.Request) {
	pluginID := strings.TrimSpace(r.PathValue("id"))
	if pluginID == "" {
		writeError(w, http.StatusBadRequest, "plugin id is required")
		return
	}

	scopeHostID, err := parsePluginSettingsScope(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	exists, err := s.store.PluginExists(r.Context(), pluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("verify plugin failed: %v", err))
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "plugin not found")
		return
	}

	rec, err := s.store.GetPluginSetting(r.Context(), pluginID, scopeHostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusOK, protocol.PluginSettingsDTO{
				PluginID:      pluginID,
				ScopeHostID:   scopeHostID,
				Configured:    false,
				Settings:      map[string]any{},
				Config:        map[string]string{},
				SecretsMasked: map[string]string{},
			})
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load plugin settings failed: %v", err))
		return
	}

	decryptedSettings, decErr := s.decryptPluginSettingsJSON(rec.EncryptedConfig)
	if decErr != nil {
		writeError(w, http.StatusInternalServerError, decErr.Error())
		return
	}

	// Security invariant: legacy secrets remain strictly masked in SecretsMasked and NEVER leak raw values.
	writeJSON(w, http.StatusOK, rec.ToScopedDTO(pluginID, scopeHostID, decryptedSettings))
}

// handlePutPluginSettings serves PUT /api/v1/plugins/{id}/settings?hostId=<scope>.
func (s *Server) handlePutPluginSettings(w http.ResponseWriter, r *http.Request) {
	pluginID := strings.TrimSpace(r.PathValue("id"))
	if pluginID == "" {
		writeError(w, http.StatusBadRequest, "plugin id is required")
		return
	}

	scopeHostID, err := parsePluginSettingsScope(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	exists, err := s.store.PluginExists(r.Context(), pluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("verify plugin failed: %v", err))
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "plugin not found")
		return
	}

	var req protocol.UpdatePluginSettingsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	existing, err := s.store.GetPluginSetting(r.Context(), pluginID, scopeHostID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load existing plugin settings failed: %v", err))
		return
	}

	var secretKey []byte
	ensureSecretKey := func() ([]byte, error) {
		if secretKey != nil {
			return secretKey, nil
		}
		key, keyErr := s.btSecretKey()
		if keyErr != nil {
			return nil, keyErr
		}
		secretKey = key
		return secretKey, nil
	}

	// 1. Generic encrypted JSON settings payload (AES-256-GCM in encrypted_config).
	nextEncryptedConfig := ""
	if existing != nil {
		nextEncryptedConfig = existing.EncryptedConfig
	}
	var (
		settingKeys      []string
		returnedSettings map[string]any
	)
	if req.Settings != nil {
		rawJSON, mErr := json.Marshal(req.Settings)
		if mErr != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid settings payload: %v", mErr))
			return
		}
		key, keyErr := ensureSecretKey()
		if keyErr != nil {
			writeError(w, http.StatusInternalServerError, "OHP_SECRET_KEY is not configured; cannot encrypt plugin settings")
			return
		}
		encCfg, encErr := btpanel.EncryptAPIKey(key, string(rawJSON))
		if encErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to encrypt plugin settings")
			return
		}
		nextEncryptedConfig = encCfg
		returnedSettings = req.Settings
		settingKeys = make([]string, 0, len(req.Settings))
		for k := range req.Settings {
			settingKeys = append(settingKeys, k)
		}
		sort.Strings(settingKeys)
	}

	// 2. Legacy structured config + per-key encrypted/masked secrets (100% backward compatible).
	nextConfig := make(map[string]string)
	if req.Config != nil {
		for k, v := range req.Config {
			key := strings.TrimSpace(k)
			if key == "" {
				continue
			}
			nextConfig[key] = strings.TrimSpace(v)
		}
	} else if existing != nil {
		for k, v := range existing.Config {
			nextConfig[k] = v
		}
	}

	nextSecretsEnc := make(map[string]string)
	nextSecretsMasked := make(map[string]string)
	if existing != nil {
		for k, v := range existing.SecretsEnc {
			nextSecretsEnc[k] = v
		}
		for k, v := range existing.SecretsMasked {
			nextSecretsMasked[k] = v
		}
	}

	clearedKeys := make([]string, 0, len(req.ClearSecrets))
	for _, rawKey := range req.ClearSecrets {
		k := strings.TrimSpace(rawKey)
		if k == "" {
			continue
		}
		delete(nextSecretsEnc, k)
		delete(nextSecretsMasked, k)
		clearedKeys = append(clearedKeys, k)
	}

	updatedSecretKeys := make([]string, 0, len(req.Secrets))
	for rawKey, rawVal := range req.Secrets {
		k := strings.TrimSpace(rawKey)
		v := strings.TrimSpace(rawVal)
		if k == "" || v == "" {
			continue
		}
		key, keyErr := ensureSecretKey()
		if keyErr != nil {
			writeError(w, http.StatusInternalServerError, "OHP_SECRET_KEY is not configured; cannot encrypt plugin secrets")
			return
		}
		enc, encErr := btpanel.EncryptAPIKey(key, v)
		if encErr != nil {
			writeError(w, http.StatusInternalServerError, "failed to encrypt plugin secret")
			return
		}
		nextSecretsEnc[k] = enc
		nextSecretsMasked[k] = btpanel.MaskAPIKey(v)
		updatedSecretKeys = append(updatedSecretKeys, k)
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "lin-admin"
	}
	now := s.now().UTC()

	saved, err := s.store.UpsertPluginSetting(r.Context(), PluginSettingsRecord{
		PluginID:        pluginID,
		ScopeHostID:     scopeHostID,
		EncryptedConfig: nextEncryptedConfig,
		Config:          nextConfig,
		SecretsEnc:      nextSecretsEnc,
		SecretsMasked:   nextSecretsMasked,
		UpdatedBy:       actor,
	}, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save plugin settings failed: %v", err))
		return
	}

	if returnedSettings == nil && strings.TrimSpace(saved.EncryptedConfig) != "" {
		dec, decErr := s.decryptPluginSettingsJSON(saved.EncryptedConfig)
		if decErr == nil {
			returnedSettings = dec
		}
	}

	sort.Strings(updatedSecretKeys)
	sort.Strings(clearedKeys)
	configKeys := make([]string, 0, len(nextConfig))
	for k := range nextConfig {
		configKeys = append(configKeys, k)
	}
	sort.Strings(configKeys)

	scopeLabel := "全局"
	if scopeHostID != PluginSettingsScopeGlobal {
		scopeLabel = fmt.Sprintf("主机 %s ", scopeHostID)
	}

	// Security invariant: audit detail logs key NAMES only, NEVER setting/secret values.
	detailParts := []string{fmt.Sprintf("已保存插件 %s %s设置", pluginID, scopeLabel)}
	if len(settingKeys) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("加密设置项=[%s]", strings.Join(settingKeys, ",")))
	}
	if len(configKeys) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("配置项=[%s]", strings.Join(configKeys, ",")))
	}
	if len(updatedSecretKeys) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("已加密更新密钥=[%s]", strings.Join(updatedSecretKeys, ",")))
	}
	if len(clearedKeys) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("已清除密钥=[%s]", strings.Join(clearedKeys, ",")))
	}

	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          scopeHostID,
		TargetType:      "plugin",
		TargetLabel:     pluginID,
		Action:          "plugin_settings_save",
		Result:          protocol.AuditResultSuccess,
		Detail:          strings.Join(detailParts, "；") + "。",
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, saved.ToScopedDTO(pluginID, scopeHostID, returnedSettings))
}

// handleDeletePluginSettings serves DELETE /api/v1/plugins/{id}/settings?hostId=<scope>.
func (s *Server) handleDeletePluginSettings(w http.ResponseWriter, r *http.Request) {
	pluginID := strings.TrimSpace(r.PathValue("id"))
	if pluginID == "" {
		writeError(w, http.StatusBadRequest, "plugin id is required")
		return
	}

	scopeHostID, err := parsePluginSettingsScope(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	exists, err := s.store.PluginExists(r.Context(), pluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("verify plugin failed: %v", err))
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "plugin not found")
		return
	}

	var body struct {
		Actor string `json:"actor"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	}

	err = s.store.DeletePluginSetting(r.Context(), pluginID, scopeHostID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("delete plugin settings failed: %v", err))
		return
	}

	actor := strings.TrimSpace(body.Actor)
	if actor == "" {
		actor = "lin-admin"
	}
	now := s.now().UTC()

	scopeLabel := "全局"
	if scopeHostID != PluginSettingsScopeGlobal {
		scopeLabel = fmt.Sprintf("主机 %s ", scopeHostID)
	}
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          scopeHostID,
		TargetType:      "plugin",
		TargetLabel:     pluginID,
		Action:          "plugin_settings_delete",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已清除插件 %s 的%s加密设置。", pluginID, scopeLabel),
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, protocol.DeletePluginSettingsResponse{
		Deleted:     true,
		PluginID:    pluginID,
		ScopeHostID: scopeHostID,
	})
}
