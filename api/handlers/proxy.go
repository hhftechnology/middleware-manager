package handlers

import (
	"log/slog"
	"net/http"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/services"
)

// ProxyHandler handles the config proxy endpoint for Traefik
type ProxyHandler struct {
	ConfigProxy *services.ConfigProxy
}

// NewProxyHandler creates a new proxy handler
func NewProxyHandler(configProxy *services.ConfigProxy) *ProxyHandler {
	return &ProxyHandler{
		ConfigProxy: configProxy,
	}
}

// GetTraefikConfig returns merged Pangolin + MW-manager configuration
// This endpoint is designed to be used by Traefik's HTTP provider
// GET /api/traefik-config
func (h *ProxyHandler) GetTraefikConfig(w http.ResponseWriter, r *http.Request) {
	config, err := h.ConfigProxy.GetMergedConfig(r.Context())
	if err != nil {
		// The reason is logged, not answered with. Traefik polls this
		// endpoint, and so can anything else that reaches the port: the error
		// behind a failure here names the upstream's address and, when the
		// upstream refused, what it said.
		apierrors.RespondMessage(w, r, apierrors.CodeUpstreamUnavailable,
			"The Traefik configuration could not be assembled.", err)
		return
	}

	// Return the merged configuration
	// Traefik expects a JSON response with http, tcp, udp, tls sections
	httpjson.Write(w, http.StatusOK, config)
}

// InvalidateCache forces the proxy to fetch fresh configuration
// POST /api/traefik-config/invalidate
func (h *ProxyHandler) InvalidateCache(w http.ResponseWriter, r *http.Request) {
	h.ConfigProxy.InvalidateCache()
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "Cache invalidated successfully",
	})
}

// GetProxyStatus returns the current status of the config proxy
// GET /api/traefik-config/status
func (h *ProxyHandler) GetProxyStatus(w http.ResponseWriter, r *http.Request) {
	// Try to get config to check if everything is working
	_, err := h.ConfigProxy.GetMergedConfig(r.Context())

	if err != nil {
		// Unhealthy is reported as a 200 with a status field, because this
		// endpoint answers "how is the proxy" rather than "did this request
		// work", and a monitor reading it needs the answer either way. The
		// reason goes to the log for the same reason as in GetTraefikConfig:
		// it names the upstream.
		slog.Error("config proxy is unhealthy",
			slog.String("request_id", apierrors.RequestIDFrom(r.Context())),
			slog.String("error", err.Error()),
		)
		httpjson.Write(w, http.StatusOK, map[string]interface{}{
			"status":  "unhealthy",
			"message": "The configuration could not be assembled. See the service log for the reason.",
		})
		return
	}

	// warnings lists the overrides the merge left out and why, such as a
	// resource whose TLS Pangolin already set. It is always a list, so a
	// client can show it without checking for null.
	warnings := h.ConfigProxy.Warnings()
	if warnings == nil {
		warnings = []services.ProxyWarning{}
	}
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"status":   "healthy",
		"message":  "Config proxy is operational",
		"warnings": warnings,
	})
}
