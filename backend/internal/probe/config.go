// Package probe implements the read-only, outbound-only host telemetry probe
// for One-Host Pilot (OH Pilot).
//
// Security invariants:
//   - 100% Go standard library (zero third-party dependencies).
//   - Strictly read-only on the host.
//   - Outbound-only HTTP(S) POST; NEVER opens any listening socket.
//   - NEVER executes commands or evaluates instructions from server responses.
package probe

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// ProbeVersion is reported in every ProbeReport.
	ProbeVersion = "0.3.3"

	// DefaultInterval is the default reporting interval in daemon mode.
	DefaultInterval = 15 * time.Second

	// DefaultSampleWindow is the short delta window used for --once / --dry-run
	// and initial priming when no prior CPU/network counters exist.
	DefaultSampleWindow = 500 * time.Millisecond
)

// Config holds runtime configuration for ohp-probe.
type Config struct {
	Server       string
	HostID       string
	CredentialID string
	Token        string
	ConfigPath   string
	Interval     time.Duration
	SampleWindow time.Duration
	Once         bool
	DryRun       bool
	ShowVersion  bool
}

// ParseConfig resolves configuration with precedence:
// CLI flags > process environment > --config env file > defaults.
func ParseConfig(args []string, getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}

	// First pass: find --config if provided in CLI args so we can load the file
	// before applying env vars and CLI flag overrides.
	cfgPath := strings.TrimSpace(getenv("OHP_CONFIG"))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--config" || arg == "-config" {
			if i+1 < len(args) {
				cfgPath = strings.TrimSpace(args[i+1])
			}
		} else if strings.HasPrefix(arg, "--config=") {
			cfgPath = strings.TrimSpace(strings.TrimPrefix(arg, "--config="))
		} else if strings.HasPrefix(arg, "-config=") {
			cfgPath = strings.TrimSpace(strings.TrimPrefix(arg, "-config="))
		}
	}

	fileVars := map[string]string{}
	if cfgPath != "" {
		parsed, err := loadEnvFile(cfgPath)
		if err != nil {
			return Config{}, fmt.Errorf("load config %q: %w", cfgPath, err)
		}
		fileVars = parsed
	}

	lookup := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(getenv(k)); v != "" {
				return v
			}
		}
		for _, k := range keys {
			if v := strings.TrimSpace(fileVars[k]); v != "" {
				return v
			}
		}
		return ""
	}

	cfg := Config{
		Server:       lookup("OHP_SERVER", "OHP_SERVER_URL"),
		HostID:       lookup("OHP_HOST_ID"),
		CredentialID: lookup("OHP_CRED_ID", "OHP_CREDENTIAL_ID"),
		Token:        lookup("OHP_TOKEN", "OHP_PROBE_TOKEN"),
		ConfigPath:   cfgPath,
		Interval:     DefaultInterval,
		SampleWindow: DefaultSampleWindow,
	}

	if iv := lookup("OHP_INTERVAL"); iv != "" {
		if d, err := parseDurationOrSeconds(iv); err == nil && d > 0 {
			cfg.Interval = d
		}
	}

	fs := flag.NewFlagSet("ohp-probe", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	fs.StringVar(&cfg.Server, "server", cfg.Server, "Control-plane base URL (e.g. https://ohpd.example.com)")
	fs.StringVar(&cfg.HostID, "host-id", cfg.HostID, "Registered host ID")
	fs.StringVar(&cfg.CredentialID, "cred-id", cfg.CredentialID, "Per-host probe credential ID")
	fs.StringVar(&cfg.Token, "token", cfg.Token, "Per-host bearer token")
	fs.StringVar(&cfg.ConfigPath, "config", cfg.ConfigPath, "Path to probe env config file (e.g. /etc/ohp/probe.env)")
	fs.DurationVar(&cfg.Interval, "interval", cfg.Interval, "Report interval (e.g. 15s)")
	fs.BoolVar(&cfg.Once, "once", false, "Collect and send one report, then exit")
	fs.BoolVar(&cfg.DryRun, "dry-run", false, "Collect and print JSON report to stdout without sending")
	fs.BoolVar(&cfg.ShowVersion, "version", false, "Print version and exit")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}

	cfg.Server = strings.TrimRight(strings.TrimSpace(cfg.Server), "/")
	cfg.HostID = strings.TrimSpace(cfg.HostID)
	cfg.CredentialID = strings.TrimSpace(cfg.CredentialID)
	cfg.Token = strings.TrimSpace(cfg.Token)

	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}

	if cfg.ShowVersion {
		return cfg, nil
	}

	if cfg.DryRun {
		if cfg.HostID == "" {
			if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
				cfg.HostID = strings.TrimSpace(hn)
			} else {
				cfg.HostID = "local-dry-run"
			}
		}
		if cfg.CredentialID == "" {
			cfg.CredentialID = "dry-run"
		}
		return cfg, nil
	}

	var missing []string
	if cfg.Server == "" {
		missing = append(missing, "--server / OHP_SERVER")
	}
	if cfg.HostID == "" {
		missing = append(missing, "--host-id / OHP_HOST_ID")
	}
	if cfg.CredentialID == "" {
		missing = append(missing, "--cred-id / OHP_CRED_ID")
	}
	if cfg.Token == "" {
		missing = append(missing, "--token / OHP_TOKEN")
	}
	if len(missing) > 0 {
		return Config{}, errors.New("missing required configuration: " + strings.Join(missing, ", "))
	}

	return cfg, nil
}

func loadEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	vars := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		vars[key] = val
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return vars, nil
}

func parseDurationOrSeconds(raw string) (time.Duration, error) {
	if d, err := time.ParseDuration(raw); err == nil {
		return d, nil
	}
	sec, err := strconv.Atoi(raw)
	if err != nil {
		return 0, err
	}
	return time.Duration(sec) * time.Second, nil
}
