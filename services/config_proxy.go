package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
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

	// upstream is the document exactly as Pangolin sent it, and verbatim is
	// set to it when the merge changed nothing, so Traefik then receives
	// Pangolin's own bytes rather than a re-encoding of them.
	upstream []byte
	verbatim []byte
	// omitUntil is when the earliest Traefik read this build left a
	// router's own middleware out on stops counting; zero if it left none
	// out. Neither the cache nor the last good build outlives it.
	omitUntil time.Time
	// Original routers depending on the shared option without enforcing
	// the corresponding middleware. Keep this evidence on re-merges too.
	unsafeOrigins []ProxyWarning
}

// omissionsExpired reports whether a middleware this build left out rests on
// a Traefik read that no longer counts.
func (c *ProxiedTraefikConfig) omissionsExpired(now time.Time) bool {
	return c != nil && !c.omitUntil.IsZero() && !now.Before(c.omitUntil)
}

// Verbatim returns the upstream's own bytes when this configuration is the
// upstream's unchanged. The caller writes them as they are: encoding/json
// would re-escape characters such as & in a rule.
func (c *ProxiedTraefikConfig) Verbatim() ([]byte, bool) {
	if c == nil || len(c.verbatim) == 0 {
		return nil, false
	}
	return c.verbatim, true
}

// HTTPConfig represents HTTP configuration section
type HTTPConfig struct {
	Middlewares       map[string]interface{}     `json:"middlewares,omitempty"`
	Routers           map[string]interface{}     `json:"routers,omitempty"`
	Services          map[string]interface{}     `json:"services,omitempty"`
	ServersTransports map[string]interface{}     `json:"serversTransports,omitempty"`
	Extra             map[string]json.RawMessage `json:"-"`

	// routerTLS holds each upstream router's tls value as sent, so a router
	// whose TLS this service leaves alone is written with the upstream's
	// bytes.
	routerTLS map[string]json.RawMessage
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
	// Options holds the upstream's options as json.RawMessage, written back
	// byte for byte, and this service's own as plain values.
	Options map[string]interface{}     `json:"options,omitempty"`
	Extra   map[string]json.RawMessage `json:"-"`

	// sentOptions records that the upstream wrote an options key, even an
	// empty one, so it is written back rather than dropped.
	sentOptions bool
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
	// entrypoints, when set, says which middlewares Traefik's entry points
	// already add, so a router is not served a second copy of one.
	entrypoints func() *EntrypointSnapshot

	// Caching
	cache         *ProxiedTraefikConfig
	cacheExpiry   time.Time
	cacheDuration time.Duration
	cacheMutex    sync.RWMutex
	// generation counts invalidations, and started counts builds begun,
	// both under cacheMutex. A build is cached only if no invalidation came
	// while it ran and no build started after it has been cached already, so
	// a slow build cannot put back a configuration a change has replaced.
	generation      uint64
	cacheGeneration uint64
	// cacheBase is the cached build's base before its merge, so that while
	// the upstream cannot be read, the build can be merged again once a
	// Traefik read it left a middleware out on stops counting.
	cacheBase *baseCopy
	// coverage counts changes to what Traefik's entry points are read to
	// add, and cacheCoverage is the count the cached build was merged under.
	// Such a change ends the cache like an invalidation, but leaves the
	// cached build and its base standing for the source and settings, so
	// while the upstream cannot be read they are merged again against it.
	coverage      uint64
	cacheCoverage uint64
	started       uint64
	published     uint64
	// warnings are the overrides the last merge left out, kept with the
	// cache they describe.
	warnings []ProxyWarning
	// pangolinMTLS names the resources the last merge found under
	// Pangolin's own mutual TLS, kept with the cache like warnings.
	pangolinMTLS []string

	// now, when set by a test, is the proxy's clock: it decides what the
	// cache still covers and whether a Traefik read still counts.
	now func() time.Time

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
		logOutcome(ctx, &cp.builds, "build", nil, "", buildWorksAgain)
	case stale:
		logOutcome(ctx, &cp.builds, "build", err, buildFailedStale, "")
		return config, nil
	default:
		logOutcome(ctx, &cp.builds, "build", err, buildFailedNone, "")
	}
	return config, err
}

// mergedConfig returns the cached configuration while it is fresh and builds
// a new one otherwise. When the upstream cannot be fetched it returns the last
// configuration built, if there is one, with stale set and the error.
func (cp *ConfigProxy) mergedConfig(ctx context.Context) (config *ProxiedTraefikConfig, stale bool, err error) {
	return cp.buildConfig(ctx, nil)
}

// baseCopy is a build's base configuration as it was before the merge, kept
// so the build can be made again from it without asking the upstream twice.
// generation is the one it was read under: once the cache is invalidated, as
// when the data source changes, it no longer counts.
type baseCopy struct {
	unsafeOrigins []ProxyWarning
	raw           []byte
	pangolin      bool
	owned         map[string]string
	generation    uint64
}

// copyBase keeps the base configuration of a build. Pangolin's own bytes are
// already kept with it; a standalone base is encoded, with which router each
// resource owns.
func copyBase(config *ProxiedTraefikConfig, owned map[string]string, generation uint64) *baseCopy {
	if owned == nil && len(config.upstream) > 0 {
		return &baseCopy{raw: config.upstream, pangolin: true, generation: generation}
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return nil
	}
	return &baseCopy{raw: raw, owned: maps.Clone(owned), generation: generation, unsafeOrigins: config.unsafeOrigins}
}

// restoreBase decodes a kept base configuration afresh.
func (cp *ConfigProxy) restoreBase(base *baseCopy) (*ProxiedTraefikConfig, map[string]string, error) {
	if base.pangolin {
		config, err := cp.decodePangolinConfig(base.raw)
		return config, nil, err
	}
	var config ProxiedTraefikConfig
	if err := json.Unmarshal(base.raw, &config); err != nil {
		return nil, nil, fmt.Errorf("failed to decode the kept base configuration: %w", err)
	}
	cp.initializeConfigMaps(&config)
	config.unsafeOrigins = base.unsafeOrigins
	return &config, maps.Clone(base.owned), nil
}

// clock is the time the proxy goes by.
func (cp *ConfigProxy) clock() time.Time {
	if cp.now != nil {
		return cp.now()
	}
	return time.Now()
}

// afterMerge, when set by a test, runs once a build has merged and before it
// is published, where the time a Traefik read counts for can run out.
var afterMerge func()

// buildConfig is mergedConfig. reuse, when set, is the base of the build
// before this one, which left a middleware out on a Traefik read that stopped
// counting before it could be published: this build is made again from that
// base, without asking the upstream a second time, unless the cache was
// invalidated since that base was read: then it is read again from the source
// configured now.
func (cp *ConfigProxy) buildConfig(ctx context.Context, reuse *baseCopy) (config *ProxiedTraefikConfig, stale bool, err error) {
	retried := reuse != nil
	// Try to use cached config
	cp.cacheMutex.RLock()
	if cp.cache != nil && cp.clock().Before(cp.cacheExpiry) {
		defer cp.cacheMutex.RUnlock()
		return cp.cache, false, nil
	}
	cp.cacheMutex.RUnlock()

	cp.cacheMutex.Lock()
	cp.started++
	build, generation, coverage := cp.started, cp.generation, cp.coverage
	cp.cacheMutex.Unlock()

	// Build the base config OUTSIDE the lock to avoid blocking readers
	var owned map[string]string
	if retried && reuse.generation == generation {
		config, owned, err = cp.restoreBase(reuse)
	} else {
		config, owned, err = cp.baseConfig(ctx)
	}
	var baseErr error
	// base is the base as it is before the merge changes it, kept in case
	// the build has to be made again and with the build once it is cached.
	var base *baseCopy
	if err != nil {
		baseErr = fmt.Errorf("failed to build the base configuration: %w", err)
		cp.cacheMutex.RLock()
		var lastGood *ProxiedTraefikConfig
		var kept *baseCopy
		var mergedUnder uint64
		if cp.generation == generation && cp.cacheGeneration == generation {
			lastGood, kept, mergedUnder = cp.cache, cp.cacheBase, cp.cacheCoverage
		}
		// What the entry points add may have been read again during the
		// failed fetch: the fallback, and its publication, go by the
		// reading counted now.
		coverage = cp.coverage
		cp.cacheMutex.RUnlock()
		// The last good build left a router's own middleware out on a
		// Traefik read that no longer counts, or was merged before what the
		// entry points add was read again, as when Traefik's API stops
		// answering. Its base, Pangolin's last answer or Traefik's last
		// router read, is merged again against what is read now, so those
		// routers get their own copies back and nothing else changes.
		remerge := mergedUnder != coverage || lastGood.omissionsExpired(cp.clock())
		if lastGood != nil && remerge && kept != nil {
			if rebuilt, rebuiltOwned, err := cp.restoreBase(kept); err == nil {
				config, owned, base = rebuilt, rebuiltOwned, kept
			}
		}
		if base == nil {
			return lastGood, lastGood != nil, baseErr
		}
	} else {
		base = copyBase(config, owned, generation)
	}

	// Merge MW-manager additions (no lock needed, operates on local config)
	var built map[string][]byte
	if owned != nil {
		if built, err = snapshotRouters(config, owned); err != nil {
			return nil, false, err
		}
	}
	warnings, pangolinMTLS, err := cp.mergeMiddlewareManagerConfig(config, owned)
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

	// With nothing changed, Traefik gets Pangolin's own bytes.
	if same, err := sameAsUpstream(config); err != nil {
		return nil, false, err
	} else if same {
		config.verbatim = config.upstream
	}

	if afterMerge != nil {
		afterMerge()
	}
	// A middleware this build left out rests on a Traefik read that has
	// stopped counting while it was built: build it once more, so the answer
	// does not leave it out on a read that no longer counts.
	if !retried && baseErr == nil && base != nil && config.omissionsExpired(cp.clock()) {
		cp.notices.EndPass()
		return cp.buildConfig(ctx, base)
	}

	// A response is itself a publication: Traefik can apply it even if we
	// never cache it. Do not answer with a superseded policy generation, nor
	// with a middleware left out on a Traefik read that has stopped counting,
	// as one made again can be: it is made once only.
	cp.cacheMutex.Lock()
	if build <= cp.published || generation != cp.generation || coverage != cp.coverage ||
		config.omissionsExpired(cp.clock()) {
		var replacement *ProxiedTraefikConfig
		if cp.cacheGeneration == cp.generation && cp.clock().Before(cp.cacheExpiry) {
			replacement = cp.cache
		}
		cp.cacheMutex.Unlock()
		cp.notices.EndPass()
		if replacement != nil {
			return replacement, false, nil
		}
		return nil, false, errors.New("configuration changed during the build; retry the poll")
	}
	cp.cache = config
	cp.cacheBase = base
	cp.cacheGeneration = generation
	cp.cacheCoverage = coverage
	cp.cacheExpiry = cp.clock().Add(cp.cacheDuration)
	if !config.omitUntil.IsZero() && config.omitUntil.Before(cp.cacheExpiry) {
		cp.cacheExpiry = config.omitUntil
	}
	cp.published = build
	changed := !reflect.DeepEqual(cp.warnings, warnings)
	cp.warnings = warnings
	cp.pangolinMTLS = pangolinMTLS
	cp.cacheMutex.Unlock()
	cp.notices.EndPass()

	if changed {
		for _, w := range warnings {
			slog.WarnContext(ctx, "an override was not applied", slog.String("resource", w.ResourceID),
				slog.String("router", w.Router), slog.String("code", w.Code), slog.String("reason", w.Message))
		}
	}

	if baseErr != nil {
		return config, true, baseErr
	}
	return config, false, nil
}

// CoverageChanged ends the cache because what Traefik's entry points are read
// to add has changed. Unlike InvalidateCache it does not drop the cached
// build as the last good one: the source and settings it was built from
// still hold, and while the upstream cannot be read it is merged again
// against what is read now.
func (cp *ConfigProxy) CoverageChanged() {
	cp.cacheMutex.Lock()
	defer cp.cacheMutex.Unlock()
	cp.coverage++
	cp.cacheExpiry = cp.clock().Add(-1 * time.Second) // Expire immediately
}

// InvalidateCache forces the next GetMergedConfig call to fetch fresh data
func (cp *ConfigProxy) InvalidateCache() {
	cp.cacheMutex.Lock()
	defer cp.cacheMutex.Unlock()
	cp.generation++
	cp.cacheExpiry = cp.clock().Add(-1 * time.Second) // Expire immediately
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

// pangolinTarget returns the address to fetch Pangolin's configuration from
// and the data source whose credentials go with it. Both come from one read
// of the active data source, so a token is only ever sent to the address it
// was saved with. Without a Pangolin data source that has an address, the
// address given at start is used and no credentials are sent.
func (cp *ConfigProxy) pangolinTarget() (string, *models.DataSourceConfig) {
	if ds, err := cp.activeDataSourceConfig(); err == nil && ds.Type == models.PangolinAPI && strings.TrimSpace(ds.URL) != "" {
		return ds.URL, &ds
	}
	if cp.pangolinURL != "" {
		return cp.pangolinURL, nil
	}
	if url := os.Getenv("PANGOLIN_URL"); url != "" {
		return url, nil
	}
	return "http://pangolin:3001", nil
}

// pangolinConfigURL turns a Pangolin address, with or without /api/v1, into
// the address of its Traefik configuration.
func pangolinConfigURL(base string) string {
	base = strings.TrimSuffix(strings.TrimSpace(base), "/")
	if strings.HasSuffix(base, "/api/v1") {
		return base + "/traefik-config"
	}
	return base + "/api/v1/traefik-config"
}

// fetchPangolinConfig fetches the Traefik configuration from Pangolin API
func (cp *ConfigProxy) fetchPangolinConfig(ctx context.Context) (*ProxiedTraefikConfig, error) {
	base, source := cp.pangolinTarget()
	url := pangolinConfigURL(base)

	slog.Debug("fetching the upstream configuration", slog.String("url", url))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build the upstream request: %w", err)
	}

	// Pangolin asks for a bearer token on this endpoint whenever its own
	// config_token is set, and answers 401 without one. The credentials are
	// the ones saved with the address just used, never another source's.
	if source != nil {
		applyDataSourceCredentials(req, *source)
	}

	resp, err := cp.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTP request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// The body is not quoted: an error page can echo the request,
		// credentials included, and this error reaches the log.
		return nil, fmt.Errorf("upstream returned status %d", resp.StatusCode)
	}

	raw, err := readUpstreamBody(resp.Body)
	if err != nil {
		return nil, err
	}
	return cp.decodePangolinConfig(raw)
}

// decodePangolinConfig decodes Pangolin's configuration document and keeps
// its bytes.
func (cp *ConfigProxy) decodePangolinConfig(raw []byte) (*ProxiedTraefikConfig, error) {
	var config ProxiedTraefikConfig
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, fmt.Errorf("failed to decode Pangolin response: %w", err)
	}
	config.upstream = raw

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
		if len(config.TLS.Options) == 0 && len(config.TLS.Extra) == 0 && !config.TLS.sentOptions {
			config.TLS = nil
		}
	}
}

// SetFileConfigEnabled records whether the file writer runs beside the proxy.
// It is set once, before the proxy serves its first request.
func (cp *ConfigProxy) SetFileConfigEnabled(enabled bool) {
	cp.fileConfig = enabled
}

// SetEntrypointSource tells the proxy where to read the middlewares Traefik's
// entry points add. Call it before the proxy serves its first request.
func (cp *ConfigProxy) SetEntrypointSource(source func() *EntrypointSnapshot) {
	cp.entrypoints = source
}

// sameAsUpstream reports whether the merged configuration says exactly what
// the upstream document said, read as JSON values. Key order and spacing do
// not change what Traefik reads; any value this service added, removed or
// changed does.
func sameAsUpstream(config *ProxiedTraefikConfig) (bool, error) {
	if len(config.upstream) == 0 {
		return false, nil
	}
	merged, err := json.Marshal(config)
	if err != nil {
		return false, fmt.Errorf("encoding the merged configuration: %w", err)
	}
	var got, want interface{}
	if err := json.Unmarshal(merged, &got); err != nil {
		return false, fmt.Errorf("reading the merged configuration back: %w", err)
	}
	if err := json.Unmarshal(config.upstream, &want); err != nil {
		return false, fmt.Errorf("reading the upstream configuration: %w", err)
	}
	return reflect.DeepEqual(got, want), nil
}
