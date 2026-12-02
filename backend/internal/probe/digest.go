package probe

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"one-host-pilot/backend/internal/protocol"
)

// canonicalDigestPayload contains only deterministic state fields (rounded
// metrics + sorted disks + sorted inventory), deliberately excluding
// collected_at, seq, and payload_digest so identical/stalled samples hash to
// the exact same sha256:<hex> digest.
type canonicalDigestPayload struct {
	HostID    string                   `json:"host_id"`
	BootID    string                   `json:"boot_id"`
	Metrics   protocol.ProbeMetrics    `json:"metrics"`
	Disks     []protocol.ProbeDisk     `json:"disks"`
	Inventory *protocol.ProbeInventory `json:"inventory,omitempty"`
}

// ComputePayloadDigest computes a deterministic "sha256:<hex>" digest over
// rounded metrics and canonicalized inventory state (excluding collected_at and seq).
func ComputePayloadDigest(report *protocol.ProbeReport) string {
	if report == nil {
		sum := sha256.Sum256(nil)
		return "sha256:" + hex.EncodeToString(sum[:])
	}

	c := canonicalDigestPayload{
		HostID:  report.HostID,
		BootID:  report.BootID,
		Metrics: roundMetrics(report.Metrics),
		Disks:   canonicalDisks(report.Disks),
	}
	if report.Inventory != nil {
		c.Inventory = canonicalInventory(report.Inventory)
	}

	raw, err := json.Marshal(c)
	if err != nil {
		sum := sha256.Sum256([]byte(report.HostID))
		return "sha256:" + hex.EncodeToString(sum[:])
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func roundMetrics(m protocol.ProbeMetrics) protocol.ProbeMetrics {
	return protocol.ProbeMetrics{
		CPUPct:     roundPtr(m.CPUPct, 1),
		MemUsedGB:  roundPtr(m.MemUsedGB, 2),
		MemTotalGB: roundPtr(m.MemTotalGB, 2),
		Load1:      roundPtr(m.Load1, 2),
		DiskMaxPct: roundPtr(m.DiskMaxPct, 1),
		NetRxMbps:  roundPtr(m.NetRxMbps, 2),
		NetTxMbps:  roundPtr(m.NetTxMbps, 2),
		UptimeDays: roundPtr(m.UptimeDays, 2),
	}
}

func roundPtr(p *float64, decimals int) *float64 {
	if p == nil {
		return nil
	}
	if decimals == 1 {
		v := round1(*p)
		return &v
	}
	v := round2(*p)
	return &v
}

func canonicalDisks(disks []protocol.ProbeDisk) []protocol.ProbeDisk {
	if len(disks) == 0 {
		return nil
	}
	out := make([]protocol.ProbeDisk, len(disks))
	for i, d := range disks {
		out[i] = protocol.ProbeDisk{
			MountPoint: d.MountPoint,
			Device:     d.Device,
			FSType:     d.FSType,
			UsedGB:     roundPtr(d.UsedGB, 2),
			TotalGB:    roundPtr(d.TotalGB, 2),
			UsedPct:    roundPtr(d.UsedPct, 1),
			InodePct:   roundPtr(d.InodePct, 1),
			Note:       d.Note,
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].MountPoint != out[j].MountPoint {
			return out[i].MountPoint < out[j].MountPoint
		}
		return out[i].Device < out[j].Device
	})
	return out
}

func canonicalInventory(inv *protocol.ProbeInventory) *protocol.ProbeInventory {
	out := &protocol.ProbeInventory{}

	if len(inv.SystemdUnits) > 0 {
		out.SystemdUnits = make([]protocol.ProbeSystemdUnit, len(inv.SystemdUnits))
		for i, u := range inv.SystemdUnits {
			out.SystemdUnits[i] = u
			out.SystemdUnits[i].MemoryMB = roundPtr(u.MemoryMB, 1)
			out.SystemdUnits[i].RecentLogs = nil
		}
		sort.Slice(out.SystemdUnits, func(i, j int) bool {
			return out.SystemdUnits[i].Name < out.SystemdUnits[j].Name
		})
	}

	if len(inv.DockerContainers) > 0 {
		out.DockerContainers = make([]protocol.ProbeDockerContainer, len(inv.DockerContainers))
		for i, dc := range inv.DockerContainers {
			cp := dc
			cp.CPUPct = roundPtr(dc.CPUPct, 1)
			cp.MemMB = roundPtr(dc.MemMB, 1)
			cp.RecentLogs = nil
			if len(dc.Ports) > 0 {
				cp.Ports = append([]string(nil), dc.Ports...)
				sort.Strings(cp.Ports)
			}
			out.DockerContainers[i] = cp
		}
		sort.Slice(out.DockerContainers, func(i, j int) bool {
			if out.DockerContainers[i].Name != out.DockerContainers[j].Name {
				return out.DockerContainers[i].Name < out.DockerContainers[j].Name
			}
			return out.DockerContainers[i].ID < out.DockerContainers[j].ID
		})
	}

	if len(inv.ListeningPorts) > 0 {
		out.ListeningPorts = append([]protocol.ProbeListeningPort(nil), inv.ListeningPorts...)
		sort.Slice(out.ListeningPorts, func(i, j int) bool {
			if out.ListeningPorts[i].Port != out.ListeningPorts[j].Port {
				return out.ListeningPorts[i].Port < out.ListeningPorts[j].Port
			}
			if out.ListeningPorts[i].BindAddr != out.ListeningPorts[j].BindAddr {
				return out.ListeningPorts[i].BindAddr < out.ListeningPorts[j].BindAddr
			}
			return out.ListeningPorts[i].Proto < out.ListeningPorts[j].Proto
		})
	}

	if len(inv.FirewallRules) > 0 {
		out.FirewallRules = append([]protocol.ProbeFirewallRule(nil), inv.FirewallRules...)
		sort.Slice(out.FirewallRules, func(i, j int) bool {
			if out.FirewallRules[i].PortProto != out.FirewallRules[j].PortProto {
				return out.FirewallRules[i].PortProto < out.FirewallRules[j].PortProto
			}
			if out.FirewallRules[i].Source != out.FirewallRules[j].Source {
				return out.FirewallRules[i].Source < out.FirewallRules[j].Source
			}
			return out.FirewallRules[i].Action < out.FirewallRules[j].Action
		})
	}

	if len(inv.NginxSites) > 0 {
		out.NginxSites = make([]protocol.ProbeNginxSite, len(inv.NginxSites))
		for i, s := range inv.NginxSites {
			cp := s
			if len(s.ServerNames) > 0 {
				cp.ServerNames = append([]string(nil), s.ServerNames...)
				sort.Strings(cp.ServerNames)
			}
			if len(s.ListenPorts) > 0 {
				cp.ListenPorts = append([]int(nil), s.ListenPorts...)
				sort.Ints(cp.ListenPorts)
			}
			out.NginxSites[i] = cp
		}
		sort.Slice(out.NginxSites, func(i, j int) bool {
			return out.NginxSites[i].Name < out.NginxSites[j].Name
		})
	}

	if len(inv.SSHKeys) > 0 {
		out.SSHKeys = append([]protocol.ProbeSSHKey(nil), inv.SSHKeys...)
		sort.Slice(out.SSHKeys, func(i, j int) bool {
			if out.SSHKeys[i].Owner != out.SSHKeys[j].Owner {
				return out.SSHKeys[i].Owner < out.SSHKeys[j].Owner
			}
			return out.SSHKeys[i].Fingerprint < out.SSHKeys[j].Fingerprint
		})
	}

	if inv.SSHPolicy != nil {
		cp := *inv.SSHPolicy
		out.SSHPolicy = &cp
	}

	if len(inv.CollectorStatuses) > 0 {
		out.CollectorStatuses = make(map[string]protocol.CollectorState, len(inv.CollectorStatuses))
		for k, v := range inv.CollectorStatuses {
			out.CollectorStatuses[k] = v
		}
	}

	// NOTE: inv.Processes is intentionally excluded from the canonical digest
	// because per-process CPU% and elapsed_sec change on every tick and would
	// mask stalled-sample detection.

	return out
}
