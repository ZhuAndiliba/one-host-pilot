// Package protocol defines the shared wire protocol between ohp-probe and ohpd,
// as well as the REST API DTOs aligned with src/types/domain.ts.
//
// IMPORTANT: This package MUST depend ONLY on the Go standard library so that
// ohp-probe compiles with zero third-party dependencies.
package protocol

import (
	"encoding/json"
	"time"
)

// ============================================================================
// 1. Constants & Shared Enums
// ============================================================================

const (
	HeaderProbeHostID   = "X-Probe-Host-Id"
	HeaderProbeCredID   = "X-Probe-Cred-Id"
	HeaderAuthorization = "Authorization"
)

type ProbeStatus string

const (
	ProbeStatusOnline       ProbeStatus = "online"
	ProbeStatusStale        ProbeStatus = "stale"
	ProbeStatusDisconnected ProbeStatus = "disconnected"
)

type AnomalySeverity string

const (
	SeverityCritical AnomalySeverity = "critical"
	SeverityWarning  AnomalySeverity = "warning"
	SeverityInfo     AnomalySeverity = "info"
)

type AuditResult string

const (
	AuditResultSuccess     AuditResult = "success"
	AuditResultBlocked     AuditResult = "blocked"
	AuditResultFailed      AuditResult = "failed"
	AuditResultConfirmed   AuditResult = "confirmed"   // 已收到操作确认，尚未提交。
	AuditResultAccepted    AuditResult = "accepted"    // 外部系统已受理，尚未独立核实结果。
	AuditResultUnconfirmed AuditResult = "unconfirmed" // 请求可能已送达，结果未知。
)

type CollectorStatus string

const (
	CollectorStatusOK          CollectorStatus = "ok"
	CollectorStatusRestricted  CollectorStatus = "restricted"
	CollectorStatusUnavailable CollectorStatus = "unavailable"
	CollectorStatusError       CollectorStatus = "error"
)

// CollectorState reports whether an individual read-only inventory collector
// succeeded or was restricted/unavailable so the UI renders 缺测 instead of 0.
type CollectorState struct {
	Status CollectorStatus `json:"status"`
	Reason string          `json:"reason,omitempty"`
}

// Float64Ptr returns a pointer to v.
func Float64Ptr(v float64) *float64 { return &v }

// IntPtr returns a pointer to v.
func IntPtr(v int) *int { return &v }

// StringPtr returns a pointer to v.
func StringPtr(v string) *string { return &v }

// ============================================================================
// 2. Probe Wire Protocol (POST /api/v1/probe/report) — snake_case JSON
// ============================================================================

// ProbeHostMeta carries optional read-only host identification discovered by
// ohp-probe on the target node.
type ProbeHostMeta struct {
	Hostname string `json:"hostname,omitempty"`
	OS       string `json:"os,omitempty"`
	Kernel   string `json:"kernel,omitempty"`
	IP       string `json:"ip,omitempty"`
}

// ProbeMetrics carries point-in-time host metrics.
// CRITICAL: Every numeric metric is *float64 WITHOUT omitempty so missing or
// unreadable metrics serialize explicitly as JSON null (缺测 != 0%).
type ProbeMetrics struct {
	CPUPct     *float64 `json:"cpu_pct"`
	MemUsedGB  *float64 `json:"mem_used_gb"`
	MemTotalGB *float64 `json:"mem_total_gb"`
	Load1      *float64 `json:"load1"`
	DiskMaxPct *float64 `json:"disk_max_pct"`
	NetRxMbps  *float64 `json:"net_rx_mbps"`
	NetTxMbps  *float64 `json:"net_tx_mbps"`
	UptimeDays *float64 `json:"uptime_days"`
}

// ProbeDisk represents a deduplicated real filesystem mountpoint.
type ProbeDisk struct {
	MountPoint string   `json:"mount_point"`
	Device     string   `json:"device"`
	FSType     string   `json:"fs_type"`
	UsedGB     *float64 `json:"used_gb"`
	TotalGB    *float64 `json:"total_gb"`
	UsedPct    *float64 `json:"used_pct"`
	InodePct   *float64 `json:"inode_pct"`
	Note       string   `json:"note,omitempty"`
}

// ProbeSystemdUnit represents a read-only systemd service snapshot.
type ProbeSystemdUnit struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	ActiveState string   `json:"active_state"`
	SubState    string   `json:"sub_state"`
	Enabled     bool     `json:"enabled"`
	PID         *int     `json:"pid"`
	MemoryMB    *float64 `json:"memory_mb"`
	Since       string   `json:"since"`
	RecentLogs  []string `json:"recent_logs,omitempty"`
}

// ProbeDockerContainer represents a read-only Docker container snapshot.
type ProbeDockerContainer struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Image          string   `json:"image"`
	ComposeProject string   `json:"compose_project"`
	ComposeService string   `json:"compose_service,omitempty"`
	ComposeWorkdir string   `json:"compose_workdir,omitempty"`
	State          string   `json:"state"`
	Health         string   `json:"health"`
	Ports          []string `json:"ports"`
	CPUPct         *float64 `json:"cpu_pct"`
	MemMB          *float64 `json:"mem_mb"`
	Restarts       int      `json:"restarts"`
	StartedAt      string   `json:"started_at"`
	RecentLogs     []string `json:"recent_logs,omitempty"`
}

// ProbeListeningPort represents a read-only listening socket snapshot.
type ProbeListeningPort struct {
	Proto          string `json:"proto"`
	BindAddr       string `json:"bind_addr"`
	Port           int    `json:"port"`
	ProcessName    string `json:"process_name"`
	PID            *int   `json:"pid"`
	User           string `json:"user,omitempty"`
	CommandLine    string `json:"command_line,omitempty"`
	ContainerName  string `json:"container_name,omitempty"`
	SystemdUnit    string `json:"systemd_unit,omitempty"`
	Exposure       string `json:"exposure"`
	FirewallAction string `json:"firewall_action"`
}

// ProbeProcess represents a read-only running process snapshot collected by ohp-probe.
type ProbeProcess struct {
	PID            int      `json:"pid"`
	PPID           int      `json:"ppid"`
	User           string   `json:"user"`
	Name           string   `json:"name"`
	State          string   `json:"state"`
	CPUPct         *float64 `json:"cpu_pct"`
	MemPct         *float64 `json:"mem_pct"`
	RSSMB          *float64 `json:"rss_mb"`
	VSZMB          *float64 `json:"vsz_mb"`
	Threads        int      `json:"threads"`
	ElapsedSec     int64    `json:"elapsed_sec"`
	CommandLine    string   `json:"command_line"`
	IsKernelThread bool     `json:"is_kernel_thread,omitempty"`
}

// ProbeFirewallRule represents a read-only firewall rule snapshot.
type ProbeFirewallRule struct {
	Engine    string `json:"engine"`
	Direction string `json:"direction"`
	PortProto string `json:"port_proto"`
	Source    string `json:"source"`
	Action    string `json:"action"`
	Comment   string `json:"comment"`
	Enabled   bool   `json:"enabled"`
}

// ProbeNginxSite represents a read-only parsed Nginx site configuration.
// Status is one of "ok", "warn", "error", or "stopped".
type ProbeNginxSite struct {
	Name                  string   `json:"name"`
	ServerNames           []string `json:"server_names"`
	ListenPorts           []int    `json:"listen_ports"`
	RootOrUpstream        string   `json:"root_or_upstream"`
	Status                string   `json:"status"`
	TLSCertDomain         string   `json:"tls_cert_domain,omitempty"`
	TLSDaysLeft           *int     `json:"tls_days_left"`
	SSLCertificatePath    string   `json:"ssl_certificate_path,omitempty"`
	SSLCertificateKeyPath string   `json:"ssl_certificate_key_path,omitempty"`
	HTTPCheckCode         *int     `json:"http_check_code"`
	ConfigPath            string   `json:"config_path,omitempty"`
	ConfigExcerpt         string   `json:"config_excerpt"`
}

// ProbeSSHKey represents a read-only authorized public key entry (never private keys).
type ProbeSSHKey struct {
	Label       string  `json:"label"`
	Fingerprint string  `json:"fingerprint"`
	KeyType     string  `json:"key_type"`
	Owner       string  `json:"owner"`
	AddedAt     string  `json:"added_at"`
	LastUsedAt  *string `json:"last_used_at"`
	Status      string  `json:"status"`
}

// ProbeSSHPolicy represents read-only sshd/fail2ban baseline policy.
type ProbeSSHPolicy struct {
	Port            int    `json:"port"`
	PermitRootLogin string `json:"permit_root_login"`
	PasswordAuth    bool   `json:"password_auth"`
	PubkeyAuth      bool   `json:"pubkey_auth"`
	MaxAuthTries    int    `json:"max_auth_tries"`
	Fail2banEnabled bool   `json:"fail2ban_enabled"`
	BannedCount     int    `json:"banned_count"`
}

// ProbeInventory groups all optional read-only host inventory snapshots.
type ProbeInventory struct {
	SystemdUnits      []ProbeSystemdUnit        `json:"systemd_units,omitempty"`
	DockerContainers  []ProbeDockerContainer    `json:"docker_containers,omitempty"`
	ListeningPorts    []ProbeListeningPort      `json:"listening_ports,omitempty"`
	FirewallRules     []ProbeFirewallRule       `json:"firewall_rules,omitempty"`
	NginxSites        []ProbeNginxSite          `json:"nginx_sites,omitempty"`
	SSHKeys           []ProbeSSHKey             `json:"ssh_keys,omitempty"`
	SSHPolicy         *ProbeSSHPolicy           `json:"ssh_policy,omitempty"`
	Processes         []ProbeProcess            `json:"processes,omitempty"`
	CollectorStatuses map[string]CollectorState `json:"collector_status,omitempty"`
}

// ProbeReport is the outbound-only payload sent by ohp-probe to ohpd.
type ProbeReport struct {
	HostID        string          `json:"host_id"`
	CredentialID  string          `json:"credential_id"`
	ProbeVersion  string          `json:"probe_version"`
	BootID        string          `json:"boot_id"`
	Seq           int64           `json:"seq"`
	CollectedAt   time.Time       `json:"collected_at"`
	PayloadDigest string          `json:"payload_digest"`
	HostMeta      *ProbeHostMeta  `json:"host_meta,omitempty"`
	Metrics       ProbeMetrics    `json:"metrics"`
	Disks         []ProbeDisk     `json:"disks"`
	Inventory     *ProbeInventory `json:"inventory,omitempty"`
}

// ProbeReportResponse contains strictly protocol-level control metadata.
// Security invariant (Zero Remote Execution): MUST NEVER include command or
// task execution fields.
type ProbeReportResponse struct {
	OK              bool        `json:"ok"`
	NextIntervalSec int         `json:"next_interval_sec"`
	ServerTime      time.Time   `json:"server_time"`
	ProbeStatus     ProbeStatus `json:"probe_status"`
}

// ============================================================================
// 3. Control-Plane REST API DTOs (aligned with src/types/domain.ts — camelCase)
// ============================================================================

type HealthResponse struct {
	Status     string    `json:"status"`
	Version    string    `json:"version"`
	ServerTime time.Time `json:"serverTime"`
	DBStatus   string    `json:"dbStatus"`
}

type RegisterHostRequest struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hostname string `json:"hostname,omitempty"`
	Region   string `json:"region,omitempty"`
	Provider string `json:"provider,omitempty"`
	OS       string `json:"os,omitempty"`
	Kernel   string `json:"kernel,omitempty"`
	IP       string `json:"ip,omitempty"`
	Role     string `json:"role,omitempty"`
	Actor    string `json:"actor,omitempty"`
}

type RegisterHostResponse struct {
	HostID       string `json:"hostId"`
	Name         string `json:"name"`
	CredentialID string `json:"credentialId"`
	Token        string `json:"token"`
}

type PluginContributions struct {
	CardSummaries    []string `json:"cardSummaries,omitempty"`
	NavItems         []string `json:"navItems,omitempty"`
	HostTabs         []string `json:"hostTabs,omitempty"`
	HostActions      []string `json:"hostActions,omitempty"`
	RuntimeProviders []string `json:"runtimeProviders,omitempty"`
	ServiceActions   []string `json:"serviceActions,omitempty"`
	ThemeLayers      []string `json:"themeLayers,omitempty"`
}

type PluginConfig struct {
	ID                string              `json:"id"`
	Name              string              `json:"name"`
	ShortDesc         string              `json:"shortDesc"`
	Category          string              `json:"category"`
	CategoryLabel     string              `json:"categoryLabel"`
	Scope             string              `json:"scope,omitempty"`
	Author            string              `json:"author,omitempty"`
	Version           string              `json:"version,omitempty"`
	Contributes       PluginContributions `json:"contributes"`
	DefaultEnabled    bool                `json:"defaultEnabled"`
	Enabled           bool                `json:"enabled"`
	DisableImpactNote string              `json:"disableImpactNote"`
	UpdatedAt         string              `json:"updatedAt,omitempty"`
}

type PatchPluginRequest struct {
	Enabled *bool  `json:"enabled"`
	Actor   string `json:"actor,omitempty"`
}

type AuditLogEntry struct {
	ID              string      `json:"id"`
	Timestamp       string      `json:"timestamp"`
	Actor           string      `json:"actor"`
	HostID          string      `json:"hostId,omitempty"`
	TargetType      string      `json:"targetType"`
	TargetLabel     string      `json:"targetLabel"`
	Action          string      `json:"action"`
	Result          AuditResult `json:"result"`
	Detail          string      `json:"detail"`
	ViaConfirmation bool        `json:"viaConfirmation"`
}

type HostAnomaly struct {
	ID                        string          `json:"id"`
	Severity                  AnomalySeverity `json:"severity"`
	Title                     string          `json:"title"`
	Brief                     string          `json:"brief"`
	PluginID                  string          `json:"pluginId"`
	TargetTab                 string          `json:"targetTab"`
	TargetObjectID            string          `json:"targetObjectId"`
	TargetLabel               string          `json:"targetLabel"`
	DetectedAt                string          `json:"detectedAt"`
	Acknowledged              bool            `json:"acknowledged,omitempty"`
	PersistedBeforeDisconnect bool            `json:"persistedBeforeDisconnect,omitempty"`
}

// ServerMetrics aligns with src/types/domain.ts ServerMetrics.
// All fields are *float64 without omitempty so missing data is JSON null.
type ServerMetrics struct {
	CPUPct     *float64 `json:"cpuPct"`
	MemUsedGB  *float64 `json:"memUsedGb"`
	MemTotalGB *float64 `json:"memTotalGb"`
	Load1      *float64 `json:"load1"`
	DiskMaxPct *float64 `json:"diskMaxPct"`
	NetRxMbps  *float64 `json:"netRxMbps"`
	NetTxMbps  *float64 `json:"netTxMbps"`
	UptimeDays *float64 `json:"uptimeDays"`
}

type ServerNode struct {
	ID                  string        `json:"id"`
	Name                string        `json:"name"`
	Hostname            string        `json:"hostname"`
	Region              string        `json:"region"`
	Provider            string        `json:"provider"`
	OS                  string        `json:"os"`
	Kernel              string        `json:"kernel"`
	IP                  string        `json:"ip"`
	Role                string        `json:"role"`
	ProbeStatus         ProbeStatus   `json:"probeStatus"`
	LastSampleAt        string        `json:"lastSampleAt"`
	LastSampleChangedAt string        `json:"lastSampleChangedAt"`
	IsRepeatedSample    bool          `json:"isRepeatedSample"`
	SampleAgeSec        int64         `json:"sampleAgeSec"`
	ProbeVersion        string        `json:"probeVersion"`
	CredentialID        string        `json:"credentialId"`
	HostedProjectIDs    []string      `json:"hostedProjectIds"`
	ProjectCount        int           `json:"projectCount"`
	Metrics             ServerMetrics `json:"metrics"`
	Anomalies           []HostAnomaly `json:"anomalies"`
	ProbeNote           string        `json:"probeNote,omitempty"`
}

type ProbeSamplePoint struct {
	At         string   `json:"at"`
	CPUPct     *float64 `json:"cpuPct"`
	MemPct     *float64 `json:"memPct"`
	NetRxMbps  *float64 `json:"netRxMbps"`
	NetTxMbps  *float64 `json:"netTxMbps"`
	IsRepeated bool     `json:"isRepeated,omitempty"`
}

type SystemdUnit struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	ActiveState     string   `json:"activeState"`
	SubState        string   `json:"subState"`
	Enabled         bool     `json:"enabled"`
	PID             *int     `json:"pid"`
	MemoryMB        *float64 `json:"memoryMb"`
	Since           string   `json:"since"`
	RecentLogs      []string `json:"recentLogs"`
	LinkedServiceID string   `json:"linkedServiceId,omitempty"`
}

type DiskMount struct {
	ID                      string   `json:"id"`
	MountPoint              string   `json:"mountPoint"`
	Device                  string   `json:"device"`
	FSType                  string   `json:"fsType"`
	UsedGB                  *float64 `json:"usedGb"`
	TotalGB                 *float64 `json:"totalGb"`
	UsedPct                 *float64 `json:"usedPct"`
	InodePct                *float64 `json:"inodePct"`
	IsDeduplicatedRealMount bool     `json:"isDeduplicatedRealMount"`
	Note                    string   `json:"note,omitempty"`
}

type DockerContainer struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Image           string   `json:"image"`
	ComposeProject  string   `json:"composeProject"`
	ComposeService  string   `json:"composeService,omitempty"`
	ComposeWorkdir  string   `json:"composeWorkdir,omitempty"`
	State           string   `json:"state"`
	Health          string   `json:"health"`
	Ports           []string `json:"ports"`
	CPUPct          *float64 `json:"cpuPct"`
	MemMB           *float64 `json:"memMb"`
	Restarts        int      `json:"restarts"`
	StartedAt       string   `json:"startedAt"`
	RecentLogs      []string `json:"recentLogs"`
	LinkedServiceID string   `json:"linkedServiceId,omitempty"`
}

type ListeningPort struct {
	ID             string `json:"id"`
	Proto          string `json:"proto"`
	BindAddr       string `json:"bindAddr"`
	Port           int    `json:"port"`
	ProcessName    string `json:"processName"`
	PID            *int   `json:"pid"`
	User           string `json:"user,omitempty"`
	CommandLine    string `json:"commandLine,omitempty"`
	ContainerName  string `json:"containerName,omitempty"`
	SystemdUnit    string `json:"systemdUnit,omitempty"`
	Exposure       string `json:"exposure"`
	FirewallAction string `json:"firewallAction"`
}

type FirewallRule struct {
	ID        string `json:"id"`
	Engine    string `json:"engine"`
	Direction string `json:"direction"`
	PortProto string `json:"portProto"`
	Source    string `json:"source"`
	Action    string `json:"action"`
	Comment   string `json:"comment"`
	Enabled   bool   `json:"enabled"`
}

// NginxSite aligns with src/types/domain.ts NginxSite.
// Status is one of "ok", "warn", "error", or "stopped".
type NginxSite struct {
	ID                    string   `json:"id"`
	Name                  string   `json:"name"`
	ServerNames           []string `json:"serverNames"`
	ListenPorts           []int    `json:"listenPorts"`
	RootOrUpstream        string   `json:"rootOrUpstream"`
	Status                string   `json:"status"`
	TLSCertDomain         string   `json:"tlsCertDomain,omitempty"`
	TLSDaysLeft           *int     `json:"tlsDaysLeft"`
	SSLCertificatePath    string   `json:"sslCertificatePath,omitempty"`
	SSLCertificateKeyPath string   `json:"sslCertificateKeyPath,omitempty"`
	HTTPCheckCode         *int     `json:"httpCheckCode"`
	LinkedServiceID       string   `json:"linkedServiceId,omitempty"`
	LinkedEndpointIDs     []string `json:"linkedEndpointIds"`
	ConfigPath            string   `json:"configPath,omitempty"`
	ConfigExcerpt         string   `json:"configExcerpt"`
}

type SshKey struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	Fingerprint string  `json:"fingerprint"`
	KeyType     string  `json:"keyType"`
	Owner       string  `json:"owner"`
	AddedAt     string  `json:"addedAt"`
	LastUsedAt  *string `json:"lastUsedAt"`
	Status      string  `json:"status"`
}

type SshPolicy struct {
	Port            int    `json:"port"`
	PermitRootLogin string `json:"permitRootLogin"`
	PasswordAuth    bool   `json:"passwordAuth"`
	PubkeyAuth      bool   `json:"pubkeyAuth"`
	MaxAuthTries    int    `json:"maxAuthTries"`
	Fail2banEnabled bool   `json:"fail2banEnabled"`
	BannedCount     int    `json:"bannedCount"`
}

type HostDetailBundle struct {
	HostID            string                    `json:"hostId"`
	Host              *ServerNode               `json:"host,omitempty"`
	SampleHistory     []ProbeSamplePoint        `json:"sampleHistory"`
	SystemdUnits      []SystemdUnit             `json:"systemdUnits"`
	Disks             []DiskMount               `json:"disks"`
	DockerContainers  []DockerContainer         `json:"dockerContainers"`
	ListeningPorts    []ListeningPort           `json:"listeningPorts"`
	FirewallRules     []FirewallRule            `json:"firewallRules"`
	NginxSites        []NginxSite               `json:"nginxSites"`
	SSHKeys           []SshKey                  `json:"sshKeys"`
	SSHPolicy         SshPolicy                 `json:"sshPolicy"`
	Processes         []HostProcess             `json:"processes,omitempty"`
	CollectorStatuses map[string]CollectorState `json:"collectorStatus,omitempty"`
	AuditLogs         []AuditLogEntry           `json:"auditLogs,omitempty"`
}

type HostActionRequest struct {
	Actor           string            `json:"actor,omitempty"`
	TargetType      string            `json:"targetType"`
	TargetObjectID  string            `json:"targetObjectId,omitempty"`
	TargetLabel     string            `json:"targetLabel"`
	ActionCode      string            `json:"actionCode"`
	Action          string            `json:"action,omitempty"`
	Params          map[string]string `json:"params,omitempty"`
	Reason          string            `json:"reason,omitempty"`
	ConfirmToken    string            `json:"confirmToken,omitempty"`
	ViaConfirmation bool              `json:"viaConfirmation"`
}

type HostActionResponse struct {
	OK         bool          `json:"ok"`
	Result     AuditResult   `json:"result"`
	Message    string        `json:"message"`
	Output     string        `json:"output,omitempty"`
	BackupPath string        `json:"backupPath,omitempty"`
	AuditLog   AuditLogEntry `json:"auditLog"`
}

type SystemdUnitFileResponse struct {
	HostID    string `json:"hostId"`
	Unit      string `json:"unit"`
	Path      string `json:"path"`
	Content   string `json:"content"`
	Editable  bool   `json:"editable"`
	BackupDir string `json:"backupDir"`
}

type UpdateSystemdUnitFileRequest struct {
	Content         string `json:"content"`
	DaemonReload    bool   `json:"daemonReload"`
	RestartUnit     bool   `json:"restartUnit"`
	Reason          string `json:"reason,omitempty"`
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type UpdateSystemdUnitFileResponse struct {
	OK         bool          `json:"ok"`
	Unit       string        `json:"unit"`
	Path       string        `json:"path"`
	BackupPath string        `json:"backupPath,omitempty"`
	Reloaded   bool          `json:"reloaded"`
	Restarted  bool          `json:"restarted"`
	Message    string        `json:"message"`
	Output     string        `json:"output,omitempty"`
	AuditLog   AuditLogEntry `json:"auditLog"`
}

type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Code        string `json:"code"`
	Owner       string `json:"owner"`
	Environment string `json:"environment"`
	Description string `json:"description"`
}

type ServiceEntryCheck struct {
	Status    string `json:"status"`
	URL       string `json:"url"`
	HTTPCode  *int   `json:"httpCode"`
	LatencyMs *int   `json:"latencyMs"`
	CheckedAt string `json:"checkedAt"`
	Note      string `json:"note,omitempty"`
}

type DeploymentInstance struct {
	ID             string            `json:"id"`
	ServiceID      string            `json:"serviceId"`
	HostID         string            `json:"hostId"`
	RuntimeType    string            `json:"runtimeType"`
	TargetObjectID string            `json:"targetObjectId"`
	ProcessName    string            `json:"processName"`
	Status         string            `json:"status"`
	Version        string            `json:"version"`
	Port           int               `json:"port"`
	UpdatedAt      string            `json:"updatedAt"`
	Note           string            `json:"note,omitempty"`
	ManagedBy      string            `json:"managedBy,omitempty"`
	ProviderMeta   map[string]string `json:"providerMeta,omitempty"`
}

type BusinessService struct {
	ID                  string               `json:"id"`
	ProjectID           string               `json:"projectId"`
	Name                string               `json:"name"`
	Summary             string               `json:"summary"`
	Tier                string               `json:"tier"`
	RuntimeRollupStatus string               `json:"runtimeRollupStatus"`
	EntryCheck          ServiceEntryCheck    `json:"entryCheck"`
	Instances           []DeploymentInstance `json:"instances"`
	LinkedEndpointIDs   []string             `json:"linkedEndpointIds"`
	OpsNote             string               `json:"opsNote,omitempty"`
}

type RegisteredDomain struct {
	ID              string   `json:"id"`
	Domain          string   `json:"domain"`
	Registrar       string   `json:"registrar"`
	AutoRenew       bool     `json:"autoRenew"`
	RegisteredAt    string   `json:"registeredAt"`
	ExpiresAt       string   `json:"expiresAt"`
	DaysUntilExpiry int      `json:"daysUntilExpiry"`
	Nameservers     []string `json:"nameservers"`
	DNSSEC          bool     `json:"dnssec"`
	Status          string   `json:"status"`
	OwnerNote       string   `json:"ownerNote,omitempty"`
	Provider            string   `json:"provider,omitempty"`
	ProviderZoneID      string   `json:"providerZoneId,omitempty"`
	ProviderAccountID   string   `json:"providerAccountId,omitempty"`
	ProviderAccountName string   `json:"providerAccountName,omitempty"`
	LastSyncedAt        string   `json:"lastSyncedAt,omitempty"`
	SyncError           string   `json:"syncError,omitempty"`
	RecordCount         int      `json:"recordCount,omitempty"`
}

type HostnameEndpoint struct {
	ID                    string  `json:"id"`
	FQDN                  string  `json:"fqdn"`
	RegisteredDomainID    string  `json:"registeredDomainId"`
	RecordType            string  `json:"recordType"`
	ExpectedValue         string  `json:"expectedValue"`
	ObservedValue         *string `json:"observedValue"`
	DNSMatch              bool    `json:"dnsMatch"`
	DNSStatus             string  `json:"dnsStatus,omitempty"`
	Proxied               bool    `json:"proxied,omitempty"`
	ObservedFrom          string  `json:"observedFrom"`
	ObservedAt            string  `json:"observedAt"`
	SinglePointDisclaimer string  `json:"singlePointDisclaimer"`
	TLSStatus             string  `json:"tlsStatus"`
	TLSIssuer             string  `json:"tlsIssuer"`
	TLSExpiresAt          *string `json:"tlsExpiresAt"`
	TLSDaysLeft           *int    `json:"tlsDaysLeft"`
	HTTPStatus            *int    `json:"httpStatus"`
	HTTPLatencyMs         *int    `json:"httpLatencyMs"`
	EndpointHealth        string  `json:"endpointHealth"`
	DiagnosticNote        string  `json:"diagnosticNote,omitempty"`
	LinkedServiceID       string  `json:"linkedServiceId,omitempty"`
	LinkedHostID          string  `json:"linkedHostId,omitempty"`
	LinkedNginxSiteID     string  `json:"linkedNginxSiteId,omitempty"`
}

type ServicesPayload struct {
	Projects []Project         `json:"projects"`
	Services []BusinessService `json:"services"`
}

type DomainsPayload struct {
	Domains   []RegisteredDomain `json:"domains"`
	Endpoints []HostnameEndpoint `json:"endpoints"`
}

type ChatScope struct {
	Type      string `json:"type"`
	TargetID  string `json:"targetId,omitempty"`
	Label     string `json:"label"`
	Sublabel  string `json:"sublabel,omitempty"`
	RoutePath string `json:"routePath,omitempty"`
}

type ChatCitation struct {
	Label string `json:"label"`
	Route string `json:"route"`
}

type ChatMessage struct {
	ID                     string         `json:"id"`
	Role                   string         `json:"role"`
	Content                string         `json:"content"`
	CreatedAt              string         `json:"createdAt"`
	Citations              []ChatCitation `json:"citations,omitempty"`
	ReadOnlyGuardTriggered bool           `json:"readOnlyGuardTriggered,omitempty"`
}

type ChatSession struct {
	ID        string        `json:"id"`
	Title     string        `json:"title"`
	Scope     ChatScope     `json:"scope"`
	CreatedAt string        `json:"createdAt"`
	UpdatedAt string        `json:"updatedAt"`
	Messages  []ChatMessage `json:"messages"`
}

// ============================================================================
// 4. Baota Panel Bridge Plugin (bt-panel) DTOs — NEVER expose raw API keys
// ============================================================================

// BtPanelBinding describes a host's Baota Panel bridge binding state.
// Security invariant: NEVER include a raw API key field in this struct.
type BtPanelBinding struct {
	HostID        string `json:"hostId"`
	Bound         bool   `json:"bound"`
	PanelURL      string `json:"panelUrl"`
	APIKeyMasked  string `json:"apiKeyMasked"`
	SkipTLSVerify bool   `json:"skipTlsVerify"`
	BtVersion     string `json:"btVersion"`
	LastStatus    string `json:"lastStatus"`
	LastError     string `json:"lastError"`
	LastCheckedAt string `json:"lastCheckedAt"`
}

type UpsertBtBindingRequest struct {
	PanelURL      string `json:"panelUrl"`
	APIKey        string `json:"apiKey"`
	SkipTLSVerify bool   `json:"skipTlsVerify"`
	Actor         string `json:"actor,omitempty"`
}

type BtTestConnectionRequest struct {
	PanelURL      string `json:"panelUrl,omitempty"`
	APIKey        string `json:"apiKey,omitempty"`
	SkipTLSVerify *bool  `json:"skipTlsVerify,omitempty"`
}

type BtTestConnectionResponse struct {
	OK        bool   `json:"ok"`
	BtVersion string `json:"btVersion"`
	System    string `json:"system"`
	Message   string `json:"message"`
	CheckedAt string `json:"checkedAt"`
}

type BtSystemInfo struct {
	System        string   `json:"system"`
	Version       string   `json:"version"`
	MemTotalMB    *float64 `json:"memTotalMb"`
	MemRealUsedMB *float64 `json:"memRealUsedMb"`
}

type BtSite struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Status      string `json:"status"`
	PS          string `json:"ps"`
	Addtime     string `json:"addtime"`
	Edate       string `json:"edate"`
	ProjectType string `json:"projectType"`
}

type BtFirewallRule struct {
	ID       int    `json:"id"`
	Port     string `json:"port"`
	Protocol string `json:"protocol,omitempty"`
	Types    string `json:"types,omitempty"`
	Source   string `json:"source,omitempty"`
	PS       string `json:"ps"`
	Addtime  string `json:"addtime"`
	Status   string `json:"status"`
}

type BtCrontab struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Cycle   string `json:"cycle"`
	Status  string `json:"status"`
	Addtime string `json:"addtime"`
	Echo    string `json:"echo"`
}

type BtDatabase struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Username    string `json:"username"`
	Type        string `json:"type"`
	PS          string `json:"ps"`
	Addtime     string `json:"addtime"`
	BackupCount int    `json:"backupCount"`
}

type BtProject struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	ProjectType string   `json:"projectType"`
	Path        string   `json:"path"`
	RunStatus   string   `json:"runStatus"`
	Port        string   `json:"port"`
	RunCmd      string   `json:"runCmd"`
	Domains     []string `json:"domains"`
	PS          string   `json:"ps"`
	Addtime     string   `json:"addtime"`
}

type BtProjectLogsResponse struct {
	HostID      string   `json:"hostId"`
	Project     string   `json:"project"`
	ProjectType string   `json:"projectType"`
	Tail        int      `json:"tail"`
	Lines       []string `json:"lines"`
	FetchedAt   string   `json:"fetchedAt"`
}

type BtPanelOverview struct {
	Binding       BtPanelBinding   `json:"binding"`
	System        *BtSystemInfo    `json:"system"`
	Sites         []BtSite         `json:"sites"`
	Projects      []BtProject      `json:"projects"`
	FirewallRules []BtFirewallRule `json:"firewallRules"`
	Crontabs      []BtCrontab      `json:"crontabs"`
	Databases     []BtDatabase     `json:"databases"`
	FetchedAt     string           `json:"fetchedAt"`
	Warnings      []string         `json:"warnings"`
}

type BtPanelActionRequest struct {
	Action          string            `json:"action"`
	TargetID        string            `json:"targetId,omitempty"`
	TargetLabel     string            `json:"targetLabel"`
	Params          map[string]string `json:"params,omitempty"`
	Reason          string            `json:"reason,omitempty"`
	Actor           string            `json:"actor,omitempty"`
	ViaConfirmation bool              `json:"viaConfirmation"`
}

type BtPanelActionResponse struct {
	OK       bool          `json:"ok"`
	Result   AuditResult   `json:"result"`
	Message  string        `json:"message"`
	Output   string        `json:"output,omitempty"`
	AuditLog AuditLogEntry `json:"auditLog"`
}

// ============================================================================
// 5. Docker Plugin V2 DTOs (Logs, Safe Inspect Summary, Compose File Editor)
// ============================================================================

type DockerLogsResponse struct {
	HostID    string   `json:"hostId"`
	Container string   `json:"container"`
	Tail      int      `json:"tail"`
	Lines     []string `json:"lines"`
	FetchedAt string   `json:"fetchedAt"`
}

type DockerMount struct {
	Type        string `json:"type"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	RW          bool   `json:"rw"`
}

// DockerInspectSummary returns read-only container diagnostics.
// Security invariant: EnvKeys MUST contain strictly environment variable key
// names only — NEVER raw secret/env values.
type DockerInspectSummary struct {
	HostID             string        `json:"hostId"`
	Container          string        `json:"container"`
	ID                 string        `json:"id"`
	Image              string        `json:"image"`
	State              string        `json:"state"`
	Status             string        `json:"status"`
	StartedAt          string        `json:"startedAt"`
	RestartCount       int           `json:"restartCount"`
	RestartPolicy      string        `json:"restartPolicy"`
	Networks           []string      `json:"networks"`
	Ports              []string      `json:"ports"`
	Mounts             []DockerMount `json:"mounts"`
	EnvKeys            []string      `json:"envKeys"`
	ComposeProject     string        `json:"composeProject,omitempty"`
	ComposeService     string        `json:"composeService,omitempty"`
	ComposeWorkdir     string        `json:"composeWorkdir,omitempty"`
	ComposeConfigFiles []string      `json:"composeConfigFiles"`
}

type ComposeFileResponse struct {
	HostID    string `json:"hostId"`
	Project   string `json:"project"`
	Path      string `json:"path"`
	Content   string `json:"content"`
	Editable  bool   `json:"editable"`
	BackupDir string `json:"backupDir"`
}

type UpdateComposeFileRequest struct {
	Content         string `json:"content"`
	ApplyUp         bool   `json:"applyUp"`
	Reason          string `json:"reason,omitempty"`
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type UpdateComposeFileResponse struct {
	OK         bool          `json:"ok"`
	Project    string        `json:"project"`
	Path       string        `json:"path"`
	BackupPath string        `json:"backupPath,omitempty"`
	Applied    bool          `json:"applied"`
	Message    string        `json:"message"`
	Output     string        `json:"output,omitempty"`
	AuditLog   AuditLogEntry `json:"auditLog"`
}

// ============================================================================
// 6. Real-Host Asset Discovery DTOs
// ============================================================================

type DiscoverySyncResponse struct {
	OK                bool          `json:"ok"`
	HostID            string        `json:"hostId"`
	ProjectsUpserted  int           `json:"projectsUpserted"`
	ServicesUpserted  int           `json:"servicesUpserted"`
	InstancesUpserted int           `json:"instancesUpserted"`
	DomainsUpserted   int           `json:"domainsUpserted"`
	EndpointsUpserted int           `json:"endpointsUpserted"`
	LinkedEndpoints   int           `json:"linkedEndpoints"`
	Warnings          []string      `json:"warnings"`
	SyncedAt          string        `json:"syncedAt"`
	AuditLog          AuditLogEntry `json:"auditLog"`
}

// ============================================================================
// 7. Kernel Info, Host Settings/Credentials/SSH Config, Global Plugin Settings
// ============================================================================

// HostCredentialSummary describes a per-host probe credential.
// Security invariant: NEVER include raw token or token_hash fields.
type HostCredentialSummary struct {
	CredentialID string `json:"credentialId"`
	HostID       string `json:"hostId"`
	Label        string `json:"label"`
	CreatedAt    string `json:"createdAt"`
	LastUsedAt   string `json:"lastUsedAt"`
	RevokedAt    string `json:"revokedAt"`
	Active       bool   `json:"active"`
}

type UpdateHostRequest struct {
	Name     string `json:"name,omitempty"`
	Region   string `json:"region,omitempty"`
	Provider string `json:"provider,omitempty"`
	Role     string `json:"role,omitempty"`
	IP       string `json:"ip,omitempty"`
	Actor    string `json:"actor,omitempty"`
}

type RotateCredentialRequest struct {
	Label           string `json:"label,omitempty"`
	RevokeExisting  bool   `json:"revokeExisting"`
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

// RotateCredentialResponse carries a one-time newly minted probe bearer token.
type RotateCredentialResponse struct {
	OK           bool          `json:"ok"`
	HostID       string        `json:"hostId"`
	CredentialID string        `json:"credentialId"`
	Token        string        `json:"token"`
	CreatedAt    string        `json:"createdAt"`
	AuditLog     AuditLogEntry `json:"auditLog"`
}

type HostSSHConfig struct {
	HostID           string `json:"hostId"`
	IsLocalHost      bool   `json:"isLocalHost"`
	SSHHost          string `json:"sshHost"`
	SSHPort          int    `json:"sshPort"`
	SSHUser          string `json:"sshUser"`
	PubkeyInstalled  bool   `json:"pubkeyInstalled"`
	LastTestStatus   string `json:"lastTestStatus"`
	LastTestError    string `json:"lastTestError"`
	LastTestedAt     string `json:"lastTestedAt"`
	MasterPublicKey  string `json:"masterPublicKey"`
	AddPubkeyCommand string `json:"addPubkeyCommand"`
}

type UpsertHostSSHConfigRequest struct {
	SSHHost         string `json:"sshHost"`
	SSHPort         int    `json:"sshPort"`
	SSHUser         string `json:"sshUser"`
	PubkeyInstalled bool   `json:"pubkeyInstalled"`
	Actor           string `json:"actor,omitempty"`
}

type TestHostSSHRequest struct {
	SSHHost string `json:"sshHost,omitempty"`
	SSHPort int    `json:"sshPort,omitempty"`
	SSHUser string `json:"sshUser,omitempty"`
}

type TestHostSSHResponse struct {
	OK             bool   `json:"ok"`
	HostID         string `json:"hostId"`
	SSHTarget      string `json:"sshTarget"`
	RemoteHostname string `json:"remoteHostname"`
	RemoteOS       string `json:"remoteOs"`
	RemoteArch     string `json:"remoteArch"`
	LatencyMs      int64  `json:"latencyMs"`
	Message        string `json:"message"`
	TestedAt       string `json:"testedAt"`
}

type RemoteInstallProbeRequest struct {
	ServerURL       string `json:"serverUrl"`
	Interval        string `json:"interval,omitempty"`
	NoDockerRo      bool   `json:"noDockerRo,omitempty"`
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type RemoteInstallProbeResponse struct {
	OK           bool          `json:"ok"`
	HostID       string        `json:"hostId"`
	CredentialID string        `json:"credentialId"`
	ServerURL    string        `json:"serverUrl"`
	Message      string        `json:"message"`
	Output       string        `json:"output,omitempty"`
	AuditLog     AuditLogEntry `json:"auditLog"`
}

type RemoteUpgradeProbeRequest struct {
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type RemoteUpgradeProbeResponse struct {
	OK            bool          `json:"ok"`
	HostID        string        `json:"hostId"`
	HostName      string        `json:"hostName"`
	FromVersion   string        `json:"fromVersion,omitempty"`
	TargetVersion string        `json:"targetVersion"`
	Message       string        `json:"message"`
	Output        string        `json:"output,omitempty"`
	AuditLog      AuditLogEntry `json:"auditLog"`
}

type OutdatedProbeHostDTO struct {
	HostID         string `json:"hostId"`
	HostName       string `json:"hostName"`
	CurrentVersion string `json:"currentVersion"`
	TargetVersion  string `json:"targetVersion"`
	ProbeStatus    string `json:"probeStatus"`
	SSHConfigured  bool   `json:"sshConfigured"`
	ManualCommand  string `json:"manualCommand"`
}

type SystemUpdateCheckResponse struct {
	CurrentVersion       string                 `json:"currentVersion"`
	LatestVersion        string                 `json:"latestVersion,omitempty"`
	LatestTag            string                 `json:"latestTag,omitempty"`
	HasUpdate            bool                   `json:"hasUpdate"`
	ReleaseTitle         string                 `json:"releaseTitle,omitempty"`
	ReleaseURL           string                 `json:"releaseUrl,omitempty"`
	ReleaseNotes         string                 `json:"releaseNotes,omitempty"`
	PublishedAt          string                 `json:"publishedAt,omitempty"`
	CheckedAt            string                 `json:"checkedAt"`
	CheckDisabled        bool                   `json:"checkDisabled,omitempty"`
	CheckError           string                 `json:"checkError,omitempty"`
	CanSelfUpgrade       bool                   `json:"canSelfUpgrade"`
	SelfUpgradeReason    string                 `json:"selfUpgradeReason,omitempty"`
	SelfUpgradeHostID    string                 `json:"selfUpgradeHostId,omitempty"`
	SelfUpgradeHostName  string                 `json:"selfUpgradeHostName,omitempty"`
	ComposeWorkdir       string                 `json:"composeWorkdir,omitempty"`
	RunningServices      []string               `json:"runningServices,omitempty"`
	ManualCommand        string                 `json:"manualCommand"`
	EmbeddedProbeVersion string                 `json:"embeddedProbeVersion"`
	OutdatedProbeHosts   []OutdatedProbeHostDTO `json:"outdatedProbeHosts"`
}

type SystemSelfUpgradeRequest struct {
	TargetTag       string `json:"targetTag,omitempty"`
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type SystemSelfUpgradeResponse struct {
	OK            bool          `json:"ok"`
	Stage         string        `json:"stage"`
	TargetVersion string        `json:"targetVersion,omitempty"`
	HostID        string        `json:"hostId,omitempty"`
	ComposeDir    string        `json:"composeDir,omitempty"`
	Services      []string      `json:"services,omitempty"`
	LogPath       string        `json:"logPath,omitempty"`
	Message       string        `json:"message"`
	Output        string        `json:"output,omitempty"`
	ManualCommand string        `json:"manualCommand,omitempty"`
	AuditLog      AuditLogEntry `json:"auditLog"`
}

type KernelInfoResponse struct {
	Version                string   `json:"version"`
	MasterPublicKey        string   `json:"masterPublicKey"`
	AddPubkeyCommand       string   `json:"addPubkeyCommand"`
	StaleThresholdSec      int      `json:"staleThresholdSec"`
	DisconnectThresholdSec int      `json:"disconnectThresholdSec"`
	ReportIntervalSec      int      `json:"reportIntervalSec"`
	AvailableArtifacts     []string `json:"availableArtifacts"`
	ListenAddr             string   `json:"listenAddr"`
	DefaultProbeServerURL  string   `json:"defaultProbeServerUrl,omitempty"`
	MetricRetentionDays    int      `json:"metricRetentionDays"`
	MetricRetentionSource  string   `json:"metricRetentionSource"`
	EnvMetricRetentionDays int      `json:"envMetricRetentionDays"`
	DatabaseSizeBytes      int64    `json:"databaseSizeBytes"`
	MetricTableSizeBytes   int64    `json:"metricTableSizeBytes"`
	MetricSnapshotRows     int64    `json:"metricSnapshotRows"`
}

type UpdateMetricRetentionRequest struct {
	RetentionDays int    `json:"retentionDays"`
	Actor         string `json:"actor,omitempty"`
}

type UpdateMetricRetentionResponse struct {
	OK                     bool          `json:"ok"`
	MetricRetentionDays    int           `json:"metricRetentionDays"`
	MetricRetentionSource  string        `json:"metricRetentionSource"`
	EnvMetricRetentionDays int           `json:"envMetricRetentionDays"`
	AuditLog               AuditLogEntry `json:"auditLog"`
}

type PruneMetricSnapshotsRequest struct {
	ViaConfirmation bool   `json:"viaConfirmation"`
	Actor           string `json:"actor,omitempty"`
}

type PruneMetricSnapshotsResponse struct {
	OK                   bool          `json:"ok"`
	DeletedRows          int64         `json:"deletedRows"`
	RetentionDays        int           `json:"retentionDays"`
	DatabaseSizeBytes    int64         `json:"databaseSizeBytes"`
	MetricTableSizeBytes int64         `json:"metricTableSizeBytes"`
	MetricSnapshotRows   int64         `json:"metricSnapshotRows"`
	AuditLog             AuditLogEntry `json:"auditLog"`
}

// PluginSettingsDTO returns scoped generic plugin settings, non-sensitive config,
// and masked secret previews.
// Security invariant: NEVER include raw plaintext `secrets` field.
type PluginSettingsDTO struct {
	PluginID      string            `json:"pluginId"`
	ScopeHostID   string            `json:"scopeHostId"`
	Configured    bool              `json:"configured"`
	Settings      map[string]any    `json:"settings"`
	Config        map[string]string `json:"config"`
	SecretsMasked map[string]string `json:"secretsMasked"`
	UpdatedBy     string            `json:"updatedBy"`
	UpdatedAt     string            `json:"updatedAt"`
}

type UpdatePluginSettingsRequest struct {
	Settings     map[string]any    `json:"settings,omitempty"`
	Config       map[string]string `json:"config,omitempty"`
	Secrets      map[string]string `json:"secrets,omitempty"`
	ClearSecrets []string          `json:"clearSecrets,omitempty"`
	Actor        string            `json:"actor,omitempty"`
}

type DeletePluginSettingsResponse struct {
	Deleted     bool   `json:"deleted"`
	PluginID    string `json:"pluginId"`
	ScopeHostID string `json:"scopeHostId"`
}

// ============================================================================
// 8. Single-Key Admin Authentication DTOs
// ============================================================================

type AuthStatusResponse struct {
	AuthEnabled   bool   `json:"authEnabled"`
	Authenticated bool   `json:"authenticated"`
	ExpiresAt     string `json:"expiresAt,omitempty"`
}

type AuthLoginRequest struct {
	Key string `json:"key"`
}

type AuthLoginResponse struct {
	OK            bool   `json:"ok"`
	Authenticated bool   `json:"authenticated"`
	ExpiresAt     string `json:"expiresAt,omitempty"`
	Message       string `json:"message,omitempty"`
}

// ============================================================================
// 9. DNS Provider & Domain Record Management DTOs (Cloudflare / Aliyun / TencentCloud / DNSPod)
// ============================================================================

type DNSRecord struct {
	ID                 string `json:"id"`
	RegisteredDomainID string `json:"registeredDomainId"`
	Provider           string `json:"provider"`
	ProviderRecordID   string `json:"providerRecordId"`
	FQDN               string `json:"fqdn"`
	RR                 string `json:"rr"`
	Type               string `json:"type"`
	Content            string `json:"content"`
	TTL                int    `json:"ttl"`
	Proxied            *bool  `json:"proxied,omitempty"`
	Priority           *int   `json:"priority,omitempty"`
	Line               string `json:"line,omitempty"`
	Status             string `json:"status"`
	Remark             string `json:"remark,omitempty"`
	SyncedAt           string `json:"syncedAt"`
}

type DomainDNSRecordsResponse struct {
	DomainID       string      `json:"domainId"`
	Domain         string      `json:"domain"`
	Provider       string      `json:"provider"`
	ProviderZoneID string      `json:"providerZoneId"`
	LastSyncedAt   string      `json:"lastSyncedAt,omitempty"`
	Records        []DNSRecord `json:"records"`
	Warnings       []string    `json:"warnings,omitempty"`
}

type TestDNSProvidersRequest struct {
	Provider              string `json:"provider,omitempty"`
	AccountID             string `json:"accountId,omitempty"`
	CloudflareAPIToken    string `json:"cloudflareApiToken,omitempty"`
	AliyunAccessKeyID     string `json:"aliyunAccessKeyId,omitempty"`
	AliyunAccessKeySecret string `json:"aliyunAccessKeySecret,omitempty"`
	TencentCloudSecretID  string `json:"tencentCloudSecretId,omitempty"`
	TencentCloudSecretKey string `json:"tencentCloudSecretKey,omitempty"`
	DNSPodTokenID         string `json:"dnspodTokenId,omitempty"`
	DNSPodToken           string `json:"dnspodToken,omitempty"`
}

type DNSProviderTestItem struct {
	Provider    string `json:"provider"`
	AccountID   string `json:"accountId,omitempty"`
	AccountName string `json:"accountName,omitempty"`
	Configured  bool   `json:"configured"`
	OK          bool   `json:"ok"`
	ZoneCount   int    `json:"zoneCount"`
	DomainAPIOK *bool  `json:"domainApiOk,omitempty"`
	LatencyMs   int64  `json:"latencyMs"`
	Message     string `json:"message"`
}

type TestDNSProvidersResponse struct {
	OK      bool                  `json:"ok"`
	Results []DNSProviderTestItem `json:"results"`
}

type SyncDomainsRequest struct {
	Provider  string `json:"provider,omitempty"`
	AccountID string `json:"accountId,omitempty"`
	DomainID  string `json:"domainId,omitempty"`
	Actor     string `json:"actor,omitempty"`
}

type SyncDomainsResponse struct {
	OK               bool           `json:"ok"`
	ProvidersSynced  []string       `json:"providersSynced"`
	AccountsSynced   int            `json:"accountsSynced,omitempty"`
	DomainsSynced    int            `json:"domainsSynced"`
	RecordsSynced    int            `json:"recordsSynced"`
	EndpointsUpdated int            `json:"endpointsUpdated"`
	Warnings         []string       `json:"warnings"`
	AuditLog         *AuditLogEntry `json:"auditLog,omitempty"`
}

// DNSAccountCertificateRef describes a managed certificate or DNS validation
// delegation rule that references a shared DNS provider account.
type DNSAccountCertificateRef struct {
	CertificateID   string `json:"certificateId"`
	CertificateName string `json:"certificateName"`
	Usage           string `json:"usage,omitempty"` // "default" | "direct" | "cname_delegation"
}

// DNSProviderAccountDTO describes a named DNS provider account
// (Cloudflare, Aliyun, TencentCloud API 3.0, or legacy DNSPod Token).
// Security invariant: NEVER include raw plaintext secret values.
type DNSProviderAccountDTO struct {
	ID               string            `json:"id"`
	Provider         string            `json:"provider"`
	Name             string            `json:"name"`
	Note             string            `json:"note,omitempty"`
	Enabled          bool              `json:"enabled"`
	SecretsMasked    map[string]string `json:"secretsMasked"`
	LastTestedAt     string            `json:"lastTestedAt,omitempty"`
	LastTestOK       *bool             `json:"lastTestOk,omitempty"`
	LastTestMessage  string            `json:"lastTestMessage,omitempty"`
	DomainCount      int               `json:"domainCount"`
	CertificateCount int               `json:"certificateCount"`
	CreatedAt        string            `json:"createdAt"`
	UpdatedAt        string            `json:"updatedAt"`
}

type DNSProviderAccountsPayload struct {
	Accounts []DNSProviderAccountDTO `json:"accounts"`
}

type UpsertDNSProviderAccountRequest struct {
	Provider              string `json:"provider"`
	Name                  string `json:"name"`
	Note                  string `json:"note,omitempty"`
	Enabled               *bool  `json:"enabled,omitempty"`
	CloudflareAPIToken    string `json:"cloudflareApiToken,omitempty"`
	AliyunAccessKeyID     string `json:"aliyunAccessKeyId,omitempty"`
	AliyunAccessKeySecret string `json:"aliyunAccessKeySecret,omitempty"`
	TencentCloudSecretID  string `json:"tencentCloudSecretId,omitempty"`
	TencentCloudSecretKey string `json:"tencentCloudSecretKey,omitempty"`
	DNSPodTokenID         string `json:"dnspodTokenId,omitempty"`
	DNSPodToken           string `json:"dnspodToken,omitempty"`
	Actor                 string `json:"actor,omitempty"`
}

type DeleteDNSProviderAccountRequest struct {
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type DNSProviderAccountMutationResponse struct {
	OK                       bool                       `json:"ok"`
	Account                  *DNSProviderAccountDTO     `json:"account,omitempty"`
	ReferencedByCertificates []DNSAccountCertificateRef `json:"referencedByCertificates,omitempty"`
	AuditLog                 *AuditLogEntry             `json:"auditLog,omitempty"`
	Message                  string                     `json:"message"`
}

type UpsertDNSRecordRequest struct {
	RR              string `json:"rr"`
	Type            string `json:"type"`
	Content         string `json:"content"`
	TTL             int    `json:"ttl"`
	Proxied         *bool  `json:"proxied,omitempty"`
	Priority        *int   `json:"priority,omitempty"`
	Line            string `json:"line,omitempty"`
	Remark          string `json:"remark,omitempty"`
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type DeleteDNSRecordRequest struct {
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type DNSRecordMutationResponse struct {
	OK       bool           `json:"ok"`
	Record   *DNSRecord     `json:"record,omitempty"`
	AuditLog *AuditLogEntry `json:"auditLog,omitempty"`
	Message  string         `json:"message"`
}

type ProbeEndpointResponse struct {
	OK       bool             `json:"ok"`
	Endpoint HostnameEndpoint `json:"endpoint"`
	Message  string           `json:"message"`
}

// ============================================================================
// 10. Process Management & Live Network/Firewall DTOs
// ============================================================================

type HostProcess struct {
	PID             int      `json:"pid"`
	PPID            int      `json:"ppid"`
	User            string   `json:"user"`
	Name            string   `json:"name"`
	State           string   `json:"state"`
	CPUPct          *float64 `json:"cpuPct"`
	MemPct          *float64 `json:"memPct"`
	RSSMB           *float64 `json:"rssMb"`
	VSZMB           *float64 `json:"vszMb"`
	Threads         int      `json:"threads"`
	ElapsedSec      int64    `json:"elapsedSec"`
	CommandLine     string   `json:"commandLine"`
	ListeningPorts  []string `json:"listeningPorts"`
	SystemdUnit     string   `json:"systemdUnit,omitempty"`
	ContainerName   string   `json:"containerName,omitempty"`
	IsKernelThread  bool     `json:"isKernelThread,omitempty"`
	Protected       bool     `json:"protected,omitempty"`
	ProtectedReason string   `json:"protectedReason,omitempty"`
}

type HostProcessListResponse struct {
	HostID        string        `json:"hostId"`
	Source        string        `json:"source"` // "live" | "probe"
	TotalCount    int           `json:"totalCount"`
	RunningCount  int           `json:"runningCount"`
	SleepingCount int           `json:"sleepingCount"`
	ZombieCount   int           `json:"zombieCount"`
	StoppedCount  int           `json:"stoppedCount"`
	Processes     []HostProcess `json:"processes"`
	FetchedAt     string        `json:"fetchedAt"`
	Notice        string        `json:"notice,omitempty"`
}

type HostProcessChild struct {
	PID    int      `json:"pid"`
	Name   string   `json:"name"`
	State  string   `json:"state"`
	CPUPct *float64 `json:"cpuPct"`
	RSSMB  *float64 `json:"rssMb"`
}

// HostProcessDetail returns detailed read-only diagnostics for a single process.
// Security invariant: EnvKeys contains strictly environment variable KEY names
// only — NEVER raw secret/env values.
type HostProcessDetail struct {
	HostID     string             `json:"hostId"`
	Process    HostProcess        `json:"process"`
	ParentName string             `json:"parentName,omitempty"`
	Cwd        string             `json:"cwd,omitempty"`
	Exe        string             `json:"exe,omitempty"`
	Cgroup     string             `json:"cgroup,omitempty"`
	OpenFDs    *int               `json:"openFds"`
	EnvKeys    []string           `json:"envKeys"`
	Children   []HostProcessChild `json:"children"`
	FetchedAt  string             `json:"fetchedAt"`
}

type NetworkLiveResponse struct {
	HostID          string          `json:"hostId"`
	ListeningPorts  []ListeningPort `json:"listeningPorts"`
	FirewallRules   []FirewallRule  `json:"firewallRules"`
	FirewallActive  bool            `json:"firewallActive"`
	DefaultIncoming string          `json:"defaultIncoming,omitempty"`
	DefaultOutgoing string          `json:"defaultOutgoing,omitempty"`
	Source          string          `json:"source"` // "live" | "probe"
	FetchedAt       string          `json:"fetchedAt"`
	Notice          string          `json:"notice,omitempty"`
}

// TerminalPreflightResponse reports whether a host is ready for an interactive
// Web SSH terminal session (GET /api/v1/hosts/{id}/terminal/preflight).
type TerminalPreflightResponse struct {
	OK            bool   `json:"ok"`
	HostID        string `json:"hostId"`
	HostName      string `json:"hostName"`
	HostStatus    string `json:"hostStatus"`
	PluginEnabled bool   `json:"pluginEnabled"`
	SSHConfigured bool   `json:"sshConfigured"`
	SSHHost       string `json:"sshHost"`
	SSHPort       int    `json:"sshPort"`
	SSHUser       string `json:"sshUser"`
	KeyReady      bool   `json:"keyReady"`
	Reason        string `json:"reason"`
	Message       string `json:"message"`
}

// ============================================================================
// Native Claude AI Control Plane & MCP DTOs
// ============================================================================

type ClaudeConfigDTO struct {
	Configured            bool     `json:"configured"`
	RuntimeMode           string   `json:"runtimeMode"` // "claude-code" | "direct-api"
	APIFormat             string   `json:"apiFormat"`   // "anthropic" | "openai"
	RunnerOnline          bool     `json:"runnerOnline"`
	RunnerCLIVersion      string   `json:"runnerCliVersion,omitempty"`
	BaseURL               string   `json:"baseUrl"`
	APIKeyMasked          string   `json:"apiKeyMasked"`
	HasAPIKey             bool     `json:"hasApiKey"`
	AuthHeaderMode        string   `json:"authHeaderMode"` // "x-api-key" | "bearer"
	DefaultModel          string   `json:"defaultModel"`
	CustomModels          []string `json:"customModels"`
	ThinkingEffort        string   `json:"thinkingEffort"` // "off" | "low" | "medium" | "high" | "max"
	ShowThinking          bool     `json:"showThinking"`
	MaxTokens             int      `json:"maxTokens"`
	MaxToolSteps          int      `json:"maxToolSteps"`
	TimeoutSec            int      `json:"timeoutSec"`
	CustomSystemPrompt    string   `json:"customSystemPrompt"`
	KernelSystemPrompt    string   `json:"kernelSystemPrompt"`
	GlobalWriteKillSwitch bool     `json:"globalWriteKillSwitch"`
	UpdatedAt             string   `json:"updatedAt,omitempty"`
}

type UpdateClaudeConfigRequest struct {
	RuntimeMode           *string  `json:"runtimeMode,omitempty"`
	APIFormat             *string  `json:"apiFormat,omitempty"`
	BaseURL               *string  `json:"baseUrl,omitempty"`
	APIKey                *string  `json:"apiKey,omitempty"`
	ClearAPIKey           bool     `json:"clearApiKey,omitempty"`
	AuthHeaderMode        *string  `json:"authHeaderMode,omitempty"`
	DefaultModel          *string  `json:"defaultModel,omitempty"`
	CustomModels          []string `json:"customModels,omitempty"`
	CustomModelsSet       bool     `json:"-"` // internal helper
	ThinkingEffort        *string  `json:"thinkingEffort,omitempty"`
	ShowThinking          *bool    `json:"showThinking,omitempty"`
	MaxTokens             *int     `json:"maxTokens,omitempty"`
	MaxToolSteps          *int     `json:"maxToolSteps,omitempty"`
	TimeoutSec            *int     `json:"timeoutSec,omitempty"`
	CustomSystemPrompt    *string  `json:"customSystemPrompt,omitempty"`
	GlobalWriteKillSwitch *bool    `json:"globalWriteKillSwitch,omitempty"`
	Actor                 string   `json:"actor,omitempty"`
}

type TestClaudeConfigRequest struct {
	APIFormat      string `json:"apiFormat,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	AuthHeaderMode string `json:"authHeaderMode,omitempty"`
	Model          string `json:"model,omitempty"`
}

type TestClaudeConfigResponse struct {
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs"`
	Model     string `json:"model"`
	Message   string `json:"message"`
}

type ClaudeModelInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName,omitempty"`
	OwnedBy     string `json:"ownedBy,omitempty"`
}

type ClaudeListModelsRequest struct {
	APIFormat      string `json:"apiFormat,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	AuthHeaderMode string `json:"authHeaderMode,omitempty"`
}

type ClaudeListModelsResponse struct {
	OK      bool              `json:"ok"`
	Models  []ClaudeModelInfo `json:"models"`
	Message string            `json:"message,omitempty"`
}

type ClaudeHostPolicyDTO struct {
	HostID                 string `json:"hostId"`
	HostName               string `json:"hostName"`
	HostStatus             string `json:"hostStatus"`
	PermissionTier         string `json:"permissionTier"` // "disabled" | "read_only" | "confirm_write" | "auto_fix"
	DebugShellEnabled      bool   `json:"debugShellEnabled"`
	DebugShellActive       bool   `json:"debugShellActive"`
	DebugShellExpiresAt    string `json:"debugShellExpiresAt,omitempty"`
	DebugShellRemainingSec int    `json:"debugShellRemainingSec"`
	HostNote               string `json:"hostNote"`
	UpdatedAt              string `json:"updatedAt,omitempty"`
}

type ClaudeHostPoliciesResponse struct {
	Items []ClaudeHostPolicyDTO `json:"items"`
}

type UpdateClaudeHostPolicyRequest struct {
	PermissionTier string `json:"permissionTier"`
	HostNote       string `json:"hostNote"`
	Actor          string `json:"actor,omitempty"`
}

type ToggleClaudeDebugShellRequest struct {
	Enabled    bool   `json:"enabled"`
	TTLMinutes int    `json:"ttlMinutes,omitempty"` // 15 | 30 | 60
	Actor      string `json:"actor,omitempty"`
}

type ClaudeOpenWebSshTarget struct {
	HostID      string `json:"hostId"`
	HostName    string `json:"hostName"`
	HostStatus  string `json:"hostStatus"`
	Ready       bool   `json:"ready"`
	SSHTarget   string `json:"sshTarget,omitempty"`
	RoutePath   string `json:"routePath,omitempty"`
	Reason      string `json:"reason,omitempty"`
	ReasonLabel string `json:"reasonLabel,omitempty"`
}

type ClaudeToolUIAction struct {
	Type                string                   `json:"type"` // "open_web_ssh"
	WebSSHPluginEnabled bool                     `json:"webSshPluginEnabled"`
	InitialCommand      string                   `json:"initialCommand,omitempty"`
	Targets             []ClaudeOpenWebSshTarget `json:"targets"`
}

type ClaudeToolCallRecord struct {
	ID            string              `json:"id"`
	ToolName      string              `json:"toolName"`
	Category      string              `json:"category"`                // "read" | "write" | "debug"
	ExecutionMode string              `json:"executionMode,omitempty"` // "api" | "ssh"
	HostID        string              `json:"hostId,omitempty"`
	HostName      string              `json:"hostName,omitempty"`
	Summary       string              `json:"summary"`
	Command       string              `json:"command,omitempty"`
	ArgsJSON      string              `json:"argsJson,omitempty"`
	Status        string              `json:"status"` // "running" | "pending_approval" | "success" | "rejected" | "blocked" | "error"
	Output        string              `json:"output,omitempty"`
	Truncated     bool                `json:"truncated,omitempty"`
	DurationMs    int64               `json:"durationMs,omitempty"`
	ApprovalID    string              `json:"approvalId,omitempty"`
	DiffBefore    string              `json:"diffBefore,omitempty"`
	DiffAfter     string              `json:"diffAfter,omitempty"`
	BackupPath    string              `json:"backupPath,omitempty"`
	AuditID        string              `json:"auditId,omitempty"`
	TextOffset     int                 `json:"textOffset,omitempty"`
	ThinkingOffset *int                `json:"thinkingOffset,omitempty"`
	UIAction       *ClaudeToolUIAction `json:"uiAction,omitempty"`
	StartedAt     string              `json:"startedAt"`
	FinishedAt    string              `json:"finishedAt,omitempty"`
}

type ClaudeApprovalDTO struct {
	ID         string `json:"id"`
	SessionID  string `json:"sessionId"`
	MessageID  string `json:"messageId"`
	ToolCallID string `json:"toolCallId"`
	HostID     string `json:"hostId"`
	HostName   string `json:"hostName"`
	ToolName   string `json:"toolName"`
	Summary    string `json:"summary"`
	ArgsJSON   string `json:"argsJson"`
	DiffBefore string `json:"diffBefore,omitempty"`
	DiffAfter  string `json:"diffAfter,omitempty"`
	Status     string `json:"status"` // "pending" | "approved" | "rejected" | "expired"
	CreatedAt  string `json:"createdAt"`
	DecidedAt  string `json:"decidedAt,omitempty"`
}

type ClaudeMessageDTO struct {
	ID             string                 `json:"id"`
	SessionID      string                 `json:"sessionId"`
	Role           string                 `json:"role"` // "user" | "assistant"
	Content        string                 `json:"content"`
	ThinkingText   string                 `json:"thinkingText,omitempty"`
	ToolCalls      []ClaudeToolCallRecord `json:"toolCalls"`
	Status         string                 `json:"status"` // "streaming" | "done" | "cancelled" | "error"
	ErrorMessage   string                 `json:"errorMessage,omitempty"`
	Model          string                 `json:"model,omitempty"`
	ThinkingEffort string                 `json:"thinkingEffort,omitempty"`
	InputTokens    int64                  `json:"inputTokens,omitempty"`
	OutputTokens   int64                  `json:"outputTokens,omitempty"`
	CreatedAt      string                 `json:"createdAt"`
}

type ClaudeSessionSummaryDTO struct {
	ID                string `json:"id"`
	Title             string `json:"title"`
	ScopeType         string `json:"scopeType"` // "global" | "host" | "service" | "domain"
	ScopeTargetID     string `json:"scopeTargetId,omitempty"`
	ScopeLabel        string `json:"scopeLabel"`
	ScopeSublabel     string `json:"scopeSublabel"`
	ScopeRoutePath    string `json:"scopeRoutePath"`
	Model             string `json:"model"`
	ThinkingEffort    string `json:"thinkingEffort"`
	CLISessionID      string `json:"cliSessionId,omitempty"`
	LastContextTokens int64  `json:"lastContextTokens,omitempty"`
	MessageCount      int    `json:"messageCount"`
	ToolCallCount     int    `json:"toolCallCount"`
	TotalInputTokens  int64  `json:"totalInputTokens"`
	TotalOutputTokens int64  `json:"totalOutputTokens"`
	CreatedAt         string `json:"createdAt"`
	UpdatedAt         string `json:"updatedAt"`
}

type CompactClaudeSessionResponse struct {
	OK            bool   `json:"ok"`
	PreTokens     int64  `json:"preTokens"`
	PostTokens    int64  `json:"postTokens"`
	DroppedTokens int64  `json:"droppedTokens"`
	DurationMs    int64  `json:"durationMs"`
	Message       string `json:"message"`
}

type ClaudeSessionsResponse struct {
	Items []ClaudeSessionSummaryDTO `json:"items"`
}

type CreateClaudeSessionRequest struct {
	Title          string `json:"title,omitempty"`
	ScopeType      string `json:"scopeType"`
	ScopeTargetID  string `json:"scopeTargetId,omitempty"`
	ScopeLabel     string `json:"scopeLabel"`
	ScopeSublabel  string `json:"scopeSublabel,omitempty"`
	ScopeRoutePath string `json:"scopeRoutePath,omitempty"`
	Model          string `json:"model,omitempty"`
	ThinkingEffort string `json:"thinkingEffort,omitempty"`
}

type UpdateClaudeSessionRequest struct {
	Title          *string `json:"title,omitempty"`
	Model          *string `json:"model,omitempty"`
	ThinkingEffort *string `json:"thinkingEffort,omitempty"`
}

type ClaudeSessionDetailDTO struct {
	ClaudeSessionSummaryDTO
	Messages         []ClaudeMessageDTO  `json:"messages"`
	PendingApprovals []ClaudeApprovalDTO `json:"pendingApprovals"`
}

type CleanupClaudeSessionsRequest struct {
	Mode            string   `json:"mode"` // "ids" | "older_than_days" | "host" | "all"
	SessionIDs      []string `json:"sessionIds,omitempty"`
	OlderThanDays   int      `json:"olderThanDays,omitempty"`
	HostID          string   `json:"hostId,omitempty"`
	ViaConfirmation bool     `json:"viaConfirmation"`
	Actor           string   `json:"actor,omitempty"`
}

type CleanupClaudeSessionsResponse struct {
	OK           bool `json:"ok"`
	DeletedCount int  `json:"deletedCount"`
}

type SendClaudeMessageRequest struct {
	Content        string `json:"content"`
	Model          string `json:"model,omitempty"`
	ThinkingEffort string `json:"thinkingEffort,omitempty"`
	ContextHint    string `json:"contextHint,omitempty"`
	Actor          string `json:"actor,omitempty"`
}

type ClaudeApprovalDecisionRequest struct {
	Decision string `json:"decision"` // "approve" | "reject"
	Actor    string `json:"actor,omitempty"`
}

type ClaudeApprovalDecisionResponse struct {
	OK       bool              `json:"ok"`
	Approval ClaudeApprovalDTO `json:"approval"`
}

// ============================================================================
// First-Run System Onboarding & Runtime Control-Plane Overrides
// ============================================================================

type OnboardingChecksDTO struct {
	Database     bool `json:"database"`
	MasterSSHKey bool `json:"masterSshKey"`
	ClaudeRunner bool `json:"claudeRunner"`
}

type OnboardingStatusResponse struct {
	Completed                   bool                `json:"completed"`
	CompletedAt                 *string             `json:"completedAt"`
	CurrentStep                 int                 `json:"currentStep"`
	ProbeServerURL              string              `json:"probeServerUrl"`
	EnvProbeServerURL           string              `json:"envProbeServerUrl"`
	ProbeServerURLIsPlaceholder bool                `json:"probeServerUrlIsPlaceholder"`
	AdminKeySource              string              `json:"adminKeySource"` // "db" | "env" | "none"
	AdminKeyUpdatedAt           *string             `json:"adminKeyUpdatedAt"`
	SkippedSteps                []string            `json:"skippedSteps"`
	HostCount                   int                 `json:"hostCount"`
	OnlineHostCount             int                 `json:"onlineHostCount"`
	MasterSSHPubkey             string              `json:"masterSshPubkey"`
	Checks                      OnboardingChecksDTO `json:"checks"`
	UpdatedAt                   string              `json:"updatedAt"`
}

type UpdateOnboardingConfigRequest struct {
	ProbeServerURL  *string   `json:"probeServerUrl,omitempty"`
	CurrentStep     *int      `json:"currentStep,omitempty"`
	SkippedSteps    *[]string `json:"skippedSteps,omitempty"`
	NewAdminKey     *string   `json:"newAdminKey,omitempty"`
	CurrentAdminKey *string   `json:"currentAdminKey,omitempty"`
}

type CompleteOnboardingRequest struct {
	ProbeServerURL *string   `json:"probeServerUrl,omitempty"`
	SkippedSteps   *[]string `json:"skippedSteps,omitempty"`
}

// ============================================================================
// Claude AI Capability Permission Matrix & Dynamic SSH Command/Directory Rules
// ============================================================================

type ClaudeToolPermissionItem struct {
	Name          string   `json:"name"`
	Label         string   `json:"label"`
	Description   string   `json:"description"`
	Category      string   `json:"category"`      // "read" | "write" | "debug"
	ExecutionMode string   `json:"executionMode"` // "api" | "ssh"
	DefaultMode   string   `json:"defaultMode"`   // "auto" | "confirm"
	EffectiveMode string   `json:"effectiveMode"` // "auto" | "confirm" | "deny"
	Overridden    bool     `json:"overridden"`
	AllowedModes  []string `json:"allowedModes"`
}

type ClaudeToolDomainGroup struct {
	ID          string                     `json:"id"`
	Label       string                     `json:"label"`
	Description string                     `json:"description"`
	Tools       []ClaudeToolPermissionItem `json:"tools"`
}

type ClaudeBuiltinCommandItem struct {
	Name        string `json:"name"`
	Group       string `json:"group"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Overridden  bool   `json:"overridden"`
}

type ClaudeCommandRuleDTO struct {
	ID        string `json:"id"`
	RuleType  string `json:"ruleType"` // "builtin_cmd_override" | "custom_allow_cmd" | "readonly_root" | "custom_deny"
	Pattern   string `json:"pattern"`
	Action    string `json:"action"` // "allow_auto" | "require_confirm" | "deny"
	Enabled   bool   `json:"enabled"`
	Note      string `json:"note"`
	CreatedAt string `json:"createdAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type ClaudeReadonlyRootItem struct {
	Path    string `json:"path"`
	Builtin bool   `json:"builtin"`
	Enabled bool   `json:"enabled"`
	ID      string `json:"id,omitempty"`
}

type ClaudeRedlinesDTO struct {
	SecretPaths       []string `json:"secretPaths"`
	DangerousCommands []string `json:"dangerousCommands"`
}

type ClaudePermissionsSummaryDTO struct {
	TotalTools       int `json:"totalTools"`
	AutoTools        int `json:"autoTools"`
	ConfirmTools     int `json:"confirmTools"`
	DeniedTools      int `json:"deniedTools"`
	CustomAllowCount int `json:"customAllowCount"`
	CustomRootCount  int `json:"customRootCount"`
	CustomDenyCount  int `json:"customDenyCount"`
}

type ClaudePermissionsOverviewDTO struct {
	Domains            []ClaudeToolDomainGroup    `json:"domains"`
	BuiltinCommands    []ClaudeBuiltinCommandItem `json:"builtinCommands"`
	CustomCommandRules []ClaudeCommandRuleDTO     `json:"customCommandRules"`
	ReadonlyRoots      []ClaudeReadonlyRootItem   `json:"readonlyRoots"`
	CustomDenyRules    []ClaudeCommandRuleDTO     `json:"customDenyRules"`
	Redlines           ClaudeRedlinesDTO          `json:"redlines"`
	Summary            ClaudePermissionsSummaryDTO `json:"summary"`
}

type ClaudeToolPolicyUpdateItem struct {
	ToolName string `json:"toolName"`
	Mode     string `json:"mode"` // "auto" | "confirm" | "deny"
}

type UpdateClaudeToolPoliciesRequest struct {
	Updates []ClaudeToolPolicyUpdateItem `json:"updates"`
}

type UpsertClaudeCommandRuleRequest struct {
	RuleType string `json:"ruleType"`
	Pattern  string `json:"pattern"`
	Action   string `json:"action,omitempty"`
	Enabled  *bool  `json:"enabled,omitempty"`
	Note     string `json:"note,omitempty"`
}

type PatchClaudeCommandRuleRequest struct {
	Enabled *bool   `json:"enabled,omitempty"`
	Action  *string `json:"action,omitempty"`
	Note    *string `json:"note,omitempty"`
}

type TestClaudeCommandRuleRequest struct {
	Command string `json:"command"`
	HostID  string `json:"hostId,omitempty"`
}

type ClaudeCommandRuleTestResult struct {
	Command       string `json:"command"`
	Decision      string `json:"decision"`      // "allow_auto" | "require_confirm" | "blocked"
	MatchedSource string `json:"matchedSource"` // "redline" | "custom_deny" | "builtin_allow" | "custom_allow" | "unmatched"
	MatchedRule   string `json:"matchedRule"`
	Reason        string `json:"reason"`
}

// ============================================================================
// Certificates Plugin — Multi-ACME Account DTOs (NEVER expose raw secrets)
// ============================================================================

const (
	ACMECAProviderLetsEncrypt        = "letsencrypt"
	ACMECAProviderLetsEncryptStaging = "letsencrypt_staging"
	ACMECAProviderZeroSSL            = "zerossl"
	ACMECAProviderGoogle             = "google"
	ACMECAProviderCustom             = "custom"
)

const (
	ACMEDirectoryLetsEncrypt        = "https://acme-v02.api.letsencrypt.org/directory"
	ACMEDirectoryLetsEncryptStaging = "https://acme-staging-v02.api.letsencrypt.org/directory"
	ACMEDirectoryZeroSSL            = "https://acme.zerossl.com/v2/DV90"
	ACMEDirectoryGoogle             = "https://dv.acme-v02.api.pki.goog/directory"
)

const (
	ACMEAccountStatusReady      = "ready"
	ACMEAccountStatusRegistered = "registered"
	ACMEAccountStatusError      = "error"
)

// ACMEAccountDTO is the secret-free API representation of a persisted ACME account.
// Security invariant: NEVER include raw private key PEM or raw EAB HMAC key fields.
type ACMEAccountDTO struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	CAProvider       string `json:"caProvider"`
	DirectoryURL     string `json:"directoryUrl"`
	Email            string `json:"email"`
	EABKID           string `json:"eabKid,omitempty"`
	HasEABHMACKey    bool   `json:"hasEabHmacKey"`
	EABHMACKeyMasked string `json:"eabHmacKeyMasked,omitempty"`
	HasAccountKey    bool   `json:"hasAccountKey"`
	AccountKeyMasked string `json:"accountKeyMasked"`
	AccountURI       string `json:"accountUri,omitempty"`
	IsDefault        bool   `json:"isDefault"`
	Status           string `json:"status"`
	LastError        string `json:"lastError,omitempty"`
	CertificateCount int    `json:"certificateCount"`
	CreatedAt        string `json:"createdAt"`
	UpdatedAt        string `json:"updatedAt"`
}

type ACMEAccountsPayload struct {
	Accounts []ACMEAccountDTO `json:"accounts"`
}

type UpsertACMEAccountRequest struct {
	Name         string `json:"name,omitempty"`
	CAProvider   string `json:"caProvider,omitempty"`
	DirectoryURL string `json:"directoryUrl,omitempty"`
	Email        string `json:"email"`
	EABKID       string `json:"eabKid,omitempty"`
	EABHMACKey   string `json:"eabHmacKey,omitempty"`
	ClearEAB     bool   `json:"clearEab,omitempty"`
	IsDefault    *bool  `json:"isDefault,omitempty"`
	Actor        string `json:"actor,omitempty"`
}

type DeleteACMEAccountRequest struct {
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type ACMEAccountMutationResponse struct {
	OK                       bool                       `json:"ok"`
	Account                  *ACMEAccountDTO            `json:"account,omitempty"`
	ReferencedByCertificates []DNSAccountCertificateRef `json:"referencedByCertificates,omitempty"`
	AuditLog                 *AuditLogEntry             `json:"auditLog,omitempty"`
	Message                  string                     `json:"message"`
}

// ============================================================================
// Certificates Plugin — Managed Certificates, DNS-01 / CNAME Delegation & Runs
// ============================================================================

const (
	CertKeyAlgoEC256   = "ec256"
	CertKeyAlgoRSA2048 = "rsa2048"
	CertKeyAlgoRSA4096 = "rsa4096"
)

const (
	CertValidationModeDirect          = "direct"
	CertValidationModeCNAMEDelegation = "cname_delegation"
)

const (
	ManagedCertStatusPending  = "pending"
	ManagedCertStatusIssuing  = "issuing"
	ManagedCertStatusIssued   = "issued"
	ManagedCertStatusRenewDue = "renew_due"
	ManagedCertStatusFailed   = "failed"
)

const (
	CertRunActionIssue         = "issue"
	CertRunActionRenew         = "renew"
	CertRunActionDeploy        = "deploy"
	CertRunActionCatchupDeploy = "catchup_deploy"
)

const (
	CertRunStatusRunning = "running"
	CertRunStatusSuccess = "success"
	CertRunStatusFailed  = "failed"
	CertRunStatusBlocked = "blocked"
)

// CertificateDomainValidationRule specifies per-domain DNS-01 validation settings
// (either direct DNS account write or explicit CNAME delegation to a controlled target).
type CertificateDomainValidationRule struct {
	Domain               string `json:"domain"`
	Mode                 string `json:"mode"` // "direct" | "cname_delegation"
	DNSAccountID         string `json:"dnsAccountId,omitempty"`
	DNSAccountName       string `json:"dnsAccountName,omitempty"`
	DNSProvider          string `json:"dnsProvider,omitempty"`
	DelegationTargetFQDN string `json:"delegationTargetFqdn,omitempty"`
	ChallengeRecordName  string `json:"challengeRecordName,omitempty"`
}

// CertificateTargetSummaryDTO summarizes attached deployment targets for a managed
// certificate (zeroed when running in managed-only mode without deploy targets).
type CertificateTargetSummaryDTO struct {
	Total          int `json:"total"`
	Enabled        int `json:"enabled"`
	Synced         int `json:"synced"`
	PendingCatchup int `json:"pendingCatchup"`
	Failed         int `json:"failed"`
}

// ManagedCertificateDTO is the secret-free API representation of a managed certificate.
// Security invariant: NEVER include raw fullchain_pem or privkey_pem fields here.
type ManagedCertificateDTO struct {
	ID                    string                            `json:"id"`
	Name                  string                            `json:"name"`
	ACMEAccountID         string                            `json:"acmeAccountId"`
	ACMEAccountName       string                            `json:"acmeAccountName,omitempty"`
	ACMECAProvider        string                            `json:"acmeCaProvider,omitempty"`
	Domains               []string                          `json:"domains"`
	RegisteredDomainID    string                            `json:"registeredDomainId,omitempty"`
	HostnameEndpointID    string                            `json:"hostnameEndpointId,omitempty"`
	KeyAlgorithm          string                            `json:"keyAlgorithm"`
	ValidationMode        string                            `json:"validationMode"`
	DefaultDNSAccountID   string                            `json:"defaultDnsAccountId,omitempty"`
	DefaultDNSAccountName string                            `json:"defaultDnsAccountName,omitempty"`
	DefaultDNSProvider    string                            `json:"defaultDnsProvider,omitempty"`
	DelegationTargetFQDN  string                            `json:"delegationTargetFqdn,omitempty"`
	ValidationRules       []CertificateDomainValidationRule `json:"validationRules"`
	AutoRenew             bool                              `json:"autoRenew"`
	RenewBeforeDays       int                               `json:"renewBeforeDays"`
	Status                string                            `json:"status"`
	HasCertificate        bool                              `json:"hasCertificate"`
	CertSerial            string                            `json:"certSerial,omitempty"`
	CertFingerprint       string                            `json:"certFingerprint,omitempty"`
	CertIssuer            string                            `json:"certIssuer,omitempty"`
	CertNotBefore         string                            `json:"certNotBefore,omitempty"`
	CertNotAfter          string                            `json:"certNotAfter,omitempty"`
	DaysLeft              *int                              `json:"daysLeft"`
	CertSANs              []string                          `json:"certSans"`
	LastIssuedAt          string                            `json:"lastIssuedAt,omitempty"`
	LastError             string                            `json:"lastError,omitempty"`
	ConsecutiveFailures   int                               `json:"consecutiveFailures"`
	NextRetryAt           string                            `json:"nextRetryAt,omitempty"`
	TargetSummary         CertificateTargetSummaryDTO       `json:"targetSummary"`
	CreatedAt             string                            `json:"createdAt"`
	UpdatedAt             string                            `json:"updatedAt"`
}

// ManagedCertificatesSummaryDTO aggregates high-level alert & lifecycle counters
// for global navigation badges and dashboard banners.
type ManagedCertificatesSummaryDTO struct {
	Total          int `json:"total"`
	Issued         int `json:"issued"`
	Pending        int `json:"pending"`
	ExpiringSoon   int `json:"expiringSoon"`
	Failed         int `json:"failed"`
	IssueFailed    int `json:"issueFailed"`
	PendingCatchup int `json:"pendingCatchup"`
	DeployFailed   int `json:"deployFailed"`
	AttentionCount int `json:"attentionCount"`
}

type ManagedCertificatesPayload struct {
	Certificates []ManagedCertificateDTO       `json:"certificates"`
	Summary      ManagedCertificatesSummaryDTO `json:"summary"`
}

type CertificateRunDTO struct {
	ID              string `json:"id"`
	CertificateID   string `json:"certificateId"`
	TargetID        string `json:"targetId,omitempty"`
	TargetName      string `json:"targetName,omitempty"`
	Action          string `json:"action"`        // "issue" | "renew" | "deploy" | "catchup_deploy"
	TriggerSource   string `json:"triggerSource"` // "manual" | "system:cert-renewer"
	Actor           string `json:"actor"`
	Status          string `json:"status"` // "running" | "success" | "failed" | "blocked"
	Summary         string `json:"summary"`
	Output          string `json:"output,omitempty"`
	ErrorMessage    string `json:"errorMessage,omitempty"`
	CertFingerprint string `json:"certFingerprint,omitempty"`
	StartedAt       string `json:"startedAt"`
	FinishedAt      string `json:"finishedAt,omitempty"`
}

type ManagedCertificateDetailPayload struct {
	Certificate ManagedCertificateDTO        `json:"certificate"`
	Targets     []CertificateDeployTargetDTO `json:"targets"`
	Runs        []CertificateRunDTO          `json:"runs"`
}

type CertificateRunsPayload struct {
	CertificateID string              `json:"certificateId"`
	Runs          []CertificateRunDTO `json:"runs"`
}

type UpsertManagedCertificateRequest struct {
	Name                 string                            `json:"name,omitempty"`
	ACMEAccountID        string                            `json:"acmeAccountId"`
	Domains              []string                          `json:"domains"`
	RegisteredDomainID   string                            `json:"registeredDomainId,omitempty"`
	HostnameEndpointID   string                            `json:"hostnameEndpointId,omitempty"`
	KeyAlgorithm         string                            `json:"keyAlgorithm,omitempty"`
	ValidationMode       string                            `json:"validationMode,omitempty"`
	DefaultDNSAccountID  string                            `json:"defaultDnsAccountId,omitempty"`
	DelegationTargetFQDN string                            `json:"delegationTargetFqdn,omitempty"`
	ValidationRules      []CertificateDomainValidationRule `json:"validationRules,omitempty"`
	AutoRenew            *bool                             `json:"autoRenew,omitempty"`
	RenewBeforeDays      *int                              `json:"renewBeforeDays,omitempty"`
	Actor                string                            `json:"actor,omitempty"`
}

type DeleteManagedCertificateRequest struct {
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type IssueManagedCertificateRequest struct {
	ForceReissue    bool   `json:"forceReissue,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation,omitempty"`
	Actor           string `json:"actor,omitempty"`
}

type ManagedCertificateMutationResponse struct {
	OK          bool                   `json:"ok"`
	Certificate *ManagedCertificateDTO `json:"certificate,omitempty"`
	Run         *CertificateRunDTO     `json:"run,omitempty"`
	AuditLog    *AuditLogEntry         `json:"auditLog,omitempty"`
	Message     string                 `json:"message"`
}

type VerifyCNAMEDelegationItemInput struct {
	Domain               string `json:"domain"`
	DelegationTargetFQDN string `json:"delegationTargetFqdn"`
}

type VerifyCNAMEDelegationRequest struct {
	Domain               string                           `json:"domain,omitempty"`
	Domains              []string                         `json:"domains,omitempty"`
	DelegationTargetFQDN string                           `json:"delegationTargetFqdn,omitempty"`
	Items                []VerifyCNAMEDelegationItemInput `json:"items,omitempty"`
}

type VerifyCNAMEDelegationResultItem struct {
	Domain         string `json:"domain"`
	ChallengeFQDN  string `json:"challengeFqdn"`
	ExpectedTarget string `json:"expectedTarget"`
	ObservedCNAME  string `json:"observedCname,omitempty"`
	Matched        bool   `json:"matched"`
	Guidance       string `json:"guidance"`
	Message        string `json:"message"`
}

type VerifyCNAMEDelegationResponse struct {
	OK      bool                              `json:"ok"`
	Results []VerifyCNAMEDelegationResultItem `json:"results"`
	Message string                            `json:"message"`
}

type DownloadCertificateRequest struct {
	Part            string `json:"part,omitempty"` // "fullchain" | "privkey" | "bundle"
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation,omitempty"`
}

// ============================================================================
// Certificates Plugin — Declarative Deployment Targets & Execution DTOs
// ============================================================================

const (
	CertDeployTargetTypeManagedHostFile = "managed_host_file"
	CertDeployTargetTypeOnePanelSite    = "one_panel_site"
	CertDeployTargetTypeBtPanelSite     = "bt_panel_site"
)

const (
	CertDeployTargetStatusIdle                = "idle"
	CertDeployTargetStatusSynced              = "synced"
	CertDeployTargetStatusPendingRetry        = "pending_retry"
	CertDeployTargetStatusBlockedDisconnected = "blocked_disconnected"
	CertDeployTargetStatusFailed              = "failed"
)

const (
	CertHostReloadNone              = "none"
	CertHostReloadNginx             = "nginx_reload"
	CertHostReloadSystemdReload     = "systemd_reload"
	CertHostReloadSystemdRestart    = "systemd_restart"
	CertHostReloadDockerRestart     = "docker_restart"
	CertHostReloadDockerNginxReload = "docker_nginx_reload"
	CertHostReloadCustomShell       = "custom_shell"
)

const (
	BtSiteTypeClassic = "classic"
	BtSiteTypeDocker  = "docker"
)

// ManagedHostFileTargetConfig defines the structured configuration for a
// managed_host_file certificate deployment target.
type ManagedHostFileTargetConfig struct {
	CertPath            string `json:"certPath"`
	KeyPath             string `json:"keyPath"`
	ReloadAction        string `json:"reloadAction"` // "none" | "nginx_reload" | "systemd_reload" | "systemd_restart" | "docker_restart" | "docker_nginx_reload" | "custom_shell"
	SystemdUnit         string `json:"systemdUnit,omitempty"`
	DockerContainer     string `json:"dockerContainer,omitempty"`
	CustomShellCommand  string `json:"customShellCommand,omitempty"`
	RollbackOnFailure   *bool  `json:"rollbackOnFailure,omitempty"`
	SourceNginxSiteName string `json:"sourceNginxSiteName,omitempty"`
}

// BtPanelSiteTargetConfig defines the structured configuration for a
// bt_panel_site certificate deployment target (classic Baota sites & 13.x Docker sites).
type BtPanelSiteTargetConfig struct {
	SiteName    string `json:"siteName"`
	SiteType    string `json:"siteType"`              // "classic" | "docker"
	SiteID      int    `json:"siteId,omitempty"`      // optional numeric site ID from Baota ListSites
	ProjectType string `json:"projectType,omitempty"` // display label e.g. "PHP", "Proxy", "Docker反代"
}

// CertificateBtPanelSiteOption describes a single Baota website on a managed host
// selectable as a certificate deployment target.
type CertificateBtPanelSiteOption struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	SiteType    string `json:"siteType"`    // "classic" | "docker"
	ProjectType string `json:"projectType"` // e.g. "PHP", "Proxy", "Docker", "Docker反代"
	Status      string `json:"status"`      // "1" | "0"
	Path        string `json:"path,omitempty"`
	PS          string `json:"ps,omitempty"`
}

// CertificateHostBtPanelSitesPayload returns a host's Baota website list for
// binding a bt_panel_site certificate deployment target.
// Security invariant: NEVER includes raw or encrypted Baota API keys.
type CertificateHostBtPanelSitesPayload struct {
	HostID        string                         `json:"hostId"`
	PluginEnabled bool                           `json:"pluginEnabled"`
	Bound         bool                           `json:"bound"`
	PanelURL      string                         `json:"panelUrl,omitempty"`
	BtVersion     string                         `json:"btVersion,omitempty"`
	Sites         []CertificateBtPanelSiteOption `json:"sites"`
}

// CertificateDeployTargetDTO is the API representation of a persisted
// certificate deployment target. Config holds the target-type-specific JSON
// object so future adapters (1Panel, Baota) can extend cleanly without schema churn.
type CertificateDeployTargetDTO struct {
	ID                      string          `json:"id"`
	ManagedCertificateID    string          `json:"managedCertificateId"`
	Name                    string          `json:"name"`
	Enabled                 bool            `json:"enabled"`
	TargetType              string          `json:"targetType"`
	HostID                  string          `json:"hostId"`
	HostName                string          `json:"hostName,omitempty"`
	HostProbeStatus         string          `json:"hostProbeStatus,omitempty"`
	Config                  json.RawMessage `json:"config"`
	LastDeployedFingerprint string          `json:"lastDeployedFingerprint,omitempty"`
	NeedsSync               bool            `json:"needsSync"`
	Status                  string          `json:"status"`
	LastDeployedAt          string          `json:"lastDeployedAt,omitempty"`
	LastError               string          `json:"lastError,omitempty"`
	CreatedAt               string          `json:"createdAt"`
	UpdatedAt               string          `json:"updatedAt"`
}

type CertificateDeployTargetsPayload struct {
	CertificateID string                       `json:"certificateId"`
	Targets       []CertificateDeployTargetDTO `json:"targets"`
}

type UpsertCertificateDeployTargetRequest struct {
	Name            string          `json:"name,omitempty"`
	Enabled         *bool           `json:"enabled,omitempty"`
	TargetType      string          `json:"targetType"`
	HostID          string          `json:"hostId"`
	Config          json.RawMessage `json:"config"`
	ViaConfirmation bool            `json:"viaConfirmation,omitempty"`
	Actor           string          `json:"actor,omitempty"`
}

type DeleteCertificateDeployTargetRequest struct {
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type CertificateDeployTargetMutationResponse struct {
	OK          bool                        `json:"ok"`
	Target      *CertificateDeployTargetDTO `json:"target,omitempty"`
	Certificate *ManagedCertificateDTO      `json:"certificate,omitempty"`
	AuditLog    *AuditLogEntry              `json:"auditLog,omitempty"`
	Message     string                      `json:"message"`
}

type DeployCertificateRequest struct {
	Actor           string `json:"actor,omitempty"`
	ViaConfirmation bool   `json:"viaConfirmation"`
}

type CertificateDeployItemResult struct {
	TargetID   string                      `json:"targetId"`
	TargetName string                      `json:"targetName"`
	HostID     string                      `json:"hostId"`
	HostName   string                      `json:"hostName,omitempty"`
	OK         bool                        `json:"ok"`
	Error      string                      `json:"error,omitempty"`
	PluginID   string                      `json:"pluginId,omitempty"`
	Blocked    bool                        `json:"blocked,omitempty"`
	RolledBack bool                        `json:"rolledBack,omitempty"`
	HTTPStatus int                         `json:"httpStatus"`
	Status     string                      `json:"status"`
	Message    string                      `json:"message"`
	Target     *CertificateDeployTargetDTO `json:"target,omitempty"`
	Run        *CertificateRunDTO          `json:"run,omitempty"`
	AuditLog   *AuditLogEntry              `json:"auditLog,omitempty"`
}

type DeployCertificateResponse struct {
	OK             bool                          `json:"ok"`
	Error          string                        `json:"error,omitempty"`
	PluginID       string                        `json:"pluginId,omitempty"`
	Certificate    *ManagedCertificateDTO        `json:"certificate,omitempty"`
	Target         *CertificateDeployTargetDTO   `json:"target,omitempty"`
	Run            *CertificateRunDTO            `json:"run,omitempty"`
	AuditLog       *AuditLogEntry                `json:"auditLog,omitempty"`
	TotalTargets   int                           `json:"totalTargets"`
	SucceededCount int                           `json:"succeededCount"`
	BlockedCount   int                           `json:"blockedCount"`
	FailedCount    int                           `json:"failedCount"`
	Results        []CertificateDeployItemResult `json:"results"`
	Message        string                        `json:"message"`
}

const (
	CertOnePanelDeployModeSSLID     = "ssl_id"
	CertOnePanelDeployModeWebsiteID = "website_id"
)

// OnePanelSiteTargetConfig defines the structured configuration for a
// one_panel_site certificate deployment target.
type OnePanelSiteTargetConfig struct {
	DeployMode       string `json:"deployMode"` // "ssl_id" | "website_id"
	SSLID            uint64 `json:"sslId,omitempty"`
	SSLPrimaryDomain string `json:"sslPrimaryDomain,omitempty"`
	WebsiteID        uint64 `json:"websiteId,omitempty"`
	WebsiteName      string `json:"websiteName,omitempty"`
	Description      string `json:"description,omitempty"`
}

// OnePanelSSLCertMetadata is a strictly secret-free summary of a 1Panel website
// SSL certificate returned for target binding. NEVER include privateKey or pem.
type OnePanelSSLCertMetadata struct {
	ID            uint64   `json:"id"`
	PrimaryDomain string   `json:"primaryDomain"`
	Domains       []string `json:"domains"`
	Provider      string   `json:"provider,omitempty"`
	Issuer        string   `json:"issuer,omitempty"`
	Organization  string   `json:"organization,omitempty"`
	Status        string   `json:"status,omitempty"`
	StartDate     string   `json:"startDate,omitempty"`
	ExpireDate    string   `json:"expireDate,omitempty"`
	Description   string   `json:"description,omitempty"`
	AutoRenew     bool     `json:"autoRenew"`
}

// OnePanelWebsiteOption is a safe summary of a 1Panel website for certificate binding.
type OnePanelWebsiteOption struct {
	ID            uint64 `json:"id"`
	PrimaryDomain string `json:"primaryDomain"`
	Alias         string `json:"alias"`
	Type          string `json:"type"`
	Status        string `json:"status"`
	Protocol      string `json:"protocol"`
}

// CertificateOnePanelHostOptionsResponse lists a host's 1Panel websites and safe
// SSL certificate metadata for binding a one_panel_site deploy target.
type CertificateOnePanelHostOptionsResponse struct {
	HostID               string                    `json:"hostId"`
	HostName             string                    `json:"hostName"`
	PluginEnabled        bool                      `json:"pluginEnabled"`
	Configured           bool                      `json:"configured"`
	APIVersion           string                    `json:"apiVersion,omitempty"`
	OpenRestyNotDetected bool                      `json:"openRestyNotDetected,omitempty"`
	Websites             []OnePanelWebsiteOption   `json:"websites"`
	Certificates         []OnePanelSSLCertMetadata `json:"certificates"`
	Message              string                    `json:"message,omitempty"`
}
