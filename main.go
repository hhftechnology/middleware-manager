package main

import (
	"context"
	"flag"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hhftechnology/middleware-manager/api"
	"github.com/hhftechnology/middleware-manager/config"
	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/buildinfo"
	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/services"
)

// Configuration represents the application configuration
type Configuration struct {
	PangolinAPIURL          string
	TraefikAPIURL           string
	TraefikConfDir          string
	MTLSCertsRoot           string
	DBPath                  string
	Port                    string
	UIPath                  string
	ConfigDir               string
	CheckInterval           time.Duration
	GenerateInterval        time.Duration
	ServiceInterval         time.Duration
	Debug                   bool
	EnableFileConfig        bool
	AllowCORS               bool
	CORSOrigin              string
	AllowLocalDataSources   bool
	ActiveDataSource        string
	LogLevel                string
	TraefikStaticConfigPath string
}

// discoveryProbeTimeout bounds each address tried below. Four addresses are
// tried in turn, and startup waits for all of them, so the total is what
// matters: four short probes rather than one long one.
const discoveryProbeTimeout = 2 * time.Second

// DiscoverTraefikAPI tries the addresses Traefik is usually reachable at when
// TRAEFIK_API_URL was not set, and returns the first that answers.
//
// ctx bounds the whole search: a shutdown arriving during startup stops it
// instead of being made to wait for every address.
func DiscoverTraefikAPI(ctx context.Context) (string, error) {
	client := &http.Client{Timeout: discoveryProbeTimeout}

	urls := []string{
		"http://host.docker.internal:8080",
		"http://localhost:8080",
		"http://127.0.0.1:8080",
		"http://traefik:8080",
	}

	for _, url := range urls {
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

// fatal reports why the process cannot start and stops it.
//
// The standard log package's Fatal would report at whatever level the bridge
// to slog uses, which is the same level as every ordinary line; a failure to
// start is not an ordinary line. Deferred work is skipped either way, which is
// why this is used only before anything is running that needs shutting down.
func fatal(message string, err error) {
	slog.Error(message, slog.String("error", err.Error()))
	os.Exit(1)
}

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "Enable debug mode")
	flag.Parse()

	cfg := loadConfiguration(debug)

	// Before anything is logged. Every line the process writes goes through
	// this handler, the standard log package's included, so the level and the
	// redaction apply to all of it.
	logging.Configure(os.Stderr, cfg.LogLevel, cfg.Debug)

	slog.Info("starting middleware manager",
		slog.String("version", buildinfo.Version),
		slog.String("commit", buildinfo.Revision()),
		slog.String("built", buildinfo.Built()),
	)

	if os.Getenv("TRAEFIK_API_URL") == "" {
		discoveryCtx, cancelDiscovery := context.WithTimeout(context.Background(), 4*discoveryProbeTimeout)
		discoveredURL, err := DiscoverTraefikAPI(discoveryCtx)
		cancelDiscovery()
		if err == nil && discoveredURL != "" {
			log.Printf("Auto-discovered Traefik API URL: %s", discoveredURL)
			cfg.TraefikAPIURL = discoveredURL
		}
	}

	db, err := database.InitDB(cfg.DBPath)
	if err != nil {
		fatal("the database could not be opened", err)
	}
	defer db.Close()

	configDir := cfg.ConfigDir
	if err := config.EnsureConfigDirectory(configDir); err != nil {
		log.Printf("Warning: Failed to create config directory: %v", err)
	}

	if err := config.SaveTemplateFile(configDir); err != nil {
		log.Printf("Warning: Failed to save default middleware templates: %v", err)
	}

	if err := config.LoadDefaultTemplates(db); err != nil {
		log.Printf("Warning: Failed to load default middleware templates: %v", err)
	}

	if err := config.SaveTemplateServicesFile(configDir); err != nil {
		log.Printf("Warning: Failed to save default service templates: %v", err)
	}

	if err := config.LoadDefaultServiceTemplates(db); err != nil {
		log.Printf("Warning: Failed to load default service templates: %v", err)
	}

	// Run comprehensive database cleanup on startup
	log.Println("Performing full database cleanup...")
	cleanupOpts := database.DefaultCleanupOptions()
	cleanupOpts.LogLevel = 2 // More verbose logging during startup

	if err := db.PerformFullCleanup(cleanupOpts); err != nil {
		log.Printf("Warning: Database cleanup encountered issues: %v", err)
	} else {
		log.Println("Database cleanup completed successfully")
	}

	configManager, err := services.NewConfigManager(filepath.Join(configDir, "config.json"))
	if err != nil {
		fatal("the configuration could not be read", err)
	}

	if err := configManager.EnsureDefaultDataSources(cfg.PangolinAPIURL, cfg.TraefikAPIURL); err != nil {
		// Not fatal: the stored config may already name usable sources, and
		// the service is more useful running with a warning than refusing to
		// start because it could not write a default it may not need.
		log.Printf("Warning: could not write the default data sources: %v", err)
	}

	// The config manager owns which data source is active. ACTIVE_DATA_SOURCE
	// is an explicit override for a deployment that pins it; when unset, the
	// choice persisted in config.json stands.
	if err := configManager.ApplyActiveDataSourceOverride(cfg.ActiveDataSource); err != nil {
		log.Printf("Warning: ACTIVE_DATA_SOURCE=%q was not applied: %v", cfg.ActiveDataSource, err)
	}

	resourceWatcher, err := services.NewResourceWatcher(db, configManager)
	if err != nil {
		fatal("the resource watcher could not be started", err)
	}
	go resourceWatcher.Start(cfg.CheckInterval)

	// The generator itself decides whether to run, from the flag it was built
	// with, and says so once. Gating the call here as well would mean two
	// places deciding whether resource-overrides.yml has a live writer.
	configGenerator := services.NewConfigGenerator(db, cfg.TraefikConfDir, configManager, cfg.EnableFileConfig)
	go configGenerator.Start(cfg.GenerateInterval)

	serverConfig := api.ServerConfig{
		Port:        cfg.Port,
		UIPath:      cfg.UIPath,
		Debug:       cfg.Debug,
		AllowCORS:   cfg.AllowCORS,
		CORSOrigin:  cfg.CORSOrigin,
		PangolinURL: cfg.PangolinAPIURL,

		AllowLocalDataSources: cfg.AllowLocalDataSources,
		MTLSCertsRoot:         cfg.MTLSCertsRoot,
	}

	server := api.NewServer(db, serverConfig, configManager, cfg.TraefikStaticConfigPath)
	serverStopped := make(chan error, 1)
	go func() {
		serverStopped <- server.Start()
	}()

	signalChan := make(chan os.Signal, 1)
	signal.Notify(signalChan, os.Interrupt, syscall.SIGTERM)

	serviceWatcher, err := services.NewServiceWatcher(db, configManager)
	if err != nil {
		log.Printf("Warning: Failed to create service watcher: %v", err)
		serviceWatcher = nil
	} else {
		go serviceWatcher.Start(cfg.ServiceInterval)
	}

	select {
	case <-signalChan:
		slog.Info("shutdown signal received")
	case err := <-serverStopped:
		if err != nil {
			slog.Error("the api server stopped", slog.String("error", err.Error()))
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
}

func loadConfiguration(debug bool) Configuration {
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

	return Configuration{
		PangolinAPIURL: getEnv("PANGOLIN_API_URL", "http://pangolin:3001/api/v1"),
		// Default to in-network Traefik service; host.docker.internal often fails inside containers
		TraefikAPIURL:  getEnv("TRAEFIK_API_URL", "http://traefik:8080"),
		TraefikConfDir: getEnv("TRAEFIK_CONF_DIR", "/conf"),
		DBPath:         getEnv("DB_PATH", "/data/middleware.db"),
		Port:           getEnv("PORT", "3456"),
		UIPath:         getEnv("UI_PATH", "/app/ui/dist"),
		ConfigDir:      getEnv("CONFIG_DIR", "/app/config"),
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
		MTLSCertsRoot: getEnv("MTLS_CERTS_ROOT", "/etc/traefik"),
	}
}

func getEnv(key, fallback string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return fallback
}
