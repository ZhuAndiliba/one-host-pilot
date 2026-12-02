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
	"sync"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

const (
	btPluginID          = "bt-panel"
	btOverviewTimeout   = 15 * time.Second
	btActionTimeout     = 20 * time.Second
	btEnrichTimeout     = 3 * time.Second
	btFwCacheTTL        = 5 * time.Minute
	btFwErrorBackoffTTL = 60 * time.Second
)

type btFirewallCacheEntry struct {
	remarks   map[string]string // normalized port -> ps remark
	expiresAt time.Time
}

type btFirewallRemarkCache struct {
	mu       sync.RWMutex
	entries  map[string]btFirewallCacheEntry
	inFlight map[string]bool
}

func newBtFirewallRemarkCache() *btFirewallRemarkCache {
	return &btFirewallRemarkCache{
		entries:  make(map[string]btFirewallCacheEntry),
		inFlight: make(map[string]bool),
	}
}

func (c *btFirewallRemarkCache) get(hostID string, now time.Time) (map[string]string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	ent, ok := c.entries[hostID]
	if !ok || now.After(ent.expiresAt) {
		return nil, false
	}
	return ent.remarks, true
}

// tryStartRefresh prevents concurrent stampedes on Baota when multiple tabs or
// polls hit /hosts/{id}/detail simultaneously on a cache miss.
func (c *btFirewallRemarkCache) tryStartRefresh(hostID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inFlight[hostID] {
		return false
	}
	c.inFlight[hostID] = true
	return true
}

func (c *btFirewallRemarkCache) finishRefresh(hostID string) {
	c.mu.Lock()
	delete(c.inFlight, hostID)
	c.mu.Unlock()
}

func (c *btFirewallRemarkCache) set(hostID string, rules []protocol.BtFirewallRule, now time.Time) {
	remarks := make(map[string]string, len(rules))
	for _, r := range rules {
		port := normalizeFirewallPortKey(r.Port)
		ps := strings.TrimSpace(r.PS)
		if port != "" && ps != "" {
			remarks[port] = ps
		}
	}
	c.mu.Lock()
	c.entries[hostID] = btFirewallCacheEntry{
		remarks:   remarks,
		expiresAt: now.Add(btFwCacheTTL),
	}
	c.mu.Unlock()
}

func (c *btFirewallRemarkCache) setErrorBackoff(hostID string, now time.Time) {
	c.mu.Lock()
	c.entries[hostID] = btFirewallCacheEntry{
		remarks:   map[string]string{},
		expiresAt: now.Add(btFwErrorBackoffTTL),
	}
	c.mu.Unlock()
}

func (c *btFirewallRemarkCache) invalidate(hostID string) {
	c.mu.Lock()
	delete(c.entries, hostID)
	c.mu.Unlock()
}

func normalizeFirewallPortKey(portProto string) string {
	p := strings.TrimSpace(strings.ToLower(portProto))
	if idx := strings.IndexByte(p, '/'); idx > 0 {
		p = p[:idx]
	}
	// Strip optional "(v6)" suffix from UFW formatting if ever present.
	if idx := strings.Index(p, " "); idx > 0 {
		p = p[:idx]
	}
	return strings.TrimSpace(p)
}

func (s *Server) btSecretKey() ([]byte, error) {
	if strings.TrimSpace(s.cfg.SecretKeyHex) != "" {
		return btpanel.ParseSecretKey(s.cfg.SecretKeyHex)
	}
	return btpanel.LoadSecretKeyFromEnv()
}

func (s *Server) requireBtPluginEnabled(w http.ResponseWriter, r *http.Request) bool {
	enabled, err := s.store.IsPluginEnabled(r.Context(), btPluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify bt-panel plugin state")
		return false
	}
	if !enabled {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":       false,
			"error":    "plugin_disabled",
			"pluginId": btPluginID,
		})
		return false
	}
	return true
}

func (s *Server) newBtClientFromRecord(rec *BtBindingRecord, timeout time.Duration) (*btpanel.Client, error) {
	key, err := s.btSecretKey()
	if err != nil {
		return nil, err
	}
	apiKey, err := btpanel.DecryptAPIKey(key, rec.APIKeyEnc)
	if err != nil {
		return nil, err
	}
	return btpanel.NewClient(rec.PanelURL, apiKey, rec.SkipTLSVerify, timeout)
}

func (s *Server) handleGetBtBinding(w http.ResponseWriter, r *http.Request) {
	if !s.requireBtPluginEnabled(w, r) {
		return
	}

	hostID := strings.TrimSpace(r.PathValue("id"))
	if _, err := s.store.GetHost(r.Context(), hostID, s.now().UTC()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	rec, err := s.store.GetBtBinding(r.Context(), hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusOK, protocol.BtPanelBinding{
				HostID:     hostID,
				Bound:      false,
				LastStatus: "unknown",
			})
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load bt binding failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, rec.ToDTO())
}

func (s *Server) handlePutBtBinding(w http.ResponseWriter, r *http.Request) {
	if !s.requireBtPluginEnabled(w, r) {
		return
	}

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

	var req protocol.UpsertBtBindingRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	normalizedURL, err := btpanel.ValidatePanelURL(req.PanelURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	existing, getErr := s.store.GetBtBinding(r.Context(), hostID)
	if getErr != nil && !errors.Is(getErr, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load existing bt binding failed: %v", getErr))
		return
	}

	var (
		encKey    string
		maskedKey string
	)
	rawKey := strings.TrimSpace(req.APIKey)
	if rawKey != "" {
		secretKey, err := s.btSecretKey()
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("encryption key unavailable: %v", err))
			return
		}
		encKey, err = btpanel.EncryptAPIKey(secretKey, rawKey)
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("encrypt api key failed: %v", err))
			return
		}
		maskedKey = btpanel.MaskAPIKey(rawKey)
	} else if existing != nil {
		encKey = existing.APIKeyEnc
		maskedKey = existing.APIKeyMasked
	} else {
		writeError(w, http.StatusBadRequest, "apiKey is required when creating a new bt-panel binding")
		return
	}

	rec := BtBindingRecord{
		HostID:        hostID,
		PanelURL:      normalizedURL,
		APIKeyEnc:     encKey,
		APIKeyMasked:  maskedKey,
		SkipTLSVerify: req.SkipTLSVerify,
		LastStatus:    "unknown",
	}
	if existing != nil {
		rec.BtVersion = existing.BtVersion
		rec.LastStatus = existing.LastStatus
		rec.LastError = existing.LastError
		rec.LastCheckedAt = existing.LastCheckedAt
	}

	saved, err := s.store.UpsertBtBinding(r.Context(), rec, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save bt binding failed: %v", err))
		return
	}
	s.btFwCache.invalidate(hostID)

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "lin-admin"
	}
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		CreatedAt:       now,
		Actor:           actor,
		HostID:          host.ID,
		TargetType:      "host",
		TargetLabel:     fmt.Sprintf("宝塔面板 (%s)", normalizedURL),
		Action:          "bt_binding_save",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已保存主机 %s 的宝塔面板绑定配置（地址：%s，密钥：%s，AES-256-GCM 加密存储）。", host.ID, normalizedURL, maskedKey),
		ViaConfirmation: false,
	})

	writeJSON(w, http.StatusOK, saved.ToDTO())
}

func (s *Server) handleDeleteBtBinding(w http.ResponseWriter, r *http.Request) {
	if !s.requireBtPluginEnabled(w, r) {
		return
	}

	hostID := strings.TrimSpace(r.PathValue("id"))
	now := s.now().UTC()

	if _, err := s.store.GetHost(r.Context(), hostID, now); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	var body struct {
		Actor string `json:"actor"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	}

	err := s.store.DeleteBtBinding(r.Context(), hostID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("delete bt binding failed: %v", err))
		return
	}
	s.btFwCache.invalidate(hostID)

	actor := strings.TrimSpace(body.Actor)
	if actor == "" {
		actor = "lin-admin"
	}
	_, _ = s.store.AppendAuditLog(r.Context(), AuditLogInput{
		CreatedAt:       now,
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     "宝塔面板绑定",
		Action:          "bt_binding_delete",
		Result:          protocol.AuditResultSuccess,
		Detail:          fmt.Sprintf("已解除主机 %s 的宝塔面板 API 绑定配置（宿主机宝塔服务不受影响）。", hostID),
		ViaConfirmation: true,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"hostId": hostID,
	})
}

func (s *Server) handleTestBtConnection(w http.ResponseWriter, r *http.Request) {
	if !s.requireBtPluginEnabled(w, r) {
		return
	}

	hostID := strings.TrimSpace(r.PathValue("id"))
	now := s.now().UTC()

	if _, err := s.store.GetHost(r.Context(), hostID, now); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	var req protocol.BtTestConnectionRequest
	if r.Body != nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}

	existing, err := s.store.GetBtBinding(r.Context(), hostID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load bt binding failed: %v", err))
		return
	}

	panelURL := strings.TrimSpace(req.PanelURL)
	if panelURL == "" && existing != nil {
		panelURL = existing.PanelURL
	}
	if panelURL == "" {
		writeError(w, http.StatusBadRequest, "panelUrl is required (or bind host first)")
		return
	}

	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" && existing != nil {
		secretKey, keyErr := s.btSecretKey()
		if keyErr != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("encryption key unavailable: %v", keyErr))
			return
		}
		dec, decErr := btpanel.DecryptAPIKey(secretKey, existing.APIKeyEnc)
		if decErr != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("decrypt stored api key failed: %v", decErr))
			return
		}
		apiKey = dec
	}
	if apiKey == "" {
		writeError(w, http.StatusBadRequest, "apiKey is required")
		return
	}

	skipTLS := false
	if existing != nil {
		skipTLS = existing.SkipTLSVerify
	}
	if req.SkipTLSVerify != nil {
		skipTLS = *req.SkipTLSVerify
	}

	client, err := btpanel.NewClient(panelURL, apiKey, skipTLS, btOverviewTimeout)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	testCtx, cancel := context.WithTimeout(r.Context(), btOverviewTimeout)
	defer cancel()
	sysInfo, callErr := client.GetSystemTotal(testCtx)

	checkedAt := s.now().UTC()
	if callErr != nil {
		if existing != nil {
			_ = s.store.UpdateBtBindingStatus(r.Context(), hostID, "", "error", callErr.Error(), checkedAt)
		}
		writeJSON(w, http.StatusOK, protocol.BtTestConnectionResponse{
			OK:        false,
			Message:   fmt.Sprintf("连接宝塔面板失败：%v", callErr),
			CheckedAt: checkedAt.Format(time.RFC3339),
		})
		return
	}

	if existing != nil {
		_ = s.store.UpdateBtBindingStatus(r.Context(), hostID, sysInfo.Version, "ok", "", checkedAt)
	}
	writeJSON(w, http.StatusOK, protocol.BtTestConnectionResponse{
		OK:        true,
		BtVersion: sysInfo.Version,
		System:    sysInfo.System,
		Message:   fmt.Sprintf("连接成功（宝塔版本 %s · %s）", sysInfo.Version, sysInfo.System),
		CheckedAt: checkedAt.Format(time.RFC3339),
	})
}

func (s *Server) handleGetBtOverview(w http.ResponseWriter, r *http.Request) {
	if !s.requireBtPluginEnabled(w, r) {
		return
	}

	hostID := strings.TrimSpace(r.PathValue("id"))
	now := s.now().UTC()

	if _, err := s.store.GetHost(r.Context(), hostID, now); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	rec, err := s.store.GetBtBinding(r.Context(), hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "baota panel binding not configured for this host")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load bt binding failed: %v", err))
		return
	}

	client, err := s.newBtClientFromRecord(rec, btOverviewTimeout)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("init baota client failed: %v", err))
		return
	}

	fetchCtx, cancel := context.WithTimeout(r.Context(), btOverviewTimeout)
	defer cancel()
	overview, err := client.FetchOverview(fetchCtx, rec.ToDTO())
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("fetch baota overview failed: %v", err))
		return
	}

	checkedAt := s.now().UTC()
	if overview.System != nil {
		overview.Binding.LastStatus = "ok"
		overview.Binding.LastError = ""
		overview.Binding.LastCheckedAt = checkedAt.Format(time.RFC3339)
		_ = s.store.UpdateBtBindingStatus(r.Context(), hostID, overview.System.Version, "ok", "", checkedAt)
	} else if len(overview.Warnings) > 0 {
		overview.Binding.LastStatus = "error"
		overview.Binding.LastError = overview.Warnings[0]
		overview.Binding.LastCheckedAt = checkedAt.Format(time.RFC3339)
		_ = s.store.UpdateBtBindingStatus(r.Context(), hostID, "", "error", overview.Warnings[0], checkedAt)
	}

	if len(overview.FirewallRules) > 0 {
		s.btFwCache.set(hostID, overview.FirewallRules, checkedAt)
	}

	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleGetBtProjectLogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireBtPluginEnabled(w, r) {
		return
	}

	hostID := strings.TrimSpace(r.PathValue("id"))
	projectName := strings.TrimSpace(r.PathValue("name"))
	if projectName == "" {
		writeError(w, http.StatusBadRequest, "project name is required")
		return
	}

	if _, err := s.store.GetHost(r.Context(), hostID, s.now().UTC()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	rec, err := s.store.GetBtBinding(r.Context(), hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "baota panel binding not configured for this host")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load bt binding failed: %v", err))
		return
	}

	client, err := s.newBtClientFromRecord(rec, btOverviewTimeout)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("init baota client failed: %v", err))
		return
	}

	projType := strings.TrimSpace(r.URL.Query().Get("type"))
	if projType == "" {
		projType = "Node"
	}
	tail := 100
	if rawTail := strings.TrimSpace(r.URL.Query().Get("tail")); rawTail != "" {
		if n, parseErr := strconv.Atoi(rawTail); parseErr == nil {
			tail = n
		}
	}

	logCtx, cancel := context.WithTimeout(r.Context(), btOverviewTimeout)
	defer cancel()
	resp, err := client.GetProjectLogs(logCtx, hostID, projType, projectName, tail)
	if err != nil {
		if errors.Is(err, btpanel.ErrInvalidInput) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, fmt.Sprintf("fetch baota project logs failed: %v", err))
		return
	}
	if resp.Lines == nil {
		resp.Lines = []string{}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleBtAction(w http.ResponseWriter, r *http.Request) {
	if !s.requireBtPluginEnabled(w, r) {
		return
	}

	_, _ = s.SweepNow(r.Context())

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

	var req protocol.BtPanelActionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		writeError(w, http.StatusBadRequest, "action is required")
		return
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "lin-admin"
	}
	targetLabel := strings.TrimSpace(req.TargetLabel)
	if targetLabel == "" {
		targetLabel = strings.TrimSpace(req.TargetID)
	}
	if targetLabel == "" {
		targetLabel = action
	}
	targetType := btActionAuditTargetType(action)

	// Guardrail 1: disconnected host -> HTTP 409 + blocked audit entry.
	if host.ProbeStatus == protocol.ProbeStatusDisconnected {
		msg := fmt.Sprintf("目标主机 %s (%s) 当前处于探针断联状态，内核闸门已拦截宝塔面板操作「%s」。", host.Name, host.ID, action)
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       now,
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      targetType,
			TargetLabel:     targetLabel,
			Action:          action,
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: req.ViaConfirmation,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write blocked audit log failed: %v", err))
			return
		}
		writeJSON(w, http.StatusConflict, protocol.BtPanelActionResponse{
			OK:       false,
			Result:   protocol.AuditResultBlocked,
			Message:  msg,
			AuditLog: auditEntry,
		})
		return
	}

	// Guardrail 2: confirmation gate -> HTTP 400 + blocked audit entry.
	if !req.ViaConfirmation {
		msg := fmt.Sprintf("宝塔面板操作「%s」未携带内核确认标记（viaConfirmation=true），已被确认闸门拦截。", action)
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       now,
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      targetType,
			TargetLabel:     targetLabel,
			Action:          action,
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: false,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write blocked audit log failed: %v", err))
			return
		}
		writeJSON(w, http.StatusBadRequest, protocol.BtPanelActionResponse{
			OK:       false,
			Result:   protocol.AuditResultBlocked,
			Message:  msg,
			AuditLog: auditEntry,
		})
		return
	}

	rec, err := s.store.GetBtBinding(r.Context(), hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "baota panel binding not configured for this host")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load bt binding failed: %v", err))
		return
	}

	client, err := s.newBtClientFromRecord(rec, btActionTimeout)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("init baota client failed: %v", err))
		return
	}

	actCtx, cancel := context.WithTimeout(r.Context(), btActionTimeout)
	defer cancel()
	out, execErr := client.ExecuteAction(actCtx, req)
	if execErr != nil {
		statusCode := http.StatusBadGateway
		auditResult := protocol.AuditResultFailed
		if errors.Is(execErr, btpanel.ErrInvalidInput) || errors.Is(execErr, btpanel.ErrUnsupportedAction) {
			statusCode = http.StatusBadRequest
			auditResult = protocol.AuditResultBlocked
		}
		msg := fmt.Sprintf("宝塔操作「%s」失败：%v", action, execErr)
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       s.now().UTC(),
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      targetType,
			TargetLabel:     targetLabel,
			Action:          action,
			Result:          auditResult,
			Detail:          msg,
			ViaConfirmation: true,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write failed bt audit log: %v", err))
			return
		}
		writeJSON(w, statusCode, protocol.BtPanelActionResponse{
			OK:       false,
			Result:   auditResult,
			Message:  msg,
			Output:   out,
			AuditLog: auditEntry,
		})
		return
	}

	if action == "bt_firewall_add" || action == "bt_firewall_del" {
		s.btFwCache.invalidate(hostID)
	}

	detail := fmt.Sprintf("已通过宝塔面板桥接完成操作「%s」（目标：%s，主机：%s）。", action, targetLabel, host.ID)
	if out != "" {
		detail += " 响应：" + truncateString(out, 256)
	}
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		detail += " 原因：" + reason
	}

	auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		CreatedAt:       s.now().UTC(),
		Actor:           actor,
		HostID:          host.ID,
		TargetType:      targetType,
		TargetLabel:     targetLabel,
		Action:          action,
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: true,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("write bt audit log failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, protocol.BtPanelActionResponse{
		OK:       true,
		Result:   protocol.AuditResultSuccess,
		Message:  detail,
		Output:   out,
		AuditLog: auditEntry,
	})
}

func btActionAuditTargetType(action string) string {
	switch action {
	case "bt_site_start", "bt_site_stop":
		return "nginx"
	case "bt_firewall_add", "bt_firewall_del":
		return "firewall"
	default:
		return "host"
	}
}

// enrichFirewallRemarksFromBt opportunistically enriches empty UFW/firewall rule
// comments with cached Baota Chinese `ps` remarks (2s timeout, 30s TTL cache).
// Never fails or slows down GET /api/v1/hosts/{id}/detail if Baota is unreachable.
func (s *Server) enrichFirewallRemarksFromBt(ctx context.Context, hostID string, bundle *protocol.HostDetailBundle) {
	if bundle == nil || len(bundle.FirewallRules) == 0 {
		return
	}
	hasEmptyComment := false
	for _, r := range bundle.FirewallRules {
		if strings.TrimSpace(r.Comment) == "" {
			hasEmptyComment = true
			break
		}
	}
	if !hasEmptyComment {
		return
	}

	enabled, err := s.store.IsPluginEnabled(ctx, btPluginID)
	if err != nil || !enabled {
		return
	}

	now := s.now().UTC()
	remarks, ok := s.btFwCache.get(hostID, now)
	if !ok {
		if !s.btFwCache.tryStartRefresh(hostID) {
			return
		}
		defer s.btFwCache.finishRefresh(hostID)

		// Re-check cache in case another goroutine just populated it.
		if cached, hit := s.btFwCache.get(hostID, s.now().UTC()); hit {
			remarks = cached
		} else {
			rec, err := s.store.GetBtBinding(ctx, hostID)
			if err != nil {
				return
			}
			// Never poll Baota in the background when the binding is in error state
			// (e.g. wrong API key or IP lockout); require explicit user test/refresh/save.
			if strings.EqualFold(strings.TrimSpace(rec.LastStatus), "error") {
				return
			}
			client, err := s.newBtClientFromRecord(rec, btEnrichTimeout)
			if err != nil {
				return
			}
			fetchCtx, cancel := context.WithTimeout(ctx, btEnrichTimeout)
			rules, fetchErr := client.ListFirewallRules(fetchCtx)
			cancel()
			if fetchErr != nil {
				s.btFwCache.setErrorBackoff(hostID, s.now().UTC())
				return
			}
			s.btFwCache.set(hostID, rules, s.now().UTC())
			remarks, _ = s.btFwCache.get(hostID, s.now().UTC())
		}
	}

	if len(remarks) == 0 {
		return
	}
	for i := range bundle.FirewallRules {
		if strings.TrimSpace(bundle.FirewallRules[i].Comment) != "" {
			continue
		}
		portKey := normalizeFirewallPortKey(bundle.FirewallRules[i].PortProto)
		if ps, found := remarks[portKey]; found {
			bundle.FirewallRules[i].Comment = ps
		}
	}
}
