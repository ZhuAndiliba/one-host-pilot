// Command ohpd runs the One-Host Pilot (OH Pilot) control-plane server and
// host credential registration CLI.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"one-host-pilot/backend/internal/db"
	"one-host-pilot/backend/internal/ohpd"
	"one-host-pilot/backend/internal/protocol"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "register-host":
			if err := runRegisterHost(os.Args[2:]); err != nil {
				fmt.Fprintf(os.Stderr, "ohpd register-host: %v\n", err)
				os.Exit(1)
			}
			return
		case "revoke-credential":
			if err := runRevokeCredential(os.Args[2:]); err != nil {
				fmt.Fprintf(os.Stderr, "ohpd revoke-credential: %v\n", err)
				os.Exit(1)
			}
			return
		case "version", "--version", "-version":
			fmt.Printf("ohpd %s\n", ohpd.Version)
			return
		case "serve":
			if err := runServe(os.Args[2:]); err != nil {
				fmt.Fprintf(os.Stderr, "ohpd serve: %v\n", err)
				os.Exit(1)
			}
			return
		case "help", "-h", "--help":
			printUsage()
			return
		}
	}

	if err := runServe(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "ohpd: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `ohpd %s — One-Host Pilot control-plane server

Usage:
  ohpd [serve] [--listen addr] [--database-url url]
  ohpd register-host --id <host_id> --name <name> [--hostname ...] [--region ...] [--provider ...] [--ip ...] [--os ...] [--kernel ...] [--role ...] [--actor ...]
  ohpd revoke-credential --cred-id <credential_id> [--actor ...]
  ohpd version

Environment variables:
  OHP_DATABASE_URL            PostgreSQL connection string (required)
  OHP_LISTEN_ADDR             HTTP listen address (default 127.0.0.1:18080)
  OHP_PROBE_LISTEN_ADDR       Optional secondary listen address for probe-only endpoints
  OHP_ADMIN_KEY               Single admin key protecting management APIs (empty disables auth)
  OHP_SESSION_TTL_HOURS       Signed admin session cookie TTL in hours (default 168)
  OHP_STALE_THRESHOLD_SEC     Repeated sample staleness threshold in seconds (default 120)
  OHP_DISCONNECT_THRESHOLD_SEC Heartbeat disconnect threshold in seconds (default 180)
  OHP_SWEEP_INTERVAL_SEC      Background freshness sweeper interval
  OHP_CERT_SWEEP_INTERVAL_SEC Background certificate auto-renewal sweeper interval (default 6h)
  OHP_REPORT_INTERVAL_SEC     Next report interval returned to probes (default 15)
  OHP_CORS_ORIGINS            Comma-separated allowed CORS origins
`, ohpd.Version)
}

func runServe(args []string) error {
	cfg, err := ohpd.LoadConfigFromEnv()
	if err != nil {
		return err
	}

	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.StringVar(&cfg.ListenAddr, "listen", cfg.ListenAddr, "HTTP listen address")
	fs.StringVar(&cfg.DatabaseURL, "database-url", cfg.DatabaseURL, "PostgreSQL connection URL")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return errors.New("OHP_DATABASE_URL (or --database-url) is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	store := ohpd.NewPGStore(pool)
	if fixedMsgs, expiredApprs, recErr := store.ReconcileOrphanedClaudeRuns(ctx, time.Now().UTC()); recErr != nil {
		log.Printf("ohpd warn: reconcile orphaned claude runs failed: %v", recErr)
	} else if fixedMsgs > 0 || expiredApprs > 0 {
		log.Printf("ohpd reconciled orphaned claude runs on startup (messages=%d, approvals=%d)", fixedMsgs, expiredApprs)
	}
	if fixedCerts, fixedRuns, recErr := store.ReconcileOrphanedCertificateRuns(ctx, time.Now().UTC()); recErr != nil {
		log.Printf("ohpd warn: reconcile orphaned certificate runs failed: %v", recErr)
	} else if fixedCerts > 0 || fixedRuns > 0 {
		log.Printf("ohpd reconciled orphaned certificate runs on startup (certs=%d, runs=%d)", fixedCerts, fixedRuns)
	}
	srv := ohpd.NewServer(cfg, store)
	if syncErr := srv.SyncRegisteredPlugins(ctx); syncErr != nil {
		log.Printf("ohpd warn: sync registered plugins failed: %v", syncErr)
	}
	srv.StartSweeper(ctx)
	srv.StartCertificateSweeper(ctx)

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	var probeServer *http.Server
	if addr := strings.TrimSpace(cfg.ProbeListenAddr); addr != "" && addr != strings.TrimSpace(cfg.ListenAddr) {
		probeServer = &http.Server{
			Addr:              addr,
			Handler:           srv.ProbeOnlyHandler(),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}

	errCh := make(chan error, 2)
	go func() {
		log.Printf("ohpd %s listening on %s (auth=%t stale=%s disconnect=%s sweep=%s retention=%dd)",
			ohpd.Version, cfg.ListenAddr, strings.TrimSpace(cfg.AdminKey) != "", cfg.StaleThreshold, cfg.DisconnectThreshold, cfg.SweepInterval, cfg.MetricRetentionDays)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	if probeServer != nil {
		go func() {
			log.Printf("ohpd %s probe-only listener on %s", ohpd.Version, probeServer.Addr)
			if err := probeServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("probe listener: %w", err)
			}
		}()
	}

	select {
	case err := <-errCh:
		if probeServer != nil {
			_ = probeServer.Close()
		}
		_ = httpServer.Close()
		return err
	case <-ctx.Done():
		log.Printf("ohpd shutting down...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if probeServer != nil {
			_ = probeServer.Shutdown(shutdownCtx)
		}
		shutdownErr := httpServer.Shutdown(shutdownCtx)
		srv.WaitCertificateCatchups()
		return shutdownErr
	}
}

func runRegisterHost(args []string) error {
	cfg, err := ohpd.LoadConfigFromEnv()
	if err != nil {
		return err
	}

	var req protocol.RegisterHostRequest
	fs := flag.NewFlagSet("register-host", flag.ContinueOnError)
	fs.StringVar(&cfg.DatabaseURL, "database-url", cfg.DatabaseURL, "PostgreSQL connection URL")
	fs.StringVar(&req.ID, "id", "", "Unique host identifier (required)")
	fs.StringVar(&req.Name, "name", "", "Human-readable host display name (required)")
	fs.StringVar(&req.Hostname, "hostname", "", "System hostname")
	fs.StringVar(&req.Region, "region", "", "Region or datacenter")
	fs.StringVar(&req.Provider, "provider", "", "Cloud provider or infrastructure")
	fs.StringVar(&req.IP, "ip", "", "Host IP address")
	fs.StringVar(&req.OS, "os", "", "Operating system")
	fs.StringVar(&req.Kernel, "kernel", "", "Kernel version")
	fs.StringVar(&req.Role, "role", "", "Host role")
	fs.StringVar(&req.Actor, "actor", "ohpd-cli", "Audit actor name")
	if err := fs.Parse(args); err != nil {
		return err
	}

	req.ID = strings.TrimSpace(req.ID)
	req.Name = strings.TrimSpace(req.Name)
	if req.ID == "" {
		return errors.New("--id is required")
	}
	if req.Name == "" {
		req.Name = req.ID
	}
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return errors.New("OHP_DATABASE_URL (or --database-url) is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	cred, err := ohpd.GenerateCredential(req.ID)
	if err != nil {
		return err
	}

	store := ohpd.NewPGStore(pool)
	resp, err := store.RegisterHost(ctx, req, cred, time.Now().UTC())
	if err != nil {
		return err
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(resp)
}

func runRevokeCredential(args []string) error {
	cfg, err := ohpd.LoadConfigFromEnv()
	if err != nil {
		return err
	}

	var credID, actor string
	fs := flag.NewFlagSet("revoke-credential", flag.ContinueOnError)
	fs.StringVar(&cfg.DatabaseURL, "database-url", cfg.DatabaseURL, "PostgreSQL connection URL")
	fs.StringVar(&credID, "cred-id", "", "Credential ID to revoke (required)")
	fs.StringVar(&actor, "actor", "ohpd-cli", "Audit actor name")
	if err := fs.Parse(args); err != nil {
		return err
	}

	credID = strings.TrimSpace(credID)
	if credID == "" {
		return errors.New("--cred-id is required")
	}
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return errors.New("OHP_DATABASE_URL (or --database-url) is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	store := ohpd.NewPGStore(pool)
	if err := store.RevokeCredential(ctx, credID, actor, time.Now().UTC()); err != nil {
		return err
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{
		"ok":           true,
		"credentialId": credID,
	})
}
