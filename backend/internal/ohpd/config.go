// Package ohpd implements the One-Host Pilot (OH Pilot) microkernel control-plane
// server, probe ingestion pipeline, freshness state machine, anomaly engine,
// and REST API.
package ohpd

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// Version is the control-plane binary version reported by /api/v1/health.
	Version = "0.4.0"

	DefaultListenAddr          = "127.0.0.1:18080"
	DefaultStaleThreshold      = 120 * time.Second
	DefaultDisconnectThreshold = 180 * time.Second
	DefaultCertSweepInterval   = 6 * time.Hour
	DefaultReportIntervalSec   = 15
	DefaultMetricRetentionDays = 30
	DefaultMetricPruneInterval = 1 * time.Hour
	DefaultSessionTTL          = 168 * time.Hour // 7 days
	DefaultMasterSSHPubkeyPath = "/etc/ohp/ssh/ohp_ed25519.pub"
	DefaultMasterSSHKeyPath    = "/etc/ohp/ssh/ohp_ed25519"
	DefaultMasterSSHKnownHosts = "/etc/ohp/ssh/known_hosts"
	DefaultLocalHostID         = "host-ubuntu-main"
	DefaultDistDir             = "/var/lib/ohp/dist"
	DefaultInstallScriptPath   = "/programs/one-host-pilot/deploy/install-probe.sh"
	DefaultInternalMCPURL      = "http://ohp-api:18090/api/v1/mcp"
	DefaultUpdateCheckURL      = "https://api.github.com/repos/ZhuAndiliba/one-host-pilot/releases/latest"
)

// Config holds runtime settings for ohpd.
type Config struct {
	DatabaseURL           string
	SecretKeyHex          string
	AdminKey              string
	SessionTTL            time.Duration
	ListenAddr            string
	ProbeListenAddr       string
	StaleThreshold        time.Duration
	DisconnectThreshold   time.Duration
	SweepInterval         time.Duration
	MetricRetentionDays   int
	MetricPruneInterval   time.Duration
	CertSweepInterval     time.Duration
	ReportIntervalSec     int
	CORSAllowedOrigins    []string
	MasterSSHPubkeyPath   string
	MasterSSHKeyPath      string
	MasterSSHKnownHosts   string
	LocalHostID           string
	DisableLocalExec      bool
	DefaultProbeServerURL string
	DistDir               string
	InstallScriptPath     string
	ClaudeRunnerURL       string
	ClaudeRunnerSecret    string
	InternalMCPURL        string
	UpdateCheckURL        string
	UpdateCheckDisabled   bool
}

// IsLocalHostDisabled reports whether an OHP_LOCAL_HOST_ID value explicitly
// disables direct local execution (container mode), e.g. "none", "disabled", or "-".
func IsLocalHostDisabled(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "none", "disabled", "-":
		return true
	default:
		return false
	}
}

// DefaultConfig returns a Config populated with production-safe defaults.
func DefaultConfig() Config {
	return Config{
		ListenAddr:          DefaultListenAddr,
		SessionTTL:          DefaultSessionTTL,
		StaleThreshold:      DefaultStaleThreshold,
		DisconnectThreshold: DefaultDisconnectThreshold,
		SweepInterval:       10 * time.Second,
		MetricRetentionDays: DefaultMetricRetentionDays,
		MetricPruneInterval: DefaultMetricPruneInterval,
		CertSweepInterval:   DefaultCertSweepInterval,
		ReportIntervalSec:   DefaultReportIntervalSec,
		CORSAllowedOrigins: []string{
			"http://localhost:19113",
			"http://127.0.0.1:19113",
			"http://localhost:5173",
			"http://127.0.0.1:5173",
		},
		MasterSSHPubkeyPath: DefaultMasterSSHPubkeyPath,
		MasterSSHKeyPath:    DefaultMasterSSHKeyPath,
		MasterSSHKnownHosts: DefaultMasterSSHKnownHosts,
		LocalHostID:         DefaultLocalHostID,
		DistDir:             DefaultDistDir,
		InstallScriptPath:   DefaultInstallScriptPath,
		InternalMCPURL:      DefaultInternalMCPURL,
		UpdateCheckURL:      DefaultUpdateCheckURL,
	}
}

// LoadConfigFromEnv loads ohpd configuration from environment variables.
//
// Supported variables:
//   - OHP_DATABASE_URL
//   - OHP_LISTEN_ADDR (default 127.0.0.1:18080)
//   - OHP_STALE_THRESHOLD_SEC or OHP_STALE_THRESHOLD (default 120s)
//   - OHP_DISCONNECT_THRESHOLD_SEC or OHP_DISCONNECT_THRESHOLD (default 180s)
//   - OHP_SWEEP_INTERVAL_SEC or OHP_SWEEP_INTERVAL (auto-derived if unset)
//   - OHP_METRIC_RETENTION_DAYS (default 30; 0 disables automatic pruning)
//   - OHP_METRIC_PRUNE_INTERVAL_SEC or OHP_METRIC_PRUNE_INTERVAL (default 1h)
//   - OHP_REPORT_INTERVAL_SEC (default 15)
//   - OHP_CORS_ORIGINS (comma-separated, default http://localhost:19113,http://127.0.0.1:19113,http://localhost:5173,http://127.0.0.1:5173)
func LoadConfigFromEnv() (Config, error) {
	cfg := DefaultConfig()

	cfg.DatabaseURL = strings.TrimSpace(os.Getenv("OHP_DATABASE_URL"))
	cfg.SecretKeyHex = strings.TrimSpace(os.Getenv("OHP_SECRET_KEY"))
	cfg.AdminKey = strings.TrimSpace(os.Getenv("OHP_ADMIN_KEY"))
	cfg.ProbeListenAddr = strings.TrimSpace(os.Getenv("OHP_PROBE_LISTEN_ADDR"))
	if v := strings.TrimSpace(os.Getenv("OHP_SESSION_TTL_HOURS")); v != "" {
		hours, err := strconv.Atoi(v)
		if err != nil || hours <= 0 {
			return cfg, fmt.Errorf("invalid OHP_SESSION_TTL_HOURS=%q", v)
		}
		cfg.SessionTTL = time.Duration(hours) * time.Hour
	}
	if v := strings.TrimSpace(os.Getenv("OHP_MASTER_SSH_PUBKEY_PATH")); v != "" {
		cfg.MasterSSHPubkeyPath = v
	}
	if v := strings.TrimSpace(os.Getenv("OHP_MASTER_SSH_KEY_PATH")); v != "" {
		cfg.MasterSSHKeyPath = v
	}
	if v := strings.TrimSpace(os.Getenv("OHP_MASTER_SSH_KNOWN_HOSTS")); v != "" {
		cfg.MasterSSHKnownHosts = v
	}
	if v, ok := os.LookupEnv("OHP_LOCAL_HOST_ID"); ok {
		trimmed := strings.TrimSpace(v)
		if IsLocalHostDisabled(trimmed) {
			cfg.LocalHostID = ""
			cfg.DisableLocalExec = true
		} else if trimmed != "" {
			cfg.LocalHostID = trimmed
			cfg.DisableLocalExec = false
		}
	}
	if v := strings.TrimSpace(os.Getenv("OHP_DEFAULT_PROBE_SERVER_URL")); v != "" {
		cfg.DefaultProbeServerURL = v
	}
	if v := strings.TrimSpace(os.Getenv("OHP_DIST_DIR")); v != "" {
		cfg.DistDir = v
	}
	if v := strings.TrimSpace(os.Getenv("OHP_INSTALL_SCRIPT_PATH")); v != "" {
		cfg.InstallScriptPath = v
	}
	if v := strings.TrimSpace(os.Getenv("OHP_CLAUDE_RUNNER_URL")); v != "" {
		cfg.ClaudeRunnerURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv("OHP_CLAUDE_RUNNER_SECRET")); v != "" {
		cfg.ClaudeRunnerSecret = v
	}
	if v := strings.TrimSpace(os.Getenv("OHP_INTERNAL_MCP_URL")); v != "" {
		cfg.InternalMCPURL = v
	}
	if v := strings.TrimSpace(os.Getenv("OHP_UPDATE_CHECK_URL")); v != "" {
		cfg.UpdateCheckURL = v
	}
	if v := strings.TrimSpace(os.Getenv("OHP_UPDATE_CHECK_DISABLED")); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			cfg.UpdateCheckDisabled = true
		}
	}
	if v := strings.TrimSpace(os.Getenv("OHP_LISTEN_ADDR")); v != "" {
		cfg.ListenAddr = v
	}

	if d, ok, err := parseDurationEnv("OHP_STALE_THRESHOLD_SEC", "OHP_STALE_THRESHOLD"); err != nil {
		return cfg, err
	} else if ok {
		cfg.StaleThreshold = d
	}

	if d, ok, err := parseDurationEnv("OHP_DISCONNECT_THRESHOLD_SEC", "OHP_DISCONNECT_THRESHOLD"); err != nil {
		return cfg, err
	} else if ok {
		cfg.DisconnectThreshold = d
	}

	if d, ok, err := parseDurationEnv("OHP_SWEEP_INTERVAL_SEC", "OHP_SWEEP_INTERVAL"); err != nil {
		return cfg, err
	} else if ok {
		cfg.SweepInterval = d
	} else {
		cfg.SweepInterval = deriveSweepInterval(cfg.DisconnectThreshold)
	}

	if v := strings.TrimSpace(os.Getenv("OHP_METRIC_RETENTION_DAYS")); v != "" {
		days, err := strconv.Atoi(v)
		if err != nil || days < 0 {
			return cfg, fmt.Errorf("invalid OHP_METRIC_RETENTION_DAYS=%q", v)
		}
		cfg.MetricRetentionDays = days
	}

	if d, ok, err := parseDurationEnv("OHP_METRIC_PRUNE_INTERVAL_SEC", "OHP_METRIC_PRUNE_INTERVAL"); err != nil {
		return cfg, err
	} else if ok {
		cfg.MetricPruneInterval = d
	}

	if d, ok, err := parseDurationEnv("OHP_CERT_SWEEP_INTERVAL_SEC", "OHP_CERT_SWEEP_INTERVAL"); err != nil {
		return cfg, err
	} else if ok {
		cfg.CertSweepInterval = d
	} else if cfg.CertSweepInterval <= 0 {
		cfg.CertSweepInterval = DefaultCertSweepInterval
	}

	if v := strings.TrimSpace(os.Getenv("OHP_REPORT_INTERVAL_SEC")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("invalid OHP_REPORT_INTERVAL_SEC=%q", v)
		}
		cfg.ReportIntervalSec = n
	}

	if v := strings.TrimSpace(os.Getenv("OHP_CORS_ORIGINS")); v != "" {
		var origins []string
		for _, part := range strings.Split(v, ",") {
			if p := strings.TrimSpace(part); p != "" {
				origins = append(origins, p)
			}
		}
		if len(origins) > 0 {
			cfg.CORSAllowedOrigins = origins
		}
	}

	return cfg, nil
}

func deriveSweepInterval(disconnectThreshold time.Duration) time.Duration {
	if disconnectThreshold <= 0 {
		return 10 * time.Second
	}
	interval := disconnectThreshold / 4
	if interval > 10*time.Second {
		interval = 10 * time.Second
	}
	if interval < 200*time.Millisecond {
		interval = 200 * time.Millisecond
	}
	return interval
}

func parseDurationEnv(secKey, durKey string) (time.Duration, bool, error) {
	if raw := strings.TrimSpace(os.Getenv(secKey)); raw != "" {
		d, err := parseDurationOrSeconds(raw)
		if err != nil {
			return 0, false, fmt.Errorf("invalid %s=%q: %w", secKey, raw, err)
		}
		return d, true, nil
	}
	if raw := strings.TrimSpace(os.Getenv(durKey)); raw != "" {
		d, err := parseDurationOrSeconds(raw)
		if err != nil {
			return 0, false, fmt.Errorf("invalid %s=%q: %w", durKey, raw, err)
		}
		return d, true, nil
	}
	return 0, false, nil
}

func parseDurationOrSeconds(raw string) (time.Duration, error) {
	if secs, err := strconv.ParseFloat(raw, 64); err == nil {
		if secs <= 0 {
			return 0, fmt.Errorf("must be positive")
		}
		return time.Duration(secs * float64(time.Second)), nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("must be positive")
	}
	return d, nil
}
