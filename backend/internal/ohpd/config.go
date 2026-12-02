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
	Version = "0.2.0"

	DefaultListenAddr          = "127.0.0.1:18080"
	DefaultStaleThreshold      = 120 * time.Second
	DefaultDisconnectThreshold = 180 * time.Second
	DefaultReportIntervalSec   = 15
)

// Config holds runtime settings for ohpd.
type Config struct {
	DatabaseURL         string
	SecretKeyHex        string
	ListenAddr          string
	StaleThreshold      time.Duration
	DisconnectThreshold time.Duration
	SweepInterval       time.Duration
	ReportIntervalSec   int
	CORSAllowedOrigins  []string
}

// DefaultConfig returns a Config populated with production-safe defaults.
func DefaultConfig() Config {
	return Config{
		ListenAddr:          DefaultListenAddr,
		StaleThreshold:      DefaultStaleThreshold,
		DisconnectThreshold: DefaultDisconnectThreshold,
		SweepInterval:       10 * time.Second,
		ReportIntervalSec:   DefaultReportIntervalSec,
		CORSAllowedOrigins: []string{
			"http://localhost:5173",
			"http://127.0.0.1:5173",
		},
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
//   - OHP_REPORT_INTERVAL_SEC (default 15)
//   - OHP_CORS_ORIGINS (comma-separated, default http://localhost:5173,http://127.0.0.1:5173)
func LoadConfigFromEnv() (Config, error) {
	cfg := DefaultConfig()

	cfg.DatabaseURL = strings.TrimSpace(os.Getenv("OHP_DATABASE_URL"))
	cfg.SecretKeyHex = strings.TrimSpace(os.Getenv("OHP_SECRET_KEY"))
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
