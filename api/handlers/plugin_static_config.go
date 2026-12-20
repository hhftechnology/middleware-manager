package handlers

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/util"
	"gopkg.in/yaml.v3"
)

// staticConfigExtensions are the static configuration formats this handler
// reads and writes. Containment alone would still allow a caller to overwrite
// any file in the configured directory, so the name has to look like a
// configuration file as well. TOML is left out: the file is parsed and written
// as YAML, which would turn a TOML file into one Traefik cannot read.
var staticConfigExtensions = []string{".yml", ".yaml"}

// GetTraefikStaticConfigPath returns the configured Traefik static
// configuration path, the file actually used, and whether it could be read.
// The status lets the plugins screen say why no plugin added by hand shows,
// instead of reporting an empty list as if Traefik had none.
func (h *PluginHandler) GetTraefikStaticConfigPath(w http.ResponseWriter, r *http.Request) {
	h.staticMu.Lock()
	state := h.resolveStaticConfig()
	if state.Status == staticFound || state.Status == staticDiscovered {
		if _, err := h.readTraefikStaticConfig(state.Path); err != nil {
			state.Status, state.Err = staticUnreadable, err
		}
	}
	h.staticMu.Unlock()

	response := map[string]interface{}{
		"path":          state.Configured,
		"effectivePath": state.Path,
		"status":        state.Status,
	}
	switch state.Status {
	case staticUnset:
		response["message"] = "Traefik static config path is not currently set."
	case staticUnreadable:
		// Logged in full; the answer says only that the file could not be
		// read, as the API is reachable without authentication when no admin
		// token is set.
		slog.Warn("the Traefik static configuration could not be read; plugins added to it by hand cannot be listed", "file", state.Path, "error", state.Err)
	}
	httpjson.Write(w, http.StatusOK, response)
}

// CurrentStaticConfigPath is the static configuration file in use now: the
// path saved in Settings, or set at start, or, when no file is there, the
// file of a usual name beside it that discovery found. The revocation check
// reads it, so it reads the same file the plugin list reads and the
// one-click install writes: when they read different files, an install the
// check cannot see leaves revocation shown as recorded, not enforced, until
// the path is named by hand.
func (h *PluginHandler) CurrentStaticConfigPath() string {
	h.staticMu.Lock()
	defer h.staticMu.Unlock()
	if h.TraefikStaticConfigPath == "" {
		return ""
	}
	return h.staticPath()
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
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "Invalid configuration path provided.", fmt.Errorf("rejected static config path %q: %w", body.Path, err))
		return
	}

	h.staticMu.Lock()
	oldPath := h.TraefikStaticConfigPath
	h.TraefikStaticConfigPath = cleanPath
	h.staticMu.Unlock()
	slog.Info("Traefik static configuration path changed", "from", oldPath, "to", cleanPath)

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

// openStaticConfig opens the configured directory as an os.Root and returns
// filePath relative to it. Every read and write of the static configuration
// goes through that root, so a link planted in the directory, at the file or
// at a backup or temporary name, cannot carry it outside.
func (h *PluginHandler) openStaticConfig(filePath string) (*os.Root, string, error) {
	resolved, err := h.resolveStaticConfigPath(filePath)
	if err != nil {
		return nil, "", fmt.Errorf("refusing a path outside the configured directory: %w", err)
	}
	name, err := util.RootRelative(h.staticConfigRoot, resolved)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(h.staticConfigRoot)
	if err != nil {
		return nil, "", fmt.Errorf("failed to open the configuration directory: %w", err)
	}
	return root, name, nil
}

func (h *PluginHandler) readTraefikStaticConfig(filePath string) (map[string]interface{}, error) {
	root, name, err := h.openStaticConfig(filePath)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	yamlFile, err := root.ReadFile(name)
	if err != nil {
		return nil, err
	}

	var config map[string]interface{}
	if err := yaml.Unmarshal(yamlFile, &config); err != nil {
		return nil, fmt.Errorf("failed to parse Traefik static configuration: %w", err)
	}
	return config, nil
}

// writeTraefikStaticConfig backs the file up, then replaces it with config.
// The caller holds staticMu across its read, edit and this write, so two
// changes cannot both read the same file and lose one of them.
func (h *PluginHandler) writeTraefikStaticConfig(filePath string, config map[string]interface{}) error {
	// Checked again at the write itself, not only where the path was accepted.
	// Every caller passes h.TraefikStaticConfigPath, which the update endpoint
	// already confines, but this is the function that does the writing and a
	// future caller may not have gone through that endpoint.
	root, name, err := h.openStaticConfig(filePath)
	if err != nil {
		return err
	}
	defer root.Close()

	original, readErr := root.ReadFile(name)
	updatedYaml, err := marshalStaticConfig(original, config)
	if err != nil {
		return fmt.Errorf("failed to prepare updated Traefik configuration: %w", err)
	}

	dir, base := filepath.Dir(name), filepath.Base(name)
	// backupErr says why there is no backup of a file that exists. It stays
	// nil when the backup was written, and when there was no file to back up.
	var backupErr error
	switch {
	case readErr == nil:
		// The backup and the temporary file get new names that must not
		// exist yet, so nothing already there, a link included, is written
		// through.
		backup, err := writeBackup(root, dir, base+".bak."+time.Now().Format("20060102150405")+".%s", original, 0o644)
		if err != nil {
			backupErr = err
			slog.Warn("the Traefik static configuration could not be backed up before it was changed; check that its folder is writable", "error", err)
		} else {
			slog.Info("the Traefik static configuration was backed up", "file", filepath.Join(h.staticConfigRoot, backup))
		}
	case !errors.Is(readErr, fs.ErrNotExist):
		backupErr = readErr
		slog.Warn("the Traefik static configuration could not be read for a backup before it was changed", "error", readErr)
	}

	tempFile, err := util.WriteNew(root, dir, base+".tmp.%s", updatedYaml, 0o644)
	if err != nil {
		return fmt.Errorf("failed to write configuration: %w", err)
	}
	defer func() { _ = root.Remove(tempFile) }()

	// Atomic rename
	if err := renameFile(root, tempFile, name); err != nil {
		if !errors.Is(err, syscall.EBUSY) && !errors.Is(err, syscall.EXDEV) {
			return fmt.Errorf("failed to finalize configuration: %w", err)
		}
		// A file bind-mounted on its own (a volume such as
		// ./traefik.yml:/etc/traefik/traefik.yml) cannot be replaced by a
		// rename, so it is rewritten where it stands. That rewrite is not
		// atomic, so it only goes ahead with a backup to go back to.
		if backupErr != nil {
			return fmt.Errorf("the Traefik static configuration is mounted as a single file, which is rewritten where it stands, and it could not be backed up first, so it was left unchanged: %w", backupErr)
		}
		if err := rewriteInPlace(root, name, updatedYaml); err != nil {
			if readErr != nil {
				return fmt.Errorf("failed to write configuration in place: %w", err)
			}
			// The write may have stopped part way, so the original goes
			// back, the same way.
			if restoreErr := rewriteInPlace(root, name, original); restoreErr != nil {
				return fmt.Errorf("failed to write configuration in place: %w; putting the original back also failed (%w), and the backup beside it holds the original", err, restoreErr)
			}
			return fmt.Errorf("failed to write configuration in place, so the original was put back: %w", err)
		}
		slog.Debug("the Traefik static configuration is mounted as a single file, so it was rewritten in place", "file", filePath)
	}

	return nil
}

// renameFile is os.Root.Rename, replaceable in tests to stand for a mount
// that refuses a rename.
var renameFile = func(root *os.Root, oldName, newName string) error {
	return root.Rename(oldName, newName)
}

// writeBackup and rewriteInPlace are util.WriteNew and writeInPlace,
// replaceable in tests to stand for a full or failing disk.
var (
	writeBackup    = util.WriteNew
	rewriteInPlace = writeInPlace
)

// writeInPlace truncates and rewrites an existing file, keeping its inode,
// so a file bind-mounted on its own stays the one the mount shows.
func writeInPlace(root *os.Root, name string, data []byte) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// shippedPluginKeys holds the key a plugin is installed under where the
// shipped middleware templates name it differently from the last segment of
// its module. The Crowdsec template names its plugin crowdsec, as Pangolin's
// installer does, so the bouncer has to be installed under that key for the
// template to reach it.
var shippedPluginKeys = map[string]string{
	"github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin": "crowdsec",
}

// moduleOf returns a module name without the version some sources append.
func moduleOf(moduleName string) string {
	return strings.Split(moduleName, "@")[0]
}

// getPluginKey returns the key a new install of moduleName is written under.
func getPluginKey(moduleName string) string {
	if moduleName == "" {
		return ""
	}
	if key, ok := shippedPluginKeys[moduleOf(moduleName)]; ok {
		return key
	}
	parts := strings.Split(moduleName, "/")
	key := moduleOf(parts[len(parts)-1])
	key = strings.TrimSuffix(key, ".git")
	key = strings.TrimSuffix(key, "-plugin")
	return strings.ToLower(key)
}

// configuredPluginKey returns the key under which plugins already loads
// moduleName, whatever that key is, so a plugin added by hand or by
// Pangolin's installer is found under its own key. When more than one key
// loads the module, the first in sorted order is returned.
func configuredPluginKey(plugins map[string]interface{}, moduleName string) (string, bool) {
	want := moduleOf(moduleName)
	keys := make([]string, 0, len(plugins))
	for key := range plugins {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		entry, ok := plugins[key].(map[string]interface{})
		if !ok {
			continue
		}
		if name, _ := entry["moduleName"].(string); strings.EqualFold(moduleOf(name), want) {
			return key, true
		}
	}
	return "", false
}
