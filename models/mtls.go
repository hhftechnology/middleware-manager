package models

import (
	"time"
)

// MTLSConfig represents the global mTLS configuration (singleton)
type MTLSConfig struct {
	ID            int        `json:"id"`
	Enabled       bool       `json:"enabled"`
	CACert        string     `json:"ca_cert,omitempty"`
	CAKey         string     `json:"-"` // Never expose private key via API
	CACertPath    string     `json:"ca_cert_path"`
	CASubject     string     `json:"ca_subject"`
	CAExpiry      *time.Time `json:"ca_expiry,omitempty"`
	CertsBasePath string     `json:"certs_base_path"`
	HasCA         bool       `json:"has_ca"`
	// Layout is "intermediate" when a root signs an intermediate that signs
	// the clients, and "single" for a CA made before that, which signs them
	// itself.
	Layout string `json:"layout,omitempty"`
	// IssuerExpiry is when the CA that signs client certificates expires.
	IssuerExpiry *time.Time `json:"issuer_expiry,omitempty"`
	// KeyProtection says how the CA private keys are kept: "encrypted",
	// "unencrypted", "locked" (encrypted, no passphrase set) or
	// "wrong_passphrase".
	KeyProtection string `json:"key_protection,omitempty"`
	// PreviousCASubject and PreviousCAUntil describe the CA a rollover
	// replaced, which Traefik keeps trusting until PreviousCAUntil.
	PreviousCASubject string     `json:"previous_ca_subject,omitempty"`
	PreviousCAUntil   *time.Time `json:"previous_ca_until,omitempty"`
	// PreviousCAFingerprint is the hex SHA-256 of the replaced issuing CA. A
	// request to end the overlap names it, so a stale one changes nothing.
	PreviousCAFingerprint string `json:"previous_ca_fingerprint,omitempty"`
	// RevokedCount is how many unexpired certificates Traefik is told to refuse.
	RevokedCount int `json:"revoked_count"`
	// CAFilesLeft lists the certificates folders that may still hold files
	// of a deleted CA, which a cleanup can try to remove again.
	CAFilesLeft []string  `json:"ca_files_left,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// MTLSClient represents a client certificate
type MTLSClient struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Cert            string `json:"cert,omitempty"`
	P12             []byte `json:"-"` // Binary data, downloaded separately
	P12PasswordHint string `json:"p12_password_hint,omitempty"`
	Subject         string `json:"subject"`
	// Serial is the certificate's serial number in decimal, the form
	// Traefik's plugin is given and its X-Whitelist-Cert-Sn header shows.
	Serial    string     `json:"serial,omitempty"`
	Expiry    *time.Time `json:"expiry,omitempty"`
	Revoked   bool       `json:"revoked"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	// Downloaded says the bundle was handed out; it is offered only once.
	Downloaded bool `json:"downloaded"`
	// CAStatus says which CA signed the certificate: "current", "previous"
	// (trusted until a rollover's overlap ends) or "retired" (no longer
	// trusted by Traefik).
	CAStatus string `json:"ca_status,omitempty"`
}

// CreateCARequest represents the request to create a new Certificate Authority
type CreateCARequest struct {
	CommonName   string `json:"common_name" binding:"required"`
	Organization string `json:"organization"`
	Country      string `json:"country"`
	ValidityDays int    `json:"validity_days"` // Default: 1825 (5 years)
}

// RolloverCARequest asks for a new CA that replaces the current one, which
// stays trusted for OverlapDays so its clients can be moved over.
type RolloverCARequest struct {
	CreateCARequest
	OverlapDays int `json:"overlap_days"` // Default: 30
}

// CreateClientRequest represents the request to create a new client certificate
type CreateClientRequest struct {
	Name         string `json:"name" binding:"required"`
	ValidityDays int    `json:"validity_days"` // Default: 730 (2 years)
	P12Password  string `json:"p12_password" binding:"required"`
	LegacyP12    bool   `json:"legacy_p12"` // Use legacy encryption for iOS/older device compatibility
}

// UpdateMTLSConfigRequest represents the request to update resource mTLS settings
type UpdateMTLSConfigRequest struct {
	MTLSEnabled bool `json:"mtls_enabled"`
}

// MTLSConfigResponse is the API response for mTLS configuration
type MTLSConfigResponse struct {
	MTLSConfig
	ClientCount int `json:"client_count"`
}

// MTLSMiddlewareConfig represents the mtlswhitelist plugin configuration
type MTLSMiddlewareConfig struct {
	// Rules for certificate validation (JSON array of rules)
	Rules string `json:"rules"`
	// RequestHeaders to add to requests with cert info (JSON object)
	RequestHeaders string `json:"request_headers"`
	// RejectMessage to return when certificate validation fails
	RejectMessage string `json:"reject_message"`
	// RefreshInterval in seconds for external data
	RefreshInterval int `json:"refresh_interval"`
}
