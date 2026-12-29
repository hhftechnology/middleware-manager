package handlers

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// TraefikHandler handles Traefik API proxy requests
type TraefikHandler struct {
	DB            *sql.DB
	ConfigManager *services.ConfigManager
}

// NewTraefikHandler creates a new Traefik handler
func NewTraefikHandler(db *sql.DB, configManager *services.ConfigManager) *TraefikHandler {
	return &TraefikHandler{
		DB:            db,
		ConfigManager: configManager,
	}
}

// getFetcher gets the appropriate fetcher based on active data source
func (h *TraefikHandler) getFetcher() (*services.TraefikFetcher, error) {
	config, err := h.ConfigManager.GetActiveDataSourceConfig()
	if err != nil {
		return nil, err
	}

	// For Traefik data, always use TraefikFetcher
	// If current source is Pangolin, we'll use the Traefik config from data sources
	if config.Type == models.PangolinAPI {
		// Try to get Traefik config if available
		sources := h.ConfigManager.GetDataSources()
		if traefikConfig, ok := sources["traefik"]; ok {
			config = traefikConfig
		}
	}

	return services.NewTraefikFetcher(config), nil
}

// Fetcher returns a fetcher for Traefik's API, or nil when the data source
// settings cannot be read.
func (h *TraefikHandler) Fetcher() *services.TraefikFetcher {
	fetcher, err := h.getFetcher()
	if err != nil {
		return nil
	}
	return fetcher
}

// GetOverview returns the Traefik overview
func (h *TraefikHandler) GetOverview(w http.ResponseWriter, r *http.Request) {
	fetcher, err := h.getFetcher()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get data source configuration", err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	overview, err := fetcher.GetOverview(ctx)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch Traefik overview", err)
		return
	}

	if overview == nil {
		httpjson.Write(w, http.StatusOK, map[string]interface{}{
			"http": map[string]interface{}{
				"routers":     map[string]interface{}{"total": 0, "warnings": 0, "errors": 0},
				"services":    map[string]interface{}{"total": 0, "warnings": 0, "errors": 0},
				"middlewares": map[string]interface{}{"total": 0, "warnings": 0, "errors": 0},
			},
			"tcp": map[string]interface{}{
				"routers":     map[string]interface{}{"total": 0, "warnings": 0, "errors": 0},
				"services":    map[string]interface{}{"total": 0, "warnings": 0, "errors": 0},
				"middlewares": map[string]interface{}{"total": 0, "warnings": 0, "errors": 0},
			},
			"udp": map[string]interface{}{
				"routers":     map[string]interface{}{"total": 0, "warnings": 0, "errors": 0},
				"services":    map[string]interface{}{"total": 0, "warnings": 0, "errors": 0},
				"middlewares": map[string]interface{}{"total": 0, "warnings": 0, "errors": 0},
			},
			"features":  map[string]interface{}{},
			"providers": []string{},
		})
		return
	}

	httpjson.Write(w, http.StatusOK, overview)
}

// GetVersion returns the Traefik version
func (h *TraefikHandler) GetVersion(w http.ResponseWriter, r *http.Request) {
	fetcher, err := h.getFetcher()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get data source configuration", err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	version, err := fetcher.GetVersion(ctx)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch Traefik version", err)
		return
	}

	if version == nil {
		httpjson.Write(w, http.StatusOK, map[string]interface{}{
			"version":  "unknown",
			"codename": "unknown",
		})
		return
	}

	httpjson.Write(w, http.StatusOK, version)
}

// GetEntrypoints returns Traefik entrypoints
func (h *TraefikHandler) GetEntrypoints(w http.ResponseWriter, r *http.Request) {
	fetcher, err := h.getFetcher()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get data source configuration", err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	entrypoints, err := fetcher.GetEntrypoints(ctx)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch Traefik entrypoints", err)
		return
	}

	httpjson.Write(w, http.StatusOK, entrypoints)
}

// GetRouters returns Traefik routers with optional protocol filter
func (h *TraefikHandler) GetRouters(w http.ResponseWriter, r *http.Request) {
	fetcher, err := h.getFetcher()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get data source configuration", err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	protocolType := r.URL.Query().Get("type")

	switch protocolType {
	case "http", "":
		routers, err := fetcher.GetTraefikRouters(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch HTTP routers", err)
			return
		}
		httpjson.Write(w, http.StatusOK, routers)

	case "tcp":
		routers, err := fetcher.GetTCPRouters(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch TCP routers", err)
			return
		}
		httpjson.Write(w, http.StatusOK, routers)

	case "udp":
		routers, err := fetcher.GetUDPRouters(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch UDP routers", err)
			return
		}
		httpjson.Write(w, http.StatusOK, routers)

	case "all":
		data, err := fetcher.FetchFullData(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch routers", err)
			return
		}
		httpjson.Write(w, http.StatusOK, map[string]interface{}{
			"http": data.HTTPRouters,
			"tcp":  data.TCPRouters,
			"udp":  data.UDPRouters,
			"total": map[string]interface{}{
				"http": len(data.HTTPRouters),
				"tcp":  len(data.TCPRouters),
				"udp":  len(data.UDPRouters),
			},
		})

	default:
		ResponseWithError(w, r, http.StatusBadRequest, "Invalid protocol type. Use: http, tcp, udp, or all")
	}
}

// GetServices returns Traefik services with optional protocol filter
func (h *TraefikHandler) GetServices(w http.ResponseWriter, r *http.Request) {
	fetcher, err := h.getFetcher()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get data source configuration", err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	protocolType := r.URL.Query().Get("type")

	switch protocolType {
	case "http", "":
		services, err := fetcher.GetTraefikServices(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch HTTP services", err)
			return
		}
		httpjson.Write(w, http.StatusOK, services)

	case "tcp":
		services, err := fetcher.GetTCPServices(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch TCP services", err)
			return
		}
		httpjson.Write(w, http.StatusOK, services)

	case "udp":
		services, err := fetcher.GetUDPServices(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch UDP services", err)
			return
		}
		httpjson.Write(w, http.StatusOK, services)

	case "all":
		data, err := fetcher.FetchFullData(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch services", err)
			return
		}
		httpjson.Write(w, http.StatusOK, map[string]interface{}{
			"http": data.HTTPServices,
			"tcp":  data.TCPServices,
			"udp":  data.UDPServices,
			"total": map[string]interface{}{
				"http": len(data.HTTPServices),
				"tcp":  len(data.TCPServices),
				"udp":  len(data.UDPServices),
			},
		})

	default:
		ResponseWithError(w, r, http.StatusBadRequest, "Invalid protocol type. Use: http, tcp, udp, or all")
	}
}

// GetMiddlewares returns Traefik middlewares with optional protocol filter
func (h *TraefikHandler) GetMiddlewares(w http.ResponseWriter, r *http.Request) {
	fetcher, err := h.getFetcher()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get data source configuration", err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	protocolType := r.URL.Query().Get("type")

	switch protocolType {
	case "http", "":
		middlewares, err := fetcher.GetTraefikMiddlewares(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch HTTP middlewares", err)
			return
		}
		httpjson.Write(w, http.StatusOK, middlewares)

	case "tcp":
		middlewares, err := fetcher.GetTCPMiddlewares(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch TCP middlewares", err)
			return
		}
		httpjson.Write(w, http.StatusOK, middlewares)

	case "all":
		data, err := fetcher.FetchFullData(ctx)
		if err != nil {
			ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch middlewares", err)
			return
		}
		httpjson.Write(w, http.StatusOK, map[string]interface{}{
			"http": data.HTTPMiddlewares,
			"tcp":  data.TCPMiddlewares,
			"total": map[string]interface{}{
				"http": len(data.HTTPMiddlewares),
				"tcp":  len(data.TCPMiddlewares),
			},
		})

	default:
		ResponseWithError(w, r, http.StatusBadRequest, "Invalid protocol type. Use: http, tcp, or all")
	}
}

// GetFullData returns all Traefik data in one request
func (h *TraefikHandler) GetFullData(w http.ResponseWriter, r *http.Request) {
	fetcher, err := h.getFetcher()
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get data source configuration", err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	data, err := fetcher.FetchFullData(ctx)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadGateway, "Failed to fetch Traefik data", err)
		return
	}

	httpjson.Write(w, http.StatusOK, data)
}
