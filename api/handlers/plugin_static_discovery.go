package handlers

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// staticConfigNames are the names Traefik's static configuration goes by, in
// the order they are tried when the configured file is not there: Traefik's
// own defaults first, then the name Pangolin's installer writes. Only YAML
// names are listed, because the file is read and written as YAML.
var staticConfigNames = []string{"traefik.yml", "traefik.yaml", "traefik_config.yml", "traefik_config.yaml"}

// The states the static configuration can be in, as the API reports them.
const (
	// staticFound is the configured file, there and in use.
	staticFound = "found"
	// staticDiscovered is another static configuration in the same folder,
	// used because the configured one is not there.
	staticDiscovered = "discovered"
	// staticMissing is no static configuration at all in the folder, so no
	// plugin added by hand can be seen.
	staticMissing = "missing"
	// staticUnreadable is a file that is there but cannot be read or parsed.
	staticUnreadable = "unreadable"
	// staticUnset is no path configured.
	staticUnset = "unset"
)

// staticConfigState is where the static configuration is read from and why.
type staticConfigState struct {
	// Configured is the path the operator set.
	Configured string
	// Path is the file used: Configured, or the file found in its place. It
	// is Configured, unchanged, when nothing was found, so a first install
	// still creates the file where the operator asked for it.
	Path string
	// Status is one of the static* states.
	Status string
	// Err says why the file could not be used, for missing and unreadable.
	Err error
}

// resolveStaticConfig works out which static configuration file plugins are
// read from and written to. The configured path wins when it is there. When
// it is not, a file under one of Traefik's usual names in the same folder is
// used in its place: a stack that mounts traefik_config.yml, as Pangolin's
// does, while the manager was left on its default traefik.yml, would
// otherwise show no plugins at all and write a new file Traefik never reads.
//
// Only the configured folder is looked in, so the search cannot reach a file
// the path checks would refuse. The caller holds staticMu.
func (h *PluginHandler) resolveStaticConfig() staticConfigState {
	configured := h.TraefikStaticConfigPath
	state := staticConfigState{Configured: configured, Path: configured}
	if strings.TrimSpace(configured) == "" {
		state.Status = staticUnset
		state.Err = errors.New("static configuration path for Traefik is not set")
		return state
	}
	configured = filepath.Clean(configured)
	state.Configured, state.Path = configured, configured

	exists, err := h.staticConfigExists(configured)
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		state.Status, state.Err = staticUnreadable, err
		return state
	case exists:
		state.Status = staticFound
		return state
	}

	dir := filepath.Dir(configured)
	for _, name := range staticConfigNames {
		candidate := filepath.Join(dir, name)
		if candidate == configured {
			continue
		}
		if found, _ := h.staticConfigExists(candidate); found {
			state.Path, state.Status = candidate, staticDiscovered
			return state
		}
	}
	state.Status = staticMissing
	state.Err = &os.PathError{Op: "open", Path: configured, Err: fs.ErrNotExist}
	return state
}

// staticConfigExists reports whether path names a regular file inside the
// configured folder. A path the checks refuse is reported as missing, with
// the reason, so a refused name is never used in place of the configured one.
func (h *PluginHandler) staticConfigExists(path string) (bool, error) {
	root, name, err := h.openStaticConfig(path)
	if err != nil {
		// A folder that is not there wraps fs.ErrNotExist, which the caller
		// reads as missing; anything else is a real refusal.
		return false, err
	}
	defer root.Close()
	info, err := root.Stat(name)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, &os.PathError{Op: "open", Path: path, Err: errors.New("not a regular file")}
	}
	return true, nil
}

// staticPath is the static configuration file in use, for a caller that
// holds staticMu.
func (h *PluginHandler) staticPath() string {
	return h.resolveStaticConfig().Path
}

// errStaticUnconfirmed refuses a change to a static configuration that was
// only found beside the configured path. It may be another Traefik's file or
// an old copy, so it is changed only once the operator has saved it as the
// path, with Use this file in Settings.
var errStaticUnconfirmed = errors.New("the static configuration was found under another name beside the configured path and has not been confirmed")

// writablePath is the static configuration a plugin change is written to:
// the configured path, created by an install when no file is there. A file
// only discovery found is refused until it is saved as the path. The caller
// holds staticMu.
func (h *PluginHandler) writablePath() (string, error) {
	state := h.resolveStaticConfig()
	if state.Status == staticDiscovered {
		return "", errStaticUnconfirmed
	}
	return state.Configured, nil
}

// unconfirmedStaticMessage tells the caller why a plugin change was refused
// and what to do; it names no path, as the API may be reachable without a
// token.
const unconfirmedStaticMessage = "Traefik's static configuration was found under another name beside the configured path. Confirm it with Use this file in Settings before plugins are installed or removed."

// currentStaticState is resolveStaticConfig for a caller that does not hold
// staticMu.
func (h *PluginHandler) currentStaticState() staticConfigState {
	h.staticMu.Lock()
	defer h.staticMu.Unlock()
	return h.resolveStaticConfig()
}

// ReadStaticConfigForEntrypoints reads the static configuration to learn
// which middlewares Traefik's entry points add. Reading changes nothing, so a
// file only found beside the configured path is read too, as the Plugins page
// lists from it. With no file it answers nil and no error.
func (h *PluginHandler) ReadStaticConfigForEntrypoints() (map[string]interface{}, error) {
	h.staticMu.Lock()
	defer h.staticMu.Unlock()
	state := h.resolveStaticConfig()
	if state.Status != staticFound && state.Status != staticDiscovered {
		return nil, nil
	}
	return h.readTraefikStaticConfig(state.Path)
}
