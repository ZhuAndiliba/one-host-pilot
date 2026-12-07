package ohpd

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

type memHost struct {
	ID                  string
	Name                string
	Hostname            string
	Region              string
	Provider            string
	OS                  string
	Kernel              string
	IP                  string
	Role                string
	ProbeStatus         protocol.ProbeStatus
	LastSampleAt        *time.Time
	LastSampleChangedAt *time.Time
	LastPayloadDigest   string
	IsRepeatedSample    bool
	ProbeVersion        string
	BootID              string
	LastSeq             int64
	ProbeNote           string
	CreatedAt           time.Time
}

type memCred struct {
	CredentialID string
	HostID       string
	TokenHash    string
	Label        string
	CreatedAt    time.Time
	LastUsedAt   *time.Time
	RevokedAt    *time.Time
}

type memMetricSnapshot struct {
	HostID           string
	CollectedAt      time.Time
	ReceivedAt       time.Time
	PayloadDigest    string
	IsRepeatedSample bool
	Metrics          protocol.ProbeMetrics
}

type memInventory struct {
	Disks             []protocol.ProbeDisk
	SystemdUnits      []protocol.ProbeSystemdUnit
	DockerContainers  []protocol.ProbeDockerContainer
	ListeningPorts    []protocol.ProbeListeningPort
	FirewallRules     []protocol.ProbeFirewallRule
	NginxSites        []protocol.ProbeNginxSite
	SSHKeys           []protocol.ProbeSSHKey
	SSHPolicy         *protocol.ProbeSSHPolicy
	Processes         []protocol.ProbeProcess
	CollectorStatuses map[string]protocol.CollectorState
}

type memAnomaly struct {
	ID                        string
	HostID                    string
	Severity                  protocol.AnomalySeverity
	Title                     string
	Brief                     string
	PluginID                  string
	TargetTab                 string
	TargetObjectID            string
	TargetLabel               string
	DetectedAt                time.Time
	LastSeenAt                time.Time
	AcknowledgedAt            *time.Time
	ResolvedAt                *time.Time
	PersistedBeforeDisconnect bool
}

// MemStore is an in-memory Store implementation for fast, deterministic unit tests.
type MemStore struct {
	mu             sync.Mutex
	hosts          map[string]*memHost
	creds          map[string]*memCred
	sshConfigs     map[string]*HostSSHConfigRecord
	pluginSettings map[string]*PluginSettingsRecord
	snapshots      map[string][]memMetricSnapshot
	inventories    map[string]*memInventory
	btBindings     map[string]*BtBindingRecord
	projects       map[string]protocol.Project
	services       map[string]protocol.BusinessService
	instances      map[string]protocol.DeploymentInstance
	domains         map[string]protocol.RegisteredDomain
	dnsAccounts     map[string]*DNSProviderAccountRecord
	dnsCertRefs     map[string][]protocol.DNSAccountCertificateRef // keyed by accountID
	acmeAccounts    map[string]*ACMEAccountRecord
	managedCerts      map[string]*ManagedCertificateRecord
	certDeployTargets map[string]*CertificateDeployTargetRecord
	certRuns          map[string][]*CertificateRunRecord
	dnsRecords      map[string][]protocol.DNSRecord
	endpoints      map[string]protocol.HostnameEndpoint
	claudeConfig   *ClaudeConfigRecord
	claudePolicies map[string]*ClaudeHostPolicyRecord
	claudeSessions map[string]*protocol.ClaudeSessionSummaryDTO
	claudeMessages map[string][]protocol.ClaudeMessageDTO
	claudeApprovals    map[string]*protocol.ClaudeApprovalDTO
	claudeToolPolicies map[string]ClaudeToolPolicyRecord
	claudeCommandRules map[string]*ClaudeCommandRuleRecord
	onboarding               *SystemOnboardingRecord
	metricRetentionDaysOv    *int
	anomalies       []*memAnomaly
	plugins        []protocol.PluginConfig
	audits         []protocol.AuditLogEntry
	auditErr       error
	pingErr        error
}

func NewMemStore() *MemStore {
	defClaude := DefaultClaudeConfigRecord()
	defOnboarding := DefaultSystemOnboardingRecord()
	return &MemStore{
		hosts:           make(map[string]*memHost),
		creds:           make(map[string]*memCred),
		sshConfigs:      make(map[string]*HostSSHConfigRecord),
		pluginSettings:  make(map[string]*PluginSettingsRecord),
		snapshots:       make(map[string][]memMetricSnapshot),
		inventories:     make(map[string]*memInventory),
		btBindings:      make(map[string]*BtBindingRecord),
		projects:        make(map[string]protocol.Project),
		services:        make(map[string]protocol.BusinessService),
		instances:       make(map[string]protocol.DeploymentInstance),
		domains:         make(map[string]protocol.RegisteredDomain),
		dnsAccounts:     make(map[string]*DNSProviderAccountRecord),
		dnsCertRefs:     make(map[string][]protocol.DNSAccountCertificateRef),
		acmeAccounts:    make(map[string]*ACMEAccountRecord),
		managedCerts:      make(map[string]*ManagedCertificateRecord),
		certDeployTargets: make(map[string]*CertificateDeployTargetRecord),
		certRuns:          make(map[string][]*CertificateRunRecord),
		dnsRecords:      make(map[string][]protocol.DNSRecord),
		endpoints:       make(map[string]protocol.HostnameEndpoint),
		claudeConfig:    &defClaude,
		claudePolicies:  make(map[string]*ClaudeHostPolicyRecord),
		claudeSessions:  make(map[string]*protocol.ClaudeSessionSummaryDTO),
		claudeMessages:  make(map[string][]protocol.ClaudeMessageDTO),
		claudeApprovals:    make(map[string]*protocol.ClaudeApprovalDTO),
		claudeToolPolicies: make(map[string]ClaudeToolPolicyRecord),
		claudeCommandRules: make(map[string]*ClaudeCommandRuleRecord),
		onboarding:         &defOnboarding,
		plugins:         defaultTestPlugins(),
	}
}

func defaultTestPlugins() []protocol.PluginConfig {
	return []protocol.PluginConfig{
		{ID: "monitoring", Name: "监控与磁盘", Category: "observability", CategoryLabel: "可观测性", DefaultEnabled: true, Enabled: true},
		{ID: "systemd", Name: "systemd 服务", Category: "runtime", CategoryLabel: "运行时", DefaultEnabled: true, Enabled: true},
		{ID: "docker", Name: "Docker 容器", Category: "runtime", CategoryLabel: "运行时", DefaultEnabled: true, Enabled: true},
		{ID: "network", Name: "网络与防火墙", Category: "edge", CategoryLabel: "网络与边缘", DefaultEnabled: true, Enabled: true},
		{ID: "nginx", Name: "Nginx 站点", Category: "edge", CategoryLabel: "网络与边缘", DefaultEnabled: true, Enabled: true},
		{ID: "domains", Name: "域名资产", Category: "edge", CategoryLabel: "网络与边缘", DefaultEnabled: true, Enabled: true},
		{ID: "ssh", Name: "SSH 与公钥", Category: "security", CategoryLabel: "安全基线", DefaultEnabled: true, Enabled: true},
		{ID: "web-ssh", Name: "SSH 网页终端", Category: "security", CategoryLabel: "安全", DefaultEnabled: true, Enabled: true},
		{ID: "claude", Name: "Claude AI 助手", Category: "assistant", CategoryLabel: "辅助排查", DefaultEnabled: true, Enabled: true},
		{ID: "looseleaf-theme", Name: "Looseleaf 纸墨手绘主题", Category: "appearance", CategoryLabel: "外观主题", DefaultEnabled: false, Enabled: false},
		{ID: "bt-panel", Name: "宝塔面板桥接", Category: "integration", CategoryLabel: "第三方桥接", DefaultEnabled: false, Enabled: false},
	}
}

func (m *MemStore) Ping(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pingErr
}

func (m *MemStore) RegisterHost(_ context.Context, req protocol.RegisterHostRequest, cred GeneratedCredential, now time.Time) (protocol.RegisterHostResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	h, ok := m.hosts[req.ID]
	if !ok {
		h = &memHost{
			ID:          req.ID,
			ProbeStatus: protocol.ProbeStatusDisconnected,
			CreatedAt:   now.UTC(),
		}
		m.hosts[req.ID] = h
	}
	h.Name = req.Name
	if req.Hostname != "" {
		h.Hostname = req.Hostname
	} else if h.Hostname == "" {
		h.Hostname = req.ID
	}
	if req.Region != "" {
		h.Region = req.Region
	}
	if req.Provider != "" {
		h.Provider = req.Provider
	}
	if req.OS != "" {
		h.OS = req.OS
	} else if h.OS == "" {
		h.OS = "待探针上报"
	}
	if req.Kernel != "" {
		h.Kernel = req.Kernel
	}
	if req.IP != "" {
		h.IP = req.IP
	}
	if req.Role != "" {
		h.Role = req.Role
	}

	m.creds[cred.CredentialID] = &memCred{
		CredentialID: cred.CredentialID,
		HostID:       req.ID,
		TokenHash:    cred.TokenHash,
		Label:        "初始凭据",
		CreatedAt:    now.UTC(),
	}

	actor := req.Actor
	if actor == "" {
		actor = "ohpd-cli"
	}
	m.audits = append(m.audits, protocol.AuditLogEntry{
		ID:              NewID("aud"),
		Timestamp:       now.UTC().Format(time.RFC3339),
		Actor:           actor,
		HostID:          req.ID,
		TargetType:      "host",
		TargetLabel:     fmt.Sprintf("%s (%s)", req.Name, req.ID),
		Action:          "register_host",
		Result:          protocol.AuditResultSuccess,
		Detail:          "registered host with per-host credential " + cred.CredentialID,
		ViaConfirmation: false,
	})

	return protocol.RegisterHostResponse{
		HostID:       req.ID,
		Name:         req.Name,
		CredentialID: cred.CredentialID,
		Token:        cred.Token,
	}, nil
}

func (m *MemStore) AuthenticateProbe(_ context.Context, hostID, credID, bearerToken string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.creds[credID]
	if !ok || c.HostID != hostID || c.RevokedAt != nil {
		return ErrUnauthorized
	}
	if !VerifyTokenHash(c.TokenHash, bearerToken) {
		return ErrUnauthorized
	}
	t := now.UTC()
	c.LastUsedAt = &t
	return nil
}

func (m *MemStore) RevokeCredential(_ context.Context, credID, actor string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.creds[credID]
	if !ok {
		return ErrNotFound
	}
	t := now.UTC()
	if c.RevokedAt == nil {
		c.RevokedAt = &t
	}
	if actor == "" {
		actor = "admin"
	}
	m.audits = append(m.audits, protocol.AuditLogEntry{
		ID:              NewID("aud"),
		Timestamp:       t.Format(time.RFC3339),
		Actor:           actor,
		HostID:          c.HostID,
		TargetType:      "host",
		TargetLabel:     credID,
		Action:          "credential_revoke",
		Result:          protocol.AuditResultSuccess,
		Detail:          "revoked credential " + credID,
		ViaConfirmation: true,
	})
	return nil
}

func (m *MemStore) IngestProbeReport(_ context.Context, params IngestReportParams) (IngestReportResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	h, ok := m.hosts[params.HostID]
	if !ok {
		return IngestReportResult{}, ErrNotFound
	}

	prevStatus := h.ProbeStatus
	now := params.ReceivedAt.UTC()
	newLastChanged, isRepeated, status := ComputeFreshnessTransition(
		h.LastSampleChangedAt,
		h.LastPayloadDigest,
		params.Digest,
		now,
		params.StaleThreshold,
	)

	h.ProbeStatus = status
	h.LastSampleAt = &now
	changedCopy := newLastChanged.UTC()
	h.LastSampleChangedAt = &changedCopy
	h.LastPayloadDigest = params.Digest
	h.IsRepeatedSample = isRepeated
	if params.Report.ProbeVersion != "" {
		h.ProbeVersion = params.Report.ProbeVersion
	}
	if params.Report.BootID != "" {
		h.BootID = params.Report.BootID
	}
	if params.Report.Seq > 0 {
		h.LastSeq = params.Report.Seq
	}
	if params.Report.HostMeta != nil {
		if params.Report.HostMeta.Hostname != "" {
			h.Hostname = params.Report.HostMeta.Hostname
		}
		if params.Report.HostMeta.OS != "" {
			h.OS = params.Report.HostMeta.OS
		}
		if params.Report.HostMeta.Kernel != "" {
			h.Kernel = params.Report.HostMeta.Kernel
		}
		if params.Report.HostMeta.IP != "" {
			h.IP = params.Report.HostMeta.IP
		}
	}

	collectedAt := params.Report.CollectedAt.UTC()
	if collectedAt.IsZero() {
		collectedAt = now
	}
	m.snapshots[params.HostID] = append(m.snapshots[params.HostID], memMetricSnapshot{
		HostID:           params.HostID,
		CollectedAt:      collectedAt,
		ReceivedAt:       now,
		PayloadDigest:    params.Digest,
		IsRepeatedSample: isRepeated,
		Metrics:          params.Report.Metrics,
	})

	inv, ok := m.inventories[params.HostID]
	if !ok {
		inv = &memInventory{}
		m.inventories[params.HostID] = inv
	}
	if params.Report.Disks != nil {
		inv.Disks = params.Report.Disks
	}
	if params.Report.Inventory != nil {
		ri := params.Report.Inventory
		if ri.SystemdUnits != nil {
			inv.SystemdUnits = ri.SystemdUnits
		}
		if ri.DockerContainers != nil {
			inv.DockerContainers = ri.DockerContainers
		}
		if ri.ListeningPorts != nil {
			inv.ListeningPorts = ri.ListeningPorts
		}
		if ri.FirewallRules != nil {
			inv.FirewallRules = ri.FirewallRules
		}
		if ri.NginxSites != nil {
			inv.NginxSites = ri.NginxSites
		}
		if ri.SSHKeys != nil {
			inv.SSHKeys = ri.SSHKeys
		}
		if ri.SSHPolicy != nil {
			inv.SSHPolicy = ri.SSHPolicy
		}
		if ri.Processes != nil {
			inv.Processes = ri.Processes
		}
		if ri.CollectorStatuses != nil {
			cp := make(map[string]protocol.CollectorState, len(ri.CollectorStatuses))
			for k, v := range ri.CollectorStatuses {
				cp[k] = v
			}
			inv.CollectorStatuses = cp
		}
	}

	for _, cand := range params.AnomalyEval.Active {
		var existing *memAnomaly
		for _, a := range m.anomalies {
			if a.HostID == params.HostID && a.TargetTab == cand.TargetTab && a.TargetObjectID == cand.TargetObjectID && a.ResolvedAt == nil {
				existing = a
				break
			}
		}
		if existing != nil {
			existing.Severity = cand.Severity
			existing.Title = cand.Title
			existing.Brief = cand.Brief
			existing.PluginID = cand.PluginID
			existing.TargetLabel = cand.TargetLabel
			existing.LastSeenAt = now
		} else {
			m.anomalies = append(m.anomalies, &memAnomaly{
				ID:             NewID("anom"),
				HostID:         params.HostID,
				Severity:       cand.Severity,
				Title:          cand.Title,
				Brief:          cand.Brief,
				PluginID:       cand.PluginID,
				TargetTab:      cand.TargetTab,
				TargetObjectID: cand.TargetObjectID,
				TargetLabel:    cand.TargetLabel,
				DetectedAt:     now,
				LastSeenAt:     now,
			})
		}
	}

	if !isRepeated {
		for _, target := range params.AnomalyEval.Resolved {
			for _, a := range m.anomalies {
				if a.HostID == params.HostID && a.TargetTab == target.TargetTab && a.TargetObjectID == target.TargetObjectID && a.ResolvedAt == nil {
					t := now
					a.ResolvedAt = &t
				}
			}
		}
		for tab, observedIDs := range params.AnomalyEval.AuthoritativeObserved {
			obsSet := make(map[string]struct{}, len(observedIDs))
			for _, id := range observedIDs {
				obsSet[id] = struct{}{}
			}
			for _, a := range m.anomalies {
				if a.HostID == params.HostID && a.TargetTab == tab && a.ResolvedAt == nil {
					if _, stillPresent := obsSet[a.TargetObjectID]; !stillPresent {
						t := now
						a.ResolvedAt = &t
					}
				}
			}
		}
	}

	return IngestReportResult{
		ProbeStatus:         status,
		PreviousProbeStatus: prevStatus,
		IsRepeatedSample:    isRepeated,
		LastSampleAt:        now,
		LastSampleChangedAt: newLastChanged,
	}, nil
}

func (m *MemStore) SweepDisconnectedHosts(_ context.Context, now time.Time, disconnectThreshold time.Duration) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cutoff := now.UTC().Add(-disconnectThreshold)
	count := 0
	for _, h := range m.hosts {
		if h.ProbeStatus != protocol.ProbeStatusDisconnected && h.LastSampleAt != nil && h.LastSampleAt.Before(cutoff) {
			h.ProbeStatus = protocol.ProbeStatusDisconnected
			count++
			for _, a := range m.anomalies {
				if a.HostID == h.ID && a.ResolvedAt == nil {
					a.PersistedBeforeDisconnect = true
				}
			}
		}
	}
	return count, nil
}

func (m *MemStore) PruneMetricSnapshots(_ context.Context, cutoff time.Time, batchSize int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if batchSize <= 0 {
		batchSize = 5000
	}

	type candidate struct {
		hostID     string
		idx        int
		receivedAt time.Time
	}
	var candidates []candidate
	for hostID, snaps := range m.snapshots {
		if len(snaps) <= 1 {
			continue
		}
		latestIdx := 0
		for i := 1; i < len(snaps); i++ {
			if !snaps[i].ReceivedAt.Before(snaps[latestIdx].ReceivedAt) {
				latestIdx = i
			}
		}
		for i, snap := range snaps {
			if i == latestIdx {
				continue
			}
			if snap.ReceivedAt.Before(cutoff) {
				candidates = append(candidates, candidate{
					hostID:     hostID,
					idx:        i,
					receivedAt: snap.ReceivedAt,
				})
			}
		}
	}
	if len(candidates) == 0 {
		return 0, nil
	}

	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].receivedAt.Equal(candidates[j].receivedAt) {
			return candidates[i].receivedAt.Before(candidates[j].receivedAt)
		}
		if candidates[i].hostID != candidates[j].hostID {
			return candidates[i].hostID < candidates[j].hostID
		}
		return candidates[i].idx < candidates[j].idx
	})
	if len(candidates) > batchSize {
		candidates = candidates[:batchSize]
	}

	toDelete := make(map[string]map[int]struct{})
	for _, c := range candidates {
		if toDelete[c.hostID] == nil {
			toDelete[c.hostID] = make(map[int]struct{})
		}
		toDelete[c.hostID][c.idx] = struct{}{}
	}
	for hostID, idxs := range toDelete {
		old := m.snapshots[hostID]
		kept := make([]memMetricSnapshot, 0, len(old)-len(idxs))
		for i, snap := range old {
			if _, drop := idxs[i]; !drop {
				kept = append(kept, snap)
			}
		}
		m.snapshots[hostID] = kept
	}
	return int64(len(candidates)), nil
}

func (m *MemStore) GetMetricStorageStats(_ context.Context) (MetricStorageStats, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rows int64
	for _, snaps := range m.snapshots {
		rows += int64(len(snaps))
	}
	tableBytes := rows * 456
	dbBytes := tableBytes + 8*1024*1024
	return MetricStorageStats{
		DatabaseSizeBytes:    dbBytes,
		MetricTableSizeBytes: tableBytes,
		MetricSnapshotRows:   rows,
	}, nil
}

func (m *MemStore) GetMetricRetentionDaysOverride(_ context.Context) (*int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.metricRetentionDaysOv == nil {
		return nil, nil
	}
	v := *m.metricRetentionDaysOv
	return &v, nil
}

func (m *MemStore) SetMetricRetentionDaysOverride(_ context.Context, days int, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := days
	m.metricRetentionDaysOv = &v
	return nil
}

func (m *MemStore) buildServerNodeLocked(h *memHost, now time.Time) protocol.ServerNode {
	var metrics protocol.ServerMetrics
	if snaps := m.snapshots[h.ID]; len(snaps) > 0 {
		last := snaps[len(snaps)-1].Metrics
		metrics = protocol.ServerMetrics{
			CPUPct:     last.CPUPct,
			MemUsedGB:  last.MemUsedGB,
			MemTotalGB: last.MemTotalGB,
			Load1:      last.Load1,
			DiskMaxPct: last.DiskMaxPct,
			NetRxMbps:  last.NetRxMbps,
			NetTxMbps:  last.NetTxMbps,
			UptimeDays: last.UptimeDays,
		}
	}

	var credID string
	var latestCredTime time.Time
	for _, c := range m.creds {
		if c.HostID == h.ID && c.RevokedAt == nil && (credID == "" || c.CreatedAt.After(latestCredTime)) {
			credID = c.CredentialID
			latestCredTime = c.CreatedAt
		}
	}

	anoms := make([]protocol.HostAnomaly, 0)
	for _, a := range m.anomalies {
		if a.HostID == h.ID && a.ResolvedAt == nil {
			anoms = append(anoms, protocol.HostAnomaly{
				ID:                        a.ID,
				Severity:                  a.Severity,
				Title:                     a.Title,
				Brief:                     a.Brief,
				PluginID:                  a.PluginID,
				TargetTab:                 a.TargetTab,
				TargetObjectID:            a.TargetObjectID,
				TargetLabel:               a.TargetLabel,
				DetectedAt:                a.DetectedAt.UTC().Format(time.RFC3339),
				Acknowledged:              a.AcknowledgedAt != nil,
				PersistedBeforeDisconnect: a.PersistedBeforeDisconnect,
			})
		}
	}

	projSet := make(map[string]struct{})
	for _, inst := range m.instances {
		if inst.HostID == h.ID {
			if svc, ok := m.services[inst.ServiceID]; ok && svc.ProjectID != "" {
				projSet[svc.ProjectID] = struct{}{}
			}
		}
	}
	hostedProjs := make([]string, 0, len(projSet))
	for pid := range projSet {
		hostedProjs = append(hostedProjs, pid)
	}
	sort.Strings(hostedProjs)

	return protocol.ServerNode{
		ID:                  h.ID,
		Name:                h.Name,
		Hostname:            h.Hostname,
		Region:              h.Region,
		Provider:            h.Provider,
		OS:                  h.OS,
		Kernel:              h.Kernel,
		IP:                  h.IP,
		Role:                h.Role,
		ProbeStatus:         h.ProbeStatus,
		LastSampleAt:        formatTimestamp(h.LastSampleAt),
		LastSampleChangedAt: formatTimestamp(h.LastSampleChangedAt),
		IsRepeatedSample:    h.IsRepeatedSample,
		SampleAgeSec:        computeSampleAgeSec(now, h.LastSampleChangedAt),
		ProbeVersion:        h.ProbeVersion,
		CredentialID:        credID,
		HostedProjectIDs:    hostedProjs,
		ProjectCount:        len(hostedProjs),
		Metrics:             metrics,
		Anomalies:           anoms,
		ProbeNote:           h.ProbeNote,
	}
}

func (m *MemStore) ListHosts(_ context.Context, now time.Time) ([]protocol.ServerNode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ids := make([]string, 0, len(m.hosts))
	for id := range m.hosts {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	nodes := make([]protocol.ServerNode, 0, len(ids))
	for _, id := range ids {
		nodes = append(nodes, m.buildServerNodeLocked(m.hosts[id], now))
	}
	return nodes, nil
}

func (m *MemStore) GetHost(_ context.Context, hostID string, now time.Time) (*protocol.ServerNode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	h, ok := m.hosts[hostID]
	if !ok {
		return nil, ErrNotFound
	}
	node := m.buildServerNodeLocked(h, now)
	return &node, nil
}

func (m *MemStore) GetHostDetail(_ context.Context, hostID string, now time.Time, historyLimit int) (*protocol.HostDetailBundle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	h, ok := m.hosts[hostID]
	if !ok {
		return nil, ErrNotFound
	}
	node := m.buildServerNodeLocked(h, now)

	snaps := m.snapshots[hostID]
	if historyLimit > 0 && len(snaps) > historyLimit {
		snaps = snaps[len(snaps)-historyLimit:]
	}
	history := make([]protocol.ProbeSamplePoint, 0, len(snaps))
	for _, s := range snaps {
		history = append(history, protocol.ProbeSamplePoint{
			At:         s.CollectedAt.UTC().Format(time.RFC3339),
			CPUPct:     s.Metrics.CPUPct,
			MemPct:     ComputeMemPct(s.Metrics.MemUsedGB, s.Metrics.MemTotalGB),
			NetRxMbps:  s.Metrics.NetRxMbps,
			NetTxMbps:  s.Metrics.NetTxMbps,
			IsRepeated: s.IsRepeatedSample,
		})
	}

	bundle := &protocol.HostDetailBundle{
		HostID:           hostID,
		Host:             &node,
		SampleHistory:    history,
		SystemdUnits:     []protocol.SystemdUnit{},
		Disks:            []protocol.DiskMount{},
		DockerContainers: []protocol.DockerContainer{},
		ListeningPorts:   []protocol.ListeningPort{},
		FirewallRules:    []protocol.FirewallRule{},
		NginxSites:       []protocol.NginxSite{},
		SSHKeys:          []protocol.SshKey{},
		SSHPolicy:        protocol.SshPolicy{},
		AuditLogs:        []protocol.AuditLogEntry{},
	}

	if inv, ok := m.inventories[hostID]; ok {
		bundle.Disks = ConvertProbeDisks(hostID, inv.Disks)
		bundle.SystemdUnits = ConvertProbeSystemdUnits(hostID, inv.SystemdUnits, nil)
		bundle.DockerContainers = ConvertProbeDockerContainers(hostID, inv.DockerContainers, nil)
		bundle.ListeningPorts = ConvertProbeListeningPorts(hostID, inv.ListeningPorts)
		bundle.FirewallRules = ConvertProbeFirewallRules(hostID, inv.FirewallRules)
		bundle.NginxSites = ConvertProbeNginxSites(hostID, inv.NginxSites, nil, nil)
		bundle.SSHKeys = ConvertProbeSSHKeys(hostID, inv.SSHKeys)
		bundle.SSHPolicy = ConvertProbeSSHPolicy(inv.SSHPolicy)
		if len(inv.Processes) > 0 {
			bundle.Processes = ConvertProbeProcesses(inv.Processes)
		}
		if len(inv.CollectorStatuses) > 0 {
			cp := make(map[string]protocol.CollectorState, len(inv.CollectorStatuses))
			for k, v := range inv.CollectorStatuses {
				cp[k] = v
			}
			bundle.CollectorStatuses = cp
		}
	}

	for i := len(m.audits) - 1; i >= 0; i-- {
		if m.audits[i].HostID == hostID {
			bundle.AuditLogs = append(bundle.AuditLogs, m.audits[i])
		}
	}

	return bundle, nil
}

func (m *MemStore) ListPlugins(_ context.Context) ([]protocol.PluginConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]protocol.PluginConfig, len(m.plugins))
	copy(out, m.plugins)
	return out, nil
}

func (m *MemStore) EnsurePluginConfig(_ context.Context, manifest PluginManifest, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := strings.TrimSpace(manifest.ID)
	if id == "" {
		return fmt.Errorf("plugin manifest id is required")
	}
	for _, existing := range m.plugins {
		if existing.ID == id {
			// ON CONFLICT (id) DO NOTHING: preserve existing enabled state and row.
			return nil
		}
	}
	m.plugins = append(m.plugins, protocol.PluginConfig{
		ID:                id,
		Name:              manifest.Name,
		ShortDesc:         manifest.ShortDesc,
		Category:          manifest.Category,
		CategoryLabel:     manifest.CategoryLabel,
		Scope:             string(manifest.Scope),
		Author:            manifest.Author,
		Version:           manifest.Version,
		Contributes:       manifest.Contributes,
		DefaultEnabled:    manifest.DefaultEnabled,
		Enabled:           manifest.DefaultEnabled,
		DisableImpactNote: manifest.DisableImpactNote,
		UpdatedAt:         now.UTC().Format(time.RFC3339),
	})
	return nil
}

func (m *MemStore) IsPluginEnabled(_ context.Context, pluginID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.plugins {
		if p.ID == pluginID {
			return p.Enabled, nil
		}
	}
	return false, nil
}

func (m *MemStore) GetBtBinding(_ context.Context, hostID string) (*BtBindingRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.btBindings[hostID]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *rec
	return &cp, nil
}

func (m *MemStore) UpsertBtBinding(_ context.Context, rec BtBindingRecord, _ time.Time) (*BtBindingRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := rec
	m.btBindings[rec.HostID] = &cp
	out := cp
	return &out, nil
}

func (m *MemStore) DeleteBtBinding(_ context.Context, hostID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.btBindings[hostID]; !ok {
		return ErrNotFound
	}
	delete(m.btBindings, hostID)
	return nil
}

func (m *MemStore) UpdateBtBindingStatus(_ context.Context, hostID, btVersion, lastStatus, lastError string, checkedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.btBindings[hostID]
	if !ok {
		return ErrNotFound
	}
	if btVersion != "" {
		rec.BtVersion = btVersion
	}
	rec.LastStatus = lastStatus
	rec.LastError = lastError
	t := checkedAt.UTC()
	rec.LastCheckedAt = &t
	return nil
}

func (m *MemStore) SetPluginEnabled(_ context.Context, pluginID string, enabled bool, actor string, now time.Time) (*protocol.PluginConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for i := range m.plugins {
		if m.plugins[i].ID == pluginID {
			m.plugins[i].Enabled = enabled
			m.plugins[i].UpdatedAt = now.UTC().Format(time.RFC3339)
			if strings.TrimSpace(actor) == "" {
				actor = "admin"
			}
			action := "启用内置插件"
			if !enabled {
				action = "停用内置插件"
			}
			m.audits = append(m.audits, protocol.AuditLogEntry{
				ID:              NewID("aud"),
				Timestamp:       now.UTC().Format(time.RFC3339),
				Actor:           actor,
				TargetType:      "plugin",
				TargetLabel:     fmt.Sprintf("%s (%s)", m.plugins[i].Name, m.plugins[i].ID),
				Action:          action,
				Result:          protocol.AuditResultSuccess,
				Detail:          "toggled plugin state without deleting data",
				ViaConfirmation: false,
			})
			cp := m.plugins[i]
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *MemStore) AppendAuditLog(_ context.Context, in AuditLogInput) (protocol.AuditLogEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.appendAuditLocked(in)
}

// failAuditsWith 让后续审计写入失败，用于验证调用方不会在无审计时保留变更。
func (m *MemStore) failAuditsWith(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.auditErr = err
}

func (m *MemStore) appendAuditLocked(in AuditLogInput) (protocol.AuditLogEntry, error) {
	if m.auditErr != nil {
		return protocol.AuditLogEntry{}, m.auditErr
	}
	id := in.ID
	if id == "" {
		id = NewID("aud")
	}
	entry := protocol.AuditLogEntry{
		ID:              id,
		Timestamp:       in.CreatedAt.UTC().Format(time.RFC3339),
		Actor:           in.Actor,
		HostID:          in.HostID,
		TargetType:      in.TargetType,
		TargetLabel:     in.TargetLabel,
		Action:          in.Action,
		Result:          in.Result,
		Detail:          in.Detail,
		ViaConfirmation: in.ViaConfirmation,
	}
	m.audits = append(m.audits, entry)
	return entry, nil
}

func (m *MemStore) ListAuditLogs(_ context.Context, hostID string, limit int) ([]protocol.AuditLogEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]protocol.AuditLogEntry, 0)
	for i := len(m.audits) - 1; i >= 0; i-- {
		if hostID != "" && m.audits[i].HostID != hostID {
			continue
		}
		out = append(out, m.audits[i])
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *MemStore) ListServices(_ context.Context) (protocol.ServicesPayload, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	projects := make([]protocol.Project, 0, len(m.projects))
	for _, p := range m.projects {
		projects = append(projects, p)
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].ID < projects[j].ID })

	services := make([]protocol.BusinessService, 0, len(m.services))
	for _, s := range m.services {
		s.Instances = []protocol.DeploymentInstance{}
		for _, inst := range m.instances {
			if inst.ServiceID == s.ID {
				s.Instances = append(s.Instances, inst)
			}
		}
		sort.Slice(s.Instances, func(i, j int) bool { return s.Instances[i].ID < s.Instances[j].ID })
		s.LinkedEndpointIDs = []string{}
		for _, ep := range m.endpoints {
			if ep.LinkedServiceID == s.ID {
				s.LinkedEndpointIDs = append(s.LinkedEndpointIDs, ep.ID)
			}
		}
		sort.Strings(s.LinkedEndpointIDs)
		if len(s.Instances) > 0 {
			s.RuntimeRollupStatus = ComputeServiceRollupStatus(s.Instances)
		}
		services = append(services, s)
	}
	sort.Slice(services, func(i, j int) bool { return services[i].ID < services[j].ID })

	return protocol.ServicesPayload{
		Projects: projects,
		Services: services,
	}, nil
}

func (m *MemStore) isEndpointProxiedLocked(domainID, fqdn string) bool {
	target := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(fqdn)), ".")
	if target == "" {
		return false
	}
	for _, r := range m.dnsRecords[domainID] {
		if strings.EqualFold(strings.TrimSpace(r.Status), "paused") {
			continue
		}
		if r.Proxied == nil || !*r.Proxied {
			continue
		}
		if strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.FQDN)), ".") == target {
			return true
		}
	}
	return false
}

func (m *MemStore) ListDomains(_ context.Context, _ time.Time) (protocol.DomainsPayload, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	domains := make([]protocol.RegisteredDomain, 0, len(m.domains))
	for _, d := range m.domains {
		domains = append(domains, d)
	}
	sort.Slice(domains, func(i, j int) bool { return domains[i].Domain < domains[j].Domain })

	endpoints := make([]protocol.HostnameEndpoint, 0, len(m.endpoints))
	for _, ep := range m.endpoints {
		ep.Proxied = m.isEndpointProxiedLocked(ep.RegisteredDomainID, ep.FQDN)
		reconcileEndpointDNS(&ep, ep.DNSStatus)
		endpoints = append(endpoints, ep)
	}
	sort.Slice(endpoints, func(i, j int) bool { return endpoints[i].FQDN < endpoints[j].FQDN })

	return protocol.DomainsPayload{
		Domains:   domains,
		Endpoints: endpoints,
	}, nil
}

func (m *MemStore) GetDeploymentInstance(_ context.Context, instanceID string) (*protocol.DeploymentInstance, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inst, ok := m.instances[instanceID]
	if !ok {
		return nil, ErrNotFound
	}
	cp := inst
	return &cp, nil
}

func (m *MemStore) UpdateDeploymentInstanceStatus(_ context.Context, instanceID, status string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	inst, ok := m.instances[instanceID]
	if !ok {
		return ErrNotFound
	}
	inst.Status = status
	inst.UpdatedAt = now.UTC().Format(time.RFC3339)
	m.instances[instanceID] = inst
	return nil
}

func (m *MemStore) ApplyDiscoveryPlan(_ context.Context, _ string, plan DiscoveryPlan, _ time.Time) (DiscoveryApplyStats, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var stats DiscoveryApplyStats
	for _, p := range plan.Projects {
		m.projects[p.ID] = p
		stats.ProjectsUpserted++
	}
	for _, s := range plan.Services {
		if prev, exists := m.services[s.ID]; exists {
			if strings.TrimSpace(s.EntryCheck.URL) == "" && strings.TrimSpace(prev.EntryCheck.URL) != "" {
				s.EntryCheck = prev.EntryCheck
			}
		}
		m.services[s.ID] = s
		stats.ServicesUpserted++
	}
	for _, inst := range plan.Instances {
		m.instances[inst.ID] = inst
		stats.InstancesUpserted++
	}
	for _, d := range plan.Domains {
		m.domains[d.ID] = d
		stats.DomainsUpserted++
	}
	for _, ep := range plan.Endpoints {
		// Mirror PG ON CONFLICT (fqdn) semantics when migrating legacy linked_service_id
		// and preserving provider-aligned recordType / expectedValue.
		existingKey := ep.ID
		for id, prev := range m.endpoints {
			if prev.FQDN == ep.FQDN {
				existingKey = id
				if ep.LinkedServiceID == "" {
					ep.LinkedServiceID = prev.LinkedServiceID
				}
				if prev.RecordType != "" {
					ep.RecordType = prev.RecordType
				}
				if prev.ExpectedValue != "" {
					ep.ExpectedValue = prev.ExpectedValue
				}
				ep.ID = id
				break
			}
		}
		m.endpoints[existingKey] = ep
		stats.EndpointsUpserted++
		if ep.LinkedServiceID != "" {
			stats.LinkedEndpoints++
		}
	}

	// Prune orphaned services (0 deployment instances) and projects (0 services).
	svcHasInst := make(map[string]bool, len(m.instances))
	for _, inst := range m.instances {
		svcHasInst[inst.ServiceID] = true
	}
	for svcID := range m.services {
		if !svcHasInst[svcID] {
			delete(m.services, svcID)
			for epID, ep := range m.endpoints {
				if ep.LinkedServiceID == svcID {
					ep.LinkedServiceID = ""
					m.endpoints[epID] = ep
				}
			}
		}
	}
	projHasSvc := make(map[string]bool, len(m.services))
	for _, svc := range m.services {
		projHasSvc[svc.ProjectID] = true
	}
	for projID := range m.projects {
		if !projHasSvc[projID] {
			delete(m.projects, projID)
		}
	}

	return stats, nil
}

func (m *MemStore) UpdateHostMeta(ctx context.Context, hostID string, req protocol.UpdateHostRequest, now time.Time) (*protocol.ServerNode, error) {
	m.mu.Lock()
	h, ok := m.hosts[hostID]
	if !ok {
		m.mu.Unlock()
		return nil, ErrNotFound
	}
	if v := strings.TrimSpace(req.Name); v != "" {
		h.Name = v
	}
	if v := strings.TrimSpace(req.Region); v != "" {
		h.Region = v
	}
	if v := strings.TrimSpace(req.Provider); v != "" {
		h.Provider = v
	}
	if v := strings.TrimSpace(req.Role); v != "" {
		h.Role = v
	}
	if v := strings.TrimSpace(req.IP); v != "" {
		h.IP = v
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	m.audits = append(m.audits, protocol.AuditLogEntry{
		ID:              NewID("aud"),
		Timestamp:       now.UTC().Format(time.RFC3339),
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     fmt.Sprintf("%s (%s)", h.Name, hostID),
		Action:          "host_update",
		Result:          protocol.AuditResultSuccess,
		Detail:          "updated host metadata",
		ViaConfirmation: false,
	})
	m.mu.Unlock()
	return m.GetHost(ctx, hostID, now)
}

func (m *MemStore) ListHostCredentials(_ context.Context, hostID string) ([]protocol.HostCredentialSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.hosts[hostID]; !ok {
		return nil, ErrNotFound
	}

	var raw []*memCred
	for _, c := range m.creds {
		if c.HostID == hostID {
			raw = append(raw, c)
		}
	}
	sort.Slice(raw, func(i, j int) bool {
		if raw[i].CreatedAt.Equal(raw[j].CreatedAt) {
			return raw[i].CredentialID > raw[j].CredentialID
		}
		return raw[i].CreatedAt.After(raw[j].CreatedAt)
	})

	out := make([]protocol.HostCredentialSummary, 0, len(raw))
	for _, c := range raw {
		out = append(out, protocol.HostCredentialSummary{
			CredentialID: c.CredentialID,
			HostID:       c.HostID,
			Label:        c.Label,
			CreatedAt:    c.CreatedAt.UTC().Format(time.RFC3339),
			LastUsedAt:   formatTimestamp(c.LastUsedAt),
			RevokedAt:    formatTimestamp(c.RevokedAt),
			Active:       c.RevokedAt == nil,
		})
	}
	return out, nil
}

func (m *MemStore) RotateHostCredential(_ context.Context, hostID, label string, revokeExisting bool, cred GeneratedCredential, actor string, now time.Time) (protocol.RotateCredentialResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	h, ok := m.hosts[hostID]
	if !ok {
		return protocol.RotateCredentialResponse{}, ErrNotFound
	}

	ts := now.UTC()
	if revokeExisting {
		for _, c := range m.creds {
			if c.HostID == hostID && c.RevokedAt == nil {
				t := ts
				c.RevokedAt = &t
			}
		}
	}
	lbl := strings.TrimSpace(label)
	if lbl == "" {
		lbl = "轮换凭据"
	}
	m.creds[cred.CredentialID] = &memCred{
		CredentialID: cred.CredentialID,
		HostID:       hostID,
		TokenHash:    cred.TokenHash,
		Label:        lbl,
		CreatedAt:    ts,
	}

	if strings.TrimSpace(actor) == "" {
		actor = "admin"
	}
	audit := protocol.AuditLogEntry{
		ID:              NewID("aud"),
		Timestamp:       ts.Format(time.RFC3339),
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     fmt.Sprintf("%s (%s)", h.Name, cred.CredentialID),
		Action:          "credential_rotate",
		Result:          protocol.AuditResultSuccess,
		Detail:          "rotated host probe credential " + cred.CredentialID,
		ViaConfirmation: true,
	}
	m.audits = append(m.audits, audit)

	return protocol.RotateCredentialResponse{
		OK:           true,
		HostID:       hostID,
		CredentialID: cred.CredentialID,
		Token:        cred.Token,
		CreatedAt:    ts.Format(time.RFC3339),
		AuditLog:     audit,
	}, nil
}

func (m *MemStore) GetHostSSHConfig(_ context.Context, hostID string) (*HostSSHConfigRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.sshConfigs[hostID]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *rec
	return &cp, nil
}

func (m *MemStore) UpsertHostSSHConfig(_ context.Context, rec HostSSHConfigRecord, _ time.Time) (*HostSSHConfigRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.hosts[rec.HostID]; !ok {
		return nil, ErrNotFound
	}
	if prev, ok := m.sshConfigs[rec.HostID]; ok {
		rec.LastTestStatus = prev.LastTestStatus
		rec.LastTestError = prev.LastTestError
		rec.LastTestedAt = prev.LastTestedAt
	}
	cp := rec
	m.sshConfigs[rec.HostID] = &cp
	out := cp
	return &out, nil
}

func (m *MemStore) UpdateHostSSHTestResult(_ context.Context, hostID, sshHost string, sshPort int, sshUser, status, errMsg string, setPubkeyInstalled bool, testedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.hosts[hostID]
	if !ok {
		return ErrNotFound
	}
	prev := m.sshConfigs[hostID]
	pubkeyInstalled := setPubkeyInstalled
	if prev != nil && prev.PubkeyInstalled {
		pubkeyInstalled = true
	}
	ts := testedAt.UTC()
	m.sshConfigs[hostID] = &HostSSHConfigRecord{
		HostID:          hostID,
		SSHHost:         strings.TrimSpace(sshHost),
		SSHPort:         sshPort,
		SSHUser:         strings.TrimSpace(sshUser),
		PubkeyInstalled: pubkeyInstalled,
		LastTestStatus:  status,
		LastTestError:   errMsg,
		LastTestedAt:    &ts,
	}
	if status == "ok" && strings.TrimSpace(h.IP) == "" && strings.TrimSpace(sshHost) != "" {
		h.IP = strings.TrimSpace(sshHost)
	}
	return nil
}

func (m *MemStore) PluginExists(_ context.Context, pluginID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if pluginID == "kernel" {
		return true, nil
	}
	for _, p := range m.plugins {
		if p.ID == pluginID {
			return true, nil
		}
	}
	return false, nil
}

func memPluginSettingKey(pluginID, scopeHostID string) string {
	return strings.TrimSpace(pluginID) + "\x00" + normalizePluginSettingsScope(scopeHostID)
}

func (m *MemStore) GetPluginSetting(_ context.Context, pluginID, scopeHostID string) (*PluginSettingsRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.pluginSettings[memPluginSettingKey(pluginID, scopeHostID)]
	if !ok {
		return nil, ErrNotFound
	}
	return clonePluginSettingsRecord(rec), nil
}

func (m *MemStore) UpsertPluginSetting(_ context.Context, rec PluginSettingsRecord, now time.Time) (*PluginSettingsRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := now.UTC()
	rec.ScopeHostID = normalizePluginSettingsScope(rec.ScopeHostID)
	cp := clonePluginSettingsRecord(&rec)
	cp.UpdatedAt = &ts
	m.pluginSettings[memPluginSettingKey(rec.PluginID, rec.ScopeHostID)] = cp
	return clonePluginSettingsRecord(cp), nil
}

func (m *MemStore) UpsertPluginSettingAudited(_ context.Context, rec PluginSettingsRecord, now time.Time, audit AuditLogInput) (*PluginSettingsRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.appendAuditLocked(audit); err != nil {
		return nil, err
	}
	ts := now.UTC()
	rec.ScopeHostID = normalizePluginSettingsScope(rec.ScopeHostID)
	cp := clonePluginSettingsRecord(&rec)
	cp.UpdatedAt = &ts
	m.pluginSettings[memPluginSettingKey(rec.PluginID, rec.ScopeHostID)] = cp
	return clonePluginSettingsRecord(cp), nil
}

func (m *MemStore) DeletePluginSettingAudited(_ context.Context, pluginID, scopeHostID string, audit AuditLogInput) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.appendAuditLocked(audit); err != nil {
		return err
	}
	delete(m.pluginSettings, memPluginSettingKey(pluginID, scopeHostID))
	return nil
}

func (m *MemStore) DeletePluginSetting(_ context.Context, pluginID, scopeHostID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := memPluginSettingKey(pluginID, scopeHostID)
	if _, ok := m.pluginSettings[key]; !ok {
		return ErrNotFound
	}
	delete(m.pluginSettings, key)
	return nil
}

func (m *MemStore) ListPluginSettings(_ context.Context, pluginID string) ([]PluginSettingsRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	filter := strings.TrimSpace(pluginID)
	out := make([]PluginSettingsRecord, 0, len(m.pluginSettings))
	for _, rec := range m.pluginSettings {
		if filter != "" && rec.PluginID != filter {
			continue
		}
		out = append(out, *clonePluginSettingsRecord(rec))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		return out[i].ScopeHostID < out[j].ScopeHostID
	})
	return out, nil
}

func (m *MemStore) GetPluginSettings(ctx context.Context, pluginID string) (*PluginSettingsRecord, error) {
	return m.GetPluginSetting(ctx, pluginID, PluginSettingsScopeGlobal)
}

func (m *MemStore) UpsertPluginSettings(ctx context.Context, rec PluginSettingsRecord, now time.Time) (*PluginSettingsRecord, error) {
	if strings.TrimSpace(rec.ScopeHostID) == "" {
		rec.ScopeHostID = PluginSettingsScopeGlobal
	}
	return m.UpsertPluginSetting(ctx, rec, now)
}

func clonePluginSettingsRecord(rec *PluginSettingsRecord) *PluginSettingsRecord {
	if rec == nil {
		return nil
	}
	var updatedAt *time.Time
	if rec.UpdatedAt != nil {
		ts := *rec.UpdatedAt
		updatedAt = &ts
	}
	out := &PluginSettingsRecord{
		PluginID:        rec.PluginID,
		ScopeHostID:     normalizePluginSettingsScope(rec.ScopeHostID),
		EncryptedConfig: rec.EncryptedConfig,
		Config:          make(map[string]string, len(rec.Config)),
		SecretsEnc:      make(map[string]string, len(rec.SecretsEnc)),
		SecretsMasked:   make(map[string]string, len(rec.SecretsMasked)),
		UpdatedBy:       rec.UpdatedBy,
		UpdatedAt:       updatedAt,
	}
	for k, v := range rec.Config {
		out.Config[k] = v
	}
	for k, v := range rec.SecretsEnc {
		out.SecretsEnc[k] = v
	}
	for k, v := range rec.SecretsMasked {
		out.SecretsMasked[k] = v
	}
	return out
}

func (m *MemStore) GetRegisteredDomain(_ context.Context, domainID string, _ time.Time) (*protocol.RegisteredDomain, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.domains[domainID]
	if !ok {
		return nil, ErrNotFound
	}
	d.RecordCount = len(m.dnsRecords[domainID])
	cp := d
	return &cp, nil
}

func (m *MemStore) UpsertSyncedDomain(_ context.Context, in SyncedDomainUpsert, now time.Time) (*protocol.RegisteredDomain, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	domain := strings.ToLower(strings.TrimSpace(in.Domain))
	domID := "dom-" + slugify(domain)
	var existing protocol.RegisteredDomain
	found := false
	for id, d := range m.domains {
		if strings.EqualFold(d.Domain, domain) {
			domID = id
			existing = d
			found = true
			break
		}
	}
	if !found {
		existing = protocol.RegisteredDomain{
			ID:          domID,
			Domain:      domain,
			Nameservers: []string{},
			Status:      "active",
		}
	}
	if in.Provider != "" {
		existing.Provider = in.Provider
		existing.ProviderZoneID = in.ProviderZoneID
		existing.ProviderAccountID = in.ProviderAccountID
		existing.ProviderAccountName = in.ProviderAccountName
	} else if in.ClearProvider != "" && existing.Provider == in.ClearProvider &&
		(in.ClearAccountID == "" || existing.ProviderAccountID == "" || existing.ProviderAccountID == in.ClearAccountID) {
		existing.Provider = ""
		existing.ProviderZoneID = ""
		existing.ProviderAccountID = ""
		existing.ProviderAccountName = ""
	}
	isGenericRegistrar := func(r string) bool {
		return r == "" ||
			r == "Cloudflare DNS" ||
			r == "阿里云 DNS" ||
			r == "腾讯云 DNS" ||
			r == "DNSPod" ||
			strings.HasPrefix(r, "待接入（")
	}
	if in.Registrar != "" {
		if !isGenericRegistrar(in.Registrar) || isGenericRegistrar(existing.Registrar) {
			existing.Registrar = in.Registrar
		}
	} else if strings.HasPrefix(existing.Registrar, "待接入（") {
		existing.Registrar = ""
	}
	if strings.HasPrefix(existing.OwnerNote, "由主宿主机 Nginx 站点自动发现") {
		existing.OwnerNote = ""
	}
	if in.AutoRenew != nil {
		existing.AutoRenew = *in.AutoRenew
	}
	if in.RegisteredAt != nil {
		existing.RegisteredAt = in.RegisteredAt.UTC().Format(time.RFC3339)
	}
	if in.ExpiresAt != nil {
		existing.ExpiresAt = in.ExpiresAt.UTC().Format(time.RFC3339)
		existing.DaysUntilExpiry = int(math.Floor(in.ExpiresAt.Sub(now).Hours() / 24.0))
	}
	if len(in.Nameservers) > 0 {
		existing.Nameservers = append([]string(nil), in.Nameservers...)
	}
	if in.DNSSEC != nil {
		existing.DNSSEC = *in.DNSSEC
	}
	if in.Status != "" {
		existing.Status = in.Status
	}
	ts := in.SyncedAt.UTC()
	if ts.IsZero() {
		ts = now.UTC()
	}
	existing.LastSyncedAt = ts.Format(time.RFC3339)
	existing.SyncError = in.SyncError
	existing.RecordCount = len(m.dnsRecords[domID])
	m.domains[domID] = existing
	cp := existing
	return &cp, nil
}

func (m *MemStore) ReplaceDomainDNSRecords(_ context.Context, domainID, provider string, records []protocol.DNSRecord, syncedAt time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	kept := make([]protocol.DNSRecord, 0, len(records))
	for _, r := range m.dnsRecords[domainID] {
		if r.Provider != provider {
			kept = append(kept, r)
		}
	}
	for _, r := range records {
		if r.ID == "" {
			r.ID = fmt.Sprintf("dnsrec-%s-%s", provider, slugify(r.ProviderRecordID))
		}
		r.RegisteredDomainID = domainID
		r.Provider = provider
		r.SyncedAt = syncedAt.UTC().Format(time.RFC3339)
		kept = append(kept, r)
	}
	m.dnsRecords[domainID] = kept
	if d, ok := m.domains[domainID]; ok {
		d.RecordCount = len(kept)
		m.domains[domainID] = d
	}

	authMap := buildAuthoritativeEndpointMap(records)
	updated := 0
	for id, ep := range m.endpoints {
		if ep.RegisteredDomainID != domainID {
			continue
		}
		key := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(ep.FQDN)), ".")
		if auth, ok := authMap[key]; ok {
			if ep.RecordType != auth.recType || ep.ExpectedValue != auth.value {
				ep.RecordType = auth.recType
				ep.ExpectedValue = auth.value
				m.endpoints[id] = ep
				updated++
			}
		}
	}
	return updated, nil
}

func (m *MemStore) ListDomainDNSRecords(_ context.Context, domainID string) ([]protocol.DNSRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.dnsRecords[domainID]
	out := make([]protocol.DNSRecord, len(src))
	copy(out, src)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		if out[i].FQDN != out[j].FQDN {
			return out[i].FQDN < out[j].FQDN
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) GetDomainDNSRecord(_ context.Context, domainID, recordID string) (*protocol.DNSRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.dnsRecords[domainID] {
		if r.ID == recordID || r.ProviderRecordID == recordID {
			cp := r
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *MemStore) UpsertDomainDNSRecord(_ context.Context, rec protocol.DNSRecord, syncedAt time.Time) (*protocol.DNSRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec.ID == "" {
		rec.ID = fmt.Sprintf("dnsrec-%s-%s", rec.Provider, slugify(rec.ProviderRecordID))
	}
	rec.SyncedAt = syncedAt.UTC().Format(time.RFC3339)
	list := m.dnsRecords[rec.RegisteredDomainID]
	replaced := false
	for i := range list {
		if list[i].ID == rec.ID || (list[i].Provider == rec.Provider && list[i].ProviderRecordID == rec.ProviderRecordID) {
			rec.ID = list[i].ID
			list[i] = rec
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, rec)
	}
	m.dnsRecords[rec.RegisteredDomainID] = list
	if d, ok := m.domains[rec.RegisteredDomainID]; ok {
		d.RecordCount = len(list)
		m.domains[rec.RegisteredDomainID] = d
	}
	cp := rec
	return &cp, nil
}

func (m *MemStore) DeleteDomainDNSRecord(_ context.Context, domainID, recordID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.dnsRecords[domainID]
	for i, r := range list {
		if r.ID == recordID || r.ProviderRecordID == recordID {
			m.dnsRecords[domainID] = append(list[:i], list[i+1:]...)
			if d, ok := m.domains[domainID]; ok {
				d.RecordCount = len(m.dnsRecords[domainID])
				m.domains[domainID] = d
			}
			return nil
		}
	}
	return ErrNotFound
}

func (m *MemStore) GetHostnameEndpoint(_ context.Context, endpointID string, _ time.Time) (*protocol.HostnameEndpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ep, ok := m.endpoints[endpointID]
	if !ok {
		return nil, ErrNotFound
	}
	cp := ep
	cp.Proxied = m.isEndpointProxiedLocked(cp.RegisteredDomainID, cp.FQDN)
	reconcileEndpointDNS(&cp, cp.DNSStatus)
	return &cp, nil
}

func (m *MemStore) RecordEndpointObservation(_ context.Context, obs EndpointProbeObservation, now time.Time) (*protocol.HostnameEndpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ep, ok := m.endpoints[obs.EndpointID]
	if !ok {
		return nil, ErrNotFound
	}
	ep.ObservedValue = obs.ObservedValue
	ep.DNSMatch = obs.DNSMatch
	ep.DNSStatus = obs.DNSStatus
	ep.ObservedFrom = obs.ObservedFrom
	obsAt := obs.ObservedAt.UTC()
	if obsAt.IsZero() {
		obsAt = now.UTC()
	}
	ep.ObservedAt = obsAt.Format(time.RFC3339)
	ep.TLSStatus = obs.TLSStatus
	ep.TLSIssuer = obs.TLSIssuer
	if obs.TLSExpiresAt != nil {
		s := obs.TLSExpiresAt.UTC().Format(time.RFC3339)
		ep.TLSExpiresAt = &s
	} else {
		ep.TLSExpiresAt = nil
	}
	ep.TLSDaysLeft = obs.TLSDaysLeft
	ep.HTTPStatus = obs.HTTPStatus
	ep.HTTPLatencyMs = obs.HTTPLatencyMs
	ep.EndpointHealth = obs.EndpointHealth
	m.endpoints[obs.EndpointID] = ep
	cp := ep
	cp.Proxied = m.isEndpointProxiedLocked(cp.RegisteredDomainID, cp.FQDN)
	reconcileEndpointDNS(&cp, cp.DNSStatus)
	return &cp, nil
}

func cloneDNSProviderAccount(rec *DNSProviderAccountRecord) *DNSProviderAccountRecord {
	if rec == nil {
		return nil
	}
	out := &DNSProviderAccountRecord{
		ID:              rec.ID,
		Provider:        rec.Provider,
		Name:            rec.Name,
		Note:            rec.Note,
		Enabled:         rec.Enabled,
		SecretsEnc:      make(map[string]string, len(rec.SecretsEnc)),
		SecretsMasked:   make(map[string]string, len(rec.SecretsMasked)),
		LastTestedAt:    rec.LastTestedAt,
		LastTestMessage: rec.LastTestMessage,
		CreatedAt:       rec.CreatedAt,
		UpdatedAt:       rec.UpdatedAt,
	}
	if rec.LastTestOK != nil {
		v := *rec.LastTestOK
		out.LastTestOK = &v
	}
	for k, v := range rec.SecretsEnc {
		out.SecretsEnc[k] = v
	}
	for k, v := range rec.SecretsMasked {
		out.SecretsMasked[k] = v
	}
	return out
}

func (m *MemStore) ListDNSProviderAccounts(_ context.Context) ([]DNSProviderAccountRecord, map[string]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	accounts := make([]DNSProviderAccountRecord, 0, len(m.dnsAccounts))
	for _, a := range m.dnsAccounts {
		accounts = append(accounts, *cloneDNSProviderAccount(a))
	}
	sort.Slice(accounts, func(i, j int) bool {
		if accounts[i].Provider != accounts[j].Provider {
			return accounts[i].Provider < accounts[j].Provider
		}
		if !accounts[i].CreatedAt.Equal(accounts[j].CreatedAt) {
			return accounts[i].CreatedAt.Before(accounts[j].CreatedAt)
		}
		return accounts[i].ID < accounts[j].ID
	})

	counts := make(map[string]int, len(accounts))
	for _, d := range m.domains {
		if d.ProviderAccountID != "" {
			counts[d.ProviderAccountID]++
		}
	}
	return accounts, counts, nil
}

func (m *MemStore) GetDNSProviderAccount(_ context.Context, id string) (*DNSProviderAccountRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.dnsAccounts[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneDNSProviderAccount(a), nil
}

func (m *MemStore) UpsertDNSProviderAccount(_ context.Context, rec DNSProviderAccountRecord, now time.Time) (*DNSProviderAccountRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := now.UTC()
	cp := cloneDNSProviderAccount(&rec)
	cp.Name = strings.TrimSpace(cp.Name)
	cp.Note = strings.TrimSpace(cp.Note)
	if prev, ok := m.dnsAccounts[rec.ID]; ok {
		cp.CreatedAt = prev.CreatedAt
		cp.LastTestedAt = prev.LastTestedAt
		cp.LastTestOK = prev.LastTestOK
		cp.LastTestMessage = prev.LastTestMessage
	} else {
		cp.CreatedAt = ts
	}
	cp.UpdatedAt = ts
	m.dnsAccounts[rec.ID] = cp

	// Propagate rename to bound domains.
	for id, d := range m.domains {
		if d.ProviderAccountID == rec.ID {
			d.ProviderAccountName = rec.Name
			m.domains[id] = d
		}
	}
	return cloneDNSProviderAccount(cp), nil
}

func (m *MemStore) UpdateDNSProviderAccountTestResult(_ context.Context, id string, testedAt time.Time, ok bool, message string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, exists := m.dnsAccounts[id]
	if !exists {
		return ErrNotFound
	}
	ts := testedAt.UTC()
	v := ok
	a.LastTestedAt = &ts
	a.LastTestOK = &v
	a.LastTestMessage = message
	a.UpdatedAt = ts
	return nil
}

func (m *MemStore) DeleteDNSProviderAccount(_ context.Context, id string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, exists := m.dnsAccounts[id]
	if !exists {
		return ErrNotFound
	}
	if len(m.dnsCertRefs[id]) > 0 {
		return ErrResourceInUse
	}
	for domID, d := range m.domains {
		if d.ProviderAccountID == id {
			// Clear records for this provider on detached domains.
			var kept []protocol.DNSRecord
			for _, r := range m.dnsRecords[domID] {
				if r.Provider != a.Provider {
					kept = append(kept, r)
				}
			}
			m.dnsRecords[domID] = kept
			d.Provider = ""
			d.ProviderZoneID = ""
			d.ProviderAccountID = ""
			d.ProviderAccountName = ""
			d.RecordCount = len(kept)
			m.domains[domID] = d
		}
	}
	delete(m.dnsAccounts, id)
	return nil
}

func (m *MemStore) BackfillLegacyDomainAccount(_ context.Context, provider, accountID, accountName string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, d := range m.domains {
		if d.Provider == provider && d.ProviderAccountID == "" {
			d.ProviderAccountID = accountID
			d.ProviderAccountName = accountName
			m.domains[id] = d
		}
	}
	return nil
}

func (m *MemStore) ListDNSAccountCertificateRefs(_ context.Context, accountID string) ([]protocol.DNSAccountCertificateRef, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.dnsCertRefs[accountID]
	out := make([]protocol.DNSAccountCertificateRef, len(src))
	copy(out, src)
	sort.Slice(out, func(i, j int) bool {
		if out[i].CertificateID != out[j].CertificateID {
			return out[i].CertificateID < out[j].CertificateID
		}
		return out[i].Usage < out[j].Usage
	})
	return out, nil
}

func (m *MemStore) CountDNSAccountCertificateRefs(_ context.Context) (map[string]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := make(map[string]int, len(m.dnsCertRefs))
	for accID, refs := range m.dnsCertRefs {
		seen := make(map[string]struct{}, len(refs))
		for _, ref := range refs {
			seen[ref.CertificateID] = struct{}{}
		}
		if len(seen) > 0 {
			counts[accID] = len(seen)
		}
	}
	return counts, nil
}

func (m *MemStore) ReplaceCertificateDNSAccountRefs(_ context.Context, certificateID, certificateName string, refs []DNSAccountRefBinding, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	certID := strings.TrimSpace(certificateID)
	if certID == "" {
		return fmt.Errorf("certificate id is required")
	}
	// Pre-validate all referenced DNS accounts BEFORE mutating state (atomic rollback parity with PGStore).
	type key struct {
		accID string
		usage string
	}
	seen := make(map[key]struct{}, len(refs))
	cleanBindings := make([]key, 0, len(refs))
	for _, b := range refs {
		accID := strings.TrimSpace(b.AccountID)
		if accID == "" {
			continue
		}
		if _, ok := m.dnsAccounts[accID]; !ok {
			return fmt.Errorf("dns provider account %s: %w", accID, ErrNotFound)
		}
		usage := strings.TrimSpace(b.Usage)
		if usage == "" {
			usage = "default"
		}
		k := key{accID: accID, usage: usage}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		cleanBindings = append(cleanBindings, k)
	}
	// Remove previous refs for this certificate across all accounts.
	for accID, list := range m.dnsCertRefs {
		kept := list[:0]
		for _, item := range list {
			if item.CertificateID != certID {
				kept = append(kept, item)
			}
		}
		if len(kept) == 0 {
			delete(m.dnsCertRefs, accID)
		} else {
			m.dnsCertRefs[accID] = kept
		}
	}
	cleanName := strings.TrimSpace(certificateName)
	for _, k := range cleanBindings {
		m.dnsCertRefs[k.accID] = append(m.dnsCertRefs[k.accID], protocol.DNSAccountCertificateRef{
			CertificateID:   certID,
			CertificateName: cleanName,
			Usage:           k.usage,
		})
	}
	return nil
}

// ============================================================================
// ACME Accounts (MemStore)
// ============================================================================

func cloneACMEAccount(rec *ACMEAccountRecord) *ACMEAccountRecord {
	if rec == nil {
		return nil
	}
	cp := *rec
	return &cp
}

func (m *MemStore) ListACMEAccounts(_ context.Context) ([]ACMEAccountRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ACMEAccountRecord, 0, len(m.acmeAccounts))
	for _, rec := range m.acmeAccounts {
		out = append(out, *cloneACMEAccount(rec))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDefault != out[j].IsDefault {
			return out[i].IsDefault
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) GetACMEAccount(_ context.Context, id string) (*ACMEAccountRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.acmeAccounts[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneACMEAccount(rec), nil
}

func (m *MemStore) UpsertACMEAccount(_ context.Context, rec ACMEAccountRecord, now time.Time) (*ACMEAccountRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := now.UTC()
	if rec.IsDefault {
		for _, other := range m.acmeAccounts {
			if other.ID != rec.ID && other.IsDefault {
				other.IsDefault = false
				other.UpdatedAt = ts
			}
		}
	}
	existing, exists := m.acmeAccounts[rec.ID]
	createdAt := ts
	if exists && !existing.CreatedAt.IsZero() {
		createdAt = existing.CreatedAt
	} else if !rec.CreatedAt.IsZero() {
		createdAt = rec.CreatedAt.UTC()
	}
	cp := rec
	if exists {
		cp.CAProvider = existing.CAProvider
	}
	cp.CreatedAt = createdAt
	cp.UpdatedAt = ts
	if strings.TrimSpace(cp.Status) == "" {
		cp.Status = protocol.ACMEAccountStatusReady
	}
	m.acmeAccounts[cp.ID] = &cp
	return cloneACMEAccount(&cp), nil
}

func (m *MemStore) UpdateACMEAccountRegistration(_ context.Context, id, accountURI, status, lastError string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.acmeAccounts[id]
	if !ok {
		return ErrNotFound
	}
	rec.AccountURI = strings.TrimSpace(accountURI)
	if st := strings.TrimSpace(status); st != "" {
		rec.Status = st
	}
	rec.LastError = strings.TrimSpace(lastError)
	rec.UpdatedAt = now.UTC()
	return nil
}

func (m *MemStore) DeleteACMEAccount(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.acmeAccounts[id]; !ok {
		return ErrNotFound
	}
	for _, cert := range m.managedCerts {
		if cert.ACMEAccountID == id {
			return ErrResourceInUse
		}
	}
	delete(m.acmeAccounts, id)
	return nil
}

func (m *MemStore) CountACMEAccountCertificates(_ context.Context) (map[string]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := make(map[string]int)
	for _, cert := range m.managedCerts {
		if cert.ACMEAccountID != "" {
			counts[cert.ACMEAccountID]++
		}
	}
	return counts, nil
}

func (m *MemStore) ListACMEAccountCertificateRefs(_ context.Context, acmeAccountID string) ([]protocol.DNSAccountCertificateRef, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []protocol.DNSAccountCertificateRef{}
	for _, cert := range m.managedCerts {
		if cert.ACMEAccountID == acmeAccountID {
			out = append(out, protocol.DNSAccountCertificateRef{
				CertificateID:   cert.ID,
				CertificateName: cert.Name,
				Usage:           "acme_account",
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CertificateID < out[j].CertificateID })
	return out, nil
}

// ============================================================================
// Managed Certificates & Execution Runs (MemStore)
// ============================================================================

func cloneManagedCertificate(rec *ManagedCertificateRecord) *ManagedCertificateRecord {
	if rec == nil {
		return nil
	}
	cp := *rec
	if rec.Domains != nil {
		cp.Domains = append([]string{}, rec.Domains...)
	} else {
		cp.Domains = []string{}
	}
	if rec.ValidationRules != nil {
		cp.ValidationRules = append([]protocol.CertificateDomainValidationRule{}, rec.ValidationRules...)
	} else {
		cp.ValidationRules = []protocol.CertificateDomainValidationRule{}
	}
	if rec.CertSANs != nil {
		cp.CertSANs = append([]string{}, rec.CertSANs...)
	} else {
		cp.CertSANs = []string{}
	}
	if rec.CertNotBefore != nil {
		t := *rec.CertNotBefore
		cp.CertNotBefore = &t
	}
	if rec.CertNotAfter != nil {
		t := *rec.CertNotAfter
		cp.CertNotAfter = &t
	}
	if rec.LastIssuedAt != nil {
		t := *rec.LastIssuedAt
		cp.LastIssuedAt = &t
	}
	if rec.NextRetryAt != nil {
		t := *rec.NextRetryAt
		cp.NextRetryAt = &t
	}
	return &cp
}

func cloneCertificateRun(rec *CertificateRunRecord) *CertificateRunRecord {
	if rec == nil {
		return nil
	}
	cp := *rec
	if rec.FinishedAt != nil {
		t := *rec.FinishedAt
		cp.FinishedAt = &t
	}
	return &cp
}

func (m *MemStore) replaceCertDNSRefsLocked(certID, certName string, refs []DNSAccountRefBinding) error {
	// Validate all referenced DNS accounts exist before mutating.
	for _, b := range refs {
		accID := strings.TrimSpace(b.AccountID)
		if accID == "" {
			continue
		}
		if _, ok := m.dnsAccounts[accID]; !ok {
			return fmt.Errorf("dns provider account %s: %w", accID, ErrNotFound)
		}
	}
	for accID, list := range m.dnsCertRefs {
		kept := list[:0]
		for _, item := range list {
			if item.CertificateID != certID {
				kept = append(kept, item)
			}
		}
		if len(kept) == 0 {
			delete(m.dnsCertRefs, accID)
		} else {
			m.dnsCertRefs[accID] = kept
		}
	}
	type refKey struct {
		accID string
		usage string
	}
	seen := make(map[refKey]struct{}, len(refs))
	for _, b := range refs {
		accID := strings.TrimSpace(b.AccountID)
		if accID == "" {
			continue
		}
		usage := strings.TrimSpace(b.Usage)
		if usage == "" {
			usage = "default"
		}
		k := refKey{accID: accID, usage: usage}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		m.dnsCertRefs[accID] = append(m.dnsCertRefs[accID], protocol.DNSAccountCertificateRef{
			CertificateID:   certID,
			CertificateName: strings.TrimSpace(certName),
			Usage:           usage,
		})
	}
	return nil
}

func (m *MemStore) ListManagedCertificates(_ context.Context) ([]ManagedCertificateRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ManagedCertificateRecord, 0, len(m.managedCerts))
	for _, rec := range m.managedCerts {
		out = append(out, *cloneManagedCertificate(rec))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) GetManagedCertificate(_ context.Context, id string) (*ManagedCertificateRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.managedCerts[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneManagedCertificate(rec), nil
}

func (m *MemStore) UpsertManagedCertificate(_ context.Context, rec ManagedCertificateRecord, dnsRefs []DNSAccountRefBinding, now time.Time) (*ManagedCertificateRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.acmeAccounts[strings.TrimSpace(rec.ACMEAccountID)]; !ok {
		return nil, fmt.Errorf("acme account %s: %w", rec.ACMEAccountID, ErrNotFound)
	}
	if err := m.replaceCertDNSRefsLocked(rec.ID, rec.Name, dnsRefs); err != nil {
		return nil, err
	}
	ts := now.UTC()
	existing, exists := m.managedCerts[rec.ID]
	var cp *ManagedCertificateRecord
	if exists {
		// Config upsert ONLY mutates configuration fields and NEVER overwrites issuance-owned columns.
		cp = cloneManagedCertificate(existing)
		cp.Name = rec.Name
		cp.ACMEAccountID = rec.ACMEAccountID
		if rec.Domains != nil {
			cp.Domains = append([]string{}, rec.Domains...)
		} else {
			cp.Domains = []string{}
		}
		cp.RegisteredDomainID = rec.RegisteredDomainID
		cp.HostnameEndpointID = rec.HostnameEndpointID
		cp.KeyAlgorithm = rec.KeyAlgorithm
		cp.ValidationMode = rec.ValidationMode
		cp.DefaultDNSAccountID = rec.DefaultDNSAccountID
		cp.DelegationTargetFQDN = rec.DelegationTargetFQDN
		if rec.ValidationRules != nil {
			cp.ValidationRules = append([]protocol.CertificateDomainValidationRule{}, rec.ValidationRules...)
		} else {
			cp.ValidationRules = []protocol.CertificateDomainValidationRule{}
		}
		cp.AutoRenew = rec.AutoRenew
		cp.RenewBeforeDays = rec.RenewBeforeDays
		cp.UpdatedAt = ts
	} else {
		cp = cloneManagedCertificate(&rec)
		if cp.CreatedAt.IsZero() {
			cp.CreatedAt = ts
		}
		cp.UpdatedAt = ts
	}
	m.managedCerts[cp.ID] = cp
	return cloneManagedCertificate(cp), nil
}

func (m *MemStore) UpdateManagedCertificateIssuanceState(_ context.Context, rec ManagedCertificateRecord, now time.Time) (*ManagedCertificateRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.managedCerts[rec.ID]
	if !ok {
		return nil, ErrNotFound
	}
	cp := cloneManagedCertificate(existing)
	cp.Status = rec.Status
	cp.CertSerial = rec.CertSerial
	cp.CertFingerprint = rec.CertFingerprint
	cp.CertIssuer = rec.CertIssuer
	cp.CertNotBefore = rec.CertNotBefore
	cp.CertNotAfter = rec.CertNotAfter
	if rec.CertSANs != nil {
		cp.CertSANs = append([]string{}, rec.CertSANs...)
	} else {
		cp.CertSANs = []string{}
	}
	cp.FullchainPEMEnc = rec.FullchainPEMEnc
	cp.PrivkeyPEMEnc = rec.PrivkeyPEMEnc
	cp.LastIssuedAt = rec.LastIssuedAt
	cp.LastError = rec.LastError
	cp.ConsecutiveFailures = rec.ConsecutiveFailures
	cp.NextRetryAt = rec.NextRetryAt
	cp.UpdatedAt = now.UTC()
	m.managedCerts[cp.ID] = cloneManagedCertificate(cp)
	return cloneManagedCertificate(cp), nil
}

func (m *MemStore) DeleteManagedCertificate(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.managedCerts[id]; !ok {
		return ErrNotFound
	}
	delete(m.managedCerts, id)
	delete(m.certRuns, id)
	for tid, tRec := range m.certDeployTargets {
		if tRec.ManagedCertificateID == id {
			delete(m.certDeployTargets, tid)
		}
	}
	_ = m.replaceCertDNSRefsLocked(id, "", nil)
	return nil
}

func cloneCertDeployTarget(rec *CertificateDeployTargetRecord) *CertificateDeployTargetRecord {
	if rec == nil {
		return nil
	}
	cp := *rec
	if len(rec.ConfigJSON) == 0 {
		cp.ConfigJSON = json.RawMessage(`{}`)
	} else {
		cp.ConfigJSON = append(json.RawMessage(nil), rec.ConfigJSON...)
	}
	if rec.LastDeployedAt != nil {
		t := *rec.LastDeployedAt
		cp.LastDeployedAt = &t
	}
	return &cp
}

func sortCertDeployTargets(list []CertificateDeployTargetRecord) {
	sort.Slice(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.Before(list[j].CreatedAt)
		}
		return list[i].ID < list[j].ID
	})
}

func (m *MemStore) ListCertificateDeployTargets(_ context.Context, certificateID string) ([]CertificateDeployTargetRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	certID := strings.TrimSpace(certificateID)
	out := make([]CertificateDeployTargetRecord, 0)
	for _, rec := range m.certDeployTargets {
		if rec.ManagedCertificateID == certID {
			out = append(out, *cloneCertDeployTarget(rec))
		}
	}
	sortCertDeployTargets(out)
	return out, nil
}

func (m *MemStore) ListAllCertificateDeployTargets(_ context.Context) ([]CertificateDeployTargetRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]CertificateDeployTargetRecord, 0, len(m.certDeployTargets))
	for _, rec := range m.certDeployTargets {
		out = append(out, *cloneCertDeployTarget(rec))
	}
	sortCertDeployTargets(out)
	return out, nil
}

func (m *MemStore) ListCertificateDeployTargetsByHost(_ context.Context, hostID string) ([]CertificateDeployTargetRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	hID := strings.TrimSpace(hostID)
	out := make([]CertificateDeployTargetRecord, 0)
	for _, rec := range m.certDeployTargets {
		if rec.HostID == hID {
			out = append(out, *cloneCertDeployTarget(rec))
		}
	}
	sortCertDeployTargets(out)
	return out, nil
}

func (m *MemStore) GetCertificateDeployTarget(_ context.Context, certificateID, targetID string) (*CertificateDeployTargetRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.certDeployTargets[strings.TrimSpace(targetID)]
	if !ok || rec.ManagedCertificateID != strings.TrimSpace(certificateID) {
		return nil, ErrNotFound
	}
	return cloneCertDeployTarget(rec), nil
}

func (m *MemStore) UpsertCertificateDeployTarget(_ context.Context, rec CertificateDeployTargetRecord, now time.Time) (*CertificateDeployTargetRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	certID := strings.TrimSpace(rec.ManagedCertificateID)
	if _, ok := m.managedCerts[certID]; !ok {
		return nil, ErrNotFound
	}
	ts := now.UTC()
	targetID := strings.TrimSpace(rec.ID)
	existing, exists := m.certDeployTargets[targetID]
	var cp *CertificateDeployTargetRecord
	if exists {
		cp = cloneCertDeployTarget(existing)
		cp.Name = strings.TrimSpace(rec.Name)
		cp.Enabled = rec.Enabled
		cp.TargetType = strings.TrimSpace(rec.TargetType)
		cp.HostID = strings.TrimSpace(rec.HostID)
		if len(rec.ConfigJSON) == 0 {
			cp.ConfigJSON = json.RawMessage(`{}`)
		} else {
			cp.ConfigJSON = append(json.RawMessage(nil), rec.ConfigJSON...)
		}
		cp.UpdatedAt = ts
	} else {
		cp = cloneCertDeployTarget(&rec)
		cp.ID = targetID
		cp.ManagedCertificateID = certID
		cp.Name = strings.TrimSpace(rec.Name)
		cp.TargetType = strings.TrimSpace(rec.TargetType)
		cp.HostID = strings.TrimSpace(rec.HostID)
		if strings.TrimSpace(cp.Status) == "" {
			cp.Status = protocol.CertDeployTargetStatusIdle
		}
		if cp.CreatedAt.IsZero() {
			cp.CreatedAt = ts
		}
		cp.UpdatedAt = ts
	}
	m.certDeployTargets[targetID] = cp
	return cloneCertDeployTarget(cp), nil
}

func (m *MemStore) UpdateCertificateDeployTargetState(
	_ context.Context,
	targetID, status, lastDeployedFingerprint, lastError string,
	lastDeployedAt *time.Time,
	now time.Time,
) (*CertificateDeployTargetRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.certDeployTargets[strings.TrimSpace(targetID)]
	if !ok {
		return nil, ErrNotFound
	}
	cp := cloneCertDeployTarget(existing)
	cp.Status = strings.TrimSpace(status)
	cp.LastDeployedFingerprint = strings.TrimSpace(lastDeployedFingerprint)
	cp.LastError = strings.TrimSpace(lastError)
	if lastDeployedAt != nil {
		t := lastDeployedAt.UTC()
		cp.LastDeployedAt = &t
	} else {
		cp.LastDeployedAt = nil
	}
	cp.UpdatedAt = now.UTC()
	m.certDeployTargets[cp.ID] = cp
	return cloneCertDeployTarget(cp), nil
}

func (m *MemStore) DeleteCertificateDeployTarget(_ context.Context, certificateID, targetID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tid := strings.TrimSpace(targetID)
	rec, ok := m.certDeployTargets[tid]
	if !ok || rec.ManagedCertificateID != strings.TrimSpace(certificateID) {
		return ErrNotFound
	}
	delete(m.certDeployTargets, tid)
	return nil
}

func (m *MemStore) CreateCertificateRun(_ context.Context, run CertificateRunRecord) (*CertificateRunRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.managedCerts[run.CertificateID]; !ok {
		return nil, ErrNotFound
	}
	cp := cloneCertificateRun(&run)
	m.certRuns[run.CertificateID] = append(m.certRuns[run.CertificateID], cp)
	return cloneCertificateRun(cp), nil
}

func (m *MemStore) UpdateCertificateRun(_ context.Context, run CertificateRunRecord) (*CertificateRunRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	applyMutable := func(dst *CertificateRunRecord) *CertificateRunRecord {
		dst.Status = strings.TrimSpace(run.Status)
		dst.Summary = strings.TrimSpace(run.Summary)
		dst.Output = run.Output
		dst.ErrorMessage = strings.TrimSpace(run.ErrorMessage)
		dst.CertFingerprint = strings.TrimSpace(run.CertFingerprint)
		if run.FinishedAt != nil {
			ft := run.FinishedAt.UTC()
			dst.FinishedAt = &ft
		} else {
			dst.FinishedAt = nil
		}
		return cloneCertificateRun(dst)
	}
	if certID := strings.TrimSpace(run.CertificateID); certID != "" {
		list := m.certRuns[certID]
		for i := range list {
			if list[i].ID == run.ID {
				return applyMutable(list[i]), nil
			}
		}
		return nil, ErrNotFound
	}
	for _, list := range m.certRuns {
		for i := range list {
			if list[i].ID == run.ID {
				return applyMutable(list[i]), nil
			}
		}
	}
	return nil, ErrNotFound
}

func (m *MemStore) ListCertificateRuns(_ context.Context, certificateID string, limit int) ([]CertificateRunRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	src := m.certRuns[certificateID]
	out := make([]CertificateRunRecord, 0, len(src))
	for _, r := range src {
		out = append(out, *cloneCertificateRun(r))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.After(out[j].StartedAt)
		}
		return out[i].ID > out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ============================================================================
// Native Claude AI Control Plane (MemStore)
// ============================================================================

func cloneClaudeConfig(rec *ClaudeConfigRecord) *ClaudeConfigRecord {
	if rec == nil {
		def := DefaultClaudeConfigRecord()
		return &def
	}
	cp := *rec
	cp.CustomModels = append([]string{}, rec.CustomModels...)
	return &cp
}

func (m *MemStore) GetClaudeConfig(_ context.Context) (*ClaudeConfigRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneClaudeConfig(m.claudeConfig), nil
}

func (m *MemStore) UpsertClaudeConfig(_ context.Context, rec ClaudeConfigRecord, now time.Time) (*ClaudeConfigRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec.ID == "" {
		rec.ID = "default"
	}
	rec.APIFormat = normalizeAPIFormatDefault(rec.APIFormat)
	rec.UpdatedAt = now.UTC()
	m.claudeConfig = cloneClaudeConfig(&rec)
	return cloneClaudeConfig(m.claudeConfig), nil
}

func (m *MemStore) ListClaudeHostPolicies(_ context.Context) (map[string]ClaudeHostPolicyRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]ClaudeHostPolicyRecord, len(m.claudePolicies))
	for k, v := range m.claudePolicies {
		cp := *v
		if v.DebugShellExpiresAt != nil {
			t := *v.DebugShellExpiresAt
			cp.DebugShellExpiresAt = &t
		}
		out[k] = cp
	}
	return out, nil
}

func (m *MemStore) GetClaudeHostPolicy(_ context.Context, hostID string) (*ClaudeHostPolicyRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.claudePolicies[hostID]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *p
	if p.DebugShellExpiresAt != nil {
		t := *p.DebugShellExpiresAt
		cp.DebugShellExpiresAt = &t
	}
	return &cp, nil
}

func (m *MemStore) UpsertClaudeHostPolicy(_ context.Context, rec ClaudeHostPolicyRecord, now time.Time) (*ClaudeHostPolicyRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := rec
	cp.UpdatedAt = now.UTC()
	if rec.DebugShellExpiresAt != nil {
		t := rec.DebugShellExpiresAt.UTC()
		cp.DebugShellExpiresAt = &t
	}
	m.claudePolicies[rec.HostID] = &cp
	out := cp
	return &out, nil
}

func (m *MemStore) ListClaudeSessions(_ context.Context, filter ClaudeSessionFilter) ([]protocol.ClaudeSessionSummaryDTO, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	q := strings.ToLower(strings.TrimSpace(filter.Query))
	out := make([]protocol.ClaudeSessionSummaryDTO, 0, len(m.claudeSessions))
	for _, s := range m.claudeSessions {
		if filter.ScopeType != "" && s.ScopeType != filter.ScopeType {
			continue
		}
		if filter.HostID != "" && (s.ScopeType != "host" || s.ScopeTargetID != filter.HostID) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(s.Title), q) && !strings.Contains(strings.ToLower(s.ScopeLabel), q) {
			continue
		}
		cp := *s
		cp.MessageCount = len(m.claudeMessages[s.ID])
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID > out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemStore) CreateClaudeSession(_ context.Context, sess protocol.ClaudeSessionSummaryDTO, now time.Time) (*protocol.ClaudeSessionSummaryDTO, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := now.UTC().Format(time.RFC3339)
	sess.CreatedAt = ts
	sess.UpdatedAt = ts
	cp := sess
	m.claudeSessions[sess.ID] = &cp
	return &sess, nil
}

func (m *MemStore) GetClaudeSessionDetail(_ context.Context, id string) (*protocol.ClaudeSessionDetailDTO, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.claudeSessions[id]
	if !ok {
		return nil, ErrNotFound
	}
	sum := *s
	msgs := make([]protocol.ClaudeMessageDTO, 0, len(m.claudeMessages[id]))
	for _, msg := range m.claudeMessages[id] {
		mc := msg
		if mc.ToolCalls == nil {
			mc.ToolCalls = []protocol.ClaudeToolCallRecord{}
		} else {
			mc.ToolCalls = append([]protocol.ClaudeToolCallRecord{}, mc.ToolCalls...)
		}
		msgs = append(msgs, mc)
	}
	sum.MessageCount = len(msgs)

	apprs := []protocol.ClaudeApprovalDTO{}
	for _, a := range m.claudeApprovals {
		if a.SessionID == id && a.Status == "pending" {
			apprs = append(apprs, *a)
		}
	}
	sort.Slice(apprs, func(i, j int) bool { return apprs[i].CreatedAt < apprs[j].CreatedAt })

	return &protocol.ClaudeSessionDetailDTO{
		ClaudeSessionSummaryDTO: sum,
		Messages:                msgs,
		PendingApprovals:        apprs,
	}, nil
}

func (m *MemStore) UpdateClaudeSession(_ context.Context, id string, title, model, thinkingEffort *string, now time.Time) (*protocol.ClaudeSessionSummaryDTO, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.claudeSessions[id]
	if !ok {
		return nil, ErrNotFound
	}
	if title != nil {
		s.Title = strings.TrimSpace(*title)
	}
	if model != nil {
		s.Model = strings.TrimSpace(*model)
	}
	if thinkingEffort != nil {
		s.ThinkingEffort = strings.TrimSpace(*thinkingEffort)
	}
	s.UpdatedAt = now.UTC().Format(time.RFC3339)
	cp := *s
	cp.MessageCount = len(m.claudeMessages[id])
	return &cp, nil
}

func (m *MemStore) UpdateClaudeSessionCLIState(_ context.Context, id, cliSessionID string, lastContextTokens int64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.claudeSessions[id]
	if !ok {
		return ErrNotFound
	}
	if cid := strings.TrimSpace(cliSessionID); cid != "" {
		s.CLISessionID = cid
	}
	if lastContextTokens > 0 {
		s.LastContextTokens = lastContextTokens
	}
	s.UpdatedAt = now.UTC().Format(time.RFC3339)
	return nil
}

func (m *MemStore) AddClaudeSessionUsage(_ context.Context, id string, inputTokens, outputTokens int64, toolCallDelta int, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.claudeSessions[id]
	if !ok {
		return ErrNotFound
	}
	s.TotalInputTokens += inputTokens
	s.TotalOutputTokens += outputTokens
	s.ToolCallCount += toolCallDelta
	s.UpdatedAt = now.UTC().Format(time.RFC3339)
	return nil
}

func (m *MemStore) DeleteClaudeSession(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.claudeSessions[id]; !ok {
		return ErrNotFound
	}
	delete(m.claudeSessions, id)
	delete(m.claudeMessages, id)
	for aid, a := range m.claudeApprovals {
		if a.SessionID == id {
			delete(m.claudeApprovals, aid)
		}
	}
	return nil
}

func (m *MemStore) CleanupClaudeSessions(_ context.Context, req protocol.CleanupClaudeSessionsRequest, now time.Time) ([]DeletedClaudeSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	toDelete := []DeletedClaudeSession{}
	switch strings.TrimSpace(req.Mode) {
	case "ids":
		set := make(map[string]struct{}, len(req.SessionIDs))
		for _, id := range req.SessionIDs {
			set[id] = struct{}{}
		}
		for id, s := range m.claudeSessions {
			if _, ok := set[id]; ok {
				toDelete = append(toDelete, DeletedClaudeSession{ID: id, CLISessionID: s.CLISessionID})
			}
		}
	case "older_than_days":
		days := req.OlderThanDays
		if days < 1 {
			days = 7
		}
		cutoff := now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
		for id, s := range m.claudeSessions {
			if t, err := time.Parse(time.RFC3339, s.UpdatedAt); err == nil && t.Before(cutoff) {
				toDelete = append(toDelete, DeletedClaudeSession{ID: id, CLISessionID: s.CLISessionID})
			}
		}
	case "host":
		if strings.TrimSpace(req.HostID) == "" {
			return nil, fmt.Errorf("%w: hostId is required", ErrInvalidTarget)
		}
		for id, s := range m.claudeSessions {
			if s.ScopeType == "host" && s.ScopeTargetID == req.HostID {
				toDelete = append(toDelete, DeletedClaudeSession{ID: id, CLISessionID: s.CLISessionID})
			}
		}
	case "all":
		for id, s := range m.claudeSessions {
			toDelete = append(toDelete, DeletedClaudeSession{ID: id, CLISessionID: s.CLISessionID})
		}
	default:
		return nil, fmt.Errorf("%w: unsupported cleanup mode %q", ErrInvalidTarget, req.Mode)
	}
	for _, item := range toDelete {
		delete(m.claudeSessions, item.ID)
		delete(m.claudeMessages, item.ID)
		for aid, a := range m.claudeApprovals {
			if a.SessionID == item.ID {
				delete(m.claudeApprovals, aid)
			}
		}
	}
	return toDelete, nil
}

func (m *MemStore) CreateClaudeMessage(_ context.Context, msg protocol.ClaudeMessageDTO, now time.Time) (*protocol.ClaudeMessageDTO, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.claudeSessions[msg.SessionID]; !ok {
		return nil, ErrNotFound
	}
	ts := now.UTC().Format(time.RFC3339)
	msg.CreatedAt = ts
	if msg.ToolCalls == nil {
		msg.ToolCalls = []protocol.ClaudeToolCallRecord{}
	}
	m.claudeMessages[msg.SessionID] = append(m.claudeMessages[msg.SessionID], msg)
	m.claudeSessions[msg.SessionID].UpdatedAt = ts
	return &msg, nil
}

func (m *MemStore) UpdateClaudeMessage(_ context.Context, msg protocol.ClaudeMessageDTO) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.claudeMessages[msg.SessionID]
	for i := range list {
		if list[i].ID == msg.ID {
			if msg.ToolCalls == nil {
				msg.ToolCalls = []protocol.ClaudeToolCallRecord{}
			}
			msg.CreatedAt = list[i].CreatedAt
			list[i] = msg
			m.claudeMessages[msg.SessionID] = list
			return nil
		}
	}
	return ErrNotFound
}

func (m *MemStore) CreateClaudeApproval(_ context.Context, appr protocol.ClaudeApprovalDTO, now time.Time) (*protocol.ClaudeApprovalDTO, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	appr.CreatedAt = now.UTC().Format(time.RFC3339)
	cp := appr
	m.claudeApprovals[appr.ID] = &cp
	return &appr, nil
}

func (m *MemStore) GetClaudeApproval(_ context.Context, id string) (*protocol.ClaudeApprovalDTO, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.claudeApprovals[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *a
	return &cp, nil
}

func (m *MemStore) DecideClaudeApproval(_ context.Context, id, status string, now time.Time) (*protocol.ClaudeApprovalDTO, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.claudeApprovals[id]
	if !ok {
		return nil, ErrNotFound
	}
	if a.Status == "pending" {
		a.Status = status
		a.DecidedAt = now.UTC().Format(time.RFC3339)
	}
	cp := *a
	return &cp, nil
}

func (m *MemStore) ReconcileOrphanedClaudeRuns(_ context.Context, now time.Time) (int, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msgsFixed := 0
	for sid, list := range m.claudeMessages {
		changed := false
		for i := range list {
			if list[i].Status == "streaming" {
				list[i].Status = "error"
				if list[i].ErrorMessage == "" {
					list[i].ErrorMessage = "控制面重启，流式会话已中断"
				}
				msgsFixed++
				changed = true
			}
		}
		if changed {
			m.claudeMessages[sid] = list
		}
	}
	apprsExpired := 0
	ts := now.UTC().Format(time.RFC3339)
	for _, a := range m.claudeApprovals {
		if a.Status == "pending" {
			a.Status = "expired"
			a.DecidedAt = ts
			apprsExpired++
		}
	}
	return msgsFixed, apprsExpired, nil
}

func (m *MemStore) ReconcileOrphanedCertificateRuns(_ context.Context, now time.Time) (int, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := now.UTC()
	certsFixed := 0
	for id, rec := range m.managedCerts {
		if rec != nil && rec.Status == protocol.ManagedCertStatusIssuing {
			rec.Status = protocol.ManagedCertStatusFailed
			if strings.TrimSpace(rec.LastError) == "" {
				rec.LastError = "控制面重启，证书签发任务已中断"
			}
			if rec.ConsecutiveFailures < 1 {
				rec.ConsecutiveFailures = 1
			}
			rec.UpdatedAt = ts
			m.managedCerts[id] = rec
			certsFixed++
		}
	}
	runsFixed := 0
	for certID, list := range m.certRuns {
		changed := false
		for i := range list {
			if list[i].Status == protocol.CertRunStatusRunning {
				list[i].Status = protocol.CertRunStatusFailed
				if strings.TrimSpace(list[i].ErrorMessage) == "" {
					list[i].ErrorMessage = "控制面重启，证书执行任务已中断"
				}
				if list[i].FinishedAt == nil {
					ft := ts
					list[i].FinishedAt = &ft
				}
				runsFixed++
				changed = true
			}
		}
		if changed {
			m.certRuns[certID] = list
		}
	}
	return certsFixed, runsFixed, nil
}

func (m *MemStore) GetSystemOnboarding(_ context.Context) (*SystemOnboardingRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneOnboardingRecord(m.onboarding), nil
}

func (m *MemStore) UpsertSystemOnboarding(_ context.Context, rec SystemOnboardingRecord, now time.Time) (*SystemOnboardingRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneOnboardingRecord(&rec)
	cp.ProbeServerURL = strings.TrimRight(strings.TrimSpace(cp.ProbeServerURL), "/")
	cp.AdminKeyHash = strings.TrimSpace(cp.AdminKeyHash)
	cp.UpdatedAt = now.UTC()
	m.onboarding = cp
	return cloneOnboardingRecord(cp), nil
}

func (m *MemStore) ListClaudeToolPolicies(_ context.Context) (map[string]ClaudeToolPolicyRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]ClaudeToolPolicyRecord, len(m.claudeToolPolicies))
	for k, v := range m.claudeToolPolicies {
		out[k] = v
	}
	return out, nil
}

func (m *MemStore) UpsertClaudeToolPolicies(_ context.Context, updates []ClaudeToolPolicyRecord, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := now.UTC()
	for _, u := range updates {
		u.UpdatedAt = ts
		m.claudeToolPolicies[u.ToolName] = u
	}
	return nil
}

func (m *MemStore) DeleteClaudeToolPolicy(_ context.Context, toolName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.claudeToolPolicies, toolName)
	return nil
}

func (m *MemStore) ResetClaudeToolPolicies(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.claudeToolPolicies = make(map[string]ClaudeToolPolicyRecord)
	return nil
}

func (m *MemStore) ListClaudeCommandRules(_ context.Context) ([]ClaudeCommandRuleRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ClaudeCommandRuleRecord, 0, len(m.claudeCommandRules))
	for _, r := range m.claudeCommandRules {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemStore) GetClaudeCommandRule(_ context.Context, id string) (*ClaudeCommandRuleRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.claudeCommandRules[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *r
	return &cp, nil
}

func (m *MemStore) UpsertClaudeCommandRule(_ context.Context, rec ClaudeCommandRuleRecord, now time.Time) (*ClaudeCommandRuleRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := now.UTC()
	for _, existing := range m.claudeCommandRules {
		if existing.RuleType == rec.RuleType && existing.Pattern == rec.Pattern {
			existing.Action = rec.Action
			existing.Enabled = rec.Enabled
			existing.Note = rec.Note
			existing.UpdatedAt = ts
			cp := *existing
			return &cp, nil
		}
	}
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = NewID("crule")
	}
	rec.CreatedAt = ts
	rec.UpdatedAt = ts
	cp := rec
	m.claudeCommandRules[rec.ID] = &cp
	res := cp
	return &res, nil
}

func (m *MemStore) UpdateClaudeCommandRule(_ context.Context, id string, enabled *bool, action, note *string, now time.Time) (*ClaudeCommandRuleRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.claudeCommandRules[id]
	if !ok {
		return nil, ErrNotFound
	}
	if enabled != nil {
		existing.Enabled = *enabled
	}
	if action != nil {
		existing.Action = *action
	}
	if note != nil {
		existing.Note = *note
	}
	existing.UpdatedAt = now.UTC()
	cp := *existing
	return &cp, nil
}

func (m *MemStore) DeleteClaudeCommandRule(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.claudeCommandRules[id]; !ok {
		return ErrNotFound
	}
	delete(m.claudeCommandRules, id)
	return nil
}

func (m *MemStore) ResetClaudeCommandRules(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.claudeCommandRules = make(map[string]*ClaudeCommandRuleRecord)
	return nil
}
