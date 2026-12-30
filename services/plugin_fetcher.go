package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
	"golang.org/x/sync/singleflight"
)

// PluginFetcher fetches plugin information from Traefik API
type PluginFetcher struct {
	config       models.DataSourceConfig
	httpClient   *http.Client
	singleflight singleflight.Group
	lastFetch    time.Time
	lastFetchMu  sync.RWMutex
	minInterval  time.Duration

	// Cached data
	cachedPlugins   []models.PluginResponse
	cachedPluginsMu sync.RWMutex

	// runtime reads Traefik's own middlewares when the source is Pangolin.
	// Pangolin only knows the middlewares it serves, so one from Traefik's
	// file provider, such as crowdsec@file on an entry point, would be left
	// out of each plugin's usage without it. Nil when no Traefik API is set.
	runtime *PluginFetcher
}

// runtimeReadTimeout bounds the read of Traefik's middlewares in Pangolin mode.
const runtimeReadTimeout = 5 * time.Second

// SetRuntime has a Pangolin fetcher also read the plugin middlewares Traefik
// runs, from a fetcher for Traefik's API. A nil runtime reads Pangolin alone.
func (f *PluginFetcher) SetRuntime(runtime *PluginFetcher) {
	f.runtime = runtime
}

// NewPluginFetcher creates a new plugin fetcher
func NewPluginFetcher(config models.DataSourceConfig) *PluginFetcher {
	// The source's own client, so skip_tls_verify is honoured here as it is
	// by the other readers of the same source.
	httpClient := ClientFor(config)

	return &PluginFetcher{
		config:      config,
		httpClient:  httpClient,
		minInterval: 5 * time.Second,
	}
}

// FetchPlugins fetches all plugin information from Traefik API
func (f *PluginFetcher) FetchPlugins(ctx context.Context) ([]models.PluginResponse, error) {
	result, err, _ := f.singleflight.Do("fetch-plugins", func() (interface{}, error) {
		return f.fetchPluginsInternal(ctx)
	})

	if err != nil {
		return nil, err
	}

	return result.([]models.PluginResponse), nil
}

// fetchPluginsInternal performs the actual fetch
func (f *PluginFetcher) fetchPluginsInternal(ctx context.Context) ([]models.PluginResponse, error) {
	// Check rate limiting
	f.lastFetchMu.RLock()
	timeSinceLastFetch := time.Since(f.lastFetch)
	f.lastFetchMu.RUnlock()

	if timeSinceLastFetch < f.minInterval {
		f.cachedPluginsMu.RLock()
		cached := f.cachedPlugins
		f.cachedPluginsMu.RUnlock()
		if cached != nil {
			return cached, nil
		}
	}

	// The middlewares are where the plugins are found, so without them there
	// is no answer. Reporting an empty list instead would tell the caller no
	// plugin is in use, and stop it falling back to the local configuration.
	middlewares, err := f.fetchMiddlewares(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch middlewares for plugin detection: %w", err)
	}

	// Get overview for plugin status. Only Traefik has one to ask.
	var overview *models.TraefikPluginOverview
	if f.ReportsLoaded() {
		overview, err = f.fetchOverview(ctx)
		if err != nil {
			slog.Debug("traefik overview not read; plugin load status is left unknown", slog.String("error", err.Error()))
		}
	}

	// Build plugin responses from middleware data
	plugins := f.buildPluginResponses(middlewares, overview)
	if f.runtime != nil {
		// The default Traefik address may name no Traefik at all, so the
		// read is bounded and the list goes out with Pangolin's usage alone.
		runtimeCtx, cancel := context.WithTimeout(ctx, runtimeReadTimeout)
		running, err := f.runtime.FetchPlugins(runtimeCtx)
		cancel()
		if err != nil {
			slog.Debug("Traefik's middlewares not read; plugin usage is what Pangolin serves", slog.String("error", err.Error()))
		} else {
			plugins = mergeRuntimeUsage(plugins, running)
		}
	}

	// Update cache
	f.cachedPluginsMu.Lock()
	f.cachedPlugins = plugins
	f.cachedPluginsMu.Unlock()

	f.lastFetchMu.Lock()
	f.lastFetch = time.Now()
	f.lastFetchMu.Unlock()

	slog.Debug("plugins read from traefik", slog.Int("plugins", len(plugins)))
	return plugins, nil
}

// ReportsLoaded is whether the source says which plugins Traefik loaded.
// Traefik's API does; Pangolin only serves the configuration Traefik reads,
// so a plugin it names is known to be referenced, not to be loaded.
func (f *PluginFetcher) ReportsLoaded() bool {
	return f.config.Type != models.PangolinAPI
}

// fetchMiddlewares reads the middlewares plugins are found in: Traefik's
// runtime middlewares from its API, or the middlewares in the configuration
// Pangolin serves. Pangolin has no /api/http/middlewares, so asking it for
// one only ever failed and left the plugins to the static configuration.
func (f *PluginFetcher) fetchMiddlewares(ctx context.Context) ([]models.TraefikMiddleware, error) {
	if f.config.Type == models.PangolinAPI {
		return NewPangolinFetcher(f.config).GetTraefikMiddlewares(ctx)
	}

	// Every page: Traefik answers 100 entries a page, and a plugin
	// middleware after the first hundred would read as unused.
	traefik := NewTraefikFetcher(f.config)
	traefik.httpClient = f.httpClient
	body, err := traefik.fetchAllPages(ctx, strings.TrimSuffix(f.config.URL, "/")+"/api/http/middlewares")
	if err != nil {
		return nil, err
	}

	// Try to decode as array or map
	decoded, err := DecodeArrayOrMap[traefikAPIMiddleware](body, func(m *traefikAPIMiddleware, name string) {
		m.Name = name
	})
	if err != nil {
		return nil, err
	}
	middlewares := make([]models.TraefikMiddleware, 0, len(decoded))
	for _, mw := range decoded {
		middlewares = append(middlewares, mw.middleware())
	}
	return middlewares, nil
}

// traefikAPIMiddleware is a middleware as Traefik's API reports it. Traefik
// puts a plugin middleware's settings under "plugin", beside the other
// fields, and reports the plugin's own name as its type, so a plugin
// middleware has no "config" and no type of "plugin" at all.
type traefikAPIMiddleware struct {
	models.TraefikMiddleware
	Plugin map[string]interface{} `json:"plugin,omitempty"`
}

// middleware is m with a plugin's settings where the plugin detection reads
// them, under Config["plugin"].
func (m traefikAPIMiddleware) middleware() models.TraefikMiddleware {
	mw := m.TraefikMiddleware
	if len(m.Plugin) == 0 {
		return mw
	}
	config := make(map[string]interface{}, len(mw.Config)+1)
	for key, value := range mw.Config {
		config[key] = value
	}
	if _, set := config["plugin"]; !set {
		config["plugin"] = m.Plugin
	}
	mw.Config = config
	return mw
}

// fetchOverview fetches Traefik overview for plugin status
func (f *PluginFetcher) fetchOverview(ctx context.Context) (*models.TraefikPluginOverview, error) {
	url := f.config.URL + "/api/overview"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	applyDataSourceCredentials(req, f.config)

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	body, err := readUpstreamBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	var overview models.TraefikPluginOverview
	if err := json.Unmarshal(body, &overview); err != nil {
		return nil, fmt.Errorf("failed to parse overview: %w", err)
	}

	return &overview, nil
}

// buildPluginResponses builds plugin responses from middleware and overview data
func (f *PluginFetcher) buildPluginResponses(middlewares []models.TraefikMiddleware, overview *models.TraefikPluginOverview) []models.PluginResponse {
	// Map to track unique plugins and their usage
	pluginMap := make(map[string]*models.PluginResponse)

	// running names the plugins at least one middleware of which Traefik
	// reports as working, or that a source without a status names.
	running := map[string]bool{}
	runs := func(mw models.TraefikMiddleware) bool { return mw.Status == "" || mw.Status == "enabled" }

	// Extract plugins from middlewares - if a middleware references a plugin, it's running
	for _, mw := range middlewares {
		// Check if this middleware is a plugin type
		if mw.Type != "plugin" && !isPluginMiddleware(mw) {
			continue
		}

		pluginName := extractPluginName(mw)
		if pluginName == "" {
			continue
		}

		// Get or create plugin entry
		plugin, exists := pluginMap[pluginName]
		if !exists {
			plugin = &models.PluginResponse{
				Name:        pluginName,
				ModuleName:  extractModuleName(mw, pluginName),
				Version:     extractVersion(mw),
				Type:        "middleware",
				Provider:    mw.Provider,
				Status:      f.inUseStatus(),
				IsInstalled: true,
				UsageCount:  0,
				UsedBy:      []string{},
			}
			pluginMap[pluginName] = plugin
		}

		// Track usage
		plugin.UsageCount++
		plugin.UsedBy = append(plugin.UsedBy, mw.Name)
		if runs(mw) {
			running[pluginName] = true
		}
	}

	// Also scan middlewares for plugin provider patterns (e.g., "plugin-badger@file")
	// These indicate the plugin is loaded and registered
	for _, mw := range middlewares {
		// Check if middleware name indicates it's a plugin middleware
		if strings.Contains(mw.Name, "plugin-") || strings.Contains(mw.Provider, "plugin") {
			// Extract plugin name from middleware name
			pluginName := extractPluginNameFromMiddlewareName(mw.Name)
			if pluginName != "" && pluginMap[pluginName] == nil {
				if runs(mw) {
					running[pluginName] = true
				}
				pluginMap[pluginName] = &models.PluginResponse{
					Name:        pluginName,
					ModuleName:  pluginName,
					Type:        "middleware",
					Provider:    mw.Provider,
					Status:      f.inUseStatus(),
					IsInstalled: true,
					UsageCount:  1,
					UsedBy:      []string{mw.Name},
				}
			}
		}
	}

	// Update status from overview if available
	if overview != nil {
		for _, name := range overview.Plugins.Enabled {
			if plugin, ok := pluginMap[name]; ok {
				plugin.Status = "enabled"
			} else {
				// Plugin is enabled but not used in any middleware
				pluginMap[name] = &models.PluginResponse{
					Name:        name,
					ModuleName:  name,
					Type:        "middleware",
					Status:      "enabled",
					IsInstalled: true,
					UsageCount:  0,
					UsedBy:      []string{},
				}
			}
		}

		for _, name := range overview.Plugins.Disabled {
			if plugin, ok := pluginMap[name]; ok {
				plugin.Status = "disabled"
			} else {
				pluginMap[name] = &models.PluginResponse{
					Name:        name,
					ModuleName:  name,
					Type:        "middleware",
					Status:      "disabled",
					IsInstalled: true,
					UsageCount:  0,
					UsedBy:      []string{},
				}
			}
		}

		for _, name := range overview.Plugins.WithErrors {
			if plugin, ok := pluginMap[name]; ok {
				plugin.Status = "error"
			} else {
				pluginMap[name] = &models.PluginResponse{
					Name:        name,
					ModuleName:  name,
					Type:        "middleware",
					Status:      "error",
					IsInstalled: true,
					UsageCount:  0,
					UsedBy:      []string{},
				}
			}
		}
	}

	// A plugin whose every middleware Traefik reports as not working is not
	// shown as enabled, even where the overview lists the plugin as loaded:
	// nothing that uses it runs. Its usage is still counted.
	for name, plugin := range pluginMap {
		if plugin.Status == "enabled" && plugin.UsageCount > 0 && !running[name] {
			plugin.Status = "error"
		}
	}

	// Convert map to slice
	plugins := make([]models.PluginResponse, 0, len(pluginMap))
	for _, name := range slices.Sorted(maps.Keys(pluginMap)) {
		plugins = append(plugins, *pluginMap[name])
	}

	return plugins
}

// mergeRuntimeUsage adds what Traefik runs to the plugins Pangolin serves.
// Pangolin names its middlewares without a provider, and Traefik runs them
// as name@http, so each is counted once under the name Traefik gives it.
// A plugin Traefik reports takes Traefik's status, which says it loaded.
func mergeRuntimeUsage(served, running []models.PluginResponse) []models.PluginResponse {
	byName := make(map[string]*models.PluginResponse, len(served)+len(running))
	for _, plugin := range served {
		plugin.UsedBy = qualifyServed(plugin.UsedBy)
		byName[plugin.Name] = &plugin
	}
	for _, plugin := range running {
		merged, ok := byName[plugin.Name]
		if !ok {
			plugin.UsedBy = slices.Clone(plugin.UsedBy)
			byName[plugin.Name] = &plugin
			merged = &plugin
		} else {
			merged.Status = plugin.Status
			merged.UsedBy = append(merged.UsedBy, plugin.UsedBy...)
			if merged.Version == "" {
				merged.Version = plugin.Version
			}
		}
		slices.Sort(merged.UsedBy)
		merged.UsedBy = slices.Compact(merged.UsedBy)
	}
	out := make([]models.PluginResponse, 0, len(byName))
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		plugin := byName[name]
		if plugin.UsedBy == nil {
			plugin.UsedBy = []string{}
		}
		plugin.UsageCount = len(plugin.UsedBy)
		out = append(out, *plugin)
	}
	return out
}

// qualifyServed names Pangolin's middlewares as Traefik runs them, from the
// HTTP provider Middleware Manager serves them through.
func qualifyServed(names []string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if !strings.Contains(name, "@") {
			name += "@http"
		}
		out = append(out, name)
	}
	return out
}

// inUseStatus is the status of a plugin a middleware uses. Traefik only
// reports a middleware whose plugin it loaded, so there it is enabled.
// Pangolin only names the plugin in the configuration it serves.
func (f *PluginFetcher) inUseStatus() string {
	if f.ReportsLoaded() {
		return "enabled"
	}
	return "referenced"
}

// extractPluginNameFromMiddlewareName extracts plugin name from middleware naming patterns
func extractPluginNameFromMiddlewareName(name string) string {
	// Handle patterns like "plugin-badger@file" or "badger-middleware@file"
	name = strings.TrimPrefix(name, "plugin-")
	if idx := strings.Index(name, "@"); idx != -1 {
		name = name[:idx]
	}
	name = strings.TrimSuffix(name, "-middleware")
	return name
}

// isPluginMiddleware checks if a middleware is plugin-based
func isPluginMiddleware(mw models.TraefikMiddleware) bool {
	// Check if config contains a "plugin" key
	if mw.Config != nil {
		if _, ok := mw.Config["plugin"]; ok {
			return true
		}
	}

	// Check if type indicates plugin
	if strings.Contains(strings.ToLower(mw.Type), "plugin") {
		return true
	}

	return false
}

// extractPluginName extracts the plugin name from a middleware
func extractPluginName(mw models.TraefikMiddleware) string {
	if mw.Config != nil {
		// Check for plugin config structure: {"plugin": {"pluginName": {...}}}
		if pluginConfig, ok := mw.Config["plugin"].(map[string]interface{}); ok {
			// A middleware names one plugin; should it name more, the first
			// by name is taken so the answer does not change between reads.
			for _, name := range slices.Sorted(maps.Keys(pluginConfig)) {
				return name
			}
		}
	}

	// Try to extract from middleware name (e.g., "badger@file" -> "badger")
	name := mw.Name
	if idx := strings.Index(name, "@"); idx != -1 {
		name = name[:idx]
	}

	// Remove common suffixes
	name = strings.TrimSuffix(name, "-middleware")
	name = strings.TrimSuffix(name, "-plugin")

	return name
}

// extractModuleName extracts the module name from middleware config
func extractModuleName(mw models.TraefikMiddleware, fallback string) string {
	if mw.Config != nil {
		if pluginConfig, ok := mw.Config["plugin"].(map[string]interface{}); ok {
			for _, key := range slices.Sorted(maps.Keys(pluginConfig)) {
				if configMap, ok := pluginConfig[key].(map[string]interface{}); ok {
					if moduleName, ok := configMap["moduleName"].(string); ok {
						return moduleName
					}
				}
			}
		}
	}
	return fallback
}

// extractVersion extracts version from middleware config
func extractVersion(mw models.TraefikMiddleware) string {
	if mw.Config != nil {
		if pluginConfig, ok := mw.Config["plugin"].(map[string]interface{}); ok {
			for _, key := range slices.Sorted(maps.Keys(pluginConfig)) {
				if configMap, ok := pluginConfig[key].(map[string]interface{}); ok {
					if version, ok := configMap["version"].(string); ok {
						return version
					}
				}
			}
		}
	}
	return ""
}

// InvalidateCache clears the cached plugins
func (f *PluginFetcher) InvalidateCache() {
	f.cachedPluginsMu.Lock()
	f.cachedPlugins = nil
	f.cachedPluginsMu.Unlock()
}
