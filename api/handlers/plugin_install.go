package handlers

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
)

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
