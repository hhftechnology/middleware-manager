package services

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/models" // Correct import for your models
	"gopkg.in/yaml.v3"
)

// ConfigGenerator generates Traefik configuration files
type ConfigGenerator struct {
	db            *database.DB
	confDir       string
	configManager *ConfigManager
	stopChan      chan struct{}
	isRunning     bool
	mutex         sync.Mutex
	lastConfig    []byte
	// enabled records whether this process is meant to write
	// resource-overrides.yml at all. It is passed in rather than read from the
	// environment here, so the decision has exactly one owner: the
	// configuration loaded at startup. Reading ENABLE_FILE_CONFIG in both the
	// caller and this type meant two places could disagree about whether the
	// file provider was live, and tests had to mutate the process environment
	// to exercise either branch.
	enabled bool
}

// TraefikConfig represents the structure of the Traefik configuration
type TraefikConfig struct {
	HTTP struct {
		Middlewares map[string]interface{} `yaml:"middlewares,omitempty"`
		Routers     map[string]interface{} `yaml:"routers,omitempty"`
		Services    map[string]interface{} `yaml:"services,omitempty"`
	} `yaml:"http"`

	TCP struct {
		Routers  map[string]interface{} `yaml:"routers,omitempty"`
		Services map[string]interface{} `yaml:"services,omitempty"`
	} `yaml:"tcp,omitempty"`

	UDP struct {
		Services map[string]interface{} `yaml:"services,omitempty"`
	} `yaml:"udp,omitempty"`

	TLS struct {
		Options map[string]interface{} `yaml:"options,omitempty"`
	} `yaml:"tls,omitempty"`
}

// Add this simple helper function at the top of config_generator.go
func shouldLog() bool {
	logLevel := strings.ToLower(os.Getenv("LOG_LEVEL"))
	return logLevel == "debug"
}

func shouldLogInfo() bool {
	logLevel := strings.ToLower(os.Getenv("LOG_LEVEL"))
	return logLevel == "debug" || logLevel == "info"
}

// NewConfigGenerator creates a new config generator
func NewConfigGenerator(db *database.DB, confDir string, configManager *ConfigManager, enabled bool) *ConfigGenerator {
	return &ConfigGenerator{
		db:            db,
		confDir:       confDir,
		configManager: configManager,
		stopChan:      make(chan struct{}),
		isRunning:     false,
		lastConfig:    nil,
		enabled:       enabled,
	}
}

// Start begins generating configuration files
func (cg *ConfigGenerator) Start(interval time.Duration) {
	if !cg.enabled {
		log.Println("File config generator disabled (ENABLE_FILE_CONFIG not true); relying on the API proxy only")
		return
	}

	cg.mutex.Lock()
	if cg.isRunning {
		cg.mutex.Unlock()
		return
	}
	cg.isRunning = true
	cg.mutex.Unlock()

	log.Printf("Config generator started, checking every %v", interval)

	if err := os.MkdirAll(cg.confDir, 0755); err != nil {
		log.Printf("Failed to create conf directory: %v", err)
		return
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	if err := cg.generateConfig(); err != nil {
		log.Printf("Initial config generation failed: %v", err)
	}

	for {
		select {
		case <-ticker.C:
			if err := cg.generateConfigWithRetry(); err != nil { // Use retry version
				log.Printf("Config generation failed: %v", err)
			}
		case <-cg.stopChan:
			log.Println("Config generator stopped")
			return
		}
	}
}

// Add this helper function at the top of the file with other utility functions
func normalizeServiceID(id string) string {
	// Extract the base name (everything before the first @)
	baseName := id
	if idx := strings.Index(id, "@"); idx > 0 {
		baseName = id[:idx]
	}
	return baseName
}

// Stop stops the config generator
func (cg *ConfigGenerator) Stop() {
	cg.mutex.Lock()
	defer cg.mutex.Unlock()

	if !cg.isRunning {
		return
	}
	close(cg.stopChan)
	cg.isRunning = false
}

func (cg *ConfigGenerator) generateConfigWithRetry() error {
	maxRetries := 3
	baseDelay := 1 * time.Second

	for attempt := 0; attempt < maxRetries; attempt++ {
		err := cg.generateConfig()
		if err == nil {
			return nil
		}

		// Check if it's a database locked error
		if strings.Contains(strings.ToLower(err.Error()), "database is locked") {
			if attempt < maxRetries-1 {
				delay := baseDelay * time.Duration(1<<attempt) // Exponential backoff
				log.Printf("⚠️  Database locked on attempt %d, retrying in %v", attempt+1, delay)
				time.Sleep(delay)
				continue
			}
		}

		return err
	}

	return fmt.Errorf("config generation failed after %d attempts", maxRetries)
}

// generateConfig writes the Traefik override file.
//
// Only middlewares and the TLS options that mTLS needs go into it. Routers and
// services belong to the upstream provider: writing them here as well would
// give one router two definitions, and the file provider's copy would win
// whenever it was the more recent of the two. The functions that used to build
// those sections were unreachable and have been deleted rather than left
// behind a flag, so there is one answer to what this file contains.
func (cg *ConfigGenerator) generateConfig() error {
	if shouldLog() {
		log.Println("Generating Traefik configuration...")
	}

	config := TraefikConfig{}
	config.HTTP.Middlewares = make(map[string]interface{})
	config.HTTP.Routers = make(map[string]interface{})
	config.HTTP.Services = make(map[string]interface{})
	config.TCP.Routers = make(map[string]interface{})
	config.TCP.Services = make(map[string]interface{})
	config.UDP.Services = make(map[string]interface{})
	config.TLS.Options = make(map[string]interface{})

	// Only process middlewares - routers and services come from Pangolin API
	if err := cg.processMiddlewares(&config); err != nil {
		return fmt.Errorf("failed to process middlewares: %w", err)
	}

	// Process mTLS options (adds TLS options and mtls-auth middleware)
	if err := cg.processMTLSOptions(&config); err != nil {
		return fmt.Errorf("failed to process mTLS options: %w", err)
	}

	processedConfig := preserveTraefikValues(config)

	yamlNode := &yaml.Node{}
	err := yamlNode.Encode(processedConfig)
	if err != nil {
		return fmt.Errorf("failed to encode config to YAML node: %w", err)
	}
	preserveStringsInYamlNode(yamlNode)
	yamlData, err := yaml.Marshal(yamlNode)
	if err != nil {
		return fmt.Errorf("failed to marshal YAML node: %w", err)
	}

	if cg.hasConfigurationChanged(yamlData) {
		if err := cg.writeConfigToFile(yamlData); err != nil {
			return fmt.Errorf("failed to write config to file: %w", err)
		}
		// Keep this - user wants to know when config actually changes
		log.Printf("Generated new Traefik configuration at %s", filepath.Join(cg.confDir, "resource-overrides.yml"))
	} else {
		// REPLACE: log.Println("Configuration unchanged, skipping file write")
		if shouldLog() {
			log.Println("Configuration unchanged, skipping file write")
		}
	}

	return nil
}

func (cg *ConfigGenerator) processMiddlewares(config *TraefikConfig) error {
	rows, err := cg.db.Query("SELECT id, name, type, config FROM middlewares")
	if err != nil {
		return fmt.Errorf("failed to fetch middlewares: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, name, typ, configStr string
		if err := rows.Scan(&id, &name, &typ, &configStr); err != nil {
			// REPLACE: log.Printf("Failed to scan middleware: %v", err)
			if shouldLog() {
				log.Printf("Failed to scan middleware: %v", err)
			}
			continue
		}
		var middlewareConfig map[string]interface{}
		if err := json.Unmarshal([]byte(configStr), &middlewareConfig); err != nil {
			// REPLACE: log.Printf("Failed to parse middleware config for %s: %v", name, err)
			if shouldLog() {
				log.Printf("Failed to parse middleware config for %s: %v", name, err)
			}
			continue
		}

		// Use the centralized processing logic from models package
		middlewareConfig = models.ProcessMiddlewareConfig(typ, middlewareConfig)

		config.HTTP.Middlewares[name] = map[string]interface{}{
			typ: middlewareConfig,
		}
	}
	return rows.Err()
}

// In services/config_generator.go

// processMTLSOptions adds TLS options and mtlswhitelist middleware for mTLS if globally enabled
func (cg *ConfigGenerator) processMTLSOptions(config *TraefikConfig) error {
	// Check if mTLS is globally enabled and get all config values
	var enabled int
	var caCertPath string
	var middlewareRules, middlewareRequestHeaders, middlewareRejectMessage sql.NullString
	var middlewareRefreshInterval sql.NullInt64
	err := cg.db.QueryRow(`
		SELECT enabled, ca_cert_path, middleware_rules, middleware_request_headers,
		       middleware_reject_message, middleware_refresh_interval
		FROM mtls_config WHERE id = 1
	`).Scan(&enabled, &caCertPath, &middlewareRules, &middlewareRequestHeaders,
		&middlewareRejectMessage, &middlewareRefreshInterval)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// No mTLS config, skip
			return nil
		}
		return fmt.Errorf("failed to check mTLS config: %w", err)
	}

	// If mTLS is not enabled, don't add config
	if enabled != 1 {
		return nil
	}

	// If no CA cert path configured, skip
	if caCertPath == "" {
		log.Printf("Warning: mTLS enabled but no CA certificate path configured")
		return nil
	}

	// 1. Add TLS options with VerifyClientCertIfGiven
	// This allows clients WITHOUT certs to still connect (plugin handles validation)
	config.TLS.Options["mtls-verify"] = map[string]interface{}{
		"clientAuth": map[string]interface{}{
			"caFiles":        []string{caCertPath},
			"clientAuthType": "VerifyClientCertIfGiven",
		},
		"minVersion": "VersionTLS12",
		"sniStrict":  true,
	}

	// 2. Add the mtls-auth middleware using mtlswhitelist plugin
	pluginConfig := map[string]interface{}{
		"caFiles": []string{caCertPath},
	}

	// Add optional plugin configuration if set
	if middlewareRules.Valid && middlewareRules.String != "" {
		// Parse rules JSON array
		var rules []interface{}
		if err := json.Unmarshal([]byte(middlewareRules.String), &rules); err == nil && len(rules) > 0 {
			pluginConfig["rules"] = rules
		}
	}

	if middlewareRequestHeaders.Valid && middlewareRequestHeaders.String != "" {
		// Parse request headers JSON object
		var headers map[string]interface{}
		if err := json.Unmarshal([]byte(middlewareRequestHeaders.String), &headers); err == nil && len(headers) > 0 {
			pluginConfig["requestHeaders"] = headers
		}
	}

	if middlewareRejectMessage.Valid && middlewareRejectMessage.String != "" {
		pluginConfig["rejectMessage"] = map[string]interface{}{
			"message": middlewareRejectMessage.String,
			"code":    403,
		}
	}

	if middlewareRefreshInterval.Valid && middlewareRefreshInterval.Int64 > 0 {
		pluginConfig["refreshInterval"] = fmt.Sprintf("%ds", middlewareRefreshInterval.Int64)
	}

	config.HTTP.Middlewares["mtls-auth"] = map[string]interface{}{
		"plugin": map[string]interface{}{
			"mtlswhitelist": pluginConfig,
		},
	}

	if shouldLog() {
		log.Printf("Added mTLS TLS options and mtls-auth middleware with CA cert: %s", caCertPath)
	}

	return nil
}

// --- Helper functions (isNumeric, preserveStringsInYamlNode, preserveTraefikValues, etc.) ---
// These should be mostly the same as previously provided, ensure `models.ProcessMiddlewareConfig`
// and `models.ProcessServiceConfig` are used where appropriate for type-specific logic.

func (cg *ConfigGenerator) hasConfigurationChanged(newConfig []byte) bool {
	if cg.lastConfig == nil || len(cg.lastConfig) != len(newConfig) || string(cg.lastConfig) != string(newConfig) {
		cg.lastConfig = make([]byte, len(newConfig))
		copy(cg.lastConfig, newConfig)
		return true
	}
	return false
}

func (cg *ConfigGenerator) writeConfigToFile(yamlData []byte) error {
	configFile := filepath.Join(cg.confDir, "resource-overrides.yml")
	tempFile := configFile + ".tmp"
	if err := os.WriteFile(tempFile, yamlData, 0644); err != nil {
		return fmt.Errorf("failed to write temp config file: %w", err)
	}
	return os.Rename(tempFile, configFile)
}

// MiddlewareWithPriority represents a middleware with its priority value
type MiddlewareWithPriority struct {
	ID       string
	Name     string
	Priority int
}

func preserveStringsInYamlNode(node *yaml.Node) {
	if node == nil {
		return
	}
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for i := range node.Content {
			preserveStringsInYamlNode(node.Content[i])
		}
	case yaml.MappingNode:
		for i := 0; i < len(node.Content); i += 2 {
			keyNode := node.Content[i]
			valueNode := node.Content[i+1]
			if (keyNode.Value == "Server" || keyNode.Value == "X-Powered-By" || strings.HasPrefix(keyNode.Value, "X-")) &&
				valueNode.Kind == yaml.ScalarNode && valueNode.Value == "" {
				valueNode.Style = yaml.DoubleQuotedStyle
			}
			if containsSpecialStringField(keyNode.Value) && valueNode.Kind == yaml.ScalarNode {
				valueNode.Style = yaml.DoubleQuotedStyle
			}
			preserveStringsInYamlNode(keyNode)   // Recursive call for key (though keys are usually simple strings)
			preserveStringsInYamlNode(valueNode) // Recursive call for value
		}
	case yaml.ScalarNode:
		if node.Value == "" {
			node.Style = yaml.DoubleQuotedStyle
		} else if isNumericString(node.Value) && len(node.Value) > 5 { // Example condition for large numbers
			node.Tag = "!!str" // Force as string if it's a long number that might get scientific notation
		}
	}
}

func isNumericString(s string) bool {
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

func containsSpecialStringField(fieldName string) bool {
	specialFields := []string{
		"key", "token", "secret", "apiKey", "Key", "Token", "Secret", "Password", "Pass", "User", "Users",
		"regex", "replacement", "Regex", "Path", "path", "scheme", "url", "address",
		"prefix", "prefixes", "expression", "rule", "certResolver", "address", "authResponseHeaders",
		"customRequestHeaders", "customResponseHeaders", "customFrameOptionsValue", "contentSecurityPolicy",
		"referrerPolicy", "permissionsPolicy", "stsSeconds", "excludedIPs", "sourceRange",
		"query", "service", "fallback", "flushInterval", "interval", "timeout", // Some of these are durations but might be passed as strings
	}
	for _, field := range specialFields {
		if strings.EqualFold(fieldName, field) || strings.Contains(strings.ToLower(fieldName), strings.ToLower(field)) {
			return true
		}
	}
	return false
}

func preserveTraefikValues(data interface{}) interface{} {
	// This function is now more about structural integrity than type coercion,
	// as specific type processing is handled by models.ProcessMiddlewareConfig and models.ProcessServiceConfig.
	// It can still be useful for deeply nested generic maps or arrays if they occur outside of those.
	if data == nil {
		return nil
	}
	switch v := data.(type) {
	case map[string]interface{}:
		for key, val := range v {
			v[key] = preserveTraefikValues(val)
		}
		return v
	case []interface{}:
		for i, item := range v {
			v[i] = preserveTraefikValues(item)
		}
		return v
	default:
		return v // Primitives (string, int, bool, float64) are returned as is.
	}
}
