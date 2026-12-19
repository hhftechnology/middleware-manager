// Package app wires Middleware Manager together and runs it. main only reads
// the command line and the signals; everything that can be tested lives here.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/api"
	"github.com/hhftechnology/middleware-manager/config"
	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/services"
	"github.com/hhftechnology/middleware-manager/util"
)

// Config is what the process is started with, read from the environment.
type Config struct {
	// ListenAddr is the address the API listens on, 127.0.0.1 unless
	// LISTEN_ADDR says otherwise.
	ListenAddr     string
	PangolinAPIURL string
	TraefikAPIURL  string
	TraefikConfDir string
	MTLSCertsRoot  string
	// MTLSKeyPassphrase encrypts the mTLS CA private keys at rest. Empty
	// keeps them as plain PEM, as earlier releases did.
	MTLSKeyPassphrase []byte
	// MTLSKeyPassphraseUnreadable says MTLS_CA_KEY_PASSPHRASE_FILE is set
	// but could not be read; no new CA key is then stored in plain.
	MTLSKeyPassphraseUnreadable bool
	// MTLSKeyPassphrasePrevious is the passphrase the CA keys were encrypted
	// with before MTLSKeyPassphrase; they are re-encrypted at start.
	MTLSKeyPassphrasePrevious []byte
	DBPath                    string
	Port                      string
	UIPath                    string
	ConfigDir                 string
	CheckInterval             time.Duration
	GenerateInterval          time.Duration
	ServiceInterval           time.Duration
	Debug                     bool
	EnableFileConfig          bool
	AllowCORS                 bool
	CORSOrigin                string
	AllowLocalDataSources     bool
	ActiveDataSource          string
	LogLevel                  string
	TraefikStaticConfigPath   string
	// PluginCatalogueURL is where the plugin catalogue is read: the public
	// Traefik catalogue unless the operator names a mirror.
	PluginCatalogueURL string
	// PluginsStoragePath is Traefik's plugins-storage folder, mounted into
	// this container read-only, or empty.
	PluginsStoragePath string
	// ProviderToken, when set, is the bearer token Traefik must send to read
	// the configuration this service serves.
	ProviderToken string
	// AdminToken, when set, protects the management API: a client signs in
	// with it or sends it as a bearer token.
	AdminToken string
	// AdminTokenUnreadable says ADMIN_TOKEN_FILE is set but could not be
	// read. The service then refuses to start rather than run unprotected.
	AdminTokenUnreadable bool
	// TrustedProxies is TRUSTED_PROXIES: the reverse proxies, by address or
	// CIDR range, whose X-Forwarded-For header the sign-in limit believes.
	TrustedProxies string
}

// minAdminTokenLength is the shortest admin token accepted, so the token
// cannot be guessed through the sign-in endpoint.
const minAdminTokenLength = 16

// defaultTraefikAPIURL is used when TRAEFIK_API_URL is unset and no address
// answers discovery: the in-network service name, because host.docker.internal
// often fails inside containers.
const defaultTraefikAPIURL = "http://traefik:8080"

// discoveryProbeTimeout bounds each address tried. Several are tried in turn
// and startup waits for all of them, so the total is what matters: a few short
// probes rather than one long one.
const discoveryProbeTimeout = 2 * time.Second

// TraefikDiscoveryAddresses are the addresses Traefik is usually reachable at,
// in the order they are tried when TRAEFIK_API_URL is not set.
func TraefikDiscoveryAddresses() []string {
	return []string{
		"http://host.docker.internal:8080",
		"http://localhost:8080",
		"http://127.0.0.1:8080",
		defaultTraefikAPIURL,
	}
}

// discoveryCandidates are the discovery addresses this deployment may use: a
// loopback address is tried only when local data sources are allowed, since a
// Traefik found there could not be called afterwards.
func discoveryCandidates(allowLocal bool) []string {
	var out []string
	for _, address := range TraefikDiscoveryAddresses() {
		if util.ValidateOutboundURL(address, allowLocal) == nil {
			out = append(out, address)
		}
	}
	return out
}

// DiscoverTraefikAPI returns the first address whose Traefik version endpoint
// answers, or "" when none does. ctx bounds the whole search: a shutdown
// arriving during startup stops it instead of waiting for every address.
func DiscoverTraefikAPI(ctx context.Context, addresses []string) (string, error) {
	client := &http.Client{Timeout: discoveryProbeTimeout}
	for _, url := range addresses {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if probeTraefik(ctx, client, url) {
			slog.Info("discovered the traefik api", slog.String("url", url))
			return url, nil
		}
	}
	return "", nil
}

// probeTraefik reports whether Traefik's version endpoint answers at url.
func probeTraefik(ctx context.Context, client *http.Client, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, discoveryProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/api/version", nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// shutdownTimeout is how long requests already in flight are given once the
// listener stops accepting.
const shutdownTimeout = 15 * time.Second

// Run starts the service and serves until ctx ends, then shuts it down in
// order. listener may be nil, in which case Run listens on cfg.Port; a test
// passes its own so it knows the address.
func Run(ctx context.Context, cfg Config, listener net.Listener) error {
	if err := checkAdminToken(cfg); err != nil {
		if listener != nil {
			listener.Close()
		}
		return err
	}

	// Decided before any data source is called: from here on a connection to a
	// loopback, link-local or metadata address is refused at dial time unless
	// the operator allowed it.
	services.SetAllowLocalTargets(cfg.AllowLocalDataSources)

	if cfg.TraefikAPIURL == "" {
		candidates := discoveryCandidates(cfg.AllowLocalDataSources)
		discoveryCtx, cancel := context.WithTimeout(ctx, time.Duration(len(candidates))*discoveryProbeTimeout)
		discovered, err := DiscoverTraefikAPI(discoveryCtx, candidates)
		cancel()
		cfg.TraefikAPIURL = defaultTraefikAPIURL
		if err == nil && discovered != "" {
			cfg.TraefikAPIURL = discovered
		}
	}

	db, err := database.InitDB(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("the database could not be opened: %w", err)
	}
	defer db.Close()

	prepareTemplates(db, cfg.ConfigDir)

	configManager, err := services.NewConfigManager(filepath.Join(cfg.ConfigDir, "config.json"))
	if err != nil {
		return fmt.Errorf("the configuration could not be read: %w", err)
	}
	if err := configManager.EnsureDefaultDataSources(cfg.PangolinAPIURL, cfg.TraefikAPIURL); err != nil {
		// Not fatal: the stored config may already name usable sources, and
		// the service is more useful running with a warning than refusing to
		// start because it could not write a default it may not need.
		slog.Warn("the default data sources could not be saved; check that the config folder is writable", "error", err)
	}
	// The config manager owns which data source is active. ACTIVE_DATA_SOURCE
	// is an explicit override for a deployment that pins it; when unset, the
	// choice persisted in config.json stands.
	if err := configManager.ApplyActiveDataSourceOverride(cfg.ActiveDataSource); err != nil {
		slog.Warn("ACTIVE_DATA_SOURCE was not applied; set it to pangolin or traefik", "value", cfg.ActiveDataSource, "error", err)
	}

	warnOpenProvider(configManager, cfg.ProviderToken)

	if listener == nil {
		address := net.JoinHostPort(cfg.ListenAddr, cfg.Port)
		listener, err = net.Listen("tcp", address)
		if err != nil {
			return fmt.Errorf("the api server could not listen on %s: %w", address, err)
		}
	}

	resourceWatcher, err := services.NewResourceWatcher(db, configManager)
	if err != nil {
		listener.Close()
		return fmt.Errorf("the resource watcher could not be started: %w", err)
	}
	go resourceWatcher.Start(cfg.CheckInterval)

	// The generator itself decides whether to run, from the flag it was built
	// with, and says so once.
	configGenerator := services.NewConfigGenerator(db, cfg.TraefikConfDir, configManager, cfg.EnableFileConfig)
	go configGenerator.Start(cfg.GenerateInterval)

	proxies, badProxies := api.ParseTrustedProxies(cfg.TrustedProxies)
	if len(badProxies) > 0 {
		slog.Warn("TRUSTED_PROXIES entries that are not an address or a CIDR range are ignored", "entries", badProxies)
	}
	server := api.NewServer(db, api.ServerConfig{
		Port:        cfg.Port,
		ListenAddr:  cfg.ListenAddr,
		UIPath:      cfg.UIPath,
		Debug:       cfg.Debug,
		AllowCORS:   cfg.AllowCORS,
		CORSOrigin:  cfg.CORSOrigin,
		PangolinURL: cfg.PangolinAPIURL,

		AllowLocalDataSources:       cfg.AllowLocalDataSources,
		MTLSCertsRoot:               cfg.MTLSCertsRoot,
		MTLSKeyPassphrase:           cfg.MTLSKeyPassphrase,
		MTLSKeyPassphraseUnreadable: cfg.MTLSKeyPassphraseUnreadable,
		MTLSKeyPassphrasePrevious:   cfg.MTLSKeyPassphrasePrevious,
		PluginCatalogueURL:          cfg.PluginCatalogueURL,
		PluginsStoragePath:          cfg.PluginsStoragePath,
		FileConfigEnabled:           cfg.EnableFileConfig,
		ProviderToken:               cfg.ProviderToken,
		AdminToken:                  cfg.AdminToken,
		TrustedProxies:              proxies,
	}, configManager, cfg.TraefikStaticConfigPath)
	serverStopped := make(chan error, 1)
	go func() { serverStopped <- server.Serve(listener) }()

	serviceWatcher, err := services.NewServiceWatcher(db, configManager)
	if err != nil {
		slog.Error("the service watcher could not start, so services are not read from the data source; check the data source settings and restart", "error", err)
		serviceWatcher = nil
	} else {
		go serviceWatcher.Start(cfg.ServiceInterval)
	}

	var serveErr error
	select {
	case <-ctx.Done():
		slog.Info("shutdown signal received")
	case serveErr = <-serverStopped:
		if serveErr != nil {
			slog.Error("the api server stopped", slog.String("error", serveErr.Error()))
		}
	}

	// The order is the whole point. The listener goes first, so nothing new
	// arrives and what is in flight is given time to finish. Then the
	// background loops, each of which waits for the pass it is in rather than
	// just being told to stop. Only then does the deferred Close take the
	// database down, by which point nothing is using it.
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	if err := server.Stop(shutdownCtx); err != nil {
		slog.Error("the api server did not stop cleanly", slog.String("error", err.Error()))
	}
	resourceWatcher.Stop()
	if serviceWatcher != nil {
		serviceWatcher.Stop()
	}
	configGenerator.Stop()

	slog.Info("middleware manager stopped")
	return serveErr
}

// prepareTemplates writes the default template files and loads them, and
// tidies the database. Each step only warns: the service can run without
// them, and refusing to start over a template would take down every route.
func prepareTemplates(db *database.DB, configDir string) {
	if err := config.EnsureConfigDirectory(configDir); err != nil {
		slog.Warn("the config folder could not be created; check that its parent is writable", "error", err)
	}
	if err := config.SaveTemplateFile(configDir); err != nil {
		slog.Warn("the default middleware templates could not be written; check that the config folder is writable", "error", err)
	}
	if err := config.LoadDefaultTemplates(db, configDir); err != nil {
		slog.Warn("the default middleware templates could not be loaded", "error", err)
	}
	if err := config.SaveTemplateServicesFile(configDir); err != nil {
		slog.Warn("the default service templates could not be written; check that the config folder is writable", "error", err)
	}
	if err := config.LoadDefaultServiceTemplates(db, configDir); err != nil {
		slog.Warn("the default service templates could not be loaded", "error", err)
	}

	cleanupOpts := database.DefaultCleanupOptions()
	if err := db.PerformFullCleanup(cleanupOpts); err != nil {
		slog.Warn("the duplicate cleanup at start did not finish; duplicates may remain until the next start", "error", err)
	}
}

// LoadConfig reads the environment through lookup, which main passes as
// os.LookupEnv. debug is the -debug flag; DEBUG in the environment wins over it.
func LoadConfig(lookup func(string) (string, bool), debug bool) Config {
	getEnv := func(key, fallback string) string {
		if value, ok := lookup(key); ok {
			return value
		}
		return fallback
	}

	checkInterval := 30 * time.Second
	if intervalStr := getEnv("CHECK_INTERVAL_SECONDS", "30"); intervalStr != "" {
		if interval, err := strconv.Atoi(intervalStr); err == nil && interval > 0 {
			checkInterval = time.Duration(interval) * time.Second
		}
	}

	generateInterval := 10 * time.Second
	if intervalStr := getEnv("GENERATE_INTERVAL_SECONDS", "10"); intervalStr != "" {
		if interval, err := strconv.Atoi(intervalStr); err == nil && interval > 0 {
			generateInterval = time.Duration(interval) * time.Second
		}
	}

	parsedServiceInterval := 30 * time.Second
	if intervalStr := getEnv("SERVICE_INTERVAL_SECONDS", "30"); intervalStr != "" {
		if interval, err := strconv.Atoi(intervalStr); err == nil && interval > 0 {
			parsedServiceInterval = time.Duration(interval) * time.Second
		}
	}

	allowCORS := strings.EqualFold(getEnv("ALLOW_CORS", "false"), "true")
	// Off by default: a data source address arrives in an unauthenticated
	// request body, and pointing it at a loopback or metadata address is how
	// an unauthenticated API becomes a way to reach the host's own services.
	// A deployment on the host network needs it on.
	allowLocalDataSources := strings.EqualFold(getEnv("ALLOW_LOCAL_DATA_SOURCES", "false"), "true")
	enableFileConfig := strings.EqualFold(getEnv("ENABLE_FILE_CONFIG", "false"), "true")

	if debugStr := getEnv("DEBUG", ""); debugStr != "" {
		debug = strings.ToLower(debugStr) == "true"
	}
	passphrase, passphraseUnreadable := mtlsKeyPassphrase(getEnv)
	adminToken, adminTokenUnreadable := readAdminToken(getEnv)

	return Config{
		PangolinAPIURL: getEnv("PANGOLIN_API_URL", "http://pangolin:3001/api/v1"),
		// Empty means "not set": Run then looks for Traefik before falling
		// back to the in-network service name.
		TraefikAPIURL:  getEnv("TRAEFIK_API_URL", ""),
		TraefikConfDir: getEnv("TRAEFIK_CONF_DIR", "/conf"),
		DBPath:         getEnv("DB_PATH", "/data/middleware.db"),
		Port:           getEnv("PORT", "3456"),
		// Only this machine by default. The container image sets 0.0.0.0,
		// since there the port is published by Docker; a binary run on a
		// host is not reachable from elsewhere until the operator says so.
		ListenAddr: strings.TrimSpace(getEnv("LISTEN_ADDR", "127.0.0.1")),
		UIPath:     getEnv("UI_PATH", "/app/ui/dist"),
		ConfigDir:  getEnv("CONFIG_DIR", "/app/config"),
		// Empty means "not pinned": the active data source then comes from
		// config.json, which is what the UI writes.
		ActiveDataSource:        getEnv("ACTIVE_DATA_SOURCE", ""),
		LogLevel:                getEnv("LOG_LEVEL", "info"),
		CheckInterval:           checkInterval,
		GenerateInterval:        generateInterval,
		ServiceInterval:         parsedServiceInterval,
		Debug:                   debug,
		EnableFileConfig:        enableFileConfig,
		AllowCORS:               allowCORS,
		CORSOrigin:              getEnv("CORS_ORIGIN", ""),
		AllowLocalDataSources:   allowLocalDataSources,
		TraefikStaticConfigPath: getEnv("TRAEFIK_STATIC_CONFIG_PATH", "/etc/traefik/traefik.yml"),
		// The certificates path is set through the API, so the directory it
		// may name is fixed here, by the operator.
		MTLSCertsRoot:               getEnv("MTLS_CERTS_ROOT", "/etc/traefik"),
		MTLSKeyPassphrase:           passphrase,
		MTLSKeyPassphraseUnreadable: passphraseUnreadable,
		MTLSKeyPassphrasePrevious:   previousMTLSKeyPassphrase(getEnv),
		PluginCatalogueURL:          getEnv("PLUGIN_CATALOGUE_URL", services.PluginCatalogueURL),
		PluginsStoragePath:          getEnv("TRAEFIK_PLUGINS_STORAGE_PATH", ""),
		ProviderToken:               strings.TrimSpace(getEnv("PROVIDER_TOKEN", "")),
		AdminToken:                  adminToken,
		AdminTokenUnreadable:        adminTokenUnreadable,
		TrustedProxies:              strings.TrimSpace(getEnv("TRUSTED_PROXIES", "")),
	}
}

// readAdminToken reads the admin token from ADMIN_TOKEN_FILE when it is set,
// which keeps it out of the process environment, and otherwise from
// ADMIN_TOKEN. A file that is set but cannot be read, or is empty, is
// reported as unreadable.
func readAdminToken(getEnv func(key, fallback string) string) (string, bool) {
	if file := strings.TrimSpace(getEnv("ADMIN_TOKEN_FILE", "")); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			slog.Error("the admin token file could not be read; check ADMIN_TOKEN_FILE", "error", err)
			return "", true
		}
		token := strings.TrimSpace(string(data))
		if token == "" {
			slog.Error("the admin token file is empty; check ADMIN_TOKEN_FILE")
			return "", true
		}
		return token, false
	}
	return strings.TrimSpace(getEnv("ADMIN_TOKEN", "")), false
}

// checkAdminToken refuses a start that would leave the API less protected
// than the operator asked for: an admin token file that cannot be read, a
// token short enough to guess, or one equal to the provider token, which
// Traefik holds and which must not open the management API.
func checkAdminToken(cfg Config) error {
	switch {
	case cfg.AdminTokenUnreadable:
		return errors.New("ADMIN_TOKEN_FILE is set but could not be read, so the service will not start without its admin token")
	case cfg.AdminToken == "":
		slog.Warn("ADMIN_TOKEN is not set: the management API needs no sign-in, and certificate authority changes and certificate downloads are refused; set ADMIN_TOKEN, and keep the port on this machine or a private network")
		return nil
	case len(cfg.AdminToken) < minAdminTokenLength:
		return fmt.Errorf("ADMIN_TOKEN must be at least %d characters long", minAdminTokenLength)
	case cfg.AdminToken == cfg.ProviderToken:
		return errors.New("ADMIN_TOKEN must differ from PROVIDER_TOKEN, because Traefik holds the provider token")
	}
	return nil
}

// mtlsKeyPassphrase reads the passphrase that encrypts the mTLS CA keys,
// from MTLS_CA_KEY_PASSPHRASE_FILE when it is set, which keeps it out of the
// process environment, and otherwise from MTLS_CA_KEY_PASSPHRASE. A file that
// is set but cannot be read, or is empty, is logged and reported as
// unreadable: the service still serves its configuration, an encrypted key
// stays locked, and no new CA key is stored, since it would be stored plain.
func mtlsKeyPassphrase(getEnv func(key, fallback string) string) ([]byte, bool) {
	if file := strings.TrimSpace(getEnv("MTLS_CA_KEY_PASSPHRASE_FILE", "")); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			slog.Error("the mTLS CA key passphrase file could not be read, so the CA keys stay locked and no new CA can be made; check MTLS_CA_KEY_PASSPHRASE_FILE", "error", err)
			return nil, true
		}
		passphrase := strings.TrimRight(string(data), "\r\n")
		if passphrase == "" {
			slog.Error("the mTLS CA key passphrase file is empty, so the CA keys stay locked and no new CA can be made; check MTLS_CA_KEY_PASSPHRASE_FILE")
			return nil, true
		}
		return []byte(passphrase), false
	}
	if passphrase := getEnv("MTLS_CA_KEY_PASSPHRASE", ""); passphrase != "" {
		return []byte(passphrase), false
	}
	return nil, false
}

// previousMTLSKeyPassphrase reads the passphrase the CA keys were encrypted
// with before the current one, from MTLS_CA_KEY_PASSPHRASE_PREVIOUS_FILE or
// MTLS_CA_KEY_PASSPHRASE_PREVIOUS. It is only used to re-encrypt them under
// the current passphrase at start. One that cannot be read is logged and
// skipped: the keys then stay as they are.
func previousMTLSKeyPassphrase(getEnv func(key, fallback string) string) []byte {
	if file := strings.TrimSpace(getEnv("MTLS_CA_KEY_PASSPHRASE_PREVIOUS_FILE", "")); file != "" {
		data, err := os.ReadFile(file)
		passphrase := strings.TrimRight(string(data), "\r\n")
		if err != nil || passphrase == "" {
			slog.Error("the previous mTLS CA key passphrase file could not be read or is empty, so the CA keys were not re-encrypted; check MTLS_CA_KEY_PASSPHRASE_PREVIOUS_FILE", "error", err)
			return nil
		}
		return []byte(passphrase)
	}
	if passphrase := getEnv("MTLS_CA_KEY_PASSPHRASE_PREVIOUS", ""); passphrase != "" {
		return []byte(passphrase)
	}
	return nil
}

// warnOpenProvider says once, at start, when Pangolin's configuration is
// behind a credential and this service hands it out without one. Anyone who
// reaches the port can then read what Pangolin protects.
func warnOpenProvider(cm *services.ConfigManager, providerToken string) {
	if providerToken != "" {
		return
	}
	ds, err := cm.GetDataSource("pangolin")
	if err != nil || (ds.BearerToken == "" && ds.BasicAuth.Password == "") {
		return
	}
	slog.Warn("Pangolin's configuration needs a credential, but this service serves it on /api/v1/traefik-config to anyone who reaches its port; set PROVIDER_TOKEN and send it from Traefik's HTTP provider, or keep the port private")
}
