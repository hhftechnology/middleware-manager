package handlers

import (
	"errors"
	"fmt"
	"io"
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

// staticConfigExtensions are the formats Traefik reads a static configuration
// from. Containment alone would still allow a caller to overwrite any file in
// the configured directory, so the name has to look like a configuration file
// as well.
var staticConfigExtensions = []string{".yml", ".yaml", ".toml"}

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
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "Invalid configuration path provided.", fmt.Errorf("rejected static config path %q: %w", body.Path, err))
		return
	}

	oldPath := h.TraefikStaticConfigPath
	h.TraefikStaticConfigPath = cleanPath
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

	original, _ := os.ReadFile(filePath)
	updatedYaml, err := marshalStaticConfig(original, config)
	if err != nil {
		return fmt.Errorf("failed to prepare updated Traefik configuration: %w", err)
	}

	// Create backup
	backupPath := filePath + ".bak." + time.Now().Format("20060102150405")
	if err := copyFile(filePath, backupPath); err != nil {
		slog.Warn("the Traefik static configuration could not be backed up before it was changed; check that its folder is writable", "error", err)
	} else {
		slog.Info("the Traefik static configuration was backed up", "file", backupPath)
	}

	// Write to temp file first
	tempFile := filePath + ".tmp"
	if err := os.WriteFile(tempFile, updatedYaml, 0644); err != nil {
		_ = os.Remove(tempFile)
		return fmt.Errorf("failed to write configuration: %w", err)
	}

	// Atomic rename
	if err := renameFile(tempFile, filePath); err != nil {
		if !errors.Is(err, syscall.EBUSY) && !errors.Is(err, syscall.EXDEV) {
			_ = os.Remove(tempFile)
			return fmt.Errorf("failed to finalize configuration: %w", err)
		}
		// A file bind-mounted on its own (a volume such as
		// ./traefik.yml:/etc/traefik/traefik.yml) cannot be replaced by a
		// rename, so it is rewritten where it stands. The backup above is
		// the way back if that write is cut short.
		defer func() { _ = os.Remove(tempFile) }()
		if err := writeInPlace(filePath, updatedYaml); err != nil {
			return fmt.Errorf("failed to write configuration in place: %w", err)
		}
		slog.Debug("the Traefik static configuration is mounted as a single file, so it was rewritten in place", "file", filePath)
	}

	return nil
}

// renameFile is os.Rename, replaceable in tests to stand for a mount that
// refuses a rename.
var renameFile = os.Rename

// writeInPlace truncates and rewrites an existing file, keeping its inode,
// so a file bind-mounted on its own stays the one the mount shows.
func writeInPlace(filePath string, data []byte) error {
	f, err := os.OpenFile(filePath, os.O_WRONLY|os.O_TRUNC, 0)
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
