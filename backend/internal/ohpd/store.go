package ohpd

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

var (
	// ErrNotFound indicates the requested host, plugin, or credential does not exist.
	ErrNotFound = errors.New("not found")
	// ErrUnauthorized indicates invalid, mismatched, or revoked probe credentials.
	ErrUnauthorized = errors.New("unauthorized")
)

// IngestReportParams captures the computed state for a validated probe report.
type IngestReportParams struct {
	HostID          string
	CredentialID    string
	Report          protocol.ProbeReport
	Digest          string
	ReceivedAt      time.Time
	StaleThreshold  time.Duration
	AnomalyEval     AnomalyEvaluation
	NextIntervalSec int
}

// IngestReportResult summarizes the persisted freshness state after ingestion.
type IngestReportResult struct {
	ProbeStatus         protocol.ProbeStatus
	IsRepeatedSample    bool
	LastSampleAt        time.Time
	LastSampleChangedAt time.Time
}

// AuditLogInput represents a new append-only audit log entry to record.
type AuditLogInput struct {
	ID              string
	CreatedAt       time.Time
	Actor           string
	HostID          string
	TargetType      string
	TargetLabel     string
	Action          string
	Result          protocol.AuditResult
	Detail          string
	ViaConfirmation bool
}

// BtBindingRecord represents the persisted per-host Baota Panel binding.
// Security invariant: NEVER serialize BtBindingRecord directly to HTTP; always
// convert via ToDTO() to protocol.BtPanelBinding which contains zero secrets.
type BtBindingRecord struct {
	HostID        string
	PanelURL      string
	APIKeyEnc     string
	APIKeyMasked  string
	SkipTLSVerify bool
	BtVersion     string
	LastStatus    string
	LastError     string
	LastCheckedAt *time.Time
}

// ToDTO converts a persisted binding into a safe, secret-free API DTO.
func (r *BtBindingRecord) ToDTO() protocol.BtPanelBinding {
	if r == nil {
		return protocol.BtPanelBinding{LastStatus: "unknown"}
	}
	status := r.LastStatus
	if status == "" {
		status = "unknown"
	}
	return protocol.BtPanelBinding{
		HostID:        r.HostID,
		Bound:         true,
		PanelURL:      r.PanelURL,
		APIKeyMasked:  r.APIKeyMasked,
		SkipTLSVerify: r.SkipTLSVerify,
		BtVersion:     r.BtVersion,
		LastStatus:    status,
		LastError:     r.LastError,
		LastCheckedAt: formatTimestamp(r.LastCheckedAt),
	}
}

// DiscoveryEndpointObservation holds a single-point DNS/TLS observation for a discovered endpoint.
type DiscoveryEndpointObservation struct {
	EndpointID     string
	ObservedValue  *string
	DNSMatch       bool
	ObservedFrom   string
	ObservedAt     time.Time
	TLSStatus      string
	TLSIssuer      string
	TLSDaysLeft    *int
	HTTPStatus     *int
	EndpointHealth string
}

// DiscoveryPlan is the deterministic set of discovered assets produced from a host's
// real probe snapshot and optional enabled runtime providers (e.g. bt-panel).
type DiscoveryPlan struct {
	Projects     []protocol.Project
	Services     []protocol.BusinessService
	Instances    []protocol.DeploymentInstance
	Domains      []protocol.RegisteredDomain
	Endpoints    []protocol.HostnameEndpoint
	Observations []DiscoveryEndpointObservation
}

// DiscoveryApplyStats reports how many records were upserted during a discovery sync.
type DiscoveryApplyStats struct {
	ProjectsUpserted  int
	ServicesUpserted  int
	InstancesUpserted int
	DomainsUpserted   int
	EndpointsUpserted int
	LinkedEndpoints   int
}

// HostSSHConfigRecord represents per-host master SSH target settings in host_ssh_configs.
type HostSSHConfigRecord struct {
	HostID          string
	SSHHost         string
	SSHPort         int
	SSHUser         string
	PubkeyInstalled bool
	LastTestStatus  string
	LastTestError   string
	LastTestedAt    *time.Time
}

// PluginSettingsRecord holds non-sensitive config and AES-256-GCM encrypted secrets
// for a global plugin (or "kernel").
// Security invariant: NEVER serialize PluginSettingsRecord directly to HTTP; always
// convert via ToDTO() so only SecretsMasked is returned.
type PluginSettingsRecord struct {
	PluginID      string
	Config        map[string]string
	SecretsEnc    map[string]string
	SecretsMasked map[string]string
	UpdatedBy     string
	UpdatedAt     *time.Time
}

// ToDTO converts PluginSettingsRecord into a secret-free PluginSettingsDTO.
func (r *PluginSettingsRecord) ToDTO(pluginID string) protocol.PluginSettingsDTO {
	cfg := make(map[string]string)
	masked := make(map[string]string)
	if r != nil {
		if r.PluginID != "" {
			pluginID = r.PluginID
		}
		for k, v := range r.Config {
			cfg[k] = v
		}
		for k, v := range r.SecretsMasked {
			masked[k] = v
		}
		return protocol.PluginSettingsDTO{
			PluginID:      pluginID,
			Config:        cfg,
			SecretsMasked: masked,
			UpdatedBy:     r.UpdatedBy,
			UpdatedAt:     formatTimestamp(r.UpdatedAt),
		}
	}
	return protocol.PluginSettingsDTO{
		PluginID:      pluginID,
		Config:        cfg,
		SecretsMasked: masked,
	}
}

// Store defines the persistence boundary for ohpd.
type Store interface {
	Ping(ctx context.Context) error

	// Registration, Metadata & Credentials
	RegisterHost(ctx context.Context, req protocol.RegisterHostRequest, cred GeneratedCredential, now time.Time) (protocol.RegisterHostResponse, error)
	UpdateHostMeta(ctx context.Context, hostID string, req protocol.UpdateHostRequest, now time.Time) (*protocol.ServerNode, error)
	AuthenticateProbe(ctx context.Context, hostID, credID, bearerToken string, now time.Time) error
	ListHostCredentials(ctx context.Context, hostID string) ([]protocol.HostCredentialSummary, error)
	RotateHostCredential(ctx context.Context, hostID, label string, revokeExisting bool, cred GeneratedCredential, actor string, now time.Time) (protocol.RotateCredentialResponse, error)
	RevokeCredential(ctx context.Context, credID, actor string, now time.Time) error

	// Per-host Master SSH Target Config
	GetHostSSHConfig(ctx context.Context, hostID string) (*HostSSHConfigRecord, error)
	UpsertHostSSHConfig(ctx context.Context, rec HostSSHConfigRecord, now time.Time) (*HostSSHConfigRecord, error)
	UpdateHostSSHTestResult(ctx context.Context, hostID, sshHost string, sshPort int, sshUser, status, errMsg string, setPubkeyInstalled bool, testedAt time.Time) error

	// Probe Ingestion & Freshness State Machine
	IngestProbeReport(ctx context.Context, params IngestReportParams) (IngestReportResult, error)
	SweepDisconnectedHosts(ctx context.Context, now time.Time, disconnectThreshold time.Duration) (int, error)

	// Host Reads
	ListHosts(ctx context.Context, now time.Time) ([]protocol.ServerNode, error)
	GetHost(ctx context.Context, hostID string, now time.Time) (*protocol.ServerNode, error)
	GetHostDetail(ctx context.Context, hostID string, now time.Time, historyLimit int) (*protocol.HostDetailBundle, error)

	// Plugins & Generic Encrypted Global Plugin Settings (disabling NEVER deletes data)
	ListPlugins(ctx context.Context) ([]protocol.PluginConfig, error)
	PluginExists(ctx context.Context, pluginID string) (bool, error)
	IsPluginEnabled(ctx context.Context, pluginID string) (bool, error)
	SetPluginEnabled(ctx context.Context, pluginID string, enabled bool, actor string, now time.Time) (*protocol.PluginConfig, error)
	GetPluginSettings(ctx context.Context, pluginID string) (*PluginSettingsRecord, error)
	UpsertPluginSettings(ctx context.Context, rec PluginSettingsRecord, now time.Time) (*PluginSettingsRecord, error)

	// Per-host Baota Panel Bindings (bt-panel plugin)
	GetBtBinding(ctx context.Context, hostID string) (*BtBindingRecord, error)
	UpsertBtBinding(ctx context.Context, rec BtBindingRecord, now time.Time) (*BtBindingRecord, error)
	DeleteBtBinding(ctx context.Context, hostID string) error
	UpdateBtBindingStatus(ctx context.Context, hostID, btVersion, lastStatus, lastError string, checkedAt time.Time) error

	// Append-Only Audit Trail
	AppendAuditLog(ctx context.Context, in AuditLogInput) (protocol.AuditLogEntry, error)
	ListAuditLogs(ctx context.Context, hostID string, limit int) ([]protocol.AuditLogEntry, error)

	// Services, Domains & Real-Host Asset Discovery
	ListServices(ctx context.Context) (protocol.ServicesPayload, error)
	ListDomains(ctx context.Context, now time.Time) (protocol.DomainsPayload, error)
	GetDeploymentInstance(ctx context.Context, instanceID string) (*protocol.DeploymentInstance, error)
	UpdateDeploymentInstanceStatus(ctx context.Context, instanceID, status string, now time.Time) error
	ApplyDiscoveryPlan(ctx context.Context, hostID string, plan DiscoveryPlan, now time.Time) (DiscoveryApplyStats, error)
}

// ComputeFreshnessTransition implements the second semantic iron rule:
// repeated payload_digest does NOT advance lastSampleChangedAt, and once
// (now - lastSampleChangedAt) > staleThreshold the host transitions to stale
// with isRepeatedSample = true.
func ComputeFreshnessTransition(
	prevLastChanged *time.Time,
	prevDigest string,
	newDigest string,
	now time.Time,
	staleThreshold time.Duration,
) (newLastChanged time.Time, isRepeated bool, status protocol.ProbeStatus) {
	// First sample ever or digest actually changed -> advance lastSampleChangedAt.
	if prevLastChanged == nil || prevDigest == "" || newDigest != prevDigest {
		return now, false, protocol.ProbeStatusOnline
	}

	// Same payload digest: NEVER advance lastSampleChangedAt.
	lastChanged := *prevLastChanged
	if now.Sub(lastChanged) > staleThreshold {
		return lastChanged, true, protocol.ProbeStatusStale
	}
	return lastChanged, false, protocol.ProbeStatusOnline
}

// ComputeMemPct computes memory utilization percentage rounded to 1 decimal
// place when both used and total are present and total > 0; otherwise returns
// nil (缺测 != 0%).
func ComputeMemPct(usedGB, totalGB *float64) *float64 {
	if usedGB == nil || totalGB == nil || *totalGB <= 0 {
		return nil
	}
	pct := math.Round((*usedGB / *totalGB)*1000.0) / 10.0
	return &pct
}

// formatTimestamp formats a nullable timestamp as RFC3339 UTC or "".
func formatTimestamp(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func computeSampleAgeSec(now time.Time, lastChanged *time.Time) int64 {
	if lastChanged == nil || lastChanged.IsZero() {
		return 0
	}
	sec := int64(now.Sub(*lastChanged).Seconds())
	if sec < 0 {
		return 0
	}
	return sec
}

// ConvertProbeDisks maps wire ProbeDisk slice to API DiskMount slice.
// ID uses MountPoint so it matches HostAnomaly.TargetObjectID for direct focus links.
func ConvertProbeDisks(hostID string, disks []protocol.ProbeDisk) []protocol.DiskMount {
	out := make([]protocol.DiskMount, 0, len(disks))
	for _, d := range disks {
		id := d.MountPoint
		if id == "" {
			id = fmt.Sprintf("%s:disk:%s", hostID, d.Device)
		}
		out = append(out, protocol.DiskMount{
			ID:                      id,
			MountPoint:              d.MountPoint,
			Device:                  d.Device,
			FSType:                  d.FSType,
			UsedGB:                  d.UsedGB,
			TotalGB:                 d.TotalGB,
			UsedPct:                 d.UsedPct,
			InodePct:                d.InodePct,
			IsDeduplicatedRealMount: true,
			Note:                    d.Note,
		})
	}
	return out
}

// ConvertProbeSystemdUnits maps wire ProbeSystemdUnit slice to API SystemdUnit slice.
func ConvertProbeSystemdUnits(hostID string, units []protocol.ProbeSystemdUnit, linkedServices map[string]string) []protocol.SystemdUnit {
	out := make([]protocol.SystemdUnit, 0, len(units))
	for _, u := range units {
		logs := u.RecentLogs
		if logs == nil {
			logs = []string{}
		}
		out = append(out, protocol.SystemdUnit{
			ID:              u.Name,
			Name:            u.Name,
			Description:     u.Description,
			ActiveState:     u.ActiveState,
			SubState:        u.SubState,
			Enabled:         u.Enabled,
			PID:             u.PID,
			MemoryMB:        u.MemoryMB,
			Since:           u.Since,
			RecentLogs:      logs,
			LinkedServiceID: linkedServices[u.Name],
		})
	}
	return out
}

// ConvertProbeDockerContainers maps wire ProbeDockerContainer slice to API DockerContainer slice.
func ConvertProbeDockerContainers(hostID string, ctrs []protocol.ProbeDockerContainer, linkedServices map[string]string) []protocol.DockerContainer {
	out := make([]protocol.DockerContainer, 0, len(ctrs))
	for _, c := range ctrs {
		id := c.ID
		if id == "" {
			id = fmt.Sprintf("%s:docker:%s", hostID, c.Name)
		}
		ports := c.Ports
		if ports == nil {
			ports = []string{}
		}
		logs := c.RecentLogs
		if logs == nil {
			logs = []string{}
		}
		linked := linkedServices[c.Name]
		if linked == "" {
			linked = linkedServices[c.ID]
		}
		out = append(out, protocol.DockerContainer{
			ID:              id,
			Name:            c.Name,
			Image:           c.Image,
			ComposeProject:  c.ComposeProject,
			ComposeService:  c.ComposeService,
			ComposeWorkdir:  c.ComposeWorkdir,
			State:           c.State,
			Health:          c.Health,
			Ports:           ports,
			CPUPct:          c.CPUPct,
			MemMB:           c.MemMB,
			Restarts:        c.Restarts,
			StartedAt:       c.StartedAt,
			RecentLogs:      logs,
			LinkedServiceID: linked,
		})
	}
	return out
}

// ConvertProbeListeningPorts maps wire ProbeListeningPort slice to API ListeningPort slice.
func ConvertProbeListeningPorts(hostID string, ports []protocol.ProbeListeningPort) []protocol.ListeningPort {
	out := make([]protocol.ListeningPort, 0, len(ports))
	for i, p := range ports {
		out = append(out, protocol.ListeningPort{
			ID:             fmt.Sprintf("%s:port:%s:%s:%d:%d", hostID, p.Proto, p.BindAddr, p.Port, i),
			Proto:          p.Proto,
			BindAddr:       p.BindAddr,
			Port:           p.Port,
			ProcessName:    p.ProcessName,
			PID:            p.PID,
			Exposure:       p.Exposure,
			FirewallAction: p.FirewallAction,
		})
	}
	return out
}

// ConvertProbeFirewallRules maps wire ProbeFirewallRule slice to API FirewallRule slice.
func ConvertProbeFirewallRules(hostID string, rules []protocol.ProbeFirewallRule) []protocol.FirewallRule {
	out := make([]protocol.FirewallRule, 0, len(rules))
	for i, r := range rules {
		out = append(out, protocol.FirewallRule{
			ID:        fmt.Sprintf("%s:fw:%d", hostID, i+1),
			Engine:    r.Engine,
			Direction: r.Direction,
			PortProto: r.PortProto,
			Source:    r.Source,
			Action:    r.Action,
			Comment:   r.Comment,
			Enabled:   r.Enabled,
		})
	}
	return out
}

// ConvertProbeNginxSites maps wire ProbeNginxSite slice to API NginxSite slice.
func ConvertProbeNginxSites(hostID string, sites []protocol.ProbeNginxSite, siteEndpoints map[string][]string, siteServices map[string]string) []protocol.NginxSite {
	out := make([]protocol.NginxSite, 0, len(sites))
	for _, s := range sites {
		serverNames := s.ServerNames
		if serverNames == nil {
			serverNames = []string{}
		}
		listenPorts := s.ListenPorts
		if listenPorts == nil {
			listenPorts = []int{}
		}
		eps := siteEndpoints[s.Name]
		if eps == nil {
			eps = []string{}
		}
		out = append(out, protocol.NginxSite{
			ID:                s.Name,
			Name:              s.Name,
			ServerNames:       serverNames,
			ListenPorts:       listenPorts,
			RootOrUpstream:    s.RootOrUpstream,
			Status:            s.Status,
			TLSCertDomain:     s.TLSCertDomain,
			TLSDaysLeft:       s.TLSDaysLeft,
			HTTPCheckCode:     s.HTTPCheckCode,
			LinkedServiceID:   siteServices[s.Name],
			LinkedEndpointIDs: eps,
			ConfigPath:        s.ConfigPath,
			ConfigExcerpt:     s.ConfigExcerpt,
		})
	}
	return out
}

// ConvertProbeSSHKeys maps wire ProbeSSHKey slice to API SshKey slice.
func ConvertProbeSSHKeys(hostID string, keys []protocol.ProbeSSHKey) []protocol.SshKey {
	out := make([]protocol.SshKey, 0, len(keys))
	for i, k := range keys {
		out = append(out, protocol.SshKey{
			ID:          fmt.Sprintf("%s:ssh:%d", hostID, i+1),
			Label:       k.Label,
			Fingerprint: k.Fingerprint,
			KeyType:     k.KeyType,
			Owner:       k.Owner,
			AddedAt:     k.AddedAt,
			LastUsedAt:  k.LastUsedAt,
			Status:      k.Status,
		})
	}
	return out
}

// ConvertProbeSSHPolicy maps wire ProbeSSHPolicy to API SshPolicy.
func ConvertProbeSSHPolicy(p *protocol.ProbeSSHPolicy) protocol.SshPolicy {
	if p == nil {
		return protocol.SshPolicy{}
	}
	return protocol.SshPolicy{
		Port:            p.Port,
		PermitRootLogin: p.PermitRootLogin,
		PasswordAuth:    p.PasswordAuth,
		PubkeyAuth:      p.PubkeyAuth,
		MaxAuthTries:    p.MaxAuthTries,
		Fail2banEnabled: p.Fail2banEnabled,
		BannedCount:     p.BannedCount,
	}
}
