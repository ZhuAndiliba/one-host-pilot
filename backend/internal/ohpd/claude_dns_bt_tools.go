package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"one-host-pilot/backend/internal/btpanel"
	"one-host-pilot/backend/internal/dnsprovider"
	"one-host-pilot/backend/internal/protocol"
)

// sanitizeApprovalArgsJSON strips private key / certificate PEM bodies before
// persisting tool arguments into claude_approvals or emitting approval SSE cards.
func sanitizeApprovalArgsJSON(toolName string, rawArgs json.RawMessage) string {
	if len(rawArgs) == 0 {
		return "{}"
	}
	if toolName != "bt_set_site_ssl" {
		return string(rawArgs)
	}
	var m map[string]any
	if err := json.Unmarshal(rawArgs, &m); err != nil {
		return "{}"
	}
	if kp, ok := m["keyPem"].(string); ok && strings.TrimSpace(kp) != "" {
		m["keyPem"] = fmt.Sprintf("[REDACTED_PRIVATE_KEY:%d_bytes]", len(kp))
	}
	if cp, ok := m["certPem"].(string); ok && strings.TrimSpace(cp) != "" {
		m["certPem"] = fmt.Sprintf("[PEM_CERT:%d_bytes]", len(cp))
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func (s *Server) lookupManagedDomain(ctx context.Context, domainID, domainName string, now time.Time) (*protocol.RegisteredDomain, error) {
	domainID = strings.TrimSpace(domainID)
	domainName = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domainName), "."))

	if domainID != "" {
		dom, err := s.store.GetRegisteredDomain(ctx, domainID, now)
		if err == nil && dom != nil {
			return dom, nil
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}

	if domainName == "" && domainID != "" {
		// Allow callers passing a domain name inside domainId as a convenience.
		domainName = strings.ToLower(strings.TrimSuffix(domainID, "."))
	}
	if domainName == "" {
		return nil, fmt.Errorf("请提供 domain（域名，如 example.com）或 domainId")
	}

	payload, err := s.store.ListDomains(ctx, now)
	if err != nil {
		return nil, err
	}
	for i := range payload.Domains {
		d := payload.Domains[i]
		if strings.EqualFold(strings.TrimSuffix(d.Domain, "."), domainName) || d.ID == domainID {
			return &d, nil
		}
	}
	return nil, fmt.Errorf("未找到已纳管的域名 %q（请先在「域名资产」中同步域名商）", domainName)
}

func (s *Server) lookupDomainRecordByIDOrProviderID(ctx context.Context, domainID, recordID string) (*protocol.DNSRecord, error) {
	recordID = strings.TrimSpace(recordID)
	if recordID == "" {
		return nil, errors.New("recordId 不能为空")
	}
	if rec, err := s.store.GetDomainDNSRecord(ctx, domainID, recordID); err == nil && rec != nil {
		return rec, nil
	}
	records, err := s.store.ListDomainDNSRecords(ctx, domainID)
	if err != nil {
		return nil, err
	}
	for i := range records {
		if records[i].ID == recordID || records[i].ProviderRecordID == recordID {
			cp := records[i]
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("未找到 DNS 记录 %q（请先调用 list_dns_records 获取最新 recordId）", recordID)
}

func (s *Server) bestEffortSyncDomainRecords(ctx context.Context, dom *protocol.RegisteredDomain, prov dnsprovider.Provider) {
	if dom == nil || prov == nil {
		return
	}
	syncCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	liveRecs, err := prov.ListRecords(syncCtx, dom.ProviderZoneID, dom.Domain)
	if err != nil {
		return
	}
	now := s.now().UTC()
	mapped := make([]protocol.DNSRecord, 0, len(liveRecs))
	for _, r := range liveRecs {
		mapped = append(mapped, toProtocolDNSRecord(dom.ID, r, now))
	}
	_, _ = s.store.ReplaceDomainDNSRecords(syncCtx, dom.ID, dom.Provider, mapped, now)
}

func (s *Server) executeClaudeDNSAndBaotaTool(
	ctx context.Context,
	spec ClaudeToolSpec,
	effectiveMode string,
	policy ClaudeHostPolicyRecord,
	hostID, hostName string,
	rawArgs json.RawMessage,
	execCtx ClaudeToolExecContext,
	now time.Time,
	recordAudit func(action string, result protocol.AuditResult, detail string, viaConfirm bool) string,
) (ClaudeToolExecResult, bool) {
	switch spec.Name {
	// =========================================================================
	// DNS Tools (5)
	// =========================================================================
	case "list_dns_records":
		var a struct {
			DomainID string `json:"domainId"`
			Domain   string `json:"domain"`
		}
		_ = json.Unmarshal(rawArgs, &a)

		dom, err := s.lookupManagedDomain(ctx, a.DomainID, a.Domain, now)
		if err != nil {
			return claudeToolErr(spec.Category, "", "全局域名管理", "查询 DNS 记录失败", err), true
		}

		records, err := s.store.ListDomainDNSRecords(ctx, dom.ID)
		if err != nil {
			return claudeToolErr(spec.Category, "", dom.Domain, "读取 DNS 记录失败", err), true
		}

		// If local cache is empty and provider client is available, try a live pull.
		if len(records) == 0 {
			if prov, _, errStatus, _ := s.resolveDomainProviderClient(ctx, dom); errStatus == 0 && prov != nil {
				s.bestEffortSyncDomainRecords(ctx, dom, prov)
				if refreshed, rerr := s.store.ListDomainDNSRecords(ctx, dom.ID); rerr == nil {
					records = refreshed
				}
			}
		}

		type dnsItem struct {
			ID               string `json:"id"`
			ProviderRecordID string `json:"providerRecordId,omitempty"`
			Type             string `json:"type"`
			Name             string `json:"name"`
			FQDN             string `json:"fqdn"`
			Value            string `json:"value"`
			TTL              int    `json:"ttl"`
			Proxied          *bool  `json:"proxied,omitempty"`
			Priority         *int   `json:"priority,omitempty"`
			Line             string `json:"line,omitempty"`
		}
		items := make([]dnsItem, 0, len(records))
		for _, r := range records {
			items = append(items, dnsItem{
				ID:               r.ID,
				ProviderRecordID: r.ProviderRecordID,
				Type:             r.Type,
				Name:             r.RR,
				FQDN:             r.FQDN,
				Value:            r.Content,
				TTL:              r.TTL,
				Proxied:          r.Proxied,
				Priority:         r.Priority,
				Line:             r.Line,
			})
		}
		return claudeToolJSON(spec.Category, "", dom.Domain,
			fmt.Sprintf("已查询 %s 的 %d 条 DNS 记录", dom.Domain, len(items)),
			map[string]any{
				"domainId": dom.ID,
				"domain":   dom.Domain,
				"provider": dom.Provider,
				"records":  items,
			},
		), true

	case "probe_endpoint":
		var a struct {
			FQDN       string `json:"fqdn"`
			EndpointID string `json:"endpointId"`
		}
		_ = json.Unmarshal(rawArgs, &a)

		var targetEP protocol.HostnameEndpoint
		var managed bool
		if epID := strings.TrimSpace(a.EndpointID); epID != "" {
			ep, err := s.store.GetHostnameEndpoint(ctx, epID, now)
			if err != nil {
				return claudeToolErr(spec.Category, "", epID, "加载域名端点失败", err), true
			}
			targetEP = *ep
			managed = true
		} else {
			fqdn := strings.TrimSpace(a.FQDN)
			fqdn = strings.TrimPrefix(fqdn, "https://")
			fqdn = strings.TrimPrefix(fqdn, "http://")
			if idx := strings.IndexAny(fqdn, "/:?#"); idx >= 0 {
				fqdn = fqdn[:idx]
			}
			fqdn = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(fqdn), "."))
			if fqdn == "" || strings.ContainsAny(fqdn, " \t\r\n") || !strings.Contains(fqdn, ".") {
				return claudeToolErr(spec.Category, "", "", "公网站点探测参数无效", errors.New("请提供有效的 fqdn（如 app.example.com）或 endpointId")), true
			}
			targetEP = protocol.HostnameEndpoint{FQDN: fqdn}
			if payload, err := s.store.ListDomains(ctx, now); err == nil {
				for _, ep := range payload.Endpoints {
					if strings.EqualFold(strings.TrimSuffix(ep.FQDN, "."), fqdn) {
						targetEP = ep
						managed = true
						break
					}
				}
			}
		}

		obs := s.endpointProber(ctx, targetEP, now)
		if managed && targetEP.ID != "" {
			_, _ = s.store.RecordEndpointObservation(ctx, obs, now)
		}
		return claudeToolJSON(spec.Category, "", targetEP.FQDN,
			fmt.Sprintf("已探测 %s（健康=%s, DNS=%s, TLS=%s）", targetEP.FQDN, obs.EndpointHealth, obs.DNSStatus, obs.TLSStatus),
			map[string]any{
				"fqdn":           targetEP.FQDN,
				"endpointId":     targetEP.ID,
				"dnsStatus":      obs.DNSStatus,
				"observedValue":  obs.ObservedValue,
				"dnsMatch":       obs.DNSMatch,
				"tlsStatus":      obs.TLSStatus,
				"tlsIssuer":      obs.TLSIssuer,
				"tlsDaysLeft":    obs.TLSDaysLeft,
				"httpStatus":     obs.HTTPStatus,
				"httpLatencyMs":  obs.HTTPLatencyMs,
				"endpointHealth": obs.EndpointHealth,
				"observedAt":     obs.ObservedAt.UTC().Format(time.RFC3339),
			},
		), true

	case "create_dns_record":
		var a struct {
			DomainID string `json:"domainId"`
			Domain   string `json:"domain"`
			Type     string `json:"type"`
			Name     string `json:"name"`
			Value    string `json:"value"`
			TTL      int    `json:"ttl"`
			Proxied  *bool  `json:"proxied"`
			Priority *int   `json:"priority"`
			Line     string `json:"line"`
			Reason   string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)

		dom, err := s.lookupManagedDomain(ctx, a.DomainID, a.Domain, now)
		if err != nil {
			return claudeToolErr(spec.Category, "", "全局域名管理", "新增 DNS 记录失败", err), true
		}
		prov, creds, errStatus, errMsg := s.resolveDomainProviderClient(ctx, dom)
		if errStatus != 0 {
			return claudeToolErr(spec.Category, "", dom.Domain, "新增 DNS 记录失败", errors.New(errMsg)), true
		}

		upsertReq := protocol.UpsertDNSRecordRequest{
			RR:       strings.TrimSpace(a.Name),
			Type:     strings.TrimSpace(a.Type),
			Content:  strings.TrimSpace(a.Value),
			TTL:      a.TTL,
			Proxied:  a.Proxied,
			Priority: a.Priority,
			Line:     strings.TrimSpace(a.Line),
		}
		rr, recType, ttl, valErr := validateUpsertDNSRecordRequest(&upsertReq, dom.Provider)
		if valErr != nil {
			return claudeToolErr(spec.Category, "", dom.Domain, "DNS 记录参数校验失败", valErr), true
		}
		fqdn := dnsprovider.BuildFQDN(rr, dom.Domain)
		summary := fmt.Sprintf("新增 DNS 记录：%s %s -> %s", fqdn, recType, upsertReq.Content)
		diffAfter := fmt.Sprintf("provider: %s\ndomain: %s\nfqdn: %s\ntype: %s\nvalue: %s\nttl: %d", dom.Provider, dom.Domain, fqdn, recType, upsertReq.Content, ttl)
		if upsertReq.Proxied != nil {
			diffAfter += fmt.Sprintf("\nproxied: %t", *upsertReq.Proxied)
		}
		if a.Reason != "" {
			diffAfter += "\nreason: " + strings.TrimSpace(a.Reason)
		}

		var approvedID string
		if effectiveMode == ClaudeToolModeConfirm {
			var blockedRes *ClaudeToolExecResult
			approvedID, blockedRes = s.maybeAwaitWriteApproval(
				ctx, policy, execCtx,
				"", "全局域名管理 ("+dom.Domain+")", spec.Name, summary,
				sanitizeApprovalArgsJSON(spec.Name, rawArgs), "", diffAfter, true, recordAudit,
			)
			if blockedRes != nil {
				return *blockedRes, true
			}
		}

		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		created, callErr := prov.CreateRecord(callCtx, dnsprovider.UpsertRecordInput{
			ZoneID:   dom.ProviderZoneID,
			Domain:   dom.Domain,
			RR:       rr,
			Type:     recType,
			Content:  upsertReq.Content,
			TTL:      ttl,
			Proxied:  upsertReq.Proxied,
			Priority: upsertReq.Priority,
			Line:     upsertReq.Line,
			Remark:   strings.TrimSpace(a.Reason),
		})
		cancel()
		if callErr != nil {
			safeErr := scrubCredsFromError(callErr, creds)
			aid := s.recordDomainOrBtAudit(ctx, "global", "domain", fqdn, "claude_dns_record_create", protocol.AuditResultFailed,
				fmt.Sprintf("AI 新增 DNS 记录失败（%s %s -> %s）：%s", fqdn, recType, upsertReq.Content, safeErr), approvedID != "")
			return ClaudeToolExecResult{
				Status:     "error",
				Category:   spec.Category,
				HostName:   dom.Domain,
				Summary:    summary + "（失败）",
				Output:     fmt.Sprintf("上游服务商创建记录失败：%s", safeErr),
				ApprovalID: approvedID,
				AuditID:    aid,
				IsError:    true,
			}, true
		}

		saved, saveErr := s.store.UpsertDomainDNSRecord(ctx, toProtocolDNSRecord(dom.ID, created, s.now().UTC()), s.now().UTC())
		if saveErr != nil {
			return claudeToolErr(spec.Category, "", dom.Domain, "保存 DNS 记录失败", saveErr), true
		}
		s.bestEffortSyncDomainRecords(ctx, dom, prov)

		aid := s.recordDomainOrBtAudit(ctx, "global", "domain", saved.FQDN, "claude_dns_record_create", protocol.AuditResultSuccess,
			fmt.Sprintf("AI 已在 %s 新增 DNS 记录：%s %s -> %s（TTL=%d）。", dom.Provider, saved.FQDN, saved.Type, saved.Content, saved.TTL), approvedID != "")
		res := claudeToolJSON(spec.Category, "", dom.Domain, summary, map[string]any{
			"ok":       true,
			"domain":   dom.Domain,
			"provider": dom.Provider,
			"record":   saved,
		})
		res.ApprovalID = approvedID
		res.AuditID = aid
		return res, true

	case "update_dns_record":
		var a struct {
			DomainID string `json:"domainId"`
			Domain   string `json:"domain"`
			RecordID string `json:"recordId"`
			Type     string `json:"type"`
			Name     string `json:"name"`
			Value    string `json:"value"`
			TTL      int    `json:"ttl"`
			Proxied  *bool  `json:"proxied"`
			Priority *int   `json:"priority"`
			Line     string `json:"line"`
			Reason   string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)

		dom, err := s.lookupManagedDomain(ctx, a.DomainID, a.Domain, now)
		if err != nil {
			return claudeToolErr(spec.Category, "", "全局域名管理", "修改 DNS 记录失败", err), true
		}
		existing, err := s.lookupDomainRecordByIDOrProviderID(ctx, dom.ID, a.RecordID)
		if err != nil {
			return claudeToolErr(spec.Category, "", dom.Domain, "修改 DNS 记录失败", err), true
		}
		prov, creds, errStatus, errMsg := s.resolveDomainProviderClient(ctx, dom)
		if errStatus != 0 {
			return claudeToolErr(spec.Category, "", dom.Domain, "修改 DNS 记录失败", errors.New(errMsg)), true
		}

		upsertReq := protocol.UpsertDNSRecordRequest{
			RR:       strings.TrimSpace(a.Name),
			Type:     strings.TrimSpace(a.Type),
			Content:  strings.TrimSpace(a.Value),
			TTL:      a.TTL,
			Proxied:  a.Proxied,
			Priority: a.Priority,
			Line:     strings.TrimSpace(a.Line),
		}
		if upsertReq.RR == "" {
			upsertReq.RR = existing.RR
		}
		if upsertReq.Type == "" {
			upsertReq.Type = existing.Type
		}
		if upsertReq.TTL <= 0 {
			upsertReq.TTL = existing.TTL
		}
		rr, recType, ttl, valErr := validateUpsertDNSRecordRequest(&upsertReq, dom.Provider)
		if valErr != nil {
			return claudeToolErr(spec.Category, "", dom.Domain, "DNS 记录参数校验失败", valErr), true
		}
		fqdn := dnsprovider.BuildFQDN(rr, dom.Domain)
		summary := fmt.Sprintf("修改 DNS 记录：%s %s -> %s", fqdn, recType, upsertReq.Content)
		diffBefore := fmt.Sprintf("fqdn: %s\ntype: %s\nvalue: %s\nttl: %d", existing.FQDN, existing.Type, existing.Content, existing.TTL)
		diffAfter := fmt.Sprintf("fqdn: %s\ntype: %s\nvalue: %s\nttl: %d", fqdn, recType, upsertReq.Content, ttl)

		var approvedID string
		if effectiveMode == ClaudeToolModeConfirm {
			var blockedRes *ClaudeToolExecResult
			approvedID, blockedRes = s.maybeAwaitWriteApproval(
				ctx, policy, execCtx,
				"", "全局域名管理 ("+dom.Domain+")", spec.Name, summary,
				sanitizeApprovalArgsJSON(spec.Name, rawArgs), diffBefore, diffAfter, true, recordAudit,
			)
			if blockedRes != nil {
				return *blockedRes, true
			}
		}

		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		updated, callErr := prov.UpdateRecord(callCtx, dom.ProviderZoneID, dom.Domain, existing.ProviderRecordID, dnsprovider.UpsertRecordInput{
			ZoneID:   dom.ProviderZoneID,
			Domain:   dom.Domain,
			RR:       rr,
			Type:     recType,
			Content:  upsertReq.Content,
			TTL:      ttl,
			Proxied:  upsertReq.Proxied,
			Priority: upsertReq.Priority,
			Line:     upsertReq.Line,
			Remark:   strings.TrimSpace(a.Reason),
		})
		cancel()
		if callErr != nil {
			safeErr := scrubCredsFromError(callErr, creds)
			aid := s.recordDomainOrBtAudit(ctx, "global", "domain", fqdn, "claude_dns_record_update", protocol.AuditResultFailed,
				fmt.Sprintf("AI 修改 DNS 记录失败（%s）：%s", fqdn, safeErr), approvedID != "")
			return ClaudeToolExecResult{
				Status:     "error",
				Category:   spec.Category,
				HostName:   dom.Domain,
				Summary:    summary + "（失败）",
				Output:     fmt.Sprintf("上游服务商更新记录失败：%s", safeErr),
				ApprovalID: approvedID,
				AuditID:    aid,
				IsError:    true,
			}, true
		}

		saved, saveErr := s.store.UpsertDomainDNSRecord(ctx, toProtocolDNSRecord(dom.ID, updated, s.now().UTC()), s.now().UTC())
		if saveErr != nil {
			return claudeToolErr(spec.Category, "", dom.Domain, "保存 DNS 记录失败", saveErr), true
		}
		s.bestEffortSyncDomainRecords(ctx, dom, prov)

		aid := s.recordDomainOrBtAudit(ctx, "global", "domain", saved.FQDN, "claude_dns_record_update", protocol.AuditResultSuccess,
			fmt.Sprintf("AI 已在 %s 修改 DNS 记录：%s %s -> %s（原值 %s）。", dom.Provider, saved.FQDN, saved.Type, saved.Content, existing.Content), approvedID != "")
		res := claudeToolJSON(spec.Category, "", dom.Domain, summary, map[string]any{
			"ok":       true,
			"domain":   dom.Domain,
			"provider": dom.Provider,
			"record":   saved,
		})
		res.ApprovalID = approvedID
		res.DiffBefore = diffBefore
		res.DiffAfter = diffAfter
		res.AuditID = aid
		return res, true

	case "delete_dns_record":
		var a struct {
			DomainID string `json:"domainId"`
			Domain   string `json:"domain"`
			RecordID string `json:"recordId"`
			Reason   string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)

		dom, err := s.lookupManagedDomain(ctx, a.DomainID, a.Domain, now)
		if err != nil {
			return claudeToolErr(spec.Category, "", "全局域名管理", "删除 DNS 记录失败", err), true
		}
		existing, err := s.lookupDomainRecordByIDOrProviderID(ctx, dom.ID, a.RecordID)
		if err != nil {
			return claudeToolErr(spec.Category, "", dom.Domain, "删除 DNS 记录失败", err), true
		}
		prov, creds, errStatus, errMsg := s.resolveDomainProviderClient(ctx, dom)
		if errStatus != 0 {
			return claudeToolErr(spec.Category, "", dom.Domain, "删除 DNS 记录失败", errors.New(errMsg)), true
		}

		summary := fmt.Sprintf("删除 DNS 记录：%s %s (%s)", existing.FQDN, existing.Type, existing.Content)
		diffBefore := fmt.Sprintf("id: %s\nfqdn: %s\ntype: %s\nvalue: %s\nttl: %d", existing.ID, existing.FQDN, existing.Type, existing.Content, existing.TTL)

		var approvedID string
		if effectiveMode == ClaudeToolModeConfirm {
			var blockedRes *ClaudeToolExecResult
			approvedID, blockedRes = s.maybeAwaitWriteApproval(
				ctx, policy, execCtx,
				"", "全局域名管理 ("+dom.Domain+")", spec.Name, summary,
				sanitizeApprovalArgsJSON(spec.Name, rawArgs), diffBefore, "(删除该 DNS 解析记录)", true, recordAudit,
			)
			if blockedRes != nil {
				return *blockedRes, true
			}
		}

		callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		callErr := prov.DeleteRecord(callCtx, dom.ProviderZoneID, dom.Domain, existing.ProviderRecordID)
		cancel()
		if callErr != nil {
			safeErr := scrubCredsFromError(callErr, creds)
			aid := s.recordDomainOrBtAudit(ctx, "global", "domain", existing.FQDN, "claude_dns_record_delete", protocol.AuditResultFailed,
				fmt.Sprintf("AI 删除 DNS 记录失败（%s %s）：%s", existing.FQDN, existing.Type, safeErr), approvedID != "")
			return ClaudeToolExecResult{
				Status:     "error",
				Category:   spec.Category,
				HostName:   dom.Domain,
				Summary:    summary + "（失败）",
				Output:     fmt.Sprintf("上游服务商删除记录失败：%s", safeErr),
				ApprovalID: approvedID,
				AuditID:    aid,
				IsError:    true,
			}, true
		}

		_ = s.store.DeleteDomainDNSRecord(ctx, dom.ID, existing.ID)
		s.bestEffortSyncDomainRecords(ctx, dom, prov)

		aid := s.recordDomainOrBtAudit(ctx, "global", "domain", existing.FQDN, "claude_dns_record_delete", protocol.AuditResultSuccess,
			fmt.Sprintf("AI 已在 %s 删除 DNS 记录：%s %s -> %s。", dom.Provider, existing.FQDN, existing.Type, existing.Content), approvedID != "")
		res := claudeToolJSON(spec.Category, "", dom.Domain, summary, map[string]any{
			"ok":               true,
			"domain":           dom.Domain,
			"deletedRecordId":  existing.ID,
			"providerRecordId": existing.ProviderRecordID,
			"fqdn":             existing.FQDN,
		})
		res.ApprovalID = approvedID
		res.DiffBefore = diffBefore
		res.AuditID = aid
		return res, true

	// =========================================================================
	// Baota Panel Tools (3)
	// =========================================================================
	case "bt_list_sites":
		if hostID == "" {
			return claudeToolErr(spec.Category, "", "", "查询宝塔网站失败", errors.New("hostId 不能为空")), true
		}
		client, err := s.resolveHostBtClient(ctx, hostID, hostName, 15*time.Second)
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "查询宝塔网站失败", err), true
		}
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		sites, err := client.ListSites(callCtx)
		cancel()
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "查询宝塔网站列表失败", err), true
		}
		return claudeToolJSON(spec.Category, hostID, hostName,
			fmt.Sprintf("已获取「%s」宝塔网站 %d 个", hostName, len(sites)),
			map[string]any{
				"hostId":   hostID,
				"hostName": hostName,
				"sites":    sites,
			},
		), true

	case "bt_create_reverse_proxy_site":
		var a struct {
			HostID       string `json:"hostId"`
			Domain       string `json:"domain"`
			ProxyURL     string `json:"proxyUrl"`
			ProxyName    string `json:"proxyName"`
			Note         string `json:"note"`
			EnableWS     *bool  `json:"enableWs"`
			DisableCache *bool  `json:"disableCache"`
			Reason       string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if hostID == "" {
			return claudeToolErr(spec.Category, "", "", "宝塔新建反代网站失败", errors.New("hostId 不能为空")), true
		}
		domain := strings.TrimSpace(a.Domain)
		proxyURL := strings.TrimSpace(a.ProxyURL)
		if domain == "" || proxyURL == "" {
			return claudeToolErr(spec.Category, hostID, hostName, "宝塔新建反代网站参数不完整", errors.New("domain 和 proxyUrl 均为必填项")), true
		}
		client, err := s.resolveHostBtClient(ctx, hostID, hostName, 20*time.Second)
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "宝塔新建反代网站失败", err), true
		}

		enableWS := true
		if a.EnableWS != nil {
			enableWS = *a.EnableWS
		}
		disableCache := true
		if a.DisableCache != nil {
			disableCache = *a.DisableCache
		}
		summary := fmt.Sprintf("在「%s」宝塔面板新建反代网站：%s -> %s", hostName, domain, proxyURL)
		diffAfter := fmt.Sprintf("host: %s (%s)\ndomain: %s\nproxyUrl: %s\nenableWs: %t\ndisableCache: %t", hostName, hostID, domain, proxyURL, enableWS, disableCache)
		if a.Note != "" {
			diffAfter += "\nnote: " + strings.TrimSpace(a.Note)
		}

		var approvedID string
		if effectiveMode == ClaudeToolModeConfirm {
			var blockedRes *ClaudeToolExecResult
			approvedID, blockedRes = s.maybeAwaitWriteApproval(
				ctx, policy, execCtx,
				hostID, hostName, spec.Name, summary,
				sanitizeApprovalArgsJSON(spec.Name, rawArgs), "", diffAfter, true, recordAudit,
			)
			if blockedRes != nil {
				return *blockedRes, true
			}
		}

		callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		created, callErr := client.CreateReverseProxySite(callCtx, btpanel.CreateReverseProxyRequest{
			Domain:       domain,
			ProxyURL:     proxyURL,
			ProxyName:    strings.TrimSpace(a.ProxyName),
			Note:         strings.TrimSpace(a.Note),
			EnableWS:     enableWS,
			DisableCache: disableCache,
		})
		cancel()
		if callErr != nil {
			aid := s.recordDomainOrBtAudit(ctx, hostID, "bt_site", domain, "bt_create_reverse_proxy_site", protocol.AuditResultFailed,
				fmt.Sprintf("在「%s」宝塔面板新建反代网站 %s -> %s 失败：%v", hostName, domain, proxyURL, callErr), approvedID != "")
			return ClaudeToolExecResult{
				Status:     "error",
				Category:   spec.Category,
				HostID:     hostID,
				HostName:   hostName,
				Summary:    summary + "（失败）",
				Output:     callErr.Error(),
				ApprovalID: approvedID,
				AuditID:    aid,
				IsError:    true,
			}, true
		}

		aid := s.recordDomainOrBtAudit(ctx, hostID, "bt_site", created.Domain, "bt_create_reverse_proxy_site", protocol.AuditResultSuccess,
			fmt.Sprintf("已在「%s」宝塔面板创建反代网站 %s -> %s（路径 %s）。", hostName, created.Domain, created.ProxyURL, created.SitePath), approvedID != "")
		res := claudeToolJSON(spec.Category, hostID, hostName, summary, created)
		res.ApprovalID = approvedID
		res.DiffAfter = diffAfter
		res.AuditID = aid
		return res, true

	case "bt_set_site_ssl":
		var a struct {
			HostID       string `json:"hostId"`
			SiteName     string `json:"siteName"`
			CopyFromSite string `json:"copyFromSite"`
			CertPEM      string `json:"certPem"`
			KeyPEM       string `json:"keyPem"`
			ForceHTTPS   bool   `json:"forceHttps"`
			Reason       string `json:"reason"`
		}
		_ = json.Unmarshal(rawArgs, &a)
		if hostID == "" {
			return claudeToolErr(spec.Category, "", "", "宝塔配置 SSL 证书失败", errors.New("hostId 不能为空")), true
		}
		siteName := strings.TrimSpace(a.SiteName)
		copyFrom := strings.TrimSpace(a.CopyFromSite)
		if siteName == "" {
			return claudeToolErr(spec.Category, hostID, hostName, "宝塔配置 SSL 证书参数不完整", errors.New("siteName 不能为空")), true
		}
		if copyFrom == "" && (strings.TrimSpace(a.CertPEM) == "" || strings.TrimSpace(a.KeyPEM) == "") {
			return claudeToolErr(spec.Category, hostID, hostName, "宝塔配置 SSL 证书参数不完整", errors.New("请提供 copyFromSite（复用已有站点证书）或同时提供 certPem 与 keyPem")), true
		}
		client, err := s.resolveHostBtClient(ctx, hostID, hostName, 20*time.Second)
		if err != nil {
			return claudeToolErr(spec.Category, hostID, hostName, "宝塔配置 SSL 证书失败", err), true
		}

		sourceDesc := "自定义 PEM 证书（私钥已隐藏）"
		if copyFrom != "" {
			sourceDesc = fmt.Sprintf("服务端直接复用站点「%s」证书（私钥不经过模型上下文）", copyFrom)
		}
		summary := fmt.Sprintf("为「%s」宝塔站点 %s 配置 SSL 证书（%s）", hostName, siteName, sourceDesc)
		diffAfter := fmt.Sprintf("host: %s (%s)\nsiteName: %s\nsource: %s\nforceHttps: %t", hostName, hostID, siteName, sourceDesc, a.ForceHTTPS)
		safeArgsJSON := sanitizeApprovalArgsJSON(spec.Name, rawArgs)

		var approvedID string
		if effectiveMode == ClaudeToolModeConfirm {
			var blockedRes *ClaudeToolExecResult
			approvedID, blockedRes = s.maybeAwaitWriteApproval(
				ctx, policy, execCtx,
				hostID, hostName, spec.Name, summary,
				safeArgsJSON, "", diffAfter, true, recordAudit,
			)
			if blockedRes != nil {
				return *blockedRes, true
			}
		}

		callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		msg, callErr := client.SetSiteSSL(callCtx, btpanel.SetSiteSSLRequest{
			SiteName:     siteName,
			CopyFromSite: copyFrom,
			CertPEM:      a.CertPEM,
			KeyPEM:       a.KeyPEM,
			ForceHTTPS:   a.ForceHTTPS,
		})
		cancel()
		if callErr != nil {
			aid := s.recordDomainOrBtAudit(ctx, hostID, "bt_site", siteName, "bt_set_site_ssl", protocol.AuditResultFailed,
				fmt.Sprintf("为「%s」宝塔站点 %s 配置 SSL 失败（%s）：%v", hostName, siteName, sourceDesc, callErr), approvedID != "")
			return ClaudeToolExecResult{
				Status:     "error",
				Category:   spec.Category,
				HostID:     hostID,
				HostName:   hostName,
				Summary:    summary + "（失败）",
				Output:     callErr.Error(),
				ApprovalID: approvedID,
				AuditID:    aid,
				IsError:    true,
			}, true
		}

		aid := s.recordDomainOrBtAudit(ctx, hostID, "bt_site", siteName, "bt_set_site_ssl", protocol.AuditResultSuccess,
			fmt.Sprintf("已为「%s」宝塔站点 %s 配置 SSL 证书（%s，forceHttps=%t）。", hostName, siteName, sourceDesc, a.ForceHTTPS), approvedID != "")
		res := claudeToolJSON(spec.Category, hostID, hostName, summary, map[string]any{
			"ok":           true,
			"hostId":       hostID,
			"siteName":     siteName,
			"copyFromSite": copyFrom,
			"forceHttps":   a.ForceHTTPS,
			"message":      msg,
		})
		res.ApprovalID = approvedID
		res.DiffAfter = diffAfter
		res.AuditID = aid
		return res, true
	}

	return ClaudeToolExecResult{}, false
}

func (s *Server) resolveHostBtClient(ctx context.Context, hostID, hostName string, timeout time.Duration) (*btpanel.Client, error) {
	if enabled, err := s.store.IsPluginEnabled(ctx, btPluginID); err == nil && !enabled {
		return nil, errors.New("宝塔面板联动插件当前已停用，请先在「插件与设置」中启用")
	}
	rec, err := s.store.GetBtBinding(ctx, hostID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("宿主机「%s」尚未绑定宝塔面板，请先在主机详情「宝塔面板」页完成绑定", hostName)
		}
		return nil, fmt.Errorf("读取宝塔面板绑定失败：%w", err)
	}
	if strings.TrimSpace(rec.PanelURL) == "" || strings.TrimSpace(rec.APIKeyEnc) == "" {
		return nil, fmt.Errorf("宿主机「%s」的宝塔面板绑定配置不完整", hostName)
	}
	client, err := s.newBtClientFromRecord(rec, timeout)
	if err != nil {
		return nil, fmt.Errorf("初始化宝塔客户端失败：%w", err)
	}
	return client, nil
}

func (s *Server) recordDomainOrBtAudit(
	ctx context.Context,
	hostID, targetType, targetLabel, action string,
	result protocol.AuditResult,
	detail string,
	viaConfirm bool,
) string {
	aid := NewID("aud")
	auditCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.store.AppendAuditLog(auditCtx, AuditLogInput{
		ID:              aid,
		CreatedAt:       s.now().UTC(),
		Actor:           claudeActorName,
		HostID:          hostID,
		TargetType:      targetType,
		TargetLabel:     targetLabel,
		Action:          action,
		Result:          result,
		Detail:          truncateString(detail, 500),
		ViaConfirmation: viaConfirm,
	})
	return aid
}
