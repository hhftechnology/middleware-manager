package services

import (
	"sort"
	"strings"
	"testing"
)

// pangolinMTLSUpstream is a configuration shaped the way Pangolin serves a
// resource with its own mutual TLS turned on: a TLS option named after the
// resource that requires a client certificate, a passTLSClientCert middleware
// placed first on the router, and the router naming that option.
const pangolinMTLSUpstream = `{"http":{"routers":{"router-1":{"rule":"Host(` + "`app.example.com`" + `)","service":"pangolin-svc","entryPoints":["websecure"],` +
	`"middlewares":["resource-1-mtls-headers","badger"],"tls":{"certResolver":"letsencrypt","options":"%OPTION%"}}},` +
	`"middlewares":{"resource-1-mtls-headers":{"passTLSClientCert":{"pem":false,"info":{"subject":{"commonName":true}}}},"badger":{"plugin":{"badger":{}}}},` +
	`"services":{"pangolin-svc":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1:80"}]}}}},` +
	`"tls":{"options":{"resource-1-mtls":{"clientAuth":{"caFiles":["-----BEGIN CERTIFICATE-----placeholder"],"clientAuthType":"RequireAndVerifyClientCert"}}%EXTRA%}}}`

const pangolinClientAuth = `{"caFiles":["-----BEGIN CERTIFICATE-----placeholder"],"clientAuthType":"RequireAndVerifyClientCert"}`

// TestConfigProxyLeavesPangolinMTLSInPlace covers a resource that has
// Pangolin's own mutual TLS turned on. Pangolin's client certificate
// requirement must reach Traefik on every path: untouched when this service
// adds nothing, and kept, with hardening layered over it, when this service's
// own mutual TLS or hardened TLS is turned on for the same resource. Pointing
// the router at one of this service's options instead would let clients in
// without the certificate Pangolin asks for.
func TestConfigProxyLeavesPangolinMTLSInPlace(t *testing.T) {
	const globalMTLS = `UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.crt' WHERE id = 1`
	const hardened = `{"cipherSuites":["TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256","TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256","TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384","TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384","TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256","TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256"],` +
		`"clientAuth":` + pangolinClientAuth + `,"curvePreferences":["X25519","CurveP384","CurveP521"],"maxVersion":"VersionTLS13","minVersion":"VersionTLS12","sniStrict":true}`

	tests := []struct {
		name            string
		option          string
		extra           string
		statements      []string
		wantTLSOption   string
		wantMiddlewares string
		wantOptions     []string
		wantDeclared    map[string]string
	}{
		{
			name:            "nothing enabled here passes Pangolin's mTLS through",
			option:          "resource-1-mtls",
			wantTLSOption:   "resource-1-mtls",
			wantMiddlewares: `["resource-1-mtls-headers","badger"]`,
			wantOptions:     []string{"resource-1-mtls"},
		},
		{
			name:            "hardened TLS keeps Pangolin's client certificate requirement",
			option:          "resource-1-mtls",
			statements:      []string{`UPDATE resources SET tls_hardening_enabled = 1 WHERE id = 'res-1'`},
			wantTLSOption:   "resource-1-mtls-hardened",
			wantMiddlewares: `["resource-1-mtls-headers","badger"]`,
			wantOptions:     []string{"resource-1-mtls", "resource-1-mtls-hardened", "tls-hardened"},
			wantDeclared:    map[string]string{"resource-1-mtls-hardened": hardened},
		},
		{
			name:   "both mTLS layers on one resource keep Pangolin's handshake and add the whitelist",
			option: "resource-1-mtls",
			statements: []string{globalMTLS,
				`UPDATE resources SET mtls_enabled = 1 WHERE id = 'res-1'`},
			wantTLSOption:   "resource-1-mtls-hardened",
			wantMiddlewares: `["res-1-mtlsauth","resource-1-mtls-headers","badger"]`,
			wantOptions:     []string{"mtls-verify", "resource-1-mtls", "resource-1-mtls-hardened"},
			wantDeclared:    map[string]string{"resource-1-mtls-hardened": hardened},
		},
		{
			name:   "both mTLS layers and hardened TLS on one resource",
			option: "resource-1-mtls",
			statements: []string{globalMTLS,
				`UPDATE resources SET mtls_enabled = 1, tls_hardening_enabled = 1 WHERE id = 'res-1'`},
			wantTLSOption:   "resource-1-mtls-hardened",
			wantMiddlewares: `["res-1-mtlsauth","resource-1-mtls-headers","badger"]`,
			wantOptions:     []string{"mtls-verify", "resource-1-mtls", "resource-1-mtls-hardened"},
			wantDeclared:    map[string]string{"resource-1-mtls-hardened": hardened},
		},
		{
			name:            "an option of another provider is left as the router names it",
			option:          "resource-1-mtls@file",
			statements:      []string{`UPDATE resources SET tls_hardening_enabled = 1 WHERE id = 'res-1'`},
			wantTLSOption:   "resource-1-mtls@file",
			wantMiddlewares: `["resource-1-mtls-headers","badger"]`,
			wantOptions:     []string{"resource-1-mtls", "tls-hardened"},
		},
		{
			name:            "an upstream option already holding the hardened name is not replaced",
			option:          "resource-1-mtls",
			extra:           `,"resource-1-mtls-hardened":{"minVersion":"VersionTLS13"}`,
			statements:      []string{`UPDATE resources SET tls_hardening_enabled = 1 WHERE id = 'res-1'`},
			wantTLSOption:   "resource-1-mtls",
			wantMiddlewares: `["resource-1-mtls-headers","badger"]`,
			wantOptions:     []string{"resource-1-mtls", "resource-1-mtls-hardened", "tls-hardened"},
			wantDeclared:    map[string]string{"resource-1-mtls-hardened": `{"minVersion":"VersionTLS13"}`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := strings.NewReplacer("%OPTION%", tt.option, "%EXTRA%", tt.extra).Replace(pangolinMTLSUpstream)
			doc := mergedConfigFrom(t, upstream, tt.statements...)
			router := at(doc, "http", "routers", "router-1")

			if got, _ := at(router, "tls", "options").(string); got != tt.wantTLSOption {
				t.Errorf("router TLS option = %q, want %q", got, tt.wantTLSOption)
			}
			if got, _ := at(router, "tls", "certResolver").(string); got != "letsencrypt" {
				t.Errorf("router certResolver = %q, want letsencrypt", got)
			}
			if got := jsonOf(t, at(router, "middlewares")); got != tt.wantMiddlewares {
				t.Errorf("router middlewares = %s, want %s", got, tt.wantMiddlewares)
			}
			if got := jsonOf(t, at(doc, "tls", "options", "resource-1-mtls")); got != `{"clientAuth":`+pangolinClientAuth+`}` {
				t.Errorf("Pangolin's option changed: %s", got)
			}
			if got := jsonOf(t, at(doc, "http", "middlewares", "resource-1-mtls-headers")); got != `{"passTLSClientCert":{"info":{"subject":{"commonName":true}},"pem":false}}` {
				t.Errorf("Pangolin's headers middleware changed: %s", got)
			}
			for name, want := range tt.wantDeclared {
				if got := jsonOf(t, at(doc, "tls", "options", name)); got != want {
					t.Errorf("TLS option %s =\n%s\nwant\n%s", name, got, want)
				}
			}
			options, _ := at(doc, "tls", "options").(map[string]interface{})
			var gotOptions []string
			for name := range options {
				gotOptions = append(gotOptions, name)
			}
			sort.Strings(gotOptions)
			if jsonOf(t, gotOptions) != jsonOf(t, tt.wantOptions) {
				t.Errorf("declared TLS options = %v, want %v", gotOptions, tt.wantOptions)
			}
		})
	}
}

// TestPointRouterAtTLSOptions covers the cases of the router's own TLS block
// that a merge from Pangolin's configuration does not reach on its own.
func TestPointRouterAtTLSOptions(t *testing.T) {
	pangolinOption := func() map[string]interface{} {
		return map[string]interface{}{
			"clientAuth":    map[string]interface{}{"clientAuthType": "RequireAndVerifyClientCert"},
			"alpnProtocols": []interface{}{"h2"},
		}
	}
	tests := []struct {
		name    string
		routers []map[string]interface{}
		ours    string
		want    []string
	}{
		{
			name:    "a router without a tls block gets one",
			routers: []map[string]interface{}{{}},
			ours:    tlsHardenedOption,
			want:    []string{tlsHardenedOption},
		},
		{
			name:    "a router already on this service's option moves to the one asked for",
			routers: []map[string]interface{}{{"tls": map[string]interface{}{"options": tlsHardenedOption}}},
			ours:    mtlsVerifyOption,
			want:    []string{mtlsVerifyOption},
		},
		{
			name: "two routers naming one Pangolin option share its hardened copy",
			routers: []map[string]interface{}{
				{"tls": map[string]interface{}{"options": "resource-1-mtls"}},
				{"tls": map[string]interface{}{"options": "resource-1-mtls"}},
			},
			ours: tlsHardenedOption,
			want: []string{"resource-1-mtls-hardened", "resource-1-mtls-hardened"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := &ProxiedTraefikConfig{TLS: &TLSConfig{Options: map[string]interface{}{"resource-1-mtls": pangolinOption()}}}
			for i, router := range tt.routers {
				pointRouterAtTLSOptions(config, "router", router, tt.ours)
				if got := at(router, "tls", "options"); got != tt.want[i] {
					t.Errorf("router %d TLS option = %v, want %s", i, got, tt.want[i])
				}
			}
			if got := jsonOf(t, config.TLS.Options["resource-1-mtls"]); got != jsonOf(t, pangolinOption()) {
				t.Errorf("Pangolin's option changed: %s", got)
			}
			if derived, ok := config.TLS.Options["resource-1-mtls-hardened"].(map[string]interface{}); ok {
				for key := range pangolinOption() {
					if _, kept := derived[key]; !kept {
						t.Errorf("hardened copy lost %s: %s", key, jsonOf(t, derived))
					}
				}
			}
		})
	}
}

// TestConfigProxyOmitsAnEmptyHTTPSection covers a Pangolin with no resources
// yet. Traefik refuses a document whose http section is present but empty,
// and keeps retrying the provider, so the section must be left out.
func TestConfigProxyOmitsAnEmptyHTTPSection(t *testing.T) {
	tests := []struct {
		name     string
		upstream string
		wantHTTP bool
	}{
		{name: "no sections at all", upstream: `{}`},
		{name: "an http section with nothing in it", upstream: `{"http":{"routers":{},"middlewares":{},"services":{}}}`},
		{name: "a middleware alone keeps the section", upstream: `{"http":{"middlewares":{"redirect-to-https":{"redirectScheme":{"scheme":"https"}}}}}`, wantHTTP: true},
		{name: "a service alone keeps the section", upstream: `{"http":{"services":{"spare":{"loadBalancer":{"servers":[{"url":"http://10.0.0.9:80"}]}}}}}`, wantHTTP: true},
		{name: "a servers transport alone keeps the section", upstream: `{"http":{"serversTransports":{"insecure":{"insecureSkipVerify":true}}}}`, wantHTTP: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := mergedConfigFrom(t, tt.upstream)
			if _, got := doc["http"]; got != tt.wantHTTP {
				t.Errorf("http section present = %v, want %v: %s", got, tt.wantHTTP, jsonOf(t, doc))
			}
		})
	}
}
