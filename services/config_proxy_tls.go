package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
)

// afterMTLSConfigRead runs between the two reads of loadGlobalMTLSConfig. It
// does nothing, and lets a test change the database at that moment.
var afterMTLSConfigRead = func() {}

// loadGlobalMTLSConfig retrieves global mTLS settings (including plugin
// defaults). The trust bundle path and the revoked serials are read in one
// read-only transaction, so the configuration never pairs one generation's
// bundle with another's revocations: a CA deleted between two separate reads
// would otherwise leave the old bundle in place with its revocations gone.
func (cp *ConfigProxy) loadGlobalMTLSConfig() (*mtlsConfigData, error) {
	tx, err := cp.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("failed to check mTLS config: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var enabled int
	var caCertPath string
	var middlewareRules, middlewareRequestHeaders, middlewareRejectMessage sql.NullString
	var middlewareRefreshInterval sql.NullInt64

	err = tx.QueryRow(`
		SELECT enabled, ca_cert_path, middleware_rules, middleware_request_headers,
		       middleware_reject_message, middleware_refresh_interval
		FROM mtls_config WHERE id = 1
	`).Scan(&enabled, &caCertPath, &middlewareRules, &middlewareRequestHeaders,
		&middlewareRejectMessage, &middlewareRefreshInterval)

	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to check mTLS config: %w", err)
	}

	afterMTLSConfigRead()
	if enabled != 1 || caCertPath == "" {
		return nil, nil
	}

	cfg := &mtlsConfigData{
		CACertPath: caCertPath,
		RejectCode: 403,
	}

	if middlewareRules.Valid && middlewareRules.String != "" {
		var rules []interface{}
		if err := json.Unmarshal([]byte(middlewareRules.String), &rules); err == nil {
			cfg.Rules = rules
		}
	}

	if middlewareRequestHeaders.Valid && middlewareRequestHeaders.String != "" {
		var headers map[string]string
		if err := json.Unmarshal([]byte(middlewareRequestHeaders.String), &headers); err == nil && len(headers) > 0 {
			cfg.RequestHeaders = headers
		}
	}

	if middlewareRejectMessage.Valid && middlewareRejectMessage.String != "" {
		cfg.RejectMessage = middlewareRejectMessage.String
	}

	if middlewareRefreshInterval.Valid && middlewareRefreshInterval.Int64 > 0 {
		cfg.RefreshInterval = fmt.Sprintf("%ds", middlewareRefreshInterval.Int64)
	}

	serials, err := ActiveRevokedSerials(tx)
	if err != nil {
		return nil, err
	}
	cfg.RevokedSerials = serials

	return cfg, nil
}

// applyRouterTLS applies this service's mutual TLS or hardened TLS to a
// resource's router, and returns the middleware mutual TLS adds to it. It
// does nothing to a router whose TLS the upstream already chose, and warns
// instead: Pangolin's own mutual TLS is left exactly as Pangolin set it.
//
// postQuantumOnly makes the option it sets accept only post-quantum key
// exchange. It changes this service's options only, never the upstream's.
//
// standalone says the router is this service's copy of a router another
// provider runs. The original keeps serving the same host, and Traefik picks
// a host's TLS options during the handshake, before router priority counts:
// when the two routers name different options, Traefik uses its default
// options for the host and asks for no client certificate at all. So the
// copy is given this service's option only when the original already names
// it, and is left alone with a warning otherwise. With mutual TLS on, that
// copy still gets the resource's mtlswhitelist middleware, so its request
// rules keep applying to whatever the copy serves.
func (cp *ConfigProxy) applyRouterTLS(config *ProxiedTraefikConfig, state *mergeState, resource *resourceData, routerKey string, router map[string]interface{}, mtlsCfg *mtlsConfigData, postQuantumOnly, standalone bool) []string {
	state.notePangolinMTLS(config, resource.ID, router)
	wantMTLS := resource.MTLSEnabled && mtlsCfg != nil
	// Hardened TLS applies when mTLS does not, because the mTLS option is
	// already hardened.
	wantHardening := resource.TLSHardeningEnabled && !resource.MTLSEnabled
	if !wantMTLS && !wantHardening {
		return nil
	}
	// A router without a TLS block of its own falls through to
	// routerTLSBlock, which explains it.
	if tlsConfig, ok := router["tls"].(map[string]interface{}); standalone && ok {
		want := tlsHardenedOption
		if wantMTLS {
			want = mtlsVerifyOption
		}
		if message := standaloneTLSConflict(tlsConfig, want); message != "" {
			state.warn(ProxyWarning{ResourceID: resource.ID, Router: routerKey, Code: warnStandaloneTLS, Message: message})
			if !wantMTLS {
				return nil
			}
			// The copy can still take traffic, so it keeps the resource's
			// mtlswhitelist middleware and its request rules: a route that
			// relied on them must not start admitting what they refused.
			name, entry := resourceMTLSMiddleware(resource, mtlsCfg, &cp.notices)
			if !state.claim(objectKindMiddleware, name, resource.ID) {
				return nil
			}
			state.add(config.HTTP.Middlewares, objectKindMiddleware, name, resource.ID, entry)
			return []string{name}
		}
		// The original names this option, served by this provider: the copy
		// names it the same way, so both routers agree.
		tlsConfig["options"] = want
	}
	if code, message := state.routerTLSBlock(config, router); code != "" {
		state.warn(ProxyWarning{ResourceID: resource.ID, Router: routerKey, Code: code, Message: message})
		return nil
	}
	tlsConfig := router["tls"].(map[string]interface{})

	if wantHardening {
		options := models.TLSHardeningOptions()
		if postQuantumOnly {
			models.RequirePostQuantum(options)
		}
		if state.add(config.TLS.Options, objectKindTLSOption, tlsHardenedOption, resource.ID, options) {
			tlsConfig["options"] = tlsHardenedOption
		}
		return nil
	}

	name, entry := resourceMTLSMiddleware(resource, mtlsCfg, &cp.notices)
	optionFree := state.claim(objectKindTLSOption, mtlsVerifyOption, resource.ID)
	middlewareFree := state.claim(objectKindMiddleware, name, resource.ID)
	if !optionFree || !middlewareFree {
		return nil
	}
	options := mtlsVerifyOptions(mtlsCfg)
	if postQuantumOnly {
		models.RequirePostQuantum(options)
	}
	state.add(config.TLS.Options, objectKindTLSOption, mtlsVerifyOption, resource.ID, options)
	state.add(config.HTTP.Middlewares, objectKindMiddleware, name, resource.ID, entry)
	tlsConfig["options"] = mtlsVerifyOption
	return []string{name}
}

// standaloneTLSConflict says why the copy of a router may not take the TLS
// option want, or returns "" when the original router, whose options the
// copy carries, already names that option of this service's.
func standaloneTLSConflict(tlsConfig map[string]interface{}, want string) string {
	current, _ := tlsConfig["options"].(string)
	base, provider, _ := strings.Cut(current, "@")
	if base == want && (provider == "" || provider == httpProviderName) {
		return ""
	}
	shown := "Traefik's default TLS options"
	if base != "" && base != defaultTLSOption {
		shown = fmt.Sprintf("the TLS option %q", current)
	}
	return fmt.Sprintf("The router Traefik already runs for this host uses %s. Traefik chooses a host's TLS options before router priority counts, so a copy with different options makes Traefik fall back to its defaults and ask for no client certificate. Set tls.options to %q on that router, and this setting applies at the next refresh.", shown, want+"@"+httpProviderName)
}

// mtlsVerifyOptions asks a client for a certificate signed by the configured
// CA and leaves the decision to the resource's mtlswhitelist middleware, with
// hardened protocol versions and ciphers. It sets no curve list, for the
// reason TLSHardeningOptions gives.
func mtlsVerifyOptions(mtlsCfg *mtlsConfigData) map[string]interface{} {
	return map[string]interface{}{
		"clientAuth": map[string]interface{}{
			"caFiles":        []string{mtlsCfg.CACertPath},
			"clientAuthType": "VerifyClientCertIfGiven",
		},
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

// sanitizeMTLSWhitelist ensures requestHeaders and externalData are maps in
// the mtlswhitelist middlewares this service added, and drops the empty
// objects and lists Traefik would read as empty strings, so a middleware
// saved before this was checked, such as one whose External Data was stored
// as {}, no longer disables its routes. The upstream's middlewares are its
// own.
func (cp *ConfigProxy) sanitizeMTLSWhitelist(config *ProxiedTraefikConfig, ours map[string]struct{}) {
	if config == nil || config.HTTP == nil {
		return
	}
	for key := range ours {
		mwMap, ok := config.HTTP.Middlewares[key].(map[string]interface{})
		if !ok {
			continue
		}
		pluginVal, ok := mwMap["plugin"].(map[string]interface{})
		if !ok {
			continue
		}
		mtlsVal, ok := pluginVal["mtlswhitelist"].(map[string]interface{})
		if !ok {
			continue
		}
		if rh, exists := mtlsVal["requestHeaders"]; exists {
			switch v := rh.(type) {
			case map[string]interface{}:
				// ok
				if len(v) == 0 {
					delete(mtlsVal, "requestHeaders")
				}
			case map[string]string:
				if len(v) == 0 {
					delete(mtlsVal, "requestHeaders")
				} else {
					mtlsVal["requestHeaders"] = v
				}
			case string:
				// Traefik plugin expects a map; replace string with empty map
				delete(mtlsVal, "requestHeaders")
				slog.Debug("dropped mtlswhitelist requestHeaders that were not a map", slog.String("middleware", key), slog.String("was", "string"))
			default:
				delete(mtlsVal, "requestHeaders")
				slog.Debug("dropped mtlswhitelist requestHeaders that were not a map", slog.String("middleware", key), slog.String("was", fmt.Sprintf("%T", v)))
			}
		}
		if ed, exists := mtlsVal["externalData"]; exists {
			if _, isMap := ed.(map[string]interface{}); !isMap {
				// The plugin reads External Data into an object; anything
				// else makes Traefik refuse the whole middleware.
				delete(mtlsVal, "externalData")
				slog.Debug("dropped mtlswhitelist externalData that was not a map", slog.String("middleware", key), slog.String("was", fmt.Sprintf("%T", ed)))
			}
		}
		dropEmptyPluginValues(mtlsVal)
	}
}

// postQuantumOnly reads the post-quantum-only switch for the file writer. A
// setting that cannot be read counts as off, which leaves Go's defaults:
// post-quantum key exchange first, classical clients still served.
func postQuantumOnly(db *database.DB, notices *logging.Notices) bool {
	var on int
	err := db.QueryRow(`SELECT COALESCE(post_quantum_only, 0) FROM security_config WHERE id = 1`).Scan(&on)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		notice(notices, "post-quantum-only", "the post-quantum-only setting could not be read, so the mTLS option allows classical key exchange too",
			slog.String("error", err.Error()))
	}
	return on == 1
}
