package handlers

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/hhftechnology/middleware-manager/internal/httpjson"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/services"
)

// SecurityHandler handles security-related requests
type SecurityHandler struct {
	DB                *sql.DB
	DuplicateDetector *services.DuplicateDetector
}

// NewSecurityHandler creates a new security handler
func NewSecurityHandler(db *sql.DB, configManager *services.ConfigManager) *SecurityHandler {
	return &SecurityHandler{
		DB:                db,
		DuplicateDetector: services.NewDuplicateDetector(configManager),
	}
}

// GetConfig returns the current security configuration
func (h *SecurityHandler) GetConfig(w http.ResponseWriter, r *http.Request) {
	var config models.SecurityConfig
	var tlsHardeningEnabled, secureHeadersEnabled, postQuantumOnly int

	err := h.DB.QueryRowContext(r.Context(), `
		SELECT id, tls_hardening_enabled, secure_headers_enabled,
		       secure_headers_x_content_type_options, secure_headers_x_frame_options,
		       secure_headers_x_xss_protection, secure_headers_hsts,
		       secure_headers_referrer_policy, secure_headers_csp,
		       secure_headers_permissions_policy, COALESCE(post_quantum_only, 0), created_at, updated_at
		FROM security_config WHERE id = 1
	`).Scan(
		&config.ID, &tlsHardeningEnabled, &secureHeadersEnabled,
		&config.SecureHeaders.XContentTypeOptions, &config.SecureHeaders.XFrameOptions,
		&config.SecureHeaders.XXSSProtection, &config.SecureHeaders.HSTS,
		&config.SecureHeaders.ReferrerPolicy, &config.SecureHeaders.CSP,
		&config.SecureHeaders.PermissionsPolicy, &postQuantumOnly, &config.CreatedAt, &config.UpdatedAt,
	)

	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Return defaults
			config = models.SecurityConfig{
				ID:                   1,
				TLSHardeningEnabled:  false,
				SecureHeadersEnabled: false,
				SecureHeaders:        models.DefaultSecureHeaders(),
			}
		} else {
			ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to get security configuration", err)
			return
		}
	} else {
		config.TLSHardeningEnabled = tlsHardeningEnabled == 1
		config.SecureHeadersEnabled = secureHeadersEnabled == 1
		config.PostQuantumOnly = postQuantumOnly == 1
	}

	httpjson.Write(w, http.StatusOK, config)
}

// setGlobalFlag turns one of the singleton security switches on or off. The
// column is always one of the constants below, never input.
func (h *SecurityHandler) setGlobalFlag(w http.ResponseWriter, r *http.Request, column string, enabled bool, done, failure string) {
	_, err := h.DB.ExecContext(r.Context(),
		"UPDATE security_config SET "+column+" = ?, updated_at = CURRENT_TIMESTAMP WHERE id = 1", boolToInt(enabled))
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, failure, err)
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"message": done, "enabled": enabled})
}

// EnableTLSHardening enables TLS hardening globally
func (h *SecurityHandler) EnableTLSHardening(w http.ResponseWriter, r *http.Request) {
	h.setGlobalFlag(w, r, "tls_hardening_enabled", true, "TLS hardening enabled", "Failed to enable TLS hardening")
}

// DisableTLSHardening disables TLS hardening globally
func (h *SecurityHandler) DisableTLSHardening(w http.ResponseWriter, r *http.Request) {
	h.setGlobalFlag(w, r, "tls_hardening_enabled", false, "TLS hardening disabled", "Failed to disable TLS hardening")
}

// EnablePostQuantumOnly makes the TLS options this service creates accept
// only post-quantum key exchange. Clients that cannot do it, older browsers
// and most scripts and monitors today, are refused on routers using them.
// Pangolin's own options are not affected.
func (h *SecurityHandler) EnablePostQuantumOnly(w http.ResponseWriter, r *http.Request) {
	h.setGlobalFlag(w, r, "post_quantum_only", true, "Post-quantum only enabled", "Failed to enable post-quantum only")
}

// DisablePostQuantumOnly lets the TLS options this service creates offer
// post-quantum key exchange first and still serve classical clients.
func (h *SecurityHandler) DisablePostQuantumOnly(w http.ResponseWriter, r *http.Request) {
	h.setGlobalFlag(w, r, "post_quantum_only", false, "Post-quantum only disabled", "Failed to disable post-quantum only")
}

// EnableSecureHeaders enables secure headers globally
func (h *SecurityHandler) EnableSecureHeaders(w http.ResponseWriter, r *http.Request) {
	h.setGlobalFlag(w, r, "secure_headers_enabled", true, "Secure headers enabled", "Failed to enable secure headers")
}

// DisableSecureHeaders disables secure headers globally
func (h *SecurityHandler) DisableSecureHeaders(w http.ResponseWriter, r *http.Request) {
	h.setGlobalFlag(w, r, "secure_headers_enabled", false, "Secure headers disabled", "Failed to disable secure headers")
}

// UpdateSecureHeadersConfig updates the secure headers configuration
func (h *SecurityHandler) UpdateSecureHeadersConfig(w http.ResponseWriter, r *http.Request) {
	var input models.SecureHeadersConfig
	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	_, err := h.DB.ExecContext(r.Context(), `
		UPDATE security_config SET
		       secure_headers_x_content_type_options = ?,
		       secure_headers_x_frame_options = ?,
		       secure_headers_x_xss_protection = ?,
		       secure_headers_hsts = ?,
		       secure_headers_referrer_policy = ?,
		       secure_headers_csp = ?,
		       secure_headers_permissions_policy = ?,
		       updated_at = CURRENT_TIMESTAMP
		WHERE id = 1
	`, input.XContentTypeOptions, input.XFrameOptions, input.XXSSProtection,
		input.HSTS, input.ReferrerPolicy, input.CSP, input.PermissionsPolicy)

	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to update secure headers configuration", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message": "Secure headers configuration updated",
	})
}

// CheckMiddlewareDuplicates checks if a middleware name conflicts with existing Traefik middlewares
func (h *SecurityHandler) CheckMiddlewareDuplicates(w http.ResponseWriter, r *http.Request) {
	var req models.DuplicateCheckRequest
	if err := httpjson.Decode(r, &req); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	result := h.DuplicateDetector.CheckDuplicates(r.Context(), req.Name, req.PluginName)

	httpjson.Write(w, http.StatusOK, result)
}

// UpdateResourceTLSHardening updates TLS hardening for a specific resource
func (h *SecurityHandler) UpdateResourceTLSHardening(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	var input models.UpdateResourceSecurityRequest
	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Check if mTLS is enabled for this resource - TLS hardening should be disabled when mTLS is active
	var mtlsEnabled int
	err := h.DB.QueryRowContext(r.Context(),
		"SELECT COALESCE(mtls_enabled, 0) FROM resources WHERE id = ?", resourceID).Scan(&mtlsEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(w, r, http.StatusNotFound, "Resource not found")
		return
	} else if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to check resource", err)
		return
	}

	if mtlsEnabled == 1 && input.Enabled {
		ResponseWithError(w, r, http.StatusBadRequest, "Cannot enable TLS hardening when mTLS is active. mTLS already includes TLS hardening.")
		return
	}

	enabledVal := 0
	if input.Enabled {
		enabledVal = 1
	}

	_, err = h.DB.ExecContext(r.Context(), `
		UPDATE resources SET tls_hardening_enabled = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?
	`, enabledVal, resourceID)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to update TLS hardening", err)
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message":               "TLS hardening updated",
		"resource_id":           resourceID,
		"tls_hardening_enabled": input.Enabled,
	})
}

// UpdateResourceSecureHeaders updates secure headers for a specific resource
func (h *SecurityHandler) UpdateResourceSecureHeaders(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := validParam(w, r, "id", "The resource id")
	if !ok {
		return
	}

	var input models.UpdateResourceSecurityRequest
	if err := httpjson.Decode(r, &input); err != nil {
		ResponseWithErrorFor(w, r, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Check if global secure headers is enabled
	var globalEnabled int
	err := h.DB.QueryRowContext(r.Context(),
		"SELECT COALESCE(secure_headers_enabled, 0) FROM security_config WHERE id = 1").Scan(&globalEnabled)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to check global configuration", err)
		return
	}

	if globalEnabled == 0 && input.Enabled {
		ResponseWithError(w, r, http.StatusBadRequest, "Enable secure headers globally first before enabling per-resource")
		return
	}

	enabledVal := 0
	if input.Enabled {
		enabledVal = 1
	}

	result, err := h.DB.ExecContext(r.Context(), `
		UPDATE resources SET secure_headers_enabled = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?
	`, enabledVal, resourceID)
	if err != nil {
		ResponseWithErrorFor(w, r, http.StatusInternalServerError, "Failed to update secure headers", err)
		return
	}
	// An id that names no resource used to answer 200 having changed nothing.
	if updated, err := result.RowsAffected(); err == nil && updated == 0 {
		ResponseWithError(w, r, http.StatusNotFound, "Resource not found")
		return
	}

	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"message":                "Secure headers updated",
		"resource_id":            resourceID,
		"secure_headers_enabled": input.Enabled,
	})
}
