package ohpd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"one-host-pilot/backend/internal/protocol"
)

// PGStore implements Store backed by PostgreSQL via pgxpool.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore returns a new PostgreSQL-backed Store.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Ping verifies database connectivity.
func (s *PGStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// RegisterHost inserts or upserts a host, stores only the SHA-256 hash of the
// newly minted per-host credential, and appends an audit log entry atomically.
func (s *PGStore) RegisterHost(
	ctx context.Context,
	req protocol.RegisterHostRequest,
	cred GeneratedCredential,
	now time.Time,
) (protocol.RegisterHostResponse, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.RegisterHostResponse{}, fmt.Errorf("begin register host tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	hostname := strings.TrimSpace(req.Hostname)
	if hostname == "" {
		hostname = req.ID
	}
	osName := strings.TrimSpace(req.OS)
	if osName == "" {
		osName = "待探针上报"
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO hosts (
			id, name, hostname, region, provider, os, kernel, ip, role,
			probe_status, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9,
			'disconnected', $10, $10
		)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			hostname = CASE WHEN EXCLUDED.hostname <> '' THEN EXCLUDED.hostname ELSE hosts.hostname END,
			region = CASE WHEN EXCLUDED.region <> '' THEN EXCLUDED.region ELSE hosts.region END,
			provider = CASE WHEN EXCLUDED.provider <> '' THEN EXCLUDED.provider ELSE hosts.provider END,
			os = CASE WHEN EXCLUDED.os <> '' AND EXCLUDED.os <> '待探针上报' THEN EXCLUDED.os ELSE hosts.os END,
			kernel = CASE WHEN EXCLUDED.kernel <> '' THEN EXCLUDED.kernel ELSE hosts.kernel END,
			ip = CASE WHEN EXCLUDED.ip <> '' THEN EXCLUDED.ip ELSE hosts.ip END,
			role = CASE WHEN EXCLUDED.role <> '' THEN EXCLUDED.role ELSE hosts.role END,
			updated_at = EXCLUDED.updated_at
	`,
		req.ID, req.Name, hostname, req.Region, req.Provider, osName, req.Kernel, req.IP, req.Role, now.UTC(),
	)
	if err != nil {
		return protocol.RegisterHostResponse{}, fmt.Errorf("upsert host: %w", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO host_credentials (credential_id, host_id, token_hash, label, created_at)
		VALUES ($1, $2, $3, '初始凭据', $4)
	`, cred.CredentialID, req.ID, cred.TokenHash, now.UTC())
	if err != nil {
		return protocol.RegisterHostResponse{}, fmt.Errorf("insert host credential: %w", err)
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "ohpd-cli"
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_logs (
			id, created_at, actor, host_id, target_type, target_label,
			action, result, detail, via_confirmation
		) VALUES ($1, $2, $3, $4, 'host', $5, 'register_host', 'success', $6, FALSE)
	`,
		NewID("aud"),
		now.UTC(),
		actor,
		req.ID,
		fmt.Sprintf("%s (%s)", req.Name, req.ID),
		fmt.Sprintf("已注册受管主机并签发独立只读探针凭据 %s（仅持久化 SHA-256 哈希）。", cred.CredentialID),
	)
	if err != nil {
		return protocol.RegisterHostResponse{}, fmt.Errorf("insert register audit log: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.RegisterHostResponse{}, fmt.Errorf("commit register host: %w", err)
	}

	return protocol.RegisterHostResponse{
		HostID:       req.ID,
		Name:         req.Name,
		CredentialID: cred.CredentialID,
		Token:        cred.Token,
	}, nil
}

// AuthenticateProbe verifies (host_id, credential_id, bearer token) against the
// SHA-256 token_hash stored in host_credentials, rejecting missing, mismatched,
// or revoked credentials.
func (s *PGStore) AuthenticateProbe(ctx context.Context, hostID, credID, bearerToken string, now time.Time) error {
	var storedHash string
	var revokedAt *time.Time

	err := s.pool.QueryRow(ctx, `
		SELECT token_hash, revoked_at
		FROM host_credentials
		WHERE credential_id = $1 AND host_id = $2
	`, credID, hostID).Scan(&storedHash, &revokedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnauthorized
		}
		return fmt.Errorf("query credential: %w", err)
	}

	if revokedAt != nil {
		return ErrUnauthorized
	}

	if !VerifyTokenHash(storedHash, bearerToken) {
		return ErrUnauthorized
	}

	_, _ = s.pool.Exec(ctx, `
		UPDATE host_credentials SET last_used_at = $1 WHERE credential_id = $2
	`, now.UTC(), credID)

	return nil
}

// RevokeCredential marks a credential revoked and writes an audit log entry.
func (s *PGStore) RevokeCredential(ctx context.Context, credID, actor string, now time.Time) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin revoke tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var hostID string
	err = tx.QueryRow(ctx, `
		UPDATE host_credentials
		SET revoked_at = COALESCE(revoked_at, $1)
		WHERE credential_id = $2
		RETURNING host_id
	`, now.UTC(), credID).Scan(&hostID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("revoke credential: %w", err)
	}

	if strings.TrimSpace(actor) == "" {
		actor = "admin"
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_logs (
			id, created_at, actor, host_id, target_type, target_label,
			action, result, detail, via_confirmation
		) VALUES ($1, $2, $3, $4, 'host', $5, 'credential_revoke', 'success', $6, TRUE)
	`,
		NewID("aud"),
		now.UTC(),
		actor,
		hostID,
		credID,
		fmt.Sprintf("已吊销主机 %s 的只读探针凭据 %s。", hostID, credID),
	)
	if err != nil {
		return fmt.Errorf("insert revoke audit log: %w", err)
	}

	return tx.Commit(ctx)
}

// IngestProbeReport persists metrics, inventory, freshness transition, and anomalies
// atomically while enforcing all three semantic iron rules.
func (s *PGStore) IngestProbeReport(ctx context.Context, params IngestReportParams) (IngestReportResult, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return IngestReportResult{}, fmt.Errorf("begin ingest tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prevStatusRaw string
	var prevLastChanged *time.Time
	var prevDigest string
	err = tx.QueryRow(ctx, `
		SELECT probe_status, last_sample_changed_at, last_payload_digest
		FROM hosts
		WHERE id = $1
		FOR UPDATE
	`, params.HostID).Scan(&prevStatusRaw, &prevLastChanged, &prevDigest)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return IngestReportResult{}, ErrNotFound
		}
		return IngestReportResult{}, fmt.Errorf("lock host for ingest: %w", err)
	}

	now := params.ReceivedAt.UTC()
	newLastChanged, isRepeated, probeStatus := ComputeFreshnessTransition(
		prevLastChanged,
		prevDigest,
		params.Digest,
		now,
		params.StaleThreshold,
	)

	var metaHostname, metaOS, metaKernel, metaIP string
	if params.Report.HostMeta != nil {
		metaHostname = strings.TrimSpace(params.Report.HostMeta.Hostname)
		metaOS = strings.TrimSpace(params.Report.HostMeta.OS)
		metaKernel = strings.TrimSpace(params.Report.HostMeta.Kernel)
		metaIP = strings.TrimSpace(params.Report.HostMeta.IP)
	}

	_, err = tx.Exec(ctx, `
		UPDATE hosts SET
			hostname = CASE WHEN $2 <> '' THEN $2 ELSE hostname END,
			os = CASE WHEN $3 <> '' THEN $3 ELSE os END,
			kernel = CASE WHEN $4 <> '' THEN $4 ELSE kernel END,
			ip = CASE WHEN $5 <> '' THEN $5 ELSE ip END,
			probe_status = $6,
			last_sample_at = $7,
			last_sample_changed_at = $8,
			last_payload_digest = $9,
			is_repeated_sample = $10,
			probe_version = CASE WHEN $11 <> '' THEN $11 ELSE probe_version END,
			boot_id = CASE WHEN $12 <> '' THEN $12 ELSE boot_id END,
			last_seq = CASE WHEN $13 > 0 THEN $13 ELSE last_seq END,
			updated_at = $7
		WHERE id = $1
	`,
		params.HostID,
		metaHostname, metaOS, metaKernel, metaIP,
		string(probeStatus),
		now,
		newLastChanged.UTC(),
		params.Digest,
		isRepeated,
		params.Report.ProbeVersion,
		params.Report.BootID,
		params.Report.Seq,
	)
	if err != nil {
		return IngestReportResult{}, fmt.Errorf("update host freshness: %w", err)
	}

	collectedAt := params.Report.CollectedAt.UTC()
	if collectedAt.IsZero() {
		collectedAt = now
	}

	m := params.Report.Metrics
	_, err = tx.Exec(ctx, `
		INSERT INTO host_metric_snapshots (
			host_id, collected_at, received_at, seq, boot_id, payload_digest,
			is_repeated_sample,
			cpu_pct, mem_used_gb, mem_total_gb, load1, disk_max_pct,
			net_rx_mbps, net_tx_mbps, uptime_days
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7,
			$8, $9, $10, $11, $12,
			$13, $14, $15
		)
	`,
		params.HostID, collectedAt, now, params.Report.Seq, params.Report.BootID, params.Digest,
		isRepeated,
		m.CPUPct, m.MemUsedGB, m.MemTotalGB, m.Load1, m.DiskMaxPct,
		m.NetRxMbps, m.NetTxMbps, m.UptimeDays,
	)
	if err != nil {
		return IngestReportResult{}, fmt.Errorf("insert metric snapshot: %w", err)
	}

	// Upsert inventory snapshot, preserving any omitted (nil) sections.
	disksJSON, err := marshalOptionalJSON(params.Report.Disks != nil, params.Report.Disks)
	if err != nil {
		return IngestReportResult{}, err
	}
	var systemdJSON, dockerJSON, portsJSON, fwJSON, nginxJSON, sshKeysJSON, sshPolicyJSON, collectorStatusJSON, processesJSON *string
	if params.Report.Inventory != nil {
		inv := params.Report.Inventory
		if systemdJSON, err = marshalOptionalJSON(inv.SystemdUnits != nil, inv.SystemdUnits); err != nil {
			return IngestReportResult{}, err
		}
		if dockerJSON, err = marshalOptionalJSON(inv.DockerContainers != nil, inv.DockerContainers); err != nil {
			return IngestReportResult{}, err
		}
		if portsJSON, err = marshalOptionalJSON(inv.ListeningPorts != nil, inv.ListeningPorts); err != nil {
			return IngestReportResult{}, err
		}
		if fwJSON, err = marshalOptionalJSON(inv.FirewallRules != nil, inv.FirewallRules); err != nil {
			return IngestReportResult{}, err
		}
		if nginxJSON, err = marshalOptionalJSON(inv.NginxSites != nil, inv.NginxSites); err != nil {
			return IngestReportResult{}, err
		}
		if sshKeysJSON, err = marshalOptionalJSON(inv.SSHKeys != nil, inv.SSHKeys); err != nil {
			return IngestReportResult{}, err
		}
		if sshPolicyJSON, err = marshalOptionalJSON(inv.SSHPolicy != nil, inv.SSHPolicy); err != nil {
			return IngestReportResult{}, err
		}
		if collectorStatusJSON, err = marshalOptionalJSON(inv.CollectorStatuses != nil, inv.CollectorStatuses); err != nil {
			return IngestReportResult{}, err
		}
		if processesJSON, err = marshalOptionalJSON(inv.Processes != nil, inv.Processes); err != nil {
			return IngestReportResult{}, err
		}
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO host_inventory_snapshots (
			host_id, collected_at, updated_at, payload_digest,
			disks_json, systemd_units_json, docker_containers_json,
			listening_ports_json, firewall_rules_json, nginx_sites_json,
			ssh_keys_json, ssh_policy_json, collector_status_json, processes_json
		) VALUES (
			$1, $2, $3, $4,
			COALESCE($5::jsonb, '[]'::jsonb),
			COALESCE($6::jsonb, '[]'::jsonb),
			COALESCE($7::jsonb, '[]'::jsonb),
			COALESCE($8::jsonb, '[]'::jsonb),
			COALESCE($9::jsonb, '[]'::jsonb),
			COALESCE($10::jsonb, '[]'::jsonb),
			COALESCE($11::jsonb, '[]'::jsonb),
			COALESCE($12::jsonb, '{}'::jsonb),
			COALESCE($13::jsonb, '{}'::jsonb),
			COALESCE($14::jsonb, '[]'::jsonb)
		)
		ON CONFLICT (host_id) DO UPDATE SET
			collected_at = EXCLUDED.collected_at,
			updated_at = EXCLUDED.updated_at,
			payload_digest = EXCLUDED.payload_digest,
			disks_json = CASE WHEN $5::jsonb IS NOT NULL THEN $5::jsonb ELSE host_inventory_snapshots.disks_json END,
			systemd_units_json = CASE WHEN $6::jsonb IS NOT NULL THEN $6::jsonb ELSE host_inventory_snapshots.systemd_units_json END,
			docker_containers_json = CASE WHEN $7::jsonb IS NOT NULL THEN $7::jsonb ELSE host_inventory_snapshots.docker_containers_json END,
			listening_ports_json = CASE WHEN $8::jsonb IS NOT NULL THEN $8::jsonb ELSE host_inventory_snapshots.listening_ports_json END,
			firewall_rules_json = CASE WHEN $9::jsonb IS NOT NULL THEN $9::jsonb ELSE host_inventory_snapshots.firewall_rules_json END,
			nginx_sites_json = CASE WHEN $10::jsonb IS NOT NULL THEN $10::jsonb ELSE host_inventory_snapshots.nginx_sites_json END,
			ssh_keys_json = CASE WHEN $11::jsonb IS NOT NULL THEN $11::jsonb ELSE host_inventory_snapshots.ssh_keys_json END,
			ssh_policy_json = CASE WHEN $12::jsonb IS NOT NULL THEN $12::jsonb ELSE host_inventory_snapshots.ssh_policy_json END,
			collector_status_json = CASE WHEN $13::jsonb IS NOT NULL THEN $13::jsonb ELSE host_inventory_snapshots.collector_status_json END,
			processes_json = CASE WHEN $14::jsonb IS NOT NULL THEN $14::jsonb ELSE host_inventory_snapshots.processes_json END
	`,
		params.HostID, collectedAt, now, params.Digest,
		disksJSON, systemdJSON, dockerJSON,
		portsJSON, fwJSON, nginxJSON,
		sshKeysJSON, sshPolicyJSON, collectorStatusJSON, processesJSON,
	)
	if err != nil {
		return IngestReportResult{}, fmt.Errorf("upsert inventory snapshot: %w", err)
	}

	// Upsert active anomalies detected in this sample.
	for _, cand := range params.AnomalyEval.Active {
		_, err = tx.Exec(ctx, `
			INSERT INTO host_anomalies (
				id, host_id, severity, title, brief, plugin_id,
				target_tab, target_object_id, target_label,
				detected_at, last_seen_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)
			ON CONFLICT (host_id, target_tab, target_object_id) WHERE resolved_at IS NULL
			DO UPDATE SET
				severity = EXCLUDED.severity,
				title = EXCLUDED.title,
				brief = EXCLUDED.brief,
				plugin_id = EXCLUDED.plugin_id,
				target_label = EXCLUDED.target_label,
				last_seen_at = EXCLUDED.last_seen_at
		`,
			NewID("anom"), params.HostID, string(cand.Severity), cand.Title, cand.Brief, cand.PluginID,
			cand.TargetTab, cand.TargetObjectID, cand.TargetLabel, now,
		)
		if err != nil {
			return IngestReportResult{}, fmt.Errorf("upsert anomaly %s/%s: %w", cand.TargetTab, cand.TargetObjectID, err)
		}
	}

	// Only resolve anomalies when the sample is NOT stale/repeated and we observed
	// explicit non-null healthy values (or an authoritative collector confirmed
	// status == "ok" and the object was deleted from the host).
	if !isRepeated {
		for _, target := range params.AnomalyEval.Resolved {
			_, err = tx.Exec(ctx, `
				UPDATE host_anomalies
				SET resolved_at = $1
				WHERE host_id = $2
				  AND target_tab = $3
				  AND target_object_id = $4
				  AND resolved_at IS NULL
			`, now, params.HostID, target.TargetTab, target.TargetObjectID)
			if err != nil {
				return IngestReportResult{}, fmt.Errorf("resolve anomaly %s/%s: %w", target.TargetTab, target.TargetObjectID, err)
			}
		}
		for tab, observedIDs := range params.AnomalyEval.AuthoritativeObserved {
			if observedIDs == nil {
				observedIDs = []string{}
			}
			_, err = tx.Exec(ctx, `
				UPDATE host_anomalies
				SET resolved_at = $1
				WHERE host_id = $2
				  AND target_tab = $3
				  AND resolved_at IS NULL
				  AND NOT (target_object_id = ANY($4::text[]))
			`, now, params.HostID, tab, observedIDs)
			if err != nil {
				return IngestReportResult{}, fmt.Errorf("resolve orphaned anomalies %s: %w", tab, err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return IngestReportResult{}, fmt.Errorf("commit ingest: %w", err)
	}

	return IngestReportResult{
		ProbeStatus:         probeStatus,
		PreviousProbeStatus: protocol.ProbeStatus(prevStatusRaw),
		IsRepeatedSample:    isRepeated,
		LastSampleAt:        now,
		LastSampleChangedAt: newLastChanged,
	}, nil
}

// SweepDisconnectedHosts enforces the third semantic iron rule (断联 != 故障恢复):
// marks hosts past disconnectThreshold as disconnected, freezes their last
// snapshots, and preserves all unresolved anomalies with persisted_before_disconnect = TRUE.
func (s *PGStore) SweepDisconnectedHosts(ctx context.Context, now time.Time, disconnectThreshold time.Duration) (int, error) {
	cutoff := now.UTC().Add(-disconnectThreshold)
	var count int
	err := s.pool.QueryRow(ctx, `
		WITH newly_disconnected AS (
			UPDATE hosts
			SET probe_status = 'disconnected',
			    updated_at = $1
			WHERE probe_status <> 'disconnected'
			  AND last_sample_at IS NOT NULL
			  AND last_sample_at < $2
			RETURNING id
		),
		marked_anomalies AS (
			UPDATE host_anomalies
			SET persisted_before_disconnect = TRUE
			WHERE host_id IN (SELECT id FROM newly_disconnected)
			  AND resolved_at IS NULL
		)
		SELECT COUNT(*) FROM newly_disconnected
	`, now.UTC(), cutoff).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("sweep disconnected hosts: %w", err)
	}
	return count, nil
}

// PruneMetricSnapshots deletes up to batchSize expired metric snapshots older than cutoff
// while always preserving at least the latest snapshot per host (including disconnected hosts).
func (s *PGStore) PruneMetricSnapshots(ctx context.Context, cutoff time.Time, batchSize int) (int64, error) {
	if batchSize <= 0 {
		batchSize = 5000
	}
	tag, err := s.pool.Exec(ctx, `
		WITH latest_per_host AS (
			SELECT latest.id
			FROM hosts h
			CROSS JOIN LATERAL (
				SELECT id
				FROM host_metric_snapshots
				WHERE host_id = h.id
				ORDER BY received_at DESC, id DESC
				LIMIT 1
			) latest
		)
		DELETE FROM host_metric_snapshots
		WHERE id IN (
			SELECT s.id
			FROM host_metric_snapshots s
			WHERE s.received_at < $1
			  AND s.id NOT IN (SELECT id FROM latest_per_host)
			ORDER BY s.received_at ASC
			LIMIT $2
		)
	`, cutoff.UTC(), batchSize)
	if err != nil {
		return 0, fmt.Errorf("prune metric snapshots: %w", err)
	}
	return tag.RowsAffected(), nil
}

// GetMetricStorageStats returns current PostgreSQL database size and host_metric_snapshots footprint.
func (s *PGStore) GetMetricStorageStats(ctx context.Context) (MetricStorageStats, error) {
	var stats MetricStorageStats
	err := s.pool.QueryRow(ctx, `
		SELECT
			COALESCE(pg_database_size(current_database()), 0)::bigint,
			COALESCE(pg_total_relation_size('host_metric_snapshots'), 0)::bigint,
			COALESCE((SELECT COUNT(*) FROM host_metric_snapshots), 0)::bigint
	`).Scan(&stats.DatabaseSizeBytes, &stats.MetricTableSizeBytes, &stats.MetricSnapshotRows)
	if err != nil {
		return stats, fmt.Errorf("get metric storage stats: %w", err)
	}
	return stats, nil
}

// GetMetricRetentionDaysOverride returns the DB-persisted retention override (nil if unset).
func (s *PGStore) GetMetricRetentionDaysOverride(ctx context.Context) (*int, error) {
	var val *int
	err := s.pool.QueryRow(ctx, `
		SELECT metric_retention_days
		FROM system_onboarding
		WHERE id = 1
	`).Scan(&val)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get metric retention override: %w", err)
	}
	return val, nil
}

// SetMetricRetentionDaysOverride persists the UI-configured retention days in system_onboarding.
func (s *PGStore) SetMetricRetentionDaysOverride(ctx context.Context, days int, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO system_onboarding (id, metric_retention_days, updated_at)
		VALUES (1, $1, $2)
		ON CONFLICT (id) DO UPDATE
		SET metric_retention_days = EXCLUDED.metric_retention_days,
		    updated_at = EXCLUDED.updated_at
	`, days, now.UTC())
	if err != nil {
		return fmt.Errorf("set metric retention override: %w", err)
	}
	return nil
}

// ListHosts returns all registered hosts with latest metrics, active anomalies,
// active credential ID, and hosted project counts.
func (s *PGStore) ListHosts(ctx context.Context, now time.Time) ([]protocol.ServerNode, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT
			h.id, h.name, h.hostname, h.region, h.provider, h.os, h.kernel, h.ip, h.role,
			h.probe_status, h.last_sample_at, h.last_sample_changed_at, h.is_repeated_sample,
			h.probe_version, h.probe_note,
			COALESCE((
				SELECT c.credential_id
				FROM host_credentials c
				WHERE c.host_id = h.id AND c.revoked_at IS NULL
				ORDER BY c.created_at DESC
				LIMIT 1
			), '') AS credential_id,
			m.cpu_pct, m.mem_used_gb, m.mem_total_gb, m.load1,
			m.disk_max_pct, m.net_rx_mbps, m.net_tx_mbps, m.uptime_days
		FROM hosts h
		LEFT JOIN LATERAL (
			SELECT cpu_pct, mem_used_gb, mem_total_gb, load1,
			       disk_max_pct, net_rx_mbps, net_tx_mbps, uptime_days
			FROM host_metric_snapshots s
			WHERE s.host_id = h.id
			ORDER BY s.received_at DESC, s.id DESC
			LIMIT 1
		) m ON TRUE
		ORDER BY h.created_at ASC, h.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	defer rows.Close()

	nodes := make([]protocol.ServerNode, 0)
	nodeIndex := make(map[string]int)

	for rows.Next() {
		var (
			node            protocol.ServerNode
			probeStatusStr  string
			lastSampleAt    *time.Time
			lastChangedAt   *time.Time
			metrics         protocol.ServerMetrics
		)
		err := rows.Scan(
			&node.ID, &node.Name, &node.Hostname, &node.Region, &node.Provider,
			&node.OS, &node.Kernel, &node.IP, &node.Role,
			&probeStatusStr, &lastSampleAt, &lastChangedAt, &node.IsRepeatedSample,
			&node.ProbeVersion, &node.ProbeNote, &node.CredentialID,
			&metrics.CPUPct, &metrics.MemUsedGB, &metrics.MemTotalGB, &metrics.Load1,
			&metrics.DiskMaxPct, &metrics.NetRxMbps, &metrics.NetTxMbps, &metrics.UptimeDays,
		)
		if err != nil {
			return nil, fmt.Errorf("scan host row: %w", err)
		}
		node.ProbeStatus = protocol.ProbeStatus(probeStatusStr)
		node.LastSampleAt = formatTimestamp(lastSampleAt)
		node.LastSampleChangedAt = formatTimestamp(lastChangedAt)
		node.SampleAgeSec = computeSampleAgeSec(now, lastChangedAt)
		node.Metrics = metrics
		node.HostedProjectIDs = []string{}
		node.Anomalies = []protocol.HostAnomaly{}

		nodeIndex[node.ID] = len(nodes)
		nodes = append(nodes, node)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate host rows: %w", err)
	}

	if len(nodes) == 0 {
		return nodes, nil
	}

	// Load active anomalies for all hosts.
	anomRows, err := s.pool.Query(ctx, `
		SELECT
			id, host_id, severity, title, brief, plugin_id,
			target_tab, target_object_id, target_label,
			detected_at, acknowledged_at, persisted_before_disconnect
		FROM host_anomalies
		WHERE resolved_at IS NULL
		ORDER BY
			CASE severity WHEN 'critical' THEN 1 WHEN 'warning' THEN 2 ELSE 3 END,
			detected_at DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list active anomalies: %w", err)
	}
	defer anomRows.Close()

	for anomRows.Next() {
		var (
			hostID     string
			a          protocol.HostAnomaly
			sevStr     string
			detectedAt time.Time
			ackAt      *time.Time
		)
		if err := anomRows.Scan(
			&a.ID, &hostID, &sevStr, &a.Title, &a.Brief, &a.PluginID,
			&a.TargetTab, &a.TargetObjectID, &a.TargetLabel,
			&detectedAt, &ackAt, &a.PersistedBeforeDisconnect,
		); err != nil {
			return nil, fmt.Errorf("scan anomaly row: %w", err)
		}
		a.Severity = protocol.AnomalySeverity(sevStr)
		a.DetectedAt = detectedAt.UTC().Format(time.RFC3339)
		a.Acknowledged = ackAt != nil

		if idx, ok := nodeIndex[hostID]; ok {
			nodes[idx].Anomalies = append(nodes[idx].Anomalies, a)
		}
	}
	if err := anomRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate anomaly rows: %w", err)
	}

	// Load hosted project IDs via deployment_instances -> business_services.
	projRows, err := s.pool.Query(ctx, `
		SELECT DISTINCT di.host_id, bs.project_id
		FROM deployment_instances di
		JOIN business_services bs ON bs.id = di.service_id
		ORDER BY di.host_id, bs.project_id
	`)
	if err != nil {
		return nil, fmt.Errorf("list host projects: %w", err)
	}
	defer projRows.Close()

	for projRows.Next() {
		var hostID, projectID string
		if err := projRows.Scan(&hostID, &projectID); err != nil {
			return nil, fmt.Errorf("scan host project: %w", err)
		}
		if idx, ok := nodeIndex[hostID]; ok {
			nodes[idx].HostedProjectIDs = append(nodes[idx].HostedProjectIDs, projectID)
			nodes[idx].ProjectCount = len(nodes[idx].HostedProjectIDs)
		}
	}

	return nodes, nil
}

// GetHost returns a single ServerNode by ID.
func (s *PGStore) GetHost(ctx context.Context, hostID string, now time.Time) (*protocol.ServerNode, error) {
	var (
		node           protocol.ServerNode
		probeStatusStr string
		lastSampleAt   *time.Time
		lastChangedAt  *time.Time
		metrics        protocol.ServerMetrics
	)
	err := s.pool.QueryRow(ctx, `
		SELECT
			h.id, h.name, h.hostname, h.region, h.provider, h.os, h.kernel, h.ip, h.role,
			h.probe_status, h.last_sample_at, h.last_sample_changed_at, h.is_repeated_sample,
			h.probe_version, h.probe_note,
			COALESCE((
				SELECT c.credential_id
				FROM host_credentials c
				WHERE c.host_id = h.id AND c.revoked_at IS NULL
				ORDER BY c.created_at DESC
				LIMIT 1
			), '') AS credential_id,
			m.cpu_pct, m.mem_used_gb, m.mem_total_gb, m.load1,
			m.disk_max_pct, m.net_rx_mbps, m.net_tx_mbps, m.uptime_days
		FROM hosts h
		LEFT JOIN LATERAL (
			SELECT cpu_pct, mem_used_gb, mem_total_gb, load1,
			       disk_max_pct, net_rx_mbps, net_tx_mbps, uptime_days
			FROM host_metric_snapshots s
			WHERE s.host_id = h.id
			ORDER BY s.received_at DESC, s.id DESC
			LIMIT 1
		) m ON TRUE
		WHERE h.id = $1
	`, hostID).Scan(
		&node.ID, &node.Name, &node.Hostname, &node.Region, &node.Provider,
		&node.OS, &node.Kernel, &node.IP, &node.Role,
		&probeStatusStr, &lastSampleAt, &lastChangedAt, &node.IsRepeatedSample,
		&node.ProbeVersion, &node.ProbeNote, &node.CredentialID,
		&metrics.CPUPct, &metrics.MemUsedGB, &metrics.MemTotalGB, &metrics.Load1,
		&metrics.DiskMaxPct, &metrics.NetRxMbps, &metrics.NetTxMbps, &metrics.UptimeDays,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get host %s: %w", hostID, err)
	}

	node.ProbeStatus = protocol.ProbeStatus(probeStatusStr)
	node.LastSampleAt = formatTimestamp(lastSampleAt)
	node.LastSampleChangedAt = formatTimestamp(lastChangedAt)
	node.SampleAgeSec = computeSampleAgeSec(now, lastChangedAt)
	node.Metrics = metrics
	node.HostedProjectIDs = []string{}
	node.Anomalies = []protocol.HostAnomaly{}

	// Anomalies
	anomRows, err := s.pool.Query(ctx, `
		SELECT
			id, severity, title, brief, plugin_id,
			target_tab, target_object_id, target_label,
			detected_at, acknowledged_at, persisted_before_disconnect
		FROM host_anomalies
		WHERE host_id = $1 AND resolved_at IS NULL
		ORDER BY
			CASE severity WHEN 'critical' THEN 1 WHEN 'warning' THEN 2 ELSE 3 END,
			detected_at DESC
	`, hostID)
	if err != nil {
		return nil, fmt.Errorf("get host anomalies: %w", err)
	}
	defer anomRows.Close()

	for anomRows.Next() {
		var (
			a          protocol.HostAnomaly
			sevStr     string
			detectedAt time.Time
			ackAt      *time.Time
		)
		if err := anomRows.Scan(
			&a.ID, &sevStr, &a.Title, &a.Brief, &a.PluginID,
			&a.TargetTab, &a.TargetObjectID, &a.TargetLabel,
			&detectedAt, &ackAt, &a.PersistedBeforeDisconnect,
		); err != nil {
			return nil, fmt.Errorf("scan host anomaly: %w", err)
		}
		a.Severity = protocol.AnomalySeverity(sevStr)
		a.DetectedAt = detectedAt.UTC().Format(time.RFC3339)
		a.Acknowledged = ackAt != nil
		node.Anomalies = append(node.Anomalies, a)
	}

	// Hosted projects
	projRows, err := s.pool.Query(ctx, `
		SELECT DISTINCT bs.project_id
		FROM deployment_instances di
		JOIN business_services bs ON bs.id = di.service_id
		WHERE di.host_id = $1
		ORDER BY bs.project_id
	`, hostID)
	if err != nil {
		return nil, fmt.Errorf("get host projects: %w", err)
	}
	defer projRows.Close()

	for projRows.Next() {
		var pid string
		if err := projRows.Scan(&pid); err == nil {
			node.HostedProjectIDs = append(node.HostedProjectIDs, pid)
		}
	}
	node.ProjectCount = len(node.HostedProjectIDs)

	return &node, nil
}

// GetHostDetail returns the full HostDetailBundle for hostID.
func (s *PGStore) GetHostDetail(ctx context.Context, hostID string, now time.Time, historyLimit int) (*protocol.HostDetailBundle, error) {
	host, err := s.GetHost(ctx, hostID, now)
	if err != nil {
		return nil, err
	}
	if historyLimit <= 0 {
		historyLimit = 60
	}

	bundle := &protocol.HostDetailBundle{
		HostID:           host.ID,
		Host:             host,
		SampleHistory:    []protocol.ProbeSamplePoint{},
		SystemdUnits:     []protocol.SystemdUnit{},
		Disks:            []protocol.DiskMount{},
		DockerContainers: []protocol.DockerContainer{},
		ListeningPorts:   []protocol.ListeningPort{},
		FirewallRules:    []protocol.FirewallRule{},
		NginxSites:       []protocol.NginxSite{},
		SSHKeys:          []protocol.SshKey{},
		SSHPolicy:        protocol.SshPolicy{},
		AuditLogs:        []protocol.AuditLogEntry{},
	}

	// Metric history (latest N reversed into chronological ASC order).
	histRows, err := s.pool.Query(ctx, `
		SELECT collected_at, cpu_pct, mem_used_gb, mem_total_gb, net_rx_mbps, net_tx_mbps, is_repeated_sample
		FROM (
			SELECT collected_at, received_at, id, cpu_pct, mem_used_gb, mem_total_gb,
			       net_rx_mbps, net_tx_mbps, is_repeated_sample
			FROM host_metric_snapshots
			WHERE host_id = $1
			ORDER BY received_at DESC, id DESC
			LIMIT $2
		) recent
		ORDER BY received_at ASC, id ASC
	`, hostID, historyLimit)
	if err != nil {
		return nil, fmt.Errorf("query metric history: %w", err)
	}
	defer histRows.Close()

	for histRows.Next() {
		var (
			collectedAt        time.Time
			cpu, memU, memT    *float64
			netRx, netTx       *float64
			isRepeated         bool
		)
		if err := histRows.Scan(&collectedAt, &cpu, &memU, &memT, &netRx, &netTx, &isRepeated); err != nil {
			return nil, fmt.Errorf("scan metric history: %w", err)
		}
		bundle.SampleHistory = append(bundle.SampleHistory, protocol.ProbeSamplePoint{
			At:         collectedAt.UTC().Format(time.RFC3339),
			CPUPct:     cpu,
			MemPct:     ComputeMemPct(memU, memT),
			NetRxMbps:  netRx,
			NetTxMbps:  netTx,
			IsRepeated: isRepeated,
		})
	}

	// Linked services by runtime_type & target_object_id.
	systemdLinks := make(map[string]string)
	dockerLinks := make(map[string]string)
	instRows, err := s.pool.Query(ctx, `
		SELECT runtime_type, target_object_id, service_id
		FROM deployment_instances
		WHERE host_id = $1
	`, hostID)
	if err == nil {
		defer instRows.Close()
		for instRows.Next() {
			var rt, objID, svcID string
			if err := instRows.Scan(&rt, &objID, &svcID); err == nil {
				switch rt {
				case "systemd":
					systemdLinks[objID] = svcID
				case "docker":
					dockerLinks[objID] = svcID
				}
			}
		}
	}

	// Linked endpoints & services for Nginx sites.
	siteEndpoints := make(map[string][]string)
	siteServices := make(map[string]string)
	epRows, err := s.pool.Query(ctx, `
		SELECT id, COALESCE(linked_nginx_site_id, ''), COALESCE(linked_service_id, '')
		FROM hostname_endpoints
		WHERE linked_host_id = $1
	`, hostID)
	if err == nil {
		defer epRows.Close()
		for epRows.Next() {
			var epID, siteID, svcID string
			if err := epRows.Scan(&epID, &siteID, &svcID); err == nil && siteID != "" {
				siteEndpoints[siteID] = append(siteEndpoints[siteID], epID)
				if svcID != "" && siteServices[siteID] == "" {
					siteServices[siteID] = svcID
				}
			}
		}
	}

	// Inventory snapshot.
	var (
		disksRaw, systemdRaw, dockerRaw, portsRaw                  []byte
		fwRaw, nginxRaw, sshKeysRaw, sshPolicyRaw, collectorStRaw []byte
		processesRaw                                               []byte
	)
	err = s.pool.QueryRow(ctx, `
		SELECT
			disks_json, systemd_units_json, docker_containers_json,
			listening_ports_json, firewall_rules_json, nginx_sites_json,
			ssh_keys_json, ssh_policy_json, collector_status_json, processes_json
		FROM host_inventory_snapshots
		WHERE host_id = $1
	`, hostID).Scan(
		&disksRaw, &systemdRaw, &dockerRaw,
		&portsRaw, &fwRaw, &nginxRaw,
		&sshKeysRaw, &sshPolicyRaw, &collectorStRaw, &processesRaw,
	)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("query inventory snapshot: %w", err)
	}
	if err == nil {
		var disks []protocol.ProbeDisk
		if len(disksRaw) > 0 && json.Unmarshal(disksRaw, &disks) == nil {
			bundle.Disks = ConvertProbeDisks(hostID, disks)
		}
		var units []protocol.ProbeSystemdUnit
		if len(systemdRaw) > 0 && json.Unmarshal(systemdRaw, &units) == nil {
			bundle.SystemdUnits = ConvertProbeSystemdUnits(hostID, units, systemdLinks)
		}
		var ctrs []protocol.ProbeDockerContainer
		if len(dockerRaw) > 0 && json.Unmarshal(dockerRaw, &ctrs) == nil {
			bundle.DockerContainers = ConvertProbeDockerContainers(hostID, ctrs, dockerLinks)
		}
		var ports []protocol.ProbeListeningPort
		if len(portsRaw) > 0 && json.Unmarshal(portsRaw, &ports) == nil {
			bundle.ListeningPorts = ConvertProbeListeningPorts(hostID, ports)
		}
		var rules []protocol.ProbeFirewallRule
		if len(fwRaw) > 0 && json.Unmarshal(fwRaw, &rules) == nil {
			bundle.FirewallRules = ConvertProbeFirewallRules(hostID, rules)
		}
		var sites []protocol.ProbeNginxSite
		if len(nginxRaw) > 0 && json.Unmarshal(nginxRaw, &sites) == nil {
			bundle.NginxSites = ConvertProbeNginxSites(hostID, sites, siteEndpoints, siteServices)
		}
		var keys []protocol.ProbeSSHKey
		if len(sshKeysRaw) > 0 && json.Unmarshal(sshKeysRaw, &keys) == nil {
			bundle.SSHKeys = ConvertProbeSSHKeys(hostID, keys)
		}
		var policy protocol.ProbeSSHPolicy
		if len(sshPolicyRaw) > 0 && json.Unmarshal(sshPolicyRaw, &policy) == nil {
			bundle.SSHPolicy = ConvertProbeSSHPolicy(&policy)
		}
		var collectorStatuses map[string]protocol.CollectorState
		if len(collectorStRaw) > 0 && json.Unmarshal(collectorStRaw, &collectorStatuses) == nil && len(collectorStatuses) > 0 {
			bundle.CollectorStatuses = collectorStatuses
		}
		var procs []protocol.ProbeProcess
		if len(processesRaw) > 0 && json.Unmarshal(processesRaw, &procs) == nil && len(procs) > 0 {
			bundle.Processes = ConvertProbeProcesses(procs)
		}
	}

	// Host audit logs.
	logs, err := s.ListAuditLogs(ctx, hostID, 50)
	if err != nil {
		return nil, err
	}
	bundle.AuditLogs = logs

	return bundle, nil
}

// ListPlugins returns all built-in plugins from plugin_configs in display order.
func (s *PGStore) ListPlugins(ctx context.Context) ([]protocol.PluginConfig, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT
			id, name, short_desc, category, category_label,
			contributes_json, default_enabled, enabled,
			disable_impact_note, updated_at
		FROM plugin_configs
		ORDER BY sort_order ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list plugins: %w", err)
	}
	defer rows.Close()

	plugins := make([]protocol.PluginConfig, 0)
	for rows.Next() {
		var (
			p           protocol.PluginConfig
			contribRaw  []byte
			updatedAt   time.Time
		)
		if err := rows.Scan(
			&p.ID, &p.Name, &p.ShortDesc, &p.Category, &p.CategoryLabel,
			&contribRaw, &p.DefaultEnabled, &p.Enabled,
			&p.DisableImpactNote, &updatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan plugin row: %w", err)
		}
		if len(contribRaw) > 0 {
			_ = json.Unmarshal(contribRaw, &p.Contributes)
		}
		p.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		plugins = append(plugins, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate plugin rows: %w", err)
	}
	return plugins, nil
}

// EnsurePluginConfig idempotently inserts a registered plugin's seed row into
// plugin_configs using ON CONFLICT (id) DO NOTHING so user enabled state is preserved.
func (s *PGStore) EnsurePluginConfig(ctx context.Context, manifest PluginManifest, now time.Time) error {
	id := strings.TrimSpace(manifest.ID)
	if id == "" {
		return errors.New("plugin manifest id is required")
	}
	contribBytes, err := json.Marshal(manifest.Contributes)
	if err != nil {
		return fmt.Errorf("marshal plugin contributes %s: %w", id, err)
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO plugin_configs (
			id, name, short_desc, category, category_label,
			contributes_json, default_enabled, enabled, disable_impact_note, sort_order, updated_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6::jsonb, $7, $7, $8, $9, $10
		)
		ON CONFLICT (id) DO NOTHING
	`,
		id,
		manifest.Name,
		manifest.ShortDesc,
		manifest.Category,
		manifest.CategoryLabel,
		string(contribBytes),
		manifest.DefaultEnabled,
		manifest.DisableImpactNote,
		manifest.SortOrder,
		now.UTC(),
	)
	if err != nil {
		return fmt.Errorf("ensure plugin config %s: %w", id, err)
	}
	return nil
}

// IsPluginEnabled returns whether a built-in plugin is currently enabled.
func (s *PGStore) IsPluginEnabled(ctx context.Context, pluginID string) (bool, error) {
	var enabled bool
	err := s.pool.QueryRow(ctx, `SELECT enabled FROM plugin_configs WHERE id = $1`, pluginID).Scan(&enabled)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("check plugin %s enabled: %w", pluginID, err)
	}
	return enabled, nil
}

// GetBtBinding retrieves a host's encrypted Baota Panel binding.
func (s *PGStore) GetBtBinding(ctx context.Context, hostID string) (*BtBindingRecord, error) {
	var rec BtBindingRecord
	err := s.pool.QueryRow(ctx, `
		SELECT host_id, panel_url, api_key_enc, api_key_masked, skip_tls_verify,
		       bt_version, last_status, last_error, last_checked_at
		FROM host_bt_bindings
		WHERE host_id = $1
	`, hostID).Scan(
		&rec.HostID, &rec.PanelURL, &rec.APIKeyEnc, &rec.APIKeyMasked, &rec.SkipTLSVerify,
		&rec.BtVersion, &rec.LastStatus, &rec.LastError, &rec.LastCheckedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get bt binding %s: %w", hostID, err)
	}
	return &rec, nil
}

// UpsertBtBinding inserts or updates a host's encrypted Baota Panel binding.
func (s *PGStore) UpsertBtBinding(ctx context.Context, rec BtBindingRecord, now time.Time) (*BtBindingRecord, error) {
	var out BtBindingRecord
	err := s.pool.QueryRow(ctx, `
		INSERT INTO host_bt_bindings (
			host_id, panel_url, api_key_enc, api_key_masked, skip_tls_verify,
			bt_version, last_status, last_error, last_checked_at, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8, $9, $10, $10
		)
		ON CONFLICT (host_id) DO UPDATE SET
			panel_url = EXCLUDED.panel_url,
			api_key_enc = EXCLUDED.api_key_enc,
			api_key_masked = EXCLUDED.api_key_masked,
			skip_tls_verify = EXCLUDED.skip_tls_verify,
			updated_at = EXCLUDED.updated_at
		RETURNING host_id, panel_url, api_key_enc, api_key_masked, skip_tls_verify,
		          bt_version, last_status, last_error, last_checked_at
	`,
		rec.HostID, rec.PanelURL, rec.APIKeyEnc, rec.APIKeyMasked, rec.SkipTLSVerify,
		rec.BtVersion, rec.LastStatus, rec.LastError, rec.LastCheckedAt, now.UTC(),
	).Scan(
		&out.HostID, &out.PanelURL, &out.APIKeyEnc, &out.APIKeyMasked, &out.SkipTLSVerify,
		&out.BtVersion, &out.LastStatus, &out.LastError, &out.LastCheckedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("upsert bt binding %s: %w", rec.HostID, err)
	}
	return &out, nil
}

// DeleteBtBinding removes a host's Baota Panel binding.
func (s *PGStore) DeleteBtBinding(ctx context.Context, hostID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM host_bt_bindings WHERE host_id = $1`, hostID)
	if err != nil {
		return fmt.Errorf("delete bt binding %s: %w", hostID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateBtBindingStatus updates the last connectivity status & version of a binding.
func (s *PGStore) UpdateBtBindingStatus(ctx context.Context, hostID, btVersion, lastStatus, lastError string, checkedAt time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE host_bt_bindings
		SET bt_version = CASE WHEN $2 <> '' THEN $2 ELSE bt_version END,
		    last_status = $3,
		    last_error = $4,
		    last_checked_at = $5,
		    updated_at = $5
		WHERE host_id = $1
	`, hostID, btVersion, lastStatus, lastError, checkedAt.UTC())
	if err != nil {
		return fmt.Errorf("update bt binding status %s: %w", hostID, err)
	}
	return nil
}

// SetPluginEnabled toggles a plugin's enabled flag without deleting any data,
// and appends an audit log entry recording the configuration change.
func (s *PGStore) SetPluginEnabled(ctx context.Context, pluginID string, enabled bool, actor string, now time.Time) (*protocol.PluginConfig, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin plugin toggle tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		p          protocol.PluginConfig
		contribRaw []byte
		updatedAt  time.Time
	)
	err = tx.QueryRow(ctx, `
		UPDATE plugin_configs
		SET enabled = $1, updated_at = $2
		WHERE id = $3
		RETURNING
			id, name, short_desc, category, category_label,
			contributes_json, default_enabled, enabled,
			disable_impact_note, updated_at
	`, enabled, now.UTC(), pluginID).Scan(
		&p.ID, &p.Name, &p.ShortDesc, &p.Category, &p.CategoryLabel,
		&contribRaw, &p.DefaultEnabled, &p.Enabled,
		&p.DisableImpactNote, &updatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("update plugin %s: %w", pluginID, err)
	}
	if len(contribRaw) > 0 {
		_ = json.Unmarshal(contribRaw, &p.Contributes)
	}
	p.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)

	if strings.TrimSpace(actor) == "" {
		actor = "admin"
	}
	action := "启用内置插件"
	detail := fmt.Sprintf("已启用内置插件「%s」(%s)，原有数据即时可见。", p.Name, p.ID)
	if !enabled {
		action = "停用内置插件"
		detail = fmt.Sprintf("已停用内置插件「%s」(%s)，仅隐藏控制台入口，未删除任何数据，未影响宿主机服务。", p.Name, p.ID)
	}
	if p.Category == "appearance" {
		if enabled {
			action = "启用外观主题插件"
			detail = fmt.Sprintf("已启用外观主题插件「%s」(%s)，不改动任何业务数据。", p.Name, p.ID)
		} else {
			action = "停用外观主题插件"
			detail = fmt.Sprintf("已停用外观主题插件「%s」(%s)，面板已恢复默认主题，不删除任何数据。", p.Name, p.ID)
		}
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO audit_logs (
			id, created_at, actor, host_id, target_type, target_label,
			action, result, detail, via_confirmation
		) VALUES ($1, $2, $3, NULL, 'plugin', $4, $5, 'success', $6, FALSE)
	`,
		NewID("aud"),
		now.UTC(),
		actor,
		fmt.Sprintf("%s (%s)", p.Name, p.ID),
		action,
		detail,
	)
	if err != nil {
		return nil, fmt.Errorf("append plugin audit log: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit plugin toggle: %w", err)
	}
	return &p, nil
}

// pgExecer 由连接池和事务共同实现，便于同一条 SQL 在事务内复用。
type pgExecer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// AppendAuditLog writes a new immutable row into audit_logs.
func (s *PGStore) AppendAuditLog(ctx context.Context, in AuditLogInput) (protocol.AuditLogEntry, error) {
	return insertAuditLog(ctx, s.pool, in)
}

func insertAuditLog(ctx context.Context, q pgExecer, in AuditLogInput) (protocol.AuditLogEntry, error) {
	id := in.ID
	if id == "" {
		id = NewID("aud")
	}
	ts := in.CreatedAt.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	actor := strings.TrimSpace(in.Actor)
	if actor == "" {
		actor = "admin"
	}

	var hostIDParam *string
	if strings.TrimSpace(in.HostID) != "" {
		h := strings.TrimSpace(in.HostID)
		hostIDParam = &h
	}

	_, err := q.Exec(ctx, `
		INSERT INTO audit_logs (
			id, created_at, actor, host_id, target_type, target_label,
			action, result, detail, via_confirmation
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`,
		id, ts, actor, hostIDParam, in.TargetType, in.TargetLabel,
		in.Action, string(in.Result), in.Detail, in.ViaConfirmation,
	)
	if err != nil {
		return protocol.AuditLogEntry{}, fmt.Errorf("insert audit log: %w", err)
	}

	return protocol.AuditLogEntry{
		ID:              id,
		Timestamp:       ts.Format(time.RFC3339),
		Actor:           actor,
		HostID:          in.HostID,
		TargetType:      in.TargetType,
		TargetLabel:     in.TargetLabel,
		Action:          in.Action,
		Result:          in.Result,
		Detail:          in.Detail,
		ViaConfirmation: in.ViaConfirmation,
	}, nil
}

// ListAuditLogs retrieves audit log entries newest first, optionally filtered by hostID.
func (s *PGStore) ListAuditLogs(ctx context.Context, hostID string, limit int) ([]protocol.AuditLogEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}

	var (
		rows pgx.Rows
		err  error
	)
	if strings.TrimSpace(hostID) != "" {
		rows, err = s.pool.Query(ctx, `
			SELECT id, created_at, actor, COALESCE(host_id, ''), target_type, target_label,
			       action, result, detail, via_confirmation
			FROM audit_logs
			WHERE host_id = $1
			ORDER BY created_at DESC
			LIMIT $2
		`, strings.TrimSpace(hostID), limit)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id, created_at, actor, COALESCE(host_id, ''), target_type, target_label,
			       action, result, detail, via_confirmation
			FROM audit_logs
			ORDER BY created_at DESC
			LIMIT $1
		`, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("list audit logs: %w", err)
	}
	defer rows.Close()

	entries := make([]protocol.AuditLogEntry, 0)
	for rows.Next() {
		var (
			e         protocol.AuditLogEntry
			createdAt time.Time
			resultStr string
		)
		if err := rows.Scan(
			&e.ID, &createdAt, &e.Actor, &e.HostID, &e.TargetType, &e.TargetLabel,
			&e.Action, &resultStr, &e.Detail, &e.ViaConfirmation,
		); err != nil {
			return nil, fmt.Errorf("scan audit log: %w", err)
		}
		e.Timestamp = createdAt.UTC().Format(time.RFC3339)
		e.Result = protocol.AuditResult(resultStr)
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit logs: %w", err)
	}
	return entries, nil
}

// ListServices returns projects and business services with their deployment instances
// and linked hostname endpoint IDs.
func (s *PGStore) ListServices(ctx context.Context) (protocol.ServicesPayload, error) {
	payload := protocol.ServicesPayload{
		Projects: []protocol.Project{},
		Services: []protocol.BusinessService{},
	}

	projRows, err := s.pool.Query(ctx, `
		SELECT id, name, code, owner, environment, description
		FROM projects
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return payload, fmt.Errorf("list projects: %w", err)
	}
	defer projRows.Close()

	for projRows.Next() {
		var p protocol.Project
		if err := projRows.Scan(&p.ID, &p.Name, &p.Code, &p.Owner, &p.Environment, &p.Description); err != nil {
			return payload, fmt.Errorf("scan project: %w", err)
		}
		payload.Projects = append(payload.Projects, p)
	}
	if err := projRows.Err(); err != nil {
		return payload, err
	}

	svcRows, err := s.pool.Query(ctx, `
		SELECT id, project_id, name, summary, tier, runtime_rollup_status, entry_check_json, ops_note
		FROM business_services
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return payload, fmt.Errorf("list services: %w", err)
	}
	defer svcRows.Close()

	svcIndex := make(map[string]int)
	for svcRows.Next() {
		var (
			svc       protocol.BusinessService
			checkRaw  []byte
		)
		if err := svcRows.Scan(
			&svc.ID, &svc.ProjectID, &svc.Name, &svc.Summary,
			&svc.Tier, &svc.RuntimeRollupStatus, &checkRaw, &svc.OpsNote,
		); err != nil {
			return payload, fmt.Errorf("scan service: %w", err)
		}
		if len(checkRaw) > 0 {
			_ = json.Unmarshal(checkRaw, &svc.EntryCheck)
		}
		if svc.EntryCheck.Status == "" {
			svc.EntryCheck.Status = "unknown"
		}
		svc.Instances = []protocol.DeploymentInstance{}
		svc.LinkedEndpointIDs = []string{}
		svcIndex[svc.ID] = len(payload.Services)
		payload.Services = append(payload.Services, svc)
	}
	if err := svcRows.Err(); err != nil {
		return payload, err
	}

	if len(payload.Services) == 0 {
		return payload, nil
	}

	instRows, err := s.pool.Query(ctx, `
		SELECT id, service_id, host_id, runtime_type, target_object_id,
		       process_name, status, version, port, updated_at, note,
		       managed_by, provider_meta_json
		FROM deployment_instances
		ORDER BY id ASC
	`)
	if err != nil {
		return payload, fmt.Errorf("list deployment instances: %w", err)
	}
	defer instRows.Close()

	// Collect latest Docker/systemd live states per host for live hydration.
	liveDocker := make(map[string]map[string]string)       // hostID -> containerName|ID -> status
	liveDockerByName := make(map[string]map[string]string) // hostID -> containerName -> status
	liveSystemd := make(map[string]map[string]string)
	invRows, invErr := s.pool.Query(ctx, `
		SELECT host_id, docker_containers_json, systemd_units_json
		FROM host_inventory_snapshots
	`)
	if invErr == nil {
		defer invRows.Close()
		for invRows.Next() {
			var hid string
			var dkRaw, sdRaw []byte
			if err := invRows.Scan(&hid, &dkRaw, &sdRaw); err == nil {
				var ctrs []protocol.ProbeDockerContainer
				if len(dkRaw) > 0 && json.Unmarshal(dkRaw, &ctrs) == nil {
					m := make(map[string]string, len(ctrs))
					byName := make(map[string]string, len(ctrs))
					for _, c := range ctrs {
						st := mapContainerStateToInstanceStatus(c.State)
						if c.Name != "" {
							m[c.Name] = st
							byName[c.Name] = st
						}
						if c.ID != "" {
							m[c.ID] = st
						}
					}
					liveDocker[hid] = m
					liveDockerByName[hid] = byName
				}
				var units []protocol.ProbeSystemdUnit
				if len(sdRaw) > 0 && json.Unmarshal(sdRaw, &units) == nil {
					m := make(map[string]string, len(units))
					for _, u := range units {
						if u.Name != "" {
							m[u.Name] = mapSystemdStateToInstanceStatus(u.ActiveState)
						}
					}
					liveSystemd[hid] = m
				}
			}
		}
	}

	for instRows.Next() {
		var (
			inst      protocol.DeploymentInstance
			updatedAt time.Time
			metaRaw   []byte
		)
		if err := instRows.Scan(
			&inst.ID, &inst.ServiceID, &inst.HostID, &inst.RuntimeType, &inst.TargetObjectID,
			&inst.ProcessName, &inst.Status, &inst.Version, &inst.Port, &updatedAt, &inst.Note,
			&inst.ManagedBy, &metaRaw,
		); err != nil {
			return payload, fmt.Errorf("scan deployment instance: %w", err)
		}
		inst.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		if len(metaRaw) > 0 {
			var meta map[string]string
			if json.Unmarshal(metaRaw, &meta) == nil && len(meta) > 0 {
				inst.ProviderMeta = meta
			}
		}
		// Hydrate live status for docker/systemd from latest probe inventory snapshot.
		switch inst.RuntimeType {
		case "docker":
			if hm, ok := liveDocker[inst.HostID]; ok {
				if poolPrefix := strings.TrimSpace(inst.ProviderMeta["poolPrefix"]); poolPrefix != "" {
					// Recompute live poolRunning/poolSize across all containers matching this pool prefix.
					var liveTotal, liveRunning int
					for name, st := range liveDockerByName[inst.HostID] {
						if m := replicaPoolRe.FindStringSubmatch(name); len(m) == 3 && m[1] == poolPrefix {
							liveTotal++
							if st == "running" {
								liveRunning++
							}
						}
					}
					if liveTotal > 0 {
						inst.ProviderMeta["poolSize"] = fmt.Sprintf("%d", liveTotal)
						inst.ProviderMeta["poolRunning"] = fmt.Sprintf("%d", liveRunning)
						if liveRunning > 0 {
							inst.Status = "running"
						} else {
							inst.Status = "exited"
						}
					}
				} else if st, found := hm[inst.TargetObjectID]; found {
					inst.Status = st
				}
			}
		case "systemd":
			if hm, ok := liveSystemd[inst.HostID]; ok {
				if st, found := hm[inst.TargetObjectID]; found {
					inst.Status = st
				}
			}
		}

		if idx, ok := svcIndex[inst.ServiceID]; ok {
			payload.Services[idx].Instances = append(payload.Services[idx].Instances, inst)
		}
	}

	// Recompute runtimeRollupStatus from hydrated live instance statuses.
	for i := range payload.Services {
		if len(payload.Services[i].Instances) > 0 {
			payload.Services[i].RuntimeRollupStatus = ComputeServiceRollupStatus(payload.Services[i].Instances)
		}
	}

	epRows, err := s.pool.Query(ctx, `
		SELECT id, linked_service_id
		FROM hostname_endpoints
		WHERE linked_service_id IS NOT NULL
		ORDER BY id ASC
	`)
	if err == nil {
		defer epRows.Close()
		for epRows.Next() {
			var epID, svcID string
			if err := epRows.Scan(&epID, &svcID); err == nil {
				if idx, ok := svcIndex[svcID]; ok {
					payload.Services[idx].LinkedEndpointIDs = append(payload.Services[idx].LinkedEndpointIDs, epID)
				}
			}
		}
	}

	return payload, nil
}

// ListDomains returns registered domains and hostname endpoints enriched with
// their latest single-point observation.
func (s *PGStore) ListDomains(ctx context.Context, now time.Time) (protocol.DomainsPayload, error) {
	payload := protocol.DomainsPayload{
		Domains:   []protocol.RegisteredDomain{},
		Endpoints: []protocol.HostnameEndpoint{},
	}

	domRows, err := s.pool.Query(ctx, `
		SELECT d.id, d.domain, d.registrar, d.auto_renew, d.registered_at, d.expires_at,
		       d.nameservers_json, d.dnssec, d.status, d.owner_note,
		       d.provider, d.provider_zone_id, d.provider_account_id, d.provider_account_name,
		       d.last_synced_at, d.sync_error,
		       (SELECT COUNT(*) FROM domain_dns_records r WHERE r.registered_domain_id = d.id) AS record_count
		FROM registered_domains d
		ORDER BY d.domain ASC
	`)
	if err != nil {
		return payload, fmt.Errorf("list registered domains: %w", err)
	}
	defer domRows.Close()

	for domRows.Next() {
		var (
			d            protocol.RegisteredDomain
			registeredAt *time.Time
			expiresAt    *time.Time
			lastSyncedAt *time.Time
			nsRaw        []byte
		)
		if err := domRows.Scan(
			&d.ID, &d.Domain, &d.Registrar, &d.AutoRenew, &registeredAt, &expiresAt,
			&nsRaw, &d.DNSSEC, &d.Status, &d.OwnerNote,
			&d.Provider, &d.ProviderZoneID, &d.ProviderAccountID, &d.ProviderAccountName,
			&lastSyncedAt, &d.SyncError, &d.RecordCount,
		); err != nil {
			return payload, fmt.Errorf("scan registered domain: %w", err)
		}
		d.RegisteredAt = formatTimestamp(registeredAt)
		d.ExpiresAt = formatTimestamp(expiresAt)
		d.LastSyncedAt = formatTimestamp(lastSyncedAt)
		if expiresAt != nil {
			d.DaysUntilExpiry = int(math.Floor(expiresAt.Sub(now).Hours() / 24.0))
		}
		d.Nameservers = []string{}
		if len(nsRaw) > 0 {
			_ = json.Unmarshal(nsRaw, &d.Nameservers)
			if d.Nameservers == nil {
				d.Nameservers = []string{}
			}
		}
		payload.Domains = append(payload.Domains, d)
	}
	if err := domRows.Err(); err != nil {
		return payload, err
	}

	epRows, err := s.pool.Query(ctx, `
		SELECT
			e.id, e.fqdn, e.registered_domain_id, e.record_type, e.expected_value,
			e.single_point_disclaimer, e.diagnostic_note,
			COALESCE(e.linked_service_id, ''),
			COALESCE(e.linked_host_id, ''),
			COALESCE(e.linked_nginx_site_id, ''),
			o.observed_value, COALESCE(o.dns_match, FALSE), COALESCE(o.dns_status, ''),
			EXISTS (
				SELECT 1 FROM domain_dns_records r
				WHERE r.registered_domain_id = e.registered_domain_id
				  AND LOWER(RTRIM(r.fqdn, '.')) = LOWER(RTRIM(e.fqdn, '.'))
				  AND LOWER(r.status) <> 'paused'
				  AND r.proxied IS TRUE
			) AS is_proxied,
			COALESCE(o.observed_from, ''), o.observed_at,
			COALESCE(o.tls_status, 'none'), COALESCE(o.tls_issuer, ''),
			o.tls_expires_at, o.tls_days_left, o.http_status, o.http_latency_ms,
			COALESCE(o.endpoint_health, 'unknown')
		FROM hostname_endpoints e
		LEFT JOIN LATERAL (
			SELECT observed_value, dns_match, dns_status, observed_from, observed_at,
			       tls_status, tls_issuer, tls_expires_at, tls_days_left,
			       http_status, http_latency_ms, endpoint_health
			FROM endpoint_observations obs
			WHERE obs.endpoint_id = e.id
			ORDER BY obs.observed_at DESC, obs.id DESC
			LIMIT 1
		) o ON TRUE
		ORDER BY e.fqdn ASC
	`)
	if err != nil {
		return payload, fmt.Errorf("list hostname endpoints: %w", err)
	}
	defer epRows.Close()

	for epRows.Next() {
		var (
			ep              protocol.HostnameEndpoint
			storedDNSStatus string
			observedAt      *time.Time
			tlsExpiresAt    *time.Time
		)
		if err := epRows.Scan(
			&ep.ID, &ep.FQDN, &ep.RegisteredDomainID, &ep.RecordType, &ep.ExpectedValue,
			&ep.SinglePointDisclaimer, &ep.DiagnosticNote,
			&ep.LinkedServiceID, &ep.LinkedHostID, &ep.LinkedNginxSiteID,
			&ep.ObservedValue, &ep.DNSMatch, &storedDNSStatus, &ep.Proxied,
			&ep.ObservedFrom, &observedAt,
			&ep.TLSStatus, &ep.TLSIssuer,
			&tlsExpiresAt, &ep.TLSDaysLeft, &ep.HTTPStatus, &ep.HTTPLatencyMs,
			&ep.EndpointHealth,
		); err != nil {
			return payload, fmt.Errorf("scan hostname endpoint: %w", err)
		}
		ep.ObservedAt = formatTimestamp(observedAt)
		if tlsExpiresAt != nil {
			s := tlsExpiresAt.UTC().Format(time.RFC3339)
			ep.TLSExpiresAt = &s
		}
		reconcileEndpointDNS(&ep, storedDNSStatus)
		payload.Endpoints = append(payload.Endpoints, ep)
	}
	if err := epRows.Err(); err != nil {
		return payload, err
	}

	return payload, nil
}

// GetDeploymentInstance looks up a single deployment instance by ID.
func (s *PGStore) GetDeploymentInstance(ctx context.Context, instanceID string) (*protocol.DeploymentInstance, error) {
	var (
		inst      protocol.DeploymentInstance
		updatedAt time.Time
		metaRaw   []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, service_id, host_id, runtime_type, target_object_id,
		       process_name, status, version, port, updated_at, note,
		       managed_by, provider_meta_json
		FROM deployment_instances
		WHERE id = $1
	`, instanceID).Scan(
		&inst.ID, &inst.ServiceID, &inst.HostID, &inst.RuntimeType, &inst.TargetObjectID,
		&inst.ProcessName, &inst.Status, &inst.Version, &inst.Port, &updatedAt, &inst.Note,
		&inst.ManagedBy, &metaRaw,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get deployment instance %s: %w", instanceID, err)
	}
	inst.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
	if len(metaRaw) > 0 {
		var meta map[string]string
		if json.Unmarshal(metaRaw, &meta) == nil && len(meta) > 0 {
			inst.ProviderMeta = meta
		}
	}
	return &inst, nil
}

// UpdateDeploymentInstanceStatus updates the status and timestamp of a deployment instance.
func (s *PGStore) UpdateDeploymentInstanceStatus(ctx context.Context, instanceID, status string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE deployment_instances
		SET status = $2, updated_at = $3
		WHERE id = $1
	`, instanceID, status, now.UTC())
	if err != nil {
		return fmt.Errorf("update deployment instance %s status: %w", instanceID, err)
	}
	return nil
}

// ApplyDiscoveryPlan idempotently upserts discovered projects, services, instances,
// registered domains, hostname endpoints, and single-point observations in one transaction.
func (s *PGStore) ApplyDiscoveryPlan(ctx context.Context, hostID string, plan DiscoveryPlan, now time.Time) (DiscoveryApplyStats, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return DiscoveryApplyStats{}, fmt.Errorf("begin discovery tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ts := now.UTC()
	var stats DiscoveryApplyStats

	for _, p := range plan.Projects {
		env := p.Environment
		if env == "" {
			env = "production"
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO projects (id, name, code, owner, environment, description, source, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, 'discovered', $7, $7)
			ON CONFLICT (id) DO UPDATE SET
				name = EXCLUDED.name,
				description = EXCLUDED.description,
				updated_at = EXCLUDED.updated_at
			WHERE projects.source = 'discovered'
		`, p.ID, p.Name, p.Code, p.Owner, env, p.Description, ts)
		if err != nil {
			return stats, fmt.Errorf("upsert discovered project %s: %w", p.ID, err)
		}
		stats.ProjectsUpserted++
	}

	for _, svc := range plan.Services {
		tier := svc.Tier
		if tier == "" {
			tier = "standard"
		}
		rollup := svc.RuntimeRollupStatus
		if rollup == "" {
			rollup = "unknown"
		}
		checkJSON, _ := json.Marshal(svc.EntryCheck)
		_, err := tx.Exec(ctx, `
			INSERT INTO business_services (
				id, project_id, name, summary, tier, runtime_rollup_status,
				entry_check_json, ops_note, source, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, 'discovered', $9, $9)
			ON CONFLICT (id) DO UPDATE SET
				project_id = EXCLUDED.project_id,
				name = EXCLUDED.name,
				summary = EXCLUDED.summary,
				runtime_rollup_status = EXCLUDED.runtime_rollup_status,
				entry_check_json = CASE
					WHEN COALESCE(EXCLUDED.entry_check_json->>'url', '') <> '' THEN EXCLUDED.entry_check_json
					WHEN COALESCE(business_services.entry_check_json->>'url', '') <> '' THEN business_services.entry_check_json
					WHEN EXCLUDED.entry_check_json <> '{}'::jsonb THEN EXCLUDED.entry_check_json
					ELSE business_services.entry_check_json
				END,
				updated_at = EXCLUDED.updated_at
			WHERE business_services.source = 'discovered'
		`, svc.ID, svc.ProjectID, svc.Name, svc.Summary, tier, rollup, string(checkJSON), svc.OpsNote, ts)
		if err != nil {
			return stats, fmt.Errorf("upsert discovered service %s: %w", svc.ID, err)
		}
		stats.ServicesUpserted++
	}

	for _, inst := range plan.Instances {
		metaBytes := []byte("{}")
		if len(inst.ProviderMeta) > 0 {
			if b, err := json.Marshal(inst.ProviderMeta); err == nil {
				metaBytes = b
			}
		}
		status := inst.Status
		if status == "" {
			status = "unknown"
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO deployment_instances (
				id, service_id, host_id, runtime_type, target_object_id,
				process_name, status, version, port, note, managed_by,
				provider_meta_json, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb, $13)
			ON CONFLICT (host_id, runtime_type, target_object_id) DO UPDATE SET
				service_id = EXCLUDED.service_id,
				process_name = EXCLUDED.process_name,
				status = EXCLUDED.status,
				version = EXCLUDED.version,
				port = EXCLUDED.port,
				note = EXCLUDED.note,
				managed_by = EXCLUDED.managed_by,
				provider_meta_json = EXCLUDED.provider_meta_json,
				updated_at = EXCLUDED.updated_at
		`,
			inst.ID, inst.ServiceID, hostID, inst.RuntimeType, inst.TargetObjectID,
			inst.ProcessName, status, inst.Version, inst.Port, inst.Note, inst.ManagedBy,
			string(metaBytes), ts,
		)
		if err != nil {
			return stats, fmt.Errorf("upsert discovered instance %s (%s): %w", inst.ID, inst.TargetObjectID, err)
		}
		stats.InstancesUpserted++
	}

	// Recompute runtime_rollup_status across ALL hosts' instances for every touched service.
	touchedSvcIDs := make(map[string]struct{}, len(plan.Services))
	for _, svc := range plan.Services {
		touchedSvcIDs[svc.ID] = struct{}{}
	}
	for _, inst := range plan.Instances {
		if inst.ServiceID != "" {
			touchedSvcIDs[inst.ServiceID] = struct{}{}
		}
	}
	for svcID := range touchedSvcIDs {
		rows, qErr := tx.Query(ctx, `
			SELECT status, provider_meta_json
			FROM deployment_instances
			WHERE service_id = $1
		`, svcID)
		if qErr != nil {
			return stats, fmt.Errorf("query instances for rollup %s: %w", svcID, qErr)
		}
		var allInsts []protocol.DeploymentInstance
		for rows.Next() {
			var st string
			var metaRaw []byte
			if scanErr := rows.Scan(&st, &metaRaw); scanErr == nil {
				di := protocol.DeploymentInstance{Status: st}
				if len(metaRaw) > 0 {
					var meta map[string]string
					if json.Unmarshal(metaRaw, &meta) == nil && len(meta) > 0 {
						di.ProviderMeta = meta
					}
				}
				allInsts = append(allInsts, di)
			}
		}
		rows.Close()
		if len(allInsts) > 0 {
			rollup := ComputeServiceRollupStatus(allInsts)
			if _, uErr := tx.Exec(ctx, `
				UPDATE business_services
				SET runtime_rollup_status = $2, updated_at = $3
				WHERE id = $1
			`, svcID, rollup, ts); uErr != nil {
				return stats, fmt.Errorf("update multi-host rollup for %s: %w", svcID, uErr)
			}
		}
	}

	// Track actual persisted domain IDs (in case a domain already existed with a different ID).
	domainIDMap := make(map[string]string, len(plan.Domains))
	for _, dom := range plan.Domains {
		nsJSON, _ := json.Marshal(dom.Nameservers)
		if len(dom.Nameservers) == 0 {
			nsJSON = []byte("[]")
		}
		status := dom.Status
		if status == "" {
			status = "active"
		}
		var actualID string
		err := tx.QueryRow(ctx, `
			INSERT INTO registered_domains (
				id, domain, registrar, auto_renew, registered_at, expires_at,
				nameservers_json, dnssec, status, owner_note, source, created_at, updated_at
			) VALUES ($1, $2, $3, $4, NULL, NULL, $5::jsonb, $6, $7, $8, 'discovered', $9, $9)
			ON CONFLICT (domain) DO UPDATE SET
				registrar = CASE WHEN registered_domains.registrar LIKE '待接入（%' THEN '' ELSE registered_domains.registrar END,
				owner_note = CASE WHEN registered_domains.owner_note LIKE '由主宿主机 Nginx 站点自动发现%' THEN '' ELSE registered_domains.owner_note END,
				updated_at = EXCLUDED.updated_at
			RETURNING id
		`, dom.ID, dom.Domain, dom.Registrar, dom.AutoRenew, string(nsJSON), dom.DNSSEC, status, dom.OwnerNote, ts).Scan(&actualID)
		if err != nil {
			return stats, fmt.Errorf("upsert discovered domain %s: %w", dom.Domain, err)
		}
		domainIDMap[dom.ID] = actualID
		stats.DomainsUpserted++
	}

	endpointIDMap := make(map[string]string, len(plan.Endpoints))
	for _, ep := range plan.Endpoints {
		domID := ep.RegisteredDomainID
		if mapped, ok := domainIDMap[domID]; ok {
			domID = mapped
		}
		var linkedSvc *string
		if strings.TrimSpace(ep.LinkedServiceID) != "" {
			s := strings.TrimSpace(ep.LinkedServiceID)
			linkedSvc = &s
			stats.LinkedEndpoints++
		}
		var linkedHost *string
		if strings.TrimSpace(ep.LinkedHostID) != "" {
			h := strings.TrimSpace(ep.LinkedHostID)
			linkedHost = &h
		}
		var linkedNginx *string
		if strings.TrimSpace(ep.LinkedNginxSiteID) != "" {
			n := strings.TrimSpace(ep.LinkedNginxSiteID)
			linkedNginx = &n
		}
		recType := ep.RecordType
		if recType == "" {
			recType = "A"
		}

		var actualEPID string
		err := tx.QueryRow(ctx, `
			INSERT INTO hostname_endpoints (
				id, fqdn, registered_domain_id, record_type, expected_value,
				linked_service_id, linked_host_id, linked_nginx_site_id,
				single_point_disclaimer, diagnostic_note, source, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'discovered', $11, $11)
			ON CONFLICT (fqdn) DO UPDATE SET
				registered_domain_id = EXCLUDED.registered_domain_id,
				linked_service_id = COALESCE(EXCLUDED.linked_service_id, hostname_endpoints.linked_service_id),
				linked_host_id = EXCLUDED.linked_host_id,
				linked_nginx_site_id = EXCLUDED.linked_nginx_site_id,
				single_point_disclaimer = EXCLUDED.single_point_disclaimer,
				diagnostic_note = EXCLUDED.diagnostic_note,
				updated_at = EXCLUDED.updated_at
			RETURNING id
		`,
			ep.ID, ep.FQDN, domID, recType, ep.ExpectedValue,
			linkedSvc, linkedHost, linkedNginx,
			ep.SinglePointDisclaimer, ep.DiagnosticNote, ts,
		).Scan(&actualEPID)
		if err != nil {
			return stats, fmt.Errorf("upsert discovered endpoint %s: %w", ep.FQDN, err)
		}
		endpointIDMap[ep.ID] = actualEPID
		stats.EndpointsUpserted++
	}

	for _, obs := range plan.Observations {
		epID := obs.EndpointID
		if mapped, ok := endpointIDMap[epID]; ok {
			epID = mapped
		}
		tlsStatus := obs.TLSStatus
		if tlsStatus == "" {
			tlsStatus = "none"
		}
		health := obs.EndpointHealth
		if health == "" {
			health = "unknown"
		}
		obsVal := obs.ObservedValue
		obsMatch := obs.DNSMatch
		obsStatus := obs.DNSStatus
		obsFrom := obs.ObservedFrom

		// Discovery only performs A/AAAA IP lookups; do not downgrade a verified CNAME
		// observation (from an explicit CNAME probe) back to an unverified IP-only row.
		if obsVal != nil && (obsStatus == "" || obsStatus == DNSStatusUnverified) && allValuesAreIPs(splitObservedValues(*obsVal)) {
			var (
				epRecType     string
				prevObsVal    *string
				prevDNSMatch  bool
				prevDNSStatus string
				prevObsFrom   string
			)
			if qerr := tx.QueryRow(ctx, `
				SELECT e.record_type, o.observed_value, o.dns_match, o.dns_status, o.observed_from
				FROM hostname_endpoints e
				JOIN endpoint_observations o ON o.endpoint_id = e.id
				WHERE e.id = $1
				ORDER BY o.observed_at DESC, o.id DESC
				LIMIT 1
			`, epID).Scan(&epRecType, &prevObsVal, &prevDNSMatch, &prevDNSStatus, &prevObsFrom); qerr == nil {
				if strings.EqualFold(strings.TrimSpace(epRecType), "CNAME") &&
					normalizeDNSStatus(prevDNSStatus) == DNSStatusMatched &&
					prevObsVal != nil && strings.TrimSpace(*prevObsVal) != "" {
					v := *prevObsVal
					obsVal = &v
					obsMatch = prevDNSMatch
					obsStatus = prevDNSStatus
					if strings.TrimSpace(prevObsFrom) != "" {
						obsFrom = prevObsFrom
					}
				}
			}
		}

		_, err := tx.Exec(ctx, `
			INSERT INTO endpoint_observations (
				endpoint_id, observed_value, dns_match, dns_status, observed_from, observed_at,
				tls_status, tls_issuer, tls_expires_at, tls_days_left,
				http_status, http_latency_ms, endpoint_health
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULL, $9, $10, NULL, $11)
		`,
			epID, obsVal, obsMatch, obsStatus, obsFrom, obs.ObservedAt.UTC(),
			tlsStatus, obs.TLSIssuer, obs.TLSDaysLeft, obs.HTTPStatus, health,
		)
		if err != nil {
			return stats, fmt.Errorf("insert endpoint observation %s: %w", epID, err)
		}
	}

	// Prune orphaned auto-discovered services (0 deployment_instances) and projects
	// (0 business_services) cleanly without ever deleting deployment_instances.
	if _, err := tx.Exec(ctx, `
		UPDATE hostname_endpoints
		SET linked_service_id = NULL, updated_at = $1
		WHERE linked_service_id IN (
			SELECT bs.id
			FROM business_services bs
			WHERE bs.source = 'discovered'
			  AND NOT EXISTS (
				SELECT 1 FROM deployment_instances di WHERE di.service_id = bs.id
			  )
		)
	`, ts); err != nil {
		return stats, fmt.Errorf("unlink orphaned discovered services: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM business_services bs
		WHERE bs.source = 'discovered'
		  AND NOT EXISTS (
			SELECT 1 FROM deployment_instances di WHERE di.service_id = bs.id
		  )
	`); err != nil {
		return stats, fmt.Errorf("prune orphaned discovered services: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM projects p
		WHERE p.source = 'discovered'
		  AND NOT EXISTS (
			SELECT 1 FROM business_services bs WHERE bs.project_id = p.id
		  )
	`); err != nil {
		return stats, fmt.Errorf("prune orphaned discovered projects: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return stats, fmt.Errorf("commit discovery plan: %w", err)
	}
	return stats, nil
}

func marshalOptionalJSON(present bool, v any) (*string, error) {
	if !present {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal jsonb: %w", err)
	}
	s := string(b)
	return &s, nil
}

// UpdateHostMeta updates mutable host metadata fields and appends a host_update audit log.
func (s *PGStore) UpdateHostMeta(
	ctx context.Context,
	hostID string,
	req protocol.UpdateHostRequest,
	now time.Time,
) (*protocol.ServerNode, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin update host meta tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var updatedName string
	err = tx.QueryRow(ctx, `
		UPDATE hosts
		SET name     = COALESCE(NULLIF($2, ''), name),
		    region   = COALESCE(NULLIF($3, ''), region),
		    provider = COALESCE(NULLIF($4, ''), provider),
		    role     = COALESCE(NULLIF($5, ''), role),
		    ip       = COALESCE(NULLIF($6, ''), ip),
		    updated_at = $7
		WHERE id = $1
		RETURNING name
	`,
		hostID,
		strings.TrimSpace(req.Name),
		strings.TrimSpace(req.Region),
		strings.TrimSpace(req.Provider),
		strings.TrimSpace(req.Role),
		strings.TrimSpace(req.IP),
		now.UTC(),
	).Scan(&updatedName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("update host %s metadata: %w", hostID, err)
	}

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	var changed []string
	if strings.TrimSpace(req.Name) != "" {
		changed = append(changed, "name")
	}
	if strings.TrimSpace(req.Region) != "" {
		changed = append(changed, "region")
	}
	if strings.TrimSpace(req.Provider) != "" {
		changed = append(changed, "provider")
	}
	if strings.TrimSpace(req.Role) != "" {
		changed = append(changed, "role")
	}
	if strings.TrimSpace(req.IP) != "" {
		changed = append(changed, "ip")
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO audit_logs (
			id, created_at, actor, host_id, target_type, target_label,
			action, result, detail, via_confirmation
		) VALUES ($1, $2, $3, $4, 'host', $5, 'host_update', 'success', $6, FALSE)
	`,
		NewID("aud"),
		now.UTC(),
		actor,
		hostID,
		fmt.Sprintf("%s (%s)", updatedName, hostID),
		fmt.Sprintf("已更新主机元数据字段：%s。", strings.Join(changed, ", ")),
	)
	if err != nil {
		return nil, fmt.Errorf("insert host_update audit log: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit update host meta: %w", err)
	}

	return s.GetHost(ctx, hostID, now)
}

// ListHostCredentials returns non-sensitive credential metadata for a host, sorted newest first.
// Security invariant: NEVER selects or returns token_hash or plaintext tokens.
func (s *PGStore) ListHostCredentials(ctx context.Context, hostID string) ([]protocol.HostCredentialSummary, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hosts WHERE id = $1)`, hostID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("check host existence: %w", err)
	}
	if !exists {
		return nil, ErrNotFound
	}

	rows, err := s.pool.Query(ctx, `
		SELECT credential_id, host_id, label, created_at, last_used_at, revoked_at
		FROM host_credentials
		WHERE host_id = $1
		ORDER BY created_at DESC, credential_id DESC
	`, hostID)
	if err != nil {
		return nil, fmt.Errorf("list host credentials: %w", err)
	}
	defer rows.Close()

	items := []protocol.HostCredentialSummary{}
	for rows.Next() {
		var (
			credID     string
			hID        string
			label      string
			createdAt  time.Time
			lastUsedAt *time.Time
			revokedAt  *time.Time
		)
		if err := rows.Scan(&credID, &hID, &label, &createdAt, &lastUsedAt, &revokedAt); err != nil {
			return nil, fmt.Errorf("scan host credential: %w", err)
		}
		items = append(items, protocol.HostCredentialSummary{
			CredentialID: credID,
			HostID:       hID,
			Label:        label,
			CreatedAt:    createdAt.UTC().Format(time.RFC3339),
			LastUsedAt:   formatTimestamp(lastUsedAt),
			RevokedAt:    formatTimestamp(revokedAt),
			Active:       revokedAt == nil,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate host credentials: %w", err)
	}
	return items, nil
}

// RotateHostCredential mints a new per-host credential (optionally revoking existing active
// credentials for that host) and records an append-only credential_rotate audit entry.
func (s *PGStore) RotateHostCredential(
	ctx context.Context,
	hostID, label string,
	revokeExisting bool,
	cred GeneratedCredential,
	actor string,
	now time.Time,
) (protocol.RotateCredentialResponse, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.RotateCredentialResponse{}, fmt.Errorf("begin rotate credential tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var hostName string
	if err := tx.QueryRow(ctx, `SELECT name FROM hosts WHERE id = $1`, hostID).Scan(&hostName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return protocol.RotateCredentialResponse{}, ErrNotFound
		}
		return protocol.RotateCredentialResponse{}, fmt.Errorf("lookup host for rotate: %w", err)
	}

	ts := now.UTC()
	var revokedCount int64
	if revokeExisting {
		tag, err := tx.Exec(ctx, `
			UPDATE host_credentials
			SET revoked_at = $1
			WHERE host_id = $2 AND revoked_at IS NULL
		`, ts, hostID)
		if err != nil {
			return protocol.RotateCredentialResponse{}, fmt.Errorf("revoke existing credentials: %w", err)
		}
		revokedCount = tag.RowsAffected()
	}

	lbl := strings.TrimSpace(label)
	if lbl == "" {
		lbl = "轮换凭据"
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO host_credentials (credential_id, host_id, token_hash, label, created_at)
		VALUES ($1, $2, $3, $4, $5)
	`, cred.CredentialID, hostID, cred.TokenHash, lbl, ts)
	if err != nil {
		return protocol.RotateCredentialResponse{}, fmt.Errorf("insert rotated credential: %w", err)
	}

	if strings.TrimSpace(actor) == "" {
		actor = "admin"
	}
	detail := fmt.Sprintf("已为主机 %s 签发新只读探针凭据 %s（仅持久化 SHA-256 哈希，未吊销旧凭据）。", hostID, cred.CredentialID)
	if revokeExisting {
		detail = fmt.Sprintf("已为主机 %s 轮换只读探针凭据 %s，并吊销 %d 个既有活跃凭据（仅持久化 SHA-256 哈希）。", hostID, cred.CredentialID, revokedCount)
	}

	auditID := NewID("aud")
	targetLabel := fmt.Sprintf("%s (%s)", hostName, cred.CredentialID)
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_logs (
			id, created_at, actor, host_id, target_type, target_label,
			action, result, detail, via_confirmation
		) VALUES ($1, $2, $3, $4, 'host', $5, 'credential_rotate', 'success', $6, TRUE)
	`, auditID, ts, actor, hostID, targetLabel, detail)
	if err != nil {
		return protocol.RotateCredentialResponse{}, fmt.Errorf("insert credential_rotate audit log: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.RotateCredentialResponse{}, fmt.Errorf("commit rotate credential: %w", err)
	}

	return protocol.RotateCredentialResponse{
		OK:           true,
		HostID:       hostID,
		CredentialID: cred.CredentialID,
		Token:        cred.Token,
		CreatedAt:    ts.Format(time.RFC3339),
		AuditLog: protocol.AuditLogEntry{
			ID:              auditID,
			Timestamp:       ts.Format(time.RFC3339),
			Actor:           actor,
			HostID:          hostID,
			TargetType:      "host",
			TargetLabel:     targetLabel,
			Action:          "credential_rotate",
			Result:          protocol.AuditResultSuccess,
			Detail:          detail,
			ViaConfirmation: true,
		},
	}, nil
}

// GetHostSSHConfig loads the per-host master SSH target config from host_ssh_configs.
func (s *PGStore) GetHostSSHConfig(ctx context.Context, hostID string) (*HostSSHConfigRecord, error) {
	var rec HostSSHConfigRecord
	err := s.pool.QueryRow(ctx, `
		SELECT host_id, ssh_host, ssh_port, ssh_user, pubkey_installed,
		       last_test_status, last_test_error, last_tested_at
		FROM host_ssh_configs
		WHERE host_id = $1
	`, hostID).Scan(
		&rec.HostID,
		&rec.SSHHost,
		&rec.SSHPort,
		&rec.SSHUser,
		&rec.PubkeyInstalled,
		&rec.LastTestStatus,
		&rec.LastTestError,
		&rec.LastTestedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get host ssh config %s: %w", hostID, err)
	}
	return &rec, nil
}

// UpsertHostSSHConfig saves per-host master SSH target settings into host_ssh_configs.
func (s *PGStore) UpsertHostSSHConfig(ctx context.Context, rec HostSSHConfigRecord, now time.Time) (*HostSSHConfigRecord, error) {
	status := strings.TrimSpace(rec.LastTestStatus)
	if status == "" {
		status = "unknown"
	}
	var saved HostSSHConfigRecord
	err := s.pool.QueryRow(ctx, `
		INSERT INTO host_ssh_configs (
			host_id, ssh_host, ssh_port, ssh_user, pubkey_installed,
			last_test_status, last_test_error, last_tested_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (host_id) DO UPDATE SET
			ssh_host = EXCLUDED.ssh_host,
			ssh_port = EXCLUDED.ssh_port,
			ssh_user = EXCLUDED.ssh_user,
			pubkey_installed = EXCLUDED.pubkey_installed,
			updated_at = EXCLUDED.updated_at
		RETURNING host_id, ssh_host, ssh_port, ssh_user, pubkey_installed,
		          last_test_status, last_test_error, last_tested_at
	`,
		rec.HostID,
		strings.TrimSpace(rec.SSHHost),
		rec.SSHPort,
		strings.TrimSpace(rec.SSHUser),
		rec.PubkeyInstalled,
		status,
		rec.LastTestError,
		rec.LastTestedAt,
		now.UTC(),
	).Scan(
		&saved.HostID,
		&saved.SSHHost,
		&saved.SSHPort,
		&saved.SSHUser,
		&saved.PubkeyInstalled,
		&saved.LastTestStatus,
		&saved.LastTestError,
		&saved.LastTestedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("upsert host ssh config %s: %w", rec.HostID, err)
	}
	return &saved, nil
}

// UpdateHostSSHTestResult persists SSH connectivity test status/error/timestamp,
// sets pubkey_installed=true when verified, and backfills hosts.ip if empty.
func (s *PGStore) UpdateHostSSHTestResult(
	ctx context.Context,
	hostID, sshHost string,
	sshPort int,
	sshUser, status, errMsg string,
	setPubkeyInstalled bool,
	testedAt time.Time,
) error {
	ts := testedAt.UTC()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin update ssh test result tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `
		INSERT INTO host_ssh_configs (
			host_id, ssh_host, ssh_port, ssh_user, pubkey_installed,
			last_test_status, last_test_error, last_tested_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
		ON CONFLICT (host_id) DO UPDATE SET
			ssh_host = EXCLUDED.ssh_host,
			ssh_port = EXCLUDED.ssh_port,
			ssh_user = EXCLUDED.ssh_user,
			pubkey_installed = CASE WHEN EXCLUDED.pubkey_installed THEN TRUE ELSE host_ssh_configs.pubkey_installed END,
			last_test_status = EXCLUDED.last_test_status,
			last_test_error = EXCLUDED.last_test_error,
			last_tested_at = EXCLUDED.last_tested_at,
			updated_at = EXCLUDED.updated_at
	`, hostID, strings.TrimSpace(sshHost), sshPort, strings.TrimSpace(sshUser), setPubkeyInstalled, status, errMsg, ts)
	if err != nil {
		return fmt.Errorf("upsert host ssh test result %s: %w", hostID, err)
	}

	if status == "ok" && strings.TrimSpace(sshHost) != "" && !isNonPublicHostname(sshHost) {
		_, err = tx.Exec(ctx, `
			UPDATE hosts
			SET ip = $2, updated_at = $3
			WHERE id = $1 AND (ip IS NULL OR btrim(ip) = '')
		`, hostID, strings.TrimSpace(sshHost), ts)
		if err != nil {
			return fmt.Errorf("backfill host ip %s: %w", hostID, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit ssh test result: %w", err)
	}
	return nil
}

// PluginExists checks whether pluginID is "kernel" or a registered plugin in plugin_configs.
func (s *PGStore) PluginExists(ctx context.Context, pluginID string) (bool, error) {
	if pluginID == "kernel" {
		return true, nil
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM plugin_configs WHERE id = $1)`, pluginID).Scan(&exists); err != nil {
		return false, fmt.Errorf("check plugin existence %s: %w", pluginID, err)
	}
	return exists, nil
}

// GetPluginSetting loads a scoped plugin_settings row (default scope "global").
func (s *PGStore) GetPluginSetting(ctx context.Context, pluginID, scopeHostID string) (*PluginSettingsRecord, error) {
	scope := normalizePluginSettingsScope(scopeHostID)
	var (
		encConfig string
		cfgRaw    []byte
		encRaw    []byte
		maskedRaw []byte
		updatedBy string
		updatedAt time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT encrypted_config, config_json, secrets_enc_json, secrets_masked_json, updated_by, updated_at
		FROM plugin_settings
		WHERE plugin_id = $1 AND scope_host_id = $2
	`, pluginID, scope).Scan(&encConfig, &cfgRaw, &encRaw, &maskedRaw, &updatedBy, &updatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get plugin setting %s (%s): %w", pluginID, scope, err)
	}

	rec := &PluginSettingsRecord{
		PluginID:        pluginID,
		ScopeHostID:     scope,
		EncryptedConfig: encConfig,
		Config:          map[string]string{},
		SecretsEnc:      map[string]string{},
		SecretsMasked:   map[string]string{},
		UpdatedBy:       updatedBy,
		UpdatedAt:       &updatedAt,
	}
	if len(cfgRaw) > 0 {
		_ = json.Unmarshal(cfgRaw, &rec.Config)
	}
	if len(encRaw) > 0 {
		_ = json.Unmarshal(encRaw, &rec.SecretsEnc)
	}
	if len(maskedRaw) > 0 {
		_ = json.Unmarshal(maskedRaw, &rec.SecretsMasked)
	}
	return rec, nil
}

// UpsertPluginSetting inserts or updates a scoped plugin_settings row.
func (s *PGStore) UpsertPluginSetting(ctx context.Context, rec PluginSettingsRecord, now time.Time) (*PluginSettingsRecord, error) {
	if err := upsertPluginSetting(ctx, s.pool, rec, now); err != nil {
		return nil, err
	}
	return s.GetPluginSetting(ctx, rec.PluginID, normalizePluginSettingsScope(rec.ScopeHostID))
}

// UpsertPluginSettingAudited 在同一事务内保存设置并追加审计；审计失败时设置不变。
func (s *PGStore) UpsertPluginSettingAudited(ctx context.Context, rec PluginSettingsRecord, now time.Time, audit AuditLogInput) (*PluginSettingsRecord, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin plugin setting tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := upsertPluginSetting(ctx, tx, rec, now); err != nil {
		return nil, err
	}
	if _, err := insertAuditLog(ctx, tx, audit); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit plugin setting: %w", err)
	}
	return s.GetPluginSetting(ctx, rec.PluginID, normalizePluginSettingsScope(rec.ScopeHostID))
}

func upsertPluginSetting(ctx context.Context, q pgExecer, rec PluginSettingsRecord, now time.Time) error {
	scope := normalizePluginSettingsScope(rec.ScopeHostID)
	if rec.Config == nil {
		rec.Config = map[string]string{}
	}
	if rec.SecretsEnc == nil {
		rec.SecretsEnc = map[string]string{}
	}
	if rec.SecretsMasked == nil {
		rec.SecretsMasked = map[string]string{}
	}
	cfgBytes, err := json.Marshal(rec.Config)
	if err != nil {
		return fmt.Errorf("marshal plugin config_json: %w", err)
	}
	encBytes, err := json.Marshal(rec.SecretsEnc)
	if err != nil {
		return fmt.Errorf("marshal plugin secrets_enc_json: %w", err)
	}
	maskedBytes, err := json.Marshal(rec.SecretsMasked)
	if err != nil {
		return fmt.Errorf("marshal plugin secrets_masked_json: %w", err)
	}

	ts := now.UTC()
	_, err = q.Exec(ctx, `
		INSERT INTO plugin_settings (
			plugin_id, scope_host_id, encrypted_config,
			config_json, secrets_enc_json, secrets_masked_json,
			updated_by, updated_at
		) VALUES ($1, $2, $3, $4::jsonb, $5::jsonb, $6::jsonb, $7, $8)
		ON CONFLICT (plugin_id, scope_host_id) DO UPDATE SET
			encrypted_config = EXCLUDED.encrypted_config,
			config_json = EXCLUDED.config_json,
			secrets_enc_json = EXCLUDED.secrets_enc_json,
			secrets_masked_json = EXCLUDED.secrets_masked_json,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at
	`, rec.PluginID, scope, rec.EncryptedConfig, string(cfgBytes), string(encBytes), string(maskedBytes), rec.UpdatedBy, ts)
	if err != nil {
		return fmt.Errorf("upsert plugin setting %s (%s): %w", rec.PluginID, scope, err)
	}
	return nil
}

// DeletePluginSetting removes a scoped plugin_settings row.
func (s *PGStore) DeletePluginSetting(ctx context.Context, pluginID, scopeHostID string) error {
	removed, err := deletePluginSetting(ctx, s.pool, pluginID, scopeHostID)
	if err != nil {
		return err
	}
	if !removed {
		return ErrNotFound
	}
	return nil
}

// DeletePluginSettingAudited 在同一事务内清除设置并追加审计；没有设置时仍记录本次清除。
func (s *PGStore) DeletePluginSettingAudited(ctx context.Context, pluginID, scopeHostID string, audit AuditLogInput) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin plugin setting delete tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := deletePluginSetting(ctx, tx, pluginID, scopeHostID); err != nil {
		return err
	}
	if _, err := insertAuditLog(ctx, tx, audit); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit plugin setting delete: %w", err)
	}
	return nil
}

func deletePluginSetting(ctx context.Context, q pgExecer, pluginID, scopeHostID string) (bool, error) {
	scope := normalizePluginSettingsScope(scopeHostID)
	tag, err := q.Exec(ctx, `
		DELETE FROM plugin_settings
		WHERE plugin_id = $1 AND scope_host_id = $2
	`, pluginID, scope)
	if err != nil {
		return false, fmt.Errorf("delete plugin setting %s (%s): %w", pluginID, scope, err)
	}
	return tag.RowsAffected() > 0, nil
}

// ListPluginSettings returns all scoped plugin_settings rows for pluginID
// (or across all plugins when pluginID is empty), ordered deterministically.
func (s *PGStore) ListPluginSettings(ctx context.Context, pluginID string) ([]PluginSettingsRecord, error) {
	pluginID = strings.TrimSpace(pluginID)
	rows, err := s.pool.Query(ctx, `
		SELECT plugin_id, scope_host_id, encrypted_config,
		       config_json, secrets_enc_json, secrets_masked_json,
		       updated_by, updated_at
		FROM plugin_settings
		WHERE ($1 = '' OR plugin_id = $1)
		ORDER BY plugin_id ASC, scope_host_id ASC
	`, pluginID)
	if err != nil {
		return nil, fmt.Errorf("list plugin settings %s: %w", pluginID, err)
	}
	defer rows.Close()

	out := make([]PluginSettingsRecord, 0)
	for rows.Next() {
		var (
			pid       string
			scope     string
			encConfig string
			cfgRaw    []byte
			encRaw    []byte
			maskedRaw []byte
			updatedBy string
			updatedAt time.Time
		)
		if err := rows.Scan(&pid, &scope, &encConfig, &cfgRaw, &encRaw, &maskedRaw, &updatedBy, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan plugin setting row: %w", err)
		}
		ts := updatedAt
		rec := PluginSettingsRecord{
			PluginID:        pid,
			ScopeHostID:     normalizePluginSettingsScope(scope),
			EncryptedConfig: encConfig,
			Config:          map[string]string{},
			SecretsEnc:      map[string]string{},
			SecretsMasked:   map[string]string{},
			UpdatedBy:       updatedBy,
			UpdatedAt:       &ts,
		}
		if len(cfgRaw) > 0 {
			_ = json.Unmarshal(cfgRaw, &rec.Config)
		}
		if len(encRaw) > 0 {
			_ = json.Unmarshal(encRaw, &rec.SecretsEnc)
		}
		if len(maskedRaw) > 0 {
			_ = json.Unmarshal(maskedRaw, &rec.SecretsMasked)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate plugin setting rows: %w", err)
	}
	return out, nil
}

// GetPluginSettings loads global config and encrypted/masked secrets from plugin_settings.
func (s *PGStore) GetPluginSettings(ctx context.Context, pluginID string) (*PluginSettingsRecord, error) {
	return s.GetPluginSetting(ctx, pluginID, PluginSettingsScopeGlobal)
}

// UpsertPluginSettings saves global non-sensitive config and AES-256-GCM encrypted secrets into plugin_settings.
func (s *PGStore) UpsertPluginSettings(ctx context.Context, rec PluginSettingsRecord, now time.Time) (*PluginSettingsRecord, error) {
	if strings.TrimSpace(rec.ScopeHostID) == "" {
		rec.ScopeHostID = PluginSettingsScopeGlobal
	}
	return s.UpsertPluginSetting(ctx, rec, now)
}

// ============================================================================
// Authoritative DNS Provider Domains, Records & Endpoint Probes
// ============================================================================

func (s *PGStore) GetRegisteredDomain(ctx context.Context, domainID string, now time.Time) (*protocol.RegisteredDomain, error) {
	var (
		d            protocol.RegisteredDomain
		registeredAt *time.Time
		expiresAt    *time.Time
		lastSyncedAt *time.Time
		nsRaw        []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT d.id, d.domain, d.registrar, d.auto_renew, d.registered_at, d.expires_at,
		       d.nameservers_json, d.dnssec, d.status, d.owner_note,
		       d.provider, d.provider_zone_id, d.provider_account_id, d.provider_account_name,
		       d.last_synced_at, d.sync_error,
		       (SELECT COUNT(*) FROM domain_dns_records r WHERE r.registered_domain_id = d.id) AS record_count
		FROM registered_domains d
		WHERE d.id = $1
	`, domainID).Scan(
		&d.ID, &d.Domain, &d.Registrar, &d.AutoRenew, &registeredAt, &expiresAt,
		&nsRaw, &d.DNSSEC, &d.Status, &d.OwnerNote,
		&d.Provider, &d.ProviderZoneID, &d.ProviderAccountID, &d.ProviderAccountName,
		&lastSyncedAt, &d.SyncError, &d.RecordCount,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get registered domain %s: %w", domainID, err)
	}
	d.RegisteredAt = formatTimestamp(registeredAt)
	d.ExpiresAt = formatTimestamp(expiresAt)
	d.LastSyncedAt = formatTimestamp(lastSyncedAt)
	if expiresAt != nil {
		d.DaysUntilExpiry = int(math.Floor(expiresAt.Sub(now).Hours() / 24.0))
	}
	d.Nameservers = []string{}
	if len(nsRaw) > 0 {
		_ = json.Unmarshal(nsRaw, &d.Nameservers)
		if d.Nameservers == nil {
			d.Nameservers = []string{}
		}
	}
	return &d, nil
}

func (s *PGStore) UpsertSyncedDomain(ctx context.Context, in SyncedDomainUpsert, now time.Time) (*protocol.RegisteredDomain, error) {
	domain := strings.ToLower(strings.TrimSpace(in.Domain))
	if domain == "" {
		return nil, fmt.Errorf("domain is required")
	}
	domID := "dom-" + slugify(domain)
	ts := in.SyncedAt.UTC()
	if ts.IsZero() {
		ts = now.UTC()
	}

	nsJSON := "[]"
	if len(in.Nameservers) > 0 {
		if b, err := json.Marshal(in.Nameservers); err == nil {
			nsJSON = string(b)
		}
	}

	autoRenewInsert := false
	if in.AutoRenew != nil {
		autoRenewInsert = *in.AutoRenew
	}
	dnssecInsert := false
	if in.DNSSEC != nil {
		dnssecInsert = *in.DNSSEC
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	switch status {
	case "active", "expiring_soon", "manual_renew":
	default:
		status = "active"
	}

	var actualID string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO registered_domains (
			id, domain, registrar, auto_renew, registered_at, expires_at,
			nameservers_json, dnssec, status, owner_note, source,
			provider, provider_zone_id, provider_account_id, provider_account_name,
			last_synced_at, sync_error,
			created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7::jsonb, $8, $9, '', 'discovered',
			$10, $11, $17, $18,
			$12, $13,
			$12, $12
		)
		ON CONFLICT (domain) DO UPDATE SET
			provider = CASE
				WHEN EXCLUDED.provider <> '' THEN EXCLUDED.provider
				WHEN $16 <> '' AND registered_domains.provider = $16
				     AND ($19 = '' OR registered_domains.provider_account_id = '' OR registered_domains.provider_account_id = $19)
					THEN ''
				ELSE registered_domains.provider
			END,
			provider_zone_id = CASE
				WHEN EXCLUDED.provider <> '' THEN EXCLUDED.provider_zone_id
				WHEN $16 <> '' AND registered_domains.provider = $16
				     AND ($19 = '' OR registered_domains.provider_account_id = '' OR registered_domains.provider_account_id = $19)
					THEN ''
				ELSE registered_domains.provider_zone_id
			END,
			provider_account_id = CASE
				WHEN EXCLUDED.provider <> '' THEN EXCLUDED.provider_account_id
				WHEN $16 <> '' AND registered_domains.provider = $16
				     AND ($19 = '' OR registered_domains.provider_account_id = '' OR registered_domains.provider_account_id = $19)
					THEN ''
				ELSE registered_domains.provider_account_id
			END,
			provider_account_name = CASE
				WHEN EXCLUDED.provider <> '' THEN EXCLUDED.provider_account_name
				WHEN $16 <> '' AND registered_domains.provider = $16
				     AND ($19 = '' OR registered_domains.provider_account_id = '' OR registered_domains.provider_account_id = $19)
					THEN ''
				ELSE registered_domains.provider_account_name
			END,
			registrar = CASE
				WHEN EXCLUDED.registrar IN ('', 'Cloudflare DNS', '阿里云 DNS', '腾讯云 DNS', 'DNSPod')
				     AND registered_domains.registrar NOT IN ('', 'Cloudflare DNS', '阿里云 DNS', '腾讯云 DNS', 'DNSPod')
				     AND registered_domains.registrar NOT LIKE '待接入（%'
					THEN registered_domains.registrar
				WHEN EXCLUDED.registrar <> '' THEN EXCLUDED.registrar
				WHEN registered_domains.registrar LIKE '待接入（%' THEN ''
				ELSE registered_domains.registrar
			END,
			owner_note = CASE
				WHEN registered_domains.owner_note LIKE '由主宿主机 Nginx 站点自动发现%' THEN ''
				ELSE registered_domains.owner_note
			END,
			auto_renew = COALESCE($14::boolean, registered_domains.auto_renew),
			registered_at = COALESCE(EXCLUDED.registered_at, registered_domains.registered_at),
			expires_at = COALESCE(EXCLUDED.expires_at, registered_domains.expires_at),
			nameservers_json = CASE WHEN EXCLUDED.nameservers_json <> '[]'::jsonb THEN EXCLUDED.nameservers_json ELSE registered_domains.nameservers_json END,
			dnssec = COALESCE($15::boolean, registered_domains.dnssec),
			status = EXCLUDED.status,
			last_synced_at = EXCLUDED.last_synced_at,
			sync_error = EXCLUDED.sync_error,
			updated_at = EXCLUDED.updated_at
		RETURNING id
	`,
		domID, domain, strings.TrimSpace(in.Registrar), autoRenewInsert, in.RegisteredAt, in.ExpiresAt,
		nsJSON, dnssecInsert, status,
		strings.TrimSpace(in.Provider), strings.TrimSpace(in.ProviderZoneID), ts, strings.TrimSpace(in.SyncError),
		in.AutoRenew, in.DNSSEC, strings.TrimSpace(in.ClearProvider),
		strings.TrimSpace(in.ProviderAccountID), strings.TrimSpace(in.ProviderAccountName), strings.TrimSpace(in.ClearAccountID),
	).Scan(&actualID)
	if err != nil {
		return nil, fmt.Errorf("upsert synced domain %s: %w", domain, err)
	}

	return s.GetRegisteredDomain(ctx, actualID, now)
}

func (s *PGStore) ReplaceDomainDNSRecords(
	ctx context.Context,
	domainID, provider string,
	records []protocol.DNSRecord,
	syncedAt time.Time,
) (int, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, fmt.Errorf("begin replace dns records tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ts := syncedAt.UTC()
	if _, err := tx.Exec(ctx, `
		DELETE FROM domain_dns_records
		WHERE registered_domain_id = $1 AND provider = $2
	`, domainID, provider); err != nil {
		return 0, fmt.Errorf("clear old dns records for %s: %w", domainID, err)
	}

	for _, rec := range records {
		id := strings.TrimSpace(rec.ID)
		if id == "" {
			id = fmt.Sprintf("dnsrec-%s-%s", provider, slugify(rec.ProviderRecordID))
		}
		rr := strings.TrimSpace(rec.RR)
		if rr == "" {
			rr = "@"
		}
		st := strings.TrimSpace(rec.Status)
		if st == "" {
			st = "active"
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO domain_dns_records (
				id, registered_domain_id, provider, provider_record_id,
				fqdn, rr, record_type, content, ttl, proxied, priority,
				line, status, remark, synced_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
			ON CONFLICT (registered_domain_id, provider, provider_record_id) DO UPDATE SET
				fqdn = EXCLUDED.fqdn,
				rr = EXCLUDED.rr,
				record_type = EXCLUDED.record_type,
				content = EXCLUDED.content,
				ttl = EXCLUDED.ttl,
				proxied = EXCLUDED.proxied,
				priority = EXCLUDED.priority,
				line = EXCLUDED.line,
				status = EXCLUDED.status,
				remark = EXCLUDED.remark,
				synced_at = EXCLUDED.synced_at
		`,
			id, domainID, provider, rec.ProviderRecordID,
			strings.ToLower(strings.TrimSpace(rec.FQDN)), rr, strings.ToUpper(strings.TrimSpace(rec.Type)),
			strings.TrimSpace(rec.Content), rec.TTL, rec.Proxied, rec.Priority,
			strings.TrimSpace(rec.Line), st, strings.TrimSpace(rec.Remark), ts,
		)
		if err != nil {
			return 0, fmt.Errorf("insert dns record %s: %w", rec.FQDN, err)
		}
	}

	// Authoritative endpoint alignment: update existing hostname_endpoints belonging
	// to this domain when an authoritative A/AAAA/CNAME record matches ep.FQDN.
	authMap := buildAuthoritativeEndpointMap(records)
	endpointsUpdated := 0
	if len(authMap) > 0 {
		epRows, err := tx.Query(ctx, `
			SELECT id, fqdn, record_type, expected_value
			FROM hostname_endpoints
			WHERE registered_domain_id = $1
		`, domainID)
		if err != nil {
			return 0, fmt.Errorf("query endpoints for alignment %s: %w", domainID, err)
		}
		type epPatch struct {
			id      string
			recType string
			val     string
		}
		var patches []epPatch
		for epRows.Next() {
			var id, fqdn, curType, curVal string
			if err := epRows.Scan(&id, &fqdn, &curType, &curVal); err == nil {
				key := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(fqdn)), ".")
				if auth, ok := authMap[key]; ok {
					if curType != auth.recType || curVal != auth.value {
						patches = append(patches, epPatch{id: id, recType: auth.recType, val: auth.value})
					}
				}
			}
		}
		epRows.Close()

		for _, p := range patches {
			if _, err := tx.Exec(ctx, `
				UPDATE hostname_endpoints
				SET record_type = $2, expected_value = $3, updated_at = $4
				WHERE id = $1
			`, p.id, p.recType, p.val, ts); err != nil {
				return 0, fmt.Errorf("align hostname endpoint %s: %w", p.id, err)
			}
			endpointsUpdated++
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit replace dns records: %w", err)
	}
	return endpointsUpdated, nil
}

func (s *PGStore) ListDomainDNSRecords(ctx context.Context, domainID string) ([]protocol.DNSRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, registered_domain_id, provider, provider_record_id,
		       fqdn, rr, record_type, content, ttl, proxied, priority,
		       line, status, remark, synced_at
		FROM domain_dns_records
		WHERE registered_domain_id = $1
		ORDER BY record_type ASC, fqdn ASC, id ASC
	`, domainID)
	if err != nil {
		return nil, fmt.Errorf("list dns records for %s: %w", domainID, err)
	}
	defer rows.Close()

	out := []protocol.DNSRecord{}
	for rows.Next() {
		var (
			rec      protocol.DNSRecord
			syncedAt time.Time
		)
		if err := rows.Scan(
			&rec.ID, &rec.RegisteredDomainID, &rec.Provider, &rec.ProviderRecordID,
			&rec.FQDN, &rec.RR, &rec.Type, &rec.Content, &rec.TTL, &rec.Proxied, &rec.Priority,
			&rec.Line, &rec.Status, &rec.Remark, &syncedAt,
		); err != nil {
			return nil, fmt.Errorf("scan dns record: %w", err)
		}
		rec.SyncedAt = syncedAt.UTC().Format(time.RFC3339)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PGStore) GetDomainDNSRecord(ctx context.Context, domainID, recordID string) (*protocol.DNSRecord, error) {
	var (
		rec      protocol.DNSRecord
		syncedAt time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, registered_domain_id, provider, provider_record_id,
		       fqdn, rr, record_type, content, ttl, proxied, priority,
		       line, status, remark, synced_at
		FROM domain_dns_records
		WHERE registered_domain_id = $1 AND (id = $2 OR provider_record_id = $2)
		LIMIT 1
	`, domainID, recordID).Scan(
		&rec.ID, &rec.RegisteredDomainID, &rec.Provider, &rec.ProviderRecordID,
		&rec.FQDN, &rec.RR, &rec.Type, &rec.Content, &rec.TTL, &rec.Proxied, &rec.Priority,
		&rec.Line, &rec.Status, &rec.Remark, &syncedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get dns record %s/%s: %w", domainID, recordID, err)
	}
	rec.SyncedAt = syncedAt.UTC().Format(time.RFC3339)
	return &rec, nil
}

func (s *PGStore) UpsertDomainDNSRecord(ctx context.Context, rec protocol.DNSRecord, syncedAt time.Time) (*protocol.DNSRecord, error) {
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		id = fmt.Sprintf("dnsrec-%s-%s", rec.Provider, slugify(rec.ProviderRecordID))
	}
	rr := strings.TrimSpace(rec.RR)
	if rr == "" {
		rr = "@"
	}
	st := strings.TrimSpace(rec.Status)
	if st == "" {
		st = "active"
	}
	ts := syncedAt.UTC()
	var savedID string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO domain_dns_records (
			id, registered_domain_id, provider, provider_record_id,
			fqdn, rr, record_type, content, ttl, proxied, priority,
			line, status, remark, synced_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (registered_domain_id, provider, provider_record_id) DO UPDATE SET
			fqdn = EXCLUDED.fqdn,
			rr = EXCLUDED.rr,
			record_type = EXCLUDED.record_type,
			content = EXCLUDED.content,
			ttl = EXCLUDED.ttl,
			proxied = EXCLUDED.proxied,
			priority = EXCLUDED.priority,
			line = EXCLUDED.line,
			status = EXCLUDED.status,
			remark = EXCLUDED.remark,
			synced_at = EXCLUDED.synced_at
		RETURNING id
	`,
		id, rec.RegisteredDomainID, rec.Provider, rec.ProviderRecordID,
		strings.ToLower(strings.TrimSpace(rec.FQDN)), rr, strings.ToUpper(strings.TrimSpace(rec.Type)),
		strings.TrimSpace(rec.Content), rec.TTL, rec.Proxied, rec.Priority,
		strings.TrimSpace(rec.Line), st, strings.TrimSpace(rec.Remark), ts,
	).Scan(&savedID)
	if err != nil {
		return nil, fmt.Errorf("upsert dns record %s: %w", rec.FQDN, err)
	}
	return s.GetDomainDNSRecord(ctx, rec.RegisteredDomainID, savedID)
}

func (s *PGStore) DeleteDomainDNSRecord(ctx context.Context, domainID, recordID string) error {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM domain_dns_records
		WHERE registered_domain_id = $1 AND (id = $2 OR provider_record_id = $2)
	`, domainID, recordID)
	if err != nil {
		return fmt.Errorf("delete dns record %s/%s: %w", domainID, recordID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PGStore) GetHostnameEndpoint(ctx context.Context, endpointID string, now time.Time) (*protocol.HostnameEndpoint, error) {
	var (
		ep              protocol.HostnameEndpoint
		storedDNSStatus string
		observedAt      *time.Time
		tlsExpiresAt    *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT
			e.id, e.fqdn, e.registered_domain_id, e.record_type, e.expected_value,
			e.single_point_disclaimer, e.diagnostic_note,
			COALESCE(e.linked_service_id, ''),
			COALESCE(e.linked_host_id, ''),
			COALESCE(e.linked_nginx_site_id, ''),
			o.observed_value, COALESCE(o.dns_match, FALSE), COALESCE(o.dns_status, ''),
			EXISTS (
				SELECT 1 FROM domain_dns_records r
				WHERE r.registered_domain_id = e.registered_domain_id
				  AND LOWER(RTRIM(r.fqdn, '.')) = LOWER(RTRIM(e.fqdn, '.'))
				  AND LOWER(r.status) <> 'paused'
				  AND r.proxied IS TRUE
			) AS is_proxied,
			COALESCE(o.observed_from, ''), o.observed_at,
			COALESCE(o.tls_status, 'none'), COALESCE(o.tls_issuer, ''),
			o.tls_expires_at, o.tls_days_left, o.http_status, o.http_latency_ms,
			COALESCE(o.endpoint_health, 'unknown')
		FROM hostname_endpoints e
		LEFT JOIN LATERAL (
			SELECT observed_value, dns_match, dns_status, observed_from, observed_at,
			       tls_status, tls_issuer, tls_expires_at, tls_days_left,
			       http_status, http_latency_ms, endpoint_health
			FROM endpoint_observations obs
			WHERE obs.endpoint_id = e.id
			ORDER BY obs.observed_at DESC, obs.id DESC
			LIMIT 1
		) o ON TRUE
		WHERE e.id = $1
	`, endpointID).Scan(
		&ep.ID, &ep.FQDN, &ep.RegisteredDomainID, &ep.RecordType, &ep.ExpectedValue,
		&ep.SinglePointDisclaimer, &ep.DiagnosticNote,
		&ep.LinkedServiceID, &ep.LinkedHostID, &ep.LinkedNginxSiteID,
		&ep.ObservedValue, &ep.DNSMatch, &storedDNSStatus, &ep.Proxied,
		&ep.ObservedFrom, &observedAt,
		&ep.TLSStatus, &ep.TLSIssuer,
		&tlsExpiresAt, &ep.TLSDaysLeft, &ep.HTTPStatus, &ep.HTTPLatencyMs,
		&ep.EndpointHealth,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get hostname endpoint %s: %w", endpointID, err)
	}
	ep.ObservedAt = formatTimestamp(observedAt)
	if tlsExpiresAt != nil {
		s := tlsExpiresAt.UTC().Format(time.RFC3339)
		ep.TLSExpiresAt = &s
	}
	reconcileEndpointDNS(&ep, storedDNSStatus)
	return &ep, nil
}

func (s *PGStore) RecordEndpointObservation(ctx context.Context, obs EndpointProbeObservation, now time.Time) (*protocol.HostnameEndpoint, error) {
	tlsStatus := strings.TrimSpace(obs.TLSStatus)
	if tlsStatus == "" {
		tlsStatus = "none"
	}
	health := strings.TrimSpace(obs.EndpointHealth)
	if health == "" {
		health = "unknown"
	}
	obsAt := obs.ObservedAt.UTC()
	if obsAt.IsZero() {
		obsAt = now.UTC()
	}

	_, err := s.pool.Exec(ctx, `
		INSERT INTO endpoint_observations (
			endpoint_id, observed_value, dns_match, dns_status, observed_from, observed_at,
			tls_status, tls_issuer, tls_expires_at, tls_days_left,
			http_status, http_latency_ms, endpoint_health
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`,
		obs.EndpointID, obs.ObservedValue, obs.DNSMatch, obs.DNSStatus, obs.ObservedFrom, obsAt,
		tlsStatus, obs.TLSIssuer, obs.TLSExpiresAt, obs.TLSDaysLeft,
		obs.HTTPStatus, obs.HTTPLatencyMs, health,
	)
	if err != nil {
		return nil, fmt.Errorf("insert endpoint observation %s: %w", obs.EndpointID, err)
	}
	return s.GetHostnameEndpoint(ctx, obs.EndpointID, now)
}

// ============================================================================
// Multi-Account DNS Provider Accounts (dns_provider_accounts)
// ============================================================================

func (s *PGStore) ListDNSProviderAccounts(ctx context.Context) ([]DNSProviderAccountRecord, map[string]int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.provider, a.name, a.note, a.enabled,
		       a.secrets_enc_json, a.secrets_masked_json,
		       a.last_tested_at, a.last_test_ok, a.last_test_message,
		       a.created_at, a.updated_at,
		       (SELECT COUNT(*) FROM registered_domains d WHERE d.provider_account_id = a.id) AS domain_count
		FROM dns_provider_accounts a
		ORDER BY a.provider ASC, a.created_at ASC, a.id ASC
	`)
	if err != nil {
		return nil, nil, fmt.Errorf("list dns provider accounts: %w", err)
	}
	defer rows.Close()

	accounts := []DNSProviderAccountRecord{}
	counts := make(map[string]int)
	for rows.Next() {
		var (
			rec       DNSProviderAccountRecord
			encRaw    []byte
			maskedRaw []byte
			domCount  int
		)
		if err := rows.Scan(
			&rec.ID, &rec.Provider, &rec.Name, &rec.Note, &rec.Enabled,
			&encRaw, &maskedRaw,
			&rec.LastTestedAt, &rec.LastTestOK, &rec.LastTestMessage,
			&rec.CreatedAt, &rec.UpdatedAt,
			&domCount,
		); err != nil {
			return nil, nil, fmt.Errorf("scan dns provider account: %w", err)
		}
		rec.SecretsEnc = map[string]string{}
		rec.SecretsMasked = map[string]string{}
		if len(encRaw) > 0 {
			_ = json.Unmarshal(encRaw, &rec.SecretsEnc)
		}
		if len(maskedRaw) > 0 {
			_ = json.Unmarshal(maskedRaw, &rec.SecretsMasked)
		}
		accounts = append(accounts, rec)
		counts[rec.ID] = domCount
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return accounts, counts, nil
}

func (s *PGStore) GetDNSProviderAccount(ctx context.Context, id string) (*DNSProviderAccountRecord, error) {
	var (
		rec       DNSProviderAccountRecord
		encRaw    []byte
		maskedRaw []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, provider, name, note, enabled,
		       secrets_enc_json, secrets_masked_json,
		       last_tested_at, last_test_ok, last_test_message,
		       created_at, updated_at
		FROM dns_provider_accounts
		WHERE id = $1
	`, id).Scan(
		&rec.ID, &rec.Provider, &rec.Name, &rec.Note, &rec.Enabled,
		&encRaw, &maskedRaw,
		&rec.LastTestedAt, &rec.LastTestOK, &rec.LastTestMessage,
		&rec.CreatedAt, &rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get dns provider account %s: %w", id, err)
	}
	rec.SecretsEnc = map[string]string{}
	rec.SecretsMasked = map[string]string{}
	if len(encRaw) > 0 {
		_ = json.Unmarshal(encRaw, &rec.SecretsEnc)
	}
	if len(maskedRaw) > 0 {
		_ = json.Unmarshal(maskedRaw, &rec.SecretsMasked)
	}
	return &rec, nil
}

func (s *PGStore) UpsertDNSProviderAccount(ctx context.Context, rec DNSProviderAccountRecord, now time.Time) (*DNSProviderAccountRecord, error) {
	if rec.SecretsEnc == nil {
		rec.SecretsEnc = map[string]string{}
	}
	if rec.SecretsMasked == nil {
		rec.SecretsMasked = map[string]string{}
	}
	encBytes, err := json.Marshal(rec.SecretsEnc)
	if err != nil {
		return nil, fmt.Errorf("marshal account secrets_enc_json: %w", err)
	}
	maskedBytes, err := json.Marshal(rec.SecretsMasked)
	if err != nil {
		return nil, fmt.Errorf("marshal account secrets_masked_json: %w", err)
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin upsert dns account tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ts := now.UTC()
	_, err = tx.Exec(ctx, `
		INSERT INTO dns_provider_accounts (
			id, provider, name, note, enabled,
			secrets_enc_json, secrets_masked_json,
			created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, $8, $8)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			note = EXCLUDED.note,
			enabled = EXCLUDED.enabled,
			secrets_enc_json = EXCLUDED.secrets_enc_json,
			secrets_masked_json = EXCLUDED.secrets_masked_json,
			updated_at = EXCLUDED.updated_at
	`, rec.ID, strings.TrimSpace(rec.Provider), strings.TrimSpace(rec.Name), strings.TrimSpace(rec.Note), rec.Enabled, string(encBytes), string(maskedBytes), ts)
	if err != nil {
		return nil, fmt.Errorf("upsert dns provider account %s: %w", rec.ID, err)
	}

	// Propagate account rename to bound registered_domains.
	if _, err := tx.Exec(ctx, `
		UPDATE registered_domains
		SET provider_account_name = $2, updated_at = $3
		WHERE provider_account_id = $1
	`, rec.ID, strings.TrimSpace(rec.Name), ts); err != nil {
		return nil, fmt.Errorf("propagate account rename %s: %w", rec.ID, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit upsert dns account: %w", err)
	}
	return s.GetDNSProviderAccount(ctx, rec.ID)
}

func (s *PGStore) UpdateDNSProviderAccountTestResult(ctx context.Context, id string, testedAt time.Time, ok bool, message string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE dns_provider_accounts
		SET last_tested_at = $2, last_test_ok = $3, last_test_message = $4, updated_at = $2
		WHERE id = $1
	`, id, testedAt.UTC(), ok, strings.TrimSpace(message))
	if err != nil {
		return fmt.Errorf("update dns account test result %s: %w", id, err)
	}
	return nil
}

func isPGForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23503" || pgErr.Code == "23001"
	}
	return false
}

func (s *PGStore) DeleteDNSProviderAccount(ctx context.Context, id string, now time.Time) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin delete dns account tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var provider string
	if err := tx.QueryRow(ctx, `SELECT provider FROM dns_provider_accounts WHERE id = $1 FOR UPDATE`, id).Scan(&provider); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("lookup dns account %s: %w", id, err)
	}

	var refCount int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM dns_account_certificate_refs WHERE account_id = $1
	`, id).Scan(&refCount); err != nil {
		return fmt.Errorf("check certificate refs for dns account %s: %w", id, err)
	}
	if refCount > 0 {
		return ErrResourceInUse
	}

	// Delete DNS records belonging to detached domains' provider without deleting registered_domains.
	if _, err := tx.Exec(ctx, `
		DELETE FROM domain_dns_records r
		USING registered_domains d
		WHERE r.registered_domain_id = d.id
		  AND d.provider_account_id = $1
		  AND r.provider = $2
	`, id, provider); err != nil {
		return fmt.Errorf("clear records for deleted account %s: %w", id, err)
	}

	ts := now.UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE registered_domains
		SET provider = '', provider_zone_id = '', provider_account_id = '', provider_account_name = '', updated_at = $2
		WHERE provider_account_id = $1
	`, id, ts); err != nil {
		return fmt.Errorf("detach domains for deleted account %s: %w", id, err)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM dns_provider_accounts WHERE id = $1`, id); err != nil {
		if isPGForeignKeyViolation(err) {
			return ErrResourceInUse
		}
		return fmt.Errorf("delete dns account %s: %w", id, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete dns account: %w", err)
	}
	return nil
}

func (s *PGStore) BackfillLegacyDomainAccount(ctx context.Context, provider, accountID, accountName string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE registered_domains
		SET provider_account_id = $2, provider_account_name = $3, updated_at = $4
		WHERE provider = $1 AND provider_account_id = ''
	`, strings.TrimSpace(provider), strings.TrimSpace(accountID), strings.TrimSpace(accountName), now.UTC())
	if err != nil {
		return fmt.Errorf("backfill legacy domain account %s: %w", accountID, err)
	}
	return nil
}

// ============================================================================
// Native Claude AI Control Plane Persistence
// ============================================================================

func (s *PGStore) GetClaudeConfig(ctx context.Context) (*ClaudeConfigRecord, error) {
	var (
		rec             ClaudeConfigRecord
		customModelsRaw []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, runtime_mode, api_format, base_url, api_key_enc, auth_header_mode, default_model,
		       custom_models_json, thinking_effort, show_thinking,
		       max_tokens, max_tool_steps, timeout_sec,
		       custom_system_prompt, global_write_kill_switch, legacy_migrated, updated_at
		FROM claude_config
		WHERE id = 'default'
	`).Scan(
		&rec.ID, &rec.RuntimeMode, &rec.APIFormat, &rec.BaseURL, &rec.APIKeyEnc, &rec.AuthHeaderMode, &rec.DefaultModel,
		&customModelsRaw, &rec.ThinkingEffort, &rec.ShowThinking,
		&rec.MaxTokens, &rec.MaxToolSteps, &rec.TimeoutSec,
		&rec.CustomSystemPrompt, &rec.GlobalWriteKillSwitch, &rec.LegacyMigrated, &rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			def := DefaultClaudeConfigRecord()
			return &def, nil
		}
		return nil, fmt.Errorf("get claude config: %w", err)
	}
	if strings.TrimSpace(rec.RuntimeMode) == "" {
		rec.RuntimeMode = "claude-code"
	}
	rec.APIFormat = normalizeAPIFormatDefault(rec.APIFormat)
	rec.CustomModels = []string{}
	if len(customModelsRaw) > 0 {
		_ = json.Unmarshal(customModelsRaw, &rec.CustomModels)
	}
	return &rec, nil
}

func (s *PGStore) UpsertClaudeConfig(ctx context.Context, rec ClaudeConfigRecord, now time.Time) (*ClaudeConfigRecord, error) {
	if rec.ID == "" {
		rec.ID = "default"
	}
	if strings.TrimSpace(rec.RuntimeMode) == "" {
		rec.RuntimeMode = "claude-code"
	}
	rec.APIFormat = normalizeAPIFormatDefault(rec.APIFormat)
	if rec.CustomModels == nil {
		rec.CustomModels = []string{}
	}
	modelsBytes, err := json.Marshal(rec.CustomModels)
	if err != nil {
		return nil, fmt.Errorf("marshal custom_models_json: %w", err)
	}
	ts := now.UTC()
	_, err = s.pool.Exec(ctx, `
		INSERT INTO claude_config (
			id, runtime_mode, api_format, base_url, api_key_enc, auth_header_mode, default_model,
			custom_models_json, thinking_effort, show_thinking,
			max_tokens, max_tool_steps, timeout_sec,
			custom_system_prompt, global_write_kill_switch, legacy_migrated, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9, $10, $11, $12, $13, $14, $15, $16, $17)
		ON CONFLICT (id) DO UPDATE SET
			runtime_mode = EXCLUDED.runtime_mode,
			api_format = EXCLUDED.api_format,
			base_url = EXCLUDED.base_url,
			api_key_enc = EXCLUDED.api_key_enc,
			auth_header_mode = EXCLUDED.auth_header_mode,
			default_model = EXCLUDED.default_model,
			custom_models_json = EXCLUDED.custom_models_json,
			thinking_effort = EXCLUDED.thinking_effort,
			show_thinking = EXCLUDED.show_thinking,
			max_tokens = EXCLUDED.max_tokens,
			max_tool_steps = EXCLUDED.max_tool_steps,
			timeout_sec = EXCLUDED.timeout_sec,
			custom_system_prompt = EXCLUDED.custom_system_prompt,
			global_write_kill_switch = EXCLUDED.global_write_kill_switch,
			legacy_migrated = EXCLUDED.legacy_migrated,
			updated_at = EXCLUDED.updated_at
	`,
		rec.ID, rec.RuntimeMode, rec.APIFormat, rec.BaseURL, rec.APIKeyEnc, rec.AuthHeaderMode, rec.DefaultModel,
		string(modelsBytes), rec.ThinkingEffort, rec.ShowThinking,
		rec.MaxTokens, rec.MaxToolSteps, rec.TimeoutSec,
		rec.CustomSystemPrompt, rec.GlobalWriteKillSwitch, rec.LegacyMigrated, ts,
	)
	if err != nil {
		return nil, fmt.Errorf("upsert claude config: %w", err)
	}
	return s.GetClaudeConfig(ctx)
}

func (s *PGStore) ListClaudeHostPolicies(ctx context.Context) (map[string]ClaudeHostPolicyRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT host_id, permission_tier, debug_shell_enabled, debug_shell_expires_at, host_note, updated_at
		FROM claude_host_policies
	`)
	if err != nil {
		return nil, fmt.Errorf("list claude host policies: %w", err)
	}
	defer rows.Close()

	out := make(map[string]ClaudeHostPolicyRecord)
	for rows.Next() {
		var rec ClaudeHostPolicyRecord
		if err := rows.Scan(
			&rec.HostID, &rec.PermissionTier, &rec.DebugShellEnabled,
			&rec.DebugShellExpiresAt, &rec.HostNote, &rec.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan claude host policy: %w", err)
		}
		out[rec.HostID] = rec
	}
	return out, rows.Err()
}

func (s *PGStore) GetClaudeHostPolicy(ctx context.Context, hostID string) (*ClaudeHostPolicyRecord, error) {
	var rec ClaudeHostPolicyRecord
	err := s.pool.QueryRow(ctx, `
		SELECT host_id, permission_tier, debug_shell_enabled, debug_shell_expires_at, host_note, updated_at
		FROM claude_host_policies
		WHERE host_id = $1
	`, hostID).Scan(
		&rec.HostID, &rec.PermissionTier, &rec.DebugShellEnabled,
		&rec.DebugShellExpiresAt, &rec.HostNote, &rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get claude host policy %s: %w", hostID, err)
	}
	return &rec, nil
}

func (s *PGStore) UpsertClaudeHostPolicy(ctx context.Context, rec ClaudeHostPolicyRecord, now time.Time) (*ClaudeHostPolicyRecord, error) {
	ts := now.UTC()
	var exp any
	if rec.DebugShellExpiresAt != nil {
		t := rec.DebugShellExpiresAt.UTC()
		exp = t
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO claude_host_policies (
			host_id, permission_tier, debug_shell_enabled, debug_shell_expires_at, host_note, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (host_id) DO UPDATE SET
			permission_tier = EXCLUDED.permission_tier,
			debug_shell_enabled = EXCLUDED.debug_shell_enabled,
			debug_shell_expires_at = EXCLUDED.debug_shell_expires_at,
			host_note = EXCLUDED.host_note,
			updated_at = EXCLUDED.updated_at
	`, rec.HostID, rec.PermissionTier, rec.DebugShellEnabled, exp, rec.HostNote, ts)
	if err != nil {
		return nil, fmt.Errorf("upsert claude host policy %s: %w", rec.HostID, err)
	}
	return s.GetClaudeHostPolicy(ctx, rec.HostID)
}

func (s *PGStore) ListClaudeSessions(ctx context.Context, filter ClaudeSessionFilter) ([]protocol.ClaudeSessionSummaryDTO, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	conds := []string{"1=1"}
	args := []any{}
	argIdx := 1

	if st := strings.TrimSpace(filter.ScopeType); st != "" {
		conds = append(conds, fmt.Sprintf("s.scope_type = $%d", argIdx))
		args = append(args, st)
		argIdx++
	}
	if hid := strings.TrimSpace(filter.HostID); hid != "" {
		conds = append(conds, fmt.Sprintf("(s.scope_type = 'host' AND s.scope_target_id = $%d)", argIdx))
		args = append(args, hid)
		argIdx++
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		conds = append(conds, fmt.Sprintf("(s.title ILIKE $%d OR s.scope_label ILIKE $%d)", argIdx, argIdx))
		args = append(args, "%"+q+"%")
		argIdx++
	}
	args = append(args, limit)

	query := fmt.Sprintf(`
		SELECT s.id, s.title, s.scope_type, COALESCE(s.scope_target_id, ''),
		       s.scope_label, s.scope_sublabel, s.scope_route_path,
		       s.model, s.thinking_effort, COALESCE(s.cli_session_id, ''), s.last_context_tokens,
		       (SELECT COUNT(*) FROM claude_messages m WHERE m.session_id = s.id) AS msg_count,
		       s.tool_call_count, s.total_input_tokens, s.total_output_tokens,
		       s.created_at, s.updated_at
		FROM claude_sessions s
		WHERE %s
		ORDER BY s.updated_at DESC, s.id DESC
		LIMIT $%d
	`, strings.Join(conds, " AND "), argIdx)

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list claude sessions: %w", err)
	}
	defer rows.Close()

	out := []protocol.ClaudeSessionSummaryDTO{}
	for rows.Next() {
		var (
			item      protocol.ClaudeSessionSummaryDTO
			createdAt time.Time
			updatedAt time.Time
		)
		if err := rows.Scan(
			&item.ID, &item.Title, &item.ScopeType, &item.ScopeTargetID,
			&item.ScopeLabel, &item.ScopeSublabel, &item.ScopeRoutePath,
			&item.Model, &item.ThinkingEffort, &item.CLISessionID, &item.LastContextTokens,
			&item.MessageCount, &item.ToolCallCount, &item.TotalInputTokens, &item.TotalOutputTokens,
			&createdAt, &updatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan claude session: %w", err)
		}
		item.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		item.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *PGStore) CreateClaudeSession(ctx context.Context, sess protocol.ClaudeSessionSummaryDTO, now time.Time) (*protocol.ClaudeSessionSummaryDTO, error) {
	ts := now.UTC()
	var targetID any
	if strings.TrimSpace(sess.ScopeTargetID) != "" {
		targetID = strings.TrimSpace(sess.ScopeTargetID)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO claude_sessions (
			id, title, scope_type, scope_target_id, scope_label, scope_sublabel, scope_route_path,
			model, thinking_effort, cli_session_id, last_context_tokens,
			total_input_tokens, total_output_tokens, tool_call_count,
			created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 0, 0, 0, $12, $12)
	`,
		sess.ID, sess.Title, sess.ScopeType, targetID, sess.ScopeLabel, sess.ScopeSublabel, sess.ScopeRoutePath,
		sess.Model, sess.ThinkingEffort, strings.TrimSpace(sess.CLISessionID), sess.LastContextTokens, ts,
	)
	if err != nil {
		return nil, fmt.Errorf("create claude session: %w", err)
	}
	sess.CreatedAt = ts.Format(time.RFC3339)
	sess.UpdatedAt = ts.Format(time.RFC3339)
	return &sess, nil
}

func (s *PGStore) GetClaudeSessionDetail(ctx context.Context, id string) (*protocol.ClaudeSessionDetailDTO, error) {
	var (
		sum       protocol.ClaudeSessionSummaryDTO
		createdAt time.Time
		updatedAt time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, s.title, s.scope_type, COALESCE(s.scope_target_id, ''),
		       s.scope_label, s.scope_sublabel, s.scope_route_path,
		       s.model, s.thinking_effort, COALESCE(s.cli_session_id, ''), s.last_context_tokens,
		       (SELECT COUNT(*) FROM claude_messages m WHERE m.session_id = s.id) AS msg_count,
		       s.tool_call_count, s.total_input_tokens, s.total_output_tokens,
		       s.created_at, s.updated_at
		FROM claude_sessions s
		WHERE s.id = $1
	`, id).Scan(
		&sum.ID, &sum.Title, &sum.ScopeType, &sum.ScopeTargetID,
		&sum.ScopeLabel, &sum.ScopeSublabel, &sum.ScopeRoutePath,
		&sum.Model, &sum.ThinkingEffort, &sum.CLISessionID, &sum.LastContextTokens,
		&sum.MessageCount, &sum.ToolCallCount, &sum.TotalInputTokens, &sum.TotalOutputTokens,
		&createdAt, &updatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get claude session %s: %w", id, err)
	}
	sum.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	sum.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)

	msgRows, err := s.pool.Query(ctx, `
		SELECT id, session_id, role, content, thinking_text, tool_calls_json,
		       status, error_message, model, thinking_effort,
		       input_tokens, output_tokens, created_at
		FROM claude_messages
		WHERE session_id = $1
		ORDER BY created_at ASC, id ASC
	`, id)
	if err != nil {
		return nil, fmt.Errorf("list claude messages for %s: %w", id, err)
	}
	defer msgRows.Close()

	messages := []protocol.ClaudeMessageDTO{}
	for msgRows.Next() {
		var (
			m          protocol.ClaudeMessageDTO
			tcRaw      []byte
			mCreatedAt time.Time
		)
		if err := msgRows.Scan(
			&m.ID, &m.SessionID, &m.Role, &m.Content, &m.ThinkingText, &tcRaw,
			&m.Status, &m.ErrorMessage, &m.Model, &m.ThinkingEffort,
			&m.InputTokens, &m.OutputTokens, &mCreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan claude message: %w", err)
		}
		m.ToolCalls = []protocol.ClaudeToolCallRecord{}
		if len(tcRaw) > 0 {
			_ = json.Unmarshal(tcRaw, &m.ToolCalls)
		}
		if m.ToolCalls == nil {
			m.ToolCalls = []protocol.ClaudeToolCallRecord{}
		}
		m.CreatedAt = mCreatedAt.UTC().Format(time.RFC3339)
		messages = append(messages, m)
	}
	if err := msgRows.Err(); err != nil {
		return nil, err
	}

	apprRows, err := s.pool.Query(ctx, `
		SELECT id, session_id, message_id, tool_call_id, host_id, host_name,
		       tool_name, summary, args_json, diff_before, diff_after,
		       status, created_at, decided_at
		FROM claude_approvals
		WHERE session_id = $1 AND status = 'pending'
		ORDER BY created_at ASC
	`, id)
	if err != nil {
		return nil, fmt.Errorf("list pending claude approvals for %s: %w", id, err)
	}
	defer apprRows.Close()

	approvals := []protocol.ClaudeApprovalDTO{}
	for apprRows.Next() {
		var (
			a          protocol.ClaudeApprovalDTO
			argsRaw    []byte
			aCreatedAt time.Time
			aDecidedAt *time.Time
		)
		if err := apprRows.Scan(
			&a.ID, &a.SessionID, &a.MessageID, &a.ToolCallID, &a.HostID, &a.HostName,
			&a.ToolName, &a.Summary, &argsRaw, &a.DiffBefore, &a.DiffAfter,
			&a.Status, &aCreatedAt, &aDecidedAt,
		); err != nil {
			return nil, fmt.Errorf("scan claude approval: %w", err)
		}
		a.ArgsJSON = string(argsRaw)
		a.CreatedAt = aCreatedAt.UTC().Format(time.RFC3339)
		a.DecidedAt = formatTimestamp(aDecidedAt)
		approvals = append(approvals, a)
	}
	if err := apprRows.Err(); err != nil {
		return nil, err
	}

	return &protocol.ClaudeSessionDetailDTO{
		ClaudeSessionSummaryDTO: sum,
		Messages:                messages,
		PendingApprovals:        approvals,
	}, nil
}

func (s *PGStore) UpdateClaudeSession(ctx context.Context, id string, title, model, thinkingEffort *string, now time.Time) (*protocol.ClaudeSessionSummaryDTO, error) {
	sets := []string{"updated_at = $2"}
	args := []any{id, now.UTC()}
	idx := 3
	if title != nil {
		sets = append(sets, fmt.Sprintf("title = $%d", idx))
		args = append(args, strings.TrimSpace(*title))
		idx++
	}
	if model != nil {
		sets = append(sets, fmt.Sprintf("model = $%d", idx))
		args = append(args, strings.TrimSpace(*model))
		idx++
	}
	if thinkingEffort != nil {
		sets = append(sets, fmt.Sprintf("thinking_effort = $%d", idx))
		args = append(args, strings.TrimSpace(*thinkingEffort))
		idx++
	}
	tag, err := s.pool.Exec(ctx, fmt.Sprintf(`UPDATE claude_sessions SET %s WHERE id = $1`, strings.Join(sets, ", ")), args...)
	if err != nil {
		return nil, fmt.Errorf("update claude session %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	detail, err := s.GetClaudeSessionDetail(ctx, id)
	if err != nil {
		return nil, err
	}
	return &detail.ClaudeSessionSummaryDTO, nil
}

func (s *PGStore) UpdateClaudeSessionCLIState(ctx context.Context, id, cliSessionID string, lastContextTokens int64, now time.Time) error {
	cid := strings.TrimSpace(cliSessionID)
	_, err := s.pool.Exec(ctx, `
		UPDATE claude_sessions
		SET cli_session_id = CASE WHEN $2 <> '' THEN $2 ELSE cli_session_id END,
		    last_context_tokens = CASE WHEN $3 > 0 THEN $3 ELSE last_context_tokens END,
		    updated_at = $4
		WHERE id = $1
	`, id, cid, lastContextTokens, now.UTC())
	if err != nil {
		return fmt.Errorf("update claude session cli state %s: %w", id, err)
	}
	return nil
}

func (s *PGStore) AddClaudeSessionUsage(ctx context.Context, id string, inputTokens, outputTokens int64, toolCallDelta int, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE claude_sessions
		SET total_input_tokens = total_input_tokens + $2,
		    total_output_tokens = total_output_tokens + $3,
		    tool_call_count = tool_call_count + $4,
		    updated_at = $5
		WHERE id = $1
	`, id, inputTokens, outputTokens, toolCallDelta, now.UTC())
	if err != nil {
		return fmt.Errorf("add claude session usage %s: %w", id, err)
	}
	return nil
}

func (s *PGStore) DeleteClaudeSession(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM claude_sessions WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete claude session %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PGStore) CleanupClaudeSessions(ctx context.Context, req protocol.CleanupClaudeSessionsRequest, now time.Time) ([]DeletedClaudeSession, error) {
	// SECURITY INVARIANT: NEVER touch audit_logs! Only delete matching rows from claude_sessions
	// (ON DELETE CASCADE cleans up claude_messages and claude_approvals).
	var (
		rows pgx.Rows
		err  error
	)
	switch strings.TrimSpace(req.Mode) {
	case "ids":
		if len(req.SessionIDs) == 0 {
			return []DeletedClaudeSession{}, nil
		}
		rows, err = s.pool.Query(ctx, `DELETE FROM claude_sessions WHERE id = ANY($1::text[]) RETURNING id, COALESCE(cli_session_id, '')`, req.SessionIDs)
	case "older_than_days":
		days := req.OlderThanDays
		if days < 1 {
			days = 7
		}
		cutoff := now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
		rows, err = s.pool.Query(ctx, `DELETE FROM claude_sessions WHERE updated_at < $1 RETURNING id, COALESCE(cli_session_id, '')`, cutoff)
	case "host":
		hid := strings.TrimSpace(req.HostID)
		if hid == "" {
			return nil, fmt.Errorf("%w: hostId is required for host cleanup", ErrInvalidTarget)
		}
		rows, err = s.pool.Query(ctx, `DELETE FROM claude_sessions WHERE scope_type = 'host' AND scope_target_id = $1 RETURNING id, COALESCE(cli_session_id, '')`, hid)
	case "all":
		rows, err = s.pool.Query(ctx, `DELETE FROM claude_sessions RETURNING id, COALESCE(cli_session_id, '')`)
	default:
		return nil, fmt.Errorf("%w: unsupported cleanup mode %q", ErrInvalidTarget, req.Mode)
	}
	if err != nil {
		return nil, fmt.Errorf("cleanup claude sessions (mode=%s): %w", req.Mode, err)
	}
	defer rows.Close()

	deleted := []DeletedClaudeSession{}
	for rows.Next() {
		var item DeletedClaudeSession
		if scanErr := rows.Scan(&item.ID, &item.CLISessionID); scanErr != nil {
			return nil, fmt.Errorf("scan deleted session id: %w", scanErr)
		}
		deleted = append(deleted, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return deleted, nil
}

func (s *PGStore) CreateClaudeMessage(ctx context.Context, msg protocol.ClaudeMessageDTO, now time.Time) (*protocol.ClaudeMessageDTO, error) {
	if msg.ToolCalls == nil {
		msg.ToolCalls = []protocol.ClaudeToolCallRecord{}
	}
	tcBytes, err := json.Marshal(msg.ToolCalls)
	if err != nil {
		return nil, fmt.Errorf("marshal claude tool_calls_json: %w", err)
	}
	ts := now.UTC()
	_, err = s.pool.Exec(ctx, `
		INSERT INTO claude_messages (
			id, session_id, role, content, thinking_text, tool_calls_json,
			status, error_message, model, thinking_effort,
			input_tokens, output_tokens, created_at
		) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, $10, $11, $12, $13)
	`,
		msg.ID, msg.SessionID, msg.Role, msg.Content, msg.ThinkingText, string(tcBytes),
		msg.Status, msg.ErrorMessage, msg.Model, msg.ThinkingEffort,
		msg.InputTokens, msg.OutputTokens, ts,
	)
	if err != nil {
		return nil, fmt.Errorf("create claude message: %w", err)
	}
	_, _ = s.pool.Exec(ctx, `UPDATE claude_sessions SET updated_at = $2 WHERE id = $1`, msg.SessionID, ts)
	msg.CreatedAt = ts.Format(time.RFC3339)
	return &msg, nil
}

func (s *PGStore) UpdateClaudeMessage(ctx context.Context, msg protocol.ClaudeMessageDTO) error {
	if msg.ToolCalls == nil {
		msg.ToolCalls = []protocol.ClaudeToolCallRecord{}
	}
	tcBytes, err := json.Marshal(msg.ToolCalls)
	if err != nil {
		return fmt.Errorf("marshal claude tool_calls_json: %w", err)
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE claude_messages
		SET content = $2,
		    thinking_text = $3,
		    tool_calls_json = $4::jsonb,
		    status = $5,
		    error_message = $6,
		    model = $7,
		    thinking_effort = $8,
		    input_tokens = $9,
		    output_tokens = $10
		WHERE id = $1
	`,
		msg.ID, msg.Content, msg.ThinkingText, string(tcBytes),
		msg.Status, msg.ErrorMessage, msg.Model, msg.ThinkingEffort,
		msg.InputTokens, msg.OutputTokens,
	)
	if err != nil {
		return fmt.Errorf("update claude message %s: %w", msg.ID, err)
	}
	return nil
}

func (s *PGStore) CreateClaudeApproval(ctx context.Context, appr protocol.ClaudeApprovalDTO, now time.Time) (*protocol.ClaudeApprovalDTO, error) {
	ts := now.UTC()
	argsJSON := strings.TrimSpace(appr.ArgsJSON)
	if argsJSON == "" || !json.Valid([]byte(argsJSON)) {
		argsJSON = "{}"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO claude_approvals (
			id, session_id, message_id, tool_call_id, host_id, host_name,
			tool_name, summary, args_json, diff_before, diff_after,
			status, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, $11, $12, $13)
	`,
		appr.ID, appr.SessionID, appr.MessageID, appr.ToolCallID, appr.HostID, appr.HostName,
		appr.ToolName, appr.Summary, argsJSON, appr.DiffBefore, appr.DiffAfter,
		appr.Status, ts,
	)
	if err != nil {
		return nil, fmt.Errorf("create claude approval: %w", err)
	}
	appr.ArgsJSON = argsJSON
	appr.CreatedAt = ts.Format(time.RFC3339)
	return &appr, nil
}

func (s *PGStore) GetClaudeApproval(ctx context.Context, id string) (*protocol.ClaudeApprovalDTO, error) {
	var (
		a         protocol.ClaudeApprovalDTO
		argsRaw   []byte
		createdAt time.Time
		decidedAt *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, session_id, message_id, tool_call_id, host_id, host_name,
		       tool_name, summary, args_json, diff_before, diff_after,
		       status, created_at, decided_at
		FROM claude_approvals
		WHERE id = $1
	`, id).Scan(
		&a.ID, &a.SessionID, &a.MessageID, &a.ToolCallID, &a.HostID, &a.HostName,
		&a.ToolName, &a.Summary, &argsRaw, &a.DiffBefore, &a.DiffAfter,
		&a.Status, &createdAt, &decidedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get claude approval %s: %w", id, err)
	}
	a.ArgsJSON = string(argsRaw)
	a.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	a.DecidedAt = formatTimestamp(decidedAt)
	return &a, nil
}

func (s *PGStore) DecideClaudeApproval(ctx context.Context, id, status string, now time.Time) (*protocol.ClaudeApprovalDTO, error) {
	ts := now.UTC()
	tag, err := s.pool.Exec(ctx, `
		UPDATE claude_approvals
		SET status = $2, decided_at = $3
		WHERE id = $1 AND status = 'pending'
	`, id, status, ts)
	if err != nil {
		return nil, fmt.Errorf("decide claude approval %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		existing, getErr := s.GetClaudeApproval(ctx, id)
		if getErr != nil {
			return nil, getErr
		}
		return existing, nil
	}
	return s.GetClaudeApproval(ctx, id)
}

func (s *PGStore) ReconcileOrphanedClaudeRuns(ctx context.Context, now time.Time) (int, int, error) {
	ts := now.UTC()
	msgTag, err := s.pool.Exec(ctx, `
		UPDATE claude_messages
		SET status = 'error',
		    error_message = CASE WHEN error_message = '' THEN '控制面重启，流式会话已中断' ELSE error_message END
		WHERE status = 'streaming'
	`)
	if err != nil {
		return 0, 0, fmt.Errorf("reconcile orphaned streaming claude messages: %w", err)
	}
	apprTag, err := s.pool.Exec(ctx, `
		UPDATE claude_approvals
		SET status = 'expired',
		    decided_at = $1
		WHERE status = 'pending'
	`, ts)
	if err != nil {
		return int(msgTag.RowsAffected()), 0, fmt.Errorf("reconcile orphaned pending claude approvals: %w", err)
	}
	return int(msgTag.RowsAffected()), int(apprTag.RowsAffected()), nil
}

func (s *PGStore) ReconcileOrphanedCertificateRuns(ctx context.Context, now time.Time) (int, int, error) {
	ts := now.UTC()
	certTag, err := s.pool.Exec(ctx, `
		UPDATE managed_certificates
		SET status = 'failed',
		    last_error = CASE WHEN last_error = '' THEN '控制面重启，证书签发任务已中断' ELSE last_error END,
		    consecutive_failures = GREATEST(consecutive_failures, 1),
		    updated_at = $1
		WHERE status = 'issuing'
	`, ts)
	if err != nil {
		return 0, 0, fmt.Errorf("reconcile orphaned issuing managed certificates: %w", err)
	}
	runTag, err := s.pool.Exec(ctx, `
		UPDATE certificate_runs
		SET status = 'failed',
		    error_message = CASE WHEN error_message = '' THEN '控制面重启，证书执行任务已中断' ELSE error_message END,
		    finished_at = COALESCE(finished_at, $1)
		WHERE status = 'running'
	`, ts)
	if err != nil {
		return int(certTag.RowsAffected()), 0, fmt.Errorf("reconcile orphaned running certificate runs: %w", err)
	}
	return int(certTag.RowsAffected()), int(runTag.RowsAffected()), nil
}

// ============================================================================
// System Onboarding & Runtime Auth/Probe Overrides
// ============================================================================

func cloneOnboardingRecord(rec *SystemOnboardingRecord) *SystemOnboardingRecord {
	if rec == nil {
		def := DefaultSystemOnboardingRecord()
		return &def
	}
	cp := *rec
	if rec.CompletedAt != nil {
		t := rec.CompletedAt.UTC()
		cp.CompletedAt = &t
	}
	if rec.AdminKeyUpdatedAt != nil {
		t := rec.AdminKeyUpdatedAt.UTC()
		cp.AdminKeyUpdatedAt = &t
	}
	if len(rec.SkippedSteps) > 0 {
		cp.SkippedSteps = make([]string, len(rec.SkippedSteps))
		copy(cp.SkippedSteps, rec.SkippedSteps)
	} else {
		cp.SkippedSteps = []string{}
	}
	if cp.CurrentStep < 1 {
		cp.CurrentStep = 1
	} else if cp.CurrentStep > 4 {
		cp.CurrentStep = 4
	}
	return &cp
}

func (s *PGStore) GetSystemOnboarding(ctx context.Context) (*SystemOnboardingRecord, error) {
	var (
		rec        SystemOnboardingRecord
		skippedRaw []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT completed_at, current_step, probe_server_url, admin_key_hash,
		       admin_key_updated_at, skipped_steps, updated_at
		FROM system_onboarding
		WHERE id = 1
	`).Scan(
		&rec.CompletedAt,
		&rec.CurrentStep,
		&rec.ProbeServerURL,
		&rec.AdminKeyHash,
		&rec.AdminKeyUpdatedAt,
		&skippedRaw,
		&rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			def := DefaultSystemOnboardingRecord()
			return &def, nil
		}
		return nil, fmt.Errorf("get system onboarding: %w", err)
	}
	if len(skippedRaw) > 0 {
		_ = json.Unmarshal(skippedRaw, &rec.SkippedSteps)
	}
	return cloneOnboardingRecord(&rec), nil
}

func (s *PGStore) UpsertSystemOnboarding(ctx context.Context, rec SystemOnboardingRecord, now time.Time) (*SystemOnboardingRecord, error) {
	ts := now.UTC()
	cleaned := cloneOnboardingRecord(&rec)
	cleaned.ProbeServerURL = strings.TrimRight(strings.TrimSpace(cleaned.ProbeServerURL), "/")
	cleaned.AdminKeyHash = strings.TrimSpace(cleaned.AdminKeyHash)
	cleaned.UpdatedAt = ts

	skippedBytes, err := json.Marshal(cleaned.SkippedSteps)
	if err != nil {
		return nil, fmt.Errorf("marshal onboarding skipped_steps: %w", err)
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO system_onboarding (
			id, completed_at, current_step, probe_server_url, admin_key_hash,
			admin_key_updated_at, skipped_steps, updated_at
		) VALUES (1, $1, $2, $3, $4, $5, $6::jsonb, $7)
		ON CONFLICT (id) DO UPDATE SET
			completed_at         = EXCLUDED.completed_at,
			current_step         = EXCLUDED.current_step,
			probe_server_url     = EXCLUDED.probe_server_url,
			admin_key_hash       = EXCLUDED.admin_key_hash,
			admin_key_updated_at = EXCLUDED.admin_key_updated_at,
			skipped_steps        = EXCLUDED.skipped_steps,
			updated_at           = EXCLUDED.updated_at
	`,
		cleaned.CompletedAt,
		cleaned.CurrentStep,
		cleaned.ProbeServerURL,
		cleaned.AdminKeyHash,
		cleaned.AdminKeyUpdatedAt,
		string(skippedBytes),
		ts,
	)
	if err != nil {
		return nil, fmt.Errorf("upsert system onboarding: %w", err)
	}
	return cloneOnboardingRecord(cleaned), nil
}

// ============================================================================
// Claude Capability Permission Matrix & Dynamic SSH Command/Directory Rules
// ============================================================================

func (s *PGStore) ListClaudeToolPolicies(ctx context.Context) (map[string]ClaudeToolPolicyRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tool_name, mode, updated_at
		FROM claude_tool_policies
	`)
	if err != nil {
		return nil, fmt.Errorf("list claude tool policies: %w", err)
	}
	defer rows.Close()

	out := make(map[string]ClaudeToolPolicyRecord)
	for rows.Next() {
		var rec ClaudeToolPolicyRecord
		if err := rows.Scan(&rec.ToolName, &rec.Mode, &rec.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan claude tool policy: %w", err)
		}
		rec.UpdatedAt = rec.UpdatedAt.UTC()
		out[rec.ToolName] = rec
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate claude tool policies: %w", err)
	}
	return out, nil
}

func (s *PGStore) UpsertClaudeToolPolicies(ctx context.Context, updates []ClaudeToolPolicyRecord, now time.Time) error {
	if len(updates) == 0 {
		return nil
	}
	ts := now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin claude tool policies tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, u := range updates {
		_, err := tx.Exec(ctx, `
			INSERT INTO claude_tool_policies (tool_name, mode, updated_at)
			VALUES ($1, $2, $3)
			ON CONFLICT (tool_name) DO UPDATE SET
				mode = EXCLUDED.mode,
				updated_at = EXCLUDED.updated_at
		`, u.ToolName, u.Mode, ts)
		if err != nil {
			return fmt.Errorf("upsert claude tool policy %s: %w", u.ToolName, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit claude tool policies tx: %w", err)
	}
	return nil
}

func (s *PGStore) DeleteClaudeToolPolicy(ctx context.Context, toolName string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM claude_tool_policies WHERE tool_name = $1`, toolName)
	if err != nil {
		return fmt.Errorf("delete claude tool policy %s: %w", toolName, err)
	}
	return nil
}

func (s *PGStore) ResetClaudeToolPolicies(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM claude_tool_policies`)
	if err != nil {
		return fmt.Errorf("reset claude tool policies: %w", err)
	}
	return nil
}

func (s *PGStore) ListClaudeCommandRules(ctx context.Context) ([]ClaudeCommandRuleRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, rule_type, pattern, action, enabled, note, created_at, updated_at
		FROM claude_command_rules
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list claude command rules: %w", err)
	}
	defer rows.Close()

	out := make([]ClaudeCommandRuleRecord, 0)
	for rows.Next() {
		var rec ClaudeCommandRuleRecord
		if err := rows.Scan(
			&rec.ID, &rec.RuleType, &rec.Pattern, &rec.Action,
			&rec.Enabled, &rec.Note, &rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan claude command rule: %w", err)
		}
		rec.CreatedAt = rec.CreatedAt.UTC()
		rec.UpdatedAt = rec.UpdatedAt.UTC()
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate claude command rules: %w", err)
	}
	return out, nil
}

func (s *PGStore) GetClaudeCommandRule(ctx context.Context, id string) (*ClaudeCommandRuleRecord, error) {
	var rec ClaudeCommandRuleRecord
	err := s.pool.QueryRow(ctx, `
		SELECT id, rule_type, pattern, action, enabled, note, created_at, updated_at
		FROM claude_command_rules
		WHERE id = $1
	`, id).Scan(
		&rec.ID, &rec.RuleType, &rec.Pattern, &rec.Action,
		&rec.Enabled, &rec.Note, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get claude command rule %s: %w", id, err)
	}
	rec.CreatedAt = rec.CreatedAt.UTC()
	rec.UpdatedAt = rec.UpdatedAt.UTC()
	return &rec, nil
}

func (s *PGStore) UpsertClaudeCommandRule(ctx context.Context, rec ClaudeCommandRuleRecord, now time.Time) (*ClaudeCommandRuleRecord, error) {
	ts := now.UTC()
	if strings.TrimSpace(rec.ID) == "" {
		rec.ID = NewID("crule")
	}
	var saved ClaudeCommandRuleRecord
	err := s.pool.QueryRow(ctx, `
		INSERT INTO claude_command_rules (id, rule_type, pattern, action, enabled, note, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		ON CONFLICT (rule_type, pattern) DO UPDATE SET
			action     = EXCLUDED.action,
			enabled    = EXCLUDED.enabled,
			note       = EXCLUDED.note,
			updated_at = EXCLUDED.updated_at
		RETURNING id, rule_type, pattern, action, enabled, note, created_at, updated_at
	`, rec.ID, rec.RuleType, rec.Pattern, rec.Action, rec.Enabled, rec.Note, ts).Scan(
		&saved.ID, &saved.RuleType, &saved.Pattern, &saved.Action,
		&saved.Enabled, &saved.Note, &saved.CreatedAt, &saved.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("upsert claude command rule: %w", err)
	}
	saved.CreatedAt = saved.CreatedAt.UTC()
	saved.UpdatedAt = saved.UpdatedAt.UTC()
	return &saved, nil
}

func (s *PGStore) UpdateClaudeCommandRule(ctx context.Context, id string, enabled *bool, action, note *string, now time.Time) (*ClaudeCommandRuleRecord, error) {
	cur, err := s.GetClaudeCommandRule(ctx, id)
	if err != nil {
		return nil, err
	}
	next := *cur
	if enabled != nil {
		next.Enabled = *enabled
	}
	if action != nil {
		next.Action = *action
	}
	if note != nil {
		next.Note = *note
	}
	ts := now.UTC()
	var saved ClaudeCommandRuleRecord
	err = s.pool.QueryRow(ctx, `
		UPDATE claude_command_rules
		SET enabled = $2, action = $3, note = $4, updated_at = $5
		WHERE id = $1
		RETURNING id, rule_type, pattern, action, enabled, note, created_at, updated_at
	`, id, next.Enabled, next.Action, next.Note, ts).Scan(
		&saved.ID, &saved.RuleType, &saved.Pattern, &saved.Action,
		&saved.Enabled, &saved.Note, &saved.CreatedAt, &saved.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("update claude command rule %s: %w", id, err)
	}
	saved.CreatedAt = saved.CreatedAt.UTC()
	saved.UpdatedAt = saved.UpdatedAt.UTC()
	return &saved, nil
}

func (s *PGStore) DeleteClaudeCommandRule(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM claude_command_rules WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete claude command rule %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PGStore) ResetClaudeCommandRules(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM claude_command_rules`)
	if err != nil {
		return fmt.Errorf("reset claude command rules: %w", err)
	}
	return nil
}

// ============================================================================
// Shared DNS Account Certificate Reference Contract (PGStore)
// ============================================================================

func (s *PGStore) ListDNSAccountCertificateRefs(ctx context.Context, accountID string) ([]protocol.DNSAccountCertificateRef, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT certificate_id, certificate_name, usage
		FROM dns_account_certificate_refs
		WHERE account_id = $1
		ORDER BY certificate_id ASC, usage ASC
	`, strings.TrimSpace(accountID))
	if err != nil {
		return nil, fmt.Errorf("list dns account certificate refs %s: %w", accountID, err)
	}
	defer rows.Close()

	out := []protocol.DNSAccountCertificateRef{}
	for rows.Next() {
		var ref protocol.DNSAccountCertificateRef
		if err := rows.Scan(&ref.CertificateID, &ref.CertificateName, &ref.Usage); err != nil {
			return nil, fmt.Errorf("scan dns account certificate ref: %w", err)
		}
		out = append(out, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PGStore) CountDNSAccountCertificateRefs(ctx context.Context) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT account_id, COUNT(DISTINCT certificate_id)
		FROM dns_account_certificate_refs
		GROUP BY account_id
	`)
	if err != nil {
		return nil, fmt.Errorf("count dns account certificate refs: %w", err)
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var accID string
		var cnt int
		if err := rows.Scan(&accID, &cnt); err != nil {
			return nil, fmt.Errorf("scan dns account certificate ref count: %w", err)
		}
		counts[accID] = cnt
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return counts, nil
}

func (s *PGStore) ReplaceCertificateDNSAccountRefs(ctx context.Context, certificateID, certificateName string, refs []DNSAccountRefBinding, now time.Time) error {
	certID := strings.TrimSpace(certificateID)
	if certID == "" {
		return errors.New("certificate id is required")
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin replace dns account cert refs tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM dns_account_certificate_refs WHERE certificate_id = $1`, certID); err != nil {
		return fmt.Errorf("clear existing dns account cert refs for %s: %w", certID, err)
	}

	type refKey struct {
		accountID string
		usage     string
	}
	seen := make(map[refKey]struct{}, len(refs))
	ts := now.UTC()
	cleanName := strings.TrimSpace(certificateName)

	for _, b := range refs {
		accID := strings.TrimSpace(b.AccountID)
		if accID == "" {
			continue
		}
		usage := strings.TrimSpace(b.Usage)
		if usage == "" {
			usage = "default"
		}
		k := refKey{accountID: accID, usage: usage}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}

		if _, err := tx.Exec(ctx, `
			INSERT INTO dns_account_certificate_refs (account_id, certificate_id, certificate_name, usage, created_at)
			VALUES ($1, $2, $3, $4, $5)
		`, accID, certID, cleanName, usage, ts); err != nil {
			if isPGForeignKeyViolation(err) {
				return fmt.Errorf("dns provider account %s: %w", accID, ErrNotFound)
			}
			return fmt.Errorf("insert dns account cert ref (%s, %s, %s): %w", accID, certID, usage, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit replace dns account cert refs: %w", err)
	}
	return nil
}

// ============================================================================
// ACME Accounts (PGStore)
// ============================================================================

func (s *PGStore) ListACMEAccounts(ctx context.Context) ([]ACMEAccountRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, ca_provider, directory_url, email,
		       eab_kid, eab_hmac_key_enc, eab_hmac_key_masked,
		       account_key_enc, account_key_masked, account_uri,
		       is_default, status, last_error, created_at, updated_at
		FROM acme_accounts
		ORDER BY is_default DESC, created_at ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list acme accounts: %w", err)
	}
	defer rows.Close()

	out := []ACMEAccountRecord{}
	for rows.Next() {
		var rec ACMEAccountRecord
		if err := rows.Scan(
			&rec.ID, &rec.Name, &rec.CAProvider, &rec.DirectoryURL, &rec.Email,
			&rec.EABKID, &rec.EABHMACKeyEnc, &rec.EABHMACKeyMasked,
			&rec.AccountKeyEnc, &rec.AccountKeyMasked, &rec.AccountURI,
			&rec.IsDefault, &rec.Status, &rec.LastError, &rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan acme account: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PGStore) GetACMEAccount(ctx context.Context, id string) (*ACMEAccountRecord, error) {
	var rec ACMEAccountRecord
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, ca_provider, directory_url, email,
		       eab_kid, eab_hmac_key_enc, eab_hmac_key_masked,
		       account_key_enc, account_key_masked, account_uri,
		       is_default, status, last_error, created_at, updated_at
		FROM acme_accounts
		WHERE id = $1
	`, strings.TrimSpace(id)).Scan(
		&rec.ID, &rec.Name, &rec.CAProvider, &rec.DirectoryURL, &rec.Email,
		&rec.EABKID, &rec.EABHMACKeyEnc, &rec.EABHMACKeyMasked,
		&rec.AccountKeyEnc, &rec.AccountKeyMasked, &rec.AccountURI,
		&rec.IsDefault, &rec.Status, &rec.LastError, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get acme account %s: %w", id, err)
	}
	return &rec, nil
}

func (s *PGStore) UpsertACMEAccount(ctx context.Context, rec ACMEAccountRecord, now time.Time) (*ACMEAccountRecord, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin upsert acme account tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ts := now.UTC()
	status := strings.TrimSpace(rec.Status)
	if status == "" {
		status = protocol.ACMEAccountStatusReady
	}

	if rec.IsDefault {
		if _, err := tx.Exec(ctx, `
			UPDATE acme_accounts SET is_default = FALSE, updated_at = $2
			WHERE id <> $1 AND is_default = TRUE
		`, rec.ID, ts); err != nil {
			return nil, fmt.Errorf("clear previous default acme account: %w", err)
		}
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO acme_accounts (
			id, name, ca_provider, directory_url, email,
			eab_kid, eab_hmac_key_enc, eab_hmac_key_masked,
			account_key_enc, account_key_masked, account_uri,
			is_default, status, last_error, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8,
			$9, $10, $11,
			$12, $13, $14, $15, $15
		)
		ON CONFLICT (id) DO UPDATE SET
			name                = EXCLUDED.name,
			directory_url       = EXCLUDED.directory_url,
			email               = EXCLUDED.email,
			eab_kid             = EXCLUDED.eab_kid,
			eab_hmac_key_enc    = EXCLUDED.eab_hmac_key_enc,
			eab_hmac_key_masked = EXCLUDED.eab_hmac_key_masked,
			account_key_enc     = EXCLUDED.account_key_enc,
			account_key_masked  = EXCLUDED.account_key_masked,
			account_uri         = EXCLUDED.account_uri,
			is_default          = EXCLUDED.is_default,
			status              = EXCLUDED.status,
			last_error          = EXCLUDED.last_error,
			updated_at          = EXCLUDED.updated_at
	`,
		strings.TrimSpace(rec.ID),
		strings.TrimSpace(rec.Name),
		strings.TrimSpace(rec.CAProvider),
		strings.TrimSpace(rec.DirectoryURL),
		strings.TrimSpace(rec.Email),
		strings.TrimSpace(rec.EABKID),
		strings.TrimSpace(rec.EABHMACKeyEnc),
		strings.TrimSpace(rec.EABHMACKeyMasked),
		strings.TrimSpace(rec.AccountKeyEnc),
		strings.TrimSpace(rec.AccountKeyMasked),
		strings.TrimSpace(rec.AccountURI),
		rec.IsDefault,
		status,
		strings.TrimSpace(rec.LastError),
		ts,
	)
	if err != nil {
		return nil, fmt.Errorf("upsert acme account %s: %w", rec.ID, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit upsert acme account: %w", err)
	}
	return s.GetACMEAccount(ctx, rec.ID)
}

func (s *PGStore) UpdateACMEAccountRegistration(ctx context.Context, id, accountURI, status, lastError string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE acme_accounts
		SET account_uri = $2,
		    status = CASE WHEN $3 <> '' THEN $3 ELSE status END,
		    last_error = $4,
		    updated_at = $5
		WHERE id = $1
	`, strings.TrimSpace(id), strings.TrimSpace(accountURI), strings.TrimSpace(status), strings.TrimSpace(lastError), now.UTC())
	if err != nil {
		return fmt.Errorf("update acme account registration %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PGStore) DeleteACMEAccount(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin delete acme account tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lockedID string
	if err := tx.QueryRow(ctx, `SELECT id FROM acme_accounts WHERE id = $1 FOR UPDATE`, cleanID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("check acme account %s: %w", cleanID, err)
	}

	var refCount int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM managed_certificates WHERE acme_account_id = $1`, cleanID).Scan(&refCount); err != nil {
		return fmt.Errorf("check managed certificates referencing acme account %s: %w", cleanID, err)
	}
	if refCount > 0 {
		return ErrResourceInUse
	}

	tag, err := tx.Exec(ctx, `DELETE FROM acme_accounts WHERE id = $1`, cleanID)
	if err != nil {
		if isPGForeignKeyViolation(err) {
			return ErrResourceInUse
		}
		return fmt.Errorf("delete acme account %s: %w", cleanID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete acme account %s: %w", cleanID, err)
	}
	return nil
}

func (s *PGStore) CountACMEAccountCertificates(ctx context.Context) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT acme_account_id, COUNT(*)
		FROM managed_certificates
		GROUP BY acme_account_id
	`)
	if err != nil {
		return nil, fmt.Errorf("count acme account certificates: %w", err)
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var accID string
		var cnt int
		if err := rows.Scan(&accID, &cnt); err != nil {
			return nil, fmt.Errorf("scan acme account certificate count: %w", err)
		}
		counts[accID] = cnt
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return counts, nil
}

func (s *PGStore) ListACMEAccountCertificateRefs(ctx context.Context, acmeAccountID string) ([]protocol.DNSAccountCertificateRef, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name
		FROM managed_certificates
		WHERE acme_account_id = $1
		ORDER BY id ASC
	`, strings.TrimSpace(acmeAccountID))
	if err != nil {
		return nil, fmt.Errorf("list acme account certificate refs %s: %w", acmeAccountID, err)
	}
	defer rows.Close()

	out := []protocol.DNSAccountCertificateRef{}
	for rows.Next() {
		var ref protocol.DNSAccountCertificateRef
		if err := rows.Scan(&ref.CertificateID, &ref.CertificateName); err != nil {
			return nil, fmt.Errorf("scan acme account certificate ref: %w", err)
		}
		ref.Usage = "acme_account"
		out = append(out, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ============================================================================
// Managed Certificates & Execution Runs (PGStore)
// ============================================================================

func scanManagedCertificateRow(scan func(dest ...any) error) (ManagedCertificateRecord, error) {
	var (
		rec        ManagedCertificateRecord
		domainsRaw []byte
		rulesRaw   []byte
		sansRaw    []byte
	)
	if err := scan(
		&rec.ID, &rec.Name, &rec.ACMEAccountID,
		&domainsRaw, &rec.RegisteredDomainID, &rec.HostnameEndpointID,
		&rec.KeyAlgorithm, &rec.ValidationMode, &rec.DefaultDNSAccountID,
		&rec.DelegationTargetFQDN, &rulesRaw,
		&rec.AutoRenew, &rec.RenewBeforeDays, &rec.Status,
		&rec.CertSerial, &rec.CertFingerprint, &rec.CertIssuer,
		&rec.CertNotBefore, &rec.CertNotAfter, &sansRaw,
		&rec.FullchainPEMEnc, &rec.PrivkeyPEMEnc,
		&rec.LastIssuedAt, &rec.LastError, &rec.ConsecutiveFailures, &rec.NextRetryAt,
		&rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return rec, err
	}
	rec.Domains = []string{}
	if len(domainsRaw) > 0 {
		_ = json.Unmarshal(domainsRaw, &rec.Domains)
	}
	rec.ValidationRules = []protocol.CertificateDomainValidationRule{}
	if len(rulesRaw) > 0 {
		_ = json.Unmarshal(rulesRaw, &rec.ValidationRules)
	}
	rec.CertSANs = []string{}
	if len(sansRaw) > 0 {
		_ = json.Unmarshal(sansRaw, &rec.CertSANs)
	}
	return rec, nil
}

const managedCertificateSelectCols = `
	id, name, acme_account_id,
	domains_json, registered_domain_id, hostname_endpoint_id,
	key_algorithm, validation_mode, default_dns_account_id,
	delegation_target_fqdn, validation_rules_json,
	auto_renew, renew_before_days, status,
	cert_serial, cert_fingerprint, cert_issuer,
	cert_not_before, cert_not_after, cert_sans_json,
	fullchain_pem_enc, privkey_pem_enc,
	last_issued_at, last_error, consecutive_failures, next_retry_at,
	created_at, updated_at
`

func (s *PGStore) ListManagedCertificates(ctx context.Context) ([]ManagedCertificateRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+managedCertificateSelectCols+`
		FROM managed_certificates
		ORDER BY created_at DESC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list managed certificates: %w", err)
	}
	defer rows.Close()

	out := []ManagedCertificateRecord{}
	for rows.Next() {
		rec, err := scanManagedCertificateRow(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan managed certificate: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PGStore) GetManagedCertificate(ctx context.Context, id string) (*ManagedCertificateRecord, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+managedCertificateSelectCols+`
		FROM managed_certificates
		WHERE id = $1
	`, strings.TrimSpace(id))
	rec, err := scanManagedCertificateRow(row.Scan)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get managed certificate %s: %w", id, err)
	}
	return &rec, nil
}

func (s *PGStore) UpsertManagedCertificate(ctx context.Context, rec ManagedCertificateRecord, dnsRefs []DNSAccountRefBinding, now time.Time) (*ManagedCertificateRecord, error) {
	if rec.Domains == nil {
		rec.Domains = []string{}
	}
	if rec.ValidationRules == nil {
		rec.ValidationRules = []protocol.CertificateDomainValidationRule{}
	}
	if rec.CertSANs == nil {
		rec.CertSANs = []string{}
	}
	domainsBytes, err := json.Marshal(rec.Domains)
	if err != nil {
		return nil, fmt.Errorf("marshal domains_json: %w", err)
	}
	rulesBytes, err := json.Marshal(rec.ValidationRules)
	if err != nil {
		return nil, fmt.Errorf("marshal validation_rules_json: %w", err)
	}
	sansBytes, err := json.Marshal(rec.CertSANs)
	if err != nil {
		return nil, fmt.Errorf("marshal cert_sans_json: %w", err)
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin upsert managed certificate tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ts := now.UTC()
	certID := strings.TrimSpace(rec.ID)
	certName := strings.TrimSpace(rec.Name)

	_, err = tx.Exec(ctx, `
		INSERT INTO managed_certificates (
			id, name, acme_account_id,
			domains_json, registered_domain_id, hostname_endpoint_id,
			key_algorithm, validation_mode, default_dns_account_id,
			delegation_target_fqdn, validation_rules_json,
			auto_renew, renew_before_days, status,
			cert_serial, cert_fingerprint, cert_issuer,
			cert_not_before, cert_not_after, cert_sans_json,
			fullchain_pem_enc, privkey_pem_enc,
			last_issued_at, last_error, consecutive_failures, next_retry_at,
			created_at, updated_at
		) VALUES (
			$1, $2, $3,
			$4::jsonb, $5, $6,
			$7, $8, $9,
			$10, $11::jsonb,
			$12, $13, $14,
			$15, $16, $17,
			$18, $19, $20::jsonb,
			$21, $22,
			$23, $24, $25, $26,
			$27, $27
		)
		ON CONFLICT (id) DO UPDATE SET
			name                   = EXCLUDED.name,
			acme_account_id        = EXCLUDED.acme_account_id,
			domains_json           = EXCLUDED.domains_json,
			registered_domain_id   = EXCLUDED.registered_domain_id,
			hostname_endpoint_id   = EXCLUDED.hostname_endpoint_id,
			key_algorithm          = EXCLUDED.key_algorithm,
			validation_mode        = EXCLUDED.validation_mode,
			default_dns_account_id = EXCLUDED.default_dns_account_id,
			delegation_target_fqdn = EXCLUDED.delegation_target_fqdn,
			validation_rules_json  = EXCLUDED.validation_rules_json,
			auto_renew             = EXCLUDED.auto_renew,
			renew_before_days      = EXCLUDED.renew_before_days,
			updated_at             = EXCLUDED.updated_at
	`,
		certID, certName, strings.TrimSpace(rec.ACMEAccountID),
		string(domainsBytes), strings.TrimSpace(rec.RegisteredDomainID), strings.TrimSpace(rec.HostnameEndpointID),
		strings.TrimSpace(rec.KeyAlgorithm), strings.TrimSpace(rec.ValidationMode), strings.TrimSpace(rec.DefaultDNSAccountID),
		strings.TrimSpace(rec.DelegationTargetFQDN), string(rulesBytes),
		rec.AutoRenew, rec.RenewBeforeDays, strings.TrimSpace(rec.Status),
		strings.TrimSpace(rec.CertSerial), strings.TrimSpace(rec.CertFingerprint), strings.TrimSpace(rec.CertIssuer),
		rec.CertNotBefore, rec.CertNotAfter, string(sansBytes),
		strings.TrimSpace(rec.FullchainPEMEnc), strings.TrimSpace(rec.PrivkeyPEMEnc),
		rec.LastIssuedAt, strings.TrimSpace(rec.LastError), rec.ConsecutiveFailures, rec.NextRetryAt,
		ts,
	)
	if err != nil {
		if isPGForeignKeyViolation(err) {
			return nil, fmt.Errorf("acme account %s: %w", rec.ACMEAccountID, ErrNotFound)
		}
		return nil, fmt.Errorf("upsert managed certificate %s: %w", certID, err)
	}

	// Atomically sync dns_account_certificate_refs within the same transaction.
	if _, err := tx.Exec(ctx, `DELETE FROM dns_account_certificate_refs WHERE certificate_id = $1`, certID); err != nil {
		return nil, fmt.Errorf("clear dns account cert refs for %s: %w", certID, err)
	}
	type refKey struct {
		accID string
		usage string
	}
	seen := make(map[refKey]struct{}, len(dnsRefs))
	for _, b := range dnsRefs {
		accID := strings.TrimSpace(b.AccountID)
		if accID == "" {
			continue
		}
		usage := strings.TrimSpace(b.Usage)
		if usage == "" {
			usage = "default"
		}
		k := refKey{accID: accID, usage: usage}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		if _, err := tx.Exec(ctx, `
			INSERT INTO dns_account_certificate_refs (account_id, certificate_id, certificate_name, usage, created_at)
			VALUES ($1, $2, $3, $4, $5)
		`, accID, certID, certName, usage, ts); err != nil {
			if isPGForeignKeyViolation(err) {
				return nil, fmt.Errorf("dns provider account %s: %w", accID, ErrNotFound)
			}
			return nil, fmt.Errorf("insert dns account cert ref (%s, %s, %s): %w", accID, certID, usage, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit upsert managed certificate %s: %w", certID, err)
	}
	return s.GetManagedCertificate(ctx, certID)
}

func (s *PGStore) UpdateManagedCertificateIssuanceState(ctx context.Context, rec ManagedCertificateRecord, now time.Time) (*ManagedCertificateRecord, error) {
	if rec.CertSANs == nil {
		rec.CertSANs = []string{}
	}
	sansBytes, err := json.Marshal(rec.CertSANs)
	if err != nil {
		return nil, fmt.Errorf("marshal cert_sans_json: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE managed_certificates
		SET status               = $2,
		    cert_serial          = $3,
		    cert_fingerprint     = $4,
		    cert_issuer          = $5,
		    cert_not_before      = $6,
		    cert_not_after       = $7,
		    cert_sans_json       = $8::jsonb,
		    fullchain_pem_enc    = $9,
		    privkey_pem_enc      = $10,
		    last_issued_at       = $11,
		    last_error           = $12,
		    consecutive_failures = $13,
		    next_retry_at        = $14,
		    updated_at           = $15
		WHERE id = $1
	`,
		strings.TrimSpace(rec.ID),
		strings.TrimSpace(rec.Status),
		strings.TrimSpace(rec.CertSerial),
		strings.TrimSpace(rec.CertFingerprint),
		strings.TrimSpace(rec.CertIssuer),
		rec.CertNotBefore,
		rec.CertNotAfter,
		string(sansBytes),
		strings.TrimSpace(rec.FullchainPEMEnc),
		strings.TrimSpace(rec.PrivkeyPEMEnc),
		rec.LastIssuedAt,
		strings.TrimSpace(rec.LastError),
		rec.ConsecutiveFailures,
		rec.NextRetryAt,
		now.UTC(),
	)
	if err != nil {
		return nil, fmt.Errorf("update managed certificate issuance state %s: %w", rec.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return s.GetManagedCertificate(ctx, rec.ID)
}

func (s *PGStore) DeleteManagedCertificate(ctx context.Context, id string) error {
	cleanID := strings.TrimSpace(id)
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin delete managed certificate tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM dns_account_certificate_refs WHERE certificate_id = $1`, cleanID); err != nil {
		return fmt.Errorf("delete dns refs for certificate %s: %w", cleanID, err)
	}
	tag, err := tx.Exec(ctx, `DELETE FROM managed_certificates WHERE id = $1`, cleanID)
	if err != nil {
		return fmt.Errorf("delete managed certificate %s: %w", cleanID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete managed certificate %s: %w", cleanID, err)
	}
	return nil
}

func (s *PGStore) CreateCertificateRun(ctx context.Context, run CertificateRunRecord) (*CertificateRunRecord, error) {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO certificate_runs (
			id, certificate_id, target_id, target_name,
			action, trigger_source, actor, status,
			summary, output, error_message, cert_fingerprint,
			started_at, finished_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
	`,
		strings.TrimSpace(run.ID),
		strings.TrimSpace(run.CertificateID),
		strings.TrimSpace(run.TargetID),
		strings.TrimSpace(run.TargetName),
		strings.TrimSpace(run.Action),
		strings.TrimSpace(run.TriggerSource),
		strings.TrimSpace(run.Actor),
		strings.TrimSpace(run.Status),
		strings.TrimSpace(run.Summary),
		run.Output,
		strings.TrimSpace(run.ErrorMessage),
		strings.TrimSpace(run.CertFingerprint),
		run.StartedAt.UTC(),
		run.FinishedAt,
	)
	if err != nil {
		if isPGForeignKeyViolation(err) {
			return nil, fmt.Errorf("managed certificate %s: %w", run.CertificateID, ErrNotFound)
		}
		return nil, fmt.Errorf("create certificate run %s: %w", run.ID, err)
	}
	cp := run
	return &cp, nil
}

func (s *PGStore) UpdateCertificateRun(ctx context.Context, run CertificateRunRecord) (*CertificateRunRecord, error) {
	var out CertificateRunRecord
	err := s.pool.QueryRow(ctx, `
		UPDATE certificate_runs
		SET status           = $2,
		    summary          = $3,
		    output           = $4,
		    error_message    = $5,
		    cert_fingerprint = $6,
		    finished_at      = $7
		WHERE id = $1
		RETURNING id, certificate_id, target_id, target_name,
		          action, trigger_source, actor, status,
		          summary, output, error_message, cert_fingerprint,
		          started_at, finished_at
	`,
		strings.TrimSpace(run.ID),
		strings.TrimSpace(run.Status),
		strings.TrimSpace(run.Summary),
		run.Output,
		strings.TrimSpace(run.ErrorMessage),
		strings.TrimSpace(run.CertFingerprint),
		run.FinishedAt,
	).Scan(
		&out.ID, &out.CertificateID, &out.TargetID, &out.TargetName,
		&out.Action, &out.TriggerSource, &out.Actor, &out.Status,
		&out.Summary, &out.Output, &out.ErrorMessage, &out.CertFingerprint,
		&out.StartedAt, &out.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("update certificate run %s: %w", run.ID, err)
	}
	return &out, nil
}

func (s *PGStore) ListCertificateRuns(ctx context.Context, certificateID string, limit int) ([]CertificateRunRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, certificate_id, target_id, target_name,
		       action, trigger_source, actor, status,
		       summary, output, error_message, cert_fingerprint,
		       started_at, finished_at
		FROM certificate_runs
		WHERE certificate_id = $1
		ORDER BY started_at DESC, id DESC
		LIMIT $2
	`, strings.TrimSpace(certificateID), limit)
	if err != nil {
		return nil, fmt.Errorf("list certificate runs %s: %w", certificateID, err)
	}
	defer rows.Close()

	out := []CertificateRunRecord{}
	for rows.Next() {
		var r CertificateRunRecord
		if err := rows.Scan(
			&r.ID, &r.CertificateID, &r.TargetID, &r.TargetName,
			&r.Action, &r.TriggerSource, &r.Actor, &r.Status,
			&r.Summary, &r.Output, &r.ErrorMessage, &r.CertFingerprint,
			&r.StartedAt, &r.FinishedAt,
		); err != nil {
			return nil, fmt.Errorf("scan certificate run: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ============================================================================
// Certificate Deployment Targets (PGStore)
// ============================================================================

const certDeployTargetSelectCols = `
	id, managed_certificate_id, name, enabled, target_type, host_id,
	config_json, last_deployed_fingerprint, status, last_deployed_at,
	last_error, created_at, updated_at
`

func scanCertDeployTargetRow(scan func(dest ...any) error) (CertificateDeployTargetRecord, error) {
	var (
		rec    CertificateDeployTargetRecord
		cfgRaw []byte
	)
	if err := scan(
		&rec.ID, &rec.ManagedCertificateID, &rec.Name, &rec.Enabled,
		&rec.TargetType, &rec.HostID, &cfgRaw, &rec.LastDeployedFingerprint,
		&rec.Status, &rec.LastDeployedAt, &rec.LastError,
		&rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return rec, err
	}
	if len(cfgRaw) == 0 {
		rec.ConfigJSON = json.RawMessage(`{}`)
	} else {
		rec.ConfigJSON = append(json.RawMessage(nil), cfgRaw...)
	}
	return rec, nil
}

func (s *PGStore) ListCertificateDeployTargets(ctx context.Context, certificateID string) ([]CertificateDeployTargetRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+certDeployTargetSelectCols+`
		FROM certificate_deploy_targets
		WHERE managed_certificate_id = $1
		ORDER BY created_at ASC, id ASC
	`, strings.TrimSpace(certificateID))
	if err != nil {
		return nil, fmt.Errorf("list certificate deploy targets %s: %w", certificateID, err)
	}
	defer rows.Close()

	out := []CertificateDeployTargetRecord{}
	for rows.Next() {
		rec, err := scanCertDeployTargetRow(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan certificate deploy target: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PGStore) ListAllCertificateDeployTargets(ctx context.Context) ([]CertificateDeployTargetRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+certDeployTargetSelectCols+`
		FROM certificate_deploy_targets
		ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list all certificate deploy targets: %w", err)
	}
	defer rows.Close()

	out := []CertificateDeployTargetRecord{}
	for rows.Next() {
		rec, err := scanCertDeployTargetRow(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan certificate deploy target: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PGStore) ListCertificateDeployTargetsByHost(ctx context.Context, hostID string) ([]CertificateDeployTargetRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+certDeployTargetSelectCols+`
		FROM certificate_deploy_targets
		WHERE host_id = $1
		ORDER BY created_at ASC, id ASC
	`, strings.TrimSpace(hostID))
	if err != nil {
		return nil, fmt.Errorf("list certificate deploy targets by host %s: %w", hostID, err)
	}
	defer rows.Close()

	out := []CertificateDeployTargetRecord{}
	for rows.Next() {
		rec, err := scanCertDeployTargetRow(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("scan certificate deploy target: %w", err)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PGStore) GetCertificateDeployTarget(ctx context.Context, certificateID, targetID string) (*CertificateDeployTargetRecord, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT `+certDeployTargetSelectCols+`
		FROM certificate_deploy_targets
		WHERE managed_certificate_id = $1 AND id = $2
	`, strings.TrimSpace(certificateID), strings.TrimSpace(targetID))
	rec, err := scanCertDeployTargetRow(row.Scan)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get certificate deploy target %s: %w", targetID, err)
	}
	return &rec, nil
}

func (s *PGStore) UpsertCertificateDeployTarget(ctx context.Context, rec CertificateDeployTargetRecord, now time.Time) (*CertificateDeployTargetRecord, error) {
	cfgStr := strings.TrimSpace(string(rec.ConfigJSON))
	if cfgStr == "" {
		cfgStr = "{}"
	}
	status := strings.TrimSpace(rec.Status)
	if status == "" {
		status = protocol.CertDeployTargetStatusIdle
	}
	ts := now.UTC()
	targetID := strings.TrimSpace(rec.ID)
	certID := strings.TrimSpace(rec.ManagedCertificateID)

	// Config upsert ONLY mutates target configuration columns on conflict and
	// preserves runtime deployment state (last_deployed_fingerprint, status,
	// last_deployed_at, last_error) managed via UpdateCertificateDeployTargetState.
	_, err := s.pool.Exec(ctx, `
		INSERT INTO certificate_deploy_targets (
			id, managed_certificate_id, name, enabled, target_type, host_id,
			config_json, last_deployed_fingerprint, status, last_deployed_at,
			last_error, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7::jsonb, $8, $9, $10,
			$11, $12, $12
		)
		ON CONFLICT (id) DO UPDATE SET
			name        = EXCLUDED.name,
			enabled     = EXCLUDED.enabled,
			target_type = EXCLUDED.target_type,
			host_id     = EXCLUDED.host_id,
			config_json = EXCLUDED.config_json,
			updated_at  = EXCLUDED.updated_at
		WHERE certificate_deploy_targets.managed_certificate_id = EXCLUDED.managed_certificate_id
	`,
		targetID,
		certID,
		strings.TrimSpace(rec.Name),
		rec.Enabled,
		strings.TrimSpace(rec.TargetType),
		strings.TrimSpace(rec.HostID),
		cfgStr,
		strings.TrimSpace(rec.LastDeployedFingerprint),
		status,
		rec.LastDeployedAt,
		strings.TrimSpace(rec.LastError),
		ts,
	)
	if err != nil {
		if isPGForeignKeyViolation(err) {
			return nil, fmt.Errorf("managed certificate %s: %w", certID, ErrNotFound)
		}
		return nil, fmt.Errorf("upsert certificate deploy target %s: %w", targetID, err)
	}
	return s.GetCertificateDeployTarget(ctx, certID, targetID)
}

func (s *PGStore) UpdateCertificateDeployTargetState(
	ctx context.Context,
	targetID, status, lastDeployedFingerprint, lastError string,
	lastDeployedAt *time.Time,
	now time.Time,
) (*CertificateDeployTargetRecord, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE certificate_deploy_targets
		SET status                    = $2,
		    last_deployed_fingerprint = $3,
		    last_error                = $4,
		    last_deployed_at          = $5,
		    updated_at                = $6
		WHERE id = $1
		RETURNING `+certDeployTargetSelectCols+`
	`,
		strings.TrimSpace(targetID),
		strings.TrimSpace(status),
		strings.TrimSpace(lastDeployedFingerprint),
		strings.TrimSpace(lastError),
		lastDeployedAt,
		now.UTC(),
	)
	rec, err := scanCertDeployTargetRow(row.Scan)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("update certificate deploy target state %s: %w", targetID, err)
	}
	return &rec, nil
}

func (s *PGStore) DeleteCertificateDeployTarget(ctx context.Context, certificateID, targetID string) error {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM certificate_deploy_targets
		WHERE managed_certificate_id = $1 AND id = $2
	`, strings.TrimSpace(certificateID), strings.TrimSpace(targetID))
	if err != nil {
		return fmt.Errorf("delete certificate deploy target %s: %w", targetID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
