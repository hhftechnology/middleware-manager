package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
)

// pluginStateFile is where Traefik records the plugins it set up at its last
// start, inside its plugins-storage folder: a JSON object of module name to
// version, written only once every plugin was downloaded and checked.
var pluginStateFile = filepath.Join("archives", "state.json")

// maxPluginStateSize caps how much of the state file is read. It lists one
// line per plugin, so anything near this is not Traefik's file.
const maxPluginStateSize = 1 << 20

// SetPluginsStoragePath points the handler at Traefik's plugins-storage
// folder, mounted read-only into this container. Plugins Traefik set up at its
// last start are then listed even when the static configuration that named
// them is out of this container's reach. Empty turns the reading off.
func (h *PluginHandler) SetPluginsStoragePath(path string) {
	h.pluginsStorage = strings.TrimSpace(path)
}

// readPluginState reads the plugins Traefik set up at its last start. It
// answers nil and no error when no storage folder is configured, and
// fs.ErrNotExist when the folder is configured but holds no state yet, which
// a Traefik that never started with a plugin leaves.
func (h *PluginHandler) readPluginState() (map[string]string, error) {
	if h.pluginsStorage == "" {
		return nil, nil
	}
	root, err := os.OpenRoot(h.pluginsStorage)
	if err != nil {
		return nil, fmt.Errorf("opening Traefik's plugins storage: %w", err)
	}
	defer root.Close()
	f, err := root.Open(pluginStateFile)
	if err != nil {
		return nil, fmt.Errorf("opening Traefik's plugin state: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPluginStateSize+1))
	if err != nil {
		return nil, fmt.Errorf("reading Traefik's plugin state: %w", err)
	}
	if len(data) > maxPluginStateSize {
		return nil, errors.New("the plugin state Traefik wrote is larger than expected, so it was not read")
	}
	var state map[string]string
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("parsing Traefik's plugin state: %w", err)
	}
	return state, nil
}

// mergePluginState adds what Traefik set up at its last start to plugins. A
// plugin already listed under the same module is marked installed, and, when
// only the static configuration knew of it, as set up by Traefik in the
// version Traefik recorded. A plugin a middleware names only by its key, with
// no module known, is matched on that key, so it is not listed twice.
//
// A plugin listed nowhere else is added only when appendUnlisted is set,
// which the caller does when the static configuration could not be read:
// then the state is the only record of a plugin installed by hand. With the
// static configuration read, it is the list, as Traefik keeps its state file
// unchanged after the last plugin is removed from it.
func mergePluginState(plugins []models.PluginResponse, state map[string]string, appendUnlisted bool) []models.PluginResponse {
	if len(state) == 0 {
		return plugins
	}
	byModule := make(map[string]int, len(plugins))
	// unresolved holds plugins whose module is only their own key, as a
	// middleware reports them, by that key.
	unresolved := make(map[string]int, len(plugins))
	for i, plugin := range plugins {
		module := strings.ToLower(moduleOf(plugin.ModuleName))
		byModule[module] = i
		if !strings.Contains(module, "/") {
			unresolved[strings.ToLower(plugin.Name)] = i
		}
	}
	for _, module := range slices.Sorted(maps.Keys(state)) {
		version := state[module]
		key := strings.ToLower(moduleOf(module))
		i, listed := byModule[key]
		if !listed {
			if j, byKey := unresolved[getPluginKey(module)]; byKey {
				i, listed = j, true
				plugins[i].ModuleName = module
				delete(unresolved, getPluginKey(module))
			}
		}
		if listed {
			plugin := plugins[i]
			plugin.IsInstalled = true
			// Traefik's word on what it loaded beats the static file's on
			// what it should load, but not a source that reports it live.
			if (plugin.Status == "configured" || plugin.Status == "not_loaded") && plugin.InstalledVersion == version {
				plugin.Status = "installed"
			}
			if plugin.InstalledVersion == "" {
				plugin.InstalledVersion = version
			}
			if plugin.Version == "" {
				plugin.Version = version
			}
			plugins[i] = plugin
			byModule[key] = i
			continue
		}
		if !appendUnlisted {
			continue
		}
		name := getPluginKey(module)
		if name == "" {
			continue
		}
		plugins = append(plugins, models.PluginResponse{
			Name:             name,
			ModuleName:       module,
			Version:          version,
			InstalledVersion: version,
			Type:             "middleware",
			Status:           "installed",
			IsInstalled:      true,
			UsedBy:           []string{},
		})
		byModule[key] = len(plugins) - 1
	}
	return plugins
}

// pluginStateMissing is whether err only says Traefik has written no state.
func pluginStateMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}
