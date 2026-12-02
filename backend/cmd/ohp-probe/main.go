// Command ohp-probe is the low-privilege, read-only, outbound-only host
// telemetry agent for One-Host Pilot (OH Pilot).
//
// Security boundaries:
//   - 100% Go standard library (zero external dependencies).
//   - Never opens any TCP/UDP listening port.
//   - Never executes commands from server responses.
//   - Strictly read-only on the host.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"one-host-pilot/backend/internal/probe"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	log.SetPrefix("ohp-probe: ")

	cfg, err := probe.ParseConfig(os.Args[1:], os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ohp-probe configuration error: %v\n", err)
		os.Exit(2)
	}

	if cfg.ShowVersion {
		fmt.Printf("ohp-probe %s\n", probe.ProbeVersion)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	collector := probe.NewCollector(cfg.HostID, cfg.CredentialID, cfg.SampleWindow)

	if cfg.DryRun {
		report := collector.Collect(ctx)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintf(os.Stderr, "encode dry-run json: %v\n", err)
			os.Exit(1)
		}
		return
	}

	sender := probe.NewSender()

	if cfg.Once {
		report := collector.Collect(ctx)
		resp, err := sender.SendReport(ctx, cfg, report)
		if err != nil {
			log.Printf("report failed: %v", err)
			os.Exit(1)
		}
		log.Printf("report accepted host=%s seq=%d status=%s digest=%s",
			report.HostID, report.Seq, resp.ProbeStatus, shortDigest(report.PayloadDigest))
		return
	}

	// Outbound-only reporting loop (no listening sockets).
	interval := cfg.Interval
	log.Printf("starting outbound-only probe v%s host=%s cred=%s server=%s interval=%s",
		probe.ProbeVersion, cfg.HostID, cfg.CredentialID, cfg.Server, interval)

	for {
		report := collector.Collect(ctx)
		resp, err := sender.SendReport(ctx, cfg, report)
		if err != nil {
			log.Printf("report seq=%d failed: %v", report.Seq, err)
		} else {
			log.Printf("report seq=%d ok=%v status=%s digest=%s",
				report.Seq, resp.OK, resp.ProbeStatus, shortDigest(report.PayloadDigest))
			if resp.NextIntervalSec >= 5 && resp.NextIntervalSec <= 300 {
				interval = time.Duration(resp.NextIntervalSec) * time.Second
			} else {
				interval = cfg.Interval
			}
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			log.Printf("shutting down cleanly")
			return
		case <-timer.C:
		}
	}
}

func shortDigest(d string) string {
	if len(d) > 19 {
		return d[:19]
	}
	return d
}
