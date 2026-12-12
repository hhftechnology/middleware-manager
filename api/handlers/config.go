package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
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
func (h *ConfigHandler) bindResourceUpdate(c *gin.Context, input interface{}) (string, bool) {
	id, ok := validParam(c, "id", "The resource id")
	if !ok {
		return "", false
	}
	if err := c.ShouldBindJSON(input); err != nil {
		ResponseWithErrorFor(c, http.StatusBadRequest, "The request body is not valid.", err)
		return "", false
	}

	var status string
	err := h.DB.QueryRowContext(c.Request.Context(), "SELECT status FROM resources WHERE id = ?", id).Scan(&status)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		ResponseWithError(c, http.StatusNotFound, "Resource not found")
		return "", false
	case err != nil:
		ResponseWithErrorFor(c, http.StatusInternalServerError, "Database error", err)
		return "", false
	case status == "disabled":
		ResponseWithError(c, http.StatusBadRequest, "Cannot update a disabled resource")
		return "", false
	}
	return id, true
}

// updateResource writes the given columns of one resource and stamps
// updated_at. A single UPDATE is atomic on its own, so no transaction is
// needed. The column list is always a constant in this file, never input.
func (h *ConfigHandler) updateResource(c *gin.Context, id, setClause, failure string, args ...interface{}) bool {
	args = append(args, time.Now(), id)
	if _, err := h.DB.ExecContext(c.Request.Context(),
		"UPDATE resources SET "+setClause+", updated_at = ? WHERE id = ?", args...); err != nil {
		ResponseWithErrorFor(c, http.StatusInternalServerError, failure, err)
		return false
	}
	return true
}

func logResourceUpdate(c *gin.Context, id, what string) {
	slog.Info("resource configuration updated",
		slog.String("resource_id", id),
		slog.String("setting", what),
		slog.String("request_id", apierrors.RequestIDFrom(c)))
}

// UpdateRouterPriority sets the router priority and marks it as chosen by the
// user, so a later Pangolin sync does not overwrite it.
func (h *ConfigHandler) UpdateRouterPriority(c *gin.Context) {
	var input struct {
		RouterPriority int `json:"router_priority" binding:"required"`
	}
	id, ok := h.bindResourceUpdate(c, &input)
	if !ok {
		return
	}
	if !h.updateResource(c, id, "router_priority = ?, router_priority_manual = 1",
		"Failed to update router priority", input.RouterPriority) {
		return
	}

	logResourceUpdate(c, id, "router_priority")
	c.JSON(http.StatusOK, gin.H{
		"id":              id,
		"router_priority": input.RouterPriority,
	})
}

// UpdateHTTPConfig updates the HTTP router entrypoints configuration
func (h *ConfigHandler) UpdateHTTPConfig(c *gin.Context) {
	var input struct {
		Entrypoints string `json:"entrypoints"`
	}
	id, ok := h.bindResourceUpdate(c, &input)
	if !ok {
		return
	}
	if input.Entrypoints == "" {
		input.Entrypoints = "websecure"
	}
	if !h.updateResource(c, id, "entrypoints = ?", "Failed to update resource", input.Entrypoints) {
		return
	}

	logResourceUpdate(c, id, "entrypoints")
	c.JSON(http.StatusOK, gin.H{
		"id":          id,
		"entrypoints": input.Entrypoints,
	})
}

// UpdateTLSConfig updates the TLS certificate domains configuration
func (h *ConfigHandler) UpdateTLSConfig(c *gin.Context) {
	var input struct {
		TLSDomains string `json:"tls_domains"`
	}
	id, ok := h.bindResourceUpdate(c, &input)
	if !ok {
		return
	}
	if !h.updateResource(c, id, "tls_domains = ?", "Failed to update TLS domains", input.TLSDomains) {
		return
	}

	logResourceUpdate(c, id, "tls_domains")
	c.JSON(http.StatusOK, gin.H{
		"id":          id,
		"tls_domains": input.TLSDomains,
	})
}

// UpdateTCPConfig updates the TCP SNI router configuration
func (h *ConfigHandler) UpdateTCPConfig(c *gin.Context) {
	var input struct {
		TCPEnabled     bool   `json:"tcp_enabled"`
		TCPEntrypoints string `json:"tcp_entrypoints"`
		TCPSNIRule     string `json:"tcp_sni_rule"`
	}
	id, ok := h.bindResourceUpdate(c, &input)
	if !ok {
		return
	}
	if input.TCPEntrypoints == "" {
		input.TCPEntrypoints = "tcp"
	}
	if !h.updateResource(c, id, "tcp_enabled = ?, tcp_entrypoints = ?, tcp_sni_rule = ?",
		"Failed to update TCP configuration",
		boolToInt(input.TCPEnabled), input.TCPEntrypoints, input.TCPSNIRule) {
		return
	}

	logResourceUpdate(c, id, "tcp")
	c.JSON(http.StatusOK, gin.H{
		"id":              id,
		"tcp_enabled":     input.TCPEnabled,
		"tcp_entrypoints": input.TCPEntrypoints,
		"tcp_sni_rule":    input.TCPSNIRule,
	})
}

// UpdateMTLSConfig turns mTLS on or off for a resource. Turning it on needs
// global mTLS, and turns TLS hardening off because mTLS already includes it.
func (h *ConfigHandler) UpdateMTLSConfig(c *gin.Context) {
	var input struct {
		MTLSEnabled bool `json:"mtls_enabled"`
	}
	id, ok := h.bindResourceUpdate(c, &input)
	if !ok {
		return
	}

	if !input.MTLSEnabled {
		if !h.updateResource(c, id, "mtls_enabled = 0", "Failed to update mTLS configuration") {
			return
		}
		logResourceUpdate(c, id, "mtls")
		c.JSON(http.StatusOK, gin.H{"id": id, "mtls_enabled": false})
		return
	}

	var globalEnabled int
	err := h.DB.QueryRowContext(c.Request.Context(), "SELECT enabled FROM mtls_config WHERE id = 1").Scan(&globalEnabled)
	if err != nil {
		ResponseWithErrorFor(c, http.StatusInternalServerError, "Failed to check mTLS status", err)
		return
	}
	if globalEnabled != 1 {
		ResponseWithError(c, http.StatusBadRequest, "Cannot enable mTLS on resource: global mTLS is not enabled")
		return
	}
	if !h.updateResource(c, id, "mtls_enabled = 1, tls_hardening_enabled = 0", "Failed to update mTLS configuration") {
		return
	}

	logResourceUpdate(c, id, "mtls")
	c.JSON(http.StatusOK, gin.H{
		"id":                    id,
		"mtls_enabled":          true,
		"tls_hardening_enabled": false,
		"message":               "mTLS enabled. TLS hardening automatically disabled (mTLS includes TLS hardening).",
	})
}

// UpdateMTLSWhitelistConfig updates per-resource mtlswhitelist plugin configuration
func (h *ConfigHandler) UpdateMTLSWhitelistConfig(c *gin.Context) {
	var input struct {
		Rules           []interface{}          `json:"rules"`
		RequestHeaders  map[string]string      `json:"request_headers"`
		RejectMessage   string                 `json:"reject_message"`
		RejectCode      *int                   `json:"reject_code"`
		RefreshInterval string                 `json:"refresh_interval"`
		ExternalData    map[string]interface{} `json:"external_data"`
	}
	id, ok := h.bindResourceUpdate(c, &input)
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
	externalDataJSON := ""
	if input.ExternalData != nil {
		externalDataJSON = mustJSON(input.ExternalData)
	}
	rejectCode := 403
	if input.RejectCode != nil {
		rejectCode = *input.RejectCode
	}

	if !h.updateResource(c, id,
		"mtls_rules = ?, mtls_request_headers = ?, mtls_reject_message = ?, mtls_reject_code = ?, mtls_refresh_interval = ?, mtls_external_data = ?",
		"Failed to update mTLS whitelist configuration",
		rulesJSON, requestHeadersJSON, input.RejectMessage, rejectCode, input.RefreshInterval, externalDataJSON) {
		return
	}

	logResourceUpdate(c, id, "mtls_whitelist")
	c.JSON(http.StatusOK, gin.H{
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
func (h *ConfigHandler) UpdateHeadersConfig(c *gin.Context) {
	var input struct {
		CustomHeaders map[string]string `json:"custom_headers" binding:"required"`
	}
	id, ok := h.bindResourceUpdate(c, &input)
	if !ok {
		return
	}
	if !h.updateResource(c, id, "custom_headers = ?", "Failed to update custom headers",
		mustJSON(input.CustomHeaders)) {
		return
	}

	logResourceUpdate(c, id, "custom_headers")
	c.JSON(http.StatusOK, gin.H{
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

// mustJSON encodes a value that was itself decoded from JSON (maps, slices,
// strings, numbers and booleans), which encoding/json always accepts.
func mustJSON(value interface{}) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic("re-encoding decoded JSON failed: " + err.Error())
	}
	return string(data)
}
