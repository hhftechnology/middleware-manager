package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// upstreamWithUnknownFields is a configuration holding the shapes this service
// has no model for: router fields Traefik added after this code was written, a
// TLS block whose domains are objects rather than strings, a middleware type
// the proxy knows nothing about, and TCP and UDP sections.
const upstreamWithUnknownFields = `{
  "http": {
    "routers": {
      "app-secure": {
        "entryPoints": ["websecure"],
        "service": "app-svc",
        "rule": "Host(` + "`app.example.com`" + `)",
        "priority": 42,
        "ruleSyntax": "v3",
        "observability": {"accessLogs": true, "tracing": false},
        "tls": {
          "certResolver": "letsencrypt",
          "domains": [{"main": "example.com", "sans": ["*.example.com"]}],
          "futureField": "kept"
        }
      },
      "app-plain": {
        "entryPoints": ["web"],
        "service": "app-svc",
        "rule": "Host(` + "`app.example.com`" + `)",
        "tls": true
      }
    },
    "services": {
      "app-svc": {
        "loadBalancer": {
          "servers": [{"url": "http://10.0.0.1:80"}],
          "healthCheck": {"path": "/healthz", "interval": "10s"},
          "somethingNew": {"nested": [1, 2, 3]}
        }
      }
    },
    "middlewares": {
      "future-type": {"somethingTraefikAddedLater": {"a": 1, "b": ["x"]}},
      "upstream-headers": {"headers": {"customRequestHeaders": {"X-Forwarded-Proto": "https"}}}
    },
    "serversTransports": {
      "app-transport": {"serverName": "example.com", "insecureSkipVerify": true}
    }
  },
  "tcp": {
    "routers": {"tcp-app": {"entryPoints": ["tcpep"], "rule": "HostSNI(` + "`*`" + `)", "service": "tcp-svc"}},
    "services": {"tcp-svc": {"loadBalancer": {"servers": [{"address": "10.0.0.2:5000"}]}}}
  },
  "udp": {
    "routers": {"udp-app": {"entryPoints": ["udpep"], "service": "udp-svc"}},
    "services": {"udp-svc": {"loadBalancer": {"servers": [{"address": "10.0.0.3:5001"}]}}}
  },
  "tls": {
    "options": {"upstream-options": {"minVersion": "VersionTLS13"}}
  }
}`

// TestUpstreamConfigPassesThroughUnchanged holds the proxy to being additive.
// With nothing in the database to merge, every byte the upstream sent has to
// come back: a field this service has no model for belongs to whoever sent it,
// and dropping one takes away behaviour the operator configured elsewhere.
func TestUpstreamConfigPassesThroughUnchanged(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(upstreamWithUnknownFields))
	}))
	defer server.Close()

	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()

	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}

	served, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal merged config: %v", err)
	}

	var want, got map[string]interface{}
	if err := json.Unmarshal([]byte(upstreamWithUnknownFields), &want); err != nil {
		t.Fatalf("the fixture is not valid JSON: %v", err)
	}
	if err := json.Unmarshal(served, &got); err != nil {
		t.Fatalf("the served config is not valid JSON: %v\n%s", err, served)
	}

	if !reflect.DeepEqual(want, got) {
		t.Errorf("the proxy changed a configuration it had nothing to merge into.\n got: %s\nwant: %s", served, upstreamWithUnknownFields)
	}
}

// TestMergedConfigKeepsUnknownFieldsBesideOverrides is the same property with
// work to do: the resource's middleware is attached to the router, and every
// other field of that router, and of everything around it, still arrives.
func TestMergedConfigKeepsUnknownFieldsBesideOverrides(t *testing.T) {
	db := newTestDB(t)
	cm := newTestConfigManager(t)

	if _, err := db.Exec(
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-1', 'app-secure', 'app.example.com', 'app-svc', 'org', 'site', 'active', 'websecure')`,
	); err != nil {
		t.Fatalf("insert resource: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO middlewares (id, name, type, config) VALUES ('rate-limit', 'Rate Limit', 'rateLimit', '{"average":100,"burst":50}')`,
	); err != nil {
		t.Fatalf("insert middleware: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'rate-limit', 100)`,
	); err != nil {
		t.Fatalf("insert resource_middlewares: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(upstreamWithUnknownFields))
	}))
	defer server.Close()

	cp := newProxyAt(t, db, cm, server.URL)
	cp.httpClient = server.Client()

	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	served, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal merged config: %v", err)
	}

	var want, got map[string]interface{}
	if err := json.Unmarshal([]byte(upstreamWithUnknownFields), &want); err != nil {
		t.Fatalf("the fixture is not valid JSON: %v", err)
	}
	if err := json.Unmarshal(served, &got); err != nil {
		t.Fatalf("the served config is not valid JSON: %v\n%s", err, served)
	}

	// The one field the merge is allowed to change.
	gotRouters := got["http"].(map[string]interface{})["routers"].(map[string]interface{})
	secure, ok := gotRouters["app-secure"].(map[string]interface{})
	if !ok {
		t.Fatalf("router app-secure is missing from the merged config: %s", served)
	}
	mws, ok := secure["middlewares"].([]interface{})
	if !ok || len(mws) != 1 || mws[0] != "rate-limit" {
		t.Errorf("router app-secure middlewares = %#v, want [rate-limit]", secure["middlewares"])
	}
	delete(secure, "middlewares")

	// The middleware the merge is allowed to add.
	gotMiddlewares := got["http"].(map[string]interface{})["middlewares"].(map[string]interface{})
	if _, ok := gotMiddlewares["rate-limit"]; !ok {
		t.Errorf("the assigned middleware is missing from the merged config: %s", served)
	}
	delete(gotMiddlewares, "rate-limit")

	if !reflect.DeepEqual(want, got) {
		t.Errorf("the merge changed something outside the overrides it was asked to apply.\n got: %s\nwant: %s", served, upstreamWithUnknownFields)
	}
}

// FuzzTraefikConfigParse feeds arbitrary upstream payloads through the proxy
// with an empty database, where the merge has nothing to add. Any router,
// service or middleware the payload declares has to survive the round trip
// with its fields intact, and no input may panic the parser.
func FuzzTraefikConfigParse(f *testing.F) {
	f.Add(upstreamWithUnknownFields)
	f.Add(`{}`)
	f.Add(`{"http":{}}`)
	f.Add(`{"http":{"routers":{"r":{}}}}`)
	f.Add(`{"http":{"routers":{"r":{"tls":{}}}}}`)
	f.Add(`{"http":{"routers":{"r":{"tls":{"domains":"not-a-list"}}}}}`)
	f.Add(`{"http":{"routers":{"r":{"priority":"high","entryPoints":"web"}}}}`)
	f.Add(`{"http":{"middlewares":{"m":{"unknown":{"deep":{"deeper":[null,true,1.5]}}}}}}`)
	f.Add(`{"http":{"routers":{"r":{"extra":null}}},"tcp":{"routers":{"t":{"x":1}}}}`)

	db := newTestDB(f)
	cm := newTestConfigManager(f)

	var payload []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer server.Close()

	cp := newProxyAt(f, db, cm, server.URL)
	cp.httpClient = server.Client()

	f.Fuzz(func(t *testing.T, raw string) {
		var want map[string]interface{}
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Skip("not a JSON object")
		}

		payload = []byte(raw)
		cp.InvalidateCache()

		config, err := cp.GetMergedConfig(context.Background())
		if err != nil {
			// A payload the decoder rejects is reported, not served; that is
			// the documented behaviour for an upstream that answers nonsense.
			// A document shaped the way Traefik's own is must not be one.
			if wellFormedTraefikDocument(want) {
				t.Fatalf("a well-formed document was refused: %v\n%s", err, raw)
			}
			return
		}

		served, err := json.Marshal(config)
		if err != nil {
			t.Fatalf("the merged config cannot be encoded: %v", err)
		}
		var got map[string]interface{}
		if err := json.Unmarshal(served, &got); err != nil {
			t.Fatalf("the merged config is not valid JSON: %v\n%s", err, served)
		}

		// Only sections the decoder understood are promised back: a value of
		// the wrong Go type never reaches the config struct at all.
		assertSubsetOfServed(t, want, got, raw, served)
	})
}

// wellFormedTraefikDocument reports whether a document has the shape Traefik
// gives its dynamic configuration: each protocol section an object of named
// objects, and a router's common fields of the types Traefik uses. Anything
// else the merge may refuse; a document like this it has to serve.
func wellFormedTraefikDocument(doc map[string]interface{}) bool {
	for key, value := range doc {
		switch key {
		case "http", "tcp", "udp":
			sections, ok := value.(map[string]interface{})
			if !ok {
				return false
			}
			for name, section := range sections {
				entries, ok := section.(map[string]interface{})
				if !ok {
					return false
				}
				for _, entry := range entries {
					object, ok := entry.(map[string]interface{})
					if !ok {
						return false
					}
					if name == "routers" && !wellFormedRouter(object) {
						return false
					}
				}
			}
		case "tls":
			if _, ok := value.(map[string]interface{}); !ok {
				return false
			}
		}
	}
	return true
}

func wellFormedRouter(router map[string]interface{}) bool {
	for field, value := range router {
		switch field {
		case "rule", "service", "ruleSyntax":
			if _, ok := value.(string); !ok {
				return false
			}
		case "priority":
			if n, ok := value.(float64); !ok || n != float64(int64(n)) {
				return false
			}
		case "entryPoints", "middlewares":
			list, ok := value.([]interface{})
			if !ok {
				return false
			}
			for _, item := range list {
				if _, ok := item.(string); !ok {
					return false
				}
			}
		case "tls":
			if _, ok := value.(map[string]interface{}); !ok {
				return false
			}
		}
	}
	return true
}

// assertSubsetOfServed checks that every router, service and middleware the
// upstream declared, with the fields it carried, is present in what was served.
func assertSubsetOfServed(t *testing.T, want, got map[string]interface{}, raw string, served []byte) {
	t.Helper()

	wantHTTP, ok := want["http"].(map[string]interface{})
	if !ok {
		return
	}
	gotHTTP, ok := got["http"].(map[string]interface{})
	if !ok {
		gotHTTP = map[string]interface{}{}
	}

	for _, section := range []string{"routers", "services", "middlewares", "serversTransports"} {
		wantSection, ok := wantHTTP[section].(map[string]interface{})
		if !ok {
			continue
		}
		gotSection, _ := gotHTTP[section].(map[string]interface{})

		for name, wantEntry := range wantSection {
			gotEntry, present := gotSection[name]
			if !present {
				t.Fatalf("http.%s.%s was dropped\ninput:  %s\nserved: %s", section, name, raw, served)
			}
			wantObj, wantIsObj := wantEntry.(map[string]interface{})
			gotObj, gotIsObj := gotEntry.(map[string]interface{})
			if !wantIsObj || !gotIsObj {
				continue
			}
			for field, wantValue := range wantObj {
				gotValue, present := gotObj[field]
				if !present {
					t.Fatalf("http.%s.%s.%s was dropped\ninput:  %s\nserved: %s", section, name, field, raw, served)
				}
				// The merge may rewrite a router's middleware list and a
				// router's tls options; everything else must arrive as sent.
				if section == "routers" && (field == "middlewares" || field == "tls" || field == "priority") {
					continue
				}
				if !reflect.DeepEqual(wantValue, gotValue) {
					t.Fatalf("http.%s.%s.%s changed from %#v to %#v\ninput:  %s\nserved: %s",
						section, name, field, wantValue, gotValue, raw, served)
				}
			}
		}
	}
}
