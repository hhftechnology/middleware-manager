package services

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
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
			// A failed pass is tried again on the next tick. A busy database
			// is not a reason to retry sooner: every connection waits up to
			// five seconds for a lock (busy_timeout), and in WAL mode a read,
			// which is all a pass does, is never blocked by a writer.
			cg.logPass(cg.generateConfig())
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
	logOutcome(context.Background(), &cg.failures, "generate", err, "the configuration file could not be written, so Traefik keeps the last one written", "the configuration file can be written again", file)
}

// Stop asks the generator to stop and waits for the pass it is in, so a
// half-written configuration file is not left behind by a process exiting.
func (cg *ConfigGenerator) Stop() {
	cg.task.halt("config generator")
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
	writeWholeNumbersAsIntegers(yamlNode)
	yamlData, err := yaml.Marshal(yamlNode)
	if err != nil {
		return fmt.Errorf("failed to marshal YAML node: %w", err)
	}

	if !bytes.Equal(cg.lastConfig, yamlData) {
		if err := cg.writeConfigToFile(yamlData); err != nil {
			return fmt.Errorf("failed to write config to file: %w", err)
		}
		// Remembered only once written, so a pass that could not write the
		// file is tried again by the next one.
		cg.lastConfig = yamlData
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

// betweenMTLSReads runs between the read of the mTLS settings and the read of
// the revoked serials. It does nothing outside tests, which use it to change
// the database at that moment.
var betweenMTLSReads = func() {}

// processMTLSOptions adds TLS options and mtlswhitelist middleware for mTLS if
// globally enabled. The trust bundle path and the revoked serials are read in
// one read-only transaction, as the HTTP provider does, so the file never
// pairs one authority's bundle with another's revocations: a CA deleted
// between two separate reads would otherwise leave the old bundle in the file
// with its revocations gone.
func (cg *ConfigGenerator) processMTLSOptions(config *TraefikConfig) error {
	tx, err := cg.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("failed to check mTLS config: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Check if mTLS is globally enabled and get all config values
	var enabled int
	var caCertPath string
	var middlewareRules, middlewareRequestHeaders, middlewareRejectMessage sql.NullString
	var middlewareRefreshInterval sql.NullInt64
	err = tx.QueryRow(`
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

	// Left out while nothing is revoked, so the file of an install that
	// never revoked anything stays as it was.
	betweenMTLSReads()
	serials, err := ActiveRevokedSerials(tx)
	if err != nil {
		return err
	}
	if len(serials) > 0 {
		pluginConfig["revokedSerials"] = serials
	}

	// Traefik's file provider reads an empty object or list as an empty
	// string, which the plugin refuses along with the whole middleware.
	dropEmptyPluginValues(pluginConfig)

	config.HTTP.Middlewares["mtls-auth"] = map[string]interface{}{
		"plugin": map[string]interface{}{
			"mtlswhitelist": pluginConfig,
		},
	}

	slog.Debug("added the mTLS option and middleware to the configuration file", slog.String("ca_certificate", caCertPath))

	return nil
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

// writeWholeNumbersAsIntegers writes every whole number in the file as an
// integer. A number decoded from JSON arrives as a float, which YAML would
// write as 3.1536e+07, a form Traefik refuses for an integer field such as
// stsSeconds. Strings need nothing here: the encoder already quotes any string
// that would read back as another type, such as "", "true", "on" or "0700".
func writeWholeNumbersAsIntegers(node *yaml.Node) {
	if node == nil {
		return
	}
	for _, child := range node.Content {
		writeWholeNumbersAsIntegers(child)
	}
	if node.Tag == "!!float" {
		if whole, ok := wholeNumber(node.Value); ok {
			node.Tag = "!!int"
			node.Value = whole
		}
	}
}

// wholeNumber writes a float that holds a whole number, small enough for an
// int64, as an integer. It reports false for anything else, which is written
// as the float it is.
func wholeNumber(value string) (string, bool) {
	f, err := strconv.ParseFloat(value, 64)
	if err != nil || f != math.Trunc(f) || math.Abs(f) >= 1<<63 {
		return "", false
	}
	return strconv.FormatInt(int64(f), 10), true
}
