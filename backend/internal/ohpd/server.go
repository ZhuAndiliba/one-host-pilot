package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const maxRequestBodyBytes = 4 << 20 // 4 MiB

type claudeActiveRun struct {
	runID  string
	cancel context.CancelFunc
}

// Server is the ohpd HTTP control-plane handler and freshness sweeper coordinator.
type Server struct {
	cfg                Config
	store              Store
	executor           Executor
	sshExec            *SSHExecutor
	btFwCache          *btFirewallRemarkCache
	portProcCache      *portProcessCache
	loginLimiter       *loginRateLimiter
	dnsLookup             DNSLookupFunc
	cnameLookup           CNAMELookupFunc
	nsLookup              NSLookupFunc
	txtLookup             TXTLookupFunc
	acmeHTTPClient        *http.Client
	certDNSPollInterval   time.Duration
	certDNSMaxAttempts    int
	certLockMu            sync.Mutex
	certInFlight          map[string]struct{}
	certHostDeployMu      sync.Mutex
	certHostDeployLocks   map[string]chan struct{}
	certCatchupMu         sync.Mutex
	certCatchupInFlight   map[string]struct{}
	certCatchupAsync      bool
	certBgCtx             context.Context
	certCatchupWG         sync.WaitGroup
	dnsProviderFactory    DNSProviderFactory
	endpointProber     EndpointProber
	dnsMigrateMu          sync.Mutex
	claudeMigrateMu       sync.Mutex
	claudeApprovalMu      sync.Mutex
	claudeApprovalWaiters map[string]chan string
	claudeCancelMu        sync.Mutex
	claudeSessionCancels  map[string]claudeActiveRun
	claudeRunMu           sync.Mutex
	claudeRunBindings     map[string]*claudeRunBinding
	claudeRunnerHealthMu  sync.Mutex
	claudeRunnerHealthURL string
	claudeRunnerHealthAt  time.Time
	claudeRunnerOnline    bool
	claudeRunnerVersion   string
	claudeClientFactory   ClaudeClientFactory
	terminalMu            sync.Mutex
	terminalSessions      map[string]int
	knownHostsMu          sync.Mutex
	terminalSSHDialer     TerminalSSHDialer
	onboardingMu          sync.RWMutex
	onboardingLoaded      bool
	cachedAdminKeyHash    string
	cachedProbeURL        string
	updateCheckMu         sync.Mutex
	updateCache           *cachedReleaseInfo
	updateHTTPClient      *http.Client
	selfUpgradeMu         sync.Mutex
	selfUpgradeInFlight   bool
	now                   func() time.Time
	handler            http.Handler
	probeHandler       http.Handler
	logger             *log.Logger

	onePanelDispatch onePanelDispatchGate
}

// NewServer constructs an ohpd Server wired with all microkernel REST routes,
// single-key admin auth middleware, path safety middleware, and CORS middleware.
func NewServer(cfg Config, store Store) *Server {
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = DefaultSessionTTL
	}
	if cfg.StaleThreshold <= 0 {
		cfg.StaleThreshold = DefaultStaleThreshold
	}
	if cfg.DisconnectThreshold <= 0 {
		cfg.DisconnectThreshold = DefaultDisconnectThreshold
	}
	if cfg.SweepInterval <= 0 {
		cfg.SweepInterval = deriveSweepInterval(cfg.DisconnectThreshold)
	}
	if cfg.MetricPruneInterval <= 0 {
		cfg.MetricPruneInterval = DefaultMetricPruneInterval
	}
	if cfg.CertSweepInterval <= 0 {
		cfg.CertSweepInterval = DefaultCertSweepInterval
	}
	if cfg.ReportIntervalSec <= 0 {
		cfg.ReportIntervalSec = DefaultReportIntervalSec
	}
	if strings.TrimSpace(cfg.MasterSSHPubkeyPath) == "" {
		cfg.MasterSSHPubkeyPath = DefaultMasterSSHPubkeyPath
	}
	if strings.TrimSpace(cfg.MasterSSHKeyPath) == "" {
		cfg.MasterSSHKeyPath = DefaultMasterSSHKeyPath
	}
	if strings.TrimSpace(cfg.MasterSSHKnownHosts) == "" {
		cfg.MasterSSHKnownHosts = DefaultMasterSSHKnownHosts
	}
	if cfg.DisableLocalExec || IsLocalHostDisabled(cfg.LocalHostID) {
		cfg.DisableLocalExec = true
		cfg.LocalHostID = ""
	} else if strings.TrimSpace(cfg.LocalHostID) == "" {
		cfg.LocalHostID = DefaultLocalHostID
	}
	if strings.TrimSpace(cfg.DistDir) == "" {
		cfg.DistDir = DefaultDistDir
	}
	if strings.TrimSpace(cfg.InstallScriptPath) == "" {
		cfg.InstallScriptPath = DefaultInstallScriptPath
	}
	if strings.TrimSpace(cfg.InternalMCPURL) == "" {
		cfg.InternalMCPURL = DefaultInternalMCPURL
	}
	if strings.TrimSpace(cfg.UpdateCheckURL) == "" {
		cfg.UpdateCheckURL = DefaultUpdateCheckURL
	}
	cfg.ClaudeRunnerURL = strings.TrimRight(strings.TrimSpace(cfg.ClaudeRunnerURL), "/")
	if len(cfg.CORSAllowedOrigins) == 0 {
		cfg.CORSAllowedOrigins = DefaultConfig().CORSAllowedOrigins
	}

	var localExec Executor
	if !cfg.DisableLocalExec {
		localExec = NewLocalExecutor()
	}
	sshExec := NewSSHExecutor(cfg, store)

	s := &Server{
		cfg:                cfg,
		store:              store,
		executor:           NewRouterExecutor(cfg.LocalHostID, localExec, sshExec),
		sshExec:            sshExec,
		btFwCache:          newBtFirewallRemarkCache(),
		portProcCache:      newPortProcessCache(),
		loginLimiter:       newLoginRateLimiter(loginRateLimitMaxFailures, loginRateLimitWindow),
		dnsLookup:          defaultDNSLookup,
		cnameLookup:        defaultCNAMELookup,
		nsLookup:           defaultNSLookup,
		certDNSPollInterval:   defaultCertDNSPollInterval,
		certDNSMaxAttempts:    defaultCertDNSMaxAttempts,
		certInFlight:          make(map[string]struct{}),
		certHostDeployLocks:   make(map[string]chan struct{}),
		certCatchupInFlight:   make(map[string]struct{}),
		dnsProviderFactory:    defaultDNSProviderFactory,
		claudeApprovalWaiters: make(map[string]chan string),
		claudeSessionCancels:  make(map[string]claudeActiveRun),
		claudeRunBindings:     make(map[string]*claudeRunBinding),
		terminalSessions:      make(map[string]int),
		now:                   time.Now,
		logger:             log.Default(),
	}
	s.endpointProber = s.defaultEndpointProber
	if store != nil {
		s.refreshOnboardingCache(context.Background())
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /install/probe.sh", s.handleInstallProbeScript)
	mux.HandleFunc("GET /install/bin/{filename}", s.handleInstallBin)
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	mux.HandleFunc("GET /api/v1/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleAuthLogout)
	mux.HandleFunc("GET /api/v1/onboarding/status", s.handleGetOnboardingStatus)
	mux.HandleFunc("PUT /api/v1/onboarding/config", s.handlePutOnboardingConfig)
	mux.HandleFunc("POST /api/v1/onboarding/complete", s.handleCompleteOnboarding)
	mux.HandleFunc("POST /api/v1/onboarding/reopen", s.handleReopenOnboarding)
	mux.HandleFunc("GET /api/v1/kernel/info", s.handleKernelInfo)
	mux.HandleFunc("PUT /api/v1/system/metrics/retention", s.handleUpdateMetricRetention)
	mux.HandleFunc("POST /api/v1/system/metrics/prune", s.handlePruneMetricSnapshots)
	mux.HandleFunc("GET /api/v1/system/update-check", s.handleGetSystemUpdateCheck)
	mux.HandleFunc("POST /api/v1/system/self-upgrade", s.handleSystemSelfUpgrade)
	mux.HandleFunc("POST /api/v1/probe/report", s.handleProbeReport)
	mux.HandleFunc("POST /api/v1/hosts/register", s.handleRegisterHost)
	mux.HandleFunc("GET /api/v1/hosts", s.handleListHosts)
	mux.HandleFunc("GET /api/v1/hosts/{id}", s.handleGetHost)
	mux.HandleFunc("PATCH /api/v1/hosts/{id}", s.handlePatchHost)
	mux.HandleFunc("GET /api/v1/hosts/{id}/detail", s.handleGetHostDetail)
	mux.HandleFunc("GET /api/v1/hosts/{id}/processes", s.handleListHostProcesses)
	mux.HandleFunc("GET /api/v1/hosts/{id}/processes/{pid}", s.handleInspectHostProcess)
	mux.HandleFunc("GET /api/v1/hosts/{id}/network/live", s.handleGetLiveNetwork)
	mux.HandleFunc("POST /api/v1/hosts/{id}/discover", s.handleDiscoverHost)
	mux.HandleFunc("POST /api/v1/hosts/{id}/actions", s.handleHostAction)
	mux.HandleFunc("GET /api/v1/hosts/{id}/systemd/{unit}/file", s.handleGetSystemdUnitFile)
	mux.HandleFunc("PUT /api/v1/hosts/{id}/systemd/{unit}/file", s.handlePutSystemdUnitFile)
	mux.HandleFunc("GET /api/v1/hosts/{id}/docker/{name}/logs", s.handleGetDockerLogs)
	mux.HandleFunc("GET /api/v1/hosts/{id}/docker/{name}/inspect", s.handleGetDockerInspect)
	mux.HandleFunc("GET /api/v1/hosts/{id}/docker/compose/file", s.handleGetComposeFile)
	mux.HandleFunc("PUT /api/v1/hosts/{id}/docker/compose/file", s.handlePutComposeFile)
	mux.HandleFunc("GET /api/v1/hosts/{id}/instances/{instanceId}/logs", s.handleGetInstanceLogs)
	mux.HandleFunc("GET /api/v1/hosts/{id}/credentials", s.handleListHostCredentials)
	mux.HandleFunc("POST /api/v1/hosts/{id}/credentials/rotate", s.handleRotateHostCredential)
	mux.HandleFunc("POST /api/v1/hosts/{id}/credentials/{credId}/revoke", s.handleRevokeCredential)
	mux.HandleFunc("GET /api/v1/hosts/{id}/ssh-config", s.handleGetHostSSHConfig)
	mux.HandleFunc("PUT /api/v1/hosts/{id}/ssh-config", s.handlePutHostSSHConfig)
	mux.HandleFunc("POST /api/v1/hosts/{id}/ssh-config/test", s.handleTestHostSSH)
	mux.HandleFunc("POST /api/v1/hosts/{id}/probe/remote-install", s.handleRemoteInstallProbe)
	mux.HandleFunc("POST /api/v1/hosts/{id}/probe/upgrade", s.handleRemoteUpgradeProbe)
	mux.HandleFunc("GET /api/v1/plugins", s.handleListPlugins)
	mux.HandleFunc("PATCH /api/v1/plugins/{id}", s.handlePatchPlugin)
	mux.HandleFunc("GET /api/v1/plugins/{id}/settings", s.handleGetPluginSettings)
	mux.HandleFunc("PUT /api/v1/plugins/{id}/settings", s.handlePutPluginSettings)
	mux.HandleFunc("DELETE /api/v1/plugins/{id}/settings", s.handleDeletePluginSettings)
	mux.HandleFunc("GET /api/v1/audit", s.handleListAudit)
	mux.HandleFunc("GET /api/v1/services", s.handleListServices)
	mux.HandleFunc("GET /api/v1/domains", s.handleListDomains)
	mux.HandleFunc("GET /api/v1/domains/accounts", s.handleListDNSProviderAccounts)
	mux.HandleFunc("POST /api/v1/domains/accounts", s.handleCreateDNSProviderAccount)
	mux.HandleFunc("PUT /api/v1/domains/accounts/{id}", s.handleUpdateDNSProviderAccount)
	mux.HandleFunc("DELETE /api/v1/domains/accounts/{id}", s.handleDeleteDNSProviderAccount)
	mux.HandleFunc("POST /api/v1/domains/accounts/{id}/test", s.handleTestDNSProviderAccount)
	mux.HandleFunc("POST /api/v1/domains/providers/test", s.handleTestDNSProviders)
	// Cross-plugin shared DNS provider account pool routes (accessible when domains OR certificates is enabled).
	mux.HandleFunc("GET /api/v1/dns/accounts", s.handleListDNSProviderAccounts)
	mux.HandleFunc("POST /api/v1/dns/accounts", s.handleCreateDNSProviderAccount)
	mux.HandleFunc("PUT /api/v1/dns/accounts/{id}", s.handleUpdateDNSProviderAccount)
	mux.HandleFunc("DELETE /api/v1/dns/accounts/{id}", s.handleDeleteDNSProviderAccount)
	mux.HandleFunc("POST /api/v1/dns/accounts/{id}/test", s.handleTestDNSProviderAccount)
	mux.HandleFunc("POST /api/v1/dns/providers/test", s.handleTestDNSProviders)
	mux.HandleFunc("POST /api/v1/domains/sync", s.handleSyncDomains)
	mux.HandleFunc("GET /api/v1/domains/{id}/records", s.handleListDomainRecords)
	mux.HandleFunc("POST /api/v1/domains/{id}/records", s.handleCreateDomainRecord)
	mux.HandleFunc("PUT /api/v1/domains/{id}/records/{recordId}", s.handleUpdateDomainRecord)
	mux.HandleFunc("DELETE /api/v1/domains/{id}/records/{recordId}", s.handleDeleteDomainRecord)
	mux.HandleFunc("POST /api/v1/domains/endpoints/{id}/probe", s.handleProbeEndpoint)
	// Native Claude AI Control Plane & Standard MCP Streamable HTTP (admin-auth ONLY, NEVER on probeMux!)
	mux.HandleFunc("GET /api/v1/claude/config", s.handleGetClaudeConfig)
	mux.HandleFunc("PUT /api/v1/claude/config", s.handlePutClaudeConfig)
	mux.HandleFunc("POST /api/v1/claude/config/test", s.handleTestClaudeConfig)
	mux.HandleFunc("POST /api/v1/claude/config/models", s.handleListClaudeModels)
	mux.HandleFunc("GET /api/v1/claude/policies", s.handleListClaudeHostPolicies)
	mux.HandleFunc("GET /api/v1/claude/hosts/{id}/policy", s.handleGetClaudeHostPolicy)
	mux.HandleFunc("PUT /api/v1/claude/hosts/{id}/policy", s.handlePutClaudeHostPolicy)
	mux.HandleFunc("POST /api/v1/claude/hosts/{id}/debug-shell", s.handleToggleClaudeDebugShell)
	mux.HandleFunc("GET /api/v1/claude/permissions", s.handleGetClaudePermissions)
	mux.HandleFunc("PUT /api/v1/claude/permissions/tools", s.handlePutClaudeToolPolicies)
	mux.HandleFunc("POST /api/v1/claude/permissions/tools/reset", s.handleResetClaudeToolPolicies)
	mux.HandleFunc("POST /api/v1/claude/permissions/rules", s.handlePostClaudeCommandRule)
	mux.HandleFunc("PATCH /api/v1/claude/permissions/rules/{id}", s.handlePatchClaudeCommandRule)
	mux.HandleFunc("DELETE /api/v1/claude/permissions/rules/{id}", s.handleDeleteClaudeCommandRule)
	mux.HandleFunc("POST /api/v1/claude/permissions/rules/reset", s.handleResetClaudeCommandRules)
	mux.HandleFunc("POST /api/v1/claude/permissions/rules/test", s.handleTestClaudeCommandRule)
	mux.HandleFunc("GET /api/v1/claude/sessions", s.handleListClaudeSessions)
	mux.HandleFunc("POST /api/v1/claude/sessions", s.handleCreateClaudeSession)
	mux.HandleFunc("GET /api/v1/claude/sessions/{id}", s.handleGetClaudeSessionDetail)
	mux.HandleFunc("PATCH /api/v1/claude/sessions/{id}", s.handlePatchClaudeSession)
	mux.HandleFunc("DELETE /api/v1/claude/sessions/{id}", s.handleDeleteClaudeSession)
	mux.HandleFunc("POST /api/v1/claude/sessions/cleanup", s.handleCleanupClaudeSessions)
	mux.HandleFunc("POST /api/v1/claude/sessions/{id}/messages", s.handleSendClaudeMessage)
	mux.HandleFunc("POST /api/v1/claude/sessions/{id}/cancel", s.handleCancelClaudeSession)
	mux.HandleFunc("POST /api/v1/claude/sessions/{id}/compact", s.handleCompactClaudeSession)
	mux.HandleFunc("POST /api/v1/claude/approvals/{id}/decision", s.handleClaudeApprovalDecision)
	mux.HandleFunc("POST /api/v1/mcp", s.handleMCP)

	// Automatically mount routes contributed by self-registered BackendPlugins
	// (e.g. bt-panel, web-ssh, and community plugins) behind adminAuthMiddleware.
	s.mountRegisteredPlugins(mux)

	// Lightweight probe-only mux for optional split-port exposure (OHP_PROBE_LISTEN_ADDR).
	probeMux := http.NewServeMux()
	probeMux.HandleFunc("GET /api/v1/health", s.handleHealth)
	probeMux.HandleFunc("POST /api/v1/probe/report", s.handleProbeReport)
	probeMux.HandleFunc("GET /install/probe.sh", s.handleInstallProbeScript)
	probeMux.HandleFunc("GET /install/bin/{filename}", s.handleInstallBin)

	s.handler = s.corsMiddleware(s.pathSafetyMiddleware(s.adminAuthMiddleware(mux)))
	s.probeHandler = s.pathSafetyMiddleware(probeMux)
	return s
}

// ProbeOnlyHandler returns an HTTP handler exposing ONLY probe ingestion,
// health, and allowlisted probe distribution endpoints (zero admin routes).
func (s *Server) ProbeOnlyHandler() http.Handler {
	return s.probeHandler
}

func (s *Server) updateOnboardingCache(rec *SystemOnboardingRecord) {
	if rec == nil {
		return
	}
	s.onboardingMu.Lock()
	s.cachedAdminKeyHash = strings.TrimSpace(rec.AdminKeyHash)
	s.cachedProbeURL = strings.TrimRight(strings.TrimSpace(rec.ProbeServerURL), "/")
	s.onboardingLoaded = true
	s.onboardingMu.Unlock()
}

func (s *Server) refreshOnboardingCache(ctx context.Context) {
	if s.store == nil {
		return
	}
	loadCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rec, err := s.store.GetSystemOnboarding(loadCtx)
	if err != nil || rec == nil {
		return
	}
	s.updateOnboardingCache(rec)
}

func (s *Server) ensureOnboardingCacheLoaded() {
	s.onboardingMu.RLock()
	loaded := s.onboardingLoaded
	s.onboardingMu.RUnlock()
	if loaded || s.store == nil {
		return
	}
	s.refreshOnboardingCache(context.Background())
}

func (s *Server) cachedDBAdminKeyHash() string {
	s.ensureOnboardingCacheLoaded()
	s.onboardingMu.RLock()
	h := s.cachedAdminKeyHash
	s.onboardingMu.RUnlock()
	return h
}

func (s *Server) cachedDBProbeServerURL() string {
	s.ensureOnboardingCacheLoaded()
	s.onboardingMu.RLock()
	u := s.cachedProbeURL
	s.onboardingMu.RUnlock()
	return u
}

func (s *Server) envProbeServerURL() string {
	if v := strings.TrimRight(strings.TrimSpace(s.cfg.DefaultProbeServerURL), "/"); v != "" {
		return v
	}
	return strings.TrimRight(strings.TrimSpace(os.Getenv("OHP_DEFAULT_PROBE_SERVER_URL")), "/")
}

// effectiveProbeServerURL returns the DB-overridden probe server URL if set,
// otherwise falls back to the configured / environment OHP_DEFAULT_PROBE_SERVER_URL.
func (s *Server) effectiveProbeServerURL() string {
	if dbURL := s.cachedDBProbeServerURL(); dbURL != "" {
		return dbURL
	}
	return s.envProbeServerURL()
}

// isPlaceholderProbeURL reports whether raw is empty or still contains the
// unconfigured "your-master-ip" placeholder (case-insensitive).
func isPlaceholderProbeURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	return strings.Contains(strings.ToLower(trimmed), "your-master-ip")
}

// SetClock overrides the wall-clock source (useful in deterministic unit tests).
func (s *Server) SetClock(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

// SetExecutor overrides the control-plane Executor (e.g. fake executor in unit
// tests or custom router).
func (s *Server) SetExecutor(exec Executor) {
	if exec != nil {
		s.executor = exec
	}
}

// SetSSHRunner overrides the SSH command runner used by SSHExecutor, SSH connectivity
// tests, and remote probe installation (used in unit tests).
func (s *Server) SetSSHRunner(runner SSHRunner) {
	if runner != nil && s.sshExec != nil {
		s.sshExec.Runner = runner
	}
}

// SetDNSLookup overrides the single-point DNS resolver (used in unit tests).
func (s *Server) SetDNSLookup(fn DNSLookupFunc) {
	if fn != nil {
		s.dnsLookup = fn
	}
}

// SetCNAMELookup overrides the single-point CNAME resolver (used in unit tests).
func (s *Server) SetCNAMELookup(fn CNAMELookupFunc) {
	if fn != nil {
		s.cnameLookup = fn
	}
}

// SetNSLookup overrides the public NS delegation resolver (used in unit tests).
func (s *Server) SetNSLookup(fn NSLookupFunc) {
	if fn != nil {
		s.nsLookup = fn
	}
}

// SetDNSProviderFactory overrides the Cloudflare/Aliyun provider client builder (used in unit tests).
func (s *Server) SetDNSProviderFactory(fn DNSProviderFactory) {
	if fn != nil {
		s.dnsProviderFactory = fn
	}
}

// SetEndpointProber overrides the single-point DNS/TLS/HTTP endpoint prober (used in unit tests).
func (s *Server) SetEndpointProber(fn EndpointProber) {
	if fn != nil {
		s.endpointProber = fn
	}
}

// SetACMEHTTPClient overrides the HTTP client used by the ACME DNS-01 engine
// (enabling deterministic end-to-end tests against a local RFC 8555 TLS mock CA).
func (s *Server) SetACMEHTTPClient(client *http.Client) {
	s.acmeHTTPClient = client
}

// SetTXTLookup overrides the DNS-01 TXT propagation resolver (used in unit tests).
// When injected, propagation polling defaults to zero-sleep bounded attempts so
// tests remain strictly deterministic without time.Sleep.
func (s *Server) SetTXTLookup(fn TXTLookupFunc) {
	s.txtLookup = fn
	if fn != nil {
		s.certDNSPollInterval = 0
		if s.certDNSMaxAttempts <= 0 || s.certDNSMaxAttempts == defaultCertDNSMaxAttempts {
			s.certDNSMaxAttempts = 5
		}
	}
}

// SetCertDNSPropagationPolicy optionally overrides the DNS-01 TXT propagation
// polling interval and attempt cap.
func (s *Server) SetCertDNSPropagationPolicy(interval time.Duration, maxAttempts int) {
	if interval >= 0 {
		s.certDNSPollInterval = interval
	}
	if maxAttempts > 0 {
		s.certDNSMaxAttempts = maxAttempts
	}
}

// ServeHTTP delegates to the configured middleware + ServeMux chain.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// SweepNow runs a single disconnect freshness sweep immediately.
func (s *Server) SweepNow(ctx context.Context) (int, error) {
	return s.store.SweepDisconnectedHosts(ctx, s.now().UTC(), s.cfg.DisconnectThreshold)
}

const (
	metricPruneBatchSize  = 5000
	metricPruneMaxBatches = 20
)

func (s *Server) effectiveMetricRetentionDays(ctx context.Context) (int, string) {
	if s.store != nil {
		if ov, err := s.store.GetMetricRetentionDaysOverride(ctx); err == nil && ov != nil {
			days := *ov
			if days < 0 {
				days = 0
			}
			return days, "db"
		}
	}
	if s.cfg.MetricRetentionDays < 0 {
		return 0, "env"
	}
	return s.cfg.MetricRetentionDays, "env"
}

// PruneMetricsNow deletes expired host_metric_snapshots in bounded batches while
// preserving the latest snapshot for every host.
func (s *Server) PruneMetricsNow(ctx context.Context) (int64, error) {
	retentionDays, _ := s.effectiveMetricRetentionDays(ctx)
	if retentionDays <= 0 {
		return 0, nil
	}
	cutoff := s.now().UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	var total int64
	for i := 0; i < metricPruneMaxBatches; i++ {
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		batchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		deleted, err := s.store.PruneMetricSnapshots(batchCtx, cutoff, metricPruneBatchSize)
		cancel()
		total += deleted
		if err != nil {
			return total, err
		}
		if deleted < metricPruneBatchSize {
			break
		}
	}
	return total, nil
}

// StartSweeper runs the periodic background freshness sweeper and metric
// snapshot retention pruner until ctx is canceled.
func (s *Server) StartSweeper(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.SweepInterval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweepCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				n, err := s.SweepNow(sweepCtx)
				cancel()
				if err != nil {
					if ctx.Err() == nil {
						s.logger.Printf("ohpd sweeper error: %v", err)
					}
				} else if n > 0 {
					s.logger.Printf("ohpd sweeper marked %d host(s) disconnected (anomalies preserved)", n)
				}
			}
		}
	}()

	pruneInterval := s.cfg.MetricPruneInterval
	if pruneInterval <= 0 {
		pruneInterval = DefaultMetricPruneInterval
	}
	initialDelay := 5 * time.Minute
	if pruneInterval < initialDelay {
		initialDelay = pruneInterval
	}
	go func() {
		runPrune := func() {
			pruneCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
			days, _ := s.effectiveMetricRetentionDays(pruneCtx)
			deleted, err := s.PruneMetricsNow(pruneCtx)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					s.logger.Printf("ohpd metric retention prune error: %v", err)
				}
			} else if deleted > 0 {
				s.logger.Printf("ohpd metric retention pruned %d expired snapshot(s) (retention=%dd)", deleted, days)
			}
		}

		delayTimer := time.NewTimer(initialDelay)
		defer delayTimer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-delayTimer.C:
			runPrune()
		}

		pruneTicker := time.NewTicker(pruneInterval)
		defer pruneTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-pruneTicker.C:
				runPrune()
			}
		}
	}()
}

// ============================================================================
// HTTP Handlers
// ============================================================================

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	now := s.now().UTC()
	pingCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	if err := s.store.Ping(pingCtx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, protocol.HealthResponse{
			Status:     "degraded",
			Version:    Version,
			ServerTime: now,
			DBStatus:   "error",
		})
		return
	}

	writeJSON(w, http.StatusOK, protocol.HealthResponse{
		Status:     "ok",
		Version:    Version,
		ServerTime: now,
		DBStatus:   "ok",
	})
}

func (s *Server) handleRegisterHost(w http.ResponseWriter, r *http.Request) {
	var req protocol.RegisterHostRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	req.ID = strings.TrimSpace(req.ID)
	req.Name = strings.TrimSpace(req.Name)
	if req.ID == "" || req.Name == "" {
		writeError(w, http.StatusBadRequest, "id and name are required")
		return
	}
	if strings.TrimSpace(req.Actor) == "" {
		req.Actor = "admin"
	}

	cred, err := GenerateCredential(req.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate host credential")
		return
	}

	resp, err := s.store.RegisterHost(r.Context(), req, cred, s.now().UTC())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("register host failed: %v", err))
		return
	}

	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleRevokeCredential(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	credID := strings.TrimSpace(r.PathValue("credId"))
	if hostID == "" || credID == "" {
		writeError(w, http.StatusBadRequest, "host id and credential id are required")
		return
	}

	var body struct {
		Actor string `json:"actor"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	}

	err := s.store.RevokeCredential(r.Context(), credID, body.Actor, s.now().UTC())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "credential not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("revoke credential failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"hostId":       hostID,
		"credentialId": credID,
	})
}

func (s *Server) handleProbeReport(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.Header.Get(protocol.HeaderProbeHostID))
	credID := strings.TrimSpace(r.Header.Get(protocol.HeaderProbeCredID))
	token, ok := ParseBearerToken(r.Header.Get(protocol.HeaderAuthorization))
	if hostID == "" || credID == "" || !ok {
		writeError(w, http.StatusUnauthorized, "missing or malformed probe authentication headers")
		return
	}

	now := s.now().UTC()
	if err := s.store.AuthenticateProbe(r.Context(), hostID, credID, token, now); err != nil {
		if errors.Is(err, ErrUnauthorized) {
			writeError(w, http.StatusUnauthorized, "invalid or revoked probe credential")
			return
		}
		writeError(w, http.StatusInternalServerError, "probe authentication failed")
		return
	}

	var report protocol.ProbeReport
	if err := decodeJSON(w, r, &report); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Ensure payload identity matches authenticated headers if populated.
	if report.HostID != "" && strings.TrimSpace(report.HostID) != hostID {
		writeError(w, http.StatusUnauthorized, "payload host_id does not match authenticated X-Probe-Host-Id")
		return
	}
	if report.CredentialID != "" && strings.TrimSpace(report.CredentialID) != credID {
		writeError(w, http.StatusUnauthorized, "payload credential_id does not match authenticated X-Probe-Cred-Id")
		return
	}
	report.HostID = hostID
	report.CredentialID = credID

	digest := EffectivePayloadDigest(report)
	anomalyEval := EvaluateAnomalies(report)

	res, err := s.store.IngestProbeReport(r.Context(), IngestReportParams{
		HostID:          hostID,
		CredentialID:    credID,
		Report:          report,
		Digest:          digest,
		ReceivedAt:      now,
		StaleThreshold:  s.cfg.StaleThreshold,
		AnomalyEval:     anomalyEval,
		NextIntervalSec: s.cfg.ReportIntervalSec,
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("ingest probe report failed: %v", err))
		return
	}

	if res.PreviousProbeStatus == protocol.ProbeStatusDisconnected && res.ProbeStatus != protocol.ProbeStatusDisconnected {
		s.dispatchHostCertificateCatchup(r.Context(), hostID)
	}

	// Security invariant (Zero Remote Execution): return strictly protocol-level
	// control metadata, NEVER any command or execution fields.
	writeJSON(w, http.StatusOK, protocol.ProbeReportResponse{
		OK:              true,
		NextIntervalSec: s.cfg.ReportIntervalSec,
		ServerTime:      now,
		ProbeStatus:     res.ProbeStatus,
	})
}

func (s *Server) handleListHosts(w http.ResponseWriter, r *http.Request) {
	_, _ = s.SweepNow(r.Context())

	hosts, err := s.store.ListHosts(r.Context(), s.now().UTC())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list hosts failed: %v", err))
		return
	}
	if hosts == nil {
		hosts = []protocol.ServerNode{}
	}
	writeJSON(w, http.StatusOK, hosts)
}

func (s *Server) handleGetHost(w http.ResponseWriter, r *http.Request) {
	_, _ = s.SweepNow(r.Context())

	hostID := strings.TrimSpace(r.PathValue("id"))
	host, err := s.store.GetHost(r.Context(), hostID, s.now().UTC())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("get host failed: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, host)
}

func (s *Server) handleGetHostDetail(w http.ResponseWriter, r *http.Request) {
	_, _ = s.SweepNow(r.Context())

	hostID := strings.TrimSpace(r.PathValue("id"))
	historyLimit := 60
	if raw := strings.TrimSpace(r.URL.Query().Get("historyLimit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			historyLimit = n
		}
	}

	bundle, err := s.store.GetHostDetail(r.Context(), hostID, s.now().UTC(), historyLimit)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("get host detail failed: %v", err))
		return
	}
	s.enrichFirewallRemarksFromBt(r.Context(), hostID, bundle)
	s.enrichListeningPortsProcessInfo(r.Context(), hostID, bundle)
	writeJSON(w, http.StatusOK, bundle)
}

func (s *Server) handleHostAction(w http.ResponseWriter, r *http.Request) {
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

	var req protocol.HostActionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	targetType := strings.TrimSpace(req.TargetType)
	if targetType == "" {
		targetType = "host"
	}
	targetLabel := strings.TrimSpace(req.TargetLabel)
	if targetLabel == "" {
		if strings.TrimSpace(req.TargetObjectID) != "" {
			targetLabel = strings.TrimSpace(req.TargetObjectID)
		} else {
			targetLabel = host.ID
		}
	}
	action := strings.TrimSpace(req.Action)
	if action == "" {
		action = strings.TrimSpace(req.ActionCode)
	}
	if action == "" {
		writeError(w, http.StatusBadRequest, "action or actionCode is required")
		return
	}

	normAction := normalizeActionCode(action)
	if normAction == "instance_start" || normAction == "instance_stop" || normAction == "instance_restart" {
		s.handleInstanceAction(w, r, host, req, normAction, actor, now)
		return
	}

	if strings.HasPrefix(normAction, "docker_") {
		if !s.requireDockerPluginEnabled(w, r) {
			return
		}
	}
	if strings.HasPrefix(normAction, "ufw_") {
		if !s.requireNetworkPluginEnabled(w, r) {
			return
		}
	}

	// Kernel Guardrail (Semantic Iron Rule #3): NEVER permit write actions on a
	// disconnected host; return HTTP 409 and record an immutable 'blocked' audit entry.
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
			ViaConfirmation: req.ViaConfirmation || strings.TrimSpace(req.ConfirmToken) != "",
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write blocked audit log failed: %v", err))
			return
		}

		writeJSON(w, http.StatusConflict, protocol.HostActionResponse{
			OK:       false,
			Result:   protocol.AuditResultBlocked,
			Message:  msg,
			AuditLog: auditEntry,
		})
		return
	}

	// Confirmation Gate: require explicit confirmation flag or non-empty confirmation token.
	confirmed := req.ViaConfirmation || strings.TrimSpace(req.ConfirmToken) != ""
	if !confirmed {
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
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write audit log failed: %v", err))
			return
		}
		writeJSON(w, http.StatusBadRequest, protocol.HostActionResponse{
			OK:       false,
			Result:   protocol.AuditResultBlocked,
			Message:  msg,
			AuditLog: auditEntry,
		})
		return
	}

	// UFW Pre-Flight Validation & Host-Aware SSH Lockout Protection (port 22 + host configured SSH port).
	if strings.HasPrefix(normAction, "ufw_") {
		protectedPorts := s.protectedSSHPortsForHost(r.Context(), host.ID, now)
		paramsCopy := make(map[string]string, len(req.Params)+1)
		for k, v := range req.Params {
			if k == "_protectedSshPorts" {
				continue
			}
			paramsCopy[k] = v
		}
		paramsCopy["_protectedSshPorts"] = formatProtectedSSHPorts(protectedPorts)
		req.Params = paramsCopy

		fallbackTarget := strings.TrimSpace(req.TargetObjectID)
		if fallbackTarget == "" {
			fallbackTarget = strings.TrimSpace(req.TargetLabel)
		}
		if _, err := BuildUFWCommand(normAction, req.Params, fallbackTarget, protectedPorts); err != nil {
			msg := fmt.Sprintf("操作「%s」参数校验未通过：%v", action, err)
			if errors.Is(err, ErrUFWSSHLockout) {
				msg = sshLockoutMessage
			}
			auditEntry, auditErr := s.store.AppendAuditLog(r.Context(), AuditLogInput{
				CreatedAt:       now,
				Actor:           actor,
				HostID:          host.ID,
				TargetType:      targetType,
				TargetLabel:     targetLabel,
				Action:          action,
				Result:          protocol.AuditResultBlocked,
				Detail:          msg,
				ViaConfirmation: true,
			})
			if auditErr != nil {
				writeError(w, http.StatusInternalServerError, fmt.Sprintf("write blocked audit log failed: %v", auditErr))
				return
			}
			writeJSON(w, http.StatusBadRequest, protocol.HostActionResponse{
				OK:       false,
				Result:   protocol.AuditResultBlocked,
				Message:  msg,
				AuditLog: auditEntry,
			})
			return
		}
	}

	execRes, execErr := s.executor.RunHostAction(r.Context(), host.ID, req)
	if execErr != nil {
		statusCode := http.StatusInternalServerError
		auditResult := protocol.AuditResultFailed
		if errors.Is(execErr, ErrInvalidTarget) || errors.Is(execErr, ErrUnsupportedAction) || errors.Is(execErr, ErrUFWSSHLockout) {
			statusCode = http.StatusBadRequest
			auditResult = protocol.AuditResultBlocked
		} else if errors.Is(execErr, ErrActionRefused) {
			statusCode = http.StatusConflict
			auditResult = protocol.AuditResultBlocked
		} else if errors.Is(execErr, ErrProcessNotFound) {
			statusCode = http.StatusNotFound
			auditResult = protocol.AuditResultFailed
		}

		msg := fmt.Sprintf("操作「%s」执行未通过：%v", action, execErr)
		detail := msg
		if execRes.Output != "" {
			detail += " | 输出：" + truncateString(execRes.Output, 512)
		}
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       s.now().UTC(),
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      targetType,
			TargetLabel:     targetLabel,
			Action:          action,
			Result:          auditResult,
			Detail:          detail,
			ViaConfirmation: true,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write failed action audit log: %v", err))
			return
		}

		writeJSON(w, statusCode, protocol.HostActionResponse{
			OK:         false,
			Result:     auditResult,
			Message:    msg,
			Output:     execRes.Output,
			BackupPath: execRes.BackupPath,
			AuditLog:   auditEntry,
		})
		return
	}

	if strings.HasPrefix(normAction, "ufw_") {
		s.btFwCache.invalidate(host.ID)
		s.portProcCache.invalidate(host.ID)
	} else if strings.HasPrefix(normAction, "process_") {
		s.portProcCache.invalidate(host.ID)
	}

	detail := fmt.Sprintf("已在节点 %s 完成操作「%s」（目标：%s/%s）。", host.ID, action, targetType, targetLabel)
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		detail += " 原因：" + reason
	}
	if execRes.Output != "" {
		detail += " | 输出：" + truncateString(execRes.Output, 512)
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
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("write action audit log failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, protocol.HostActionResponse{
		OK:         true,
		Result:     protocol.AuditResultSuccess,
		Message:    detail,
		Output:     execRes.Output,
		BackupPath: execRes.BackupPath,
		AuditLog:   auditEntry,
	})
}

func (s *Server) handleGetSystemdUnitFile(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	unit := strings.TrimSpace(r.PathValue("unit"))

	if err := ValidateSystemdUnitName(unit); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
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

	resp, err := s.executor.ReadSystemdUnitFile(r.Context(), hostID, unit)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidTarget):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, ErrUnitFileNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("read systemd unit file failed: %v", err))
		}
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePutSystemdUnitFile(w http.ResponseWriter, r *http.Request) {
	_, _ = s.SweepNow(r.Context())

	hostID := strings.TrimSpace(r.PathValue("id"))
	unit := strings.TrimSpace(r.PathValue("unit"))
	now := s.now().UTC()

	if err := ValidateSystemdUnitName(unit); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	host, err := s.store.GetHost(r.Context(), hostID, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	var req protocol.UpdateSystemdUnitFileRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}

	// Disconnect Gate (Semantic Iron Rule #3): block unit file writes on disconnected host.
	if host.ProbeStatus == protocol.ProbeStatusDisconnected {
		msg := fmt.Sprintf("目标主机 %s (%s) 当前已断联，暂不支持编辑启动文件「%s」。", host.Name, host.ID, unit)
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       now,
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      "systemd",
			TargetLabel:     unit,
			Action:          "systemd_unit_file_update",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: req.ViaConfirmation,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write blocked audit log failed: %v", err))
			return
		}

		writeJSON(w, http.StatusConflict, protocol.UpdateSystemdUnitFileResponse{
			OK:       false,
			Unit:     unit,
			Message:  msg,
			AuditLog: auditEntry,
		})
		return
	}

	// Confirmation Gate: require explicit viaConfirmation == true.
	if !req.ViaConfirmation {
		msg := fmt.Sprintf("执行「编辑启动文件 %s」前需要完成二次确认，本次操作已取消。", unit)
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       now,
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      "systemd",
			TargetLabel:     unit,
			Action:          "systemd_unit_file_update",
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: false,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write blocked audit log failed: %v", err))
			return
		}

		writeJSON(w, http.StatusBadRequest, protocol.UpdateSystemdUnitFileResponse{
			OK:       false,
			Unit:     unit,
			Message:  msg,
			AuditLog: auditEntry,
		})
		return
	}

	if strings.TrimSpace(req.Content) == "" || len(req.Content) > MaxSystemdUnitFileBytes {
		writeError(w, http.StatusBadRequest, "unit file content must be non-empty and at most 256KB")
		return
	}

	res, execErr := s.executor.WriteSystemdUnitFile(r.Context(), host.ID, unit, req)
	if execErr != nil {
		statusCode := http.StatusInternalServerError
		auditResult := protocol.AuditResultFailed
		if errors.Is(execErr, ErrInvalidTarget) {
			statusCode = http.StatusBadRequest
			auditResult = protocol.AuditResultBlocked
		} else if errors.Is(execErr, ErrUnitFileNotFound) {
			statusCode = http.StatusNotFound
		}

		msg := fmt.Sprintf("更新启动文件 %s 失败：%v", unit, execErr)
		detail := msg
		if res.BackupPath != "" {
			detail += " | 备份：" + res.BackupPath
		}
		if res.Output != "" {
			detail += " | 输出：" + truncateString(res.Output, 512)
		}

		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       s.now().UTC(),
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      "systemd",
			TargetLabel:     unit,
			Action:          "systemd_unit_file_update",
			Result:          auditResult,
			Detail:          detail,
			ViaConfirmation: true,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write failed unit-file audit log: %v", err))
			return
		}

		writeJSON(w, statusCode, protocol.UpdateSystemdUnitFileResponse{
			OK:         false,
			Unit:       unit,
			Path:       res.Path,
			BackupPath: res.BackupPath,
			Reloaded:   res.Reloaded,
			Restarted:  res.Restarted,
			Message:    msg,
			Output:     res.Output,
			AuditLog:   auditEntry,
		})
		return
	}

	msg := fmt.Sprintf("已更新 %s 启动文件（写入：%s，备份：%s，daemon-reload=%t，restart=%t）。",
		unit, res.Path, res.BackupPath, res.Reloaded, res.Restarted)
	if reason := strings.TrimSpace(req.Reason); reason != "" {
		msg += " 原因：" + reason
	}

	auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		CreatedAt:       s.now().UTC(),
		Actor:           actor,
		HostID:          host.ID,
		TargetType:      "systemd",
		TargetLabel:     unit,
		Action:          "systemd_unit_file_update",
		Result:          protocol.AuditResultSuccess,
		Detail:          msg,
		ViaConfirmation: true,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("write unit-file audit log failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, protocol.UpdateSystemdUnitFileResponse{
		OK:         true,
		Unit:       unit,
		Path:       res.Path,
		BackupPath: res.BackupPath,
		Reloaded:   res.Reloaded,
		Restarted:  res.Restarted,
		Message:    msg,
		Output:     res.Output,
		AuditLog:   auditEntry,
	})
}

func (s *Server) handleListPlugins(w http.ResponseWriter, r *http.Request) {
	plugins, err := s.store.ListPlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list plugins failed: %v", err))
		return
	}
	if plugins == nil {
		plugins = []protocol.PluginConfig{}
	}
	for i := range plugins {
		if rp, ok := GetRegisteredPlugin(plugins[i].ID); ok {
			m := rp.Manifest()
			if plugins[i].Scope == "" && m.Scope != "" {
				plugins[i].Scope = string(m.Scope)
			}
			if plugins[i].Author == "" && m.Author != "" {
				plugins[i].Author = m.Author
			}
			if plugins[i].Version == "" && m.Version != "" {
				plugins[i].Version = m.Version
			}
		}
	}
	writeJSON(w, http.StatusOK, plugins)
}

func (s *Server) handlePatchPlugin(w http.ResponseWriter, r *http.Request) {
	pluginID := strings.TrimSpace(r.PathValue("id"))
	var req protocol.PatchPluginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled boolean field is required")
		return
	}

	if pluginID == onePanelPluginID {
		release, ok := s.onePanelDispatch.beginToggle()
		if !ok {
			writeError(w, http.StatusConflict, "1Panel 正在提交操作或更改开关，请核对状态后重试。")
			return
		}
		defer release()
	}
	updated, err := s.store.SetPluginEnabled(r.Context(), pluginID, *req.Enabled, req.Actor, s.now().UTC())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "plugin not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("update plugin failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.URL.Query().Get("hostId"))
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}

	logs, err := s.store.ListAuditLogs(r.Context(), hostID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list audit logs failed: %v", err))
		return
	}
	if logs == nil {
		logs = []protocol.AuditLogEntry{}
	}
	writeJSON(w, http.StatusOK, logs)
}

func (s *Server) handleListServices(w http.ResponseWriter, r *http.Request) {
	payload, err := s.store.ListServices(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list services failed: %v", err))
		return
	}
	if payload.Projects == nil {
		payload.Projects = []protocol.Project{}
	}
	if payload.Services == nil {
		payload.Services = []protocol.BusinessService{}
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleListDomains(w http.ResponseWriter, r *http.Request) {
	payload, err := s.store.ListDomains(r.Context(), s.now().UTC())
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("list domains failed: %v", err))
		return
	}
	if payload.Domains == nil {
		payload.Domains = []protocol.RegisteredDomain{}
	}
	if payload.Endpoints == nil {
		payload.Endpoints = []protocol.HostnameEndpoint{}
	}
	writeJSON(w, http.StatusOK, payload)
}

// ============================================================================
// Middleware & JSON Helpers
// ============================================================================

// pathSafetyMiddleware intercepts traversal attempts (e.g. ..%2F..%2Fetc%2Fpasswd)
// on unit/docker/install routes before http.ServeMux can normalize/redirect them,
// always returning HTTP 400 Bad Request.
func (s *Server) pathSafetyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawCandidates := []string{r.URL.EscapedPath(), r.URL.RawPath, r.URL.Path, r.RequestURI}
		for _, candidate := range rawCandidates {
			isSystemd := strings.Contains(candidate, "/systemd/")
			isDocker := strings.Contains(candidate, "/docker/")
			isInstall := strings.Contains(candidate, "/install/")
			if !isSystemd && !isDocker && !isInstall {
				continue
			}
			// Check path portion only (strip query string so query validators handle ?project=.. cleanly).
			pathPart := candidate
			if q := strings.IndexByte(pathPart, '?'); q >= 0 {
				pathPart = pathPart[:q]
			}
			lower := strings.ToLower(pathPart)
			if strings.Contains(lower, "..") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.Contains(lower, "\\") {
				writeError(w, http.StatusBadRequest, "invalid target name: path traversal rejected")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(s.cfg.CORSAllowedOrigins))
	allowAll := false
	for _, o := range s.cfg.CORSAllowedOrigins {
		if o == "*" {
			allowAll = true
		}
		allowed[o] = struct{}{}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			if _, ok := allowed[origin]; ok || allowAll {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-OHP-Admin-Key, X-Probe-Host-Id, X-Probe-Cred-Id")
				w.Header().Set("Access-Control-Max-Age", "600")
			}
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("empty request body")
	}
	limited := http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	dec := json.NewDecoder(limited)
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON payload: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": msg,
	})
}
