package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/api/handlers"
	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/services"
)

// Server represents the API server
type Server struct {
	db                      *sql.DB
	mux                     *http.ServeMux
	router                  http.Handler
	routes                  []Route
	srv                     *http.Server
	middlewareHandler       *handlers.MiddlewareHandler
	resourceHandler         *handlers.ResourceHandler
	configHandler           *handlers.ConfigHandler
	dataSourceHandler       *handlers.DataSourceHandler
	serviceHandler          *handlers.ServiceHandler
	pluginHandler           *handlers.PluginHandler
	traefikHandler          *handlers.TraefikHandler
	mtlsHandler             *handlers.MTLSHandler
	securityHandler         *handlers.SecurityHandler
	proxyHandler            *handlers.ProxyHandler
	configManager           *services.ConfigManager
	configProxy             *services.ConfigProxy
	entrypoints             *services.EntrypointReader
	traefikStaticConfigPath string
	// auth checks the admin token on every management route.
	auth *adminAuth
	// readiness keeps a readiness check that keeps failing from being
	// written to the log on every probe.
	readiness logging.Failures
}

// Route is one method and path pair the server answers. Path uses the
// standard library's pattern syntax, so a parameter is written {id}.
type Route struct {
	Method string
	Path   string
}

// ServerConfig contains configuration options for the server
type ServerConfig struct {
	Port string
	// ListenAddr is the address Start listens on; every address when empty.
	ListenAddr  string
	UIPath      string
	Debug       bool
	AllowCORS   bool
	CORSOrigin  string
	PangolinURL string // URL for Pangolin API (for config proxy)
	// AllowLocalDataSources lets a data source point at a loopback,
	// link-local or metadata address. Off unless the operator asks for it.
	AllowLocalDataSources bool
	// MTLSCertsRoot is the directory mTLS certificate files must stay inside.
	// Empty refuses every certificate write.
	MTLSCertsRoot string
	// MTLSKeyPassphrase encrypts the mTLS CA private keys. Empty keeps them
	// as plain PEM.
	MTLSKeyPassphrase []byte
	// MTLSKeyPassphraseUnreadable says a passphrase file was configured but
	// could not be read, so no new CA key may be stored in plain.
	MTLSKeyPassphraseUnreadable bool
	// MTLSKeyPassphrasePrevious is the passphrase the CA keys were encrypted
	// with before MTLSKeyPassphrase. Keys it opens are re-encrypted at start.
	MTLSKeyPassphrasePrevious []byte
	// PluginCatalogueURL is where the plugin catalogue is read. Empty means
	// the public Traefik catalogue.
	PluginCatalogueURL string
	// PluginsStoragePath is Traefik's plugins-storage folder mounted into this
	// container, read for the plugins Traefik set up. Empty means not read.
	PluginsStoragePath string
	// FileConfigEnabled is true when the file writer also declares this
	// service's middlewares on Traefik's file provider.
	FileConfigEnabled bool
	// ProviderToken, when set, is the bearer token Traefik's HTTP provider
	// must send to read the configuration endpoints.
	ProviderToken string
	// AdminToken, when set, is what a client must sign in with, or send as a
	// bearer token, to use the management API. Without it the API stays
	// open, except that certificate authority changes and certificate
	// downloads are refused.
	AdminToken string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For header
	// names the client for the sign-in limit. Empty trusts none.
	TrustedProxies TrustedProxies
}

// NewServer creates a new API server
func NewServer(dbWrapper *database.DB, config ServerConfig, configManager *services.ConfigManager, traefikStaticConfigPath string) *Server {
	// Get the underlying sql.DB for handlers that need it
	db := dbWrapper.DB

	mux := http.NewServeMux()

	// The config proxy builds what Traefik is handed. It comes first because
	// the request chain ends its cache after every change.
	configProxy := services.NewConfigProxy(dbWrapper, configManager, config.PangolinURL)
	configProxy.SetFileConfigEnabled(config.FileConfigEnabled)

	// Order matters. The request id comes first so everything after it, the
	// recovery handler included, can report which request it was. The body cap
	// comes before any handler reads a body.
	middlewares := []middleware{
		requestID,
		recovery,
		securityHeaders,
		bodyLimit,
		requestLogger,
		freshConfig(configProxy.InvalidateCache),
	}

	// CORS is off unless asked for. When it is on, the combination that must
	// not happen is credentials with a wildcard origin: it tells any page on
	// any site that it may send this service's cookies and read the reply, and
	// there is no authentication here to stop what comes back.
	if config.AllowCORS {
		middlewares = append(middlewares, cors(corsConfigFor(config.CORSOrigin)))
	}
	router := chain(mux, middlewares...)

	// Create request handlers
	middlewareHandler := handlers.NewMiddlewareHandler(db)
	resourceHandler := handlers.NewResourceHandler(db)
	configHandler := handlers.NewConfigHandler(db)
	dataSourceHandler := handlers.NewDataSourceHandler(configManager, config.AllowLocalDataSources)
	dataSourceHandler.ProviderTokenSet = config.ProviderToken != ""
	serviceHandler := handlers.NewServiceHandler(db)
	// Initialize PluginHandler with ConfigManager for Traefik API access
	pluginHandler := handlers.NewPluginHandler(db, traefikStaticConfigPath, configManager)
	if config.PluginCatalogueURL != "" {
		pluginHandler.SetCatalogueURL(config.PluginCatalogueURL)
	}
	pluginHandler.SetPluginsStoragePath(config.PluginsStoragePath)
	// Initialize TraefikHandler for direct Traefik API access
	traefikHandler := handlers.NewTraefikHandler(db, configManager)
	// Initialize MTLSHandler for mTLS certificate management
	mtlsHandler := handlers.NewMTLSHandler(db)
	mtlsHandler.SetTraefikConfigPath(traefikStaticConfigPath)
	// The revocation check reads the static configuration the plugin is
	// installed into, including a path changed in Settings since start.
	mtlsHandler.StaticConfigPath = pluginHandler.CurrentStaticConfigPath
	if configManager != nil {
		mtlsHandler.Sources = configManager
		configHandler.Sources = configManager
	}
	mtlsHandler.CertGenerator.SetCertsRoot(config.MTLSCertsRoot)
	mtlsHandler.CertGenerator.SetKeyPassphrase(config.MTLSKeyPassphrase)
	if config.MTLSKeyPassphraseUnreadable {
		mtlsHandler.CertGenerator.RequireKeyPassphrase()
	}
	if resealed, err := mtlsHandler.CertGenerator.ResealStoredKeys(config.MTLSKeyPassphrasePrevious); err != nil {
		slog.Error("the mTLS CA keys could not all be re-encrypted with the new passphrase; keep MTLS_CA_KEY_PASSPHRASE_PREVIOUS set and restart to try again", "error", err, "re_encrypted", resealed)
	} else if resealed > 0 {
		slog.Info("the mTLS CA private keys were re-encrypted with the new passphrase; MTLS_CA_KEY_PASSPHRASE_PREVIOUS can be removed", "keys", resealed)
	}
	if sealed, err := mtlsHandler.CertGenerator.SealStoredKeys(); err != nil {
		slog.Error("the mTLS CA keys could not all be encrypted; those left are still plain in the database", "error", err, "encrypted", sealed)
	} else if sealed > 0 {
		slog.Info("the mTLS CA private keys were encrypted with the passphrase", "keys", sealed)
	}

	// Initialize SecurityHandler for security features (TLS hardening, secure headers, duplicate detection)
	securityHandler := handlers.NewSecurityHandler(db, configManager)

	proxyHandler := handlers.NewProxyHandler(configProxy)

	// What Traefik's entry points already add, read in the background from
	// Traefik's API and the static configuration, so the served
	// configuration does not add it again and the UI can show it.
	entrypoints := services.NewEntrypointReader(traefikHandler.Fetcher, pluginHandler.ReadStaticConfigForEntrypoints,
		configProxy.CoverageChanged)
	configProxy.SetEntrypointSource(entrypoints.Snapshot)
	proxyHandler.Entrypoints = entrypoints.Snapshot
	resourceHandler.Entrypoints = entrypoints.Snapshot

	// Setup server with all handlers
	server := &Server{
		db:                      db,
		mux:                     mux,
		router:                  router,
		middlewareHandler:       middlewareHandler,
		resourceHandler:         resourceHandler,
		configHandler:           configHandler,
		dataSourceHandler:       dataSourceHandler,
		serviceHandler:          serviceHandler,
		pluginHandler:           pluginHandler,
		traefikHandler:          traefikHandler,
		mtlsHandler:             mtlsHandler,
		securityHandler:         securityHandler,
		proxyHandler:            proxyHandler,
		configManager:           configManager,
		configProxy:             configProxy,
		entrypoints:             entrypoints,
		traefikStaticConfigPath: traefikStaticConfigPath,
		auth:                    newAdminAuthBehind(config.AdminToken, trustedOrigins(config), config.TrustedProxies),
		srv: &http.Server{
			Addr:              net.JoinHostPort(config.ListenAddr, config.Port),
			Handler:           router,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
			ReadHeaderTimeout: 5 * time.Second,
			// Headers are read before any route is matched and before the body
			// cap applies, so they need a limit of their own.
			MaxHeaderBytes: 64 << 10,
		},
	}

	// Configure routes
	server.setupRoutes(config.UIPath, config.ProviderToken)

	return server
}

// setupRoutes configures all the routes for the API server
func (s *Server) setupRoutes(uiPath, providerToken string) {
	// Liveness, readiness and version. Liveness deliberately checks nothing
	// beyond the process; see api/version.go for why.
	s.handle(http.MethodGet, "/health", s.health)
	s.handle(http.MethodGet, "/ready", s.ready)

	// API routes
	s.handle(http.MethodGet, "/api/version", s.version)

	// Signing in with the admin token
	s.handle(http.MethodGet, "/api/auth/session", s.auth.getSession)
	s.handle(http.MethodPost, "/api/auth/login", s.auth.login)
	s.handle(http.MethodPost, "/api/auth/logout", s.auth.logout)

	// Middleware routes
	s.handle(http.MethodGet, "/api/middlewares", s.middlewareHandler.GetMiddlewares)
	s.handle(http.MethodPost, "/api/middlewares", s.middlewareHandler.CreateMiddleware)
	s.handle(http.MethodGet, "/api/middlewares/{id}", s.middlewareHandler.GetMiddleware)
	s.handle(http.MethodPut, "/api/middlewares/{id}", s.middlewareHandler.UpdateMiddleware)
	s.handle(http.MethodDelete, "/api/middlewares/{id}", s.middlewareHandler.DeleteMiddleware)

	// Service routes
	s.handle(http.MethodGet, "/api/services", s.serviceHandler.GetServices)
	s.handle(http.MethodPost, "/api/services", s.serviceHandler.CreateService)
	s.handle(http.MethodGet, "/api/services/{id}", s.serviceHandler.GetService)
	s.handle(http.MethodPut, "/api/services/{id}", s.serviceHandler.UpdateService)
	s.handle(http.MethodDelete, "/api/services/{id}", s.serviceHandler.DeleteService)

	// Resource routes
	s.handle(http.MethodGet, "/api/resources", s.resourceHandler.GetResources)
	s.handle(http.MethodGet, "/api/resources/{id}", s.resourceHandler.GetResource)
	s.handle(http.MethodDelete, "/api/resources/{id}", s.resourceHandler.DeleteResource)
	s.handle(http.MethodPost, "/api/resources/bulk-delete-disabled", s.resourceHandler.DeleteDisabledResources)

	// Middleware assignments
	s.handle(http.MethodPost, "/api/resources/{id}/middlewares", s.resourceHandler.AssignMiddleware)
	s.handle(http.MethodPost, "/api/resources/{id}/middlewares/bulk", s.resourceHandler.AssignMultipleMiddlewares)
	s.handle(http.MethodDelete, "/api/resources/{id}/middlewares/{middlewareId}", s.resourceHandler.RemoveMiddleware)

	// Every router of one Pangolin browser gateway at once
	s.handle(http.MethodPut, "/api/browser-gateways/{gatewayId}/mtls", s.configHandler.UpdateGatewayMTLS)
	s.handle(http.MethodPost, "/api/browser-gateways/{gatewayId}/middlewares", s.resourceHandler.AssignGatewayMiddleware)
	s.handle(http.MethodDelete, "/api/browser-gateways/{gatewayId}/middlewares/{middlewareId}", s.resourceHandler.RemoveGatewayMiddleware)
	s.handle(http.MethodPost, "/api/browser-gateways/{gatewayId}/external-middlewares", s.resourceHandler.AssignGatewayExternalMiddleware)
	s.handle(http.MethodDelete, "/api/browser-gateways/{gatewayId}/external-middlewares/{name}", s.resourceHandler.RemoveGatewayExternalMiddleware)

	// External (Traefik-native) middleware assignments
	s.handle(http.MethodGet, "/api/resources/{id}/external-middlewares", s.resourceHandler.GetExternalMiddlewares)
	s.handle(http.MethodPost, "/api/resources/{id}/external-middlewares", s.resourceHandler.AssignExternalMiddleware)
	s.handle(http.MethodDelete, "/api/resources/{id}/external-middlewares/{name}", s.resourceHandler.RemoveExternalMiddleware)

	// Service assignments
	s.handle(http.MethodGet, "/api/resources/{id}/service", s.serviceHandler.GetResourceService)
	s.handle(http.MethodPost, "/api/resources/{id}/service", s.serviceHandler.AssignServiceToResource)
	s.handle(http.MethodDelete, "/api/resources/{id}/service", s.serviceHandler.RemoveServiceFromResource)

	// Router configuration routes
	s.handle(http.MethodPut, "/api/resources/{id}/config/http", s.configHandler.UpdateHTTPConfig)
	s.handle(http.MethodPut, "/api/resources/{id}/config/tls", s.configHandler.UpdateTLSConfig)
	s.handle(http.MethodPut, "/api/resources/{id}/config/tcp", s.configHandler.UpdateTCPConfig)
	s.handle(http.MethodPut, "/api/resources/{id}/config/headers", s.configHandler.UpdateHeadersConfig)
	s.handle(http.MethodPut, "/api/resources/{id}/config/priority", s.configHandler.UpdateRouterPriority)
	s.handle(http.MethodPut, "/api/resources/{id}/config/mtls", s.configHandler.UpdateMTLSConfig)
	s.handle(http.MethodPut, "/api/resources/{id}/config/mtlswhitelist", s.configHandler.UpdateMTLSWhitelistConfig)
	// Per-resource security configuration
	s.handle(http.MethodPut, "/api/resources/{id}/config/tls-hardening", s.securityHandler.UpdateResourceTLSHardening)
	s.handle(http.MethodPut, "/api/resources/{id}/config/secure-headers", s.securityHandler.UpdateResourceSecureHeaders)

	// Data source routes
	s.handle(http.MethodGet, "/api/datasource", s.dataSourceHandler.GetDataSources)
	s.handle(http.MethodGet, "/api/datasource/active", s.dataSourceHandler.GetActiveDataSource)
	s.handle(http.MethodPut, "/api/datasource/active", s.dataSourceHandler.SetActiveDataSource)
	s.handle(http.MethodPut, "/api/datasource/{name}", s.dataSourceHandler.UpdateDataSource)
	s.handle(http.MethodPost, "/api/datasource/{name}/test", s.dataSourceHandler.TestDataSourceConnection)

	// Plugin Hub Routes - fetches plugins from Traefik API
	s.handle(http.MethodGet, "/api/plugins", s.pluginHandler.GetPlugins)
	s.handle(http.MethodGet, "/api/plugins/catalogue", s.pluginHandler.GetPluginCatalogue) // Fetch from plugins.traefik.io
	s.handle(http.MethodGet, "/api/plugins/updates", s.pluginHandler.GetPluginUpdates)
	s.handle(http.MethodGet, "/api/plugins/{name}/usage", s.pluginHandler.GetPluginUsage)
	s.handle(http.MethodPost, "/api/plugins/install", s.pluginHandler.InstallPlugin)
	s.handle(http.MethodDelete, "/api/plugins/remove", s.pluginHandler.RemovePlugin)
	s.handle(http.MethodGet, "/api/plugins/configpath", s.pluginHandler.GetTraefikStaticConfigPath)
	s.handle(http.MethodPut, "/api/plugins/configpath", s.pluginHandler.UpdateTraefikStaticConfigPath)

	// Traefik API Routes - direct access to Traefik data
	// Following Mantrae pattern for comprehensive Traefik API access
	s.handle(http.MethodGet, "/api/traefik/overview", s.traefikHandler.GetOverview)
	s.handle(http.MethodGet, "/api/traefik/version", s.traefikHandler.GetVersion)
	s.handle(http.MethodGet, "/api/traefik/entrypoints", s.traefikHandler.GetEntrypoints)
	s.handle(http.MethodGet, "/api/traefik/routers", s.traefikHandler.GetRouters)
	s.handle(http.MethodGet, "/api/traefik/services", s.traefikHandler.GetServices)
	s.handle(http.MethodGet, "/api/traefik/middlewares", s.traefikHandler.GetMiddlewares)
	s.handle(http.MethodGet, "/api/traefik/data", s.traefikHandler.GetFullData)

	// mTLS Routes - Certificate Authority and client certificate management
	s.handle(http.MethodGet, "/api/mtls/config", s.mtlsHandler.GetConfig)
	s.handle(http.MethodPut, "/api/mtls/enable", s.mtlsHandler.EnableMTLS)
	s.handle(http.MethodPut, "/api/mtls/disable", s.mtlsHandler.DisableMTLS)
	s.handle(http.MethodPost, "/api/mtls/ca", s.mtlsHandler.CreateCA)
	s.handle(http.MethodDelete, "/api/mtls/ca", s.mtlsHandler.DeleteCA)
	s.handle(http.MethodPost, "/api/mtls/ca/cleanup", s.mtlsHandler.CleanupCAFiles)
	s.handle(http.MethodPut, "/api/mtls/config/path", s.mtlsHandler.UpdateCertsBasePath)
	s.handle(http.MethodGet, "/api/mtls/clients", s.mtlsHandler.GetClients)
	s.handle(http.MethodPost, "/api/mtls/clients", s.mtlsHandler.CreateClient)
	s.handle(http.MethodGet, "/api/mtls/clients/{id}", s.mtlsHandler.GetClient)
	s.handle(http.MethodGet, "/api/mtls/clients/{id}/download", s.mtlsHandler.DownloadClientP12)
	s.handle(http.MethodPut, "/api/mtls/clients/{id}/revoke", s.mtlsHandler.RevokeClient)
	s.handle(http.MethodDelete, "/api/mtls/clients/{id}", s.mtlsHandler.DeleteClient)
	s.handle(http.MethodGet, "/api/mtls/crl", s.mtlsHandler.GetCRL)
	s.handle(http.MethodGet, "/api/mtls/revocation", s.mtlsHandler.GetRevocationStatus)
	s.handle(http.MethodPost, "/api/mtls/ca/rollover", s.mtlsHandler.RolloverCA)
	s.handle(http.MethodPost, "/api/mtls/ca/end-overlap", s.mtlsHandler.EndCAOverlap)
	// Plugin detection and middleware configuration
	s.handle(http.MethodGet, "/api/mtls/plugin/check", s.mtlsHandler.CheckPlugin)
	s.handle(http.MethodGet, "/api/mtls/middleware/config", s.mtlsHandler.GetMiddlewareConfig)
	s.handle(http.MethodPut, "/api/mtls/middleware/config", s.mtlsHandler.UpdateMiddlewareConfig)

	// Security Routes - TLS hardening, secure headers, duplicate detection
	s.handle(http.MethodGet, "/api/security/config", s.securityHandler.GetConfig)
	s.handle(http.MethodPut, "/api/security/tls-hardening/enable", s.securityHandler.EnableTLSHardening)
	s.handle(http.MethodPut, "/api/security/tls-hardening/disable", s.securityHandler.DisableTLSHardening)
	s.handle(http.MethodPut, "/api/security/post-quantum-only/enable", s.securityHandler.EnablePostQuantumOnly)
	s.handle(http.MethodPut, "/api/security/post-quantum-only/disable", s.securityHandler.DisablePostQuantumOnly)
	s.handle(http.MethodPut, "/api/security/secure-headers/enable", s.securityHandler.EnableSecureHeaders)
	s.handle(http.MethodPut, "/api/security/secure-headers/disable", s.securityHandler.DisableSecureHeaders)
	s.handle(http.MethodPut, "/api/security/secure-headers/config", s.securityHandler.UpdateSecureHeadersConfig)
	s.handle(http.MethodPost, "/api/security/check-duplicates", s.securityHandler.CheckMiddlewareDuplicates)

	// Config Proxy Routes - Proxies Pangolin config with MW-manager additions
	// This endpoint is designed for Traefik's HTTP provider
	providerConfig := requireProviderToken(providerToken, s.proxyHandler.GetTraefikConfig)
	s.handle(http.MethodGet, "/api/traefik-config", providerConfig)
	s.handle(http.MethodPost, "/api/traefik-config/invalidate", s.proxyHandler.InvalidateCache)
	s.handle(http.MethodGet, "/api/traefik-config/status", s.proxyHandler.GetProxyStatus)

	// API v1 routes - for Traefik HTTP provider compatibility
	// Traefik expects the endpoint at /api/v1/traefik-config (same as Pangolin)
	// Config Proxy endpoint - replaces Pangolin's /api/v1/traefik-config
	s.handle(http.MethodGet, "/api/v1/traefik-config", providerConfig)
	s.handle(http.MethodPost, "/api/v1/traefik-config/invalidate", s.proxyHandler.InvalidateCache)
	s.handle(http.MethodGet, "/api/v1/traefik-config/status", s.proxyHandler.GetProxyStatus)

	// Serve the React app (Vite build output).
	uiPathToUse := uiPath
	if uiPathToUse == "" {
		uiPathToUse = defaultUIPath
	}

	ui, err := newStaticFileServer(uiPathToUse)
	if err != nil {
		slog.Warn("the web UI is not served; check UI_PATH", "path", uiPathToUse, "error", err)
	}

	// One handler owns every path no API route claimed. An unknown path under
	// /api is a 404 the client can parse; anything else belongs to the
	// client-side router, so it gets index.html and a deep link survives a
	// reload. Registering this unconditionally means an absent UI directory
	// changes what /some/page returns, not whether /api/nope is still JSON.
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if isAPIPath(r.URL.Path) {
			apierrors.RespondMessage(w, r, apierrors.CodeNotFound, "No API endpoint matches this path.", nil)
			return
		}
		if ui == nil {
			http.Error(w, "web UI is not available", http.StatusNotFound)
			return
		}
		ui.ServeHTTP(w, r)
	})
}

// handle registers a route behind the admin token check its route needs and
// records it in s.routes, so the route table can be read back and held fixed.
// Paths no route claims are answered by the fallback handler and are not
// recorded.
func (s *Server) handle(method, path string, h http.HandlerFunc) {
	s.mux.HandleFunc(method+" "+path, s.auth.guard(method, path, h))
	s.routes = append(s.routes, Route{Method: method, Path: path})
}

// defaultUIPath is where the Docker image places the built UI.
const defaultUIPath = "/app/ui/dist"

// isAPIPath reports whether p addresses the API rather than the UI. It matches
// "/api" itself and every path beneath it, and deliberately does not match a
// path such as "/apifoo", which belongs to the client-side router.
func isAPIPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/")
}

// Serve runs the server on a listener until Stop is called, and returns
// whatever else ended it. The caller opens the listener: app.Run from the
// configured port, a test on a port of its own. It does not watch for
// signals; the process has one owner of its shutdown, and that is app.Run.
// entrypointInterval is how often the entry points' middlewares are read again.
const entrypointInterval = 30 * time.Second

// entrypointFirstRead bounds the read made before the server answers, so a
// Traefik that does not answer delays the start by no more than this.
const entrypointFirstRead = 3 * time.Second

func (s *Server) Serve(listener net.Listener) error {
	// The CA's upkeep runs while the server does: it signs the CRL again
	// before it expires and ends a rollover's overlap on time.
	s.mtlsHandler.CertGenerator.StartMaintenance()
	// The first read is made before the server answers, so Traefik's first
	// poll is built with it and a later read does not end a build under way.
	ctx, cancel := context.WithTimeout(context.Background(), entrypointFirstRead)
	s.entrypoints.Refresh(ctx)
	cancel()
	go s.entrypoints.Start(entrypointInterval)
	slog.Info("api server listening", slog.String("address", listener.Addr().String()))

	if err := s.srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Stop stops accepting connections and waits for the requests already in
// flight, until ctx's deadline. A request still running then is cut off: the
// alternative is a process that will not exit.
func (s *Server) Stop(ctx context.Context) error {
	// Upkeep stops on every way out, after the requests have drained, so the
	// caller can close the database once Stop returns.
	defer s.mtlsHandler.CertGenerator.StopMaintenance()
	defer s.entrypoints.Stop()
	if err := s.srv.Shutdown(ctx); err != nil {
		if closeErr := s.srv.Close(); closeErr != nil {
			return fmt.Errorf("the server would not shut down: %w, and would not close: %w", err, closeErr)
		}
		return fmt.Errorf("the server would not shut down and was closed: %w", err)
	}
	slog.Info("api server stopped")
	return nil
}
