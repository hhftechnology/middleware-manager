package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
)

// The resources the watcher records for the golden fixture: one row per
// Pangolin resource, carrying Pangolin's own router id and priority, with
// nothing turned on in this service.
const (
	goldenResourceOne = `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, router_priority)
		VALUES ('res-1', '1-app1-router', 'app1.example.test', '1-app1-service', 'test', '1', 'active', 'websecure', 100)`
	goldenResourceTwo = `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, router_priority)
		VALUES ('res-2', '2-app2-router', 'app2.example.test', '2-app2-service', 'test', '1', 'active', 'websecure', 100)`
)

// mergeUpstream serves upstream as Pangolin, runs the statements against a
// fresh database and returns the merged document, decoded, with the warnings
// the merge raised.
func mergeUpstream(t *testing.T, upstream string, statements ...string) (map[string]interface{}, []ProxyWarning) {
	t.Helper()
	decoded, cp := mergedProxy(t, upstream, statements...)
	return decoded, cp.Warnings()
}

// mergedProxy is mergeUpstream that also returns the proxy, so a test can
// read what else the merge recorded.
func mergedProxy(t *testing.T, upstream string, statements ...string) (map[string]interface{}, *ConfigProxy) {
	t.Helper()
	db := newTestDB(t)
	cm := newTestConfigManager(t)
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(upstream))
	}))
	defer server.Close()

	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()
	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return decoded, cp
}

// decodeJSON reads a document as plain values, so two documents compare equal
// when they say the same thing in any key order.
func decodeJSON(t *testing.T, raw string) map[string]interface{} {
	t.Helper()
	var doc map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return doc
}

// TestConfigProxyServesPangolinUnchangedWithoutOverrides is the rule this
// service lives by in Pangolin mode: with no override set by the operator,
// Traefik receives exactly what Pangolin sent. The fixture is the response
// body of Pangolin 1.28.3 (image fosrl/pangolin, revision 3c07287f), read
// with curl from its /api/v1/traefik-config on 13 Dec 2026, with Pangolin's
// mutual TLS turned on for resource 1 and a request header on resource 2. The
// bytes are as served; only the AI gateway's shared secret, which appears
// twice, is replaced by zeros of the same length. The certificates belong to
// throwaway test authorities. The byte-for-byte check of the HTTP response is
// TestTraefikConfigServesPangolinsBytes in api/handlers.
//
// Settings that exist but are not an override of a resource are part of the
// table: a global switch with no resource opted in, a per-resource switch
// whose global switch is off, and a priority the watcher stored that no
// longer matches Pangolin's.
func TestConfigProxyServesPangolinUnchangedWithoutOverrides(t *testing.T) {
	fixture, err := os.ReadFile("testdata/pangolin-traefik-config.json")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		statements []string
	}{
		{name: "resources as the watcher records them"},
		{
			name:       "a stored priority behind Pangolin's is not an override",
			statements: []string{`UPDATE resources SET router_priority = 250 WHERE id = 'res-2'`},
		},
		{
			name: "global mTLS with a CA and no resource opted in",
			statements: []string{
				`UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.crt' WHERE id = 1`},
		},
		{
			name: "global mTLS with revoked certificates and no resource opted in",
			statements: []string{
				`UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.crt' WHERE id = 1`,
				`INSERT INTO mtls_revoked (serial, name, expiry) VALUES ('12345', 'phone', '2999-01-01 00:00:00')`},
		},
		{
			name: "global TLS hardening and secure headers with no resource opted in",
			statements: []string{
				`UPDATE security_config SET tls_hardening_enabled = 1, secure_headers_enabled = 1 WHERE id = 1`},
		},
		{
			name: "post-quantum only with no resource opted in",
			statements: []string{
				`UPDATE security_config SET post_quantum_only = 1 WHERE id = 1`},
		},
		{
			name:       "per-resource secure headers while the global switch is off",
			statements: []string{`UPDATE resources SET secure_headers_enabled = 1`},
		},
		{
			name:       "per-resource mTLS while global mTLS is off",
			statements: []string{`UPDATE resources SET mtls_enabled = 1`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statements := append([]string{goldenResourceOne, goldenResourceTwo}, tt.statements...)
			got, warnings := mergeUpstream(t, string(fixture), statements...)
			want := decodeJSON(t, string(fixture))
			if !reflect.DeepEqual(got, want) {
				t.Errorf("served configuration differs from Pangolin's\n got: %s\nwant: %s", jsonOf(t, got), jsonOf(t, want))
			}
			if len(warnings) != 0 {
				t.Errorf("warnings = %+v, want none", warnings)
			}
		})
	}
}

// TestConfigProxyPassesUnmodelledSectionsThrough covers what this service has
// no type for: Traefik sections Pangolin may send now or in a later version.
// Each must reach Traefik as sent, because a section dropped here is
// configuration the operator set in Pangolin that silently stops applying.
func TestConfigProxyPassesUnmodelledSectionsThrough(t *testing.T) {
	tests := []struct {
		name     string
		upstream string
	}{
		{
			name:     "tls stores and certificates",
			upstream: `{"tls":{"stores":{"default":{"defaultCertificate":{"certFile":"/c.pem","keyFile":"/k.pem"}}},"certificates":[{"certFile":"/a.pem","keyFile":"/a.key","stores":["default"]}]}}`,
		},
		{
			name:     "tls options beside stores",
			upstream: `{"tls":{"options":{"modern":{"minVersion":"VersionTLS13"}},"stores":{"default":{}}}}`,
		},
		{
			name:     "tcp middlewares and servers transports",
			upstream: `{"tcp":{"routers":{"r":{"rule":"HostSNI(` + "`*`" + `)","service":"s","middlewares":["allow"]}},"services":{"s":{"loadBalancer":{"servers":[{"address":"10.0.0.1:22"}]}}},"middlewares":{"allow":{"ipAllowList":{"sourceRange":["10.0.0.0/8"]}}},"serversTransports":{"t":{"dialTimeout":"5s"}}}}`,
		},
		{
			name:     "a tcp section holding only middlewares",
			upstream: `{"tcp":{"middlewares":{"allow":{"ipAllowList":{"sourceRange":["10.0.0.0/8"]}}}}}`,
		},
		{
			name:     "udp routers and services",
			upstream: `{"udp":{"routers":{"dns":{"entryPoints":["dns"],"service":"dns"}},"services":{"dns":{"loadBalancer":{"servers":[{"address":"10.0.0.2:53"}]}}}}}`,
		},
		{
			name:     "an http key this service has no field for",
			upstream: `{"http":{"routers":{"r":{"rule":"Host(` + "`a.example.test`" + `)","service":"s"}},"services":{"s":{"loadBalancer":{"servers":[{"url":"http://10.0.0.1"}]}}},"models":{"websecure":{"middlewares":["badger"]}}}}`,
		},
		{
			name:     "a top-level key from a later version",
			upstream: `{"http":{"middlewares":{"m":{"headers":{"customRequestHeaders":{"X-A":"1"}}}}},"futureSection":{"anything":[1,2,3]}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := mergeUpstream(t, tt.upstream)
			want := decodeJSON(t, tt.upstream)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("served configuration differs from the upstream's\n got: %s\nwant: %s", jsonOf(t, got), jsonOf(t, want))
			}
		})
	}
}
