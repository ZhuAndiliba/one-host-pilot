package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"one-host-pilot/backend/internal/claudeapi"
	"one-host-pilot/backend/internal/protocol"
)

var (
	// ErrNotFound indicates the requested host, plugin, or credential does not exist.
	ErrNotFound = errors.New("not found")
	// ErrUnauthorized indicates invalid, mismatched, or revoked probe credentials.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrResourceInUse indicates a resource cannot be deleted because active dependents reference it.
	ErrResourceInUse = errors.New("resource in use")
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
	PreviousProbeStatus protocol.ProbeStatus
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
	DNSStatus      string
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

// MetricStorageStats reports current database and metric snapshot table footprint.
type MetricStorageStats struct {
	DatabaseSizeBytes    int64
	MetricTableSizeBytes int64
	MetricSnapshotRows   int64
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

// SyncedDomainUpsert carries authoritative zone/domain metadata fetched from
// Cloudflare or Aliyun to upsert into registered_domains.
type SyncedDomainUpsert struct {
	Domain              string
	Provider            string
	ProviderZoneID      string
	ProviderAccountID   string
	ProviderAccountName string
	ClearProvider       string // If non-empty and Provider == "", clears stored provider/zone_id ONLY when stored provider == ClearProvider (and account matches ClearAccountID if set).
	ClearAccountID      string
	Registrar           string
	AutoRenew           *bool
	RegisteredAt        *time.Time
	ExpiresAt           *time.Time
	Nameservers         []string
	DNSSEC              *bool
	Status              string
	SyncError           string
	SyncedAt            time.Time
}

// DNSProviderAccountRecord represents a named DNS provider account
// (Cloudflare, Aliyun, Tencent Cloud API 3.0, or legacy DNSPod) stored in
// dns_provider_accounts.
// Security invariant: NEVER serialize DNSProviderAccountRecord directly to HTTP;
// always convert via ToDTO() so only SecretsMasked is returned.
type DNSProviderAccountRecord struct {
	ID              string
	Provider        string
	Name            string
	Note            string
	Enabled         bool
	SecretsEnc      map[string]string
	SecretsMasked   map[string]string
	LastTestedAt    *time.Time
	LastTestOK      *bool
	LastTestMessage string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// ToDTO converts a persisted provider account into a secret-free API DTO.
func (r *DNSProviderAccountRecord) ToDTO(domainCount, certificateCount int) protocol.DNSProviderAccountDTO {
	masked := make(map[string]string)
	if r == nil {
		return protocol.DNSProviderAccountDTO{SecretsMasked: masked}
	}
	for k, v := range r.SecretsMasked {
		masked[k] = v
	}
	var lastTestOK *bool
	if r.LastTestOK != nil {
		v := *r.LastTestOK
		lastTestOK = &v
	}
	return protocol.DNSProviderAccountDTO{
		ID:               r.ID,
		Provider:         r.Provider,
		Name:             r.Name,
		Note:             r.Note,
		Enabled:          r.Enabled,
		SecretsMasked:    masked,
		LastTestedAt:     formatTimestamp(r.LastTestedAt),
		LastTestOK:       lastTestOK,
		LastTestMessage:  r.LastTestMessage,
		DomainCount:      domainCount,
		CertificateCount: certificateCount,
		CreatedAt:        r.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:        r.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// DNSAccountRefBinding represents one reference from a managed certificate (or its
// per-domain validation / CNAME delegation rule) to a shared DNS provider account.
type DNSAccountRefBinding struct {
	AccountID string
	Usage     string // "default" | "direct" | "cname_delegation"
}

// ACMEAccountRecord represents a persisted ACME account in acme_accounts.
// Security invariant: NEVER serialize ACMEAccountRecord directly to HTTP;
// always convert via ToDTO() so AccountKeyEnc and EABHMACKeyEnc stay server-side.
type ACMEAccountRecord struct {
	ID               string
	Name             string
	CAProvider       string
	DirectoryURL     string
	Email            string
	EABKID           string
	EABHMACKeyEnc    string
	EABHMACKeyMasked string
	AccountKeyEnc    string
	AccountKeyMasked string
	AccountURI       string
	IsDefault        bool
	Status           string
	LastError        string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// ToDTO converts a persisted ACME account into a secret-free API DTO.
func (r *ACMEAccountRecord) ToDTO(certificateCount int) protocol.ACMEAccountDTO {
	if r == nil {
		return protocol.ACMEAccountDTO{}
	}
	status := strings.TrimSpace(r.Status)
	if status == "" {
		status = protocol.ACMEAccountStatusReady
	}
	return protocol.ACMEAccountDTO{
		ID:               r.ID,
		Name:             r.Name,
		CAProvider:       r.CAProvider,
		DirectoryURL:     r.DirectoryURL,
		Email:            r.Email,
		EABKID:           r.EABKID,
		HasEABHMACKey:    strings.TrimSpace(r.EABHMACKeyEnc) != "",
		EABHMACKeyMasked: r.EABHMACKeyMasked,
		HasAccountKey:    strings.TrimSpace(r.AccountKeyEnc) != "",
		AccountKeyMasked: r.AccountKeyMasked,
		AccountURI:       r.AccountURI,
		IsDefault:        r.IsDefault,
		Status:           status,
		LastError:        r.LastError,
		CertificateCount: certificateCount,
		CreatedAt:        r.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:        r.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// ManagedCertificateRecord represents a persisted declarative managed certificate
// in managed_certificates.
// Security invariant: NEVER serialize ManagedCertificateRecord directly to HTTP;
// always convert via ToDTO() so FullchainPEMEnc and PrivkeyPEMEnc stay server-side.
type ManagedCertificateRecord struct {
	ID                   string
	Name                 string
	ACMEAccountID        string
	Domains              []string
	RegisteredDomainID   string
	HostnameEndpointID   string
	KeyAlgorithm         string
	ValidationMode       string
	DefaultDNSAccountID  string
	DelegationTargetFQDN string
	ValidationRules      []protocol.CertificateDomainValidationRule
	AutoRenew            bool
	RenewBeforeDays      int
	Status               string
	CertSerial           string
	CertFingerprint      string
	CertIssuer           string
	CertNotBefore        *time.Time
	CertNotAfter         *time.Time
	CertSANs             []string
	FullchainPEMEnc      string
	PrivkeyPEMEnc        string
	LastIssuedAt         *time.Time
	LastError            string
	ConsecutiveFailures  int
	NextRetryAt          *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// CertificateRunRecord represents a single issuance, renewal, or deployment run
// persisted in certificate_runs.
type CertificateRunRecord struct {
	ID              string
	CertificateID   string
	TargetID        string
	TargetName      string
	Action          string
	TriggerSource   string
	Actor           string
	Status          string
	Summary         string
	Output          string
	ErrorMessage    string
	CertFingerprint string
	StartedAt       time.Time
	FinishedAt      *time.Time
}

// CertificateDeployTargetRecord represents a persisted declarative deployment
// target in certificate_deploy_targets.
type CertificateDeployTargetRecord struct {
	ID                      string
	ManagedCertificateID    string
	Name                    string
	Enabled                 bool
	TargetType              string
	HostID                  string
	ConfigJSON              json.RawMessage
	LastDeployedFingerprint string
	Status                  string
	LastDeployedAt          *time.Time
	LastError               string
	CreatedAt               time.Time
	UpdatedAt               time.Time
}

// ToDTO converts a persisted execution run into a secret-free API DTO.
func (r *CertificateRunRecord) ToDTO() protocol.CertificateRunDTO {
	if r == nil {
		return protocol.CertificateRunDTO{}
	}
	return protocol.CertificateRunDTO{
		ID:              r.ID,
		CertificateID:   r.CertificateID,
		TargetID:        r.TargetID,
		TargetName:      r.TargetName,
		Action:          r.Action,
		TriggerSource:   r.TriggerSource,
		Actor:           r.Actor,
		Status:          r.Status,
		Summary:         r.Summary,
		Output:          r.Output,
		ErrorMessage:    r.ErrorMessage,
		CertFingerprint: r.CertFingerprint,
		StartedAt:       r.StartedAt.UTC().Format(time.RFC3339),
		FinishedAt:      formatTimestamp(r.FinishedAt),
	}
}

// EndpointProbeObservation holds a single-point DNS/TLS/HTTP probe measurement
// to persist in endpoint_observations.
type EndpointProbeObservation struct {
	EndpointID     string
	ObservedValue  *string
	DNSMatch       bool
	DNSStatus      string
	ObservedFrom   string
	ObservedAt     time.Time
	TLSStatus      string
	TLSIssuer      string
	TLSExpiresAt   *time.Time
	TLSDaysLeft    *int
	HTTPStatus     *int
	HTTPLatencyMs  *int
	EndpointHealth string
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

// PluginSettingsScopeGlobal is the default scope_host_id for global plugin settings.
const PluginSettingsScopeGlobal = "global"

func normalizePluginSettingsScope(scopeHostID string) string {
	s := strings.TrimSpace(scopeHostID)
	if s == "" {
		return PluginSettingsScopeGlobal
	}
	return s
}

// PluginSettingsRecord holds generic AES-256-GCM encrypted plugin settings plus
// legacy non-sensitive config and encrypted/masked secret maps for a plugin
// (scoped to either "global" or a specific host ID).
// Security invariant: NEVER serialize PluginSettingsRecord directly to HTTP;
// always convert via ToDTO()/ToScopedDTO() so ciphertext & raw secrets stay server-side.
type PluginSettingsRecord struct {
	PluginID        string
	ScopeHostID     string
	EncryptedConfig string
	Config          map[string]string
	SecretsEnc      map[string]string
	SecretsMasked   map[string]string
	UpdatedBy       string
	UpdatedAt       *time.Time
}

// ToDTO converts PluginSettingsRecord into a secret-free PluginSettingsDTO
// (preserving backward compatibility for global legacy callers).
func (r *PluginSettingsRecord) ToDTO(pluginID string) protocol.PluginSettingsDTO {
	scope := PluginSettingsScopeGlobal
	if r != nil && strings.TrimSpace(r.ScopeHostID) != "" {
		scope = normalizePluginSettingsScope(r.ScopeHostID)
	}
	return r.ToScopedDTO(pluginID, scope, nil)
}

// ToScopedDTO converts PluginSettingsRecord and optional decrypted generic
// settings JSON into a secret-free PluginSettingsDTO.
func (r *PluginSettingsRecord) ToScopedDTO(pluginID, scopeHostID string, decryptedSettings map[string]any) protocol.PluginSettingsDTO {
	scope := normalizePluginSettingsScope(scopeHostID)
	settings := make(map[string]any, len(decryptedSettings))
	for k, v := range decryptedSettings {
		settings[k] = v
	}
	cfg := make(map[string]string)
	masked := make(map[string]string)
	if r != nil {
		if r.PluginID != "" {
			pluginID = r.PluginID
		}
		if strings.TrimSpace(r.ScopeHostID) != "" {
			scope = normalizePluginSettingsScope(r.ScopeHostID)
		}
		for k, v := range r.Config {
			cfg[k] = v
		}
		for k, v := range r.SecretsMasked {
			masked[k] = v
		}
		configured := strings.TrimSpace(r.EncryptedConfig) != "" ||
			len(r.Config) > 0 ||
			len(r.SecretsEnc) > 0 ||
			len(r.SecretsMasked) > 0
		return protocol.PluginSettingsDTO{
			PluginID:      pluginID,
			ScopeHostID:   scope,
			Configured:    configured,
			Settings:      settings,
			Config:        cfg,
			SecretsMasked: masked,
			UpdatedBy:     r.UpdatedBy,
			UpdatedAt:     formatTimestamp(r.UpdatedAt),
		}
	}
	return protocol.PluginSettingsDTO{
		PluginID:      pluginID,
		ScopeHostID:   scope,
		Configured:    false,
		Settings:      settings,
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
	PruneMetricSnapshots(ctx context.Context, cutoff time.Time, batchSize int) (int64, error)
	GetMetricStorageStats(ctx context.Context) (MetricStorageStats, error)
	GetMetricRetentionDaysOverride(ctx context.Context) (*int, error)
	SetMetricRetentionDaysOverride(ctx context.Context, days int, now time.Time) error

	// Host Reads
	ListHosts(ctx context.Context, now time.Time) ([]protocol.ServerNode, error)
	GetHost(ctx context.Context, hostID string, now time.Time) (*protocol.ServerNode, error)
	GetHostDetail(ctx context.Context, hostID string, now time.Time, historyLimit int) (*protocol.HostDetailBundle, error)

	// Plugins & Generic Encrypted Scoped Plugin Settings (disabling NEVER deletes data)
	ListPlugins(ctx context.Context) ([]protocol.PluginConfig, error)
	EnsurePluginConfig(ctx context.Context, manifest PluginManifest, now time.Time) error
	PluginExists(ctx context.Context, pluginID string) (bool, error)
	IsPluginEnabled(ctx context.Context, pluginID string) (bool, error)
	SetPluginEnabled(ctx context.Context, pluginID string, enabled bool, actor string, now time.Time) (*protocol.PluginConfig, error)
	GetPluginSetting(ctx context.Context, pluginID, scopeHostID string) (*PluginSettingsRecord, error)
	UpsertPluginSetting(ctx context.Context, rec PluginSettingsRecord, now time.Time) (*PluginSettingsRecord, error)
	DeletePluginSetting(ctx context.Context, pluginID, scopeHostID string) error
	// 以下两项与审计记录同事务提交，审计写入失败时设置保持不变。
	UpsertPluginSettingAudited(ctx context.Context, rec PluginSettingsRecord, now time.Time, audit AuditLogInput) (*PluginSettingsRecord, error)
	DeletePluginSettingAudited(ctx context.Context, pluginID, scopeHostID string, audit AuditLogInput) error
	ListPluginSettings(ctx context.Context, pluginID string) ([]PluginSettingsRecord, error)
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

	// Services, Domains, Multi-Account DNS Providers & Real-Host Asset Discovery
	ListServices(ctx context.Context) (protocol.ServicesPayload, error)
	ListDomains(ctx context.Context, now time.Time) (protocol.DomainsPayload, error)
	ListDNSProviderAccounts(ctx context.Context) ([]DNSProviderAccountRecord, map[string]int, error)
	GetDNSProviderAccount(ctx context.Context, id string) (*DNSProviderAccountRecord, error)
	UpsertDNSProviderAccount(ctx context.Context, rec DNSProviderAccountRecord, now time.Time) (*DNSProviderAccountRecord, error)
	UpdateDNSProviderAccountTestResult(ctx context.Context, id string, testedAt time.Time, ok bool, message string) error
	DeleteDNSProviderAccount(ctx context.Context, id string, now time.Time) error
	BackfillLegacyDomainAccount(ctx context.Context, provider, accountID, accountName string, now time.Time) error
	ListDNSAccountCertificateRefs(ctx context.Context, accountID string) ([]protocol.DNSAccountCertificateRef, error)
	CountDNSAccountCertificateRefs(ctx context.Context) (map[string]int, error)
	ReplaceCertificateDNSAccountRefs(ctx context.Context, certificateID, certificateName string, refs []DNSAccountRefBinding, now time.Time) error

	// ACME Accounts (certificates plugin)
	ListACMEAccounts(ctx context.Context) ([]ACMEAccountRecord, error)
	GetACMEAccount(ctx context.Context, id string) (*ACMEAccountRecord, error)
	UpsertACMEAccount(ctx context.Context, rec ACMEAccountRecord, now time.Time) (*ACMEAccountRecord, error)
	UpdateACMEAccountRegistration(ctx context.Context, id, accountURI, status, lastError string, now time.Time) error
	DeleteACMEAccount(ctx context.Context, id string) error
	CountACMEAccountCertificates(ctx context.Context) (map[string]int, error)
	ListACMEAccountCertificateRefs(ctx context.Context, acmeAccountID string) ([]protocol.DNSAccountCertificateRef, error)

	// Managed Certificates, Deployment Targets & Execution Runs (certificates plugin)
	ListManagedCertificates(ctx context.Context) ([]ManagedCertificateRecord, error)
	GetManagedCertificate(ctx context.Context, id string) (*ManagedCertificateRecord, error)
	UpsertManagedCertificate(ctx context.Context, rec ManagedCertificateRecord, dnsRefs []DNSAccountRefBinding, now time.Time) (*ManagedCertificateRecord, error)
	UpdateManagedCertificateIssuanceState(ctx context.Context, rec ManagedCertificateRecord, now time.Time) (*ManagedCertificateRecord, error)
	DeleteManagedCertificate(ctx context.Context, id string) error
	ListCertificateDeployTargets(ctx context.Context, certificateID string) ([]CertificateDeployTargetRecord, error)
	ListAllCertificateDeployTargets(ctx context.Context) ([]CertificateDeployTargetRecord, error)
	ListCertificateDeployTargetsByHost(ctx context.Context, hostID string) ([]CertificateDeployTargetRecord, error)
	GetCertificateDeployTarget(ctx context.Context, certificateID, targetID string) (*CertificateDeployTargetRecord, error)
	UpsertCertificateDeployTarget(ctx context.Context, rec CertificateDeployTargetRecord, now time.Time) (*CertificateDeployTargetRecord, error)
	UpdateCertificateDeployTargetState(ctx context.Context, targetID, status, lastDeployedFingerprint, lastError string, lastDeployedAt *time.Time, now time.Time) (*CertificateDeployTargetRecord, error)
	DeleteCertificateDeployTarget(ctx context.Context, certificateID, targetID string) error
	CreateCertificateRun(ctx context.Context, run CertificateRunRecord) (*CertificateRunRecord, error)
	UpdateCertificateRun(ctx context.Context, run CertificateRunRecord) (*CertificateRunRecord, error)
	ListCertificateRuns(ctx context.Context, certificateID string, limit int) ([]CertificateRunRecord, error)
	GetRegisteredDomain(ctx context.Context, domainID string, now time.Time) (*protocol.RegisteredDomain, error)
	UpsertSyncedDomain(ctx context.Context, in SyncedDomainUpsert, now time.Time) (*protocol.RegisteredDomain, error)
	ReplaceDomainDNSRecords(ctx context.Context, domainID, provider string, records []protocol.DNSRecord, syncedAt time.Time) (int, error)
	ListDomainDNSRecords(ctx context.Context, domainID string) ([]protocol.DNSRecord, error)
	GetDomainDNSRecord(ctx context.Context, domainID, recordID string) (*protocol.DNSRecord, error)
	UpsertDomainDNSRecord(ctx context.Context, rec protocol.DNSRecord, syncedAt time.Time) (*protocol.DNSRecord, error)
	DeleteDomainDNSRecord(ctx context.Context, domainID, recordID string) error
	GetHostnameEndpoint(ctx context.Context, endpointID string, now time.Time) (*protocol.HostnameEndpoint, error)
	RecordEndpointObservation(ctx context.Context, obs EndpointProbeObservation, now time.Time) (*protocol.HostnameEndpoint, error)
	GetDeploymentInstance(ctx context.Context, instanceID string) (*protocol.DeploymentInstance, error)
	UpdateDeploymentInstanceStatus(ctx context.Context, instanceID, status string, now time.Time) error
	ApplyDiscoveryPlan(ctx context.Context, hostID string, plan DiscoveryPlan, now time.Time) (DiscoveryApplyStats, error)

	// Native Claude AI Control Plane (config, per-host policies, sessions, messages, approvals)
	GetClaudeConfig(ctx context.Context) (*ClaudeConfigRecord, error)
	UpsertClaudeConfig(ctx context.Context, rec ClaudeConfigRecord, now time.Time) (*ClaudeConfigRecord, error)
	ListClaudeHostPolicies(ctx context.Context) (map[string]ClaudeHostPolicyRecord, error)
	GetClaudeHostPolicy(ctx context.Context, hostID string) (*ClaudeHostPolicyRecord, error)
	UpsertClaudeHostPolicy(ctx context.Context, rec ClaudeHostPolicyRecord, now time.Time) (*ClaudeHostPolicyRecord, error)
	ListClaudeSessions(ctx context.Context, filter ClaudeSessionFilter) ([]protocol.ClaudeSessionSummaryDTO, error)
	CreateClaudeSession(ctx context.Context, sess protocol.ClaudeSessionSummaryDTO, now time.Time) (*protocol.ClaudeSessionSummaryDTO, error)
	GetClaudeSessionDetail(ctx context.Context, id string) (*protocol.ClaudeSessionDetailDTO, error)
	UpdateClaudeSession(ctx context.Context, id string, title, model, thinkingEffort *string, now time.Time) (*protocol.ClaudeSessionSummaryDTO, error)
	UpdateClaudeSessionCLIState(ctx context.Context, id, cliSessionID string, lastContextTokens int64, now time.Time) error
	AddClaudeSessionUsage(ctx context.Context, id string, inputTokens, outputTokens int64, toolCallDelta int, now time.Time) error
	DeleteClaudeSession(ctx context.Context, id string) error
	CleanupClaudeSessions(ctx context.Context, req protocol.CleanupClaudeSessionsRequest, now time.Time) ([]DeletedClaudeSession, error)
	CreateClaudeMessage(ctx context.Context, msg protocol.ClaudeMessageDTO, now time.Time) (*protocol.ClaudeMessageDTO, error)
	UpdateClaudeMessage(ctx context.Context, msg protocol.ClaudeMessageDTO) error
	CreateClaudeApproval(ctx context.Context, appr protocol.ClaudeApprovalDTO, now time.Time) (*protocol.ClaudeApprovalDTO, error)
	GetClaudeApproval(ctx context.Context, id string) (*protocol.ClaudeApprovalDTO, error)
	DecideClaudeApproval(ctx context.Context, id, status string, now time.Time) (*protocol.ClaudeApprovalDTO, error)
	ReconcileOrphanedClaudeRuns(ctx context.Context, now time.Time) (int, int, error)
	ReconcileOrphanedCertificateRuns(ctx context.Context, now time.Time) (int, int, error)

	// System Onboarding & Runtime Auth/Probe Overrides
	GetSystemOnboarding(ctx context.Context) (*SystemOnboardingRecord, error)
	UpsertSystemOnboarding(ctx context.Context, rec SystemOnboardingRecord, now time.Time) (*SystemOnboardingRecord, error)

	// Claude Capability Permission Matrix & Dynamic SSH Command/Directory Rules
	ListClaudeToolPolicies(ctx context.Context) (map[string]ClaudeToolPolicyRecord, error)
	UpsertClaudeToolPolicies(ctx context.Context, updates []ClaudeToolPolicyRecord, now time.Time) error
	DeleteClaudeToolPolicy(ctx context.Context, toolName string) error
	ResetClaudeToolPolicies(ctx context.Context) error
	ListClaudeCommandRules(ctx context.Context) ([]ClaudeCommandRuleRecord, error)
	GetClaudeCommandRule(ctx context.Context, id string) (*ClaudeCommandRuleRecord, error)
	UpsertClaudeCommandRule(ctx context.Context, rec ClaudeCommandRuleRecord, now time.Time) (*ClaudeCommandRuleRecord, error)
	UpdateClaudeCommandRule(ctx context.Context, id string, enabled *bool, action, note *string, now time.Time) (*ClaudeCommandRuleRecord, error)
	DeleteClaudeCommandRule(ctx context.Context, id string) error
	ResetClaudeCommandRules(ctx context.Context) error
}

// ClaudeToolPolicyRecord stores a per-tool mode override in claude_tool_policies.
type ClaudeToolPolicyRecord struct {
	ToolName  string
	Mode      string // "auto" | "confirm" | "deny"
	UpdatedAt time.Time
}

// ClaudeCommandRuleRecord stores a command or read-only directory rule in claude_command_rules.
type ClaudeCommandRuleRecord struct {
	ID        string
	RuleType  string // "builtin_cmd_override" | "custom_allow_cmd" | "readonly_root" | "custom_deny"
	Pattern   string
	Action    string // "allow_auto" | "require_confirm" | "deny"
	Enabled   bool
	Note      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// SystemOnboardingRecord stores the singleton row in system_onboarding.
// Security invariant: NEVER serialize AdminKeyHash to HTTP responses or logs.
type SystemOnboardingRecord struct {
	CompletedAt       *time.Time
	CurrentStep       int
	ProbeServerURL    string
	AdminKeyHash      string
	AdminKeyUpdatedAt *time.Time
	SkippedSteps      []string
	UpdatedAt         time.Time
}

// DefaultSystemOnboardingRecord returns the default incomplete onboarding record.
func DefaultSystemOnboardingRecord() SystemOnboardingRecord {
	return SystemOnboardingRecord{
		CurrentStep:  1,
		SkippedSteps: []string{},
	}
}

// DeletedClaudeSession identifies a deleted session and its optional CLI session ID
// so ohp-claude can best-effort remove its persisted .jsonl transcript.
type DeletedClaudeSession struct {
	ID           string
	CLISessionID string
}

// ClaudeConfigRecord stores the encrypted singleton row in claude_config.
// Security invariant: NEVER serialize APIKeyEnc to HTTP.
type ClaudeConfigRecord struct {
	ID                    string
	RuntimeMode           string
	APIFormat             string
	BaseURL               string
	APIKeyEnc             string
	AuthHeaderMode        string
	DefaultModel          string
	CustomModels          []string
	ThinkingEffort        string
	ShowThinking          bool
	MaxTokens             int
	MaxToolSteps          int
	TimeoutSec            int
	CustomSystemPrompt    string
	GlobalWriteKillSwitch bool
	LegacyMigrated        bool
	UpdatedAt             time.Time
}

// DefaultClaudeConfigRecord returns the default native Claude config row.
func DefaultClaudeConfigRecord() ClaudeConfigRecord {
	return ClaudeConfigRecord{
		ID:                    "default",
		RuntimeMode:           "claude-code",
		APIFormat:             claudeapi.APIFormatAnthropic,
		BaseURL:               claudeapi.DefaultBaseURL,
		AuthHeaderMode:        claudeapi.AuthHeaderXAPIKey,
		DefaultModel:          "",
		CustomModels:          []string{},
		ThinkingEffort:        claudeapi.ThinkingMedium,
		ShowThinking:          true,
		MaxTokens:             claudeapi.DefaultMaxTokens,
		MaxToolSteps:          15,
		TimeoutSec:            120,
		CustomSystemPrompt:    "",
		GlobalWriteKillSwitch: false,
		LegacyMigrated:        false,
	}
}

// ClaudeHostPolicyRecord stores per-host AI authorization & Plan 2 temporary debug shell state.
type ClaudeHostPolicyRecord struct {
	HostID              string
	PermissionTier      string
	DebugShellEnabled   bool
	DebugShellExpiresAt *time.Time
	HostNote            string
	UpdatedAt           time.Time
}

// ClaudeSessionFilter filters persisted Claude chat sessions.
type ClaudeSessionFilter struct {
	ScopeType string
	HostID    string
	Query     string
	Limit     int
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
			User:           p.User,
			CommandLine:    p.CommandLine,
			ContainerName:  p.ContainerName,
			SystemdUnit:    p.SystemdUnit,
			Exposure:       p.Exposure,
			FirewallAction: p.FirewallAction,
		})
	}
	return out
}

// ConvertProbeProcesses maps wire ProbeProcess slice to API HostProcess slice.
func ConvertProbeProcesses(procs []protocol.ProbeProcess) []protocol.HostProcess {
	out := make([]protocol.HostProcess, 0, len(procs))
	for _, p := range procs {
		hp := protocol.HostProcess{
			PID:            p.PID,
			PPID:           p.PPID,
			User:           p.User,
			Name:           p.Name,
			State:          p.State,
			CPUPct:         p.CPUPct,
			MemPct:         p.MemPct,
			RSSMB:          p.RSSMB,
			VSZMB:          p.VSZMB,
			Threads:        p.Threads,
			ElapsedSec:     p.ElapsedSec,
			CommandLine:    p.CommandLine,
			ListeningPorts: []string{},
			IsKernelThread: p.IsKernelThread,
		}
		if reason := processProtectionReason(hp.PID, hp.PPID, hp.Name, hp.CommandLine, hp.IsKernelThread); reason != "" {
			hp.Protected = true
			hp.ProtectedReason = reason
		}
		out = append(out, hp)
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
			ID:                    s.Name,
			Name:                  s.Name,
			ServerNames:           serverNames,
			ListenPorts:           listenPorts,
			RootOrUpstream:        s.RootOrUpstream,
			Status:                s.Status,
			TLSCertDomain:         s.TLSCertDomain,
			TLSDaysLeft:           s.TLSDaysLeft,
			SSLCertificatePath:    s.SSLCertificatePath,
			SSLCertificateKeyPath: s.SSLCertificateKeyPath,
			HTTPCheckCode:         s.HTTPCheckCode,
			LinkedServiceID:       siteServices[s.Name],
			LinkedEndpointIDs:     eps,
			ConfigPath:            s.ConfigPath,
			ConfigExcerpt:         s.ConfigExcerpt,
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
