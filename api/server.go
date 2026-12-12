package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/api/handlers"
	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/services"
)

// Server represents the API server
type Server struct {
	db                      *sql.DB
	router                  *gin.Engine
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
	traefikStaticConfigPath string
}

// ServerConfig contains configuration options for the server
type ServerConfig struct {
	Port        string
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
}

// NewServer creates a new API server
func NewServer(dbWrapper *database.DB, config ServerConfig, configManager *services.ConfigManager, traefikStaticConfigPath string) *Server {
	// Get the underlying sql.DB for handlers that need it
	db := dbWrapper.DB

	// Set gin mode based on debug flag
	if !config.Debug {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.New()

	// Order matters. The request id comes first so everything after it, the
	// recovery handler included, can report which request it was. The body cap
	// comes before any handler reads a body.
	router.Use(requestID())
	router.Use(gin.Recovery())
	router.Use(securityHeaders())
	router.Use(bodyLimit())
	if config.Debug {
		router.Use(gin.Logger())
	} else {
		// In production, use a custom minimal logger
		router.Use(minimalLogger())
	}

	// CORS is off unless asked for. When it is on, the combination that must
	// not happen is credentials with a wildcard origin: it tells any page on
	// any site that it may send this service's cookies and read the reply, and
	// there is no authentication here to stop what comes back.
	if config.AllowCORS {
		corsConfig := corsConfigFor(config.CORSOrigin)
		router.Use(cors.New(corsConfig))
	}

	// Create request handlers
	middlewareHandler := handlers.NewMiddlewareHandler(db)
	resourceHandler := handlers.NewResourceHandler(db)
	configHandler := handlers.NewConfigHandler(db)
	dataSourceHandler := handlers.NewDataSourceHandler(configManager, config.AllowLocalDataSources)
	serviceHandler := handlers.NewServiceHandler(db)
	// Initialize PluginHandler with ConfigManager for Traefik API access
	pluginHandler := handlers.NewPluginHandler(db, traefikStaticConfigPath, configManager)
	// Initialize TraefikHandler for direct Traefik API access
	traefikHandler := handlers.NewTraefikHandler(db, configManager)
	// Initialize MTLSHandler for mTLS certificate management
	mtlsHandler := handlers.NewMTLSHandler(db)
	mtlsHandler.SetTraefikConfigPath(traefikStaticConfigPath)
	mtlsHandler.CertGenerator.SetCertsRoot(config.MTLSCertsRoot)

	// Initialize SecurityHandler for security features (TLS hardening, secure headers, duplicate detection)
	securityHandler := handlers.NewSecurityHandler(db, configManager)

	// Initialize ConfigProxy for Traefik config proxying
	configProxy := services.NewConfigProxy(dbWrapper, configManager, config.PangolinURL)
	proxyHandler := handlers.NewProxyHandler(configProxy)

	// Setup server with all handlers
	server := &Server{
		db:                      db,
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
		traefikStaticConfigPath: traefikStaticConfigPath,
		srv: &http.Server{
			Addr:              ":" + config.Port,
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
	server.setupRoutes(config.UIPath)

	return server
}

// setupRoutes configures all the routes for the API server
func (s *Server) setupRoutes(uiPath string) {
	// Liveness, readiness and version. Liveness deliberately checks nothing
	// beyond the process; see api/version.go for why.
	s.router.GET("/health", s.health)
	s.router.GET("/ready", s.ready)

	// API routes
	api := s.router.Group("/api")
	{
		api.GET("/version", s.version)

		// Middleware routes
		middlewares := api.Group("/middlewares")
		{
			middlewares.GET("", s.middlewareHandler.GetMiddlewares)
			middlewares.POST("", s.middlewareHandler.CreateMiddleware)
			middlewares.GET("/:id", s.middlewareHandler.GetMiddleware)
			middlewares.PUT("/:id", s.middlewareHandler.UpdateMiddleware)
			middlewares.DELETE("/:id", s.middlewareHandler.DeleteMiddleware)
		}

		// Service routes
		services := api.Group("/services")
		{
			services.GET("", s.serviceHandler.GetServices)
			services.POST("", s.serviceHandler.CreateService)
			services.GET("/:id", s.serviceHandler.GetService)
			services.PUT("/:id", s.serviceHandler.UpdateService)
			services.DELETE("/:id", s.serviceHandler.DeleteService)
		}

		// Resource routes
		resources := api.Group("/resources")
		{
			resources.GET("", s.resourceHandler.GetResources)
			resources.GET("/:id", s.resourceHandler.GetResource)
			resources.DELETE("/:id", s.resourceHandler.DeleteResource)
			resources.POST("/bulk-delete-disabled", s.resourceHandler.DeleteDisabledResources)

			// Middleware assignments
			resources.POST("/:id/middlewares", s.resourceHandler.AssignMiddleware)
			resources.POST("/:id/middlewares/bulk", s.resourceHandler.AssignMultipleMiddlewares)
			resources.DELETE("/:id/middlewares/:middlewareId", s.resourceHandler.RemoveMiddleware)

			// External (Traefik-native) middleware assignments
			resources.GET("/:id/external-middlewares", s.resourceHandler.GetExternalMiddlewares)
			resources.POST("/:id/external-middlewares", s.resourceHandler.AssignExternalMiddleware)
			resources.DELETE("/:id/external-middlewares/:name", s.resourceHandler.RemoveExternalMiddleware)

			// Service assignments
			resources.GET("/:id/service", s.serviceHandler.GetResourceService)
			resources.POST("/:id/service", s.serviceHandler.AssignServiceToResource)
			resources.DELETE("/:id/service", s.serviceHandler.RemoveServiceFromResource)

			// Router configuration routes
			resources.PUT("/:id/config/http", s.configHandler.UpdateHTTPConfig)
			resources.PUT("/:id/config/tls", s.configHandler.UpdateTLSConfig)
			resources.PUT("/:id/config/tcp", s.configHandler.UpdateTCPConfig)
			resources.PUT("/:id/config/headers", s.configHandler.UpdateHeadersConfig)
			resources.PUT("/:id/config/priority", s.configHandler.UpdateRouterPriority)
			resources.PUT("/:id/config/mtls", s.configHandler.UpdateMTLSConfig)
			resources.PUT("/:id/config/mtlswhitelist", s.configHandler.UpdateMTLSWhitelistConfig)
			// Per-resource security configuration
			resources.PUT("/:id/config/tls-hardening", s.securityHandler.UpdateResourceTLSHardening)
			resources.PUT("/:id/config/secure-headers", s.securityHandler.UpdateResourceSecureHeaders)
		}

		// Data source routes
		datasource := api.Group("/datasource")
		{
			datasource.GET("", s.dataSourceHandler.GetDataSources)
			datasource.GET("/active", s.dataSourceHandler.GetActiveDataSource)
			datasource.PUT("/active", s.dataSourceHandler.SetActiveDataSource)
			datasource.PUT("/:name", s.dataSourceHandler.UpdateDataSource)
			datasource.POST("/:name/test", s.dataSourceHandler.TestDataSourceConnection)
		}

		// Plugin Hub Routes - fetches plugins from Traefik API
		pluginsGroup := api.Group("/plugins")
		{
			pluginsGroup.GET("", s.pluginHandler.GetPlugins)
			pluginsGroup.GET("/catalogue", s.pluginHandler.GetPluginCatalogue) // Fetch from plugins.traefik.io
			pluginsGroup.GET("/:name/usage", s.pluginHandler.GetPluginUsage)
			pluginsGroup.POST("/install", s.pluginHandler.InstallPlugin)
			pluginsGroup.DELETE("/remove", s.pluginHandler.RemovePlugin)
			pluginsGroup.GET("/configpath", s.pluginHandler.GetTraefikStaticConfigPath)
			pluginsGroup.PUT("/configpath", s.pluginHandler.UpdateTraefikStaticConfigPath)
		}

		// Traefik API Routes - direct access to Traefik data
		// Following Mantrae pattern for comprehensive Traefik API access
		traefik := api.Group("/traefik")
		{
			traefik.GET("/overview", s.traefikHandler.GetOverview)
			traefik.GET("/version", s.traefikHandler.GetVersion)
			traefik.GET("/entrypoints", s.traefikHandler.GetEntrypoints)
			traefik.GET("/routers", s.traefikHandler.GetRouters)
			traefik.GET("/services", s.traefikHandler.GetServices)
			traefik.GET("/middlewares", s.traefikHandler.GetMiddlewares)
			traefik.GET("/data", s.traefikHandler.GetFullData)
		}

		// mTLS Routes - Certificate Authority and client certificate management
		mtls := api.Group("/mtls")
		{
			mtls.GET("/config", s.mtlsHandler.GetConfig)
			mtls.PUT("/enable", s.mtlsHandler.EnableMTLS)
			mtls.PUT("/disable", s.mtlsHandler.DisableMTLS)
			mtls.POST("/ca", s.mtlsHandler.CreateCA)
			mtls.DELETE("/ca", s.mtlsHandler.DeleteCA)
			mtls.PUT("/config/path", s.mtlsHandler.UpdateCertsBasePath)
			mtls.GET("/clients", s.mtlsHandler.GetClients)
			mtls.POST("/clients", s.mtlsHandler.CreateClient)
			mtls.GET("/clients/:id", s.mtlsHandler.GetClient)
			mtls.GET("/clients/:id/download", s.mtlsHandler.DownloadClientP12)
			mtls.PUT("/clients/:id/revoke", s.mtlsHandler.RevokeClient)
			mtls.DELETE("/clients/:id", s.mtlsHandler.DeleteClient)
			// Plugin detection and middleware configuration
			mtls.GET("/plugin/check", s.mtlsHandler.CheckPlugin)
			mtls.GET("/middleware/config", s.mtlsHandler.GetMiddlewareConfig)
			mtls.PUT("/middleware/config", s.mtlsHandler.UpdateMiddlewareConfig)
		}

		// Security Routes - TLS hardening, secure headers, duplicate detection
		security := api.Group("/security")
		{
			security.GET("/config", s.securityHandler.GetConfig)
			security.PUT("/tls-hardening/enable", s.securityHandler.EnableTLSHardening)
			security.PUT("/tls-hardening/disable", s.securityHandler.DisableTLSHardening)
			security.PUT("/secure-headers/enable", s.securityHandler.EnableSecureHeaders)
			security.PUT("/secure-headers/disable", s.securityHandler.DisableSecureHeaders)
			security.PUT("/secure-headers/config", s.securityHandler.UpdateSecureHeadersConfig)
			security.POST("/check-duplicates", s.securityHandler.CheckMiddlewareDuplicates)
		}

		// Config Proxy Routes - Proxies Pangolin config with MW-manager additions
		// This endpoint is designed for Traefik's HTTP provider
		api.GET("/traefik-config", s.proxyHandler.GetTraefikConfig)
		api.POST("/traefik-config/invalidate", s.proxyHandler.InvalidateCache)
		api.GET("/traefik-config/status", s.proxyHandler.GetProxyStatus)
	}

	// API v1 routes - for Traefik HTTP provider compatibility
	// Traefik expects the endpoint at /api/v1/traefik-config (same as Pangolin)
	v1 := s.router.Group("/api/v1")
	{
		// Config Proxy endpoint - replaces Pangolin's /api/v1/traefik-config
		v1.GET("/traefik-config", s.proxyHandler.GetTraefikConfig)
		v1.POST("/traefik-config/invalidate", s.proxyHandler.InvalidateCache)
		v1.GET("/traefik-config/status", s.proxyHandler.GetProxyStatus)
	}

	// Serve the React app (Vite build output).
	uiPathToUse := uiPath
	if uiPathToUse == "" {
		uiPathToUse = defaultUIPath
	}

	ui, err := newStaticFileServer(uiPathToUse)
	if err != nil {
		log.Printf("Warning: web UI will not be served from %s: %v", uiPathToUse, err)
	}

	// One handler owns every path no API route claimed. An unknown path under
	// /api is a 404 the client can parse; anything else belongs to the
	// client-side router, so it gets index.html and a deep link survives a
	// reload. Registering this unconditionally means an absent UI directory
	// changes what /some/page returns, not whether /api/nope is still JSON.
	s.router.NoRoute(func(c *gin.Context) {
		if isAPIPath(c.Request.URL.Path) {
			apierrors.RespondMessage(c, apierrors.CodeNotFound, "No API endpoint matches this path.", nil)
			return
		}
		if ui == nil {
			c.String(http.StatusNotFound, "web UI is not available")
			return
		}
		ui.ServeHTTP(c.Writer, c.Request)
	})
}

// defaultUIPath is where the Docker image places the built UI.
const defaultUIPath = "/app/ui/dist"

// isAPIPath reports whether p addresses the API rather than the UI. It matches
// "/api" itself and every path beneath it, and deliberately does not match a
// path such as "/apifoo", which belongs to the client-side router.
func isAPIPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/")
}

// Start serves until the listener stops, and returns whatever ended it. A
// shutdown asked for through Stop is not an error.
//
// It does not watch for signals. It used to, while main watched for them too,
// so a SIGTERM started two shutdowns: the server stopped itself and then main
// stopped it again, and the order of everything else — the watchers, the
// generator, the database — was decided by whichever won. One owner of the
// process's shutdown is the only version of this that can be reasoned about.
func (s *Server) Start() error {
	listener, err := net.Listen("tcp", s.srv.Addr)
	if err != nil {
		return fmt.Errorf("the api server could not listen on %s: %w", s.srv.Addr, err)
	}
	return s.serve(listener)
}

// serve runs the server on a listener. Start opens one from the configured
// address; a test opens its own, which is how the drain below is exercised
// without guessing a free port.
func (s *Server) serve(listener net.Listener) error {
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
	if err := s.srv.Shutdown(ctx); err != nil {
		if closeErr := s.srv.Close(); closeErr != nil {
			return fmt.Errorf("the server would not shut down: %w, and would not close: %w", err, closeErr)
		}
		return fmt.Errorf("the server would not shut down and was closed: %w", err)
	}
	slog.Info("api server stopped")
	return nil
}

// minimalLogger returns a Gin middleware for minimal request logging
func minimalLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Start timer
		start := time.Now()

		// Process request
		c.Next()

		// Probes are the most frequent requests this service gets and say
		// nothing when they succeed, so they are not logged.
		if isProbePath(c.Request.URL.Path) {
			return
		}
		// Only requests that failed. The request id is what ties this line to
		// the error body the caller holds and to anything else logged while
		// the request was being served.
		if c.Writer.Status() >= http.StatusBadRequest || len(c.Errors) > 0 {
			slog.Info("request failed",
				slog.String("request_id", apierrors.RequestIDFrom(c)),
				slog.String("method", c.Request.Method),
				slog.String("path", c.Request.URL.Path),
				slog.Int("status", c.Writer.Status()),
				slog.Duration("took", time.Since(start)),
				slog.String("client_ip", c.ClientIP()),
			)
		}
	}
}

// corsConfigFor builds the CORS configuration for an ALLOW_CORS=true
// deployment.
//
// With CORS_ORIGIN set, those origins are allowed and credentials with them,
// which is what a separate front end on a known host needs. With CORS_ORIGIN
// empty, the only safe reading of "allow CORS" is a wildcard origin without
// credentials: the browser will then refuse to send cookies, which is the
// point. Combining the two is what the specification forbids and what the
// previous configuration did.
func corsConfigFor(originList string) cors.Config {
	config := cors.Config{
		AllowMethods:  []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:  []string{"Origin", "Content-Type", "Accept", requestIDHeader},
		ExposeHeaders: []string{"Content-Length", requestIDHeader},
		MaxAge:        12 * time.Hour,
	}

	origins := parseOrigins(originList)
	if len(origins) > 0 {
		config.AllowOrigins = origins
		config.AllowCredentials = true
		return config
	}

	log.Println("Warning: ALLOW_CORS is set with no CORS_ORIGIN, so any origin may call this API; credentials are refused in that mode")
	config.AllowAllOrigins = true
	config.AllowCredentials = false
	return config
}

// parseOrigins splits a comma-separated origin list, dropping blanks and a
// literal "*", which would otherwise reintroduce the wildcard with credentials
// through the named-origin path.
func parseOrigins(originList string) []string {
	var origins []string
	for _, candidate := range strings.Split(originList, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if candidate == "*" {
			log.Println("Warning: CORS_ORIGIN=\"*\" is ignored; leave it empty to allow any origin without credentials")
			continue
		}
		origins = append(origins, candidate)
	}
	return origins
}

// isProbePath reports whether a path is one an orchestrator polls.
func isProbePath(path string) bool {
	switch path {
	case "/health", "/ready", "/ping":
		return true
	default:
		return false
	}
}
