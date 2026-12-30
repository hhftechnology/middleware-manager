package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
)

// ConfigHandler handles the per-resource configuration updates. Every update
// follows the same three steps: check the id and the body, check that the
// resource exists and is not disabled, then write the columns in one statement.
type ConfigHandler struct {
	DB *sql.DB
}

// NewConfigHandler creates a new config handler
func NewConfigHandler(db *sql.DB) *ConfigHandler {
	return &ConfigHandler{DB: db}
}

// bindResourceUpdate runs the prologue every update shares: an allowlisted id,
// a body that decodes into input, and a resource that exists and is active.
// It answers the refusal itself and reports whether the caller may go on.
func (h *ConfigHandler) bindResourceUpdate(w http.ResponseWriter, r *http.Request, input interface{}) (string, bool) {
	id, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return "", false
	}
	if err := httpjson.Decode(r, input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return "", false
	}

	var status string
	err := h.DB.QueryRowContext(r.Context(), "SELECT status FROM resources WHERE id = ?", id).Scan(&status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		ResponseWithError(w, r, http.StatusNotFound, "Resource not found")
		return "", false
	case err != nil:
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Database error", err)
		return "", false
	case status == "disabled":
		ResponseWithError(w, r, http.StatusBadRequest, "Cannot update a disabled resource")
		return "", false
	}
	return id, true
}

// updateResource writes the given columns of one resource and stamps
// updated_at. A single UPDATE is atomic on its own, so no transaction is
// needed. The column list is always a constant in this file, never input.
func (h *ConfigHandler) updateResource(w http.ResponseWriter, r *http.Request, id, setClause, failure string, args ...interface{}) bool {
	args = append(args, time.Now(), id)
	if _, err := h.DB.ExecContext(r.Context(),
		"UPDATE resources SET "+setClause+", updated_at = ? WHERE id = ?", args...); err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, failure, err)
		return false
	}
	return true
}

func logResourceUpdate(w http.ResponseWriter, r *http.Request, id, what string) {
	slog.Info("resource configuration updated",
		slog.String("resource_id", id),
		slog.String("setting", what),
		slog.String("request_id", apierrors.RequestIDFrom(r.Context())))
}

// UpdateRouterPriority sets the router priority and marks it as chosen by the
// user, so a later Pangolin sync does not overwrite it.
func (h *ConfigHandler) UpdateRouterPriority(w http.ResponseWriter, r *http.Request) {
	var input struct {
		RouterPriority int `json:"router_priority" binding:"required"`
	}
	id, ok := h.bindResourceUpdate(w, r, &input)
	if !ok {
		return
	}
	if !h.updateResource(w, r, id, "router_priority = ?, router_priority_manual = 1",
		"Failed to update router priority", input.RouterPriority) {
		return
	}

	logResourceUpdate(w, r, id, "router_priority")
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":              id,
		"router_priority": input.RouterPriority,
	})
}

// UpdateHTTPConfig updates the HTTP router entrypoints configuration
func (h *ConfigHandler) UpdateHTTPConfig(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Entrypoints string `json:"entrypoints"`
	}
	id, ok := h.bindResourceUpdate(w, r, &input)
	if !ok {
		return
	}
	if input.Entrypoints == "" {
		input.Entrypoints = "websecure"
	}
	if !h.updateResource(w, r, id, "entrypoints = ?", "Failed to update resource", input.Entrypoints) {
		return
	}

	logResourceUpdate(w, r, id, "entrypoints")
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":          id,
		"entrypoints": input.Entrypoints,
	})
}

// UpdateTLSConfig updates the TLS certificate domains configuration
func (h *ConfigHandler) UpdateTLSConfig(w http.ResponseWriter, r *http.Request) {
	var input struct {
		TLSDomains string `json:"tls_domains"`
	}
	id, ok := h.bindResourceUpdate(w, r, &input)
	if !ok {
		return
	}
	if !h.updateResource(w, r, id, "tls_domains = ?", "Failed to update TLS domains", input.TLSDomains) {
		return
	}

	logResourceUpdate(w, r, id, "tls_domains")
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":          id,
		"tls_domains": input.TLSDomains,
	})
}

// UpdateTCPConfig updates the TCP SNI router configuration
func (h *ConfigHandler) UpdateTCPConfig(w http.ResponseWriter, r *http.Request) {
	var input struct {
		TCPEnabled     bool   `json:"tcp_enabled"`
		TCPEntrypoints string `json:"tcp_entrypoints"`
		TCPSNIRule     string `json:"tcp_sni_rule"`
	}
	id, ok := h.bindResourceUpdate(w, r, &input)
	if !ok {
		return
	}
	if input.TCPEntrypoints == "" {
		input.TCPEntrypoints = "tcp"
	}
	if !h.updateResource(w, r, id, "tcp_enabled = ?, tcp_entrypoints = ?, tcp_sni_rule = ?",
		"Failed to update TCP configuration",
		boolToInt(input.TCPEnabled), input.TCPEntrypoints, input.TCPSNIRule) {
		return
	}

	logResourceUpdate(w, r, id, "tcp")
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":              id,
		"tcp_enabled":     input.TCPEnabled,
		"tcp_entrypoints": input.TCPEntrypoints,
		"tcp_sni_rule":    input.TCPSNIRule,
	})
}

// UpdateMTLSConfig turns mTLS on or off for a resource. Turning it on needs
// global mTLS, and turns TLS hardening off because mTLS already includes it.
func (h *ConfigHandler) UpdateMTLSConfig(w http.ResponseWriter, r *http.Request) {
	var input struct {
		MTLSEnabled bool `json:"mtls_enabled"`
	}
	id, ok := h.bindResourceUpdate(w, r, &input)
	if !ok {
		return
	}

	if !input.MTLSEnabled {
		if !h.updateResource(w, r, id, "mtls_enabled = 0", "Failed to update mTLS configuration") {
			return
		}
		logResourceUpdate(w, r, id, "mtls")
		httpjson.Write(w, http.StatusOK, map[string]interface{}{"id": id, "mtls_enabled": false})
		return
	}

	var globalEnabled int
	err := h.DB.QueryRowContext(r.Context(), "SELECT enabled FROM mtls_config WHERE id = 1").Scan(&globalEnabled)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to check mTLS status", err)
		return
	}
	if globalEnabled != 1 {
		ResponseWithError(w, r, http.StatusBadRequest, "Cannot enable mTLS on resource: global mTLS is not enabled")
		return
	}
	if !h.updateResource(w, r, id, "mtls_enabled = 1, tls_hardening_enabled = 0", "Failed to update mTLS configuration") {
		return
	}

	logResourceUpdate(w, r, id, "mtls")
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":                    id,
		"mtls_enabled":          true,
		"tls_hardening_enabled": false,
		"message":               "mTLS enabled. TLS hardening automatically disabled (mTLS includes TLS hardening).",
	})
}

// UpdateMTLSWhitelistConfig updates per-resource mtlswhitelist plugin configuration
func (h *ConfigHandler) UpdateMTLSWhitelistConfig(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Rules           []interface{}          `json:"rules"`
		RequestHeaders  map[string]string      `json:"request_headers"`
		RejectMessage   string                 `json:"reject_message"`
		RejectCode      *int                   `json:"reject_code"`
		RefreshInterval string                 `json:"refresh_interval"`
		ExternalData    map[string]interface{} `json:"external_data"`
	}
	id, ok := h.bindResourceUpdate(w, r, &input)
	if !ok {
		return
	}

	rulesJSON := "[]"
	if input.Rules != nil {
		rulesJSON = mustJSON(input.Rules)
	}
	requestHeadersJSON := "{}"
	if input.RequestHeaders != nil {
		requestHeadersJSON = mustJSON(input.RequestHeaders)
	}
	// An empty object is what the screen sends for a blank External Data
	// field; it is stored as nothing, the same as a field never set.
	externalDataJSON := ""
	if len(input.ExternalData) > 0 {
		externalDataJSON = mustJSON(input.ExternalData)
	}
	rejectCode := 403
	if input.RejectCode != nil {
		rejectCode = *input.RejectCode
	}

	if !h.updateResource(w, r, id,
		"mtls_rules = ?, mtls_request_headers = ?, mtls_reject_message = ?, mtls_reject_code = ?, mtls_refresh_interval = ?, mtls_external_data = ?",
		"Failed to update mTLS whitelist configuration",
		rulesJSON, requestHeadersJSON, input.RejectMessage, rejectCode, input.RefreshInterval, externalDataJSON) {
		return
	}

	logResourceUpdate(w, r, id, "mtls_whitelist")
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":                    id,
		"mtls_rules":            rulesJSON,
		"mtls_request_headers":  requestHeadersJSON,
		"mtls_reject_message":   input.RejectMessage,
		"mtls_reject_code":      rejectCode,
		"mtls_refresh_interval": input.RefreshInterval,
		"mtls_external_data":    externalDataJSON,
	})
}

// UpdateHeadersConfig updates the custom headers configuration
func (h *ConfigHandler) UpdateHeadersConfig(w http.ResponseWriter, r *http.Request) {
	var input struct {
		CustomHeaders map[string]string `json:"custom_headers" binding:"required"`
	}
	id, ok := h.bindResourceUpdate(w, r, &input)
	if !ok {
		return
	}
	if !h.updateResource(w, r, id, "custom_headers = ?", "Failed to update custom headers",
		mustJSON(input.CustomHeaders)) {
		return
	}

	logResourceUpdate(w, r, id, "custom_headers")
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"id":             id,
		"custom_headers": input.CustomHeaders,
	})
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// mustJSON encodes a value made only of maps, slices, strings, numbers and
// booleans, such as one decoded from a request body, which encoding/json
// always accepts.
func mustJSON(value interface{}) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic("re-encoding decoded JSON failed: " + err.Error())
	}
	return string(data)
}
