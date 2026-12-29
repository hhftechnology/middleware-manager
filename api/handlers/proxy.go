package handlers

import (
	"log/slog"
	"net/http"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/httpjson"
	"github.com/hhftechnology/middleware-manager/services"
)

// ProxyHandler handles the config proxy endpoint for Traefik
type ProxyHandler struct {
	ConfigProxy *services.ConfigProxy
	// Entrypoints, when set, says which middlewares Traefik's entry points
	// add; the status reports them and any problem with them.
	Entrypoints func() *services.EntrypointSnapshot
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
		// upstream refused, what it said. The config proxy already logged the
		// failure once, so this request's own line is debug.
		apierrors.RespondLogged(w, r, apierrors.CodeUpstreamUnavailable,
			"The Traefik configuration could not be assembled.", err)
		return
	}

	// Traefik expects a JSON response with http, tcp, udp, tls sections.
	writeTraefikConfig(w, config)
}

// writeTraefikConfig sends the configuration Traefik reads. When nothing was
// changed it is Pangolin's response byte for byte. Otherwise it is encoded
// without HTML escaping, so a rule's && reaches Traefik as written.
func writeTraefikConfig(w http.ResponseWriter, config *services.ProxiedTraefikConfig) {
	body, ok := config.Verbatim()
	if !ok {
		// MarshalJSON is called directly: encoding/json would compact the
		// upstream's own values, which go out as Pangolin wrote them.
		encoded, err := config.MarshalJSON()
		if err != nil {
			slog.Error("the Traefik configuration could not be encoded", "error", err)
			httpjson.Write(w, http.StatusInternalServerError, map[string]string{
				"message": "The Traefik configuration could not be encoded. See the service log for the reason."})
			return
		}
		body = encoded
	}
	w.Header().Set("Content-Type", httpjson.ContentType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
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
		// reason stays out of the answer because it names the upstream; the
		// config proxy logged it once when the failure began.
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
	// pangolin_mtls names the resources Pangolin's own mutual TLS covers,
	// whose TLS settings this service never changes. It is always a list.
	pangolinMTLS := h.ConfigProxy.PangolinMTLSResources()
	if pangolinMTLS == nil {
		pangolinMTLS = []string{}
	}
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"status":        "healthy",
		"message":       "Config proxy is operational",
		"warnings":      warnings,
		"pangolin_mtls": pangolinMTLS,
		"entrypoints":   entrypointStatus(h.Entrypoints),
	})
}

// entrypointStatus is the entry point part of the status: where it was read,
// the middlewares each entry point adds and what is wrong with them. Lists are
// never null.
func entrypointStatus(source func() *services.EntrypointSnapshot) map[string]interface{} {
	snapshot := &services.EntrypointSnapshot{Source: services.EntrypointSourceNone}
	if source != nil {
		snapshot = source()
	}
	entrypoints := snapshot.Entrypoints
	if entrypoints == nil {
		entrypoints = []services.EntrypointInfo{}
	}
	problems := snapshot.Problems
	if problems == nil {
		problems = []services.EntrypointProblem{}
	}
	status := map[string]interface{}{"source": snapshot.Source, "entrypoints": entrypoints, "problems": problems}
	if !snapshot.ReadAt.IsZero() {
		status["read_at"] = snapshot.ReadAt
	}
	return status
}
