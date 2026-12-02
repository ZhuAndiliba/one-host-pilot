package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	maxDockerContainers            = 100
	defaultDockerROSocket          = "/run/ohp/docker-ro.sock"
	fallbackDockerSocket           = "/var/run/docker.sock"
	maxDockerResponseSize          = 8 * 1024 * 1024
	maxDockerStatsResponseSize     = 512 * 1024
	dockerStatsConcurrency         = 18
	dockerStatsPerContainerTimeout = 3 * time.Second
	dockerStatsOverallBudget       = 8 * time.Second
)

// dockerEngineContainer matches the subset of fields returned by
// Docker Engine API GET /containers/json?all=1.
type dockerEngineContainer struct {
	ID      string             `json:"Id"`
	Names   []string           `json:"Names"`
	Image   string             `json:"Image"`
	State   string             `json:"State"`
	Status  string             `json:"Status"`
	Created int64              `json:"Created"`
	Ports   []dockerEnginePort `json:"Ports"`
	Labels  map[string]string  `json:"Labels"`
}

type dockerEnginePort struct {
	IP          string `json:"IP"`
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort"`
	Type        string `json:"Type"`
}

type dockerContainerInspect struct {
	RestartCount int `json:"RestartCount"`
	State        struct {
		StartedAt string `json:"StartedAt"`
	} `json:"State"`
}

// DockerContainerStats models the subset of Docker Engine API
// GET /containers/{id}/stats?stream=false needed for CPU% and memory MB.
type DockerContainerStats struct {
	CPUStats    DockerCPUStats    `json:"cpu_stats"`
	PreCPUStats DockerCPUStats    `json:"precpu_stats"`
	MemoryStats DockerMemoryStats `json:"memory_stats"`
}

type DockerCPUStats struct {
	CPUUsage       DockerCPUUsage `json:"cpu_usage"`
	SystemCPUUsage uint64         `json:"system_cpu_usage"`
	OnlineCPUs     uint32         `json:"online_cpus"`
}

type DockerCPUUsage struct {
	TotalUsage  uint64   `json:"total_usage"`
	PercpuUsage []uint64 `json:"percpu_usage"`
}

type DockerMemoryStats struct {
	Usage uint64            `json:"usage"`
	Stats map[string]uint64 `json:"stats"`
}

// CollectDockerContainers queries the Docker Engine API directly over a local
// Unix socket (defaulting to /run/ohp/docker-ro.sock, falling back to
// /var/run/docker.sock) using Go stdlib net/http — zero docker CLI dependency.
func CollectDockerContainers(ctx context.Context, configuredSock string) ([]protocol.ProbeDockerContainer, protocol.CollectorState) {
	sockPath, state := resolveDockerSocket(configuredSock)
	if state.Status != protocol.CollectorStatusOK {
		return nil, state
	}

	client := newUnixHTTPClient(sockPath, 10*time.Second)
	listCtx, listCancel := context.WithTimeout(ctx, inventoryCmdTimeout)
	defer listCancel()

	req, err := http.NewRequestWithContext(listCtx, http.MethodGet, "http://docker/containers/json?all=1", nil)
	if err != nil {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusError,
			Reason: fmt.Sprintf("build docker request: %v", err),
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyDockerError(sockPath, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusRestricted,
			Reason: fmt.Sprintf("docker socket %s returned HTTP %d", sockPath, resp.StatusCode),
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusError,
			Reason: fmt.Sprintf("docker API returned HTTP %d", resp.StatusCode),
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDockerResponseSize))
	if err != nil {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusError,
			Reason: fmt.Sprintf("read docker response: %v", err),
		}
	}

	containers, err := ParseDockerEngineContainers(body, maxDockerContainers)
	if err != nil {
		return nil, protocol.CollectorState{
			Status: protocol.CollectorStatusError,
			Reason: fmt.Sprintf("decode docker containers: %v", err),
		}
	}

	// Best-effort lightweight inspect for accurate RestartCount & StartedAt.
	enrichDockerInspect(listCtx, client, containers)

	// Concurrently collect real CPU% and memory MB for running containers within
	// a bounded worker pool and overall budget. Non-running containers keep nil.
	enrichDockerStats(ctx, client, containers, dockerStatsConcurrency, dockerStatsPerContainerTimeout, dockerStatsOverallBudget)

	return containers, protocol.CollectorState{Status: protocol.CollectorStatusOK}
}

func resolveDockerSocket(configured string) (string, protocol.CollectorState) {
	var candidates []string
	if p := strings.TrimSpace(configured); p != "" {
		candidates = []string{p}
	} else {
		candidates = []string{defaultDockerROSocket, fallbackDockerSocket}
	}

	var lastPermErr error
	for _, path := range candidates {
		st, err := os.Stat(path)
		if err != nil {
			if isPermissionErr(err) {
				lastPermErr = err
			}
			continue
		}
		if st.Mode()&os.ModeSocket == 0 {
			continue
		}
		return path, protocol.CollectorState{Status: protocol.CollectorStatusOK}
	}

	if lastPermErr != nil {
		return "", protocol.CollectorState{
			Status: protocol.CollectorStatusRestricted,
			Reason: fmt.Sprintf("permission denied accessing docker socket (%v)", lastPermErr),
		}
	}
	return "", protocol.CollectorState{
		Status: protocol.CollectorStatusUnavailable,
		Reason: fmt.Sprintf("docker socket not found (%s)", strings.Join(candidates, ", ")),
	}
}

func newUnixHTTPClient(sockPath string, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", sockPath)
			},
			MaxIdleConns:        48,
			MaxIdleConnsPerHost: 24,
			IdleConnTimeout:     30 * time.Second,
		},
	}
}

func classifyDockerError(sockPath string, err error) protocol.CollectorState {
	if isPermissionErr(err) {
		return protocol.CollectorState{
			Status: protocol.CollectorStatusRestricted,
			Reason: fmt.Sprintf("permission denied on docker socket %s", sockPath),
		}
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
		return protocol.CollectorState{
			Status: protocol.CollectorStatusUnavailable,
			Reason: fmt.Sprintf("docker socket %s unavailable", sockPath),
		}
	}
	return protocol.CollectorState{
		Status: protocol.CollectorStatusError,
		Reason: fmt.Sprintf("query docker socket %s: %v", sockPath, err),
	}
}

func isPermissionErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "permission denied")
}

// ParseDockerEngineContainers decodes Docker Engine API `/containers/json` output.
func ParseDockerEngineContainers(raw []byte, maxContainers int) ([]protocol.ProbeDockerContainer, error) {
	var apiContainers []dockerEngineContainer
	if err := json.Unmarshal(raw, &apiContainers); err != nil {
		return nil, err
	}

	containers := make([]protocol.ProbeDockerContainer, 0, len(apiContainers))
	for _, c := range apiContainers {
		shortID := c.ID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		name := shortID
		if len(c.Names) > 0 && strings.TrimSpace(c.Names[0]) != "" {
			name = strings.TrimPrefix(strings.TrimSpace(c.Names[0]), "/")
		}

		ports := formatDockerPorts(c.Ports)
		startedAt := ""
		if c.Created > 0 {
			startedAt = time.Unix(c.Created, 0).UTC().Format(time.RFC3339)
		}

		containers = append(containers, protocol.ProbeDockerContainer{
			ID:             shortID,
			Name:           name,
			Image:          c.Image,
			ComposeProject: strings.TrimSpace(c.Labels["com.docker.compose.project"]),
			ComposeService: strings.TrimSpace(c.Labels["com.docker.compose.service"]),
			ComposeWorkdir: strings.TrimSpace(c.Labels["com.docker.compose.project.working_dir"]),
			State:          normalizeDockerState(c.State),
			Health:         parseDockerHealth(c.Status),
			Ports:          ports,
			CPUPct:         nil, // Populated for running containers via /stats?stream=false; nil otherwise
			MemMB:          nil,
			Restarts:       0,
			StartedAt:      startedAt,
		})
	}

	sortDockerContainers(containers)
	if maxContainers > 0 && len(containers) > maxContainers {
		containers = containers[:maxContainers]
	}
	return containers, nil
}

// CalculateDockerStats computes (cpu_pct, mem_mb) from a Docker Engine API
// `/containers/{id}/stats?stream=false` snapshot.
//   - cpu_pct uses the standard Docker formula:
//     (cpuDelta / systemDelta) * onlineCPUs * 100, rounded to 1 decimal (nil if invalid).
//   - mem_mb uses (usage - cache) / 1024 / 1024 where cache is stats.cache (cgroup v1)
//     or stats.inactive_file (cgroup v2), clamped >= 0, rounded to 1 decimal (nil if usage == 0).
func CalculateDockerStats(st DockerContainerStats) (cpuPct *float64, memMB *float64) {
	// 1. CPU percentage
	if st.CPUStats.SystemCPUUsage > st.PreCPUStats.SystemCPUUsage &&
		st.CPUStats.CPUUsage.TotalUsage >= st.PreCPUStats.CPUUsage.TotalUsage {
		cpuDelta := float64(st.CPUStats.CPUUsage.TotalUsage - st.PreCPUStats.CPUUsage.TotalUsage)
		sysDelta := float64(st.CPUStats.SystemCPUUsage - st.PreCPUStats.SystemCPUUsage)
		if sysDelta > 0 {
			onlineCPUs := int(st.CPUStats.OnlineCPUs)
			if onlineCPUs <= 0 {
				onlineCPUs = len(st.CPUStats.CPUUsage.PercpuUsage)
			}
			if onlineCPUs <= 0 {
				onlineCPUs = runtime.NumCPU()
			}
			if onlineCPUs <= 0 {
				onlineCPUs = 1
			}
			pct := (cpuDelta / sysDelta) * float64(onlineCPUs) * 100.0
			if pct < 0 {
				pct = 0
			}
			cpuPct = protocol.Float64Ptr(round1(pct))
		}
	}

	// 2. Memory MB (excluding page cache: cgroup v1 stats.cache, cgroup v2 stats.inactive_file)
	if st.MemoryStats.Usage > 0 {
		var cache uint64
		if st.MemoryStats.Stats != nil {
			if v, ok := st.MemoryStats.Stats["cache"]; ok {
				cache = v
			} else if v, ok := st.MemoryStats.Stats["inactive_file"]; ok {
				cache = v
			}
		}
		var used uint64
		if st.MemoryStats.Usage > cache {
			used = st.MemoryStats.Usage - cache
		}
		mb := float64(used) / (1024.0 * 1024.0)
		memMB = protocol.Float64Ptr(round1(mb))
	}

	return cpuPct, memMB
}

func enrichDockerStats(
	ctx context.Context,
	client *http.Client,
	containers []protocol.ProbeDockerContainer,
	concurrency int,
	perContainerTimeout time.Duration,
	overallBudget time.Duration,
) {
	var runningIdxs []int
	for i := range containers {
		if containers[i].State == "running" && containers[i].ID != "" {
			runningIdxs = append(runningIdxs, i)
		}
	}
	if len(runningIdxs) == 0 {
		return
	}

	if concurrency <= 0 {
		concurrency = dockerStatsConcurrency
	}
	if concurrency > len(runningIdxs) {
		concurrency = len(runningIdxs)
	}

	budgetCtx, budgetCancel := context.WithTimeout(ctx, overallBudget)
	defer budgetCancel()

	jobs := make(chan int, len(runningIdxs))
	for _, idx := range runningIdxs {
		jobs <- idx
	}
	close(jobs)

	var wg sync.WaitGroup
	wg.Add(concurrency)
	for w := 0; w < concurrency; w++ {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if budgetCtx.Err() != nil {
					return
				}
				id := containers[idx].ID
				reqCtx, reqCancel := context.WithTimeout(budgetCtx, perContainerTimeout)
				req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://docker/containers/"+id+"/stats?stream=false", nil)
				if err != nil {
					reqCancel()
					continue
				}
				resp, err := client.Do(req)
				if err != nil {
					reqCancel()
					continue
				}
				if resp.StatusCode == http.StatusOK {
					var st DockerContainerStats
					if err := json.NewDecoder(io.LimitReader(resp.Body, maxDockerStatsResponseSize)).Decode(&st); err == nil {
						cpuPct, memMB := CalculateDockerStats(st)
						containers[idx].CPUPct = cpuPct
						containers[idx].MemMB = memMB
					}
				}
				_ = resp.Body.Close()
				reqCancel()
			}
		}()
	}
	wg.Wait()
}

func formatDockerPorts(rawPorts []dockerEnginePort) []string {
	if len(rawPorts) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(rawPorts))
	out := make([]string, 0, len(rawPorts))
	for _, p := range rawPorts {
		proto := p.Type
		if proto == "" {
			proto = "tcp"
		}
		var formatted string
		if p.PublicPort > 0 {
			ip := p.IP
			if ip == "" {
				ip = "0.0.0.0"
			}
			formatted = fmt.Sprintf("%s:%d->%d/%s", ip, p.PublicPort, p.PrivatePort, proto)
		} else if p.PrivatePort > 0 {
			formatted = fmt.Sprintf("%d/%s", p.PrivatePort, proto)
		} else {
			continue
		}
		if _, ok := seen[formatted]; ok {
			continue
		}
		seen[formatted] = struct{}{}
		out = append(out, formatted)
	}
	sort.Strings(out)
	return out
}

func enrichDockerInspect(ctx context.Context, client *http.Client, containers []protocol.ProbeDockerContainer) {
	for i := range containers {
		if ctx.Err() != nil {
			return
		}
		id := containers[i].ID
		if id == "" {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/"+id+"/json", nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		if resp.StatusCode == http.StatusOK {
			var info dockerContainerInspect
			if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&info); err == nil {
				containers[i].Restarts = info.RestartCount
				if s := strings.TrimSpace(info.State.StartedAt); s != "" && !strings.HasPrefix(s, "0001-01-01") {
					containers[i].StartedAt = s
				}
			}
		}
		_ = resp.Body.Close()
	}
}

// ParseDockerPS parses tab-separated `docker ps -a --format` output (retained
// for compatibility and unit tests).
func ParseDockerPS(raw string, maxContainers int) []protocol.ProbeDockerContainer {
	var containers []protocol.ProbeDockerContainer
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 5 {
			continue
		}
		get := func(idx int) string {
			if idx < len(parts) {
				return strings.TrimSpace(parts[idx])
			}
			return ""
		}

		id := get(0)
		name := strings.TrimPrefix(get(1), "/")
		image := get(2)
		state := normalizeDockerState(get(3))
		statusText := get(4)
		portsRaw := get(5)
		composeProject := get(6)
		createdAt := get(7)

		ports := []string{}
		if portsRaw != "" {
			for _, p := range strings.Split(portsRaw, ",") {
				if trimmed := strings.TrimSpace(p); trimmed != "" {
					ports = append(ports, trimmed)
				}
			}
		}

		containers = append(containers, protocol.ProbeDockerContainer{
			ID:             id,
			Name:           name,
			Image:          image,
			ComposeProject: composeProject,
			State:          state,
			Health:         parseDockerHealth(statusText),
			Ports:          ports,
			CPUPct:         nil,
			MemMB:          nil,
			Restarts:       0,
			StartedAt:      createdAt,
		})
	}

	sortDockerContainers(containers)
	if maxContainers > 0 && len(containers) > maxContainers {
		containers = containers[:maxContainers]
	}
	return containers
}

func sortDockerContainers(containers []protocol.ProbeDockerContainer) {
	sort.Slice(containers, func(i, j int) bool {
		pi := dockerPriority(containers[i])
		pj := dockerPriority(containers[j])
		if pi != pj {
			return pi < pj
		}
		if containers[i].Name != containers[j].Name {
			return containers[i].Name < containers[j].Name
		}
		return containers[i].ID < containers[j].ID
	})
}

func dockerPriority(c protocol.ProbeDockerContainer) int {
	if c.Health == "unhealthy" || c.State == "restarting" || c.State == "dead" {
		return 0
	}
	if c.State == "exited" || c.State == "paused" {
		return 1
	}
	return 2
}

func normalizeDockerState(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "running":
		return "running"
	case "exited", "created", "removing":
		return "exited"
	case "restarting":
		return "restarting"
	case "paused":
		return "paused"
	case "dead":
		return "dead"
	default:
		if s == "" {
			return "exited"
		}
		return strings.ToLower(s)
	}
}

func parseDockerHealth(status string) string {
	lower := strings.ToLower(status)
	switch {
	case strings.Contains(lower, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(lower, "(healthy)"):
		return "healthy"
	case strings.Contains(lower, "starting"):
		return "starting"
	default:
		return "none"
	}
}
