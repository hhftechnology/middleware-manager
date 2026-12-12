package services

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
	"gopkg.in/yaml.v3"
)

// ConfigGenerator generates Traefik configuration files
type ConfigGenerator struct {
	db            *database.DB
	confDir       string
	configManager *ConfigManager
	task          *backgroundTask
	lastConfig    []byte
	// enabled records whether this process is meant to write
	// resource-overrides.yml at all. It is passed in rather than read from the
	// environment here, so the decision has exactly one owner: the
	// configuration loaded at startup. Reading ENABLE_FILE_CONFIG in both the
	// caller and this type meant two places could disagree about whether the
	// file provider was live, and tests had to mutate the process environment
	// to exercise either branch.
	enabled bool

	// notices and failures keep a problem that every pass runs into from
	// being written to the log on every tick.
	notices  logging.Notices
	failures logging.Failures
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

// NewConfigGenerator creates a new config generator
func NewConfigGenerator(db *database.DB, confDir string, configManager *ConfigManager, enabled bool) *ConfigGenerator {
	return &ConfigGenerator{
		db:            db,
		confDir:       confDir,
		configManager: configManager,
		task:          newBackgroundTask(),
		lastConfig:    nil,
		enabled:       enabled,
	}
}

// Start begins generating configuration files
func (cg *ConfigGenerator) Start(interval time.Duration) {
	if !cg.enabled {
		slog.Info("file output is off (ENABLE_FILE_CONFIG is not true), so Traefik reads this service's configuration from the API only")
		return
	}

	if !cg.task.begin() {
		return
	}
	defer cg.task.finish()

	slog.Info("file output is on", slog.String("file", filepath.Join(cg.confDir, "resource-overrides.yml")), slog.Duration("interval", interval))

	if err := os.MkdirAll(cg.confDir, 0755); err != nil {
		slog.Error("the configuration folder could not be created, so file output is stopped; check TRAEFIK_CONF_DIR and its permissions",
			slog.String("folder", cg.confDir), slog.String("error", err.Error()))
		return
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	cg.logPass(cg.generateConfig())

	for {
		select {
		case <-ticker.C:
			cg.logPass(cg.generateConfigWithRetry())
		case <-cg.task.stopping():
			slog.Info("file output stopped")
			return
		}
	}
}

// logPass writes the outcome of one pass: a failure once, while it repeats,
// and the first pass that works after it.
func (cg *ConfigGenerator) logPass(err error) {
	file := slog.String("file", filepath.Join(cg.confDir, "resource-overrides.yml"))
	logOutcome(&cg.failures, "generate", err, "the configuration file could not be written, so Traefik keeps the last one written", "the configuration file can be written again", file)
}

// Stop asks the generator to stop and waits for the pass it is in, so a
// half-written configuration file is not left behind by a process exiting.
func (cg *ConfigGenerator) Stop() {
	cg.task.halt("config generator")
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
				slog.Debug("the database is busy, writing the configuration file again shortly", slog.Int("attempt", attempt+1), slog.Duration("delay", delay))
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
	slog.Debug("writing the configuration file")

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

	yamlNode := &yaml.Node{}
	err := yamlNode.Encode(config)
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
		slog.Info("the configuration file changed", slog.String("file", filepath.Join(cg.confDir, "resource-overrides.yml")))
	} else {
		slog.Debug("the configuration file is unchanged")
	}
	cg.notices.EndPass()

	return nil
}

// processMiddlewares writes every middleware this service owns into the file
// configuration, keyed the way Traefik resolves it.
//
// The writer and the config proxy share loadMiddlewareRecords so a middleware
// reaches Traefik under one name whichever path serves it; keying the file by
// display name and the proxy by something else is how the two drifted apart.
func (cg *ConfigGenerator) processMiddlewares(config *TraefikConfig) error {
	records, index, err := loadMiddlewareRecords(cg.db, &cg.notices)
	if err != nil {
		return err
	}

	for _, rec := range records {
		config.HTTP.Middlewares[rec.ObjectName] = middlewareEntryFor(rec, index)
	}
	return nil
}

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
		notice(&cg.notices, "mtls-ca-path", "mTLS is on but no CA certificate path is set, so the mTLS option is left out of the file; set the CA path in the mTLS settings")
		return nil
	}

	// 1. Add TLS options with VerifyClientCertIfGiven
	// This allows clients WITHOUT certs to still connect (plugin handles validation)
	options := map[string]interface{}{
		"clientAuth": map[string]interface{}{
			"caFiles":        []string{caCertPath},
			"clientAuthType": "VerifyClientCertIfGiven",
		},
		"minVersion": "VersionTLS12",
		"sniStrict":  true,
	}
	if postQuantumOnly(cg.db, &cg.notices) {
		models.RequirePostQuantum(options)
	}
	config.TLS.Options[mtlsVerifyOption] = options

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

	slog.Debug("added the mTLS option and middleware to the configuration file", slog.String("ca_certificate", caCertPath))

	return nil
}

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
