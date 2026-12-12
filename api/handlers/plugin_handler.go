package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
	"github.com/hhftechnology/middleware-manager/util"
	"gopkg.in/yaml.v3"
)

// PluginHandler handles plugin-related requests
type PluginHandler struct {
	DB                      *sql.DB
	TraefikStaticConfigPath string
	ConfigManager           *services.ConfigManager
	pluginFetcher           *services.PluginFetcher

	// catalogueURL is where GetPluginCatalogue reads the public catalogue.
	catalogueURL string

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

// staticConfigExtensions are the formats Traefik reads a static configuration
// from. Containment alone would still allow a caller to overwrite any file in
// the configured directory, so the name has to look like a configuration file
// as well.
var staticConfigExtensions = []string{".yml", ".yaml", ".toml"}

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

	// Either source can report plugins: Traefik from its API, Pangolin from
	// the configuration it serves.
	h.pluginFetcher = services.NewPluginFetcher(dsConfig)
	return nil
}

// GetPlugins fetches plugins from Traefik API
func (h *PluginHandler) GetPlugins(w http.ResponseWriter, r *http.Request) {
	// Refresh fetcher if needed
	if h.pluginFetcher == nil {
		if err := h.RefreshPluginFetcher(); err != nil {
			log.Printf("Warning: Failed to refresh plugin fetcher: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	var plugins []models.PluginResponse

	// Try to fetch from Traefik API
	if h.pluginFetcher != nil {
		var err error
		plugins, err = h.pluginFetcher.FetchPlugins(ctx)
		if err != nil {
			log.Printf("Error fetching plugins from Traefik API: %v", err)
			// Fall back to local config check
			plugins = h.getPluginsFromLocalConfig()
		}
	} else {
		// No fetcher available, check local config
		plugins = h.getPluginsFromLocalConfig()
	}

	// Merge with local config to get installation status
	localPlugins, err := h.getLocalInstalledPlugins()
	if err != nil {
		log.Printf("Warning: Could not read local Traefik config: %v", err)
	} else {
		plugins = h.mergeWithLocalConfig(plugins, localPlugins)
	}

	httpjson.Write(w, http.StatusOK, plugins)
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

// mergeWithLocalConfig merges API plugins with local config info
func (h *PluginHandler) mergeWithLocalConfig(apiPlugins []models.PluginResponse, localPlugins map[string]map[string]interface{}) []models.PluginResponse {
	// Create a map for quick lookup by name
	apiPluginMap := make(map[string]*models.PluginResponse)
	for i := range apiPlugins {
		apiPluginMap[apiPlugins[i].Name] = &apiPlugins[i]
	}

	// Also track which plugins are confirmed enabled (from API with status=enabled)
	enabledPlugins := make(map[string]bool)
	for _, plugin := range apiPlugins {
		if plugin.Status == "enabled" {
			enabledPlugins[plugin.Name] = true
		}
	}

	// Update API plugins with local config info
	for _, key := range slices.Sorted(maps.Keys(localPlugins)) {
		localConfig := localPlugins[key]
		if plugin, exists := apiPluginMap[key]; exists {
			plugin.IsInstalled = true
			if version, ok := localConfig["version"].(string); ok {
				plugin.InstalledVersion = version
			}
		} else {
			// Plugin exists in local config but not directly in API
			// Check if it might be enabled under a different detection method
			// If plugin is in enabledPlugins map, it's actually running
			newPlugin := models.PluginResponse{
				Name:        key,
				Type:        "middleware",
				IsInstalled: true,
			}

			// Check if this plugin is actually enabled (might be detected via middleware usage)
			if enabledPlugins[key] {
				newPlugin.Status = "enabled"
			} else {
				// Plugin is configured but not detected as loaded - needs restart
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
	}

	return apiPlugins
}

// getLocalInstalledPlugins reads the Traefik static config and returns installed plugins
func (h *PluginHandler) getLocalInstalledPlugins() (map[string]map[string]interface{}, error) {
	if h.TraefikStaticConfigPath == "" {
		return nil, errors.New("static configuration path for Traefik is not set")
	}

	cleanPath := filepath.Clean(h.TraefikStaticConfigPath)

	config, err := h.readTraefikStaticConfig(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			return make(map[string]map[string]interface{}), nil
		}
		return nil, fmt.Errorf("reading traefik static config: %w", err)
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
	}

	return installedPlugins, nil
}

// InstallPluginBody defines the expected request body for installing a plugin
type InstallPluginBody struct {
	ModuleName string `json:"moduleName" binding:"required"`
	Version    string `json:"version,omitempty"`
}

// InstallPlugin adds a plugin to the Traefik static configuration
func (h *PluginHandler) InstallPlugin(w http.ResponseWriter, r *http.Request) {
	var body InstallPluginBody
	if err := httpjson.Decode(r, &body); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	if h.TraefikStaticConfigPath == "" {
		ResponseWithError(w, r, http.StatusInternalServerError, "Traefik static configuration file path is not configured. Please set it in settings.")
		return
	}

	cleanPath := filepath.Clean(h.TraefikStaticConfigPath)

	traefikStaticConfig, err := h.readTraefikStaticConfig(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			traefikStaticConfig = make(map[string]interface{})
			LogInfo(fmt.Sprintf("Traefik static config file not found at %s, will create a new one.", cleanPath))
		} else {
			LogError(fmt.Sprintf("reading traefik static config file %s", cleanPath), err)
			ResponseWithError(w, r, http.StatusInternalServerError, "Failed to read Traefik static configuration file.")
			return
		}
	}

	experimentalSection, ok := traefikStaticConfig["experimental"].(map[string]interface{})
	if !ok {
		if traefikStaticConfig["experimental"] != nil {
			ResponseWithError(w, r, http.StatusInternalServerError, "Traefik static configuration 'experimental' section has an unexpected format.")
			return
		}
		experimentalSection = make(map[string]interface{})
		traefikStaticConfig["experimental"] = experimentalSection
	}

	pluginsConfig, ok := experimentalSection["plugins"].(map[string]interface{})
	if !ok {
		if experimentalSection["plugins"] != nil {
			ResponseWithError(w, r, http.StatusInternalServerError, "Traefik static configuration 'plugins' section has an unexpected format.")
			return
		}
		pluginsConfig = make(map[string]interface{})
		experimentalSection["plugins"] = pluginsConfig
	}

	pluginKey := getPluginKey(body.ModuleName)
	if pluginKey == "" {
		ResponseWithError(w, r, http.StatusBadRequest, "Invalid plugin module name, could not derive a configuration key.")
		return
	}

	pluginEntry := map[string]interface{}{
		"moduleName": body.ModuleName,
	}
	if body.Version != "" {
		pluginEntry["version"] = body.Version
	}
	pluginsConfig[pluginKey] = pluginEntry

	if err := h.writeTraefikStaticConfig(cleanPath, traefikStaticConfig); err != nil {
		LogError("writing traefik static config", err)
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The Traefik static configuration could not be written.", err)
		return
	}

	// Invalidate plugin cache
	if h.pluginFetcher != nil {
		h.pluginFetcher.InvalidateCache()
	}

	log.Printf("Successfully configured plugin '%s' (key: '%s') in %s", body.ModuleName, pluginKey, cleanPath)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message":    fmt.Sprintf("Plugin %s configured. A Traefik restart is required to load the plugin.", body.ModuleName),
		"pluginKey":  pluginKey,
		"moduleName": body.ModuleName,
		"version":    body.Version,
	})
}

// RemovePluginBody defines the expected request body for removing a plugin
type RemovePluginBody struct {
	ModuleName string `json:"moduleName" binding:"required"`
}

// RemovePlugin removes a plugin from the Traefik static configuration
func (h *PluginHandler) RemovePlugin(w http.ResponseWriter, r *http.Request) {
	var body RemovePluginBody
	if err := httpjson.Decode(r, &body); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	if h.TraefikStaticConfigPath == "" {
		ResponseWithError(w, r, http.StatusInternalServerError, "Traefik static configuration file path is not configured.")
		return
	}

	cleanPath := filepath.Clean(h.TraefikStaticConfigPath)

	traefikStaticConfig, err := h.readTraefikStaticConfig(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			// The path is the server's own, so it goes to the log, not to
			// the caller.
			ResponseWithErrorFor(w, r, http.StatusNotFound, "The Traefik static configuration file was not found.", err)
		} else {
			LogError(fmt.Sprintf("reading traefik static config file %s for removal", cleanPath), err)
			ResponseWithError(w, r, http.StatusInternalServerError, "Failed to read Traefik static configuration file.")
		}
		return
	}

	pluginKey := getPluginKey(body.ModuleName)
	pluginRemoved := false

	if experimentalSection, ok := traefikStaticConfig["experimental"].(map[string]interface{}); ok {
		if pluginsConfig, ok := experimentalSection["plugins"].(map[string]interface{}); ok {
			if _, exists := pluginsConfig[pluginKey]; exists {
				delete(pluginsConfig, pluginKey)
				pluginRemoved = true

				if len(pluginsConfig) == 0 {
					delete(experimentalSection, "plugins")
				}
				if len(experimentalSection) == 0 {
					delete(traefikStaticConfig, "experimental")
				}
			}
		}
	}

	if !pluginRemoved {
		LogInfo(fmt.Sprintf("Plugin '%s' (key: '%s') not found in Traefik static configuration.", body.ModuleName, pluginKey))
		ResponseWithError(w, r, http.StatusNotFound, fmt.Sprintf("Plugin '%s' not found in configuration.", body.ModuleName))
		return
	}

	if err := h.writeTraefikStaticConfig(cleanPath, traefikStaticConfig); err != nil {
		LogError("writing traefik static config after removal", err)
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The Traefik static configuration could not be written.", err)
		return
	}

	// Invalidate plugin cache
	if h.pluginFetcher != nil {
		h.pluginFetcher.InvalidateCache()
	}

	log.Printf("Successfully removed plugin '%s' (key: '%s') from %s", body.ModuleName, pluginKey, cleanPath)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message":    fmt.Sprintf("Plugin %s removed. A Traefik restart is required for changes to take effect.", body.ModuleName),
		"pluginKey":  pluginKey,
		"moduleName": body.ModuleName,
	})
}

// GetTraefikStaticConfigPath returns the current Traefik static config path
func (h *PluginHandler) GetTraefikStaticConfigPath(w http.ResponseWriter, r *http.Request) {
	if h.TraefikStaticConfigPath == "" {
		httpjson.Write(w, http.StatusOK, map[string]interface{}{
			"path":    "",
			"message": "Traefik static config path is not currently set.",
		})
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"path": h.TraefikStaticConfigPath})
}

// UpdatePathBody defines the request body for updating config path
type UpdatePathBody struct {
	Path string `json:"path" binding:"required"`
}

// UpdateTraefikStaticConfigPath updates the Traefik static config path
func (h *PluginHandler) UpdateTraefikStaticConfigPath(w http.ResponseWriter, r *http.Request) {
	var body UpdatePathBody
	if err := httpjson.Decode(r, &body); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	cleanPath, err := h.resolveStaticConfigPath(body.Path)
	if err != nil {
		// The reason is deliberately not echoed: it would tell an unauthenticated
		// caller where the configured directory is and which paths exist.
		log.Printf("Rejected static config path %q: %v", body.Path, err)
		ResponseWithError(w, r, http.StatusBadRequest, "Invalid configuration path provided.")
		return
	}

	oldPath := h.TraefikStaticConfigPath
	h.TraefikStaticConfigPath = cleanPath
	log.Printf("Traefik static config path updated from '%s' to: '%s'", oldPath, cleanPath)

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "Traefik static config path updated.",
		"path":    cleanPath,
	})
}

// staticConfigRootFor returns the directory a configured static configuration
// path lives in, which becomes the only directory the handler will use. An
// empty configured path leaves the root empty, and every path check then fails
// closed: with nothing configured there is no directory a caller may write in.
func staticConfigRootFor(configuredPath string) string {
	if strings.TrimSpace(configuredPath) == "" {
		return ""
	}
	return filepath.Dir(filepath.Clean(configuredPath))
}

// resolveStaticConfigPath accepts a caller's path only if it names a
// configuration file inside the configured directory.
func (h *PluginHandler) resolveStaticConfigPath(candidate string) (string, error) {
	resolved, err := util.ContainedPath(h.staticConfigRoot, candidate)
	if err != nil {
		return "", err
	}
	if !util.HasExtension(resolved, staticConfigExtensions...) {
		return "", fmt.Errorf("%q is not a static configuration file", filepath.Base(resolved))
	}
	return resolved, nil
}

// GetPluginUsage returns usage information for a specific plugin
func (h *PluginHandler) GetPluginUsage(w http.ResponseWriter, r *http.Request) {
	pluginName, ok := validParam(w, r, "name", "The plugin name")
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	if h.pluginFetcher == nil {
		if err := h.RefreshPluginFetcher(); err != nil {
			ResponseWithError(w, r, http.StatusInternalServerError, "Failed to initialize plugin fetcher")
			return
		}
	}

	plugins, err := h.pluginFetcher.FetchPlugins(ctx)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The installed plugins could not be read.", err)
		return
	}

	for _, plugin := range plugins {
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

// Helper functions

func (h *PluginHandler) readTraefikStaticConfig(filePath string) (map[string]interface{}, error) {
	yamlFile, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	var config map[string]interface{}
	if err := yaml.Unmarshal(yamlFile, &config); err != nil {
		return nil, fmt.Errorf("failed to parse Traefik static configuration: %w", err)
	}
	return config, nil
}

func (h *PluginHandler) writeTraefikStaticConfig(filePath string, config map[string]interface{}) error {
	// Checked again at the write itself, not only where the path was accepted.
	// Every caller passes h.TraefikStaticConfigPath, which the update endpoint
	// already confines, but this is the function that does the writing and a
	// future caller may not have gone through that endpoint.
	if _, err := h.resolveStaticConfigPath(filePath); err != nil {
		return fmt.Errorf("refusing to write outside the configured directory: %w", err)
	}

	updatedYaml, err := yaml.Marshal(config)
	if err != nil {
		return fmt.Errorf("failed to prepare updated Traefik configuration: %w", err)
	}

	// Create backup
	backupPath := filePath + ".bak." + time.Now().Format("20060102150405")
	if err := copyFile(filePath, backupPath); err != nil {
		LogInfo(fmt.Sprintf("Warning: Could not create backup: %v", err))
	} else {
		LogInfo(fmt.Sprintf("Created backup at %s", backupPath))
	}

	// Write to temp file first
	tempFile := filePath + ".tmp"
	if err := os.WriteFile(tempFile, updatedYaml, 0644); err != nil {
		_ = os.Remove(tempFile)
		return fmt.Errorf("failed to write configuration: %w", err)
	}

	// Atomic rename
	if err := os.Rename(tempFile, filePath); err != nil {
		return fmt.Errorf("failed to finalize configuration: %w", err)
	}

	return nil
}

func getPluginKey(moduleName string) string {
	if moduleName == "" {
		return ""
	}
	parts := strings.Split(moduleName, "/")
	key := strings.Split(parts[len(parts)-1], "@")[0]
	key = strings.TrimSuffix(key, ".git")
	key = strings.TrimSuffix(key, "-plugin")
	return strings.ToLower(key)
}

func copyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("could not open source file %s: %w", src, err)
	}
	defer sourceFile.Close()

	destinationFile, err := os.Create(dst)
	if err != nil {
		return fmt.Errorf("could not create destination file %s: %w", dst, err)
	}
	defer destinationFile.Close()

	_, err = io.Copy(destinationFile, sourceFile)
	if err != nil {
		return fmt.Errorf("could not copy content: %w", err)
	}
	return destinationFile.Sync()
}

func LogInfo(message string) {
	log.Println("INFO:", message)
}

// GetPluginCatalogue fetches the full plugin catalogue from plugins.traefik.io
func (h *PluginHandler) GetPluginCatalogue(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	plugins, err := services.FetchPluginCatalogue(ctx, h.catalogueURL)
	if err != nil {
		log.Printf("Error fetching plugin catalogue: %v", err)
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The plugin catalogue could not be fetched.", err)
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

		// Check if plugin is installed by looking up the module name in local plugins
		pluginKey := getPluginKey(plugin.Import)
		if _, installed := installedPlugins[pluginKey]; installed {
			entry["isInstalled"] = true
		}

		result[i] = entry
	}

	httpjson.Write(w, http.StatusOK, result)
}
