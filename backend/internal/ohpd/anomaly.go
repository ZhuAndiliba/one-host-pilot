package ohpd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"one-host-pilot/backend/internal/protocol"
)

// AnomalyCandidate represents an active anomaly detected from observed non-null probe data.
type AnomalyCandidate struct {
	Severity       protocol.AnomalySeverity
	Title          string
	Brief          string
	PluginID       string
	TargetTab      string
	TargetObjectID string
	TargetLabel    string
}

// AnomalyTarget uniquely identifies an anomaly slot on a host.
type AnomalyTarget struct {
	TargetTab      string
	TargetObjectID string
}

// AnomalyEvaluation holds the active anomalies to upsert, the specific healthy
// targets that may be marked resolved, and authoritative observed target lists
// for collectors that explicitly confirmed status == "ok".
//
// Semantic Iron Rule: missing/null data or failed/omitted collectors NEVER
// produce a ResolvedTarget or AuthoritativeObserved entry, so existing
// anomalies are never auto-cleared when telemetry is absent or degraded.
type AnomalyEvaluation struct {
	Active                []AnomalyCandidate
	Resolved              []AnomalyTarget
	AuthoritativeObserved map[string][]string
}

func collectorStatusOK(cs map[string]protocol.CollectorState, key string) bool {
	if cs == nil {
		return false
	}
	state, ok := cs[key]
	return ok && strings.EqualFold(strings.TrimSpace(string(state.Status)), string(protocol.CollectorStatusOK))
}

// EffectivePayloadDigest returns report.PayloadDigest if non-empty, or computes
// a deterministic SHA-256 digest over the report's metrics, disks, and inventory.
func EffectivePayloadDigest(report protocol.ProbeReport) string {
	if d := strings.TrimSpace(report.PayloadDigest); d != "" {
		return d
	}
	canonical := struct {
		Metrics   protocol.ProbeMetrics    `json:"metrics"`
		Disks     []protocol.ProbeDisk     `json:"disks"`
		Inventory *protocol.ProbeInventory `json:"inventory,omitempty"`
	}{
		Metrics:   report.Metrics,
		Disks:     report.Disks,
		Inventory: report.Inventory,
	}
	raw, _ := json.Marshal(canonical)
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// EvaluateAnomalies inspects observed probe data and returns anomalies to upsert
// and explicitly observed healthy targets to resolve.
//
// When a subsystem (disks, systemd, docker, nginx) is omitted (nil) or an
// individual metric (e.g. disk.UsedPct) is nil, it is skipped completely so
// existing anomalies are preserved.
func EvaluateAnomalies(report protocol.ProbeReport) AnomalyEvaluation {
	var eval AnomalyEvaluation

	// 1. Disk mounts -> plugin "monitoring", tab "monitoring", targetObjectId = mount_point
	if report.Disks != nil {
		for _, disk := range report.Disks {
			mp := strings.TrimSpace(disk.MountPoint)
			if mp == "" || disk.UsedPct == nil {
				// Missing/null usage -> NEVER clear or fabricate anomaly.
				continue
			}
			pct := *disk.UsedPct
			switch {
			case pct >= 90.0:
				eval.Active = append(eval.Active, AnomalyCandidate{
					Severity:       protocol.SeverityCritical,
					Title:          fmt.Sprintf("磁盘 %s 使用率严重告警 (%.1f%%)", mp, pct),
					Brief:          fmt.Sprintf("挂载点 %s (%s) 已使用 %.1f%%，超过 90%% 临界阈值", mp, disk.Device, pct),
					PluginID:       "monitoring",
					TargetTab:      "monitoring",
					TargetObjectID: mp,
					TargetLabel:    mp,
				})
			case pct >= 85.0:
				eval.Active = append(eval.Active, AnomalyCandidate{
					Severity:       protocol.SeverityWarning,
					Title:          fmt.Sprintf("磁盘 %s 使用率偏高 (%.1f%%)", mp, pct),
					Brief:          fmt.Sprintf("挂载点 %s (%s) 已使用 %.1f%%，超过 85%% 预警阈值", mp, disk.Device, pct),
					PluginID:       "monitoring",
					TargetTab:      "monitoring",
					TargetObjectID: mp,
					TargetLabel:    mp,
				})
			default:
				eval.Resolved = append(eval.Resolved, AnomalyTarget{
					TargetTab:      "monitoring",
					TargetObjectID: mp,
				})
			}
		}
	}

	if report.Inventory == nil {
		return eval
	}

	// 2. Systemd units -> plugin "systemd", tab "systemd", targetObjectId = unit.Name
	observedSystemd := make([]string, 0, len(report.Inventory.SystemdUnits))
	if report.Inventory.SystemdUnits != nil {
		for _, unit := range report.Inventory.SystemdUnits {
			name := strings.TrimSpace(unit.Name)
			if name == "" {
				continue
			}
			observedSystemd = append(observedSystemd, name)
			active := strings.ToLower(strings.TrimSpace(unit.ActiveState))
			sub := strings.ToLower(strings.TrimSpace(unit.SubState))
			if active == "" && sub == "" {
				// Missing state -> never clear.
				continue
			}
			if active == "failed" || sub == "failed" {
				eval.Active = append(eval.Active, AnomalyCandidate{
					Severity:       protocol.SeverityCritical,
					Title:          fmt.Sprintf("systemd 单元 %s 运行失败", name),
					Brief:          fmt.Sprintf("单元 %s 当前状态 %s/%s", name, unit.ActiveState, unit.SubState),
					PluginID:       "systemd",
					TargetTab:      "systemd",
					TargetObjectID: name,
					TargetLabel:    name,
				})
			} else {
				eval.Resolved = append(eval.Resolved, AnomalyTarget{
					TargetTab:      "systemd",
					TargetObjectID: name,
				})
			}
		}
	}
	if collectorStatusOK(report.Inventory.CollectorStatuses, "systemd") {
		if eval.AuthoritativeObserved == nil {
			eval.AuthoritativeObserved = make(map[string][]string)
		}
		eval.AuthoritativeObserved["systemd"] = observedSystemd
	}

	// 3. Docker containers -> plugin "docker", tab "docker", targetObjectId = container.Name
	observedDocker := make([]string, 0, len(report.Inventory.DockerContainers))
	if report.Inventory.DockerContainers != nil {
		for _, ctr := range report.Inventory.DockerContainers {
			target := strings.TrimSpace(ctr.Name)
			if target == "" {
				target = strings.TrimSpace(ctr.ID)
			}
			if target == "" {
				continue
			}
			observedDocker = append(observedDocker, target)
			state := strings.ToLower(strings.TrimSpace(ctr.State))
			health := strings.ToLower(strings.TrimSpace(ctr.Health))
			if state == "" && health == "" {
				continue
			}

			switch {
			case state == "exited" || state == "dead":
				eval.Active = append(eval.Active, AnomalyCandidate{
					Severity:       protocol.SeverityCritical,
					Title:          fmt.Sprintf("容器 %s 已退出 (%s)", target, ctr.State),
					Brief:          fmt.Sprintf("Docker 容器 %s (%s) 状态为 %s，重启次数 %d", target, ctr.Image, ctr.State, ctr.Restarts),
					PluginID:       "docker",
					TargetTab:      "docker",
					TargetObjectID: target,
					TargetLabel:    target,
				})
			case health == "unhealthy":
				eval.Active = append(eval.Active, AnomalyCandidate{
					Severity:       protocol.SeverityCritical,
					Title:          fmt.Sprintf("容器 %s 健康检查异常", target),
					Brief:          fmt.Sprintf("Docker 容器 %s (%s) 健康状态为 unhealthy", target, ctr.Image),
					PluginID:       "docker",
					TargetTab:      "docker",
					TargetObjectID: target,
					TargetLabel:    target,
				})
			case state == "restarting":
				eval.Active = append(eval.Active, AnomalyCandidate{
					Severity:       protocol.SeverityWarning,
					Title:          fmt.Sprintf("容器 %s 持续重启中", target),
					Brief:          fmt.Sprintf("Docker 容器 %s (%s) 处于 restarting 状态，累计重启 %d 次", target, ctr.Image, ctr.Restarts),
					PluginID:       "docker",
					TargetTab:      "docker",
					TargetObjectID: target,
					TargetLabel:    target,
				})
			case state == "running":
				eval.Resolved = append(eval.Resolved, AnomalyTarget{
					TargetTab:      "docker",
					TargetObjectID: target,
				})
			}
		}
	}
	if collectorStatusOK(report.Inventory.CollectorStatuses, "docker") {
		if eval.AuthoritativeObserved == nil {
			eval.AuthoritativeObserved = make(map[string][]string)
		}
		eval.AuthoritativeObserved["docker"] = observedDocker
	}

	// 4. Nginx sites -> plugin "nginx", tab "nginx", targetObjectId = site.Name
	observedNginx := make([]string, 0, len(report.Inventory.NginxSites))
	if report.Inventory.NginxSites != nil {
		for _, site := range report.Inventory.NginxSites {
			name := strings.TrimSpace(site.Name)
			if name == "" {
				continue
			}
			observedNginx = append(observedNginx, name)
			status := strings.ToLower(strings.TrimSpace(site.Status))
			httpErr := site.HTTPCheckCode != nil && *site.HTTPCheckCode >= 500
			certCritical := site.TLSDaysLeft != nil && *site.TLSDaysLeft <= 7
			certWarn := site.TLSDaysLeft != nil && *site.TLSDaysLeft <= 30

			switch {
			case status == "stopped":
				// Intentionally stopped sites are preserved as "stopped" and NEVER
				// raise false critical/warning anomalies.
				eval.Resolved = append(eval.Resolved, AnomalyTarget{
					TargetTab:      "nginx",
					TargetObjectID: name,
				})
			case status == "error" || httpErr:
				brief := fmt.Sprintf("Nginx 站点 %s 状态异常 (%s)", name, site.Status)
				if site.HTTPCheckCode != nil {
					brief = fmt.Sprintf("Nginx 站点 %s 返回 HTTP %d", name, *site.HTTPCheckCode)
				}
				eval.Active = append(eval.Active, AnomalyCandidate{
					Severity:       protocol.SeverityCritical,
					Title:          fmt.Sprintf("Nginx 站点 %s 异常", name),
					Brief:          brief,
					PluginID:       "nginx",
					TargetTab:      "nginx",
					TargetObjectID: name,
					TargetLabel:    name,
				})
			case certCritical:
				eval.Active = append(eval.Active, AnomalyCandidate{
					Severity:       protocol.SeverityCritical,
					Title:          fmt.Sprintf("Nginx 站点 %s 证书即将过期", name),
					Brief:          fmt.Sprintf("站点 %s TLS 证书剩余 %d 天", name, *site.TLSDaysLeft),
					PluginID:       "nginx",
					TargetTab:      "nginx",
					TargetObjectID: name,
					TargetLabel:    name,
				})
			case status == "warn" || status == "warning" || certWarn:
				brief := fmt.Sprintf("Nginx 站点 %s 存在告警状态", name)
				if certWarn {
					brief = fmt.Sprintf("站点 %s TLS 证书剩余 %d 天，需尽快续签", name, *site.TLSDaysLeft)
				}
				eval.Active = append(eval.Active, AnomalyCandidate{
					Severity:       protocol.SeverityWarning,
					Title:          fmt.Sprintf("Nginx 站点 %s 告警", name),
					Brief:          brief,
					PluginID:       "nginx",
					TargetTab:      "nginx",
					TargetObjectID: name,
					TargetLabel:    name,
				})
			case status == "ok":
				eval.Resolved = append(eval.Resolved, AnomalyTarget{
					TargetTab:      "nginx",
					TargetObjectID: name,
				})
			}
		}
	}
	if collectorStatusOK(report.Inventory.CollectorStatuses, "nginx") {
		if eval.AuthoritativeObserved == nil {
			eval.AuthoritativeObserved = make(map[string][]string)
		}
		eval.AuthoritativeObserved["nginx"] = observedNginx
	}

	return eval
}
