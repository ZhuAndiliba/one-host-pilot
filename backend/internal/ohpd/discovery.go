package ohpd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

const (
	singlePointDisclaimerText = "主控单点观测"
	pendingRegistrarText      = ""
	dnsLookupTimeout          = 2 * time.Second
)

var (
	replicaPoolRe      = regexp.MustCompile(`^(.+?)[-_](\d+)$`)
	hostPortBindingRe  = regexp.MustCompile(`(?:^|,)[^:,\s]*:(\d{1,5})->`)
	simplePortMapRe    = regexp.MustCompile(`^(\d{1,5})->`)
	nginxProxyPortRe   = regexp.MustCompile(`(?i)proxy_pass\s+https?://(?:127\.0\.0\.1|localhost|0\.0\.0\.0|\[::1\]):(\d{1,5})`)
	nginxUpstreamRe    = regexp.MustCompile(`(?i)proxy_pass\s+https?://([a-zA-Z0-9._-]+)`)
	fqdnLabelRe        = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	nonSlugRe          = regexp.MustCompile(`[^a-z0-9-]+`)
	twoPartPublicTLDs  = map[string]bool{
		"com.cn": true, "net.cn": true, "org.cn": true, "gov.cn": true, "edu.cn": true,
		"co.uk": true, "org.uk": true, "co.jp": true, "com.hk": true, "com.tw": true, "com.au": true,
	}
)

// DNSLookupFunc abstracts single-point DNS host resolution for testability.
type DNSLookupFunc func(ctx context.Context, host string) ([]string, error)

func defaultDNSLookup(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupHost(ctx, host)
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return "item"
	}
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "-")
	}
	return s
}

func normalizeToken(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func mapContainerStateToInstanceStatus(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "running":
		return "running"
	case "restarting":
		return "restarting"
	case "exited", "paused":
		return "exited"
	case "dead":
		return "failed"
	default:
		return "unknown"
	}
}

func mapSystemdStateToInstanceStatus(activeState string) string {
	switch strings.ToLower(strings.TrimSpace(activeState)) {
	case "active", "reloading":
		return "running"
	case "failed":
		return "failed"
	case "inactive", "deactivating":
		return "exited"
	case "activating":
		return "restarting"
	default:
		return "unknown"
	}
}

// ComputeServiceRollupStatus derives healthy / degraded / down / unknown from instances.
func ComputeServiceRollupStatus(instances []protocol.DeploymentInstance) string {
	if len(instances) == 0 {
		return "unknown"
	}
	var running, failed, unknown int
	var partialPool bool
	for _, inst := range instances {
		// Check replica pool partial degradation when poolRunning/poolSize are recorded.
		if inst.ProviderMeta != nil {
			if rawSize, okS := inst.ProviderMeta["poolSize"]; okS {
				if rawRun, okR := inst.ProviderMeta["poolRunning"]; okR {
					size, errS := strconv.Atoi(strings.TrimSpace(rawSize))
					run, errR := strconv.Atoi(strings.TrimSpace(rawRun))
					if errS == nil && errR == nil && size > 0 {
						if run == 0 {
							failed++
							continue
						}
						if run < size {
							partialPool = true
							running++
							continue
						}
						running++
						continue
					}
				}
			}
		}
		switch inst.Status {
		case "running":
			running++
		case "failed", "exited", "restarting", "down":
			failed++
		default:
			unknown++
		}
	}
	switch {
	case running == len(instances) && !partialPool:
		return "healthy"
	case running > 0:
		return "degraded"
	case unknown == len(instances):
		return "unknown"
	case failed > 0:
		return "down"
	default:
		return "unknown"
	}
}

// ExtractPublishedHostPorts parses published host ports from Docker port strings
// like "127.0.0.1:18080->80/tcp", "0.0.0.0:65530->3000/tcp", "8990->8990/tcp".
func ExtractPublishedHostPorts(ports []string) []int {
	seen := make(map[int]struct{})
	var out []int
	for _, raw := range ports {
		for _, part := range strings.Split(raw, ",") {
			p := strings.TrimSpace(part)
			if p == "" || !strings.Contains(p, "->") {
				continue
			}
			var portStr string
			if m := hostPortBindingRe.FindStringSubmatch(p); len(m) == 2 {
				portStr = m[1]
			} else if m := simplePortMapRe.FindStringSubmatch(p); len(m) == 2 {
				portStr = m[1]
			}
			if portStr == "" {
				continue
			}
			if n, err := strconv.Atoi(portStr); err == nil && n > 0 && n <= 65535 {
				if _, dup := seen[n]; !dup {
					seen[n] = struct{}{}
					out = append(out, n)
				}
			}
		}
	}
	sort.Ints(out)
	return out
}

// IsValidPublicFQDN filters out internal/placeholder Nginx server names such as
// "_", "localhost", "0.default", "phpfpm_status", bare IPs, and non-FQDN names.
func IsValidPublicFQDN(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, ".")
	if s == "" || s == "_" || s == "localhost" || strings.HasPrefix(s, "*.") {
		return false
	}
	if strings.ContainsAny(s, " /:_\\") {
		return false
	}
	if net.ParseIP(s) != nil {
		return false
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return false
	}
	tld := labels[len(labels)-1]
	// TLD must be alphabetic (rejects names like "0.default" or numeric suffixes,
	// and explicitly skip ".local", ".internal", ".default", ".localhost").
	if len(tld) < 2 {
		return false
	}
	for _, r := range tld {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	switch tld {
	case "default", "local", "localhost", "internal", "lan", "home", "invalid", "example":
		return false
	}
	for _, lbl := range labels {
		if !fqdnLabelRe.MatchString(lbl) {
			return false
		}
	}
	return true
}

// ExtractRegistrableDomain returns the root domain (e.g. "example.org") for an FQDN.
func ExtractRegistrableDomain(fqdn string) string {
	s := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(fqdn), "."))
	labels := strings.Split(s, ".")
	if len(labels) <= 2 {
		return s
	}
	lastTwo := labels[len(labels)-2] + "." + labels[len(labels)-1]
	if twoPartPublicTLDs[lastTwo] && len(labels) >= 3 {
		return labels[len(labels)-3] + "." + lastTwo
	}
	return lastTwo
}

type discoveredServiceIndex struct {
	serviceID  string
	name       string
	tokens     []string
	ports      []int
	stopped    bool
}

// BuildDiscoveryPlan builds a deterministic, idempotent asset discovery plan
// from a host's real inventory snapshot and optional Baota projects/sites.
func BuildDiscoveryPlan(
	ctx context.Context,
	host protocol.ServerNode,
	detail protocol.HostDetailBundle,
	btProjects []protocol.BtProject,
	_ []protocol.BtSite,
	dnsLookup DNSLookupFunc,
	now time.Time,
) DiscoveryPlan {
	if dnsLookup == nil {
		dnsLookup = defaultDNSLookup
	}

	plan := DiscoveryPlan{
		Projects:     []protocol.Project{},
		Services:     []protocol.BusinessService{},
		Instances:    []protocol.DeploymentInstance{},
		Domains:      []protocol.RegisteredDomain{},
		Endpoints:    []protocol.HostnameEndpoint{},
		Observations: []DiscoveryEndpointObservation{},
	}

	ts := now.UTC().Format(time.RFC3339)
	hostSlug := slugify(host.ID)
	hostCode := strings.ToUpper(hostSlug)
	serviceIdxByID := make(map[string]*discoveredServiceIndex)
	portToServiceID := make(map[int]string)

	registerServiceMeta := func(svcID, name string, ports []int, extraNames []string, stopped bool) {
		tokens := []string{normalizeToken(svcID), normalizeToken(name)}
		for _, n := range extraNames {
			if tok := normalizeToken(n); tok != "" {
				tokens = append(tokens, tok)
			}
		}
		serviceIdxByID[svcID] = &discoveredServiceIndex{
			serviceID: svcID,
			name:      name,
			tokens:    tokens,
			ports:     ports,
			stopped:   stopped,
		}
		for _, p := range ports {
			if _, exists := portToServiceID[p]; !exists {
				portToServiceID[p] = svcID
			}
		}
	}

	// =========================================================================
	// 1. Discover Docker Compose Stacks & Standalone / Replica-Pool Containers
	// =========================================================================
	composeGroups := make(map[string][]protocol.DockerContainer)
	var standalone []protocol.DockerContainer

	for _, ctr := range detail.DockerContainers {
		if proj := strings.TrimSpace(ctr.ComposeProject); proj != "" {
			composeGroups[proj] = append(composeGroups[proj], ctr)
		} else {
			standalone = append(standalone, ctr)
		}
	}

	composeNames := make([]string, 0, len(composeGroups))
	for name := range composeGroups {
		composeNames = append(composeNames, name)
	}
	sort.Strings(composeNames)

	for _, compProj := range composeNames {
		ctrs := composeGroups[compProj]
		sort.Slice(ctrs, func(i, j int) bool { return ctrs[i].Name < ctrs[j].Name })

		displayName := compProj
		// Smart display name for generic single-container Compose folder names (e.g. "dashboard" -> "nezha-dashboard").
		if len(ctrs) == 1 && (strings.EqualFold(compProj, "dashboard") || strings.EqualFold(compProj, "app") || strings.EqualFold(compProj, "server")) {
			if strings.TrimSpace(ctrs[0].Name) != "" {
				displayName = strings.TrimSpace(ctrs[0].Name)
			}
		}

		slug := slugify(compProj)
		projID := fmt.Sprintf("proj-%s-%s", hostSlug, slug)
		svcID := fmt.Sprintf("svc-%s-%s", hostSlug, slug)

		var (
			allPorts   []int
			extraNames = []string{compProj, displayName}
			instances  = make([]protocol.DeploymentInstance, 0, len(ctrs))
			workdir    string
		)
		for _, c := range ctrs {
			if workdir == "" && c.ComposeWorkdir != "" {
				workdir = c.ComposeWorkdir
			}
			extraNames = append(extraNames, c.Name, c.ComposeService)
			cPorts := ExtractPublishedHostPorts(c.Ports)
			allPorts = append(allPorts, cPorts...)
			firstPort := 0
			if len(cPorts) > 0 {
				firstPort = cPorts[0]
			}
			meta := map[string]string{
				"composeProject": compProj,
			}
			if c.ComposeService != "" {
				meta["composeService"] = c.ComposeService
			}
			if c.ComposeWorkdir != "" {
				meta["composeWorkdir"] = c.ComposeWorkdir
			}
			instances = append(instances, protocol.DeploymentInstance{
				ID:             fmt.Sprintf("inst-%s-docker-%s", slugify(host.ID), slugify(c.Name)),
				ServiceID:      svcID,
				HostID:         host.ID,
				RuntimeType:    "docker",
				TargetObjectID: c.Name,
				ProcessName:    c.Name,
				Status:         mapContainerStateToInstanceStatus(c.State),
				Version:        c.Image,
				Port:           firstPort,
				UpdatedAt:      ts,
				ManagedBy:      "docker",
				ProviderMeta:   meta,
			})
		}

		rollup := ComputeServiceRollupStatus(instances)
		desc := fmt.Sprintf("Docker Compose 栈（%d 个容器）", len(ctrs))
		if workdir != "" {
			desc += " · " + workdir
		}

		plan.Projects = append(plan.Projects, protocol.Project{
			ID:          projID,
			Name:        displayName,
			Code:        fmt.Sprintf("%s-%s", hostCode, strings.ToUpper(slug)),
			Owner:       "auto-discovered",
			Environment: "production",
			Description: desc,
		})
		plan.Services = append(plan.Services, protocol.BusinessService{
			ID:                  svcID,
			ProjectID:           projID,
			Name:                displayName,
			Summary:             desc,
			Tier:                "standard",
			RuntimeRollupStatus: rollup,
			EntryCheck: protocol.ServiceEntryCheck{
				Status:    "unknown",
				CheckedAt: ts,
			},
			Instances:         instances,
			LinkedEndpointIDs: []string{},
		})
		plan.Instances = append(plan.Instances, instances...)
		registerServiceMeta(svcID, displayName, allPorts, extraNames, rollup == "down")
	}

	// Standalone containers: detect numbered replica pools (>= 3 matching ^(.+?)[-_](\d+)$ with same image).
	type poolKey struct {
		prefix string
		image  string
	}
	poolCandidates := make(map[poolKey][]protocol.DockerContainer)
	var nonPoolCandidates []protocol.DockerContainer

	for _, c := range standalone {
		if m := replicaPoolRe.FindStringSubmatch(c.Name); len(m) == 3 {
			k := poolKey{prefix: m[1], image: c.Image}
			poolCandidates[k] = append(poolCandidates[k], c)
		} else {
			nonPoolCandidates = append(nonPoolCandidates, c)
		}
	}

	var (
		pooledGroups   = make(map[string][]protocol.DockerContainer)
		standaloneLeft []protocol.DockerContainer
	)
	standaloneLeft = append(standaloneLeft, nonPoolCandidates...)
	for k, members := range poolCandidates {
		if len(members) >= 3 {
			pooledGroups[k.prefix] = append(pooledGroups[k.prefix], members...)
		} else {
			standaloneLeft = append(standaloneLeft, members...)
		}
	}

	if len(pooledGroups) > 0 || len(standaloneLeft) > 0 {
		standaloneProjID := fmt.Sprintf("proj-%s-standalone", hostSlug)
		plan.Projects = append(plan.Projects, protocol.Project{
			ID:          standaloneProjID,
			Name:        "独立容器服务",
			Code:        fmt.Sprintf("%s-STANDALONE", hostCode),
			Owner:       "auto-discovered",
			Environment: "shared-infra",
			Description: "未归属 Compose 栈的独立容器与同镜像副本池",
		})

		// Consolidated replica pools -> 1 service per pool (e.g. wk-browser 工作池).
		poolPrefixes := make([]string, 0, len(pooledGroups))
		for p := range pooledGroups {
			poolPrefixes = append(poolPrefixes, p)
		}
		sort.Strings(poolPrefixes)
		for _, prefix := range poolPrefixes {
			members := pooledGroups[prefix]
			sort.Slice(members, func(i, j int) bool { return members[i].Name < members[j].Name })

			runningCnt := 0
			var poolPorts []int
			for _, m := range members {
				if strings.EqualFold(m.State, "running") {
					runningCnt++
				}
				poolPorts = append(poolPorts, ExtractPublishedHostPorts(m.Ports)...)
			}
			rep := members[0]
			slug := slugify(prefix)
			svcID := fmt.Sprintf("svc-%s-%s", hostSlug, slug)
			displayName := prefix + " 工作池"
			status := "exited"
			if runningCnt > 0 {
				status = "running"
			}
			rollup := "down"
			if runningCnt == len(members) {
				rollup = "healthy"
			} else if runningCnt > 0 {
				rollup = "degraded"
			}

			firstPort := 0
			if len(poolPorts) > 0 {
				firstPort = poolPorts[0]
			}
			inst := protocol.DeploymentInstance{
				ID:             fmt.Sprintf("inst-%s-docker-%s-pool", slugify(host.ID), slug),
				ServiceID:      svcID,
				HostID:         host.ID,
				RuntimeType:    "docker",
				TargetObjectID: rep.Name,
				ProcessName:    fmt.Sprintf("%s (%d 副本池，%d 运行中)", prefix, len(members), runningCnt),
				Status:         status,
				Version:        rep.Image,
				Port:           firstPort,
				UpdatedAt:      ts,
				Note:           fmt.Sprintf("已自动合并 %d 个同镜像副本容器（%s .. %s）", len(members), members[0].Name, members[len(members)-1].Name),
				ManagedBy:      "docker",
				ProviderMeta: map[string]string{
					"poolPrefix":  prefix,
					"poolSize":    strconv.Itoa(len(members)),
					"poolRunning": strconv.Itoa(runningCnt),
				},
			}
			plan.Services = append(plan.Services, protocol.BusinessService{
				ID:                  svcID,
				ProjectID:           standaloneProjID,
				Name:                displayName,
				Summary:             fmt.Sprintf("副本工作池（%d/%d 运行中 · %s）", runningCnt, len(members), rep.Image),
				Tier:                "batch",
				RuntimeRollupStatus: rollup,
				EntryCheck:          protocol.ServiceEntryCheck{Status: "unknown", CheckedAt: ts},
				Instances:           []protocol.DeploymentInstance{inst},
				LinkedEndpointIDs:   []string{},
			})
			plan.Instances = append(plan.Instances, inst)
			registerServiceMeta(svcID, displayName, poolPorts, []string{prefix, rep.Name}, rollup == "down")
		}

		// Non-pool standalone containers.
		sort.Slice(standaloneLeft, func(i, j int) bool { return standaloneLeft[i].Name < standaloneLeft[j].Name })
		for _, c := range standaloneLeft {
			slug := slugify(c.Name)
			svcID := fmt.Sprintf("svc-%s-dk-%s", hostSlug, slug)
			cPorts := ExtractPublishedHostPorts(c.Ports)
			firstPort := 0
			if len(cPorts) > 0 {
				firstPort = cPorts[0]
			}
			inst := protocol.DeploymentInstance{
				ID:             fmt.Sprintf("inst-%s-docker-%s", slugify(host.ID), slug),
				ServiceID:      svcID,
				HostID:         host.ID,
				RuntimeType:    "docker",
				TargetObjectID: c.Name,
				ProcessName:    c.Name,
				Status:         mapContainerStateToInstanceStatus(c.State),
				Version:        c.Image,
				Port:           firstPort,
				UpdatedAt:      ts,
				ManagedBy:      "docker",
			}
			rollup := ComputeServiceRollupStatus([]protocol.DeploymentInstance{inst})
			plan.Services = append(plan.Services, protocol.BusinessService{
				ID:                  svcID,
				ProjectID:           standaloneProjID,
				Name:                c.Name,
				Summary:             fmt.Sprintf("独立 Docker 容器 · %s", c.Image),
				Tier:                "standard",
				RuntimeRollupStatus: rollup,
				EntryCheck:          protocol.ServiceEntryCheck{Status: "unknown", CheckedAt: ts},
				Instances:           []protocol.DeploymentInstance{inst},
				LinkedEndpointIDs:   []string{},
			})
			plan.Instances = append(plan.Instances, inst)
			registerServiceMeta(svcID, c.Name, cPorts, []string{c.Name}, rollup == "down")
		}
	}

	// =========================================================================
	// 2. Discover Baota Panel Projects (Node / Go / Python / Other)
	// =========================================================================
	if len(btProjects) > 0 {
		sortedBt := make([]protocol.BtProject, len(btProjects))
		copy(sortedBt, btProjects)
		sort.Slice(sortedBt, func(i, j int) bool { return sortedBt[i].Name < sortedBt[j].Name })

		for _, bp := range sortedBt {
			if strings.TrimSpace(bp.Name) == "" {
				continue
			}
			slug := slugify(bp.Name)
			projID := fmt.Sprintf("proj-%s-bt-%s", hostSlug, slug)
			svcID := fmt.Sprintf("svc-%s-bt-%s", hostSlug, slug)

			portNum, _ := strconv.Atoi(strings.TrimSpace(bp.Port))
			instStatus := "exited"
			if strings.EqualFold(bp.RunStatus, "running") {
				instStatus = "running"
			}
			pType := bp.ProjectType
			if pType == "" {
				pType = "Node"
			}
			displayName := fmt.Sprintf("宝塔 %s · %s", pType, bp.Name)
			summary := fmt.Sprintf("宝塔面板纳管的 %s 项目", pType)
			if bp.Path != "" {
				summary += " · " + bp.Path
			}
			if portNum > 0 {
				summary += fmt.Sprintf(" (:%d)", portNum)
			}

			meta := map[string]string{
				"projectType": pType,
				"path":        bp.Path,
				"port":        bp.Port,
			}
			if bp.RunCmd != "" {
				meta["runCmd"] = bp.RunCmd
			}

			inst := protocol.DeploymentInstance{
				ID:             fmt.Sprintf("inst-%s-bt-project-%s", slugify(host.ID), slug),
				ServiceID:      svcID,
				HostID:         host.ID,
				RuntimeType:    "bt-project",
				TargetObjectID: bp.Name,
				ProcessName:    bp.Name,
				Status:         instStatus,
				Version:        pType,
				Port:           portNum,
				UpdatedAt:      ts,
				Note:           bp.RunCmd,
				ManagedBy:      "bt-panel",
				ProviderMeta:   meta,
			}
			rollup := ComputeServiceRollupStatus([]protocol.DeploymentInstance{inst})

			plan.Projects = append(plan.Projects, protocol.Project{
				ID:          projID,
				Name:        displayName,
				Code:        fmt.Sprintf("%s-BT-%s", hostCode, strings.ToUpper(slug)),
				Owner:       "bt-panel",
				Environment: "production",
				Description: summary,
			})
			plan.Services = append(plan.Services, protocol.BusinessService{
				ID:                  svcID,
				ProjectID:           projID,
				Name:                displayName,
				Summary:             summary,
				Tier:                "standard",
				RuntimeRollupStatus: rollup,
				EntryCheck:          protocol.ServiceEntryCheck{Status: "unknown", CheckedAt: ts},
				Instances:           []protocol.DeploymentInstance{inst},
				LinkedEndpointIDs:   []string{},
			})
			plan.Instances = append(plan.Instances, inst)

			var ports []int
			if portNum > 0 {
				ports = []int{portNum}
			}
			extra := append([]string{bp.Name}, bp.Domains...)
			registerServiceMeta(svcID, displayName, ports, extra, rollup == "down")
		}
	}

	// =========================================================================
	// 3. Discover Registered Domains & Hostname Endpoints + Tri-Linking
	// =========================================================================
	type fqdnSiteInfo struct {
		fqdn string
		site protocol.NginxSite
	}
	fqdnMap := make(map[string]fqdnSiteInfo)
	for _, site := range detail.NginxSites {
		var candidates []string
		candidates = append(candidates, site.ServerNames...)
		if len(candidates) == 0 && site.Name != "" {
			candidates = append(candidates, site.Name)
		}
		for _, rawName := range candidates {
			fqdn := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rawName), "."))
			if !IsValidPublicFQDN(fqdn) {
				continue
			}
			if _, exists := fqdnMap[fqdn]; !exists {
				fqdnMap[fqdn] = fqdnSiteInfo{fqdn: fqdn, site: site}
			}
		}
	}

	fqdns := make([]string, 0, len(fqdnMap))
	for f := range fqdnMap {
		fqdns = append(fqdns, f)
	}
	sort.Strings(fqdns)

	// Run bounded concurrent single-point DNS lookups (2s timeout each).
	dnsResults := make(map[string][]string, len(fqdns))
	var dnsMu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, f := range fqdns {
		wg.Add(1)
		sem <- struct{}{}
		go func(hostname string) {
			defer wg.Done()
			defer func() { <-sem }()
			lctx, cancel := context.WithTimeout(ctx, dnsLookupTimeout)
			ips, err := dnsLookup(lctx, hostname)
			cancel()
			if err == nil && len(ips) > 0 {
				sort.Strings(ips)
				dnsMu.Lock()
				dnsResults[hostname] = ips
				dnsMu.Unlock()
			}
		}(f)
	}
	wg.Wait()

	domainSeen := make(map[string]bool)
	serviceEntryURL := make(map[string]string)

	for _, fqdn := range fqdns {
		info := fqdnMap[fqdn]
		site := info.site
		rootDom := ExtractRegistrableDomain(fqdn)
		domID := "dom-" + slugify(rootDom)
		epID := "ep-" + slugify(fqdn)

		if !domainSeen[rootDom] {
			domainSeen[rootDom] = true
			plan.Domains = append(plan.Domains, protocol.RegisteredDomain{
				ID:          domID,
				Domain:      rootDom,
				Registrar:   pendingRegistrarText,
				AutoRenew:   false,
				ExpiresAt:   "", // Honest empty — NEVER invent fake expiry dates!
				Nameservers: []string{},
				DNSSEC:      false,
				Status:      "active",
				OwnerNote:   "",
			})
		}

		// Match Nginx upstream / port / name to a discovered BusinessService.
		linkedSvcID := matchNginxSiteToService(site, fqdn, portToServiceID, serviceIdxByID)

		var observedVal *string
		ips := dnsResults[fqdn]
		expectedVal := strings.TrimSpace(host.IP)
		if isPrivateOrNonPublicTarget(expectedVal) {
			expectedVal = ""
		}

		var dnsStatus string
		var dnsMatch bool
		if len(ips) > 0 {
			joined := strings.Join(ips, ", ")
			observedVal = &joined
			switch {
			case expectedVal == "":
				dnsStatus = DNSStatusUnverified
				dnsMatch = true
			case matchExpectedDNS(expectedVal, ips):
				dnsStatus = DNSStatusMatched
				dnsMatch = true
			default:
				// Defer strict mismatch decision to store-level reconcileEndpointDNS,
				// which has authoritative provider Proxied / CNAME metadata.
				dnsStatus = ""
				dnsMatch = false
			}
		} else {
			dnsStatus = DNSStatusUnresolved
			dnsMatch = false
		}

		tlsStatus := "none"
		tlsIssuer := ""
		if site.TLSDaysLeft != nil {
			if *site.TLSDaysLeft <= 0 {
				tlsStatus = "error"
			} else if *site.TLSDaysLeft <= 30 {
				tlsStatus = "expiring"
			} else {
				tlsStatus = "valid"
			}
			if site.TLSCertDomain != "" {
				tlsIssuer = site.TLSCertDomain
			}
		}

		health := "unknown"
		diagNote := ""
		switch strings.ToLower(strings.TrimSpace(site.Status)) {
		case "stopped":
			health = "degraded"
			diagNote = "宿主机 Nginx 站点当前处于已停用状态。"
		case "error":
			health = "error"
			diagNote = "宿主机 Nginx 站点状态异常。"
		default:
			if len(ips) > 0 {
				if tlsStatus == "expiring" || tlsStatus == "error" {
					health = "degraded"
					diagNote = "TLS 证书临近过期或异常，请及时续签。"
				} else {
					health = "ok"
				}
			} else {
				health = "unknown"
				diagNote = "主宿主机单点 DNS 暂未解析到记录，尚未发起 HTTP 探测。"
			}
		}

		observedFrom := "主宿主机"
		if host.Hostname != "" {
			observedFrom = fmt.Sprintf("主宿主机 (%s)", host.Hostname)
		}

		plan.Endpoints = append(plan.Endpoints, protocol.HostnameEndpoint{
			ID:                    epID,
			FQDN:                  fqdn,
			RegisteredDomainID:    domID,
			RecordType:            "A",
			ExpectedValue:         expectedVal,
			ObservedValue:         observedVal,
			DNSMatch:              dnsMatch,
			DNSStatus:             dnsStatus,
			ObservedFrom:          observedFrom,
			ObservedAt:            ts,
			SinglePointDisclaimer: singlePointDisclaimerText,
			TLSStatus:             tlsStatus,
			TLSIssuer:             tlsIssuer,
			TLSDaysLeft:           site.TLSDaysLeft,
			HTTPStatus:            site.HTTPCheckCode,
			EndpointHealth:        health,
			DiagnosticNote:        diagNote,
			LinkedServiceID:       linkedSvcID,
			LinkedHostID:          host.ID,
			LinkedNginxSiteID:     site.ID,
		})

		plan.Observations = append(plan.Observations, DiscoveryEndpointObservation{
			EndpointID:     epID,
			ObservedValue:  observedVal,
			DNSMatch:       dnsMatch,
			DNSStatus:      dnsStatus,
			ObservedFrom:   observedFrom,
			ObservedAt:     now.UTC(),
			TLSStatus:      tlsStatus,
			TLSIssuer:      tlsIssuer,
			TLSDaysLeft:    site.TLSDaysLeft,
			HTTPStatus:     site.HTTPCheckCode,
			EndpointHealth: health,
		})

		if linkedSvcID != "" && strings.ToLower(site.Status) != "stopped" {
			if _, has := serviceEntryURL[linkedSvcID]; !has {
				scheme := "http"
				for _, p := range site.ListenPorts {
					if p == 443 {
						scheme = "https"
						break
					}
				}
				serviceEntryURL[linkedSvcID] = scheme + "://" + fqdn
			}
		}
	}

	// Attach discovered entry URLs to matched BusinessServices.
	for i := range plan.Services {
		if u, ok := serviceEntryURL[plan.Services[i].ID]; ok {
			plan.Services[i].EntryCheck = protocol.ServiceEntryCheck{
				Status:    "unknown",
				URL:       u,
				CheckedAt: ts,
				Note:      "已自动关联主宿主机 Nginx 入口域名（尚未主动发起 HTTP 探测）",
			}
		}
	}

	return plan
}

// matchNginxSiteToService links an Nginx site to a discovered BusinessService by:
// 1. Proxy upstream port matching (e.g. 127.0.0.1:18080 -> libretv-direct, :65530 -> new-api)
// 2. Named upstream / site token matching (e.g. newapi_backend -> new-api)
func matchNginxSiteToService(
	site protocol.NginxSite,
	fqdn string,
	portToServiceID map[int]string,
	services map[string]*discoveredServiceIndex,
) string {
	// Stopped sites without an explicit live upstream should not be falsely linked.
	isStopped := strings.EqualFold(strings.TrimSpace(site.Status), "stopped")
	combined := site.RootOrUpstream + "\n" + site.ConfigExcerpt

	// 1. Match explicit localhost/127.0.0.1:<port> in RootOrUpstream or ConfigExcerpt.
	for _, m := range nginxProxyPortRe.FindAllStringSubmatch(combined, -1) {
		if len(m) == 2 {
			if port, err := strconv.Atoi(m[1]); err == nil {
				if svcID, ok := portToServiceID[port]; ok {
					return svcID
				}
			}
		}
	}
	// Also check bare host:port in RootOrUpstream (e.g. "http://127.0.0.1:18080").
	if idx := strings.LastIndexByte(site.RootOrUpstream, ':'); idx > 0 {
		tail := strings.TrimRight(site.RootOrUpstream[idx+1:], "/")
		if slash := strings.IndexByte(tail, '/'); slash >= 0 {
			tail = tail[:slash]
		}
		if port, err := strconv.Atoi(tail); err == nil {
			if svcID, ok := portToServiceID[port]; ok {
				return svcID
			}
		}
	}

	if isStopped {
		return ""
	}

	// 2. Match named upstream token (e.g. "proxy_pass http://newapi_backend" -> "newapi" matches "new-api").
	var upstreamTokens []string
	for _, m := range nginxUpstreamRe.FindAllStringSubmatch(combined, -1) {
		if len(m) == 2 {
			rawHost := strings.ToLower(m[1])
			if rawHost == "127.0.0.1" || rawHost == "localhost" || rawHost == "0.0.0.0" {
				continue
			}
			trimmed := strings.TrimSuffix(strings.TrimSuffix(rawHost, "_backend"), "-backend")
			if tok := normalizeToken(trimmed); len(tok) >= 4 {
				upstreamTokens = append(upstreamTokens, tok)
			}
		}
	}
	// Also check first label of FQDN (e.g. "newapi-edge" -> contains "newapi").
	if firstLabel := strings.Split(fqdn, ".")[0]; len(firstLabel) >= 4 {
		upstreamTokens = append(upstreamTokens, normalizeToken(firstLabel))
	}

	for _, tok := range upstreamTokens {
		for svcID, meta := range services {
			for _, svcTok := range meta.tokens {
				if len(svcTok) < 4 {
					continue
				}
				if tok == svcTok || strings.Contains(tok, svcTok) || strings.Contains(svcTok, tok) {
					return svcID
				}
			}
		}
	}

	return ""
}

// handleDiscoverHost executes POST /api/v1/hosts/{id}/discover.
func (s *Server) handleDiscoverHost(w http.ResponseWriter, r *http.Request) {
	_, _ = s.SweepNow(r.Context())

	hostID := strings.TrimSpace(r.PathValue("id"))
	now := s.now().UTC()

	detail, err := s.store.GetHostDetail(r.Context(), hostID, now, 1)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "host not found")
			return
		}
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load host detail failed: %v", err))
		return
	}
	if detail.Host == nil {
		writeError(w, http.StatusNotFound, "host not found")
		return
	}

	var (
		btProjects []protocol.BtProject
		btSites    []protocol.BtSite
		warnings   = make([]string, 0)
	)

	// ONLY query Baota when bt-panel plugin is enabled AND host has a Baota binding.
	if btEnabled, _ := s.store.IsPluginEnabled(r.Context(), btPluginID); btEnabled {
		if rec, bindErr := s.store.GetBtBinding(r.Context(), hostID); bindErr == nil && rec != nil {
			client, cliErr := s.newBtClientFromRecord(rec, btOverviewTimeout)
			if cliErr != nil {
				warnings = append(warnings, fmt.Sprintf("宝塔客户端初始化失败：%v", cliErr))
			} else {
				btCtx, cancel := context.WithTimeout(r.Context(), btOverviewTimeout)
				if projs, err := client.ListProjects(btCtx); err != nil {
					warnings = append(warnings, fmt.Sprintf("宝塔项目发现跳过：%v", err))
				} else {
					btProjects = projs
				}
				if sites, err := client.ListSites(btCtx); err == nil {
					btSites = sites
				}
				cancel()
			}
		}
	}

	plan := BuildDiscoveryPlan(r.Context(), *detail.Host, *detail, btProjects, btSites, s.dnsLookup, now)
	stats, err := s.store.ApplyDiscoveryPlan(r.Context(), hostID, plan, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("apply discovery plan failed: %v", err))
		return
	}

	actor := "lin-admin"
	detailMsg := fmt.Sprintf(
		"已从主机 %s 同步真实资产：项目 %d 个、业务服务 %d 个、实例 %d 个、注册域 %d 个、域名入口 %d 个（已关联服务 %d 个）。",
		hostID, stats.ProjectsUpserted, stats.ServicesUpserted, stats.InstancesUpserted,
		stats.DomainsUpserted, stats.EndpointsUpserted, stats.LinkedEndpoints,
	)
	auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		CreatedAt:       s.now().UTC(),
		Actor:           actor,
		HostID:          hostID,
		TargetType:      "host",
		TargetLabel:     fmt.Sprintf("%s (%s)", detail.Host.Name, hostID),
		Action:          "host_asset_discover",
		Result:          protocol.AuditResultSuccess,
		Detail:          detailMsg,
		ViaConfirmation: false,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("write discovery audit log failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, protocol.DiscoverySyncResponse{
		OK:                true,
		HostID:            hostID,
		ProjectsUpserted:  stats.ProjectsUpserted,
		ServicesUpserted:  stats.ServicesUpserted,
		InstancesUpserted: stats.InstancesUpserted,
		DomainsUpserted:   stats.DomainsUpserted,
		EndpointsUpserted: stats.EndpointsUpserted,
		LinkedEndpoints:   stats.LinkedEndpoints,
		Warnings:          warnings,
		SyncedAt:          s.now().UTC().Format(time.RFC3339),
		AuditLog:          auditEntry,
	})
}

// handleInstanceAction implements unified provider-driven instance control for
// instance_start, instance_stop, and instance_restart across docker, systemd,
// bt-project, and bt-site runtimes.
func (s *Server) handleInstanceAction(
	w http.ResponseWriter,
	r *http.Request,
	host *protocol.ServerNode,
	req protocol.HostActionRequest,
	action string,
	actor string,
	now time.Time,
) {
	verb := strings.TrimPrefix(action, "instance_") // start | stop | restart

	// Look up the deployment instance in DB first; fallback to request targetType/targetLabel.
	inst, err := s.store.GetDeploymentInstance(r.Context(), strings.TrimSpace(req.TargetObjectID))
	if err != nil && !errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("load deployment instance failed: %v", err))
		return
	}

	var (
		runtimeType  string
		targetName   string
		targetLabel  string
		providerMeta map[string]string
		instanceID   string
	)
	if inst != nil {
		if inst.HostID != host.ID {
			writeError(w, http.StatusBadRequest, "deployment instance does not belong to target host")
			return
		}
		instanceID = inst.ID
		runtimeType = strings.ToLower(strings.TrimSpace(inst.RuntimeType))
		targetName = strings.TrimSpace(inst.TargetObjectID)
		targetLabel = inst.ProcessName
		if targetLabel == "" {
			targetLabel = targetName
		}
		providerMeta = inst.ProviderMeta
	} else {
		runtimeType = strings.ToLower(strings.TrimSpace(req.TargetType))
		targetName = strings.TrimSpace(req.TargetLabel)
		if targetName == "" {
			targetName = strings.TrimSpace(req.TargetObjectID)
		}
		targetLabel = targetName
	}

	// 1. Verify the owning runtime provider plugin is enabled -> HTTP 403 if disabled!
	var requiredPlugin string
	switch runtimeType {
	case "docker":
		requiredPlugin = dockerPluginID
	case "systemd":
		requiredPlugin = "systemd"
	case "bt-project", "bt-site":
		requiredPlugin = btPluginID
	default:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unsupported runtimeType %q for %s", runtimeType, action))
		return
	}

	enabled, pluginErr := s.store.IsPluginEnabled(r.Context(), requiredPlugin)
	if pluginErr != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify runtime provider plugin state")
		return
	}
	if !enabled {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":       false,
			"error":    "plugin_disabled",
			"pluginId": requiredPlugin,
		})
		return
	}

	auditTargetType := "service"
	switch runtimeType {
	case "docker":
		auditTargetType = "docker"
	case "systemd":
		auditTargetType = "systemd"
	case "bt-site":
		auditTargetType = "nginx"
	}

	// 2. Disconnected host guard -> HTTP 409 + blocked audit log.
	if host.ProbeStatus == protocol.ProbeStatusDisconnected {
		msg := fmt.Sprintf("目标主机 %s (%s) 当前处于探针断联状态，内核闸门已拦截实例操作「%s」。", host.Name, host.ID, action)
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       now,
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      auditTargetType,
			TargetLabel:     targetLabel,
			Action:          action,
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: req.ViaConfirmation || strings.TrimSpace(req.ConfirmToken) != "",
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write blocked audit log failed: %v", err))
			return
		}
		writeJSON(w, http.StatusConflict, protocol.HostActionResponse{
			OK:       false,
			Result:   protocol.AuditResultBlocked,
			Message:  msg,
			AuditLog: auditEntry,
		})
		return
	}

	// 3. Confirmation gate -> HTTP 400 + blocked audit log.
	confirmed := req.ViaConfirmation || strings.TrimSpace(req.ConfirmToken) != ""
	if !confirmed {
		msg := fmt.Sprintf("实例操作「%s」未携带内核确认标记（viaConfirmation=true），已被确认闸门拦截。", action)
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       now,
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      auditTargetType,
			TargetLabel:     targetLabel,
			Action:          action,
			Result:          protocol.AuditResultBlocked,
			Detail:          msg,
			ViaConfirmation: false,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write blocked audit log failed: %v", err))
			return
		}
		writeJSON(w, http.StatusBadRequest, protocol.HostActionResponse{
			OK:       false,
			Result:   protocol.AuditResultBlocked,
			Message:  msg,
			AuditLog: auditEntry,
		})
		return
	}

	// 4. Dispatch to the concrete runtime provider!
	var (
		output  string
		execErr error
	)
	switch runtimeType {
	case "docker":
		res, err := s.executor.RunHostAction(r.Context(), host.ID, protocol.HostActionRequest{
			ActionCode:     "docker_" + verb,
			TargetObjectID: targetName,
			TargetLabel:    targetName,
		})
		output, execErr = res.Output, err

	case "systemd":
		res, err := s.executor.RunHostAction(r.Context(), host.ID, protocol.HostActionRequest{
			ActionCode:     "systemd_" + verb,
			TargetObjectID: targetName,
			TargetLabel:    targetName,
		})
		output, execErr = res.Output, err

	case "bt-project":
		rec, bindErr := s.store.GetBtBinding(r.Context(), host.ID)
		if bindErr != nil {
			writeError(w, http.StatusNotFound, "baota panel binding not configured for this host")
			return
		}
		client, cliErr := s.newBtClientFromRecord(rec, btActionTimeout)
		if cliErr != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("init baota client failed: %v", cliErr))
			return
		}
		projType := "Node"
		if providerMeta != nil && providerMeta["projectType"] != "" {
			projType = providerMeta["projectType"]
		}
		actCtx, cancel := context.WithTimeout(r.Context(), btActionTimeout)
		output, execErr = client.ProjectAction(actCtx, projType, targetName, verb)
		cancel()

	case "bt-site":
		rec, bindErr := s.store.GetBtBinding(r.Context(), host.ID)
		if bindErr != nil {
			writeError(w, http.StatusNotFound, "baota panel binding not configured for this host")
			return
		}
		client, cliErr := s.newBtClientFromRecord(rec, btActionTimeout)
		if cliErr != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("init baota client failed: %v", cliErr))
			return
		}
		btAct := "bt_site_start"
		if verb == "stop" {
			btAct = "bt_site_stop"
		}
		params := map[string]string{"name": targetName}
		siteID := ""
		if providerMeta != nil {
			if providerMeta["projectType"] != "" {
				params["projectType"] = providerMeta["projectType"]
			}
			siteID = providerMeta["siteId"]
		}
		actCtx, cancel := context.WithTimeout(r.Context(), btActionTimeout)
		output, execErr = client.ExecuteAction(actCtx, protocol.BtPanelActionRequest{
			Action:      btAct,
			TargetID:    siteID,
			TargetLabel: targetName,
			Params:      params,
		})
		cancel()
	}

	if execErr != nil {
		statusCode := http.StatusInternalServerError
		auditResult := protocol.AuditResultFailed
		if errors.Is(execErr, ErrInvalidTarget) {
			statusCode = http.StatusBadRequest
			auditResult = protocol.AuditResultBlocked
		} else if errors.Is(execErr, ErrActionRefused) {
			statusCode = http.StatusConflict
			auditResult = protocol.AuditResultBlocked
		}
		msg := fmt.Sprintf("实例操作「%s」失败（%s/%s）：%v", action, runtimeType, targetLabel, execErr)
		auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
			CreatedAt:       s.now().UTC(),
			Actor:           actor,
			HostID:          host.ID,
			TargetType:      auditTargetType,
			TargetLabel:     targetLabel,
			Action:          action,
			Result:          auditResult,
			Detail:          msg,
			ViaConfirmation: true,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("write failed instance audit log: %v", err))
			return
		}
		writeJSON(w, statusCode, protocol.HostActionResponse{
			OK:       false,
			Result:   auditResult,
			Message:  msg,
			Output:   output,
			AuditLog: auditEntry,
		})
		return
	}

	if instanceID != "" {
		nextStatus := "running"
		if verb == "stop" {
			nextStatus = "exited"
		}
		_ = s.store.UpdateDeploymentInstanceStatus(r.Context(), instanceID, nextStatus, s.now().UTC())
	}

	detail := fmt.Sprintf("已通过 %s 提供方完成实例操作「%s」（目标：%s，主机：%s）。", requiredPlugin, action, targetLabel, host.ID)
	if output != "" {
		detail += " 输出：" + truncateString(output, 256)
	}
	auditEntry, err := s.store.AppendAuditLog(r.Context(), AuditLogInput{
		CreatedAt:       s.now().UTC(),
		Actor:           actor,
		HostID:          host.ID,
		TargetType:      auditTargetType,
		TargetLabel:     targetLabel,
		Action:          action,
		Result:          protocol.AuditResultSuccess,
		Detail:          detail,
		ViaConfirmation: true,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("write instance audit log failed: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, protocol.HostActionResponse{
		OK:       true,
		Result:   protocol.AuditResultSuccess,
		Message:  detail,
		Output:   output,
		AuditLog: auditEntry,
	})
}
