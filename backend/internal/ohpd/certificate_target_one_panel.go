package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/onepanel"
	"one-host-pilot/backend/internal/protocol"
)

const (
	maxOnePanelTargetDescRunes = 200
	maxOnePanelOptionsPages    = 4
)

func init() {
	RegisterCertificateTargetDeployer(onePanelSiteDeployer{})
}

type onePanelSiteDeployer struct{}

func (onePanelSiteDeployer) TargetType() string {
	return protocol.CertDeployTargetTypeOnePanelSite
}

func normalizeOnePanelSiteConfig(raw json.RawMessage) (protocol.OnePanelSiteTargetConfig, error) {
	var cfg protocol.OnePanelSiteTargetConfig
	if len(bytesTrimSpace(raw)) == 0 {
		return cfg, fmt.Errorf("%w: 缺少 1Panel 网站证书部署配置", ErrInvalidTarget)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("%w: 1Panel 网站证书配置 JSON 无效: %v", ErrInvalidTarget, err)
	}

	mode := strings.ToLower(strings.TrimSpace(cfg.DeployMode))
	cfg.DeployMode = mode

	desc := strings.TrimSpace(cfg.Description)
	if strings.ContainsFunc(desc, unicode.IsControl) {
		return cfg, fmt.Errorf("%w: 证书备注不能包含控制字符", ErrInvalidTarget)
	}
	if len([]rune(desc)) > maxOnePanelTargetDescRunes {
		return cfg, fmt.Errorf("%w: 证书备注不能超过 %d 个字符", ErrInvalidTarget, maxOnePanelTargetDescRunes)
	}
	cfg.Description = desc

	switch mode {
	case protocol.CertOnePanelDeployModeSSLID:
		if cfg.SSLID == 0 || cfg.SSLID > 1<<63-1 {
			return cfg, fmt.Errorf("%w: 按已有证书覆盖模式必须指定有效的 1Panel 证书 ID（sslId > 0）", ErrInvalidTarget)
		}
		cfg.SSLPrimaryDomain = clampRunes(strings.TrimSpace(cfg.SSLPrimaryDomain), 255)
		cfg.WebsiteID = 0
		cfg.WebsiteName = ""
	case protocol.CertOnePanelDeployModeWebsiteID:
		if cfg.WebsiteID == 0 || cfg.WebsiteID > 1<<63-1 {
			return cfg, fmt.Errorf("%w: 按网站绑定上传模式必须指定有效的 1Panel 网站 ID（websiteId > 0）", ErrInvalidTarget)
		}
		cfg.WebsiteName = clampRunes(strings.TrimSpace(cfg.WebsiteName), 255)
		cfg.SSLID = 0
		cfg.SSLPrimaryDomain = ""
	default:
		return cfg, fmt.Errorf("%w: 不支持的 1Panel 部署模式 %q（仅支持 ssl_id 或 website_id）", ErrInvalidTarget, cfg.DeployMode)
	}

	return cfg, nil
}

func clampRunes(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen])
}

func (onePanelSiteDeployer) ValidateConfig(
	_ context.Context,
	_ *Server,
	_ string,
	rawConfig json.RawMessage,
	existingRawConfig json.RawMessage,
) (CertificateTargetValidationResult, error) {
	cfg, err := normalizeOnePanelSiteConfig(rawConfig)
	if err != nil {
		return CertificateTargetValidationResult{}, err
	}

	destChanged := false
	if len(bytesTrimSpace(existingRawConfig)) > 0 {
		if prev, pErr := normalizeOnePanelSiteConfig(existingRawConfig); pErr == nil {
			destChanged = prev.DeployMode != cfg.DeployMode ||
				prev.SSLID != cfg.SSLID ||
				prev.WebsiteID != cfg.WebsiteID
		} else {
			destChanged = true
		}
	}

	normalized, err := json.Marshal(cfg)
	if err != nil {
		return CertificateTargetValidationResult{}, fmt.Errorf("序列化 1Panel 目标配置失败: %w", err)
	}

	var detail string
	if cfg.DeployMode == protocol.CertOnePanelDeployModeSSLID {
		detail = fmt.Sprintf("deployMode=ssl_id, sslId=%d", cfg.SSLID)
	} else {
		detail = fmt.Sprintf("deployMode=website_id, websiteId=%d", cfg.WebsiteID)
	}

	return CertificateTargetValidationResult{
		NormalizedConfig:     normalized,
		RequiresConfirmation: false,
		AuditDetail:          detail,
		DestinationChanged:   destChanged,
	}, nil
}

type onePanelLoadedClient struct {
	client     *onepanel.Client
	apiVersion string
	revision   string
	apiKey     string
}

func (s *Server) loadOnePanelHostClient(ctx context.Context, hostID string) (*onePanelLoadedClient, bool, error) {
	rec, err := s.store.GetPluginSetting(ctx, onePanelPluginID, hostID)
	if errors.Is(err, ErrNotFound) || (err == nil && (rec == nil || strings.TrimSpace(rec.SecretsEnc["apiKey"]) == "")) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("无法读取该主机的 1Panel 连接配置")
	}
	key, err := s.btSecretKey()
	if err != nil {
		return nil, true, fmt.Errorf("控制面未配置有效的凭据加密密钥")
	}
	apiKey, err := btpanel.DecryptAPIKey(key, rec.SecretsEnc["apiKey"])
	if err != nil {
		return nil, true, fmt.Errorf("无法解密该主机的 1Panel API 密钥，请重新保存")
	}
	apiVersion := onePanelAPIVersion(rec)
	client, err := onepanel.NewClient(rec.Config["panelUrl"], apiVersion, apiKey, rec.Config["keyId"], s.now)
	if err != nil {
		switch {
		case errors.Is(err, onepanel.ErrVersion):
			return nil, true, fmt.Errorf("该主机的 1Panel API 代际无效，请在 1Panel 设置中选择 v1 或 v2")
		case errors.Is(err, onepanel.ErrAddress):
			return nil, true, fmt.Errorf("该主机的 1Panel 面板地址无效，请检查 HTTP/HTTPS 源地址配置")
		default:
			return nil, true, fmt.Errorf("该主机的 1Panel API 密钥或 Key ID 格式无效")
		}
	}
	return &onePanelLoadedClient{
		client:     client,
		apiVersion: apiVersion,
		revision:   onePanelBindingRevision(hostID, rec),
		apiKey:     apiKey,
	}, true, nil
}

func scrubOnePanelSecrets(text, apiKey, privkeyPEM string) string {
	out := scrubPrivateKeyMaterial(text, privkeyPEM)
	if trimmedKey := strings.TrimSpace(apiKey); trimmedKey != "" {
		out = strings.ReplaceAll(out, trimmedKey, "[REDACTED]")
	}
	return out
}

func (onePanelSiteDeployer) Deploy(
	ctx context.Context,
	s *Server,
	host *protocol.ServerNode,
	target CertificateDeployTargetRecord,
	bundle DecryptedCertificateBundle,
) (CertificateDeployResult, error) {
	cfg, err := normalizeOnePanelSiteConfig(target.ConfigJSON)
	if err != nil {
		return CertificateDeployResult{}, err
	}

	// Guardrail: enforce one-panel plugin enabled before reading credentials or
	// making any network requests.
	enabled, err := s.store.IsPluginEnabled(ctx, onePanelPluginID)
	if err != nil {
		return CertificateDeployResult{}, fmt.Errorf("检查 1Panel 插件状态失败: %w", err)
	}
	if !enabled {
		return CertificateDeployResult{}, &CertDeployBlockedError{
			PluginID: onePanelPluginID,
			Status:   protocol.CertDeployTargetStatusFailed,
			HTTPCode: http.StatusForbidden,
			Message:  fmt.Sprintf("插件「1Panel」当前已停用，已拦截向主机「%s」的 1Panel 网站下发证书。", host.Name),
		}
	}

	loaded, configured, err := s.loadOnePanelHostClient(ctx, host.ID)
	if err != nil {
		return CertificateDeployResult{}, err
	}
	if !configured || loaded == nil {
		return CertificateDeployResult{}, fmt.Errorf("%w: 主机「%s」尚未配置 1Panel 面板地址、API 代际与密钥，请先在主机详情「1Panel」页签保存凭据", ErrInvalidTarget, host.Name)
	}

	// Reuse the shared 1Panel write dispatch gate so certificate writes serialize
	// cleanly with plugin toggle, host rebind, and other 1Panel mutations, and
	// re-verify plugin enabled, binding revision, and host online right before write.
	guarded := loaded.client.WithWriteGuard(func(guardCtx context.Context) (func(), error) {
		release, ok := s.onePanelDispatch.beginHost(host.ID, true)
		if !ok {
			return nil, errOnePanelBusy
		}
		if err := s.verifyOnePanelDispatchBinding(guardCtx, host.ID, loaded.revision); err != nil {
			release()
			return nil, err
		}
		if err := s.verifyOnePanelDispatchHost(guardCtx, host.ID); err != nil {
			release()
			return nil, err
		}
		return release, nil
	})

	var opErr error
	var summary, output string
	switch cfg.DeployMode {
	case protocol.CertOnePanelDeployModeSSLID:
		opErr = guarded.UploadWebsiteSSL(ctx, cfg.SSLID, bundle.FullchainPEM, bundle.PrivkeyPEM, cfg.Description)
		if opErr == nil {
			summary = fmt.Sprintf("已通过 1Panel %s 覆盖更新网站证书 #%d 并自动同步关联站点", loaded.apiVersion, cfg.SSLID)
			output = fmt.Sprintf("[one-panel:%s] POST /websites/ssl/upload (mode=paste, sslID=%d) succeeded; synced bound websites", loaded.apiVersion, cfg.SSLID)
		}
	case protocol.CertOnePanelDeployModeWebsiteID:
		opErr = guarded.BindWebsiteSSL(ctx, cfg.WebsiteID, bundle.FullchainPEM, bundle.PrivkeyPEM)
		if opErr == nil {
			siteLabel := fmt.Sprintf("#%d", cfg.WebsiteID)
			if cfg.WebsiteName != "" {
				siteLabel = fmt.Sprintf("#%d (%s)", cfg.WebsiteID, cfg.WebsiteName)
			}
			summary = fmt.Sprintf("已通过 1Panel %s 为网站 %s 绑定上传新证书并重载 HTTPS", loaded.apiVersion, siteLabel)
			output = fmt.Sprintf("[one-panel:%s] POST /websites/%d/https (enable=true, type=manual, importType=paste) succeeded", loaded.apiVersion, cfg.WebsiteID)
		}
	}

	if opErr != nil {
		return CertificateDeployResult{}, mapOnePanelCertDeployError(opErr, host.Name, loaded.apiKey, bundle.PrivkeyPEM)
	}

	return CertificateDeployResult{
		Summary: scrubOnePanelSecrets(summary, loaded.apiKey, bundle.PrivkeyPEM),
		Output:  scrubOnePanelSecrets(output, loaded.apiKey, bundle.PrivkeyPEM),
	}, nil
}

func mapOnePanelCertDeployError(err error, hostName, apiKey, privkeyPEM string) error {
	switch {
	case errors.Is(err, errOnePanelDisabled):
		return &CertDeployBlockedError{
			PluginID: onePanelPluginID,
			Status:   protocol.CertDeployTargetStatusFailed,
			HTTPCode: http.StatusForbidden,
			Message:  fmt.Sprintf("插件「1Panel」在下发提交前已停用，本次未向主机「%s」发起写入。", hostName),
		}
	case errors.Is(err, errOnePanelDisconnected):
		return &CertDeployBlockedError{
			Status:   protocol.CertDeployTargetStatusBlockedDisconnected,
			HTTPCode: http.StatusConflict,
			Message:  fmt.Sprintf("受管主机「%s」在提交 1Panel 证书下发前已断联，已依据断联写保护拦截并标记待补发。", hostName),
		}
	case errors.Is(err, errOnePanelBindingChanged):
		return &CertDeployBlockedError{
			Status:   protocol.CertDeployTargetStatusPendingRetry,
			HTTPCode: http.StatusConflict,
			Message:  onePanelBindingChangedMessage,
		}
	case errors.Is(err, errOnePanelBusy):
		return &CertDeployBlockedError{
			Status:   protocol.CertDeployTargetStatusPendingRetry,
			HTTPCode: http.StatusConflict,
			Message:  fmt.Sprintf("主机「%s」的 1Panel 当前正在执行其他写操作或变更接入配置，本次未提交证书下发，请稍后重试。", hostName),
		}
	case errors.Is(err, errOnePanelGuardUnavailable):
		return &CertDeployBlockedError{
			Status:   protocol.CertDeployTargetStatusPendingRetry,
			HTTPCode: http.StatusServiceUnavailable,
			Message:  "无法核实 1Panel 写门控条件，本次未向面板发起写入。",
		}
	case errors.Is(err, onepanel.ErrQuery):
		return fmt.Errorf("%w: 1Panel 网站证书下发参数无效", ErrInvalidTarget)
	case errors.Is(err, onepanel.ErrTarget):
		return errors.New("1Panel 中未找到指定的网站证书或目标已删除，请刷新列表重新选择")
	case errors.Is(err, onepanel.ErrAuth):
		return errors.New("1Panel 拒绝 API 鉴权，请检查该主机的密钥、Key ID、IP 白名单与两端时间")
	case errors.Is(err, onepanel.ErrRoute):
		return errors.New("1Panel 网站 SSL API 路径不可用，请检查面板地址与 API 代际（v1 / v2）")
	case errors.Is(err, onepanel.ErrTimeout):
		return errors.New("1Panel 网站证书下发请求超时，请到面板核对当前站点证书状态")
	case errors.Is(err, onepanel.ErrNetwork):
		return errors.New("无法连接该主机的 1Panel 面板地址，请检查网络连通性与 HTTPS 证书")
	default:
		clean := scrubOnePanelSecrets(err.Error(), apiKey, privkeyPEM)
		if errors.Is(err, onepanel.ErrResponse) {
			return errors.New("1Panel 网站证书接口返回异常响应，请检查面板状态或日志")
		}
		return errors.New("1Panel 网站证书下发失败：" + clean)
	}
}

// ============================================================================
// GET /api/v1/certificates/hosts/{hostId}/one-panel/options
// ============================================================================

func (s *Server) handleCertificateOnePanelHostOptions(w http.ResponseWriter, r *http.Request) {
	if !s.RequirePluginEnabled(w, r, certificatesPluginID) {
		return
	}
	if !s.RequirePluginEnabled(w, r, onePanelPluginID) {
		return
	}
	hostID := strings.TrimSpace(r.PathValue("hostId"))
	if err := validatePluginScopeHostID(hostID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	host, err := s.store.GetHost(r.Context(), hostID, s.now().UTC())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "未找到目标受管主机。")
			return
		}
		writeError(w, http.StatusInternalServerError, "无法读取目标受管主机。")
		return
	}

	loaded, configured, err := s.loadOnePanelHostClient(r.Context(), host.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !configured || loaded == nil {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, protocol.CertificateOnePanelHostOptionsResponse{
			HostID:        host.ID,
			HostName:      host.Name,
			PluginEnabled: true,
			Configured:    false,
			Websites:      []protocol.OnePanelWebsiteOption{},
			Certificates:  []protocol.OnePanelSSLCertMetadata{},
			Message:       fmt.Sprintf("主机「%s」尚未配置 1Panel 接入凭据，请先在主机详情「1Panel」页签保存面板地址、API 代际与密钥。", host.Name),
		})
		return
	}

	websites := make([]protocol.OnePanelWebsiteOption, 0)
	seenSites := make(map[uint64]struct{})
	openRestyNotDetected := false
	for page := 1; page <= maxOnePanelOptionsPages; page++ {
		sitePage, lErr := loaded.client.ListWebsites(r.Context(), page)
		if lErr != nil {
			writeOnePanelError(w, lErr)
			return
		}
		if page == 1 && sitePage.OpenRestyNotDetected {
			openRestyNotDetected = true
		}
		for _, site := range sitePage.Items {
			if _, dup := seenSites[site.ID]; dup {
				continue
			}
			seenSites[site.ID] = struct{}{}
			websites = append(websites, protocol.OnePanelWebsiteOption{
				ID:            site.ID,
				PrimaryDomain: site.PrimaryDomain,
				Alias:         site.Alias,
				Type:          site.Type,
				Status:        site.Status,
				Protocol:      site.Protocol,
			})
		}
		if int64(page*onepanel.PageSize) >= sitePage.Total || len(sitePage.Items) == 0 {
			break
		}
	}

	// List website SSL certificates extracting ONLY safe metadata — NEVER privateKey or pem.
	certs := make([]protocol.OnePanelSSLCertMetadata, 0)
	seenCerts := make(map[uint64]struct{})
	for page := 1; page <= maxOnePanelOptionsPages; page++ {
		sslPage, sErr := loaded.client.ListWebsiteSSLs(r.Context(), page)
		if sErr != nil {
			writeOnePanelError(w, sErr)
			return
		}
		for _, item := range sslPage.Items {
			if _, dup := seenCerts[item.ID]; dup {
				continue
			}
			seenCerts[item.ID] = struct{}{}
			domains := item.Domains
			if domains == nil {
				domains = []string{}
			}
			certs = append(certs, protocol.OnePanelSSLCertMetadata{
				ID:            item.ID,
				PrimaryDomain: item.PrimaryDomain,
				Domains:       domains,
				Provider:      item.Provider,
				Issuer:        item.Issuer,
				Organization:  item.Organization,
				Status:        item.Status,
				StartDate:     item.StartDate,
				ExpireDate:    item.ExpireDate,
				Description:   item.Description,
				AutoRenew:     item.AutoRenew,
			})
		}
		if int64(page*onepanel.PageSize) >= sslPage.Total || len(sslPage.Items) == 0 {
			break
		}
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, protocol.CertificateOnePanelHostOptionsResponse{
		HostID:               host.ID,
		HostName:             host.Name,
		PluginEnabled:        true,
		Configured:           true,
		APIVersion:           loaded.apiVersion,
		OpenRestyNotDetected: openRestyNotDetected,
		Websites:             websites,
		Certificates:         certs,
	})
}
