package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/protocol"
)

func init() {
	RegisterCertificateTargetDeployer(btPanelSiteDeployer{})
}

type btPanelSiteDeployer struct{}

func (btPanelSiteDeployer) TargetType() string {
	return protocol.CertDeployTargetTypeBtPanelSite
}

func normalizeBtPanelSiteConfig(raw json.RawMessage) (protocol.BtPanelSiteTargetConfig, error) {
	var cfg protocol.BtPanelSiteTargetConfig
	if len(bytesTrimSpace(raw)) == 0 {
		return cfg, fmt.Errorf("%w: 缺少宝塔面板站点部署配置", ErrInvalidTarget)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("%w: 宝塔面板站点配置 JSON 无效: %v", ErrInvalidTarget, err)
	}

	cleanName, err := btpanel.ValidateSiteName(cfg.SiteName)
	if err != nil {
		return cfg, fmt.Errorf("%w: 宝塔站点名称无效: %v", ErrInvalidTarget, err)
	}
	cfg.SiteName = cleanName

	if cfg.SiteID < 0 {
		return cfg, fmt.Errorf("%w: 宝塔站点 ID 不能为负数", ErrInvalidTarget)
	}

	cfg.ProjectType = strings.TrimSpace(cfg.ProjectType)
	if len([]rune(cfg.ProjectType)) > 64 {
		cfg.ProjectType = string([]rune(cfg.ProjectType)[:64])
	}

	siteType, err := btpanel.NormalizeSiteType(cfg.SiteType, cfg.ProjectType)
	if err != nil {
		return cfg, fmt.Errorf("%w: 宝塔站点类型无效（仅支持 classic 或 docker）", ErrInvalidTarget)
	}
	cfg.SiteType = siteType
	if cfg.ProjectType == "" && siteType == protocol.BtSiteTypeDocker {
		cfg.ProjectType = "Docker"
	}

	return cfg, nil
}

func (btPanelSiteDeployer) ValidateConfig(
	_ context.Context,
	_ *Server,
	_ string,
	rawConfig json.RawMessage,
	existingRawConfig json.RawMessage,
) (CertificateTargetValidationResult, error) {
	cfg, err := normalizeBtPanelSiteConfig(rawConfig)
	if err != nil {
		return CertificateTargetValidationResult{}, err
	}
	normBytes, err := json.Marshal(cfg)
	if err != nil {
		return CertificateTargetValidationResult{}, fmt.Errorf("marshal bt_panel_site config: %w", err)
	}

	destChanged := false
	if len(bytesTrimSpace(existingRawConfig)) > 0 {
		var prev protocol.BtPanelSiteTargetConfig
		if json.Unmarshal(existingRawConfig, &prev) == nil {
			if prev.SiteName != cfg.SiteName || prev.SiteType != cfg.SiteType || (cfg.SiteID > 0 && prev.SiteID > 0 && prev.SiteID != cfg.SiteID) {
				destChanged = true
			}
		}
	}

	detail := fmt.Sprintf("siteName=%s, siteType=%s", cfg.SiteName, cfg.SiteType)
	if cfg.SiteID > 0 {
		detail += fmt.Sprintf(", siteId=%d", cfg.SiteID)
	}
	if cfg.ProjectType != "" {
		detail += fmt.Sprintf(", projectType=%s", cfg.ProjectType)
	}

	return CertificateTargetValidationResult{
		NormalizedConfig:   normBytes,
		DestinationChanged: destChanged,
		AuditDetail:        detail,
	}, nil
}

func (btPanelSiteDeployer) Deploy(
	ctx context.Context,
	s *Server,
	host *protocol.ServerNode,
	target CertificateDeployTargetRecord,
	bundle DecryptedCertificateBundle,
) (CertificateDeployResult, error) {
	// Guardrail: enforce bt-panel companion plugin enabled state before any Baota API call.
	btEnabled, err := s.store.IsPluginEnabled(ctx, btPluginID)
	if err != nil {
		return CertificateDeployResult{}, fmt.Errorf("检查宝塔面板插件状态失败: %w", err)
	}
	if !btEnabled {
		return CertificateDeployResult{}, &CertDeployBlockedError{
			PluginID: btPluginID,
			Status:   protocol.CertDeployTargetStatusFailed,
			HTTPCode: http.StatusForbidden,
			Message:  "插件「宝塔面板桥接」(bt-panel) 当前已停用，已拦截向宝塔站点下发 SSL 证书。",
		}
	}

	cfg, err := normalizeBtPanelSiteConfig(target.ConfigJSON)
	if err != nil {
		return CertificateDeployResult{}, err
	}

	// Reuse target host's saved host_bt_bindings record (URL, SkipTLSVerify, encrypted API key).
	rec, err := s.store.GetBtBinding(ctx, host.ID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return CertificateDeployResult{}, fmt.Errorf("%w: 目标主机「%s」尚未配置宝塔面板绑定凭据，请先在单机「宝塔面板」页签完成接入", ErrInvalidTarget, host.Name)
		}
		return CertificateDeployResult{}, fmt.Errorf("读取主机宝塔绑定配置失败: %w", err)
	}

	client, err := s.newBtClientFromRecord(rec, btActionTimeout)
	if err != nil {
		return CertificateDeployResult{}, fmt.Errorf("初始化宝塔面板客户端失败: %w", err)
	}

	deployCtx, cancel := context.WithTimeout(ctx, btActionTimeout)
	defer cancel()

	res, deployErr := client.DeploySiteSSL(deployCtx, btpanel.DeploySiteSSLRequest{
		SiteName:     cfg.SiteName,
		SiteType:     cfg.SiteType,
		SiteID:       cfg.SiteID,
		ProjectType:  cfg.ProjectType,
		FullchainPEM: bundle.FullchainPEM,
		PrivkeyPEM:   bundle.PrivkeyPEM,
	})

	siteTypeLabel := "经典站点"
	if cfg.SiteType == protocol.BtSiteTypeDocker {
		siteTypeLabel = "13.x Docker 站点"
	}

	if deployErr != nil {
		cleanErrText := client.ScrubText(deployErr.Error(), bundle.PrivkeyPEM)
		cleanMsg := client.ScrubText(res.Message, bundle.PrivkeyPEM)
		output := fmt.Sprintf("[bt-panel] POST %s site=%s (%s) failed", res.Endpoint, cfg.SiteName, cfg.SiteType)
		if cleanMsg != "" {
			output += "\n" + cleanMsg
		}
		return CertificateDeployResult{
			Summary: fmt.Sprintf("宝塔%s「%s」SSL 证书下发失败", siteTypeLabel, cfg.SiteName),
			Output:  output,
		}, fmt.Errorf("宝塔面板网站 SSL 下发失败（%s · %s）：%s", siteTypeLabel, cfg.SiteName, cleanErrText)
	}

	cleanMsg := client.ScrubText(res.Message, bundle.PrivkeyPEM)
	summary := fmt.Sprintf("已通过宝塔 API (%s) 向%s「%s」部署网站 SSL 证书", res.Endpoint, siteTypeLabel, cfg.SiteName)
	output := fmt.Sprintf("[bt-panel] POST %s site=%s type=%s -> %s", res.Endpoint, cfg.SiteName, res.SiteType, cleanMsg)
	return CertificateDeployResult{
		Summary: summary,
		Output:  output,
	}, nil
}

// ============================================================================
// GET /api/v1/certificates/hosts/{hostId}/bt-panel/sites
// ============================================================================

func (s *Server) handleListCertificateHostBtPanelSites(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	if !s.RequirePluginEnabled(w, r, btPluginID) {
		return
	}

	hostID := strings.TrimSpace(r.PathValue("hostId"))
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
			writeJSON(w, http.StatusOK, protocol.CertificateHostBtPanelSitesPayload{
				HostID:        hostID,
				PluginEnabled: true,
				Bound:         false,
				Sites:         []protocol.CertificateBtPanelSiteOption{},
			})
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

	sites, err := client.ListSites(fetchCtx)
	if err != nil {
		writeError(w, http.StatusBadGateway, fmt.Sprintf("拉取宝塔站点列表失败：%s", client.ScrubText(err.Error())))
		return
	}

	options := make([]protocol.CertificateBtPanelSiteOption, 0, len(sites))
	for _, site := range sites {
		name := strings.TrimSpace(site.Name)
		if name == "" {
			continue
		}
		siteType := protocol.BtSiteTypeClassic
		if btpanel.IsDockerProjectType(site.ProjectType) {
			siteType = protocol.BtSiteTypeDocker
		}
		options = append(options, protocol.CertificateBtPanelSiteOption{
			ID:          site.ID,
			Name:        name,
			SiteType:    siteType,
			ProjectType: strings.TrimSpace(site.ProjectType),
			Status:      site.Status,
			Path:        site.Path,
			PS:          site.PS,
		})
	}

	writeJSON(w, http.StatusOK, protocol.CertificateHostBtPanelSitesPayload{
		HostID:        hostID,
		PluginEnabled: true,
		Bound:         true,
		PanelURL:      rec.PanelURL,
		BtVersion:     rec.BtVersion,
		Sites:         options,
	})
}
