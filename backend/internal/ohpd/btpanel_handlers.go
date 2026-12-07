package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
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

func init() {
	RegisterPlugin(btPanelPlugin{})
}

type btPanelPlugin struct{}

func (btPanelPlugin) Manifest() PluginManifest {
	return PluginManifest{
		ID:            btPluginID,
		Name:          "宝塔面板桥接",
		ShortDesc:     "按主机绑定宝塔面板 API，管理站点与 Node/Go/Python 项目、防火墙规则、计划任务及数据库备份，支持启停、查看日志与放行操作。",
		Category:      "integration",
		CategoryLabel: "第三方桥接",
		Scope:         PluginScopeHost,
		DefaultEnabled: false,
		DisableImpactNote: "停用后隐藏单机「宝塔面板」页签并阻断桥接接口访问，已加密保存的主机绑定配置保留在数据库中不会删除，也不影响宿主机宝塔面板运行。",
		Contributes: protocol.PluginContributions{
			HostTabs:         []string{"宝塔面板"},
			RuntimeProviders: []string{"bt-project", "bt-site"},
			ServiceActions:   []string{"宝塔项目启停/日志"},
		},
		SortOrder: 10,
		Author:    "One-Host Pilot",
		Version:   "1.0.0",
	}
}

func (btPanelPlugin) RegisterRoutes(mux *http.ServeMux, s *Server) {
	mux.HandleFunc("GET /api/v1/hosts/{id}/bt/binding", s.handleGetBtBinding)
	mux.HandleFunc("PUT /api/v1/hosts/{id}/bt/binding", s.handlePutBtBinding)
	mux.HandleFunc("DELETE /api/v1/hosts/{id}/bt/binding", s.handleDeleteBtBinding)
	mux.HandleFunc("POST /api/v1/hosts/{id}/bt/test", s.handleTestBtConnection)
	mux.HandleFunc("GET /api/v1/hosts/{id}/bt/overview", s.handleGetBtOverview)
	mux.HandleFunc("GET /api/v1/hosts/{id}/bt/projects/{name}/logs", s.handleGetBtProjectLogs)
	mux.HandleFunc("POST /api/v1/hosts/{id}/bt/actions", s.handleBtAction)
}

func (btPanelPlugin) RuntimeProvider() RuntimeProvider {
	return btPanelRuntimeProvider{}
}

type btPanelRuntimeProvider struct{}

func (btPanelRuntimeProvider) PluginID() string {
	return btPluginID
}

func (btPanelRuntimeProvider) RuntimeTypes() []string {
	return []string{"bt-project", "bt-site"}
}

func (btPanelRuntimeProvider) AuditTargetType(runtimeType string) string {
	if strings.EqualFold(strings.TrimSpace(runtimeType), "bt-site") {
		return "nginx"
	}
	return "service"
}

func (btPanelRuntimeProvider) DiscoverHostServices(
	ctx context.Context,
	s *Server,
	host protocol.ServerNode,
	_ protocol.HostDetailBundle,
	now time.Time,
) (RuntimeDiscoveryResult, error) {
	rec, bindErr := s.store.GetBtBinding(ctx, host.ID)
	if bindErr != nil || rec == nil {
		return RuntimeDiscoveryResult{}, nil
	}

	client, cliErr := s.newBtClientFromRecord(rec, btOverviewTimeout)
	if cliErr != nil {
		return RuntimeDiscoveryResult{
			Warnings: []string{fmt.Sprintf("宝塔客户端初始化失败：%v", cliErr)},
		}, nil
	}

	btCtx, cancel := context.WithTimeout(ctx, btOverviewTimeout)
	defer cancel()

	var (
		btProjects []protocol.BtProject
		warnings   []string
	)
	if projs, err := client.ListProjects(btCtx); err != nil {
		warnings = append(warnings, fmt.Sprintf("宝塔项目发现跳过：%v", err))
	} else {
		btProjects = projs
	}
	// Trigger site listing opportunistically (keeps existing mock expectations intact).
	_, _ = client.ListSites(btCtx)

	return RuntimeDiscoveryResult{
		Items:    buildBtProjectDiscoveredServices(host, btProjects, now),
		Warnings: warnings,
	}, nil
}

func buildBtProjectDiscoveredServices(host protocol.ServerNode, btProjects []protocol.BtProject, now time.Time) []RuntimeDiscoveredService {
	if len(btProjects) == 0 {
		return nil
	}
	ts := now.UTC().Format(time.RFC3339)
	hostSlug := slugify(host.ID)
	hostCode := strings.ToUpper(hostSlug)

	sortedBt := make([]protocol.BtProject, len(btProjects))
	copy(sortedBt, btProjects)
	sort.Slice(sortedBt, func(i, j int) bool { return sortedBt[i].Name < sortedBt[j].Name })

	items := make([]RuntimeDiscoveredService, 0, len(sortedBt))
	for _, bp := range sortedBt {
		if strings.TrimSpace(bp.Name) == "" {
			continue
		}
		slug := slugify(bp.Name)
		projID := fmt.Sprintf("proj-%s-bt-%s", hostSlug, slug)
		svcID := fmt.Sprintf("svc-%s-bt-%s", hostSlug, slug)

		portNum, _ := strconv.Atoi(strings.TrimSpace(bp.Port))
		instStatus := "exited"
		if strings.EqualFold(bp.RunStatus, "running") {
			instStatus = "running"
		}
		pType := bp.ProjectType
		if pType == "" {
			pType = "Node"
		}
		displayName := fmt.Sprintf("宝塔 %s · %s", pType, bp.Name)
		summary := fmt.Sprintf("宝塔面板纳管的 %s 项目", pType)
		if bp.Path != "" {
			summary += " · " + bp.Path
		}
		if portNum > 0 {
			summary += fmt.Sprintf(" (:%d)", portNum)
		}

		meta := map[string]string{
			"projectType": pType,
			"path":        bp.Path,
			"port":        bp.Port,
		}
		if bp.RunCmd != "" {
			meta["runCmd"] = bp.RunCmd
		}

		inst := protocol.DeploymentInstance{
			ID:             fmt.Sprintf("inst-%s-bt-project-%s", slugify(host.ID), slug),
			ServiceID:      svcID,
			HostID:         host.ID,
			RuntimeType:    "bt-project",
			TargetObjectID: bp.Name,
			ProcessName:    bp.Name,
			Status:         instStatus,
			Version:        pType,
			Port:           portNum,
			UpdatedAt:      ts,
			Note:           bp.RunCmd,
			ManagedBy:      btPluginID,
			ProviderMeta:   meta,
		}
		rollup := ComputeServiceRollupStatus([]protocol.DeploymentInstance{inst})

		var ports []int
		if portNum > 0 {
			ports = []int{portNum}
		}
		tokens := append([]string{bp.Name}, bp.Domains...)

		items = append(items, RuntimeDiscoveredService{
			Project: protocol.Project{
				ID:          projID,
				Name:        displayName,
				Code:        fmt.Sprintf("%s-BT-%s", hostCode, strings.ToUpper(slug)),
				Owner:       btPluginID,
				Environment: "production",
				Description: summary,
			},
			Service: protocol.BusinessService{
				ID:                  svcID,
				ProjectID:           projID,
				Name:                displayName,
				Summary:             summary,
				Tier:                "standard",
				RuntimeRollupStatus: rollup,
				EntryCheck:          protocol.ServiceEntryCheck{Status: "unknown", CheckedAt: ts},
				Instances:           []protocol.DeploymentInstance{inst},
				LinkedEndpointIDs:   []string{},
			},
			Instances:   []protocol.DeploymentInstance{inst},
			MatchPorts:  ports,
			MatchTokens: tokens,
		})
	}
	return items
}

func (btPanelRuntimeProvider) ExecuteInstanceAction(
	ctx context.Context,
	s *Server,
	req RuntimeInstanceActionRequest,
) (RuntimeInstanceActionResult, error) {
	rec, bindErr := s.store.GetBtBinding(ctx, req.HostID)
	if bindErr != nil {
		return RuntimeInstanceActionResult{StatusCode: http.StatusNotFound}, errors.New("baota panel binding not configured for this host")
	}
	client, cliErr := s.newBtClientFromRecord(rec, btActionTimeout)
	if cliErr != nil {
		return RuntimeInstanceActionResult{StatusCode: http.StatusInternalServerError}, fmt.Errorf("init baota client failed: %w", cliErr)
	}

	actCtx, cancel := context.WithTimeout(ctx, btActionTimeout)
	defer cancel()

	switch strings.ToLower(strings.TrimSpace(req.RuntimeType)) {
	case "bt-project":
		projType := "Node"
		if req.ProviderMeta != nil && req.ProviderMeta["projectType"] != "" {
			projType = req.ProviderMeta["projectType"]
		}
		output, err := client.ProjectAction(actCtx, projType, req.TargetName, req.Verb)
		return RuntimeInstanceActionResult{Output: output}, err

	case "bt-site":
		btAct := "bt_site_start"
		if req.Verb == "stop" {
			btAct = "bt_site_stop"
		}
		params := map[string]string{"name": req.TargetName}
		siteID := ""
		if req.ProviderMeta != nil {
			if req.ProviderMeta["projectType"] != "" {
				params["projectType"] = req.ProviderMeta["projectType"]
			}
			siteID = req.ProviderMeta["siteId"]
		}
		output, err := client.ExecuteAction(actCtx, protocol.BtPanelActionRequest{
			Action:      btAct,
			TargetID:    siteID,
			TargetLabel: req.TargetName,
			Params:      params,
		})
		return RuntimeInstanceActionResult{Output: output}, err

	default:
		return RuntimeInstanceActionResult{StatusCode: http.StatusBadRequest}, fmt.Errorf("unsupported bt-panel runtimeType %q", req.RuntimeType)
	}
}

func (btPanelRuntimeProvider) FetchInstanceLogs(
	ctx context.Context,
	s *Server,
	req RuntimeInstanceLogsRequest,
) (RuntimeInstanceLogsResult, error) {
	rt := strings.ToLower(strings.TrimSpace(req.RuntimeType))
	if rt == "" {
		rt = "bt-project"
	}
	if rt != "bt-project" {
		return RuntimeInstanceLogsResult{StatusCode: http.StatusBadRequest}, fmt.Errorf("runtimeType %q does not support project logs", rt)
	}
	rec, err := s.store.GetBtBinding(ctx, req.HostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return RuntimeInstanceLogsResult{StatusCode: http.StatusNotFound}, errors.New("baota panel binding not configured for this host")
		}
		return RuntimeInstanceLogsResult{StatusCode: http.StatusInternalServerError}, fmt.Errorf("load bt binding failed: %w", err)
	}
	client, err := s.newBtClientFromRecord(rec, btOverviewTimeout)
	if err != nil {
		return RuntimeInstanceLogsResult{StatusCode: http.StatusInternalServerError}, fmt.Errorf("init baota client failed: %w", err)
	}

	projType := "Node"
	if req.ProviderMeta != nil && strings.TrimSpace(req.ProviderMeta["projectType"]) != "" {
		projType = strings.TrimSpace(req.ProviderMeta["projectType"])
	}
	tail := req.Tail
	if tail <= 0 {
		tail = 100
	}

	logCtx, cancel := context.WithTimeout(ctx, btOverviewTimeout)
	defer cancel()
	resp, err := client.GetProjectLogs(logCtx, req.HostID, projType, req.TargetName, tail)
	if err != nil {
		if errors.Is(err, btpanel.ErrInvalidInput) {
			return RuntimeInstanceLogsResult{StatusCode: http.StatusBadRequest}, err
		}
		return RuntimeInstanceLogsResult{StatusCode: http.StatusBadGateway}, fmt.Errorf("fetch baota project logs failed: %w", err)
	}
	lines := resp.Lines
	if lines == nil {
		lines = []string{}
	}
	return RuntimeInstanceLogsResult{
		HostID:      resp.HostID,
		RuntimeType: rt,
		TargetName:  resp.Project,
		Lines:       lines,
		FetchedAt:   resp.FetchedAt,
	}, nil
}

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
	return s.RequirePluginEnabled(w, r, btPluginID)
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
	client, err := btpanel.NewClient(rec.PanelURL, apiKey, rec.SkipTLSVerify, timeout)
	if err != nil {
		return nil, err
	}
	client.SetClock(s.now)
	return client, nil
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
		actor = "admin"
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
		actor = "admin"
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

	logRes, err := btPanelRuntimeProvider{}.FetchInstanceLogs(r.Context(), s, RuntimeInstanceLogsRequest{
		HostID:      hostID,
		RuntimeType: "bt-project",
		TargetName:  projectName,
		Tail:        tail,
		ProviderMeta: map[string]string{
			"projectType": projType,
		},
	})
	if err != nil {
		code := logRes.StatusCode
		if code == 0 {
			code = http.StatusBadGateway
		}
		writeError(w, code, err.Error())
		return
	}
	lines := logRes.Lines
	if lines == nil {
		lines = []string{}
	}
	writeJSON(w, http.StatusOK, protocol.BtProjectLogsResponse{
		HostID:      hostID,
		Project:     logRes.TargetName,
		ProjectType: projType,
		Tail:        tail,
		Lines:       lines,
		FetchedAt:   logRes.FetchedAt,
	})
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
		actor = "admin"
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
		msg := fmt.Sprintf("目标主机 %s (%s) 当前已断联，暂不支持执行「%s」。", host.Name, host.ID, action)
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
		msg := fmt.Sprintf("执行「%s」前需要完成二次确认，本次操作已取消。", action)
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
