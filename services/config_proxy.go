package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// ProxiedTraefikConfig represents the full Traefik config structure (JSON format)
type ProxiedTraefikConfig struct {
	HTTP *HTTPConfig `json:"http,omitempty"`
	TCP  *TCPConfig  `json:"tcp,omitempty"`
	UDP  *UDPConfig  `json:"udp,omitempty"`
	TLS  *TLSConfig  `json:"tls,omitempty"`
}

// HTTPConfig represents HTTP configuration section
type HTTPConfig struct {
	Middlewares       map[string]interface{} `json:"middlewares,omitempty"`
	Routers           map[string]interface{} `json:"routers,omitempty"`
	Services          map[string]interface{} `json:"services,omitempty"`
	ServersTransports map[string]interface{} `json:"serversTransports,omitempty"`
}

// TCPConfig represents TCP configuration section
type TCPConfig struct {
	Routers  map[string]interface{} `json:"routers,omitempty"`
	Services map[string]interface{} `json:"services,omitempty"`
}

// UDPConfig represents UDP configuration section
type UDPConfig struct {
	Routers  map[string]interface{} `json:"routers,omitempty"`
	Services map[string]interface{} `json:"services,omitempty"`
}

// TLSConfig represents TLS configuration section
type TLSConfig struct {
	Options map[string]interface{} `json:"options,omitempty"`
}

// OrderedRouter represents a Traefik HTTP router with the fields this service
// knows in the order the upstream writes them, and everything else after.
//
// Extra carries every field that is not named here: `observability`,
// `ruleSyntax`, anything a newer Pangolin or Traefik adds. It is not optional
// polish. This type replaces the router in the response, so a field missing
// from it is a field removed from the configuration Traefik receives, and the
// router silently loses behaviour the operator configured somewhere else.
type OrderedRouter struct {
	EntryPoints []string
	Middlewares []string
	Service     string
	Rule        string
	Priority    int
	TLS         *OrderedTLSConfig
	// Raw holds the upstream's own value for a named field whose shape this
	// service does not model: `tls: true` from a provider that writes it that
	// way, a priority sent as a string, entry points sent as one name instead
	// of a list. The value is written in that field's place, unexamined.
	// Dropping it would quietly discard what the operator configured, and
	// reshaping it would answer something the upstream never said.
	Raw   map[string]interface{}
	Extra map[string]interface{}
}

// MarshalJSON writes the known fields in the upstream's order, then the rest.
func (r *OrderedRouter) MarshalJSON() ([]byte, error) {
	var tlsValue interface{}
	if r.TLS != nil {
		tlsValue = r.TLS
	}
	return marshalOrderedObject([]orderedField{
		rawOr(r.Raw, "entryPoints", r.EntryPoints, len(r.EntryPoints) == 0),
		rawOr(r.Raw, "middlewares", r.Middlewares, len(r.Middlewares) == 0),
		rawOr(r.Raw, "service", r.Service, r.Service == ""),
		rawOr(r.Raw, "rule", r.Rule, r.Rule == ""),
		rawOr(r.Raw, "priority", r.Priority, r.Priority == 0),
		rawOr(r.Raw, "tls", tlsValue, tlsValue == nil),
	}, r.Extra)
}

// OrderedTLSConfig represents a router's TLS block, unknown fields included.
type OrderedTLSConfig struct {
	CertResolver string
	Domains      []interface{}
	Options      string
	// Raw serves the same purpose as OrderedRouter.Raw: a field whose shape
	// this service does not model is written as the upstream sent it.
	Raw   map[string]interface{}
	Extra map[string]interface{}
}

// MarshalJSON writes the known fields in the upstream's order, then the rest.
func (t *OrderedTLSConfig) MarshalJSON() ([]byte, error) {
	return marshalOrderedObject([]orderedField{
		rawOr(t.Raw, "certResolver", t.CertResolver, t.CertResolver == ""),
		rawOr(t.Raw, "domains", t.Domains, len(t.Domains) == 0),
		rawOr(t.Raw, "options", t.Options, t.Options == ""),
	}, t.Extra)
}

// OrderedMiddleware represents a middleware, unknown fields included.
//
// The three named fields are the ones Pangolin emits first; a middleware of any
// other type carries its configuration in Extra and reaches Traefik unchanged.
type OrderedMiddleware struct {
	RedirectScheme map[string]interface{}
	Plugin         map[string]interface{}
	Headers        map[string]interface{}
	Extra          map[string]interface{}
}

// MarshalJSON writes the known fields in the upstream's order, then the rest.
func (m *OrderedMiddleware) MarshalJSON() ([]byte, error) {
	return marshalOrderedObject([]orderedField{
		{name: "redirectScheme", value: m.RedirectScheme, omit: m.RedirectScheme == nil},
		{name: "plugin", value: m.Plugin, omit: m.Plugin == nil},
		{name: "headers", value: m.Headers, omit: m.Headers == nil},
	}, m.Extra)
}

type middlewareWithPriority struct {
	ID       string
	Name     string
	Priority int
}

type externalMiddlewareRef struct {
	Name     string
	Priority int
}

type mtlsConfigData struct {
	CACertPath      string
	Rules           []interface{}
	RequestHeaders  map[string]string
	RejectMessage   string
	RejectCode      int
	RefreshInterval string
}

type resourceData struct {
	ID                   string // Internal UUID (stable)
	PangolinRouterID     string // Pangolin's router ID (can change)
	Host                 string
	ServiceID            string
	Entrypoints          string
	TLSDomains           string
	CustomHeaders        string
	RouterPriority       int
	SourceType           string
	MTLSEnabled          bool
	MTLSRules            sql.NullString
	MTLSRequestHdrs      sql.NullString
	MTLSRejectMsg        sql.NullString
	MTLSRejectCode       sql.NullInt64
	MTLSRefresh          sql.NullString
	MTLSExternal         sql.NullString
	TLSHardeningEnabled  bool
	SecureHeadersEnabled bool
	Middlewares          []middlewareWithPriority
	ExternalMiddlewares  []externalMiddlewareRef
	CustomServiceID      sql.NullString
}

// securityConfigData holds global security settings from the database
type securityConfigData struct {
	TLSHardeningEnabled  bool
	SecureHeadersEnabled bool
	SecureHeaders        models.SecureHeadersConfig
}

// ConfigProxy fetches config from Pangolin and merges MW-manager additions
type ConfigProxy struct {
	db            *database.DB
	configManager *ConfigManager
	pangolinURL   string
	httpClient    *http.Client

	// Caching
	cache         *ProxiedTraefikConfig
	cacheExpiry   time.Time
	cacheDuration time.Duration
	cacheMutex    sync.RWMutex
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

// GetMergedConfig returns the merged upstream + MW-manager configuration.
//
// The context belongs to the request being served: Traefik's HTTP provider
// polls this on a timer, and a poll that has gone away should not leave a
// fetch of its own running.
func (cp *ConfigProxy) GetMergedConfig(ctx context.Context) (*ProxiedTraefikConfig, error) {
	// Try to use cached config
	cp.cacheMutex.RLock()
	if cp.cache != nil && time.Now().Before(cp.cacheExpiry) {
		defer cp.cacheMutex.RUnlock()
		return cp.cache, nil
	}
	staleCache := cp.cache
	cp.cacheMutex.RUnlock()

	// Build the base config OUTSIDE the lock to avoid blocking readers
	config, owned, err := cp.baseConfig(ctx)
	if err != nil {
		// Return stale cache on error if available
		if staleCache != nil {
			log.Printf("Warning: upstream fetch failed, using stale cache: %v", err)
			return staleCache, nil
		}
		return nil, fmt.Errorf("failed to build the base configuration: %w", err)
	}

	// Merge MW-manager additions (no lock needed, operates on local config)
	var built map[string][]byte
	if owned != nil {
		if built, err = snapshotRouters(config, owned); err != nil {
			return nil, err
		}
	}
	if err := cp.mergeMiddlewareManagerConfig(config, owned); err != nil {
		return nil, fmt.Errorf("failed to merge MW-manager config: %w", err)
	}
	if err := dropUnchangedRouters(config, built); err != nil {
		return nil, err
	}

	// Remove empty protocol sections so Traefik doesn't reject blank configs
	cp.pruneEmptySections(config)

	// Normalize router field ordering to match Pangolin's JSON format
	cp.normalizeRouterOrder(config)

	// Normalize middleware field ordering to match Pangolin's JSON format
	cp.normalizeMiddlewareOrder(config)

	// Lock only to swap the cache
	cp.cacheMutex.Lock()
	cp.cache = config
	cp.cacheExpiry = time.Now().Add(cp.cacheDuration)
	cp.cacheMutex.Unlock()

	return config, nil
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
		log.Printf("Warning: could not read the active data source, treating it as Pangolin: %v", err)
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

	if shouldLogInfo() {
		log.Printf("Fetching Pangolin config from: %s", url)
	}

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

// pruneEmptySections removes protocol blocks that contain no routers or services.
// Traefik rejects empty protocol sections from the HTTP provider response.
func (cp *ConfigProxy) pruneEmptySections(config *ProxiedTraefikConfig) {
	if config == nil {
		return
	}

	if config.TCP != nil {
		if len(config.TCP.Routers) == 0 && len(config.TCP.Services) == 0 {
			config.TCP = nil
		}
	}

	if config.UDP != nil {
		if len(config.UDP.Routers) == 0 && len(config.UDP.Services) == 0 {
			config.UDP = nil
		}
	}

	if config.TLS != nil {
		if len(config.TLS.Options) == 0 {
			config.TLS = nil
		}
	}
}

// mergeMiddlewareManagerConfig merges this service's own additions into the
// base configuration: the middlewares and services a resource is assigned,
// the TLS options mTLS and TLS hardening need, and the per-router overrides.
//
// Routers and services in the base configuration belong to whoever produced
// it. In Pangolin mode they are Pangolin's and are amended, never replaced. In
// standalone-Traefik mode (owned is not nil) the base holds this service's
// copies of the routers its resources change, and owned names each resource's
// copy. Every middleware and every service created here is served then, not
// only the assigned ones, because a router of Traefik's own may reference any
// of them by name with the `@http` provider suffix.
func (cp *ConfigProxy) mergeMiddlewareManagerConfig(config *ProxiedTraefikConfig, owned map[string]string) error {
	// Load resources and their middleware assignments
	resources, err := cp.fetchResourceData()
	if err != nil {
		return fmt.Errorf("failed to fetch resources: %w", err)
	}

	// Load global security config
	securityCfg, err := cp.loadSecurityConfig()
	if err != nil {
		log.Printf("Warning: failed to load security config: %v", err)
		securityCfg = nil
	}

	assignedMiddlewareIDs := make(map[string]struct{})
	assignedServiceIDs := make(map[string]struct{})
	hasMTLSResources := false
	hasTLSHardeningResources := false

	for _, res := range resources {
		if res.MTLSEnabled {
			hasMTLSResources = true
		}
		if res.TLSHardeningEnabled && !res.MTLSEnabled {
			hasTLSHardeningResources = true
		}
		for _, mw := range res.Middlewares {
			assignedMiddlewareIDs[mw.ID] = struct{}{}
		}
		if res.CustomServiceID.Valid && res.CustomServiceID.String != "" {
			assignedServiceIDs[res.CustomServiceID.String] = struct{}{}
		}
	}

	var mtlsCfg *mtlsConfigData
	if hasMTLSResources {
		cfg, err := cp.loadGlobalMTLSConfig()
		if err != nil {
			return fmt.Errorf("failed to load global mTLS config: %w", err)
		}
		mtlsCfg = cfg
		if mtlsCfg != nil {
			cp.applyTLSOptions(config, mtlsCfg)
		}
	}

	// Apply TLS hardening options if any resource has it enabled (and not mTLS)
	if hasTLSHardeningResources {
		cp.applyTLSHardeningOptions(config)
	}

	if owned != nil {
		if err := cp.addStandaloneDefinitions(assignedMiddlewareIDs, assignedServiceIDs); err != nil {
			return err
		}
	}

	// Only add MW-manager middlewares that are assigned to resources/routers
	if len(assignedMiddlewareIDs) > 0 {
		if err := cp.applyMiddlewares(config, assignedMiddlewareIDs); err != nil {
			return fmt.Errorf("failed to apply middlewares: %w", err)
		}
	}

	// Add the definitions of the services those resources point at. Without
	// this, applyResourceOverrides sets a router's service to a custom service
	// id whose definition is nowhere in the config, and Traefik drops the
	// router for referencing a service it does not know.
	if len(assignedServiceIDs) > 0 {
		if err := cp.applyServices(config, assignedServiceIDs); err != nil {
			return fmt.Errorf("failed to apply services: %w", err)
		}
	}

	// Apply resource-specific overrides (middleware attachments, priorities, headers, mtls, security)
	if len(resources) > 0 {
		if err := cp.applyResourceOverrides(config, resources, mtlsCfg, securityCfg, owned); err != nil {
			return fmt.Errorf("failed to apply resource overrides: %w", err)
		}
	}

	// Sanitize mtlswhitelist requestHeaders to ensure map type (Traefik plugin is strict)
	cp.sanitizeMTLSWhitelist(config)

	return nil
}

// addStandaloneDefinitions adds to the wanted sets every middleware and every
// service created in this service, for standalone mode. Services the service
// watcher recorded from the upstream are left out: they are Traefik's own, and
// serving them again under this provider would only shadow them.
func (cp *ConfigProxy) addStandaloneDefinitions(middlewareIDs, serviceIDs map[string]struct{}) error {
	records, _, err := loadMiddlewareRecords(cp.db)
	if err != nil {
		return err
	}
	for _, rec := range records {
		middlewareIDs[rec.ID] = struct{}{}
	}

	rows, err := cp.db.Query("SELECT id FROM services WHERE source_type = 'manual'")
	if err != nil {
		return fmt.Errorf("failed to list the services created here: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("failed to read a service id: %w", err)
		}
		serviceIDs[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("failed to list the services created here: %w", err)
	}
	return nil
}

// applyMiddlewares adds custom middlewares from the database
func (cp *ConfigProxy) applyMiddlewares(config *ProxiedTraefikConfig, allowedIDs map[string]struct{}) error {
	records, index, err := loadMiddlewareRecords(cp.db)
	if err != nil {
		return err
	}

	// A chain is served with the middlewares it references, which are not
	// themselves assigned to the resource.
	wanted := withChainMembers(records, index, allowedIDs)

	for _, rec := range records {
		if _, ok := wanted[rec.ID]; !ok {
			continue
		}

		config.HTTP.Middlewares[rec.ObjectName] = middlewareEntryFor(rec, index)

		if shouldLog() {
			log.Printf("Added middleware %s [%s] (%s) to config as %q", rec.Name, rec.ID, rec.Type, rec.ObjectName)
		}
	}

	return nil
}

// applyServices adds the custom services in allowedIDs to the config.
//
// Only the services a resource actually points at are added, for the same
// reason applyMiddlewares restricts itself to assigned middlewares: the
// services table also holds entries discovered from the upstream provider, and
// writing all of them back would overwrite the upstream definition of any
// service whose id collides.
func (cp *ConfigProxy) applyServices(config *ProxiedTraefikConfig, allowedIDs map[string]struct{}) error {
	rows, err := cp.db.Query("SELECT id, name, type, config FROM services")
	if err != nil {
		return fmt.Errorf("failed to fetch services: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, name, typ, configStr string
		if err := rows.Scan(&id, &name, &typ, &configStr); err != nil {
			log.Printf("Failed to scan service: %v", err)
			continue
		}

		if _, ok := allowedIDs[id]; !ok {
			continue
		}

		var serviceConfig map[string]interface{}
		if err := json.Unmarshal([]byte(configStr), &serviceConfig); err != nil {
			log.Printf("Failed to parse service config for %s: %v", name, err)
			continue
		}

		// Use the centralized processing logic from models package
		serviceConfig = models.ProcessServiceConfig(typ, serviceConfig)

		// Determine protocol based on service type and config
		protocol := cp.determineServiceProtocol(typ, serviceConfig)

		serviceEntry := map[string]interface{}{typ: serviceConfig}

		switch protocol {
		case "http":
			config.HTTP.Services[id] = serviceEntry
		case "tcp":
			config.TCP.Services[id] = serviceEntry
		case "udp":
			config.UDP.Services[id] = serviceEntry
		}

		if shouldLog() {
			log.Printf("Added service %s (%s, %s) to config", id, typ, protocol)
		}
	}

	return rows.Err()
}

// applyResourceOverrides applies middleware assignments and other overrides to
// routers. owned, in standalone mode, names the router this service built for
// a resource; that router's priority was set when it was built.
func (cp *ConfigProxy) applyResourceOverrides(config *ProxiedTraefikConfig, resources []*resourceData, mtlsCfg *mtlsConfigData, securityCfg *securityConfigData, owned map[string]string) error {
	for _, resource := range resources {
		var routerKey string
		var router map[string]interface{}
		ownRouter := false
		if name, ok := owned[resource.ID]; ok {
			if r, ok := config.HTTP.Routers[name].(map[string]interface{}); ok {
				routerKey, router, ownRouter = name, r, true
			}
		}

		// In standalone mode a resource's only router is the one built for
		// it. Looking further, by host, would find another resource's copy
		// and put this resource's settings on it.
		if owned != nil && !ownRouter {
			continue
		}

		// First try to find router by pangolin_router_id (direct match)
		if routerKey == "" {
			routerKey, router = cp.findRouterByPangolinID(config.HTTP.Routers, resource.PangolinRouterID)
		}

		// Fall back to host matching if no direct match found
		if routerKey == "" {
			routerKey, router = cp.findMatchingRouter(config.HTTP.Routers, resource.Host)
		}

		if routerKey == "" {
			// No matching router found, might need to create one
			if shouldLog() {
				log.Printf("No matching router found for resource %s (pangolin: %s, host: %s)",
					resource.ID, resource.PangolinRouterID, resource.Host)
			}
			continue
		}

		// Build middleware list (mTLS first, then secure headers, then custom headers, then assigned)
		var newMiddlewares []string

		if resource.MTLSEnabled && mtlsCfg != nil {
			mtlsMiddlewareName, err := cp.ensureResourceMTLSMiddleware(config, resource, mtlsCfg)
			if err != nil {
				log.Printf("Failed to build mTLS middleware for resource %s: %v", resource.ID, err)
			} else if mtlsMiddlewareName != "" {
				newMiddlewares = append(newMiddlewares, mtlsMiddlewareName)

				// Add mTLS TLS options on the router
				if tlsConfig, ok := router["tls"].(map[string]interface{}); ok {
					if _, ok := tlsConfig["options"]; !ok {
						tlsConfig["options"] = "mtls-verify"
					}
				} else {
					router["tls"] = map[string]interface{}{
						"options": "mtls-verify",
					}
				}
			}
		}

		// Apply TLS hardening if enabled for this resource AND mTLS is NOT enabled
		// (mTLS already includes TLS hardening via mtls-verify options)
		if resource.TLSHardeningEnabled && !resource.MTLSEnabled {
			if tlsConfig, ok := router["tls"].(map[string]interface{}); ok {
				tlsConfig["options"] = "tls-hardened"
			} else {
				router["tls"] = map[string]interface{}{
					"options": "tls-hardened",
				}
			}
		}

		// Add secure headers middleware if enabled for this resource
		if resource.SecureHeadersEnabled && securityCfg != nil && securityCfg.SecureHeadersEnabled {
			secureHeadersMiddlewareName := cp.ensureSecureHeadersMiddleware(config, resource, securityCfg)
			if secureHeadersMiddlewareName != "" {
				newMiddlewares = append(newMiddlewares, secureHeadersMiddlewareName)
			}
		}

		// Add custom headers middleware if configured
		if resource.CustomHeaders != "" && resource.CustomHeaders != "{}" && resource.CustomHeaders != "null" {
			var headersMap map[string]string
			if err := json.Unmarshal([]byte(resource.CustomHeaders), &headersMap); err == nil && len(headersMap) > 0 {
				middlewareName := util.TraefikObjectName(fmt.Sprintf("%s-customheaders", resource.ID))
				config.HTTP.Middlewares[middlewareName] = map[string]interface{}{
					"headers": map[string]interface{}{"customRequestHeaders": headersMap},
				}
				newMiddlewares = append(newMiddlewares, middlewareName)
			}
		}

		// Build a combined list of internal + external middlewares sorted by priority
		type middlewareEntry struct {
			Name     string
			Priority int
		}
		var allAssigned []middlewareEntry
		for _, mw := range resource.Middlewares {
			// The router must name the middleware the way the configuration
			// declares it, which is the sanitised id. Naming it by its display
			// name is what left a chain built in the UI pointing at nothing.
			objectName := util.TraefikObjectName(mw.ID)
			if objectName == "" {
				log.Printf("Skipping middleware %q (%s) on resource %s: its id has no characters Traefik accepts in a name", mw.Name, mw.ID, resource.ID)
				continue
			}
			allAssigned = append(allAssigned, middlewareEntry{Name: objectName, Priority: mw.Priority})
		}
		for _, ext := range resource.ExternalMiddlewares {
			allAssigned = append(allAssigned, middlewareEntry(ext))
		}
		// Sort by priority (highest first) for consistent ordering
		sort.SliceStable(allAssigned, func(i, j int) bool {
			return allAssigned[i].Priority > allAssigned[j].Priority
		})

		// Add all assigned middlewares (internal by ID, external by name)
		for _, entry := range allAssigned {
			newMiddlewares = append(newMiddlewares, entry.Name)
		}

		// Get existing middlewares from router
		existingMiddlewares := cp.getRouterMiddlewares(router)

		// Merge middlewares (MW-manager additions first, then existing)
		finalMiddlewares := newMiddlewares
		for _, em := range existingMiddlewares {
			// Avoid duplicates
			found := false
			for _, nm := range newMiddlewares {
				if em == nm {
					found = true
					break
				}
			}
			if !found {
				finalMiddlewares = append(finalMiddlewares, em)
			}
		}

		// Update router
		if len(finalMiddlewares) > 0 {
			router["middlewares"] = finalMiddlewares
		}

		// Update priority if customized
		if resource.RouterPriority != 100 && !ownRouter {
			router["priority"] = resource.RouterPriority
		}

		// Update custom service if configured
		if resource.CustomServiceID.Valid && resource.CustomServiceID.String != "" {
			router["service"] = resource.CustomServiceID.String
		}

		config.HTTP.Routers[routerKey] = router

		if shouldLog() {
			log.Printf("Applied overrides to router %s (resource: %s)", routerKey, resource.ID)
		}
	}

	return nil
}

// ensureResourceMTLSMiddleware builds and registers a per-resource mtlswhitelist middleware
func (cp *ConfigProxy) ensureResourceMTLSMiddleware(config *ProxiedTraefikConfig, resource *resourceData, mtlsCfg *mtlsConfigData) (string, error) {
	if mtlsCfg == nil || mtlsCfg.CACertPath == "" {
		return "", fmt.Errorf("mTLS enabled for resource %s but no CA certificate configured", resource.ID)
	}

	pluginConfig := map[string]interface{}{
		"caFiles": []string{mtlsCfg.CACertPath},
	}

	if len(mtlsCfg.Rules) > 0 {
		pluginConfig["rules"] = append([]interface{}{}, mtlsCfg.Rules...)
	}
	if len(mtlsCfg.RequestHeaders) > 0 {
		pluginConfig["requestHeaders"] = mtlsCfg.RequestHeaders
	}
	if mtlsCfg.RejectMessage != "" || mtlsCfg.RejectCode > 0 {
		code := mtlsCfg.RejectCode
		if code == 0 {
			code = 403
		}
		entry := map[string]interface{}{
			"code": code,
		}
		if mtlsCfg.RejectMessage != "" {
			entry["message"] = mtlsCfg.RejectMessage
		}
		pluginConfig["rejectMessage"] = entry
	}
	if mtlsCfg.RefreshInterval != "" {
		pluginConfig["refreshInterval"] = mtlsCfg.RefreshInterval
	}

	// Resource-level overrides
	if resource.MTLSRules.Valid && strings.TrimSpace(resource.MTLSRules.String) != "" {
		var rules []interface{}
		if err := json.Unmarshal([]byte(resource.MTLSRules.String), &rules); err == nil {
			pluginConfig["rules"] = rules
		} else {
			log.Printf("Failed to parse mtls_rules for resource %s: %v", resource.ID, err)
		}
	}

	if resource.MTLSRequestHdrs.Valid && strings.TrimSpace(resource.MTLSRequestHdrs.String) != "" {
		var headers map[string]string
		if err := json.Unmarshal([]byte(resource.MTLSRequestHdrs.String), &headers); err == nil && len(headers) > 0 {
			pluginConfig["requestHeaders"] = headers
		} else if err != nil {
			log.Printf("Failed to parse mtls_request_headers for resource %s: %v", resource.ID, err)
		}
	}

	// Reject message + code
	if (resource.MTLSRejectMsg.Valid && strings.TrimSpace(resource.MTLSRejectMsg.String) != "") || resource.MTLSRejectCode.Valid {
		code := mtlsCfg.RejectCode
		if resource.MTLSRejectCode.Valid {
			code = int(resource.MTLSRejectCode.Int64)
		}
		if code == 0 {
			code = 403
		}
		entry := map[string]interface{}{
			"code": code,
		}
		if resource.MTLSRejectMsg.Valid && strings.TrimSpace(resource.MTLSRejectMsg.String) != "" {
			entry["message"] = resource.MTLSRejectMsg.String
		}
		pluginConfig["rejectMessage"] = entry
	}

	if resource.MTLSRefresh.Valid && strings.TrimSpace(resource.MTLSRefresh.String) != "" {
		pluginConfig["refreshInterval"] = resource.MTLSRefresh.String
	}

	if resource.MTLSExternal.Valid && strings.TrimSpace(resource.MTLSExternal.String) != "" {
		var external map[string]interface{}
		if err := json.Unmarshal([]byte(resource.MTLSExternal.String), &external); err == nil {
			pluginConfig["externalData"] = external
		} else {
			log.Printf("Failed to parse mtls_external_data for resource %s: %v", resource.ID, err)
		}
	}

	middlewareName := util.TraefikObjectName(fmt.Sprintf("%s-mtlsauth", resource.ID))
	config.HTTP.Middlewares[middlewareName] = map[string]interface{}{
		"plugin": map[string]interface{}{
			"mtlswhitelist": pluginConfig,
		},
	}

	return middlewareName, nil
}

// fetchResourceData loads active resources and their middleware assignments
func (cp *ConfigProxy) fetchResourceData() ([]*resourceData, error) {
	query := `
		SELECT r.id, COALESCE(r.pangolin_router_id, r.id), r.host, r.service_id, r.entrypoints, r.tls_domains,
		       r.custom_headers, r.router_priority, r.source_type, r.mtls_enabled,
		       r.mtls_rules, r.mtls_request_headers, r.mtls_reject_message, r.mtls_reject_code,
		       r.mtls_refresh_interval, r.mtls_external_data,
		       COALESCE(r.tls_hardening_enabled, 0), COALESCE(r.secure_headers_enabled, 0),
		       rm.middleware_id, rm.priority, m.name as middleware_name,
		       rs.service_id as custom_service_id
		FROM resources r
		LEFT JOIN resource_middlewares rm ON r.id = rm.resource_id
		LEFT JOIN middlewares m ON rm.middleware_id = m.id
		LEFT JOIN resource_services rs ON r.id = rs.resource_id
		WHERE r.status = 'active'
		ORDER BY r.id, rm.priority DESC
	`
	rows, err := cp.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	resourceMap := make(map[string]*resourceData)

	for rows.Next() {
		var rID, pangolinRouterID, host, serviceID, entrypoints, tlsDomains, customHeaders, sourceType string
		var routerPriority sql.NullInt64
		var mtlsEnabled, tlsHardeningEnabled, secureHeadersEnabled int
		var middlewareID sql.NullString
		var middlewarePriority sql.NullInt64
		var middlewareName sql.NullString
		var customServiceID sql.NullString
		var mtlsRules, mtlsRequestHeaders, mtlsRejectMessage, mtlsRefreshInterval, mtlsExternalData sql.NullString
		var mtlsRejectCode sql.NullInt64

		err := rows.Scan(
			&rID, &pangolinRouterID, &host, &serviceID, &entrypoints, &tlsDomains,
			&customHeaders, &routerPriority, &sourceType, &mtlsEnabled,
			&mtlsRules, &mtlsRequestHeaders, &mtlsRejectMessage, &mtlsRejectCode,
			&mtlsRefreshInterval, &mtlsExternalData,
			&tlsHardeningEnabled, &secureHeadersEnabled,
			&middlewareID, &middlewarePriority, &middlewareName, &customServiceID,
		)
		if err != nil {
			log.Printf("Failed to scan resource: %v", err)
			continue
		}

		data, exists := resourceMap[rID]
		if !exists {
			priority := 100
			if routerPriority.Valid {
				priority = int(routerPriority.Int64)
			}
			data = &resourceData{
				ID:                   rID,
				PangolinRouterID:     pangolinRouterID,
				Host:                 host,
				ServiceID:            serviceID,
				Entrypoints:          entrypoints,
				TLSDomains:           tlsDomains,
				CustomHeaders:        customHeaders,
				RouterPriority:       priority,
				SourceType:           sourceType,
				MTLSEnabled:          mtlsEnabled == 1,
				TLSHardeningEnabled:  tlsHardeningEnabled == 1,
				SecureHeadersEnabled: secureHeadersEnabled == 1,
				CustomServiceID:      customServiceID,
				MTLSRules:            mtlsRules,
				MTLSRequestHdrs:      mtlsRequestHeaders,
				MTLSRejectMsg:        mtlsRejectMessage,
				MTLSRejectCode:       mtlsRejectCode,
				MTLSRefresh:          mtlsRefreshInterval,
				MTLSExternal:         mtlsExternalData,
			}
			resourceMap[rID] = data
		}

		if middlewareID.Valid {
			mwPriority := 100
			if middlewarePriority.Valid {
				mwPriority = int(middlewarePriority.Int64)
			}
			mwName := middlewareID.String // fallback to ID if name not available
			if middlewareName.Valid && middlewareName.String != "" {
				mwName = middlewareName.String
			}
			data.Middlewares = append(data.Middlewares, middlewareWithPriority{
				ID:       middlewareID.String,
				Name:     mwName,
				Priority: mwPriority,
			})
		}
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Load external (Traefik-native) middleware assignments
	extRows, err := cp.db.Query(
		"SELECT resource_id, middleware_name, priority FROM resource_external_middlewares ORDER BY resource_id, priority DESC",
	)
	// These assignments are failed closed. An incomplete read would emit a
	// router with some of its middlewares missing, and a dropped middleware is
	// often the one enforcing an allowlist or an auth step, so the caller gets
	// an error and serves the last good config instead of a weakened one.
	if err != nil {
		return nil, fmt.Errorf("failed to fetch external middlewares: %w", err)
	}
	defer extRows.Close()
	for extRows.Next() {
		var resID, name string
		var priority int
		if err := extRows.Scan(&resID, &name, &priority); err != nil {
			return nil, fmt.Errorf("failed to scan external middleware: %w", err)
		}
		if data, ok := resourceMap[resID]; ok {
			data.ExternalMiddlewares = append(data.ExternalMiddlewares, externalMiddlewareRef{
				Name:     name,
				Priority: priority,
			})
		}
	}
	if err := extRows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read external middlewares: %w", err)
	}

	resources := make([]*resourceData, 0, len(resourceMap))
	for _, id := range slices.Sorted(maps.Keys(resourceMap)) {
		resources = append(resources, resourceMap[id])
	}
	return resources, nil
}

// loadGlobalMTLSConfig retrieves global mTLS settings (including plugin defaults).
func (cp *ConfigProxy) loadGlobalMTLSConfig() (*mtlsConfigData, error) {
	var enabled int
	var caCertPath string
	var middlewareRules, middlewareRequestHeaders, middlewareRejectMessage sql.NullString
	var middlewareRefreshInterval sql.NullInt64

	err := cp.db.QueryRow(`
		SELECT enabled, ca_cert_path, middleware_rules, middleware_request_headers,
		       middleware_reject_message, middleware_refresh_interval
		FROM mtls_config WHERE id = 1
	`).Scan(&enabled, &caCertPath, &middlewareRules, &middlewareRequestHeaders,
		&middlewareRejectMessage, &middlewareRefreshInterval)

	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to check mTLS config: %w", err)
	}

	if enabled != 1 || caCertPath == "" {
		return nil, nil
	}

	cfg := &mtlsConfigData{
		CACertPath: caCertPath,
		RejectCode: 403,
	}

	if middlewareRules.Valid && middlewareRules.String != "" {
		var rules []interface{}
		if err := json.Unmarshal([]byte(middlewareRules.String), &rules); err == nil {
			cfg.Rules = rules
		}
	}

	if middlewareRequestHeaders.Valid && middlewareRequestHeaders.String != "" {
		var headers map[string]string
		if err := json.Unmarshal([]byte(middlewareRequestHeaders.String), &headers); err == nil && len(headers) > 0 {
			cfg.RequestHeaders = headers
		}
	}

	if middlewareRejectMessage.Valid && middlewareRejectMessage.String != "" {
		cfg.RejectMessage = middlewareRejectMessage.String
	}

	if middlewareRefreshInterval.Valid && middlewareRefreshInterval.Int64 > 0 {
		cfg.RefreshInterval = fmt.Sprintf("%ds", middlewareRefreshInterval.Int64)
	}

	return cfg, nil
}

// applyTLSOptions adds TLS options for mTLS verification with hardened security settings
func (cp *ConfigProxy) applyTLSOptions(config *ProxiedTraefikConfig, mtlsCfg *mtlsConfigData) {
	if mtlsCfg == nil || mtlsCfg.CACertPath == "" {
		return
	}

	config.TLS.Options["mtls-verify"] = map[string]interface{}{
		"clientAuth": map[string]interface{}{
			"caFiles":        []string{mtlsCfg.CACertPath},
			"clientAuthType": "VerifyClientCertIfGiven",
		},
		"minVersion": "VersionTLS12",
		"maxVersion": "VersionTLS13",
		"sniStrict":  true,
		"cipherSuites": []string{
			"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256",
			"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256",
			"TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384",
			"TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384",
			"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256",
			"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256",
		},
		"curvePreferences": []string{
			"X25519",
			"CurveP384",
			"CurveP521",
		},
	}
}

// findRouterByPangolinID finds a router by its Pangolin router ID (direct name match).
// Prefers the main websecure router over redirect routers (-redirect suffix).
func (cp *ConfigProxy) findRouterByPangolinID(routers map[string]interface{}, pangolinRouterID string) (string, map[string]interface{}) {
	if pangolinRouterID == "" {
		return "", nil
	}

	// Try direct match first
	if routerConfig, ok := routers[pangolinRouterID]; ok {
		if router, ok := routerConfig.(map[string]interface{}); ok {
			// Verify it's not a redirect router - prefer websecure
			if !strings.HasSuffix(pangolinRouterID, "-redirect") {
				return pangolinRouterID, router
			}
		}
	}

	// Try to find the non-redirect version
	// If pangolinRouterID ends with "-redirect", try the base name
	baseName := strings.TrimSuffix(pangolinRouterID, "-redirect")
	if baseName != pangolinRouterID {
		if routerConfig, ok := routers[baseName]; ok {
			if router, ok := routerConfig.(map[string]interface{}); ok {
				return baseName, router
			}
		}
	}

	// Try the -redirect version if we have the base name
	redirectName := pangolinRouterID + "-redirect"
	if routerConfig, ok := routers[redirectName]; ok {
		if router, ok := routerConfig.(map[string]interface{}); ok {
			// But only return redirect router if we can't find the main one
			if _, ok := routers[pangolinRouterID]; !ok {
				return redirectName, router
			}
		}
	}

	// Return direct match even if it's a redirect router (better than nothing)
	if routerConfig, ok := routers[pangolinRouterID]; ok {
		if router, ok := routerConfig.(map[string]interface{}); ok {
			return pangolinRouterID, router
		}
	}

	return "", nil
}

// findMatchingRouter finds the router a host belongs to, for a resource whose
// stored router id no longer matches. It only reads the Host(...) predicate.
//
// A main router (no -redirect suffix) is preferred, so overrides land on the
// router that carries the traffic and not on the HTTP to HTTPS redirect. When
// more than one main router names the host, as Pangolin's multi-target path
// routing produces (one resource, several PathPrefix routers on one host),
// the host cannot say which router the resource owns. Picking one would put
// the resource's priority on an unrelated sibling and reorder the catch-all
// against the specific route (#113), so there is no match and the caller
// leaves Pangolin's routers as they are.
func (cp *ConfigProxy) findMatchingRouter(routers map[string]interface{}, host string) (string, map[string]interface{}) {
	// Host matching regex
	hostRegex := regexp.MustCompile(`Host\(\x60([^` + "`" + `]+)\x60\)`)

	// Collect every router whose rule names this host, in a fixed order.
	//
	// Ranging over the map directly and returning the first acceptable match
	// is what made this selection flap: Go randomises map iteration, so with
	// two routers for one host the answer changed between reads of the same
	// data, and so did the priority written onto the resource. Sorting the
	// names before the scan, and then ranking the matches, means the same
	// input always produces the same answer.
	type matchedRouter struct {
		name   string
		router map[string]interface{}
		rank   int
	}
	var matches []matchedRouter

	for _, routerName := range sortedKeys(routers) {
		router, ok := routers[routerName].(map[string]interface{})
		if !ok {
			continue
		}

		rule, ok := router["rule"].(string)
		if !ok {
			continue
		}

		// Extract host from rule
		hostMatches := hostRegex.FindStringSubmatch(rule)
		if len(hostMatches) > 1 && hostMatches[1] == host {
			matches = append(matches, matchedRouter{
				name:   routerName,
				router: router,
				rank:   routerRank(routerName, cp.getRouterEntryPoints(router)),
			})
		}
	}

	if len(matches) == 0 {
		return "", nil
	}

	var main []matchedRouter
	for _, m := range matches {
		if !strings.HasSuffix(m.name, "-redirect") {
			main = append(main, m)
		}
	}
	switch len(main) {
	case 1:
		return main[0].name, main[0].router
	case 0:
		// Only redirects name the host. Rank, then name, so the same input
		// always gives the same answer.
		sort.SliceStable(matches, func(i, j int) bool {
			if matches[i].rank != matches[j].rank {
				return matches[i].rank < matches[j].rank
			}
			return matches[i].name < matches[j].name
		})
		return matches[0].name, matches[0].router
	default:
		slog.Warn("host is served by more than one router; leaving them unchanged",
			"host", host, "routers", len(main))
		return "", nil
	}
}

// routerRank orders the kinds of router that can match one host. A lower rank
// wins. The main router is the one an override belongs on; a redirect router
// exists only to send a plain request to the secure entrypoint, so attaching
// middlewares or a priority to it would apply them to the redirect rather than
// to the traffic.
func routerRank(name string, entryPoints []string) int {
	redirect := strings.HasSuffix(name, "-redirect")
	secure := false
	for _, ep := range entryPoints {
		if ep == "websecure" {
			secure = true
			break
		}
	}
	switch {
	case !redirect && secure:
		return 0
	case !redirect:
		return 1
	case secure:
		return 2
	default:
		return 3
	}
}

// sortedKeys returns a map's keys in ascending order, so a scan over it is
// repeatable. Go randomises map iteration deliberately, which is fine until
// the first acceptable element is taken as the answer.
func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// getRouterEntryPoints extracts the entryPoints list from a router config
func (cp *ConfigProxy) getRouterEntryPoints(router map[string]interface{}) []string {
	entryPoints, ok := router["entryPoints"]
	if !ok {
		return nil
	}

	switch v := entryPoints.(type) {
	case []interface{}:
		result := make([]string, 0, len(v))
		for _, ep := range v {
			if s, ok := ep.(string); ok {
				result = append(result, s)
			}
		}
		return result
	case []string:
		return v
	default:
		return nil
	}
}

// getRouterMiddlewares extracts the middleware list from a router config
func (cp *ConfigProxy) getRouterMiddlewares(router map[string]interface{}) []string {
	middlewares, ok := router["middlewares"]
	if !ok {
		return nil
	}

	switch v := middlewares.(type) {
	case []interface{}:
		result := make([]string, 0, len(v))
		for _, m := range v {
			if s, ok := m.(string); ok {
				result = append(result, s)
			}
		}
		return result
	case []string:
		return v
	default:
		return nil
	}
}

// determineServiceProtocol determines which protocol section a service belongs to
func (cp *ConfigProxy) determineServiceProtocol(serviceType string, config map[string]interface{}) string {
	if serviceType == string(models.LoadBalancerType) {
		if servers, ok := config["servers"].([]interface{}); ok {
			for _, s := range servers {
				if serverMap, ok := s.(map[string]interface{}); ok {
					if _, hasAddress := serverMap["address"]; hasAddress {
						return "tcp"
					}
					if _, hasURL := serverMap["url"]; hasURL {
						return "http"
					}
				}
			}
		}
	}
	return "http"
}

// sanitizeMTLSWhitelist ensures requestHeaders is a map for all mtlswhitelist middlewares
func (cp *ConfigProxy) sanitizeMTLSWhitelist(config *ProxiedTraefikConfig) {
	if config == nil || config.HTTP == nil {
		return
	}
	for key, mw := range config.HTTP.Middlewares {
		mwMap, ok := mw.(map[string]interface{})
		if !ok {
			continue
		}
		pluginVal, ok := mwMap["plugin"].(map[string]interface{})
		if !ok {
			continue
		}
		mtlsVal, ok := pluginVal["mtlswhitelist"].(map[string]interface{})
		if !ok {
			continue
		}
		if rh, exists := mtlsVal["requestHeaders"]; exists {
			switch v := rh.(type) {
			case map[string]interface{}:
				// ok
				if len(v) == 0 {
					delete(mtlsVal, "requestHeaders")
				}
			case map[string]string:
				if len(v) == 0 {
					delete(mtlsVal, "requestHeaders")
				} else {
					mtlsVal["requestHeaders"] = v
				}
			case string:
				// Traefik plugin expects a map; replace string with empty map
				delete(mtlsVal, "requestHeaders")
				if shouldLog() {
					log.Printf("Sanitized mtlswhitelist.requestHeaders for middleware %s (was string)", key)
				}
			default:
				delete(mtlsVal, "requestHeaders")
				if shouldLog() {
					log.Printf("Sanitized mtlswhitelist.requestHeaders for middleware %s (was %T)", key, v)
				}
			}
		}
	}
}

// normalizeRouterOrder converts all HTTP routers to OrderedRouter structs
// to ensure consistent JSON field ordering matching Pangolin's output.
func (cp *ConfigProxy) normalizeRouterOrder(config *ProxiedTraefikConfig) {
	if config == nil || config.HTTP == nil || config.HTTP.Routers == nil {
		return
	}

	for routerKey, routerVal := range config.HTTP.Routers {
		router, ok := routerVal.(map[string]interface{})
		if !ok {
			continue
		}

		ordered := cp.mapToOrderedRouter(router)
		config.HTTP.Routers[routerKey] = ordered
	}
}

// mapToOrderedRouter converts a router map to OrderedRouter, keeping every
// field it does not name in Extra.
func (cp *ConfigProxy) mapToOrderedRouter(router map[string]interface{}) *OrderedRouter {
	ordered := &OrderedRouter{
		Extra: collectExtra(router, "entryPoints", "middlewares", "service", "rule", "priority", "tls"),
	}

	// EntryPoints
	if eps, ok := router["entryPoints"]; ok {
		if list, ok := stringList(eps); ok && len(list) > 0 {
			ordered.EntryPoints = list
		} else {
			// An empty list the upstream sent is kept as it stands: a field
			// written out as absent is not the field that arrived.
			ordered.keepRaw("entryPoints", eps)
		}
	}

	// Middlewares
	if mws, ok := router["middlewares"]; ok {
		if list, ok := stringList(mws); ok && len(list) > 0 {
			ordered.Middlewares = list
		} else {
			ordered.keepRaw("middlewares", mws)
		}
	}

	// Service
	if svc, ok := router["service"]; ok {
		if name, ok := svc.(string); ok && name != "" {
			ordered.Service = name
		} else {
			ordered.keepRaw("service", svc)
		}
	}

	// Rule
	if rule, ok := router["rule"]; ok {
		if expr, ok := rule.(string); ok && expr != "" {
			ordered.Rule = expr
		} else {
			ordered.keepRaw("rule", rule)
		}
	}

	// Priority
	if priority, ok := router["priority"]; ok {
		parsed, readable := intValue(priority)
		if readable && parsed != 0 {
			ordered.Priority = parsed
		} else {
			ordered.keepRaw("priority", priority)
		}
	}

	// TLS. A tls value that is not an object (Traefik accepts `tls: true` from
	// some providers) is kept as it stands rather than reshaped into one.
	if tlsVal, ok := router["tls"]; ok {
		switch tls := tlsVal.(type) {
		case map[string]interface{}:
			ordered.TLS = cp.mapToOrderedTLS(tls)
		default:
			ordered.keepRaw("tls", tlsVal)
		}
	}

	return ordered
}

// keepRaw records the upstream's own value for a named field.
func (r *OrderedRouter) keepRaw(name string, value interface{}) {
	if r.Raw == nil {
		r.Raw = make(map[string]interface{}, 1)
	}
	r.Raw[name] = value
}

// keepRaw records the upstream's own value for a named field.
func (t *OrderedTLSConfig) keepRaw(name string, value interface{}) {
	if t.Raw == nil {
		t.Raw = make(map[string]interface{}, 1)
	}
	t.Raw[name] = value
}

// mapToOrderedTLS converts a map[string]interface{} TLS config to OrderedTLSConfig
func (cp *ConfigProxy) mapToOrderedTLS(tls map[string]interface{}) *OrderedTLSConfig {
	ordered := &OrderedTLSConfig{
		Extra: collectExtra(tls, "certResolver", "domains", "options"),
	}

	// CertResolver
	if cr, ok := tls["certResolver"]; ok {
		if name, ok := cr.(string); ok && name != "" {
			ordered.CertResolver = name
		} else {
			ordered.keepRaw("certResolver", cr)
		}
	}

	// Domains. Traefik's own shape is a list of objects carrying `main` and
	// `sans`, so each entry is kept whole: reading only the strings dropped
	// every domain Pangolin sends for a wildcard certificate.
	if domains, ok := tls["domains"]; ok {
		switch v := domains.(type) {
		case []interface{}:
			ordered.Domains = v
		case []string:
			for _, d := range v {
				ordered.Domains = append(ordered.Domains, d)
			}
		default:
			ordered.keepRaw("domains", domains)
		}
		if len(ordered.Domains) == 0 {
			ordered.keepRaw("domains", domains)
		}
	}

	// Options
	if opts, ok := tls["options"]; ok {
		if name, ok := opts.(string); ok && name != "" {
			ordered.Options = name
		} else {
			ordered.keepRaw("options", opts)
		}
	}

	return ordered
}

// normalizeMiddlewareOrder gives the HTTP middlewares the field order the
// upstream uses, so two renders of one configuration read the same.
//
// Every middleware goes through it, whatever its type. The conversion used to
// be skipped for anything carrying a field OrderedMiddleware did not name,
// because the conversion would have dropped that field; OrderedMiddleware now
// keeps the rest in Extra, so there is nothing left to opt out of.
func (cp *ConfigProxy) normalizeMiddlewareOrder(config *ProxiedTraefikConfig) {
	if config == nil || config.HTTP == nil || config.HTTP.Middlewares == nil {
		return
	}

	for mwKey, mwVal := range config.HTTP.Middlewares {
		mw, ok := mwVal.(map[string]interface{})
		if !ok {
			continue
		}
		config.HTTP.Middlewares[mwKey] = cp.mapToOrderedMiddleware(mw)
	}
}

// mapToOrderedMiddleware converts a middleware map to OrderedMiddleware,
// keeping every field it does not name in Extra.
func (cp *ConfigProxy) mapToOrderedMiddleware(mw map[string]interface{}) *OrderedMiddleware {
	ordered := &OrderedMiddleware{
		Extra: collectExtra(mw, "redirectScheme", "plugin", "headers"),
	}

	// RedirectScheme (comes first in Pangolin output)
	if rs, ok := mw["redirectScheme"].(map[string]interface{}); ok {
		ordered.RedirectScheme = rs
	}

	// Plugin (comes second in Pangolin output)
	if plugin, ok := mw["plugin"].(map[string]interface{}); ok {
		ordered.Plugin = plugin
	}

	// Headers (for custom headers middleware)
	if headers, ok := mw["headers"].(map[string]interface{}); ok {
		ordered.Headers = headers
	}

	return ordered
}

// loadSecurityConfig loads global security configuration from the database
func (cp *ConfigProxy) loadSecurityConfig() (*securityConfigData, error) {
	var tlsHardeningEnabled, secureHeadersEnabled int
	var xContentTypeOptions, xFrameOptions, xXSSProtection, hsts, referrerPolicy, csp, permissionsPolicy string

	err := cp.db.QueryRow(`
		SELECT tls_hardening_enabled, secure_headers_enabled,
		       secure_headers_x_content_type_options, secure_headers_x_frame_options,
		       secure_headers_x_xss_protection, secure_headers_hsts,
		       secure_headers_referrer_policy, secure_headers_csp,
		       secure_headers_permissions_policy
		FROM security_config WHERE id = 1
	`).Scan(
		&tlsHardeningEnabled, &secureHeadersEnabled,
		&xContentTypeOptions, &xFrameOptions,
		&xXSSProtection, &hsts,
		&referrerPolicy, &csp,
		&permissionsPolicy,
	)

	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Return defaults
			return &securityConfigData{
				TLSHardeningEnabled:  false,
				SecureHeadersEnabled: false,
				SecureHeaders:        models.DefaultSecureHeaders(),
			}, nil
		}
		return nil, fmt.Errorf("failed to load security config: %w", err)
	}

	return &securityConfigData{
		TLSHardeningEnabled:  tlsHardeningEnabled == 1,
		SecureHeadersEnabled: secureHeadersEnabled == 1,
		SecureHeaders: models.SecureHeadersConfig{
			XContentTypeOptions: xContentTypeOptions,
			XFrameOptions:       xFrameOptions,
			XXSSProtection:      xXSSProtection,
			HSTS:                hsts,
			ReferrerPolicy:      referrerPolicy,
			CSP:                 csp,
			PermissionsPolicy:   permissionsPolicy,
		},
	}, nil
}

// applyTLSHardeningOptions adds TLS options for hardened security (without client auth)
func (cp *ConfigProxy) applyTLSHardeningOptions(config *ProxiedTraefikConfig) {
	config.TLS.Options["tls-hardened"] = models.TLSHardeningOptions()
}

// ensureSecureHeadersMiddleware creates and registers a secure headers middleware for a resource
func (cp *ConfigProxy) ensureSecureHeadersMiddleware(config *ProxiedTraefikConfig, resource *resourceData, securityCfg *securityConfigData) string {
	if securityCfg == nil {
		return ""
	}

	customResponseHeaders := make(map[string]string)

	// Only add headers that have values configured
	if securityCfg.SecureHeaders.XContentTypeOptions != "" {
		customResponseHeaders["X-Content-Type-Options"] = securityCfg.SecureHeaders.XContentTypeOptions
	}
	if securityCfg.SecureHeaders.XFrameOptions != "" {
		customResponseHeaders["X-Frame-Options"] = securityCfg.SecureHeaders.XFrameOptions
	}
	if securityCfg.SecureHeaders.XXSSProtection != "" {
		customResponseHeaders["X-XSS-Protection"] = securityCfg.SecureHeaders.XXSSProtection
	}
	if securityCfg.SecureHeaders.HSTS != "" {
		customResponseHeaders["Strict-Transport-Security"] = securityCfg.SecureHeaders.HSTS
	}
	if securityCfg.SecureHeaders.ReferrerPolicy != "" {
		customResponseHeaders["Referrer-Policy"] = securityCfg.SecureHeaders.ReferrerPolicy
	}
	if securityCfg.SecureHeaders.CSP != "" {
		customResponseHeaders["Content-Security-Policy"] = securityCfg.SecureHeaders.CSP
	}
	if securityCfg.SecureHeaders.PermissionsPolicy != "" {
		customResponseHeaders["Permissions-Policy"] = securityCfg.SecureHeaders.PermissionsPolicy
	}

	// Skip if no headers configured
	if len(customResponseHeaders) == 0 {
		return ""
	}

	middlewareName := util.TraefikObjectName(fmt.Sprintf("%s-secureheaders", resource.ID))
	config.HTTP.Middlewares[middlewareName] = map[string]interface{}{
		"headers": map[string]interface{}{
			"customResponseHeaders": customResponseHeaders,
		},
	}

	return middlewareName
}
