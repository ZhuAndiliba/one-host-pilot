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

// 插件可在持久化前校验已有设置与即将写入的完整记录，不接触明文密钥。
type pluginSettingsUpdateValidator interface {
	validatePluginSettingsUpdate(existing *PluginSettingsRecord, next PluginSettingsRecord) error
}

// 插件可在合并前丢弃旧版本遗留、当前不再接受的字段，返回被移除的键名（不含值）。
// 否则界面看不到、也清不掉这些字段，校验会让设置永远无法保存。
type pluginSettingsLegacyPruner interface {
	pruneLegacyPluginSettings(existing PluginSettingsRecord) (PluginSettingsRecord, []string)
}

func parsePluginSettingsScope(r *http.Request, pluginID string) (string, error) {
	query := r.URL.Query()
	hostID := strings.TrimSpace(query.Get("hostId"))
	// 1Panel 没有全局绑定。缺失 hostId 不能落到同名主机 global 的设置行。
	if pluginID == onePanelPluginID && (hostID == "" || len(query["hostId"]) != 1) {
		return "", errors.New("1Panel 设置必须指定一个主机 ID。")
	}
	if hostID == "" {
		return PluginSettingsScopeGlobal, nil
	}
	if err := validatePluginScopeHostID(hostID); err != nil {
		return "", err
	}
	return hostID, nil
}

func validatePluginScopeHostID(hostID string) error {
	if len(hostID) > maxPluginScopeHostIDLen {
		return errors.New("hostId exceeds maximum length")
	}
	if hostID == "" || strings.Contains(hostID, "..") || strings.ContainsAny(hostID, "/\\ \t\r\n") {
		return errors.New("invalid hostId parameter")
	}
	return nil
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

	scopeHostID, err := parsePluginSettingsScope(r, pluginID)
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

	if pluginID == onePanelPluginID {
		// 1Panel 不使用加密设置，回显前也会丢弃；不解密旧数据，避免无法读取的遗留内容挡住配置页。
		dto := rec.ToScopedDTO(pluginID, scopeHostID, nil)
		sanitizeOnePanelSettingsDTO(&dto)
		writeJSON(w, http.StatusOK, dto)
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

	scopeHostID, err := parsePluginSettingsScope(r, pluginID)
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
	if pluginID == onePanelPluginID {
		release, ok := s.onePanelDispatch.beginHost(scopeHostID, false)
		if !ok {
			writeError(w, http.StatusConflict, "1Panel 正在提交操作或更改连接，请核对状态后重试。")
			return
		}
		defer release()
	}

	existing, err := s.store.GetPluginSetting(r.Context(), pluginID, scopeHostID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load existing plugin settings failed: %v", err))
		return
	}
	plugin, _ := GetRegisteredPlugin(pluginID)
	var prunedKeys []string
	if pruner, ok := plugin.(pluginSettingsLegacyPruner); ok && existing != nil {
		var pruned PluginSettingsRecord
		pruned, prunedKeys = pruner.pruneLegacyPluginSettings(*existing)
		existing = &pruned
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
		actor = "admin"
	}
	now := s.now().UTC()

	next := PluginSettingsRecord{
		PluginID:        pluginID,
		ScopeHostID:     scopeHostID,
		EncryptedConfig: nextEncryptedConfig,
		Config:          nextConfig,
		SecretsEnc:      nextSecretsEnc,
		SecretsMasked:   nextSecretsMasked,
		UpdatedBy:       actor,
	}
	if validator, ok := plugin.(pluginSettingsUpdateValidator); ok {
		if err := validator.validatePluginSettingsUpdate(existing, next); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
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
	if pluginID == onePanelPluginID || scopeHostID != PluginSettingsScopeGlobal {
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
	if len(prunedKeys) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("已移除旧版遗留字段=[%s]", strings.Join(prunedKeys, ",")))
	}

	// 设置与审计同事务提交：审计写不进去时不保留本次变更。
	saved, err := s.store.UpsertPluginSettingAudited(r.Context(), next, now, AuditLogInput{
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

	dto := saved.ToScopedDTO(pluginID, scopeHostID, returnedSettings)
	if pluginID == onePanelPluginID {
		sanitizeOnePanelSettingsDTO(&dto)
	}
	writeJSON(w, http.StatusOK, dto)
}

// handleDeletePluginSettings serves DELETE /api/v1/plugins/{id}/settings?hostId=<scope>.
func (s *Server) handleDeletePluginSettings(w http.ResponseWriter, r *http.Request) {
	pluginID := strings.TrimSpace(r.PathValue("id"))
	if pluginID == "" {
		writeError(w, http.StatusBadRequest, "plugin id is required")
		return
	}

	scopeHostID, err := parsePluginSettingsScope(r, pluginID)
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

	if pluginID == onePanelPluginID {
		release, ok := s.onePanelDispatch.beginHost(scopeHostID, false)
		if !ok {
			writeError(w, http.StatusConflict, "1Panel 正在提交操作或更改连接，请核对状态后重试。")
			return
		}
		defer release()
	}
	actor := strings.TrimSpace(body.Actor)
	if actor == "" {
		actor = "admin"
	}
	now := s.now().UTC()

	scopeLabel := "全局"
	if pluginID == onePanelPluginID || scopeHostID != PluginSettingsScopeGlobal {
		scopeLabel = fmt.Sprintf("主机 %s ", scopeHostID)
	}
	// 清除与审计同事务提交：审计写不进去时保留原设置。
	if err := s.store.DeletePluginSettingAudited(r.Context(), pluginID, scopeHostID, AuditLogInput{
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
	}); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("delete plugin settings failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, protocol.DeletePluginSettingsResponse{
		Deleted:     true,
		PluginID:    pluginID,
		ScopeHostID: scopeHostID,
	})
}
