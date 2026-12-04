package ohpd

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"one-host-pilot/backend/internal/protocol"
)

// PluginScope declares where a plugin stores its configuration.
type PluginScope string

const (
	PluginScopeGlobal PluginScope = "global"
	PluginScopeHost   PluginScope = "host"
	PluginScopeNone   PluginScope = "none"
)

// PluginManifest describes a self-registered backend plugin's metadata and
// default plugin_configs seed attributes.
type PluginManifest struct {
	ID                string                       `json:"id"`
	Name              string                       `json:"name"`
	ShortDesc         string                       `json:"shortDesc"`
	Category          string                       `json:"category"`
	CategoryLabel     string                       `json:"categoryLabel"`
	Scope             PluginScope                  `json:"scope"` // "global" | "host" | "none"
	DefaultEnabled    bool                         `json:"defaultEnabled"`
	DisableImpactNote string                       `json:"disableImpactNote"`
	Contributes       protocol.PluginContributions `json:"contributes"`
	SortOrder         int                          `json:"sortOrder"`
	Author            string                       `json:"author,omitempty"`
	Version           string                       `json:"version,omitempty"`
}

// BackendPlugin is the self-registering extension contract for ohpd plugins.
// Implementations call RegisterPlugin(...) in init() so server.go automatically
// mounts their routes, syncs their plugin_configs seed row on startup, and wires
// any optional RuntimeProvider into Service Overview discovery & instance control.
type BackendPlugin interface {
	Manifest() PluginManifest
	RegisterRoutes(mux *http.ServeMux, s *Server)
	RuntimeProvider() RuntimeProvider
}

var (
	pluginRegistryMu sync.RWMutex
	pluginRegistry   = make(map[string]BackendPlugin)
)

// RegisterPlugin registers a BackendPlugin in the global ohpd plugin registry
// and, when p.RuntimeProvider() is non-nil, automatically registers its
// RuntimeProvider as well.
func RegisterPlugin(p BackendPlugin) {
	if p == nil {
		return
	}
	manifest := p.Manifest()
	id := strings.TrimSpace(manifest.ID)
	if id == "" {
		panic("ohpd: RegisterPlugin called with empty manifest ID")
	}

	pluginRegistryMu.Lock()
	pluginRegistry[id] = p
	pluginRegistryMu.Unlock()

	if rp := p.RuntimeProvider(); rp != nil {
		RegisterRuntimeProvider(rp)
	}
}

// UnregisterPlugin removes a plugin (and any matching RuntimeProvider) from the
// global registry. Intended for isolating synthetic plugins in unit tests.
func UnregisterPlugin(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	pluginRegistryMu.Lock()
	p, ok := pluginRegistry[id]
	delete(pluginRegistry, id)
	pluginRegistryMu.Unlock()

	if ok && p != nil {
		if rp := p.RuntimeProvider(); rp != nil {
			UnregisterRuntimeProvider(rp.PluginID())
		}
	}
}

// GetRegisteredPlugin returns a registered BackendPlugin by ID.
func GetRegisteredPlugin(id string) (BackendPlugin, bool) {
	pluginRegistryMu.RLock()
	defer pluginRegistryMu.RUnlock()
	p, ok := pluginRegistry[strings.TrimSpace(id)]
	return p, ok
}

// RegisteredPlugins returns all registered BackendPlugins sorted by
// (SortOrder ASC, ID ASC).
func RegisteredPlugins() []BackendPlugin {
	pluginRegistryMu.RLock()
	defer pluginRegistryMu.RUnlock()
	out := make([]BackendPlugin, 0, len(pluginRegistry))
	for _, p := range pluginRegistry {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		mi := out[i].Manifest()
		mj := out[j].Manifest()
		if mi.SortOrder != mj.SortOrder {
			return mi.SortOrder < mj.SortOrder
		}
		return mi.ID < mj.ID
	})
	return out
}

// mountRegisteredPlugins mounts HTTP routes for every registered BackendPlugin
// onto the admin-protected ServeMux (NEVER probeMux).
func (s *Server) mountRegisteredPlugins(mux *http.ServeMux) {
	for _, p := range RegisteredPlugins() {
		p.RegisterRoutes(mux, s)
	}
}

// SyncRegisteredPlugins ensures every registered BackendPlugin has a seed row in
// plugin_configs using ON CONFLICT (id) DO NOTHING semantics so any existing
// user-toggled enabled state is strictly preserved.
func (s *Server) SyncRegisteredPlugins(ctx context.Context) error {
	now := s.now().UTC()
	for _, p := range RegisteredPlugins() {
		m := p.Manifest()
		if err := s.store.EnsurePluginConfig(ctx, m, now); err != nil {
			return fmt.Errorf("sync plugin %s: %w", m.ID, err)
		}
	}
	return nil
}

// RequirePluginEnabled checks whether pluginID is currently enabled in plugin_configs.
// When disabled, it writes HTTP 403 {"ok":false,"error":"plugin_disabled","pluginId":...}
// and returns false.
func (s *Server) RequirePluginEnabled(w http.ResponseWriter, r *http.Request, pluginID string) bool {
	return s.requirePluginEnabledWithMessage(w, r, pluginID, "")
}

func (s *Server) requirePluginEnabledWithMessage(w http.ResponseWriter, r *http.Request, pluginID, message string) bool {
	enabled, err := s.store.IsPluginEnabled(r.Context(), pluginID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("failed to verify %s plugin state", pluginID))
		return false
	}
	if !enabled {
		body := map[string]any{
			"ok":       false,
			"error":    "plugin_disabled",
			"pluginId": pluginID,
		}
		if strings.TrimSpace(message) != "" {
			body["message"] = message
		}
		writeJSON(w, http.StatusForbidden, body)
		return false
	}
	return true
}
