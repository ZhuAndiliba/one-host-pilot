package ohpd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	portProcCacheTTL        = 15 * time.Second
	portProcErrorBackoffTTL = 60 * time.Second
	portProcEnrichTimeout   = 3 * time.Second
)

type portProcCacheEntry struct {
	ports     []protocol.ProbeListeningPort
	expiresAt time.Time
}

type portProcessCache struct {
	mu       sync.RWMutex
	entries  map[string]portProcCacheEntry
	inFlight map[string]bool
}

func newPortProcessCache() *portProcessCache {
	return &portProcessCache{
		entries:  make(map[string]portProcCacheEntry),
		inFlight: make(map[string]bool),
	}
}

func (c *portProcessCache) get(hostID string, now time.Time) ([]protocol.ProbeListeningPort, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	ent, ok := c.entries[hostID]
	if !ok || now.After(ent.expiresAt) {
		return nil, false
	}
	return ent.ports, true
}

func (c *portProcessCache) tryStartRefresh(hostID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inFlight[hostID] {
		return false
	}
	c.inFlight[hostID] = true
	return true
}

func (c *portProcessCache) finishRefresh(hostID string) {
	c.mu.Lock()
	delete(c.inFlight, hostID)
	c.mu.Unlock()
}

func (c *portProcessCache) set(hostID string, ports []protocol.ProbeListeningPort, now time.Time) {
	cp := make([]protocol.ProbeListeningPort, len(ports))
	copy(cp, ports)
	c.mu.Lock()
	c.entries[hostID] = portProcCacheEntry{
		ports:     cp,
		expiresAt: now.Add(portProcCacheTTL),
	}
	c.mu.Unlock()
}

func (c *portProcessCache) setErrorBackoff(hostID string, now time.Time) {
	c.mu.Lock()
	c.entries[hostID] = portProcCacheEntry{
		ports:     nil,
		expiresAt: now.Add(portProcErrorBackoffTTL),
	}
	c.mu.Unlock()
}

func (c *portProcessCache) invalidate(hostID string) {
	c.mu.Lock()
	delete(c.entries, hostID)
	c.mu.Unlock()
}

// enrichListeningPortsProcessInfo enriches listening ports with:
//  1. Live `ss -tulnp` process names & PIDs (via cached Executor lookup) when the
//     unprivileged probe omitted process descriptors, and
//  2. Zero-IO cross-matching against Docker published ports (ContainerName) and
//     systemd MainPIDs (SystemdUnit).
//
// Never fails or blocks GET /api/v1/hosts/{id}/detail if SSH is unconfigured.
func (s *Server) enrichListeningPortsProcessInfo(ctx context.Context, hostID string, bundle *protocol.HostDetailBundle) {
	if bundle == nil || len(bundle.ListeningPorts) == 0 {
		return
	}

	needsProcLookup := false
	for _, p := range bundle.ListeningPorts {
		if strings.TrimSpace(p.ProcessName) == "" || p.PID == nil {
			needsProcLookup = true
			break
		}
	}

	if needsProcLookup && s.executor != nil && s.portProcCache != nil && (bundle.Host == nil || bundle.Host.ProbeStatus != protocol.ProbeStatusDisconnected) {
		now := s.now().UTC()
		livePorts, ok := s.portProcCache.get(hostID, now)
		if !ok {
			if s.portProcCache.tryStartRefresh(hostID) {
				defer s.portProcCache.finishRefresh(hostID)
				if cached, hit := s.portProcCache.get(hostID, s.now().UTC()); hit {
					livePorts = cached
				} else {
					fetchCtx, cancel := context.WithTimeout(ctx, portProcEnrichTimeout)
					fetched, fetchErr := s.executor.ListListeningPortProcesses(fetchCtx, hostID)
					cancel()
					if fetchErr != nil {
						s.portProcCache.setErrorBackoff(hostID, s.now().UTC())
					} else {
						s.portProcCache.set(hostID, fetched, s.now().UTC())
						livePorts = fetched
					}
				}
			}
		}
		if len(livePorts) > 0 {
			mergeLivePortProcessInfo(bundle.ListeningPorts, livePorts)
		}
	}

	enrichPortsWithBundleLinks(bundle.ListeningPorts, bundle.DockerContainers, bundle.SystemdUnits)
}

func mergeLivePortProcessInfo(dst []protocol.ListeningPort, live []protocol.ProbeListeningPort) {
	type procRef struct {
		name string
		pid  *int
	}
	exact := make(map[string]procRef, len(live))
	byProtoPort := make(map[string]procRef, len(live))

	for _, lp := range live {
		if strings.TrimSpace(lp.ProcessName) == "" && lp.PID == nil {
			continue
		}
		ref := procRef{name: lp.ProcessName, pid: lp.PID}
		ek := lp.Proto + "|" + lp.BindAddr + "|" + strconv.Itoa(lp.Port)
		if _, ok := exact[ek]; !ok {
			exact[ek] = ref
		}
		baseProto := "tcp"
		if strings.HasPrefix(lp.Proto, "udp") {
			baseProto = "udp"
		}
		pk := baseProto + "|" + strconv.Itoa(lp.Port)
		if _, ok := byProtoPort[pk]; !ok {
			byProtoPort[pk] = ref
		}
	}

	for i := range dst {
		if strings.TrimSpace(dst[i].ProcessName) != "" && dst[i].PID != nil {
			continue
		}
		ek := dst[i].Proto + "|" + dst[i].BindAddr + "|" + strconv.Itoa(dst[i].Port)
		ref, ok := exact[ek]
		if !ok {
			baseProto := "tcp"
			if strings.HasPrefix(dst[i].Proto, "udp") {
				baseProto = "udp"
			}
			ref, ok = byProtoPort[baseProto+"|"+strconv.Itoa(dst[i].Port)]
		}
		if !ok {
			continue
		}
		if strings.TrimSpace(dst[i].ProcessName) == "" && ref.name != "" {
			dst[i].ProcessName = ref.name
		}
		if dst[i].PID == nil && ref.pid != nil {
			v := *ref.pid
			dst[i].PID = &v
		}
	}
}

func enrichPortsWithBundleLinks(
	ports []protocol.ListeningPort,
	containers []protocol.DockerContainer,
	units []protocol.SystemdUnit,
) {
	if len(ports) == 0 {
		return
	}

	dockerByProtoPort := make(map[string]string)
	dockerByPort := make(map[int]string)
	for _, c := range containers {
		if c.State != "running" || c.Name == "" {
			continue
		}
		for _, pStr := range c.Ports {
			pubPort, proto, ok := parsePublishedPortMapping(pStr)
			if !ok {
				continue
			}
			key := proto + ":" + strconv.Itoa(pubPort)
			if _, exists := dockerByProtoPort[key]; !exists {
				dockerByProtoPort[key] = c.Name
			}
			if _, exists := dockerByPort[pubPort]; !exists {
				dockerByPort[pubPort] = c.Name
			}
		}
	}

	unitByPID := make(map[int]string)
	for _, u := range units {
		if u.PID != nil && *u.PID > 0 && u.Name != "" {
			unitByPID[*u.PID] = u.Name
		}
	}

	for i := range ports {
		baseProto := "tcp"
		if strings.HasPrefix(ports[i].Proto, "udp") {
			baseProto = "udp"
		}
		if ports[i].ContainerName == "" {
			if cname, ok := dockerByProtoPort[baseProto+":"+strconv.Itoa(ports[i].Port)]; ok {
				ports[i].ContainerName = cname
			} else if cname, ok := dockerByPort[ports[i].Port]; ok {
				ports[i].ContainerName = cname
			}
		}
		if strings.TrimSpace(ports[i].ProcessName) == "" && ports[i].ContainerName != "" {
			ports[i].ProcessName = "docker-proxy"
		}
		if ports[i].SystemdUnit == "" && ports[i].PID != nil {
			if uname, ok := unitByPID[*ports[i].PID]; ok {
				ports[i].SystemdUnit = uname
			}
		}
	}
}

func enrichProcessesWithBundleLinks(procs []protocol.HostProcess, bundle *protocol.HostDetailBundle) {
	if bundle == nil || len(procs) == 0 {
		return
	}
	unitByPID := make(map[int]string, len(bundle.SystemdUnits))
	for _, u := range bundle.SystemdUnits {
		if u.PID != nil && *u.PID > 0 && u.Name != "" {
			unitByPID[*u.PID] = u.Name
		}
	}

	dockerByPort := make(map[int]string)
	for _, c := range bundle.DockerContainers {
		if c.State != "running" || c.Name == "" {
			continue
		}
		for _, pStr := range c.Ports {
			if pubPort, _, ok := parsePublishedPortMapping(pStr); ok {
				if _, exists := dockerByPort[pubPort]; !exists {
					dockerByPort[pubPort] = c.Name
				}
			}
		}
	}

	portsByPIDFromBundle := make(map[int][]string)
	for _, p := range bundle.ListeningPorts {
		if p.PID != nil && *p.PID > 0 {
			label := fmt.Sprintf("%s:%d", p.Proto, p.Port)
			portsByPIDFromBundle[*p.PID] = append(portsByPIDFromBundle[*p.PID], label)
		}
	}

	for i := range procs {
		if procs[i].SystemdUnit == "" {
			if uname, ok := unitByPID[procs[i].PID]; ok {
				procs[i].SystemdUnit = uname
			}
		}
		if len(procs[i].ListeningPorts) == 0 {
			if lp := portsByPIDFromBundle[procs[i].PID]; len(lp) > 0 {
				procs[i].ListeningPorts = lp
			}
		}
		if procs[i].ContainerName == "" && len(procs[i].ListeningPorts) > 0 {
			for _, lp := range procs[i].ListeningPorts {
				if idx := strings.LastIndexByte(lp, ':'); idx >= 0 {
					if portNum, err := strconv.Atoi(lp[idx+1:]); err == nil {
						if cname, ok := dockerByPort[portNum]; ok {
							procs[i].ContainerName = cname
							break
						}
					}
				}
			}
		}
	}
}

func parsePublishedPortMapping(raw string) (port int, proto string, ok bool) {
	arrow := strings.Index(raw, "->")
	if arrow <= 0 {
		return 0, "", false
	}
	left := strings.TrimSpace(raw[:arrow])
	right := strings.TrimSpace(raw[arrow+2:])
	proto = "tcp"
	if slash := strings.IndexByte(right, '/'); slash >= 0 {
		p := strings.ToLower(strings.TrimSpace(right[slash+1:]))
		if p == "udp" || p == "tcp" {
			proto = p
		}
	}
	lastColon := strings.LastIndexByte(left, ':')
	if lastColon < 0 {
		return 0, "", false
	}
	p, err := strconv.Atoi(strings.TrimSpace(left[lastColon+1:]))
	if err != nil || p <= 0 || p > 65535 {
		return 0, "", false
	}
	return p, proto, true
}

// ============================================================================
// HTTP Handlers: Processes & Live Network/Firewall
// ============================================================================

func (s *Server) handleListHostProcesses(w http.ResponseWriter, r *http.Request) {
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

	bundle, _ := s.store.GetHostDetail(r.Context(), hostID, now, 1)

	// Try live execution via LocalExecutor or SSHExecutor when host is reachable.
	if host.ProbeStatus != protocol.ProbeStatusDisconnected && s.executor != nil {
		resp, execErr := s.executor.ListHostProcesses(r.Context(), hostID)
		if execErr == nil {
			enrichProcessesWithBundleLinks(resp.Processes, bundle)
			writeJSON(w, http.StatusOK, resp)
			return
		}

		// Graceful fallback to probe process snapshot if SSH is not yet configured or unreachable.
		fallback := buildFallbackProcessResponse(hostID, bundle, now, fmt.Sprintf("实时 SSH 拉取失败，当前展示探针最近快照（%v）", execErr))
		writeJSON(w, http.StatusOK, fallback)
		return
	}

	fallback := buildFallbackProcessResponse(hostID, bundle, now, "目标主机当前探针断联，仅展示断联前冻结的只读快照。")
	writeJSON(w, http.StatusOK, fallback)
}

func buildFallbackProcessResponse(hostID string, bundle *protocol.HostDetailBundle, now time.Time, notice string) protocol.HostProcessListResponse {
	resp := protocol.HostProcessListResponse{
		HostID:    hostID,
		Source:    "probe",
		Processes: []protocol.HostProcess{},
		FetchedAt: now.Format(time.RFC3339),
		Notice:    notice,
	}
	if bundle == nil || len(bundle.Processes) == 0 {
		return resp
	}

	procs := make([]protocol.HostProcess, len(bundle.Processes))
	copy(procs, bundle.Processes)
	enrichProcessesWithBundleLinks(procs, bundle)
	resp.Processes = procs
	resp.TotalCount = len(procs)
	for _, hp := range procs {
		if len(hp.State) > 0 {
			switch hp.State[0] {
			case 'R':
				resp.RunningCount++
			case 'S', 'D', 'I':
				resp.SleepingCount++
			case 'Z':
				resp.ZombieCount++
			case 'T', 't':
				resp.StoppedCount++
			}
		}
	}
	return resp
}

func (s *Server) handleInspectHostProcess(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	rawPID := strings.TrimSpace(r.PathValue("pid"))

	pid, err := ValidateProcessPID(rawPID, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	now := s.now().UTC()
	if _, err := s.store.GetHost(r.Context(), hostID, now); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host failed: %v", err))
		return
	}

	detail, err := s.executor.InspectHostProcess(r.Context(), hostID, pid)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidTarget):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, ErrProcessNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("inspect process %d failed: %v", pid, err))
		}
		return
	}

	if bundle, bErr := s.store.GetHostDetail(r.Context(), hostID, now, 1); bErr == nil && bundle != nil {
		tmp := []protocol.HostProcess{detail.Process}
		enrichProcessesWithBundleLinks(tmp, bundle)
		detail.Process = tmp[0]
	}
	if detail.EnvKeys == nil {
		detail.EnvKeys = []string{}
	}
	if detail.Children == nil {
		detail.Children = []protocol.HostProcessChild{}
	}
	if detail.Process.ListeningPorts == nil {
		detail.Process.ListeningPorts = []string{}
	}

	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleGetLiveNetwork(w http.ResponseWriter, r *http.Request) {
	if !s.requireNetworkPluginEnabled(w, r) {
		return
	}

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

	bundle, _ := s.store.GetHostDetail(r.Context(), hostID, now, 1)

	if host.ProbeStatus != protocol.ProbeStatusDisconnected && s.executor != nil {
		live, liveErr := s.executor.ReadLiveNetworkState(r.Context(), hostID)
		if liveErr == nil {
			if bundle != nil {
				enrichPortsWithBundleLinks(live.ListeningPorts, bundle.DockerContainers, bundle.SystemdUnits)
				// Enrich empty firewall comments from Baota if bound.
				tmpBundle := &protocol.HostDetailBundle{
					HostID:        hostID,
					FirewallRules: live.FirewallRules,
				}
				s.enrichFirewallRemarksFromBt(r.Context(), hostID, tmpBundle)
				live.FirewallRules = tmpBundle.FirewallRules
			}
			// Keep portProcCache warm with freshly queried port process bindings.
			if s.portProcCache != nil && len(live.ListeningPorts) > 0 {
				probePorts := make([]protocol.ProbeListeningPort, len(live.ListeningPorts))
				for i, lp := range live.ListeningPorts {
					probePorts[i] = protocol.ProbeListeningPort{
						Proto:          lp.Proto,
						BindAddr:       lp.BindAddr,
						Port:           lp.Port,
						ProcessName:    lp.ProcessName,
						PID:            lp.PID,
						Exposure:       lp.Exposure,
						FirewallAction: lp.FirewallAction,
					}
				}
				s.portProcCache.set(hostID, probePorts, now)
			}
			writeJSON(w, http.StatusOK, live)
			return
		}
	}

	// Fallback to stored probe snapshot when SSH is unconfigured or host is disconnected.
	fallback := protocol.NetworkLiveResponse{
		HostID:         hostID,
		ListeningPorts: []protocol.ListeningPort{},
		FirewallRules:  []protocol.FirewallRule{},
		FirewallActive: false,
		Source:         "probe",
		FetchedAt:      now.Format(time.RFC3339),
	}
	if bundle != nil {
		s.enrichFirewallRemarksFromBt(r.Context(), hostID, bundle)
		enrichPortsWithBundleLinks(bundle.ListeningPorts, bundle.DockerContainers, bundle.SystemdUnits)
		fallback.ListeningPorts = bundle.ListeningPorts
		fallback.FirewallRules = bundle.FirewallRules
		if fwState, ok := bundle.CollectorStatuses["firewall"]; ok {
			fallback.FirewallActive = fwState.Status == protocol.CollectorStatusOK && !strings.Contains(strings.ToLower(fwState.Reason), "inactive")
		} else {
			for _, r := range bundle.FirewallRules {
				if r.Enabled {
					fallback.FirewallActive = true
					break
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, fallback)
}
