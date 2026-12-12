package handlers

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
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
func (h *SecurityHandler) GetConfig(c *gin.Context) {
	var config models.SecurityConfig
	var tlsHardeningEnabled, secureHeadersEnabled int

	err := h.DB.QueryRowContext(c.Request.Context(), `
		SELECT id, tls_hardening_enabled, secure_headers_enabled,
		       secure_headers_x_content_type_options, secure_headers_x_frame_options,
		       secure_headers_x_xss_protection, secure_headers_hsts,
		       secure_headers_referrer_policy, secure_headers_csp,
		       secure_headers_permissions_policy, created_at, updated_at
		FROM security_config WHERE id = 1
	`).Scan(
		&config.ID, &tlsHardeningEnabled, &secureHeadersEnabled,
		&config.SecureHeaders.XContentTypeOptions, &config.SecureHeaders.XFrameOptions,
		&config.SecureHeaders.XXSSProtection, &config.SecureHeaders.HSTS,
		&config.SecureHeaders.ReferrerPolicy, &config.SecureHeaders.CSP,
		&config.SecureHeaders.PermissionsPolicy, &config.CreatedAt, &config.UpdatedAt,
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
			ResponseWithErrorFor(c, http.StatusInternalServerError, "Failed to get security configuration", err)
			return
		}
	} else {
		config.TLSHardeningEnabled = tlsHardeningEnabled == 1
		config.SecureHeadersEnabled = secureHeadersEnabled == 1
	}

	c.JSON(http.StatusOK, config)
}

// setGlobalFlag turns one of the singleton security switches on or off. The
// column is always one of the two constants below, never input.
func (h *SecurityHandler) setGlobalFlag(c *gin.Context, column string, enabled bool, done, failure string) {
	_, err := h.DB.ExecContext(c.Request.Context(),
		"UPDATE security_config SET "+column+" = ?, updated_at = CURRENT_TIMESTAMP WHERE id = 1", boolToInt(enabled))
	if err != nil {
		ResponseWithErrorFor(c, http.StatusInternalServerError, failure, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": done, "enabled": enabled})
}

// EnableTLSHardening enables TLS hardening globally
func (h *SecurityHandler) EnableTLSHardening(c *gin.Context) {
	h.setGlobalFlag(c, "tls_hardening_enabled", true, "TLS hardening enabled", "Failed to enable TLS hardening")
}

// DisableTLSHardening disables TLS hardening globally
func (h *SecurityHandler) DisableTLSHardening(c *gin.Context) {
	h.setGlobalFlag(c, "tls_hardening_enabled", false, "TLS hardening disabled", "Failed to disable TLS hardening")
}

// EnableSecureHeaders enables secure headers globally
func (h *SecurityHandler) EnableSecureHeaders(c *gin.Context) {
	h.setGlobalFlag(c, "secure_headers_enabled", true, "Secure headers enabled", "Failed to enable secure headers")
}

// DisableSecureHeaders disables secure headers globally
func (h *SecurityHandler) DisableSecureHeaders(c *gin.Context) {
	h.setGlobalFlag(c, "secure_headers_enabled", false, "Secure headers disabled", "Failed to disable secure headers")
}

// UpdateSecureHeadersConfig updates the secure headers configuration
func (h *SecurityHandler) UpdateSecureHeadersConfig(c *gin.Context) {
	var input models.SecureHeadersConfig
	if err := c.ShouldBindJSON(&input); err != nil {
		ResponseWithErrorFor(c, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	_, err := h.DB.ExecContext(c.Request.Context(), `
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
		ResponseWithErrorFor(c, http.StatusInternalServerError, "Failed to update secure headers configuration", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Secure headers configuration updated",
	})
}

// CheckMiddlewareDuplicates checks if a middleware name conflicts with existing Traefik middlewares
func (h *SecurityHandler) CheckMiddlewareDuplicates(c *gin.Context) {
	var req models.DuplicateCheckRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		ResponseWithErrorFor(c, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	result := h.DuplicateDetector.CheckDuplicates(c.Request.Context(), req.Name, req.PluginName)

	c.JSON(http.StatusOK, result)
}

// UpdateResourceTLSHardening updates TLS hardening for a specific resource
func (h *SecurityHandler) UpdateResourceTLSHardening(c *gin.Context) {
	resourceID, ok := validParam(c, "id", "The resource id")
	if !ok {
		return
	}

	var input models.UpdateResourceSecurityRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		ResponseWithErrorFor(c, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Check if mTLS is enabled for this resource - TLS hardening should be disabled when mTLS is active
	var mtlsEnabled int
	err := h.DB.QueryRowContext(c.Request.Context(),
		"SELECT COALESCE(mtls_enabled, 0) FROM resources WHERE id = ?", resourceID).Scan(&mtlsEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		ResponseWithError(c, http.StatusNotFound, "Resource not found")
		return
	} else if err != nil {
		ResponseWithErrorFor(c, http.StatusInternalServerError, "Failed to check resource", err)
		return
	}

	if mtlsEnabled == 1 && input.Enabled {
		ResponseWithError(c, http.StatusBadRequest, "Cannot enable TLS hardening when mTLS is active. mTLS already includes TLS hardening.")
		return
	}

	enabledVal := 0
	if input.Enabled {
		enabledVal = 1
	}

	_, err = h.DB.ExecContext(c.Request.Context(), `
		UPDATE resources SET tls_hardening_enabled = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?
	`, enabledVal, resourceID)
	if err != nil {
		ResponseWithErrorFor(c, http.StatusInternalServerError, "Failed to update TLS hardening", err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":               "TLS hardening updated",
		"resource_id":           resourceID,
		"tls_hardening_enabled": input.Enabled,
	})
}

// UpdateResourceSecureHeaders updates secure headers for a specific resource
func (h *SecurityHandler) UpdateResourceSecureHeaders(c *gin.Context) {
	resourceID, ok := validParam(c, "id", "The resource id")
	if !ok {
		return
	}

	var input models.UpdateResourceSecurityRequest
	if err := c.ShouldBindJSON(&input); err != nil {
		ResponseWithErrorFor(c, http.StatusBadRequest, "The request body is not valid.", err)
		return
	}

	// Check if global secure headers is enabled
	var globalEnabled int
	err := h.DB.QueryRowContext(c.Request.Context(),
		"SELECT COALESCE(secure_headers_enabled, 0) FROM security_config WHERE id = 1").Scan(&globalEnabled)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		ResponseWithErrorFor(c, http.StatusInternalServerError, "Failed to check global configuration", err)
		return
	}

	if globalEnabled == 0 && input.Enabled {
		ResponseWithError(c, http.StatusBadRequest, "Enable secure headers globally first before enabling per-resource")
		return
	}

	enabledVal := 0
	if input.Enabled {
		enabledVal = 1
	}

	result, err := h.DB.ExecContext(c.Request.Context(), `
		UPDATE resources SET secure_headers_enabled = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?
	`, enabledVal, resourceID)
	if err != nil {
		ResponseWithErrorFor(c, http.StatusInternalServerError, "Failed to update secure headers", err)
		return
	}
	// An id that names no resource used to answer 200 having changed nothing.
	if updated, err := result.RowsAffected(); err == nil && updated == 0 {
		ResponseWithError(c, http.StatusNotFound, "Resource not found")
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":                "Secure headers updated",
		"resource_id":            resourceID,
		"secure_headers_enabled": input.Enabled,
	})
}
