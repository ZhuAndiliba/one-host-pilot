package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/claudeapi"
	"one-host-pilot/backend/internal/protocol"
)

// ClaudeClientFactory builds an Anthropic Messages API client (injectable in unit tests).
type ClaudeClientFactory func(cfg claudeapi.ClientConfig) (*claudeapi.Client, error)

// SetClaudeClientFactory overrides the Anthropic API client constructor in tests.
func (s *Server) SetClaudeClientFactory(fn ClaudeClientFactory) {
	s.claudeClientFactory = fn
}

func (s *Server) newClaudeAPIClient(cfg claudeapi.ClientConfig) (*claudeapi.Client, error) {
	if s.claudeClientFactory != nil {
		return s.claudeClientFactory(cfg)
	}
	return claudeapi.NewClient(cfg)
}

// ensureLegacyClaudeConfigMigrated imports legacy plugin_settings('claude')
// credentials once into claude_config when legacy_migrated is false and api_key_enc is empty.
func (s *Server) ensureLegacyClaudeConfigMigrated(ctx context.Context) (*ClaudeConfigRecord, error) {
	s.claudeMigrateMu.Lock()
	defer s.claudeMigrateMu.Unlock()

	cfg, err := s.store.GetClaudeConfig(ctx)
	if err != nil {
		return nil, err
	}
	if cfg.LegacyMigrated || strings.TrimSpace(cfg.APIKeyEnc) != "" {
		return cfg, nil
	}

	legacy, err := s.store.GetPluginSettings(ctx, "claude")
	if err != nil || legacy == nil {
		return cfg, nil
	}

	legacyEncKey := strings.TrimSpace(legacy.SecretsEnc["apiKey"])
	legacyBaseURL := strings.TrimSpace(legacy.Config["baseUrl"])
	legacyModel := strings.TrimSpace(legacy.Config["model"])
	if legacyEncKey == "" && legacyBaseURL == "" && legacyModel == "" {
		return cfg, nil
	}

	updated := *cfg
	updated.LegacyMigrated = true
	if legacyEncKey != "" {
		updated.APIKeyEnc = legacyEncKey
	}
	if legacyBaseURL != "" && (updated.BaseURL == "" || updated.BaseURL == claudeapi.DefaultBaseURL) {
		updated.BaseURL = legacyBaseURL
	}
	if legacyModel != "" && (updated.DefaultModel == "" || updated.DefaultModel == claudeapi.DefaultModel) {
		updated.DefaultModel = legacyModel
	}
	saved, err := s.store.UpsertClaudeConfig(ctx, updated, s.now().UTC())
	if err != nil {
		return cfg, nil
	}
	return saved, nil
}

func (s *Server) decryptClaudeAPIKey(rec *ClaudeConfigRecord) (string, error) {
	if rec == nil || strings.TrimSpace(rec.APIKeyEnc) == "" {
		return "", nil
	}
	key, err := s.btSecretKey()
	if err != nil {
		return "", fmt.Errorf("OHP_SECRET_KEY 未配置，无法解密 Claude API Key")
	}
	plain, err := btpanel.DecryptAPIKey(key, rec.APIKeyEnc)
	if err != nil {
		return "", fmt.Errorf("解密 Claude API Key 失败: %w", err)
	}
	return strings.TrimSpace(plain), nil
}

func (s *Server) claudeConfigToDTO(rec *ClaudeConfigRecord) protocol.ClaudeConfigDTO {
	if rec == nil {
		def := DefaultClaudeConfigRecord()
		rec = &def
	}
	hasKey := strings.TrimSpace(rec.APIKeyEnc) != ""
	masked := ""
	if hasKey {
		if plain, err := s.decryptClaudeAPIKey(rec); err == nil && plain != "" {
			masked = btpanel.MaskAPIKey(plain)
		} else {
			masked = "sk-...****"
		}
	}
	customModels := rec.CustomModels
	if customModels == nil {
		customModels = []string{}
	}
	authMode := rec.AuthHeaderMode
	if authMode != claudeapi.AuthHeaderBearer {
		authMode = claudeapi.AuthHeaderXAPIKey
	}
	runtimeMode := normalizeRuntimeModeDefault(rec.RuntimeMode)
	apiFormat := normalizeAPIFormatDefault(rec.APIFormat)
	effort := normalizeThinkingEffort(rec.ThinkingEffort)
	updatedAt := ""
	if !rec.UpdatedAt.IsZero() {
		updatedAt = rec.UpdatedAt.UTC().Format(time.RFC3339)
	}
	return protocol.ClaudeConfigDTO{
		Configured:            hasKey,
		RuntimeMode:           runtimeMode,
		APIFormat:             apiFormat,
		BaseURL:               rec.BaseURL,
		APIKeyMasked:          masked,
		HasAPIKey:             hasKey,
		AuthHeaderMode:        authMode,
		DefaultModel:          rec.DefaultModel,
		CustomModels:          customModels,
		ThinkingEffort:        effort,
		ShowThinking:          rec.ShowThinking,
		MaxTokens:             rec.MaxTokens,
		MaxToolSteps:          rec.MaxToolSteps,
		TimeoutSec:            rec.TimeoutSec,
		CustomSystemPrompt:    rec.CustomSystemPrompt,
		KernelSystemPrompt:    claudeKernelSystemPrompt,
		GlobalWriteKillSwitch: rec.GlobalWriteKillSwitch,
		UpdatedAt:             updatedAt,
	}
}

func normalizeAPIFormat(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case claudeapi.APIFormatAnthropic:
		return claudeapi.APIFormatAnthropic, true
	case claudeapi.APIFormatOpenAI:
		return claudeapi.APIFormatOpenAI, true
	default:
		return "", false
	}
}

func normalizeAPIFormatDefault(raw string) string {
	if fmtVal, ok := normalizeAPIFormat(raw); ok {
		return fmtVal
	}
	return claudeapi.APIFormatAnthropic
}

func normalizeRuntimeMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "claude-code":
		return "claude-code", true
	case "direct-api":
		return "direct-api", true
	default:
		return "", false
	}
}

func normalizeRuntimeModeDefault(raw string) string {
	if mode, ok := normalizeRuntimeMode(raw); ok {
		return mode
	}
	return "claude-code"
}

func normalizeThinkingEffort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case claudeapi.ThinkingOff:
		return claudeapi.ThinkingOff
	case claudeapi.ThinkingLow:
		return claudeapi.ThinkingLow
	case claudeapi.ThinkingHigh:
		return claudeapi.ThinkingHigh
	case claudeapi.ThinkingMax:
		return claudeapi.ThinkingMax
	default:
		return claudeapi.ThinkingMedium
	}
}

func normalizePermissionTier(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "disabled", "read_only", "confirm_write", "full_access":
		return strings.ToLower(strings.TrimSpace(raw)), true
	default:
		return "", false
	}
}

// ============================================================================
// GET / PUT / POST /api/v1/claude/config
// ============================================================================

func (s *Server) handleGetClaudeConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.ensureLegacyClaudeConfigMigrated(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude config failed: %v", err))
		return
	}
	dto := s.claudeConfigToDTO(cfg)
	dto.RunnerOnline, dto.RunnerCLIVersion = s.checkClaudeRunnerHealth(r.Context())
	writeJSON(w, http.StatusOK, dto)
}

func resolveClaudeModel(explicit string, cfg *ClaudeConfigRecord) string {
	if m := strings.TrimSpace(explicit); m != "" {
		return m
	}
	if cfg != nil {
		for _, cm := range cfg.CustomModels {
			if m := strings.TrimSpace(cm); m != "" {
				return m
			}
		}
		if m := strings.TrimSpace(cfg.DefaultModel); m != "" {
			return m
		}
	}
	return ""
}

func (s *Server) handlePutClaudeConfig(w http.ResponseWriter, r *http.Request) {
	cur, err := s.ensureLegacyClaudeConfigMigrated(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude config failed: %v", err))
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "read request body failed")
		return
	}
	var req protocol.UpdateClaudeConfigRequest
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	var rawFields map[string]json.RawMessage
	_ = json.Unmarshal(rawBody, &rawFields)
	if _, ok := rawFields["customModels"]; ok {
		req.CustomModelsSet = true
	}

	next := *cur
	if req.RuntimeMode != nil {
		rm, ok := normalizeRuntimeMode(*req.RuntimeMode)
		if !ok {
			writeError(w, http.StatusBadRequest, "runtimeMode 必须为 claude-code 或 direct-api")
			return
		}
		next.RuntimeMode = rm
	}
	if req.APIFormat != nil {
		af, ok := normalizeAPIFormat(*req.APIFormat)
		if !ok {
			writeError(w, http.StatusBadRequest, "apiFormat 必须为 anthropic 或 openai")
			return
		}
		next.APIFormat = af
	}
	next.APIFormat = normalizeAPIFormatDefault(next.APIFormat)
	if req.BaseURL != nil {
		b := strings.TrimSpace(*req.BaseURL)
		if b == "" {
			if next.APIFormat == claudeapi.APIFormatOpenAI {
				b = claudeapi.DefaultOpenAIBaseURL
			} else {
				b = claudeapi.DefaultBaseURL
			}
		}
		var urlErr error
		if next.APIFormat == claudeapi.APIFormatOpenAI {
			_, urlErr = claudeapi.NormalizeOpenAIChatURL(b)
		} else {
			_, urlErr = claudeapi.NormalizeMessagesURL(b)
		}
		if urlErr != nil {
			writeError(w, http.StatusBadRequest, "无效的 Base URL（必须以 http:// 或 https:// 开头）")
			return
		}
		next.BaseURL = strings.TrimRight(b, "/")
	}
	if req.AuthHeaderMode != nil {
		m := strings.ToLower(strings.TrimSpace(*req.AuthHeaderMode))
		if m != claudeapi.AuthHeaderXAPIKey && m != claudeapi.AuthHeaderBearer {
			writeError(w, http.StatusBadRequest, "authHeaderMode 必须为 x-api-key 或 bearer")
			return
		}
		next.AuthHeaderMode = m
	}
	if req.DefaultModel != nil {
		next.DefaultModel = strings.TrimSpace(*req.DefaultModel)
	}
	if req.CustomModelsSet {
		seen := make(map[string]struct{}, len(req.CustomModels))
		cleaned := make([]string, 0, len(req.CustomModels))
		for _, m := range req.CustomModels {
			m = strings.TrimSpace(m)
			if m == "" || len([]rune(m)) > 120 {
				continue
			}
			if _, dup := seen[m]; dup {
				continue
			}
			seen[m] = struct{}{}
			cleaned = append(cleaned, m)
		}
		next.CustomModels = cleaned
	}
	if req.ThinkingEffort != nil {
		next.ThinkingEffort = normalizeThinkingEffort(*req.ThinkingEffort)
	}
	if req.ShowThinking != nil {
		next.ShowThinking = *req.ShowThinking
	}
	if req.MaxTokens != nil {
		mt := *req.MaxTokens
		if mt < 256 {
			mt = 256
		}
		if mt > 65536 {
			mt = 65536
		}
		next.MaxTokens = mt
	}
	if req.MaxToolSteps != nil {
		ms := *req.MaxToolSteps
		if ms < 1 {
			ms = 1
		}
		if ms > 30 {
			ms = 30
		}
		next.MaxToolSteps = ms
	}
	if req.TimeoutSec != nil {
		ts := *req.TimeoutSec
		if ts < 15 {
			ts = 15
		}
		if ts > 600 {
			ts = 600
		}
		next.TimeoutSec = ts
	}
	if req.CustomSystemPrompt != nil {
		p := strings.TrimSpace(*req.CustomSystemPrompt)
		if len([]rune(p)) > 8000 {
			writeError(w, http.StatusBadRequest, "全局自定义提示词不能超过 8000 个字符")
			return
		}
		next.CustomSystemPrompt = p
	}
	if req.GlobalWriteKillSwitch != nil {
		next.GlobalWriteKillSwitch = *req.GlobalWriteKillSwitch
	}

	keyAction := "unchanged"
	if req.ClearAPIKey {
		next.APIKeyEnc = ""
		next.LegacyMigrated = true
		keyAction = "cleared"
	} else if req.APIKey != nil && strings.TrimSpace(*req.APIKey) != "" {
		plainKey := strings.TrimSpace(*req.APIKey)
		secretKey, err := s.btSecretKey()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "OHP_SECRET_KEY 未配置，无法加密保存 API Key")
			return
		}
		enc, err := btpanel.EncryptAPIKey(secretKey, plainKey)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "加密 Claude API Key 失败")
			return
		}
		next.APIKeyEnc = enc
		next.LegacyMigrated = true
		keyAction = "updated(" + btpanel.MaskAPIKey(plainKey) + ")"
	}

	now := s.now().UTC()
	saved, err := s.store.UpsertClaudeConfig(r.Context(), next, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save claude config failed: %v", err))
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "lin-admin"
	}
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "plugin",
		TargetLabel:     "Claude AI 运维中枢",
		Action:          "claude_config_save",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已更新 Claude 全局配置（runtime=%s，apiFormat=%s，model=%s，thinking=%s，killSwitch=%t，apiKey=%s）。", saved.RuntimeMode, saved.APIFormat, saved.DefaultModel, saved.ThinkingEffort, saved.GlobalWriteKillSwitch, keyAction),
		ViaConfirmation: false,
	})

	dto := s.claudeConfigToDTO(saved)
	dto.RunnerOnline, dto.RunnerCLIVersion = s.checkClaudeRunnerHealth(r.Context())
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleTestClaudeConfig(w http.ResponseWriter, r *http.Request) {
	saved, err := s.ensureLegacyClaudeConfigMigrated(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude config failed: %v", err))
		return
	}

	var req protocol.TestClaudeConfigRequest
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req)
	}

	apiFormat := normalizeAPIFormatDefault(saved.APIFormat)
	if strings.TrimSpace(req.APIFormat) != "" {
		af, ok := normalizeAPIFormat(req.APIFormat)
		if !ok {
			writeError(w, http.StatusBadRequest, "apiFormat 必须为 anthropic 或 openai")
			return
		}
		apiFormat = af
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" {
		baseURL = saved.BaseURL
	}
	authMode := strings.TrimSpace(req.AuthHeaderMode)
	if authMode == "" {
		authMode = saved.AuthHeaderMode
	}
	model := resolveClaudeModel(req.Model, saved)
	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" {
		plain, err := s.decryptClaudeAPIKey(saved)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		apiKey = plain
	}
	if apiKey == "" {
		writeError(w, http.StatusBadRequest, "请先填写或保存 Claude API Key")
		return
	}

	client, err := s.newClaudeAPIClient(claudeapi.ClientConfig{
		APIFormat:      apiFormat,
		BaseURL:        baseURL,
		APIKey:         apiKey,
		AuthHeaderMode: authMode,
		Timeout:        20 * time.Second,
	})
	if err != nil {
		writeJSON(w, http.StatusOK, protocol.TestClaudeConfigResponse{
			OK:      false,
			Model:   model,
			Message: err.Error(),
		})
		return
	}

	if model == "" {
		listRes := client.ListModels(r.Context())
		if !listRes.OK || len(listRes.Models) == 0 {
			msg := "请先点击「在线获取模型」或添加自定义模型后再测试连通性"
			if strings.TrimSpace(listRes.Message) != "" {
				msg = fmt.Sprintf("拉取可用模型失败：%s（可手动添加自定义模型后重试）", listRes.Message)
			}
			writeJSON(w, http.StatusOK, protocol.TestClaudeConfigResponse{
				OK:      false,
				Message: msg,
			})
			return
		}
		model = strings.TrimSpace(listRes.Models[0].ID)
	}

	res := client.TestConnection(r.Context(), model)
	writeJSON(w, http.StatusOK, protocol.TestClaudeConfigResponse{
		OK:        res.OK,
		LatencyMs: res.LatencyMs,
		Model:     res.Model,
		Message:   res.Message,
	})
}

func (s *Server) handleListClaudeModels(w http.ResponseWriter, r *http.Request) {
	saved, err := s.ensureLegacyClaudeConfigMigrated(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude config failed: %v", err))
		return
	}

	var req protocol.ClaudeListModelsRequest
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req)
	}

	apiFormat := normalizeAPIFormatDefault(saved.APIFormat)
	if strings.TrimSpace(req.APIFormat) != "" {
		af, ok := normalizeAPIFormat(req.APIFormat)
		if !ok {
			writeError(w, http.StatusBadRequest, "apiFormat 必须为 anthropic 或 openai")
			return
		}
		apiFormat = af
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" {
		baseURL = saved.BaseURL
	}
	authMode := strings.TrimSpace(req.AuthHeaderMode)
	if authMode == "" {
		authMode = saved.AuthHeaderMode
	}
	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" {
		plain, err := s.decryptClaudeAPIKey(saved)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		apiKey = plain
	}
	if apiKey == "" {
		writeError(w, http.StatusBadRequest, "请先填写或保存 Claude API Key 后再拉取模型列表")
		return
	}

	client, err := s.newClaudeAPIClient(claudeapi.ClientConfig{
		APIFormat:      apiFormat,
		BaseURL:        baseURL,
		APIKey:         apiKey,
		AuthHeaderMode: authMode,
		Timeout:        15 * time.Second,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	res := client.ListModels(r.Context())
	models := make([]protocol.ClaudeModelInfo, 0, len(res.Models))
	for _, m := range res.Models {
		models = append(models, protocol.ClaudeModelInfo{
			ID:          m.ID,
			DisplayName: m.DisplayName,
			OwnedBy:     m.OwnedBy,
		})
	}
	writeJSON(w, http.StatusOK, protocol.ClaudeListModelsResponse{
		OK:      res.OK,
		Models:  models,
		Message: res.Message,
	})
}

// ============================================================================
// Per-Host AI Policy & Plan 2 Temporary Debug Shell
// ============================================================================

func (s *Server) buildHostPolicyDTO(host protocol.ServerNode, p *ClaudeHostPolicyRecord, now time.Time) protocol.ClaudeHostPolicyDTO {
	tier := "read_only"
	debugEnabled := false
	var expAt *time.Time
	hostNote := ""
	updatedAt := ""
	if p != nil {
		if strings.TrimSpace(p.PermissionTier) != "" {
			tier = p.PermissionTier
		}
		debugEnabled = p.DebugShellEnabled
		expAt = p.DebugShellExpiresAt
		hostNote = p.HostNote
		if !p.UpdatedAt.IsZero() {
			updatedAt = p.UpdatedAt.UTC().Format(time.RFC3339)
		}
	}
	active, remSec := s.isHostDebugShellActive(&ClaudeHostPolicyRecord{
		PermissionTier:      tier,
		DebugShellEnabled:   debugEnabled,
		DebugShellExpiresAt: expAt,
	}, now)

	return protocol.ClaudeHostPolicyDTO{
		HostID:                 host.ID,
		HostName:               host.Name,
		HostStatus:             string(host.ProbeStatus),
		PermissionTier:         tier,
		DebugShellEnabled:      (debugEnabled && active) || tier == "full_access",
		DebugShellActive:       active,
		DebugShellExpiresAt:    formatTimestamp(expAt),
		DebugShellRemainingSec: remSec,
		HostNote:               hostNote,
		UpdatedAt:              updatedAt,
	}
}

func (s *Server) handleListClaudeHostPolicies(w http.ResponseWriter, r *http.Request) {
	now := s.now().UTC()
	hosts, err := s.store.ListHosts(r.Context(), now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list hosts failed: %v", err))
		return
	}
	policies, err := s.store.ListClaudeHostPolicies(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list claude host policies failed: %v", err))
		return
	}
	items := make([]protocol.ClaudeHostPolicyDTO, 0, len(hosts))
	for _, h := range hosts {
		var pPtr *ClaudeHostPolicyRecord
		if rec, ok := policies[h.ID]; ok {
			rCopy := rec
			pPtr = &rCopy
		}
		items = append(items, s.buildHostPolicyDTO(h, pPtr, now))
	}
	writeJSON(w, http.StatusOK, protocol.ClaudeHostPoliciesResponse{Items: items})
}

func (s *Server) handleGetClaudeHostPolicy(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	now := s.now().UTC()
	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}
	p, err := s.store.GetClaudeHostPolicy(r.Context(), hostID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude host policy failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, s.buildHostPolicyDTO(*host, p, now))
}

func (s *Server) handlePutClaudeHostPolicy(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	now := s.now().UTC()
	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	var req protocol.UpdateClaudeHostPolicyRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tier, ok := normalizePermissionTier(req.PermissionTier)
	if !ok {
		writeError(w, http.StatusBadRequest, "permissionTier 必须为 disabled / read_only / confirm_write / full_access")
		return
	}
	note := strings.TrimSpace(req.HostNote)
	if len([]rune(note)) > 1000 {
		writeError(w, http.StatusBadRequest, "主机 AI 备注不能超过 1000 个字符")
		return
	}

	cur := s.effectiveHostPolicy(r.Context(), hostID)
	cur.HostID = hostID
	cur.PermissionTier = tier
	cur.HostNote = note
	if tier == "disabled" {
		cur.DebugShellEnabled = false
		cur.DebugShellExpiresAt = nil
	}

	saved, err := s.store.UpsertClaudeHostPolicy(r.Context(), cur, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save claude host policy failed: %v", err))
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "lin-admin"
	}
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     fmt.Sprintf("%s (%s)", host.Name, hostID),
		Action:          "claude_policy_save",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已更新主机「%s」的 AI 授权等级为 %s。", host.Name, saved.PermissionTier),
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, s.buildHostPolicyDTO(*host, saved, now))
}

func (s *Server) handleToggleClaudeDebugShell(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	now := s.now().UTC()
	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	var req protocol.ToggleClaudeDebugShellRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	cur := s.effectiveHostPolicy(r.Context(), hostID)
	cur.HostID = hostID
	detail := ""
	if req.Enabled {
		if cur.PermissionTier == "disabled" {
			writeError(w, http.StatusBadRequest, "该主机已禁用 AI 访问（disabled），无法开启临时调试通道")
			return
		}
		ttl := req.TTLMinutes
		if ttl <= 0 {
			ttl = 30
		}
		if ttl > 60 {
			ttl = 60
		}
		exp := now.Add(time.Duration(ttl) * time.Minute)
		cur.DebugShellEnabled = true
		cur.DebugShellExpiresAt = &exp
		detail = fmt.Sprintf("已为主机「%s」开启方案 2 临时自由调试通道（有效期 %d 分钟，到期 %s）。", host.Name, ttl, exp.Format(time.RFC3339))
	} else {
		cur.DebugShellEnabled = false
		cur.DebugShellExpiresAt = nil
		detail = fmt.Sprintf("已关闭主机「%s」的方案 2 临时自由调试通道。", host.Name)
	}

	saved, err := s.store.UpsertClaudeHostPolicy(r.Context(), cur, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("update debug shell failed: %v", err))
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "lin-admin"
	}
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     fmt.Sprintf("%s (%s)", host.Name, hostID),
		Action:          "claude_debug_shell_toggle",
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, s.buildHostPolicyDTO(*host, saved, now))
}

// ============================================================================
// Persistent Sessions & Cleanup (NEVER deletes audit_logs!)
// ============================================================================

func (s *Server) handleListClaudeSessions(w http.ResponseWriter, r *http.Request) {
	limit := 60
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	items, err := s.store.ListClaudeSessions(r.Context(), ClaudeSessionFilter{
		ScopeType: strings.TrimSpace(r.URL.Query().Get("scopeType")),
		HostID:    strings.TrimSpace(r.URL.Query().Get("hostId")),
		Query:     strings.TrimSpace(r.URL.Query().Get("q")),
		Limit:     limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list claude sessions failed: %v", err))
		return
	}
	if items == nil {
		items = []protocol.ClaudeSessionSummaryDTO{}
	}
	writeJSON(w, http.StatusOK, protocol.ClaudeSessionsResponse{Items: items})
}

func (s *Server) handleCreateClaudeSession(w http.ResponseWriter, r *http.Request) {
	var req protocol.CreateClaudeSessionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	scopeType := strings.ToLower(strings.TrimSpace(req.ScopeType))
	switch scopeType {
	case "global", "host", "service", "domain":
	default:
		scopeType = "global"
	}
	scopeLabel := strings.TrimSpace(req.ScopeLabel)
	if scopeLabel == "" {
		scopeLabel = "全局运维"
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "新对话"
	}
	if len([]rune(title)) > 120 {
		title = string([]rune(title)[:120])
	}

	cfg, _ := s.store.GetClaudeConfig(r.Context())
	model := resolveClaudeModel(req.Model, cfg)
	effort := strings.TrimSpace(req.ThinkingEffort)
	if effort == "" && cfg != nil {
		effort = cfg.ThinkingEffort
	}
	effort = normalizeThinkingEffort(effort)

	now := s.now().UTC()
	sess, err := s.store.CreateClaudeSession(r.Context(), protocol.ClaudeSessionSummaryDTO{
		ID:             NewID("csess"),
		Title:          title,
		ScopeType:      scopeType,
		ScopeTargetID:  strings.TrimSpace(req.ScopeTargetID),
		ScopeLabel:     scopeLabel,
		ScopeSublabel:  strings.TrimSpace(req.ScopeSublabel),
		ScopeRoutePath: strings.TrimSpace(req.ScopeRoutePath),
		Model:          model,
		ThinkingEffort: effort,
	}, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("create claude session failed: %v", err))
		return
	}

	writeJSON(w, http.StatusCreated, protocol.ClaudeSessionDetailDTO{
		ClaudeSessionSummaryDTO: *sess,
		Messages:                []protocol.ClaudeMessageDTO{},
		PendingApprovals:        []protocol.ClaudeApprovalDTO{},
	})
}

func (s *Server) handleGetClaudeSessionDetail(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	detail, err := s.store.GetClaudeSessionDetail(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "claude session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude session failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handlePatchClaudeSession(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req protocol.UpdateClaudeSessionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.ThinkingEffort != nil {
		norm := normalizeThinkingEffort(*req.ThinkingEffort)
		req.ThinkingEffort = &norm
	}
	if req.Title != nil {
		t := strings.TrimSpace(*req.Title)
		if t == "" {
			writeError(w, http.StatusBadRequest, "会话标题不能为空")
			return
		}
		if len([]rune(t)) > 120 {
			t = string([]rune(t)[:120])
		}
		req.Title = &t
	}

	updated, err := s.store.UpdateClaudeSession(r.Context(), id, req.Title, req.Model, req.ThinkingEffort, s.now().UTC())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "claude session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("update claude session failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteClaudeSession(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var cliSessionID string
	if detail, err := s.store.GetClaudeSessionDetail(r.Context(), id); err == nil && detail != nil {
		cliSessionID = strings.TrimSpace(detail.CLISessionID)
	}
	s.cancelActiveClaudeSession(id)
	if err := s.store.DeleteClaudeSession(r.Context(), id); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "claude session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("delete claude session failed: %v", err))
		return
	}
	if cliSessionID != "" {
		go s.deleteClaudeRunnerSession(cliSessionID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCleanupClaudeSessions(w http.ResponseWriter, r *http.Request) {
	var req protocol.CleanupClaudeSessionsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "lin-admin"
	}
	now := s.now().UTC()

	if !req.ViaConfirmation {
		auditEntry, _ := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          "global",
			TargetType:      "plugin",
			TargetLabel:     "Claude 历史会话",
			Action:          "claude_sessions_cleanup",
			Result:          protocol.AuditResultBlocked,
			Detail:          "批量清理 Claude 会话历史被内核拦截：必须显式通过确认门禁（viaConfirmation=true）。",
			ViaConfirmation: false,
		})
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":       false,
			"error":    "viaConfirmation=true is required for claude sessions cleanup",
			"auditLog": auditEntry,
		})
		return
	}

	deletedItems, err := s.store.CleanupClaudeSessions(r.Context(), req, now)
	if err != nil {
		if errors.Is(err, ErrInvalidTarget) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("cleanup claude sessions failed: %v", err))
		return
	}
	for _, item := range deletedItems {
		s.cancelActiveClaudeSession(item.ID)
		if cid := strings.TrimSpace(item.CLISessionID); cid != "" {
			go s.deleteClaudeRunnerSession(cid)
		}
	}
	deleted := len(deletedItems)

	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          "global",
		TargetType:      "plugin",
		TargetLabel:     "Claude 历史会话",
		Action:          "claude_sessions_cleanup",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已清理 %d 条 Claude 会话历史（mode=%s；系统操作审计日志已完整保留）。", deleted, req.Mode),
		ViaConfirmation: true,
	})

	writeJSON(w, http.StatusOK, protocol.CleanupClaudeSessionsResponse{
		OK:           true,
		DeletedCount: deleted,
	})
}

// ============================================================================
// Approval Decision & Session Cancel
// ============================================================================

func (s *Server) handleClaudeApprovalDecision(w http.ResponseWriter, r *http.Request) {
	apprID := strings.TrimSpace(r.PathValue("id"))
	var req protocol.ClaudeApprovalDecisionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var status string
	switch strings.ToLower(strings.TrimSpace(req.Decision)) {
	case "approve", "approved":
		status = "approved"
	case "reject", "rejected":
		status = "rejected"
	default:
		writeError(w, http.StatusBadRequest, "decision 必须为 approve 或 reject")
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "lin-admin"
	}
	now := s.now().UTC()

	existing, err := s.store.GetClaudeApproval(r.Context(), apprID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "approval not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load approval failed: %v", err))
		return
	}

	if existing.Status != "pending" {
		writeError(w, http.StatusConflict, "该审批请求已失效或会话已结束，请重新发起")
		return
	}

	// Strict waiter check: never mark an orphaned pending approval "approved" when no live
	// SSE agent goroutine is waiting to execute it (e.g. after a control-plane restart).
	if !s.hasApprovalWaiter(apprID) {
		_, _ = s.store.DecideClaudeApproval(r.Context(), apprID, "expired", now)
		_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
			ID:              NewID("aud"),
			CreatedAt:       now,
			Actor:           actor,
			HostID:          existing.HostID,
			TargetType:      "host",
			TargetLabel:     fmt.Sprintf("%s (%s)", existing.HostName, existing.ToolName),
			Action:          "claude_approval_decision",
			Result:          protocol.AuditResultBlocked,
			Detail:          fmt.Sprintf("审批单 %s（%s）已失效或所属会话已结束，已自动标记为 expired，拒绝执行。", existing.ID, existing.Summary),
			ViaConfirmation: true,
		})
		writeError(w, http.StatusConflict, "该审批请求已失效或会话已结束，请重新发起")
		return
	}

	appr, err := s.store.DecideClaudeApproval(r.Context(), apprID, status, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "approval not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("update approval failed: %v", err))
		return
	}

	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		ID:              NewID("aud"),
		CreatedAt:       now,
		Actor:           actor,
		HostID:          appr.HostID,
		TargetType:      "host",
		TargetLabel:     fmt.Sprintf("%s (%s)", appr.HostName, appr.ToolName),
		Action:          "claude_approval_decision",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("运维人员对 AI 变更审批单 %s（%s）作出决定：%s。", appr.ID, appr.Summary, appr.Status),
		ViaConfirmation: true,
	})

	// Wake up the waiting SSE Agent goroutine immediately!
	s.notifyApprovalWaiter(appr.ID, appr.Status)

	writeJSON(w, http.StatusOK, protocol.ClaudeApprovalDecisionResponse{
		OK:       true,
		Approval: *appr,
	})
}

func (s *Server) handleCancelClaudeSession(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.PathValue("id"))
	s.cancelActiveClaudeSession(sessionID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCompactClaudeSession(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.PathValue("id"))
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	detail, err := s.store.GetClaudeSessionDetail(r.Context(), sessionID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "claude session not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude session failed: %v", err))
		return
	}

	cfg, err := s.ensureLegacyClaudeConfigMigrated(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load claude config failed: %v", err))
		return
	}
	if normalizeRuntimeModeDefault(cfg.RuntimeMode) != "claude-code" || s.claudeRunnerBaseURL() == "" {
		writeError(w, http.StatusBadRequest, "当前未启用 Claude Code 容器引擎，无法执行原生 /compact 压缩")
		return
	}
	cliSessionID := strings.TrimSpace(detail.CLISessionID)
	if cliSessionID == "" {
		writeError(w, http.StatusBadRequest, "当前会话尚未建立 Claude Code 持久化上下文，发送至少一条消息后即可压缩")
		return
	}

	apiKey, err := s.decryptClaudeAPIKey(cfg)
	if err != nil || apiKey == "" {
		writeError(w, http.StatusBadRequest, "Claude AI 尚未配置 API Key，无法执行压缩")
		return
	}

	model := resolveClaudeModel(detail.Model, cfg)
	if model == "" {
		writeError(w, http.StatusBadRequest, "尚未选择或获取可用模型，请先在线获取模型或添加自定义模型")
		return
	}

	// Disable 30s write timeout since /compact calls the upstream model to summarize context.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	runID := NewID("ccompact")
	runToken, err := generateClaudeRunToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "generate compact run token failed")
		return
	}
	s.registerClaudeRunBinding(runToken, &claudeRunBinding{
		runID:       runID,
		sessionID:   sessionID,
		interactive: false,
	})
	defer s.unregisterClaudeRunBinding(runToken)

	timeoutSec := cfg.TimeoutSec
	if timeoutSec < 30 {
		timeoutSec = 120
	}
	runCtx, cancel := context.WithTimeout(r.Context(), time.Duration(timeoutSec)*time.Second)
	defer cancel()

	started := time.Now()
	runRes, runErr := s.streamClaudeRunnerRun(runCtx, claudeRunnerRunRequest{
		RunID:          runID,
		Prompt:         "/compact",
		CLISessionID:   cliSessionID,
		Model:          model,
		ThinkingEffort: claudeapi.ThinkingOff,
		APIFormat:      normalizeAPIFormatDefault(cfg.APIFormat),
		BaseURL:        cfg.BaseURL,
		APIKey:         apiKey,
		AuthHeaderMode: cfg.AuthHeaderMode,
		MaxTurns:       1,
		MCPURL:         s.internalMCPURL(),
		MCPRunToken:    runToken,
	}, claudeRunnerStreamCallbacks{})
	if runErr != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("执行上下文压缩失败：%v", runErr))
		return
	}
	if runRes.IsError {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("上下文压缩返回错误：%s", runRes.ErrorMessage))
		return
	}

	nextCLISessionID := strings.TrimSpace(runRes.CLISessionID)
	if nextCLISessionID == "" {
		nextCLISessionID = cliSessionID
	}

	var preTokens, postTokens, droppedTokens, durationMs int64
	if runRes.LastCompact != nil {
		preTokens = runRes.LastCompact.PreTokens
		postTokens = runRes.LastCompact.PostTokens
		droppedTokens = runRes.LastCompact.DroppedTokens
		durationMs = runRes.LastCompact.DurationMs
	} else {
		preTokens = detail.LastContextTokens
		postTokens = runRes.LastContextTokens
		if preTokens > postTokens && postTokens > 0 {
			droppedTokens = preTokens - postTokens
		}
		durationMs = time.Since(started).Milliseconds()
	}

	if postTokens > 0 || nextCLISessionID != cliSessionID {
		_ = s.store.UpdateClaudeSessionCLIState(r.Context(), sessionID, nextCLISessionID, postTokens, s.now().UTC())
	}

	msg := "已完成上下文压缩"
	if preTokens > 0 && postTokens > 0 {
		msg = fmt.Sprintf("已压缩上下文：%d → %d tokens（节省 %d）", preTokens, postTokens, droppedTokens)
	}
	writeJSON(w, http.StatusOK, protocol.CompactClaudeSessionResponse{
		OK:            true,
		PreTokens:     preTokens,
		PostTokens:    postTokens,
		DroppedTokens: droppedTokens,
		DurationMs:    durationMs,
		Message:       msg,
	})
}

func (s *Server) registerClaudeSessionCancel(sessionID, runID string, cancel context.CancelFunc) {
	s.claudeCancelMu.Lock()
	if s.claudeSessionCancels == nil {
		s.claudeSessionCancels = make(map[string]claudeActiveRun)
	}
	var prevEntry claudeActiveRun
	var hasPrev bool
	if prev, exists := s.claudeSessionCancels[sessionID]; exists && prev.cancel != nil {
		prevEntry = prev
		hasPrev = true
	}
	s.claudeSessionCancels[sessionID] = claudeActiveRun{runID: runID, cancel: cancel}
	s.claudeCancelMu.Unlock()
	if hasPrev {
		prevEntry.cancel()
		if prevEntry.runID != "" && s.claudeRunnerBaseURL() != "" {
			go s.cancelClaudeRunnerRun(prevEntry.runID)
		}
	}
}

func (s *Server) unregisterClaudeSessionCancel(sessionID, runID string) {
	s.claudeCancelMu.Lock()
	if cur, ok := s.claudeSessionCancels[sessionID]; ok && cur.runID == runID {
		delete(s.claudeSessionCancels, sessionID)
	}
	s.claudeCancelMu.Unlock()
}

func (s *Server) cancelActiveClaudeSession(sessionID string) {
	s.claudeCancelMu.Lock()
	entry, ok := s.claudeSessionCancels[sessionID]
	if ok {
		delete(s.claudeSessionCancels, sessionID)
	}
	s.claudeCancelMu.Unlock()
	if ok {
		if entry.cancel != nil {
			entry.cancel()
		}
		if entry.runID != "" && s.claudeRunnerBaseURL() != "" {
			go s.cancelClaudeRunnerRun(entry.runID)
		}
	}
}
