package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
)

// ProxiedTraefikConfig represents the full Traefik config structure (JSON format)
type ProxiedTraefikConfig struct {
	HTTP *HTTPConfig `json:"http,omitempty"`
	TCP  *TCPConfig  `json:"tcp,omitempty"`
	UDP  *UDPConfig  `json:"udp,omitempty"`
	TLS  *TLSConfig  `json:"tls,omitempty"`
	// Extra keeps top-level sections this service does not model.
	Extra map[string]json.RawMessage `json:"-"`
}

// HTTPConfig represents HTTP configuration section
type HTTPConfig struct {
	Middlewares       map[string]interface{}     `json:"middlewares,omitempty"`
	Routers           map[string]interface{}     `json:"routers,omitempty"`
	Services          map[string]interface{}     `json:"services,omitempty"`
	ServersTransports map[string]interface{}     `json:"serversTransports,omitempty"`
	Extra             map[string]json.RawMessage `json:"-"`
}

// TCPConfig represents TCP configuration section
type TCPConfig struct {
	Routers  map[string]interface{}     `json:"routers,omitempty"`
	Services map[string]interface{}     `json:"services,omitempty"`
	Extra    map[string]json.RawMessage `json:"-"`
}

// UDPConfig represents UDP configuration section
type UDPConfig struct {
	Routers  map[string]interface{}     `json:"routers,omitempty"`
	Services map[string]interface{}     `json:"services,omitempty"`
	Extra    map[string]json.RawMessage `json:"-"`
}

// TLSConfig represents TLS configuration section
type TLSConfig struct {
	Options map[string]interface{}     `json:"options,omitempty"`
	Extra   map[string]json.RawMessage `json:"-"`
}

// ConfigProxy fetches config from Pangolin and merges MW-manager additions
type ConfigProxy struct {
	db            *database.DB
	configManager *ConfigManager
	pangolinURL   string
	httpClient    *http.Client
	// fileConfig is true when the file writer also declares this service's
	// middlewares on Traefik's file provider, so "<name>@file" resolves.
	fileConfig bool

	// Caching
	cache         *ProxiedTraefikConfig
	cacheExpiry   time.Time
	cacheDuration time.Duration
	cacheMutex    sync.RWMutex
	// warnings are the overrides the last merge left out, kept with the
	// cache they describe.
	warnings []ProxyWarning

	// notices and builds keep a problem that every build runs into from
	// being written to the log on every Traefik poll.
	notices logging.Notices
	builds  logging.Failures
}

// NewConfigProxy creates a new config proxy instance
func NewConfigProxy(db *database.DB, configManager *ConfigManager, pangolinURL string) *ConfigProxy {
	return &ConfigProxy{
		db:            db,
		configManager: configManager,
		pangolinURL:   pangolinURL,
		httpClient:    HTTPClientWithTimeout(10 * time.Second),
		cacheDuration: 5 * time.Second, // Match typical Traefik poll interval
	}
}

// Messages for a build that fails, kept apart because the action differs:
// with a configuration built earlier Traefik keeps it, without one it gets an
// error and serves nothing from this provider.
const (
	buildFailedStale = "the Traefik configuration could not be built, so Traefik keeps the last one built; " +
		"check that the active data source is running and its URL is right"
	buildFailedNone = "the Traefik configuration could not be built, so Traefik gets an error until it can; " +
		"check that the active data source is running and its URL is right"
	buildWorksAgain = "the Traefik configuration can be built again"
)

// GetMergedConfig returns the merged upstream + MW-manager configuration.
//
// The context belongs to the request being served: Traefik's HTTP provider
// polls this on a timer, and a poll that has gone away should not leave a
// fetch of its own running.
//
// A build that fails is logged here, once while the same failure lasts, so
// the handlers answering with it do not log it again on every poll.
func (cp *ConfigProxy) GetMergedConfig(ctx context.Context) (*ProxiedTraefikConfig, error) {
	config, stale, err := cp.mergedConfig(ctx)
	switch {
	case err == nil:
		logOutcome(&cp.builds, "build", nil, "", buildWorksAgain)
	case stale:
		logOutcome(&cp.builds, "build", err, buildFailedStale, "")
		return config, nil
	default:
		logOutcome(&cp.builds, "build", err, buildFailedNone, "")
	}
	return config, err
}

// mergedConfig returns the cached configuration while it is fresh and builds
// a new one otherwise. When the upstream cannot be fetched it returns the last
// configuration built, if there is one, with stale set and the error.
func (cp *ConfigProxy) mergedConfig(ctx context.Context) (config *ProxiedTraefikConfig, stale bool, err error) {
	// Try to use cached config
	cp.cacheMutex.RLock()
	if cp.cache != nil && time.Now().Before(cp.cacheExpiry) {
		defer cp.cacheMutex.RUnlock()
		return cp.cache, false, nil
	}
	staleCache := cp.cache
	cp.cacheMutex.RUnlock()

	// Build the base config OUTSIDE the lock to avoid blocking readers
	config, owned, err := cp.baseConfig(ctx)
	if err != nil {
		return staleCache, staleCache != nil, fmt.Errorf("failed to build the base configuration: %w", err)
	}

	// Merge MW-manager additions (no lock needed, operates on local config)
	var built map[string][]byte
	if owned != nil {
		if built, err = snapshotRouters(config, owned); err != nil {
			return nil, false, err
		}
	}
	warnings, err := cp.mergeMiddlewareManagerConfig(config, owned)
	if err != nil {
		return nil, false, fmt.Errorf("failed to merge MW-manager config: %w", err)
	}
	if err := dropUnchangedRouters(config, built); err != nil {
		return nil, false, err
	}

	// Empty sections are dropped so Traefik does not reject a blank one, and
	// routers and middlewares are ordered the way Pangolin writes them.
	cp.pruneEmptySections(config)
	cp.normalizeRouterOrder(config)
	cp.normalizeMiddlewareOrder(config)

	// Lock only to swap the cache
	cp.cacheMutex.Lock()
	cp.cache = config
	cp.cacheExpiry = time.Now().Add(cp.cacheDuration)
	changed := !reflect.DeepEqual(cp.warnings, warnings)
	cp.warnings = warnings
	cp.cacheMutex.Unlock()
	cp.notices.EndPass()

	if changed {
		for _, w := range warnings {
			slog.Warn("an override was not applied", slog.String("resource", w.ResourceID),
				slog.String("router", w.Router), slog.String("code", w.Code), slog.String("reason", w.Message))
		}
	}

	return config, false, nil
}

// InvalidateCache forces the next GetMergedConfig call to fetch fresh data
func (cp *ConfigProxy) InvalidateCache() {
	cp.cacheMutex.Lock()
	defer cp.cacheMutex.Unlock()
	cp.cacheExpiry = time.Now().Add(-1 * time.Second) // Expire immediately
}

// baseConfig returns the configuration the middleware-manager additions are
// merged into, and, in standalone-Traefik mode, which router of it each
// resource owns. owned is nil in Pangolin mode.
//
// Which upstream owns that base is a property of the active data source, not of
// the request. With Pangolin active the base is Pangolin's own configuration.
// With standalone Traefik active there is no upstream to ask: Traefik is the
// party polling this endpoint, and its routers come from its own providers, so
// the base holds only this service's copies of the routers its resources
// change (see standaloneBaseConfig). Asking Pangolin either way is what made
// every poll of a standalone install answer 500 once Pangolin was absent.
func (cp *ConfigProxy) baseConfig(ctx context.Context) (*ProxiedTraefikConfig, map[string]string, error) {
	if ds, ok := cp.activeTraefikSource(); ok {
		return cp.standaloneBaseConfig(ctx, ds)
	}
	config, err := cp.fetchPangolinConfig(ctx)
	return config, nil, err
}

// activeTraefikSource returns the active data source when the operator has put
// this instance in standalone-Traefik mode. An unreadable setting is treated
// as Pangolin, because that is the mode whose upstream failure is visible: it
// returns an error the caller can act on, where silently serving a
// configuration without Pangolin's routers would take every router offline.
func (cp *ConfigProxy) activeTraefikSource() (models.DataSourceConfig, bool) {
	dsConfig, err := cp.activeDataSourceConfig()
	if err != nil {
		notice(&cp.notices, "active-data-source", "the active data source could not be read, so Pangolin is assumed",
			slog.String("error", err.Error()))
		return models.DataSourceConfig{}, false
	}
	return dsConfig, dsConfig.Type == models.TraefikAPI
}

// activeDataSourceConfig reads the active data source, if there is a config
// manager to read it from.
func (cp *ConfigProxy) activeDataSourceConfig() (models.DataSourceConfig, error) {
	if cp.configManager == nil {
		return models.DataSourceConfig{}, errors.New("no config manager is attached to the proxy")
	}
	return cp.configManager.GetActiveDataSourceConfig()
}

// fetchPangolinConfig fetches the Traefik configuration from Pangolin API
func (cp *ConfigProxy) fetchPangolinConfig(ctx context.Context) (*ProxiedTraefikConfig, error) {
	// Use configured Pangolin URL or get from config manager
	pangolinURL := cp.pangolinURL
	if pangolinURL == "" {
		// Try to get from environment or config
		pangolinURL = os.Getenv("PANGOLIN_URL")
		if pangolinURL == "" {
			pangolinURL = "http://pangolin:3001"
		}
	}

	// Build the correct URL - handle both base URL and URLs that include /api/v1
	pangolinURL = strings.TrimSuffix(pangolinURL, "/")
	var url string
	if strings.HasSuffix(pangolinURL, "/api/v1") {
		// URL already includes /api/v1, just append traefik-config
		url = pangolinURL + "/traefik-config"
	} else {
		// Base URL, append full path
		url = pangolinURL + "/api/v1/traefik-config"
	}

	slog.Debug("fetching the upstream configuration", slog.String("url", url))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build the upstream request: %w", err)
	}

	// Pangolin asks for a bearer token on this endpoint whenever its own
	// config_token is set, and answers 401 without one. The credentials live
	// on the data source, so the proxy reads them from there rather than
	// holding a second copy.
	if dsConfig, dsErr := cp.activeDataSourceConfig(); dsErr == nil {
		applyDataSourceCredentials(req, dsConfig)
	}

	resp, err := cp.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body := readErrorBody(resp.Body)
		return nil, fmt.Errorf("upstream returned status %d: %s", resp.StatusCode, string(body))
	}

	var config ProxiedTraefikConfig
	if err := json.NewDecoder(resp.Body).Decode(&config); err != nil {
		return nil, fmt.Errorf("failed to decode Pangolin response: %w", err)
	}

	// Initialize nil maps
	cp.initializeConfigMaps(&config)

	return &config, nil
}

// initializeConfigMaps ensures all config maps are initialized
func (cp *ConfigProxy) initializeConfigMaps(config *ProxiedTraefikConfig) {
	if config.HTTP == nil {
		config.HTTP = &HTTPConfig{}
	}
	if config.HTTP.Middlewares == nil {
		config.HTTP.Middlewares = make(map[string]interface{})
	}
	if config.HTTP.Routers == nil {
		config.HTTP.Routers = make(map[string]interface{})
	}
	if config.HTTP.Services == nil {
		config.HTTP.Services = make(map[string]interface{})
	}
	if config.HTTP.ServersTransports == nil {
		config.HTTP.ServersTransports = make(map[string]interface{})
	}

	if config.TCP == nil {
		config.TCP = &TCPConfig{}
	}
	if config.TCP.Routers == nil {
		config.TCP.Routers = make(map[string]interface{})
	}
	if config.TCP.Services == nil {
		config.TCP.Services = make(map[string]interface{})
	}

	if config.UDP == nil {
		config.UDP = &UDPConfig{}
	}
	if config.UDP.Routers == nil {
		config.UDP.Routers = make(map[string]interface{})
	}
	if config.UDP.Services == nil {
		config.UDP.Services = make(map[string]interface{})
	}

	if config.TLS == nil {
		config.TLS = &TLSConfig{}
	}
	if config.TLS.Options == nil {
		config.TLS.Options = make(map[string]interface{})
	}
}

// pruneEmptySections removes the sections this service added that hold
// nothing: a section with any key the upstream sent, modelled or not, stays.
// Traefik rejects empty protocol sections from the HTTP provider response.
func (cp *ConfigProxy) pruneEmptySections(config *ProxiedTraefikConfig) {
	if config == nil {
		return
	}

	if config.HTTP != nil {
		h := config.HTTP
		if len(h.Routers) == 0 && len(h.Services) == 0 && len(h.Middlewares) == 0 && len(h.ServersTransports) == 0 && len(h.Extra) == 0 {
			config.HTTP = nil
		}
	}

	if config.TCP != nil {
		if len(config.TCP.Routers) == 0 && len(config.TCP.Services) == 0 && len(config.TCP.Extra) == 0 {
			config.TCP = nil
		}
	}

	if config.UDP != nil {
		if len(config.UDP.Routers) == 0 && len(config.UDP.Services) == 0 && len(config.UDP.Extra) == 0 {
			config.UDP = nil
		}
	}

	if config.TLS != nil {
		if len(config.TLS.Options) == 0 && len(config.TLS.Extra) == 0 {
			config.TLS = nil
		}
	}
}

// ProxyWarning reports an override this service did not apply, so the
// operator can see why a setting has no effect.
type ProxyWarning struct {
	ResourceID string `json:"resource_id,omitempty"`
	Router     string `json:"router,omitempty"`
	Middleware string `json:"middleware,omitempty"`
	Code       string `json:"code"`
	Message    string `json:"message"`
}

// SetFileConfigEnabled records whether the file writer runs beside the proxy.
// It is set once, before the proxy serves its first request.
func (cp *ConfigProxy) SetFileConfigEnabled(enabled bool) {
	cp.fileConfig = enabled
}

// Warnings returns the overrides the last merge left out.
func (cp *ConfigProxy) Warnings() []ProxyWarning {
	cp.cacheMutex.RLock()
	defer cp.cacheMutex.RUnlock()
	return append([]ProxyWarning(nil), cp.warnings...)
}
