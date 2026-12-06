package ohpd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/onepanel"
	"one-host-pilot/backend/internal/protocol"
)

const onePanelPluginID = "one-panel"
const onePanelHostPath = "/api/v1/hosts/{id}/one-panel"

type onePanelPlugin struct{}

func init() {
	RegisterPlugin(onePanelPlugin{})
}

func (onePanelPlugin) Manifest() PluginManifest {
	return PluginManifest{
		ID:                onePanelPluginID,
		Name:              "1Panel",
		ShortDesc:         "按主机接入 1Panel 应用、站点、防火墙、计划任务和数据库，支持受控操作。",
		Category:          "integration",
		CategoryLabel:     "第三方桥接",
		Scope:             PluginScopeHost,
		DefaultEnabled:    false,
		DisableImpactNote: "停用后隐藏 1Panel 入口，并从「站点」移除 1Panel 的记录；不影响已保存的接入配置或网站运行。",
		Contributes:       protocol.PluginContributions{HostTabs: []string{"1Panel", "站点"}},
		SortOrder:         20,
		Version:           "0.1.0",
	}
}

func (onePanelPlugin) RuntimeProvider() RuntimeProvider { return nil }

// onePanelConfigValues 列出可明文保存的连接字段及其取值规则；密钥只能放在 secrets.apiKey。
var onePanelConfigValues = map[string]func(string) bool{
	"panelUrl":   func(v string) bool { _, err := onepanel.NormalizeAddress(v); return err == nil },
	"apiVersion": func(v string) bool { return v == onepanel.APIV1 || v == onepanel.APIV2 },
	"keyId":      validOnePanelKeyID,
	// 仅为旧版设置保留，可读不可扩展。
	"panelVersion": func(v string) bool { return v == "v1.10.33-lts" || v == "v2.4.2" },
}

func validOnePanelKeyID(v string) bool {
	return len(v) <= 128 && !strings.ContainsFunc(v, func(r rune) bool { return r < '!' || r > '~' })
}

func (onePanelPlugin) validatePluginSettingsUpdate(existing *PluginSettingsRecord, next PluginSettingsRecord) error {
	for key, value := range next.Config {
		valid, known := onePanelConfigValues[key]
		if !known {
			return errors.New("1Panel 连接配置只接受面板地址、API 代际和 Key ID；API 密钥请填写在密钥字段。")
		}
		if value == "" {
			continue
		}
		if !valid(value) {
			if key == "panelUrl" {
				return errors.New("请输入 1Panel 的 HTTP 或 HTTPS 地址，不含登录入口、路径或账户信息。")
			}
			return errors.New("1Panel 的 API 代际或 Key ID 格式无效。")
		}
	}
	for key := range next.SecretsEnc {
		if key != "apiKey" {
			return errors.New("1Panel 只保存一项 API 密钥。")
		}
	}
	if next.EncryptedConfig != "" {
		return errors.New("1Panel 不接受额外的加密设置，请使用连接配置保存。")
	}

	nextAddress := next.Config["panelUrl"]
	if existing == nil || existing.SecretsEnc["apiKey"] == "" || next.SecretsEnc["apiKey"] != existing.SecretsEnc["apiKey"] {
		return nil
	}
	if existing.Config["panelUrl"] == nextAddress {
		return nil
	}
	previousOrigin, err := onepanel.NormalizeAddress(existing.Config["panelUrl"])
	nextOrigin, nextErr := onepanel.NormalizeAddress(nextAddress)
	if err == nil && nextErr == nil && previousOrigin == nextOrigin {
		return nil
	}
	return errors.New("更换 1Panel 面板地址时，请重新输入对应的 API 密钥。")
}

// pruneLegacyPluginSettings 丢弃旧版本可能留下的未知明文字段、多余密钥和加密设置。
// 已知字段原样保留，取值仍由校验决定；被移除的只返回键名。
func (onePanelPlugin) pruneLegacyPluginSettings(existing PluginSettingsRecord) (PluginSettingsRecord, []string) {
	var removed []string
	config := make(map[string]string, len(existing.Config))
	for key, value := range existing.Config {
		if _, known := onePanelConfigValues[key]; known {
			config[key] = value
		} else {
			removed = append(removed, "config."+key)
		}
	}
	secrets := map[string]string{}
	masked := map[string]string{}
	for key, value := range existing.SecretsEnc {
		if key == "apiKey" {
			secrets[key] = value
		} else {
			removed = append(removed, "secrets."+key)
		}
	}
	for key, value := range existing.SecretsMasked {
		if key == "apiKey" {
			masked[key] = value
		} else if _, encrypted := existing.SecretsEnc[key]; !encrypted {
			removed = append(removed, "secrets."+key)
		}
	}
	if existing.EncryptedConfig != "" {
		removed = append(removed, "settings")
	}
	sort.Strings(removed)
	existing.Config, existing.SecretsEnc, existing.SecretsMasked, existing.EncryptedConfig = config, secrets, masked, ""
	return existing, removed
}

// sanitizeOnePanelSettingsDTO 只回传已知且有效的连接字段。历史设置可能把凭据
// 写进了明文配置、额外的加密设置或无效地址里，这些都不再发送给浏览器。
func sanitizeOnePanelSettingsDTO(dto *protocol.PluginSettingsDTO) {
	config := make(map[string]string, len(onePanelConfigValues))
	for key, value := range dto.Config {
		if valid, known := onePanelConfigValues[key]; known && (value == "" || valid(value)) {
			config[key] = value
		}
	}
	dto.Config = config
	dto.Settings = map[string]any{}
	masked := map[string]string{}
	if value, ok := dto.SecretsMasked["apiKey"]; ok {
		masked["apiKey"] = value
	}
	dto.SecretsMasked = masked
}

func (onePanelPlugin) RegisterRoutes(mux *http.ServeMux, s *Server) {
	mux.HandleFunc("POST "+onePanelHostPath+"/test", s.handleOnePanelTest)
	mux.HandleFunc("GET "+onePanelHostPath+"/apps", s.handleOnePanelApps)
	mux.HandleFunc("GET "+onePanelHostPath+"/websites", s.handleOnePanelWebsites)
	mux.HandleFunc("GET "+onePanelHostPath+"/websites/{websiteID}/domains", s.handleOnePanelBindings)
	s.registerOnePanelHistoryRoutes(mux)
	s.registerOnePanelOpsRoutes(mux)
}

type onePanelSession struct {
	client   *onepanel.Client
	revision string
}

func (s *Server) onePanelHostForRequest(w http.ResponseWriter, r *http.Request, requireFreshStatus bool) (*protocol.ServerNode, bool) {
	var host *protocol.ServerNode
	if !s.RequirePluginEnabled(w, r, onePanelPluginID) {
		return host, false
	}
	hostID := strings.TrimSpace(r.PathValue("id"))
	if err := validatePluginScopeHostID(hostID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return host, false
	}
	if requireFreshStatus {
		if _, err := s.SweepNow(r.Context()); err != nil {
			writeError(w, http.StatusServiceUnavailable, "无法确认主机连接状态，未提交操作。")
			return host, false
		}
	}
	host, err := s.store.GetHost(r.Context(), hostID, s.now().UTC())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "未找到目标主机。")
		} else {
			writeError(w, http.StatusInternalServerError, "无法读取目标主机。")
		}
		return host, false
	}
	return host, true
}

func (s *Server) onePanelSessionForHost(w http.ResponseWriter, r *http.Request) *onePanelSession {
	host, ok := s.onePanelHostForRequest(w, r, false)
	if !ok {
		return nil
	}
	return s.openOnePanelSession(w, r, host.ID)
}

func (s *Server) onePanelClientForHost(w http.ResponseWriter, r *http.Request) *onepanel.Client {
	session := s.onePanelSessionForHost(w, r)
	if session == nil {
		return nil
	}
	return session.client
}

func (s *Server) openOnePanelSession(w http.ResponseWriter, r *http.Request, hostID string) *onePanelSession {
	var expected []string
	if r.Method == http.MethodGet {
		expected = r.URL.Query()["bindingRevision"]
	}
	session, status, code, msg := s.loadOnePanelSession(r.Context(), hostID, expected)
	if session != nil {
		return session
	}
	if code == onePanelBindingChangedCode {
		writeOnePanelBindingChanged(w)
	} else {
		writeError(w, status, msg)
	}
	return nil
}

func (s *Server) loadOnePanelSession(ctx context.Context, hostID string, expected []string) (*onePanelSession, int, string, string) {
	rec, err := s.store.GetPluginSetting(ctx, onePanelPluginID, hostID)
	if errors.Is(err, ErrNotFound) || (err == nil && (rec == nil || rec.SecretsEnc["apiKey"] == "")) {
		if len(expected) != 0 {
			return nil, http.StatusConflict, onePanelBindingChangedCode, onePanelBindingChangedMessage
		}
		return nil, http.StatusBadRequest, "", "请先为该主机保存 1Panel 地址、API 代际和密钥。"
	}
	if err != nil {
		return nil, http.StatusInternalServerError, "", "无法读取该主机的 1Panel 配置。"
	}
	revision := onePanelBindingRevision(hostID, rec)
	if len(expected) != 0 && (len(expected) != 1 || expected[0] != revision) {
		return nil, http.StatusConflict, onePanelBindingChangedCode, onePanelBindingChangedMessage
	}
	key, err := s.btSecretKey()
	if err != nil {
		return nil, http.StatusInternalServerError, "", "控制面未配置有效的凭据加密密钥。"
	}
	apiKey, err := btpanel.DecryptAPIKey(key, rec.SecretsEnc["apiKey"])
	if err != nil {
		return nil, http.StatusInternalServerError, "", "无法解密 1Panel API 密钥，请重新保存。"
	}
	client, err := onepanel.NewClient(rec.Config["panelUrl"], onePanelAPIVersion(rec), apiKey, rec.Config["keyId"], s.now)
	switch {
	case errors.Is(err, onepanel.ErrVersion):
		return nil, http.StatusBadRequest, "", "请选择 1Panel 的 API 代际（v1 或 v2）。"
	case errors.Is(err, onepanel.ErrAddress):
		return nil, http.StatusBadRequest, "", "请输入 1Panel 的 HTTP 或 HTTPS 地址，不含登录入口、路径或账户信息。"
	case err != nil:
		return nil, http.StatusBadRequest, "", "1Panel API 密钥或 Key ID 无效。"
	}
	return &onePanelSession{client: client, revision: revision}, http.StatusOK, "", ""
}

func onePanelAPIVersion(rec *PluginSettingsRecord) string {
	if version, ok := rec.Config["apiVersion"]; ok {
		return version
	}
	// 只转换旧版可保存的两个值，不需要重新绑定或迁移。
	switch rec.Config["panelVersion"] {
	case "v1.10.33-lts":
		return onepanel.APIV1
	case "v2.4.2":
		return onepanel.APIV2
	}
	return ""
}

func onePanelBindingRevision(hostID string, rec *PluginSettingsRecord) string {
	updated := ""
	if rec.UpdatedAt != nil {
		updated = rec.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	// 版本绑定主机和设置，只使用已加密的密钥，不回传明文或密文。
	identity, _ := json.Marshal([]string{hostID, rec.Config["panelUrl"], onePanelAPIVersion(rec), rec.Config["keyId"], rec.SecretsEnc["apiKey"], updated})
	sum := sha256.Sum256(identity)
	return hex.EncodeToString(sum[:])
}

const onePanelBindingChangedCode = "one_panel_binding_changed"
const onePanelBindingChangedMessage = "1Panel 绑定或列表版本已变化，请刷新后重新选择目标。"

func writeOnePanelBindingChanged(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": onePanelBindingChangedCode, "message": onePanelBindingChangedMessage})
}

type onePanelScopedPage[T any] struct {
	onepanel.Page[T]
	BindingRevision string `json:"bindingRevision"`
}

func (s *Server) handleOnePanelTest(w http.ResponseWriter, r *http.Request) {
	client := s.onePanelClientForHost(w, r)
	if client == nil {
		return
	}
	info, err := client.Check(r.Context())
	if err != nil {
		writeOnePanelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OK bool `json:"ok"`
		onepanel.SystemInfo
	}{true, info})
}

func (s *Server) handleOnePanelApps(w http.ResponseWriter, r *http.Request) {
	session := s.onePanelSessionForHost(w, r)
	if session == nil {
		return
	}
	page, ok := onePanelRequestedPage(w, r)
	if !ok {
		return
	}
	apps, err := session.client.ListApps(r.Context(), page)
	if err != nil {
		writeOnePanelError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, onePanelScopedPage[onepanel.App]{apps, session.revision})
}

func (s *Server) handleOnePanelWebsites(w http.ResponseWriter, r *http.Request) {
	session := s.onePanelSessionForHost(w, r)
	if session == nil {
		return
	}
	page, ok := onePanelRequestedPage(w, r)
	if !ok {
		return
	}
	websites, err := session.client.ListWebsites(r.Context(), page)
	if err != nil {
		writeOnePanelError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, struct {
		onepanel.WebsitePage
		BindingRevision string `json:"bindingRevision"`
	}{websites, session.revision})
}

func (s *Server) handleOnePanelBindings(w http.ResponseWriter, r *http.Request) {
	client := s.onePanelClientForHost(w, r)
	if client == nil {
		return
	}
	websiteID, err := strconv.ParseUint(r.PathValue("websiteID"), 10, 64)
	if err != nil || websiteID == 0 {
		writeError(w, http.StatusBadRequest, "站点 ID 无效。")
		return
	}
	items, err := client.ListBindings(r.Context(), websiteID)
	if err != nil {
		writeOnePanelError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, struct {
		Items []onepanel.Binding `json:"items"`
	}{Items: items})
}

func onePanelRequestedPage(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw := r.URL.Query().Get("page")
	if raw == "" {
		return 1, true
	}
	page, err := strconv.Atoi(raw)
	if err != nil || page < 1 || page > 10000 {
		writeError(w, http.StatusBadRequest, "页码必须是 1 到 10000 之间的整数。")
		return 0, false
	}
	return page, true
}

func writeOnePanelError(w http.ResponseWriter, err error) {
	status, code, message := http.StatusBadGateway, "one_panel_response", "1Panel 返回了无法使用的结果，请检查面板的 API 状态。"
	switch {
	case errors.Is(err, onepanel.ErrQuery):
		status, code, message = http.StatusBadRequest, "one_panel_query", "1Panel 查询参数无效。"
	case errors.Is(err, onepanel.ErrTarget):
		status, code, message = http.StatusConflict, "one_panel_target", "1Panel 目标不存在、已变化或无法安全识别，请刷新列表。"
	case errors.Is(err, onepanel.ErrAuth):
		code, message = "one_panel_auth", "1Panel 拒绝 API 鉴权，请检查密钥、来源 IP 白名单和两端时间。"
	case errors.Is(err, onepanel.ErrTimeout):
		status, code, message = http.StatusGatewayTimeout, "one_panel_timeout", "1Panel 请求超时，请检查面板和主控之间的连接。"
	case errors.Is(err, onepanel.ErrNetwork):
		code, message = "one_panel_network", "无法连接 1Panel，请检查地址、网络和 HTTPS 证书。"
	case errors.Is(err, onepanel.ErrRoute):
		code, message = "one_panel_route", "1Panel API 路径不可用，请检查面板地址和所选 API 代际。"
	}
	writeJSON(w, status, map[string]any{"ok": false, "error": code, "message": message})
}
