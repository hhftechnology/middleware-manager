package models

import (
	"time"
)

// SecurityConfig represents the global security configuration (singleton)
type SecurityConfig struct {
	ID                   int  `json:"id"`
	TLSHardeningEnabled  bool `json:"tls_hardening_enabled"`
	SecureHeadersEnabled bool `json:"secure_headers_enabled"`
	// PostQuantumOnly makes the TLS options this service creates refuse any
	// client that cannot do post-quantum key exchange. Pangolin's options
	// are never changed by it.
	PostQuantumOnly bool                `json:"post_quantum_only"`
	SecureHeaders   SecureHeadersConfig `json:"secure_headers"`
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
}

// SecureHeadersConfig represents configurable security headers
type SecureHeadersConfig struct {
	XContentTypeOptions string `json:"x_content_type_options"`
	XFrameOptions       string `json:"x_frame_options"`
	XXSSProtection      string `json:"x_xss_protection"`
	HSTS                string `json:"hsts"`
	ReferrerPolicy      string `json:"referrer_policy"`
	CSP                 string `json:"csp"`
	PermissionsPolicy   string `json:"permissions_policy"`
}

// DefaultSecureHeaders returns the default security headers configuration
func DefaultSecureHeaders() SecureHeadersConfig {
	return SecureHeadersConfig{
		XContentTypeOptions: "nosniff",
		XFrameOptions:       "SAMEORIGIN",
		XXSSProtection:      "1; mode=block",
		HSTS:                "max-age=31536000; includeSubDomains",
		ReferrerPolicy:      "strict-origin-when-cross-origin",
		CSP:                 "",
		PermissionsPolicy:   "",
	}
}

// DuplicateCheckResult represents the result of middleware duplicate detection
type DuplicateCheckResult struct {
	HasDuplicates  bool        `json:"has_duplicates"`
	Duplicates     []Duplicate `json:"duplicates"`
	APIAvailable   bool        `json:"api_available"`
	WarningMessage string      `json:"warning_message,omitempty"`
}

// Duplicate represents a detected duplicate middleware
type Duplicate struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Type     string `json:"type"`
}

// DuplicateCheckRequest represents the request to check for duplicates
type DuplicateCheckRequest struct {
	Name       string `json:"name" binding:"required"`
	PluginName string `json:"plugin_name,omitempty"`
}

// UpdateSecurityConfigRequest represents request to update security config
type UpdateSecurityConfigRequest struct {
	TLSHardeningEnabled  *bool                `json:"tls_hardening_enabled,omitempty"`
	SecureHeadersEnabled *bool                `json:"secure_headers_enabled,omitempty"`
	SecureHeaders        *SecureHeadersConfig `json:"secure_headers,omitempty"`
}

// UpdateResourceSecurityRequest represents request to update per-resource security settings
type UpdateResourceSecurityRequest struct {
	Enabled bool `json:"enabled"`
}

// TLSHardeningOptions returns the TLS options for hardened security. It sets
// no curvePreferences: any list replaces Go's defaults, which offer
// post-quantum key exchange (X25519MLKEM768) first, and a list of classical
// curves turns it off.
func TLSHardeningOptions() map[string]interface{} {
	return map[string]interface{}{
		"minVersion": "VersionTLS12",
		"maxVersion": "VersionTLS13",
		"sniStrict":  true,
		"cipherSuites": []string{
			"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256",
			"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256",
			"TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384",
			"TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384",
			"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256",
			"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256",
		},
	}
}

// PostQuantumKeyExchange is the one key exchange a post-quantum-only TLS
// option allows: X25519 combined with ML-KEM-768. Go offers it first by
// default, and Traefik 3.6 and 3.8 both accept it by this name. The other
// hybrid names are refused by Traefik 3.6, which then drops every router
// that names the option.
const PostQuantumKeyExchange = "X25519MLKEM768"

// RequirePostQuantum turns a TLS option this service creates into one that
// accepts only post-quantum key exchange. That needs TLS 1.3, and TLS 1.3
// does not read cipherSuites, so the list is removed rather than left to
// suggest it still applies. A client that cannot do X25519MLKEM768 is
// refused at the handshake.
func RequirePostQuantum(opts map[string]interface{}) {
	opts["minVersion"] = "VersionTLS13"
	opts["curvePreferences"] = []string{PostQuantumKeyExchange}
	delete(opts, "cipherSuites")
}
