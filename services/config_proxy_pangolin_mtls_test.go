package services

import (
	"reflect"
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

// TestConfigProxyLeavesPangolinMTLSInPlace covers a resource whose router has
// TLS options Pangolin chose, as it does when Pangolin's own mutual TLS is on.
// Whatever this service is asked to do for that resource, the router, the
// option and Pangolin's passTLSClientCert middleware reach Traefik exactly as
// Pangolin sent them, nothing of this service's TLS is declared for it, and
// the status endpoint says why the setting has no effect. The resource is
// named as one Pangolin's mutual TLS covers whether or not anything is turned
// on for it, so the screen can say so before a setting is tried.
func TestConfigProxyLeavesPangolinMTLSInPlace(t *testing.T) {
	pangolinMTLS := func(option string) ProxyWarning {
		return ProxyWarning{ResourceID: "res-1", Router: "router-1", Code: warnPangolinMTLS,
			Message: `Pangolin's mutual TLS is on for this resource (TLS option "` + option + `"), so its TLS settings are left as Pangolin set them and this service's mutual TLS and hardened TLS are not applied.`}
	}
	upstreamTLS := func(option string) ProxyWarning {
		return ProxyWarning{ResourceID: "res-1", Router: "router-1", Code: warnUpstreamTLS,
			Message: `The router already uses the TLS option "` + option + `" from Pangolin, so this service's mutual TLS and hardened TLS are not applied.`}
	}

	tests := []struct {
		name         string
		option       string
		extra        string
		statements   []string
		wantWarnings []ProxyWarning
		wantCovered  []string
	}{
		{
			name:        "nothing enabled here",
			option:      "resource-1-mtls",
			wantCovered: []string{"res-1"},
		},
		{
			name:         "hardened TLS on the resource",
			option:       "resource-1-mtls",
			statements:   []string{hardenResource},
			wantWarnings: []ProxyWarning{pangolinMTLS("resource-1-mtls")},
			wantCovered:  []string{"res-1"},
		},
		{
			name:         "this service's mTLS on the resource",
			option:       "resource-1-mtls",
			statements:   []string{globalMTLSOn, mtlsResource},
			wantWarnings: []ProxyWarning{pangolinMTLS("resource-1-mtls")},
			wantCovered:  []string{"res-1"},
		},
		{
			name:         "this service's mTLS and hardened TLS on the resource",
			option:       "resource-1-mtls",
			statements:   []string{globalMTLSOn, mtlsResource, hardenResource},
			wantWarnings: []ProxyWarning{pangolinMTLS("resource-1-mtls")},
			wantCovered:  []string{"res-1"},
		},
		{
			name:         "an option of another provider",
			option:       "resource-1-mtls@file",
			statements:   []string{hardenResource},
			wantWarnings: []ProxyWarning{upstreamTLS("resource-1-mtls@file")},
		},
		{
			name:         "a Pangolin option without client certificates",
			option:       "modern",
			extra:        `,"modern":{"minVersion":"VersionTLS13"}`,
			statements:   []string{globalMTLSOn, mtlsResource},
			wantWarnings: []ProxyWarning{upstreamTLS("modern")},
		},
		{
			// Traefik reads NoClientCert as asking for no certificate, even
			// with CA files beside it, so the resource is not under
			// Pangolin's mutual TLS and is not listed as covered.
			name:         "a Pangolin option that names NoClientCert",
			option:       "no-client-cert",
			extra:        `,"no-client-cert":{"clientAuth":{"caFiles":["-----BEGIN CERTIFICATE-----placeholder"],"clientAuthType":"NoClientCert"}}`,
			statements:   []string{globalMTLSOn, mtlsResource},
			wantWarnings: []ProxyWarning{upstreamTLS("no-client-cert")},
		},
		{
			// A router that names no option is served with the upstream's
			// "default", so Pangolin's client certificates still apply.
			name:         "Pangolin's default option asks for client certificates",
			extra:        `,"default":{"clientAuth":{"caFiles":["-----BEGIN CERTIFICATE-----placeholder"],"clientAuthType":"RequireAndVerifyClientCert"}}`,
			statements:   []string{globalMTLSOn, mtlsResource, hardenResource},
			wantWarnings: []ProxyWarning{pangolinMTLS("default")},
			wantCovered:  []string{"res-1"},
		},
		{
			name:         "Pangolin's default option without client certificates",
			extra:        `,"default":{"minVersion":"VersionTLS12"}`,
			statements:   []string{hardenResource},
			wantWarnings: []ProxyWarning{upstreamTLS("default")},
		},
		{
			// An option Pangolin sends under this service's own name is still
			// Pangolin's.
			name:         "Pangolin's option named like this service's",
			option:       "mm-mtls-verify",
			extra:        `,"mm-mtls-verify":{"clientAuth":{"caFiles":["-----BEGIN CERTIFICATE-----placeholder"],"clientAuthType":"RequireAndVerifyClientCert"}}`,
			statements:   []string{globalMTLSOn, mtlsResource},
			wantWarnings: []ProxyWarning{pangolinMTLS("mm-mtls-verify")},
			wantCovered:  []string{"res-1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := pangolinMTLSUpstream
			if tt.option == "" {
				upstream = strings.Replace(upstream, `,"options":"%OPTION%"`, "", 1)
			}
			upstream = strings.NewReplacer("%OPTION%", tt.option, "%EXTRA%", tt.extra).Replace(upstream)
			doc, cp := mergedWithResource(t, upstream, tt.statements...)
			if want := decodeJSON(t, upstream); !reflect.DeepEqual(doc, want) {
				t.Errorf("served\n%s\nwant Pangolin's own\n%s", jsonOf(t, doc), jsonOf(t, want))
			}
			if warnings := cp.Warnings(); !reflect.DeepEqual(warnings, tt.wantWarnings) {
				t.Errorf("warnings =\n%+v\nwant\n%+v", warnings, tt.wantWarnings)
			}
			if covered := cp.PangolinMTLSResources(); !reflect.DeepEqual(covered, tt.wantCovered) {
				t.Errorf("resources under Pangolin's mutual TLS = %v, want %v", covered, tt.wantCovered)
			}
		})
	}
}

// The settings the tests below turn on for res-1.
const (
	globalMTLSOn   = `UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.crt' WHERE id = 1`
	mtlsResource   = `UPDATE resources SET mtls_enabled = 1 WHERE id = 'res-1'`
	hardenResource = `UPDATE resources SET tls_hardening_enabled = 1 WHERE id = 'res-1'`
)

// TestConfigProxyNeverReplacesAnUpstreamObject covers names this service would
// declare that the upstream already uses. The upstream's object is served as
// it was sent, no router is pointed at it in place of this service's, and the
// status endpoint names the clash.
func TestConfigProxyNeverReplacesAnUpstreamObject(t *testing.T) {
	const router = `"router-1":{"rule":"Host(` + "`app.example.com`" + `)","service":"pangolin-svc","entryPoints":["websecure"],"middlewares":["badger"],"tls":{"certResolver":"letsencrypt"}}`
	upstreamWith := func(middlewares, services, options string) string {
		return `{"http":{"routers":{` + router + `},"middlewares":{"badger":{"plugin":{"badger":{}}}` + middlewares + `},` +
			`"services":{"pangolin-svc":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1:80"}]}}` + services + `}}` +
			`,"tls":{"options":{"keep":{"minVersion":"VersionTLS12"}` + options + `}}}`
	}
	inUse := func(resourceID, kind, name string) ProxyWarning {
		return ProxyWarning{ResourceID: resourceID, Code: warnNameInUse,
			Message: `Pangolin already has a ` + kind + ` named "` + name + `", so Pangolin's is kept and this one is not added.`}
	}

	tests := []struct {
		name         string
		upstream     string
		statements   []string
		wantWarnings []ProxyWarning
	}{
		{
			name:         "the hardened TLS option",
			upstream:     upstreamWith("", "", `,"mm-tls-hardened":{"minVersion":"VersionTLS13"}`),
			statements:   []string{hardenResource},
			wantWarnings: []ProxyWarning{inUse("res-1", objectKindTLSOption, tlsHardenedOption)},
		},
		{
			name:         "the mTLS option",
			upstream:     upstreamWith("", "", `,"mm-mtls-verify":{"minVersion":"VersionTLS13"}`),
			statements:   []string{globalMTLSOn, mtlsResource},
			wantWarnings: []ProxyWarning{inUse("res-1", objectKindTLSOption, mtlsVerifyOption)},
		},
		{
			name:         "the mTLS middleware",
			upstream:     upstreamWith(`,"res-1-mtlsauth":{"plugin":{"other":{}}}`, "", ""),
			statements:   []string{globalMTLSOn, mtlsResource},
			wantWarnings: []ProxyWarning{inUse("res-1", objectKindMiddleware, "res-1-mtlsauth")},
		},
		{
			name:     "the secure headers middleware",
			upstream: upstreamWith(`,"res-1-secureheaders":{"headers":{"frameDeny":true}}`, "", ""),
			statements: []string{
				"UPDATE security_config SET secure_headers_enabled = 1, secure_headers_csp = 'default-src' WHERE id = 1",
				`UPDATE resources SET secure_headers_enabled = 1 WHERE id = 'res-1'`,
			},
			wantWarnings: []ProxyWarning{inUse("res-1", objectKindMiddleware, "res-1-secureheaders")},
		},
		{
			name:         "the custom headers middleware",
			upstream:     upstreamWith(`,"res-1-customheaders":{"headers":{"frameDeny":true}}`, "", ""),
			statements:   []string{`UPDATE resources SET custom_headers = '{"X-Test":"1"}' WHERE id = 'res-1'`},
			wantWarnings: []ProxyWarning{inUse("res-1", objectKindMiddleware, "res-1-customheaders")},
		},
		{
			name:     "an assigned middleware",
			upstream: upstreamWith(`,"redirect-to-https":{"redirectScheme":{"scheme":"https"}}`, "", ""),
			statements: []string{
				`INSERT INTO middlewares (id, name, type, config) VALUES ('redirect-to-https', 'Redirect', 'headers', '{"customRequestHeaders":{"X-Test":"1"}}')`,
				`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'redirect-to-https', 100)`,
			},
			wantWarnings: []ProxyWarning{inUse("", objectKindMiddleware, "redirect-to-https")},
		},
		{
			name:     "an assigned service",
			upstream: upstreamWith("", `,"other-svc":{"loadBalancer":{"servers":[{"url":"http://10.0.0.2:80"}]}}`, ""),
			statements: []string{
				`INSERT INTO services (id, name, type, config, status) VALUES ('other-svc', 'Other', 'loadBalancer', '{"servers":[{"url":"http://10.9.9.9:80"}]}', 'active')`,
				`INSERT INTO resource_services (resource_id, service_id) VALUES ('res-1', 'other-svc')`,
			},
			wantWarnings: []ProxyWarning{inUse("", objectKindService, "other-svc")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, warnings := mergedWithWarnings(t, tt.upstream, tt.statements...)
			if want := decodeJSON(t, tt.upstream); !reflect.DeepEqual(doc, want) {
				t.Errorf("served\n%s\nwant the upstream's own\n%s", jsonOf(t, doc), jsonOf(t, want))
			}
			if !reflect.DeepEqual(warnings, tt.wantWarnings) {
				t.Errorf("warnings =\n%+v\nwant\n%+v", warnings, tt.wantWarnings)
			}
		})
	}
}

// TestConfigProxyAppliesTLSOnlyWhereTheUpstreamChoseNone covers the routers
// this service may set TLS options on: a TLS router the upstream gave no
// option. A router without TLS is not turned into one, because that would
// stop it answering plain HTTP.
func TestConfigProxyAppliesTLSOnlyWhereTheUpstreamChoseNone(t *testing.T) {
	upstreamWithTLS := func(tls string) string {
		return `{"http":{"routers":{"router-1":{"rule":"Host(` + "`app.example.com`" + `)","service":"pangolin-svc"` + tls + `}},` +
			`"services":{"pangolin-svc":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1:80"}]}}}}}`
	}
	tests := []struct {
		name            string
		tls             string
		statements      []string
		wantOption      interface{}
		wantMiddlewares interface{}
		wantDeclared    []string
		wantWarnings    []ProxyWarning
	}{
		{
			name:         "hardened TLS on a TLS router",
			tls:          `,"tls":{"certResolver":"letsencrypt"}`,
			statements:   []string{hardenResource},
			wantOption:   tlsHardenedOption,
			wantDeclared: []string{tlsHardenedOption},
		},
		{
			name:            "mTLS on a TLS router",
			tls:             `,"tls":{}`,
			statements:      []string{globalMTLSOn, mtlsResource},
			wantOption:      mtlsVerifyOption,
			wantMiddlewares: []interface{}{"res-1-mtlsauth"},
			wantDeclared:    []string{mtlsVerifyOption},
		},
		{
			name:       "a router without TLS",
			statements: []string{hardenResource},
			wantWarnings: []ProxyWarning{{ResourceID: "res-1", Router: "router-1", Code: warnRouterWithoutTLS,
				Message: "The router does not use TLS, so mutual TLS and hardened TLS cannot apply to it."}},
		},
		{
			name:       "a TLS block that is not an object",
			tls:        `,"tls":true`,
			statements: []string{globalMTLSOn, mtlsResource},
			wantWarnings: []ProxyWarning{{ResourceID: "res-1", Router: "router-1", Code: warnUpstreamTLS,
				Message: "Pangolin set this router's TLS in a form this service does not change, so mutual TLS and hardened TLS are not applied."}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, warnings := mergedWithWarnings(t, upstreamWithTLS(tt.tls), tt.statements...)
			router := at(doc, "http", "routers", "router-1")
			if got := at(router, "tls", "options"); got != tt.wantOption {
				t.Errorf("router TLS option = %v, want %v", got, tt.wantOption)
			}
			if got := at(router, "middlewares"); !reflect.DeepEqual(got, tt.wantMiddlewares) {
				t.Errorf("router middlewares = %v, want %v", got, tt.wantMiddlewares)
			}
			if tt.tls == "" && at(router, "tls") != nil {
				t.Errorf("a TLS block was added: %s", jsonOf(t, router))
			}
			options, _ := at(doc, "tls", "options").(map[string]interface{})
			var declared []string
			for name := range options {
				declared = append(declared, name)
			}
			sort.Strings(declared)
			if !reflect.DeepEqual(declared, tt.wantDeclared) {
				t.Errorf("declared TLS options = %v, want %v", declared, tt.wantDeclared)
			}
			if !reflect.DeepEqual(warnings, tt.wantWarnings) {
				t.Errorf("warnings =\n%+v\nwant\n%+v", warnings, tt.wantWarnings)
			}
		})
	}
}

// TestConfigProxyAppliesOnlyAChosenPriority covers the router priority. A
// priority the operator chose is applied, the default of 100 included; one the
// watcher copied from the upstream is not, because the upstream's is newer.
func TestConfigProxyAppliesOnlyAChosenPriority(t *testing.T) {
	const upstream = `{"http":{"routers":{"router-1":{"rule":"Host(` + "`app.example.com`" + `)","service":"pangolin-svc","priority":50}},` +
		`"services":{"pangolin-svc":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1:80"}]}}}}}`
	tests := []struct {
		name      string
		statement string
		want      float64
	}{
		{name: "a chosen priority of 100", statement: `UPDATE resources SET router_priority = 100, router_priority_manual = 1 WHERE id = 'res-1'`, want: 100},
		{name: "a chosen priority of 300", statement: `UPDATE resources SET router_priority = 300, router_priority_manual = 1 WHERE id = 'res-1'`, want: 300},
		{name: "a copied priority", statement: `UPDATE resources SET router_priority = 300, router_priority_manual = 0 WHERE id = 'res-1'`, want: 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := mergedConfigFrom(t, upstream, tt.statement)
			if got := at(doc, "http", "routers", "router-1", "priority"); got != tt.want {
				t.Errorf("priority = %v, want %v", got, tt.want)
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
