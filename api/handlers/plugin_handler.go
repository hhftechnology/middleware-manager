package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// PluginHandler handles plugin-related requests
type PluginHandler struct {
	DB                      *sql.DB
	TraefikStaticConfigPath string
	ConfigManager           *services.ConfigManager

	// staticMu guards TraefikStaticConfigPath and is held across each read,
	// edit and write of the file it names, so two changes made at once cannot
	// both start from the same file and lose one of them.
	staticMu sync.Mutex

	// fetcherMu guards pluginFetcher, which the first requests build lazily
	// and may build at the same time.
	fetcherMu     sync.Mutex
	pluginFetcher *services.PluginFetcher
	// fetcherFor is the data source settings pluginFetcher was built from,
	// so a change in Settings, to either source, builds it again.
	fetcherFor fetcherSettings

	// reads keeps a source that stays unreadable from writing the same
	// warning each time the plugins screen is opened.
	reads logging.Failures

	// catalogueURL is where GetPluginCatalogue reads the public catalogue.
	catalogueURL string

	// catalogueCache keeps the catalogue between requests.
	catalogueCache catalogueCache

	// pluginsStorage is Traefik's plugins-storage folder, when it is mounted
	// here, read for the plugins Traefik set up at its last start.
	pluginsStorage string

	// staticConfigRoot is the directory the operator configured, and the only
	// directory this handler will read or write a static configuration in.
	//
	// The path can be changed through the API, and the handler writes YAML to
	// it. With no authentication in front of that, an unconstrained path means
	// anyone who can reach the port can have this process overwrite any file
	// it may write: a crontab, an authorized_keys file, another service's
	// configuration. Fixing the directory at startup keeps the feature, which
	// is pointing at a different static configuration in the mounted
	// directory, and removes the arbitrary write.
	staticConfigRoot string
}

// SetCatalogueURL points GetPluginCatalogue at url instead of the public
// Traefik catalogue, for a mirror or an installation without internet access.
func (h *PluginHandler) SetCatalogueURL(url string) {
	h.catalogueCache.mu.Lock()
	defer h.catalogueCache.mu.Unlock()
	h.catalogueURL = url
	h.catalogueCache.plugins = nil
	h.catalogueCache.retryAt, h.catalogueCache.lastErr = time.Time{}, nil
}

// NewPluginHandler creates a new plugin handler
func NewPluginHandler(db *sql.DB, traefikStaticConfigPath string, configManager *services.ConfigManager) *PluginHandler {
	handler := &PluginHandler{
		DB:                      db,
		TraefikStaticConfigPath: traefikStaticConfigPath,
		ConfigManager:           configManager,
		staticConfigRoot:        staticConfigRootFor(traefikStaticConfigPath),
		catalogueURL:            services.PluginCatalogueURL,
	}

	// Initialize plugin fetcher with data source config
	if configManager != nil {
		dsConfig, err := configManager.GetActiveDataSourceConfig()
		if err == nil && dsConfig.Type == models.TraefikAPI {
			handler.pluginFetcher = services.NewPluginFetcher(dsConfig)
			handler.fetcherFor = fetcherSettings{active: dsConfig}
		}
	}

	return handler
}

// RefreshPluginFetcher refreshes the plugin fetcher with current config
func (h *PluginHandler) RefreshPluginFetcher() error {
	if h.ConfigManager == nil {
		return fmt.Errorf("config manager not initialized")
	}

	dsConfig, err := h.ConfigManager.GetActiveDataSourceConfig()
	if err != nil {
		return fmt.Errorf("failed to get data source config: %w", err)
	}

	settings := h.fetcherSettings(dsConfig)
	h.fetcherMu.Lock()
	defer h.fetcherMu.Unlock()
	h.pluginFetcher = newFetcherFor(settings)
	h.fetcherFor = settings
	return nil
}

// fetcherSettings is what a plugin fetcher is built from: the active data
// source and, with Pangolin active, the Traefik source read beside it.
type fetcherSettings struct {
	active  models.DataSourceConfig
	runtime models.DataSourceConfig
}

// fetcherSettings reads the Traefik source to use beside an active Pangolin.
func (h *PluginHandler) fetcherSettings(active models.DataSourceConfig) fetcherSettings {
	settings := fetcherSettings{active: active}
	if active.Type == models.PangolinAPI {
		if traefik, ok := h.ConfigManager.GetDataSources()["traefik"]; ok && traefik.Type == models.TraefikAPI && traefik.URL != "" {
			settings.runtime = traefik
		}
	}
	return settings
}

// newFetcherFor builds the fetcher for settings. Either source can report
// plugins: Traefik from its API, Pangolin from the configuration it serves.
// Pangolin serves only its own middlewares; Traefik's API, where one is set,
// also reports those from Traefik's other providers, such as a CrowdSec
// middleware a file provider defines for an entry point.
func newFetcherFor(settings fetcherSettings) *services.PluginFetcher {
	fetcher := services.NewPluginFetcher(settings.active)
	if settings.runtime.URL != "" {
		fetcher.SetRuntime(services.NewPluginFetcher(settings.runtime))
	}
	return fetcher
}

// currentFetcher is the plugin fetcher in use, or nil when there is none.
func (h *PluginHandler) currentFetcher() *services.PluginFetcher {
	h.fetcherMu.Lock()
	defer h.fetcherMu.Unlock()
	return h.pluginFetcher
}

// fetcherCurrent is whether there is a fetcher built from the data source
// settings as they are now. A source changed in Settings since, such as a
// Traefik address added after the first plugin list, needs a new one. With no
// settings to compare, the fetcher there is kept.
func (h *PluginHandler) fetcherCurrent() bool {
	current := h.currentFetcher()
	if current == nil || h.ConfigManager == nil {
		return current != nil
	}
	active, err := h.ConfigManager.GetActiveDataSourceConfig()
	if err != nil {
		return true
	}
	want := h.fetcherSettings(active)
	h.fetcherMu.Lock()
	defer h.fetcherMu.Unlock()
	return h.fetcherFor == want
}

// invalidateFetcher drops the fetcher's cached plugins after a change.
func (h *PluginHandler) invalidateFetcher() {
	if fetcher := h.currentFetcher(); fetcher != nil {
		fetcher.InvalidateCache()
	}
}

// GetPlugins fetches plugins from Traefik API
func (h *PluginHandler) GetPlugins(w http.ResponseWriter, r *http.Request) {
	// Refresh fetcher if needed
	h.ensureFetcher(r.Context())

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	httpjson.Write(w, http.StatusOK, h.knownPlugins(ctx).plugins)
}

// ensureFetcher builds the plugin fetcher for the active data source if there
// is none yet. Without one, the plugins come from the Traefik static
// configuration alone.
func (h *PluginHandler) ensureFetcher(ctx context.Context) {
	if h.fetcherCurrent() {
		return
	}
	if err := h.RefreshPluginFetcher(); err != nil {
		slog.Log(ctx, h.reads.Failed("fetcher", err), "the plugin list could not be read from the active data source, so only the Traefik static configuration is used; check the data source settings", "error", err)
		return
	}
	h.reads.Succeeded("fetcher")
}

// pluginInventory is what knownPlugins found, and whether it could read the
// static configuration, without which the list may leave plugins out.
type pluginInventory struct {
	plugins []models.PluginResponse
	// staticRead is whether the static configuration was found and read. A
	// list made without it can miss every plugin added there by hand.
	staticRead bool
	// static is the plugins section of the static configuration as read,
	// nil when it could not be read.
	static map[string]map[string]interface{}
}

// knownPlugins is every plugin the active source reports, marked with what
// the Traefik static configuration installs. A source that cannot report
// plugins, as a Pangolin source never can, leaves the static configuration as
// the only answer.
func (h *PluginHandler) knownPlugins(ctx context.Context) pluginInventory {
	fetcher := h.currentFetcher()
	var plugins []models.PluginResponse
	if fetcher != nil {
		fetched, err := fetcher.FetchPlugins(ctx)
		if err != nil {
			slog.Log(ctx, h.reads.Failed("source", err), "the plugins could not be read from the active data source, so only the Traefik static configuration is used; check that the data source is reachable", "error", err)
			plugins = h.getPluginsFromLocalConfig()
		} else {
			h.reads.Succeeded("source")
			// The fetcher hands every caller the same cached slice; the
			// merges below change its entries, so each request gets its own.
			plugins = slices.Clone(fetched)
		}
	} else {
		plugins = h.getPluginsFromLocalConfig()
	}

	staticState := h.currentStaticState()
	if staticState.Status == staticMissing {
		slog.Log(ctx, h.reads.Failed("static-file", staticState.Err), "the Traefik static configuration is neither at the configured path nor under a usual name beside it, so plugins added to it by hand cannot be listed; mount the file Traefik reads and point TRAEFIK_STATIC_CONFIG_PATH at it", "file", staticState.Configured)
	} else {
		h.reads.Succeeded("static-file")
	}

	inventory := pluginInventory{}
	// Whether the file was there comes from the same read as its plugins:
	// one removed after the status above was taken reads as missing here.
	localPlugins, found, err := h.readStaticPlugins()
	if err != nil {
		slog.Log(ctx, h.reads.Failed("static", err), "the Traefik static configuration could not be read, so installed plugins are not marked; check the static configuration path in the plugins screen", "error", err)
	} else {
		h.reads.Succeeded("static")
		plugins = h.mergeWithLocalConfig(plugins, localPlugins, fetcher)
		inventory.staticRead = found
		if found {
			inventory.static = localPlugins
		}
	}

	state, err := h.readPluginState()
	switch {
	case err != nil && pluginStateMissing(err):
		slog.DebugContext(ctx, "Traefik has recorded no plugins in its plugins storage yet", "folder", h.pluginsStorage)
	case err != nil:
		slog.Log(ctx, h.reads.Failed("storage", err), "Traefik's plugins storage could not be read, so plugins it set up are only listed from the static configuration; check TRAEFIK_PLUGINS_STORAGE_PATH and that the folder is readable", "error", err)
	default:
		h.reads.Succeeded("storage")
		// With the static configuration read, it is the list: Traefik keeps
		// its state file after the last plugin is removed, so a plugin only
		// the state names may be one Traefik no longer loads.
		plugins = mergePluginState(plugins, state, !inventory.staticRead)
	}
	inventory.plugins = plugins
	return inventory
}

// getPluginsFromLocalConfig reads plugins from local Traefik static config
func (h *PluginHandler) getPluginsFromLocalConfig() []models.PluginResponse {
	plugins := []models.PluginResponse{}

	localPlugins, err := h.getLocalInstalledPlugins()
	if err != nil {
		return plugins
	}

	for _, key := range slices.Sorted(maps.Keys(localPlugins)) {
		config := localPlugins[key]
		plugin := models.PluginResponse{
			Name:        key,
			Type:        "middleware",
			Status:      "configured",
			IsInstalled: true,
			Local:       isLocalPlugin(config),
		}

		if moduleName, ok := config["moduleName"].(string); ok {
			plugin.ModuleName = moduleName
		} else {
			plugin.ModuleName = key
		}

		if version, ok := config["version"].(string); ok {
			plugin.Version = version
			plugin.InstalledVersion = version
		}

		plugins = append(plugins, plugin)
	}

	return plugins
}

// mergeWithLocalConfig merges API plugins with local config info. Entries
// are changed through their index: appending a plugin only the static
// configuration names can move the slice, and a pointer taken before that
// would write to the old array.
func (h *PluginHandler) mergeWithLocalConfig(apiPlugins []models.PluginResponse, localPlugins map[string]map[string]interface{}, fetcher *services.PluginFetcher) []models.PluginResponse {
	byName := make(map[string]int, len(apiPlugins))
	for i := range apiPlugins {
		byName[apiPlugins[i].Name] = i
	}

	// Also track which plugins are confirmed enabled (from API with status=enabled)
	enabledPlugins := make(map[string]bool)
	for _, plugin := range apiPlugins {
		if plugin.Status == "enabled" {
			enabledPlugins[plugin.Name] = true
		}
	}

	reportsLoaded := fetcher == nil || fetcher.ReportsLoaded()

	for _, key := range slices.Sorted(maps.Keys(localPlugins)) {
		localConfig := localPlugins[key]
		if i, exists := byName[key]; exists {
			plugin := apiPlugins[i]
			plugin.IsInstalled = true
			plugin.Local = isLocalPlugin(localConfig)
			// A middleware names its plugin by key only; the module and
			// version are the static configuration's.
			if moduleName, ok := localConfig["moduleName"].(string); ok && moduleName != "" {
				plugin.ModuleName = moduleName
			}
			if version, ok := localConfig["version"].(string); ok {
				plugin.InstalledVersion = version
				if plugin.Version == "" {
					plugin.Version = version
				}
			}
			// Pangolin cannot say whether Traefik loaded a plugin, but
			// Traefik's API, read beside it, can: what it reports stands.
			if !reportsLoaded && (plugin.Status == "referenced" || plugin.Status == "") {
				plugin.Status = "configured"
			}
			apiPlugins[i] = plugin
			continue
		}

		newPlugin := models.PluginResponse{
			Name:        key,
			Type:        "middleware",
			IsInstalled: true,
			Local:       isLocalPlugin(localConfig),
		}
		switch {
		case !reportsLoaded:
			// The source cannot say whether Traefik loaded it.
			newPlugin.Status = "configured"
		case enabledPlugins[key]:
			newPlugin.Status = "enabled"
		default:
			// Configured but not detected as loaded: it needs a restart.
			newPlugin.Status = "not_loaded"
		}
		if moduleName, ok := localConfig["moduleName"].(string); ok {
			newPlugin.ModuleName = moduleName
		} else {
			newPlugin.ModuleName = key
		}
		if version, ok := localConfig["version"].(string); ok {
			newPlugin.Version = version
			newPlugin.InstalledVersion = version
		}
		apiPlugins = append(apiPlugins, newPlugin)
	}

	return apiPlugins
}

// getLocalInstalledPlugins reads the Traefik static config and returns installed plugins
func (h *PluginHandler) getLocalInstalledPlugins() (map[string]map[string]interface{}, error) {
	plugins, _, err := h.readStaticPlugins()
	return plugins, err
}

// readStaticPlugins is getLocalInstalledPlugins, and whether the file was
// there to read. A missing file is no error and lists no plugins, so found
// is what tells an empty file apart from no file.
func (h *PluginHandler) readStaticPlugins() (map[string]map[string]interface{}, bool, error) {
	h.staticMu.Lock()
	defer h.staticMu.Unlock()
	if h.TraefikStaticConfigPath == "" {
		return nil, false, errors.New("static configuration path for Traefik is not set")
	}

	cleanPath := h.staticPath()

	config, err := h.readTraefikStaticConfig(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			return make(map[string]map[string]interface{}), false, nil
		}
		return nil, false, fmt.Errorf("reading traefik static config: %w", err)
	}

	installedPlugins := make(map[string]map[string]interface{})
	if experimentalSection, ok := config["experimental"].(map[string]interface{}); ok {
		if pluginsConfig, ok := experimentalSection["plugins"].(map[string]interface{}); ok {
			for key, pluginData := range pluginsConfig {
				if pluginEntry, okData := pluginData.(map[string]interface{}); okData {
					installedPlugins[key] = pluginEntry
				}
			}
		}
		// Plugins Traefik loads from its own disk (experimental.localPlugins)
		// are installed too. They are marked so the list can show them as
		// local: the manager never adds or removes them, as they are not
		// fetched from the plugin registry. A key in both sections is the
		// registry entry, which is the one the manager can change.
		if localConfig, ok := experimentalSection["localPlugins"].(map[string]interface{}); ok {
			for key, pluginData := range localConfig {
				pluginEntry, okData := pluginData.(map[string]interface{})
				if _, taken := installedPlugins[key]; !okData || taken {
					continue
				}
				entry := make(map[string]interface{}, len(pluginEntry)+1)
				for field, value := range pluginEntry {
					entry[field] = value
				}
				entry[localPluginMarker] = true
				installedPlugins[key] = entry
			}
		}
	}

	return installedPlugins, true, nil
}

// localPluginMarker flags an entry read from experimental.localPlugins. It is
// not a Traefik field, so it never reaches a file: the entries it marks are
// only read, never written back.
const localPluginMarker = "__local"

func isLocalPlugin(entry map[string]interface{}) bool {
	local, _ := entry[localPluginMarker].(bool)
	return local
}

// configuredAs reports whether the static configuration loads moduleName,
// under its own module name or, for an entry that names none, under the key
// a new install would use.
func configuredAs(installed map[string]map[string]interface{}, moduleName string) bool {
	plugins := make(map[string]interface{}, len(installed))
	for key, entry := range installed {
		plugins[key] = entry
	}
	if _, found := configuredPluginKey(plugins, moduleName); found {
		return true
	}
	entry, found := installed[getPluginKey(moduleName)]
	named, _ := entry["moduleName"].(string)
	return found && named == ""
}

// GetPluginUsage returns usage information for a specific plugin
func (h *PluginHandler) GetPluginUsage(w http.ResponseWriter, r *http.Request) {
	pluginName, ok := validParam(w, r, "name", "The plugin name")
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	h.ensureFetcher(r.Context())

	for _, plugin := range h.knownPlugins(ctx).plugins {
		if plugin.Name == pluginName {
			httpjson.Write(w, http.StatusOK, map[string]interface{}{
				"name":       plugin.Name,
				"usageCount": plugin.UsageCount,
				"usedBy":     plugin.UsedBy,
				"status":     plugin.Status,
			})
			return
		}
	}

	ResponseWithError(w, r, http.StatusNotFound, fmt.Sprintf("Plugin '%s' not found", pluginName))
}

// GetPluginCatalogue fetches the full plugin catalogue from plugins.traefik.io
func (h *PluginHandler) GetPluginCatalogue(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	plugins, _, err := h.catalogue(ctx)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The plugin catalogue could not be fetched.", fmt.Errorf("fetching plugin catalogue: %w", err))
		return
	}

	// Also get installed plugins to mark them
	installedPlugins, _ := h.getLocalInstalledPlugins()

	// Mark installed plugins in the catalogue
	result := make([]map[string]interface{}, len(plugins))
	for i, plugin := range plugins {
		entry := map[string]interface{}{
			"id":            plugin.ID,
			"name":          plugin.Name,
			"displayName":   plugin.DisplayName,
			"author":        plugin.Author,
			"type":          plugin.Type,
			"import":        plugin.Import,
			"summary":       plugin.Summary,
			"iconUrl":       plugin.IconURL,
			"bannerUrl":     plugin.BannerURL,
			"latestVersion": plugin.LatestVersion,
			"versions":      plugin.Versions,
			"stars":         plugin.Stars,
			"snippet":       plugin.Snippet,
			"isInstalled":   false,
		}
		if configuredAs(installedPlugins, plugin.Import) {
			entry["isInstalled"] = true
		}
		// Mutual TLS supports one mtlswhitelist build. The original is offered
		// only as a way to install HHF Technology's in its place.
		switch {
		case strings.EqualFold(moduleOf(plugin.Import), services.OriginalMTLSPluginModule):
			entry["replacedBy"] = services.RevocationPluginModule
			entry["replacedByVersion"] = services.RevocationPluginVersion
		case strings.EqualFold(moduleOf(plugin.Import), services.RevocationPluginModule):
			entry["recommended"] = true
		}

		result[i] = entry
	}

	httpjson.Write(w, http.StatusOK, result)
}
