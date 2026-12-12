package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// ConfigManager manages system configuration
type ConfigManager struct {
	configPath string
	config     models.SystemConfig
	mu         sync.RWMutex
}

// NewConfigManager creates a new config manager
func NewConfigManager(configPath string) (*ConfigManager, error) {
	cm := &ConfigManager{
		configPath: configPath,
	}

	if err := cm.loadConfig(); err != nil {
		return nil, err
	}

	return cm, nil
}

// loadConfig loads configuration from file
func (cm *ConfigManager) loadConfig() error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	// Check if config file exists
	if _, err := os.Stat(cm.configPath); os.IsNotExist(err) {
		// Create default config
		cm.config = models.SystemConfig{
			ActiveDataSource: "pangolin",
			DataSources: map[string]models.DataSourceConfig{
				"pangolin": {
					Type: models.PangolinAPI,
					URL:  "http://pangolin:3001/api/v1",
				},
				"traefik": {
					Type: models.TraefikAPI,
					URL:  "http://host.docker.internal:8080",
				},
			},
		}

		// Save default config
		return cm.saveConfig()
	}

	// Read config file
	data, err := os.ReadFile(cm.configPath)
	if err != nil {
		return fmt.Errorf("failed to read config file: %w", err)
	}

	// Parse config
	if err := json.Unmarshal(data, &cm.config); err != nil {
		return fmt.Errorf("failed to parse config: %w", err)
	}

	return nil
}

// EnsureDefaultDataSources ensures default data sources are configured
func (cm *ConfigManager) EnsureDefaultDataSources(pangolinURL, traefikURL string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	// Ensure data sources map exists
	if cm.config.DataSources == nil {
		cm.config.DataSources = make(map[string]models.DataSourceConfig)
	}

	// Add default Pangolin data source if not present
	if _, exists := cm.config.DataSources["pangolin"]; !exists {
		cm.config.DataSources["pangolin"] = models.DataSourceConfig{
			Type: models.PangolinAPI,
			URL:  pangolinURL,
		}
	} else {
		// Ensure Type is set for existing Pangolin config (fix for old configs)
		pConfig := cm.config.DataSources["pangolin"]
		if pConfig.Type == "" {
			pConfig.Type = models.PangolinAPI
			if pConfig.URL == "" {
				pConfig.URL = pangolinURL
			}
			cm.config.DataSources["pangolin"] = pConfig
			log.Printf("Fixed missing Type for pangolin data source")
		}
	}

	// Add default Traefik data source if not present
	if _, exists := cm.config.DataSources["traefik"]; !exists {
		cm.config.DataSources["traefik"] = models.DataSourceConfig{
			Type: models.TraefikAPI,
			URL:  traefikURL,
		}
	} else {
		// Ensure Type is set for existing Traefik config (fix for old configs)
		tConfig := cm.config.DataSources["traefik"]
		if tConfig.Type == "" {
			tConfig.Type = models.TraefikAPI
			log.Printf("Fixed missing Type for traefik data source")
		}
		// Update Traefik URL if provided (could be auto-discovered)
		if traefikURL != "" && tConfig.URL != traefikURL {
			log.Printf("Updating Traefik URL from %s to %s", tConfig.URL, traefikURL)
			tConfig.URL = traefikURL
		}
		cm.config.DataSources["traefik"] = tConfig
	}

	// Ensure there's an active data source
	if cm.config.ActiveDataSource == "" {
		cm.config.ActiveDataSource = "pangolin"
	}

	// Say so when Traefik answers but is not the source in use: the most
	// common misconfiguration is a deployment that has Traefik and expects
	// this service to be reading it.
	if cm.config.ActiveDataSource == "pangolin" {
		noteTraefikAvailability(cm.config.DataSources["traefik"])
	}

	// Save the updated configuration
	return cm.saveConfig()
}

// availabilityProbeTimeout bounds the one probe made while the configuration
// is being written. It is short because nothing depends on the answer: it only
// decides whether a line is logged, and startup must not wait on an upstream
// to get there.
const availabilityProbeTimeout = 2 * time.Second

// noteTraefikAvailability logs one line if the Traefik API answers while
// something else is the active data source.
func noteTraefikAvailability(config models.DataSourceConfig) {
	if config.URL == "" {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), availabilityProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, config.URL+"/api/version", nil)
	if err != nil {
		return
	}
	applyDataSourceCredentials(req, config)

	resp, err := ClientFor(config).Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		slog.Info("the traefik api answers but is not the active data source",
			slog.String("url", config.URL))
	}
}

// saveConfig saves configuration to file
func (cm *ConfigManager) saveConfig() error {
	// Create directory if it doesn't exist
	dir := filepath.Dir(cm.configPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	// Marshal config to JSON
	data, err := json.MarshalIndent(cm.config, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	// Write config file
	if err := os.WriteFile(cm.configPath, data, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	return nil
}

// GetActiveDataSourceConfig returns the active data source configuration
func (cm *ConfigManager) GetActiveDataSourceConfig() (models.DataSourceConfig, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	dsName := cm.config.ActiveDataSource
	ds, ok := cm.config.DataSources[dsName]
	if !ok {
		return models.DataSourceConfig{}, fmt.Errorf("active data source not found: %s", dsName)
	}

	// Fallback: infer Type from name if empty (for old configs)
	if ds.Type == "" {
		switch dsName {
		case "pangolin":
			ds.Type = models.PangolinAPI
		case "traefik":
			ds.Type = models.TraefikAPI
		default:
			return models.DataSourceConfig{}, fmt.Errorf("unknown data source type for: %s", dsName)
		}
	}

	return ds, nil
}

// GetActiveSourceName returns the name of the active data source
func (cm *ConfigManager) GetActiveSourceName() string {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	return cm.config.ActiveDataSource
}

// SetActiveDataSource sets the active data source
func (cm *ConfigManager) SetActiveDataSource(name string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if _, ok := cm.config.DataSources[name]; !ok {
		return fmt.Errorf("data source not found: %s", name)
	}

	// Skip if already active
	if cm.config.ActiveDataSource == name {
		return nil
	}

	// Store the previous active source for logging
	oldSource := cm.config.ActiveDataSource

	// Update active source
	cm.config.ActiveDataSource = name

	// Log the change
	log.Printf("Changed active data source from %s to %s", oldSource, name)

	return cm.saveConfig()
}

// ApplyActiveDataSourceOverride points the active data source at name when
// name is not empty, and does nothing when it is.
//
// ACTIVE_DATA_SOURCE used to be read into the application configuration and
// then never consulted, so setting it changed nothing: the active source came
// from config.json alone, and a deployment that set the variable silently ran
// against the other source. The variable now reaches the one component that
// owns the setting, this manager, and only when it is explicitly set, so a
// choice made in the UI survives a restart unless the operator has pinned the
// source in the environment.
func (cm *ConfigManager) ApplyActiveDataSourceOverride(name string) error {
	if name == "" {
		return nil
	}
	return cm.SetActiveDataSource(name)
}

// GetDataSources returns all configured data sources
func (cm *ConfigManager) GetDataSources() map[string]models.DataSourceConfig {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	// Return a copy to prevent map mutation
	sources := make(map[string]models.DataSourceConfig)
	for k, v := range cm.config.DataSources {
		sources[k] = v
	}

	return sources
}

// GetDataSource returns one stored data source by name.
func (cm *ConfigManager) GetDataSource(name string) (models.DataSourceConfig, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	source, ok := cm.config.DataSources[name]
	if !ok {
		return models.DataSourceConfig{}, fmt.Errorf("data source %q is not configured", name)
	}
	return source, nil
}

// UpdateDataSource updates a data source configuration.
//
// A secret the caller did not send is kept, rather than cleared: the API
// never hands a secret back, so a client that reads a configuration, edits the
// URL and sends it again has no password to return, and clearing it would
// silently drop the credential the upstream needs.
func (cm *ConfigManager) UpdateDataSource(name string, config models.DataSourceConfig) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	// Create a copy to avoid reference issues
	newConfig := config

	// Ensure URL doesn't end with a slash
	if newConfig.URL != "" && strings.HasSuffix(newConfig.URL, "/") {
		newConfig.URL = strings.TrimSuffix(newConfig.URL, "/")
	}

	if existing, ok := cm.config.DataSources[name]; ok {
		newConfig = carryForwardSecrets(newConfig, existing)
	}

	// Update the config
	cm.config.DataSources[name] = newConfig

	// If this is the active data source, log a special message
	if cm.config.ActiveDataSource == name {
		log.Printf("Updated active data source '%s'", name)
	}

	return cm.saveConfig()
}

// carryForwardSecrets fills in each secret the incoming configuration left
// empty from the one already stored.
//
// The marker the API used to return in place of a password counts as empty: a
// client that read a configuration from an older release and sent it back
// would otherwise save a password made of bullet characters.
func carryForwardSecrets(incoming, existing models.DataSourceConfig) models.DataSourceConfig {
	if incoming.BasicAuth.Password == "" || incoming.BasicAuth.Password == models.RedactedPassword {
		incoming.BasicAuth.Password = existing.BasicAuth.Password
	}
	if incoming.BearerToken == "" {
		incoming.BearerToken = existing.BearerToken
	}
	return incoming
}

// testDataSourceConnection tests the connection to a data source
func (cm *ConfigManager) testDataSourceConnection(ctx context.Context, config models.DataSourceConfig) error {
	client := HTTPClientWithTimeout(5 * time.Second)

	var url string
	switch config.Type {
	case models.PangolinAPI:
		// Use the same health-check endpoint as API handler; Pangolin does not expose /status
		url = config.URL + "/traefik-config"
	case models.TraefikAPI:
		url = config.URL + "/api/version"
	default:
		return fmt.Errorf("unsupported data source type: %s", config.Type)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	applyDataSourceCredentials(req, config)

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("connection test failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("connection test failed with status code: %d", resp.StatusCode)
	}

	return nil
}

// TestDataSourceConnection is a public method to test a connection
func (cm *ConfigManager) TestDataSourceConnection(config models.DataSourceConfig) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return cm.testDataSourceConnection(ctx, config)
}
