package handlers

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/services"
)

// InstallPluginBody defines the expected request body for installing a plugin
type InstallPluginBody struct {
	ModuleName string `json:"moduleName" binding:"required"`
	Version    string `json:"version,omitempty"`
	// PluginKey, sent with an update, names the entry in the static
	// configuration to change. The entry must exist and load ModuleName, so
	// an update never adds a plugin or changes another entry of the same
	// module.
	PluginKey string `json:"pluginKey,omitempty"`
	// FromVersion, sent with an update, is the version the entry had when
	// the update was offered. The update is refused when the entry has
	// changed since, so an older offer cannot undo a newer change.
	FromVersion string `json:"fromVersion,omitempty"`
}

// InstallPlugin adds a plugin to the Traefik static configuration
func (h *PluginHandler) InstallPlugin(w http.ResponseWriter, r *http.Request) {
	var body InstallPluginBody
	if err := httpjson.Decode(r, &body); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	h.staticMu.Lock()
	defer h.staticMu.Unlock()

	if h.TraefikStaticConfigPath == "" {
		ResponseWithError(w, r, http.StatusInternalServerError, "Traefik static configuration file path is not configured. Please set it in settings.")
		return
	}

	cleanPath, err := h.writablePath()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusConflict, unconfirmedStaticMessage, err)
		return
	}

	traefikStaticConfig, err := h.readTraefikStaticConfig(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			traefikStaticConfig = make(map[string]interface{})
			slog.Info("the Traefik static configuration file does not exist, so a new one is created", "file", cleanPath)
		} else {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to read Traefik static configuration file.", fmt.Errorf("reading traefik static config file %s: %w", cleanPath, err))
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

	// A module that is already configured is updated where it stands, so
	// its key, which middlewares name, and its other settings are kept.
	var pluginKey string
	var configured bool
	if body.PluginKey != "" {
		if msg, ok := checkUpdateTarget(pluginsConfig, body); !ok {
			ResponseWithError(w, r, http.StatusConflict, msg)
			return
		}
		pluginKey, configured = body.PluginKey, true
	} else {
		pluginKey, configured = configuredPluginKey(pluginsConfig, body.ModuleName)
		if key, ok := mtlsAliasToReplace(pluginsConfig, body.ModuleName); ok {
			pluginKey, configured = key, true
		}
		if !configured {
			pluginKey = getPluginKey(body.ModuleName)
		}
	}
	if pluginKey == "" {
		ResponseWithError(w, r, http.StatusBadRequest, "Invalid plugin module name, could not derive a configuration key.")
		return
	}
	if localKey, local := localPluginClash(experimentalSection, body.ModuleName, pluginKey); local {
		ResponseWithError(w, r, http.StatusConflict, fmt.Sprintf(
			"Traefik already loads %s from its own disk as the local plugin '%s'. Adding it from the registry too would load it twice; change experimental.localPlugins by hand instead.",
			body.ModuleName, localKey))
		return
	}

	pluginEntry, _ := pluginsConfig[pluginKey].(map[string]interface{})
	if !configured {
		pluginEntry = map[string]interface{}{}
	}
	pluginEntry["moduleName"] = body.ModuleName
	if body.Version != "" {
		pluginEntry["version"] = body.Version
	}
	pluginsConfig[pluginKey] = pluginEntry

	if err := h.writeTraefikStaticConfig(cleanPath, traefikStaticConfig); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The Traefik static configuration could not be written.", fmt.Errorf("writing traefik static config: %w", err))
		return
	}

	// Invalidate plugin cache
	h.invalidateFetcher()

	slog.Info("plugin added to the Traefik static configuration; restart Traefik to load it", "module", body.ModuleName, "plugin_key", pluginKey, "file", cleanPath)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message":    fmt.Sprintf("Plugin %s configured. A Traefik restart is required to load the plugin.", body.ModuleName),
		"pluginKey":  pluginKey,
		"moduleName": body.ModuleName,
		"version":    body.Version,
	})
}

// RemovePluginBody defines the expected request body for removing a plugin
// checkUpdateTarget checks an update against the entry it was offered for:
// the entry is there, loads the module, and still has the version the update
// was offered from. It answers why not when it does not.
func checkUpdateTarget(plugins map[string]interface{}, body InstallPluginBody) (string, bool) {
	entry, ok := plugins[body.PluginKey].(map[string]interface{})
	if !ok {
		return fmt.Sprintf("The plugin '%s' is no longer in Traefik's static configuration, so it was not updated.", body.PluginKey), false
	}
	named, _ := entry["moduleName"].(string)
	if !strings.EqualFold(moduleOf(strings.TrimSpace(named)), moduleOf(body.ModuleName)) {
		return fmt.Sprintf("The plugin '%s' no longer loads %s, so it was not updated.", body.PluginKey, body.ModuleName), false
	}
	current, _ := entry["version"].(string)
	if body.FromVersion != "" && current != body.FromVersion {
		return fmt.Sprintf("The plugin '%s' changed to %s since the update was offered, so it was not updated. Check the updates again.", body.PluginKey, current), false
	}
	return "", true
}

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

	h.staticMu.Lock()
	defer h.staticMu.Unlock()

	if h.TraefikStaticConfigPath == "" {
		ResponseWithError(w, r, http.StatusInternalServerError, "Traefik static configuration file path is not configured.")
		return
	}

	cleanPath, err := h.writablePath()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusConflict, unconfirmedStaticMessage, err)
		return
	}

	traefikStaticConfig, err := h.readTraefikStaticConfig(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			// The path is the server's own, so it goes to the log, not to
			// the caller.
			ResponseWithErrorFor(w, r, http.StatusNotFound, "The Traefik static configuration file was not found.", err)
		} else {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to read Traefik static configuration file.", fmt.Errorf("reading traefik static config file %s for removal: %w", cleanPath, err))
		}
		return
	}

	pluginKey := getPluginKey(body.ModuleName)
	pluginRemoved := false

	if experimentalSection, ok := traefikStaticConfig["experimental"].(map[string]interface{}); ok {
		if pluginsConfig, ok := experimentalSection["plugins"].(map[string]interface{}); ok {
			key, found := configuredPluginKey(pluginsConfig, body.ModuleName)
			switch {
			case found:
				pluginKey = key
			case !namesOtherModule(pluginsConfig[pluginKey], body.ModuleName):
				// An entry under the key the module would get is removed
				// only when it names no other module: a plugin known from
				// Traefik's plugins storage may have no entry of its own,
				// and the entry under its key can be another module that a
				// middleware still needs.
				_, found = pluginsConfig[pluginKey]
			}
			if found {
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
		if experimentalSection, ok := traefikStaticConfig["experimental"].(map[string]interface{}); ok {
			if localKey, local := localPluginClash(experimentalSection, body.ModuleName, ""); local {
				ResponseWithError(w, r, http.StatusConflict, fmt.Sprintf(
					"%s is the local plugin '%s', which Traefik loads from its own disk. The manager does not remove local plugins; take it out of experimental.localPlugins by hand.",
					body.ModuleName, localKey))
				return
			}
		}
		slog.Debug("the plugin is not in the Traefik static configuration, so there is nothing to remove", "module", body.ModuleName, "plugin_key", pluginKey)
		ResponseWithError(w, r, http.StatusNotFound, fmt.Sprintf("Plugin '%s' not found in configuration.", body.ModuleName))
		return
	}

	if err := h.writeTraefikStaticConfig(cleanPath, traefikStaticConfig); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "The Traefik static configuration could not be written.", fmt.Errorf("writing traefik static config after removal: %w", err))
		return
	}

	// Invalidate plugin cache
	h.invalidateFetcher()

	slog.Info("plugin removed from the Traefik static configuration; restart Traefik to unload it", "module", body.ModuleName, "plugin_key", pluginKey, "file", cleanPath)
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message":    fmt.Sprintf("Plugin %s removed. A Traefik restart is required for changes to take effect.", body.ModuleName),
		"pluginKey":  pluginKey,
		"moduleName": body.ModuleName,
	})
}

// localPluginClash reports the experimental.localPlugins key that loads
// moduleName, or that is the key a registry install would take, if any.
func localPluginClash(experimentalSection map[string]interface{}, moduleName, pluginKey string) (string, bool) {
	localConfig, ok := experimentalSection["localPlugins"].(map[string]interface{})
	if !ok {
		return "", false
	}
	if key, found := configuredPluginKey(localConfig, moduleName); found {
		return key, true
	}
	if _, taken := localConfig[pluginKey]; pluginKey != "" && taken {
		return pluginKey, true
	}
	return "", false
}

// mtlsPluginKey is the key the mTLS middlewares Middleware Manager writes
// name the plugin by.
const mtlsPluginKey = "mtlswhitelist"

// mtlsAliasToReplace returns the mTLS middlewares' key when moduleName is
// the build mutual TLS supports and that key loads another build. Installing
// the supported build then replaces the module under that key, keeping its
// other settings, even when the build is also configured under a key of its
// own: the middlewares only reach the plugin by mtlsPluginKey.
func mtlsAliasToReplace(plugins map[string]interface{}, moduleName string) (string, bool) {
	if moduleOf(moduleName) != services.RevocationPluginModule {
		return "", false
	}
	entry, ok := plugins[mtlsPluginKey].(map[string]interface{})
	if !ok {
		return "", false
	}
	current, _ := entry["moduleName"].(string)
	return mtlsPluginKey, moduleOf(strings.TrimSpace(current)) != services.RevocationPluginModule
}

// namesOtherModule reports whether a static configuration entry loads a
// module other than moduleName.
func namesOtherModule(entry interface{}, moduleName string) bool {
	fields, ok := entry.(map[string]interface{})
	if !ok {
		return false
	}
	named, _ := fields["moduleName"].(string)
	return named != "" && !strings.EqualFold(moduleOf(named), moduleOf(moduleName))
}
