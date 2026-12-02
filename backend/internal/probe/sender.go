package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	reportEndpointPath = "/api/v1/probe/report"
	maxResponseBytes   = 64 * 1024
)

// Sender pushes ProbeReports outbound-only to ohpd via HTTP(S) POST.
// It NEVER listens on any socket and NEVER executes any command from responses.
type Sender struct {
	Client *http.Client
}

// NewSender creates an outbound-only HTTP(S) Sender with conservative timeouts.
func NewSender() *Sender {
	return &Sender{
		Client: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// SendReport posts report to <cfg.Server>/api/v1/probe/report with per-host
// authentication headers and decodes strictly protocol.ProbeReportResponse
// (ignoring any unknown response fields).
func (s *Sender) SendReport(ctx context.Context, cfg Config, report protocol.ProbeReport) (*protocol.ProbeReportResponse, error) {
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	body, err := json.Marshal(report)
	if err != nil {
		return nil, fmt.Errorf("marshal probe report: %w", err)
	}

	endpoint := strings.TrimRight(cfg.Server, "/") + reportEndpointPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ohp-probe/"+ProbeVersion)
	req.Header.Set(protocol.HeaderProbeHostID, cfg.HostID)
	req.Header.Set(protocol.HeaderProbeCredID, cfg.CredentialID)
	req.Header.Set(protocol.HeaderAuthorization, "Bearer "+cfg.Token)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("post probe report: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBytes))
		if len(msg) > 256 {
			msg = msg[:256]
		}
		return nil, fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, msg)
	}

	// Strictly unmarshal ONLY protocol-level control fields.
	// Any unknown fields are intentionally ignored (Zero Remote Execution).
	var parsed protocol.ProbeReportResponse
	if len(bytes.TrimSpace(respBytes)) > 0 {
		if err := json.Unmarshal(respBytes, &parsed); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}
	}
	return &parsed, nil
}
