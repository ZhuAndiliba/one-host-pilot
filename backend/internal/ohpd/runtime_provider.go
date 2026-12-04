package ohpd

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"one-host-pilot/backend/internal/protocol"
)

// RuntimeDiscoveredService describes a project, business service, and one or more
// deployment instances discovered by a RuntimeProvider on a host, plus optional
// port/token hints for automatic Nginx/DNS tri-linking in Service Overview.
type RuntimeDiscoveredService struct {
	Project     protocol.Project
	Service     protocol.BusinessService
	Instances   []protocol.DeploymentInstance
	MatchPorts  []int
	MatchTokens []string
}

// RuntimeDiscoveryResult is returned by RuntimeProvider.DiscoverHostServices.
type RuntimeDiscoveryResult struct {
	Items    []RuntimeDiscoveredService
	Warnings []string
}

// RuntimeInstanceActionRequest carries normalized parameters for start/stop/restart
// on a provider-managed deployment instance.
type RuntimeInstanceActionRequest struct {
	HostID       string
	InstanceID   string
	RuntimeType  string
	TargetName   string
	Verb         string // "start" | "stop" | "restart"
	ProviderMeta map[string]string
}

// RuntimeInstanceActionResult reports the outcome of an instance lifecycle action.
// If StatusCode is non-zero alongside a returned error, the HTTP handler uses it
// instead of the default 500 Internal Server Error (e.g. 404 when host binding is absent).
type RuntimeInstanceActionResult struct {
	Output     string
	StatusCode int
}

// RuntimeInstanceLogsRequest carries parameters for fetching runtime instance logs.
type RuntimeInstanceLogsRequest struct {
	HostID       string
	RuntimeType  string
	TargetName   string
	Tail         int
	ProviderMeta map[string]string
}

// RuntimeInstanceLogsResult returns normalized runtime log lines.
type RuntimeInstanceLogsResult struct {
	HostID      string   `json:"hostId"`
	RuntimeType string   `json:"runtimeType"`
	TargetName  string   `json:"targetName"`
	Lines       []string `json:"lines"`
	Truncated   bool     `json:"truncated"`
	FetchedAt   string   `json:"fetchedAt"`
	StatusCode  int      `json:"-"`
}

// RuntimeProvider is the pluggable runtime adapter interface for Service Overview
// asset discovery, instance lifecycle control (start/stop/restart), and log fetching.
type RuntimeProvider interface {
	// PluginID returns the owning plugin_configs ID (e.g. "bt-panel").
	PluginID() string
	// RuntimeTypes lists the deployment_instances.runtime_type values owned by
	// this provider (e.g. []string{"bt-project", "bt-site"}).
	RuntimeTypes() []string
	// DiscoverHostServices queries the runtime on the target host and returns
	// discovered projects/services/instances. Called only when PluginID() is enabled.
	DiscoverHostServices(ctx context.Context, s *Server, host protocol.ServerNode, detail protocol.HostDetailBundle, now time.Time) (RuntimeDiscoveryResult, error)
	// ExecuteInstanceAction executes start/stop/restart on an owned instance.
	ExecuteInstanceAction(ctx context.Context, s *Server, req RuntimeInstanceActionRequest) (RuntimeInstanceActionResult, error)
	// FetchInstanceLogs fetches recent log lines for an owned instance.
	FetchInstanceLogs(ctx context.Context, s *Server, req RuntimeInstanceLogsRequest) (RuntimeInstanceLogsResult, error)
}

// RuntimeAuditClassifier is an optional extension interface a RuntimeProvider can
// implement to customize the audit_logs targetType for specific runtime types
// (defaulting to "service").
type RuntimeAuditClassifier interface {
	AuditTargetType(runtimeType string) string
}

var (
	runtimeProviderMu      sync.RWMutex
	runtimeProvidersByType = make(map[string]RuntimeProvider)
	runtimeProvidersByID   = make(map[string]RuntimeProvider)
)

// RegisterRuntimeProvider registers a RuntimeProvider for all of its declared
// RuntimeTypes(). Usually invoked automatically by RegisterPlugin when a
// BackendPlugin exposes a non-nil RuntimeProvider().
func RegisterRuntimeProvider(p RuntimeProvider) {
	if p == nil {
		return
	}
	pluginID := strings.TrimSpace(p.PluginID())
	if pluginID == "" {
		return
	}
	runtimeProviderMu.Lock()
	defer runtimeProviderMu.Unlock()

	// Remove any previous runtime types owned by the same pluginID before re-registering.
	for rt, existing := range runtimeProvidersByType {
		if strings.TrimSpace(existing.PluginID()) == pluginID {
			delete(runtimeProvidersByType, rt)
		}
	}

	runtimeProvidersByID[pluginID] = p
	for _, rawType := range p.RuntimeTypes() {
		rt := strings.ToLower(strings.TrimSpace(rawType))
		if rt != "" {
			runtimeProvidersByType[rt] = p
		}
	}
}

// UnregisterRuntimeProvider removes a registered RuntimeProvider by pluginID
// (primarily intended for test cleanup).
func UnregisterRuntimeProvider(pluginID string) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return
	}
	runtimeProviderMu.Lock()
	defer runtimeProviderMu.Unlock()

	delete(runtimeProvidersByID, pluginID)
	for rt, existing := range runtimeProvidersByType {
		if strings.TrimSpace(existing.PluginID()) == pluginID {
			delete(runtimeProvidersByType, rt)
		}
	}
}

// GetRuntimeProvider resolves the RuntimeProvider registered for runtimeType.
func GetRuntimeProvider(runtimeType string) (RuntimeProvider, bool) {
	rt := strings.ToLower(strings.TrimSpace(runtimeType))
	if rt == "" {
		return nil, false
	}
	runtimeProviderMu.RLock()
	defer runtimeProviderMu.RUnlock()
	p, ok := runtimeProvidersByType[rt]
	return p, ok
}

// ListRuntimeProviders returns all registered RuntimeProviders sorted deterministically
// by PluginID.
func ListRuntimeProviders() []RuntimeProvider {
	runtimeProviderMu.RLock()
	defer runtimeProviderMu.RUnlock()
	out := make([]RuntimeProvider, 0, len(runtimeProvidersByID))
	for _, p := range runtimeProvidersByID {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].PluginID() < out[j].PluginID()
	})
	return out
}
