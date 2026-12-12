package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// benchmarkSizes are the deployment sizes the benchmarks run at: a home lab,
// a busy single host, and a large Pangolin organisation.
var benchmarkSizes = []int{10, 100, 1000}

// pangolinPayload builds what Pangolin serves for n resources: a secure and a
// redirect router and one service each, the shape the real endpoint answers
// with.
func pangolinPayload(b *testing.B, n int) []byte {
	b.Helper()
	routers := map[string]interface{}{}
	services := map[string]interface{}{}
	for i := 0; i < n; i++ {
		host := fmt.Sprintf("app%d.example.com", i)
		service := fmt.Sprintf("%d-service", i)
		routers[fmt.Sprintf("%d-router", i)] = map[string]interface{}{
			"rule": "Host(`" + host + "`)", "service": service, "entryPoints": []string{"websecure"},
			"middlewares": []string{"badger"}, "tls": map[string]interface{}{"certResolver": "letsencrypt"},
		}
		routers[fmt.Sprintf("%d-router-redirect", i)] = map[string]interface{}{
			"rule": "Host(`" + host + "`)", "service": service, "entryPoints": []string{"web"},
			"middlewares": []string{"redirect-to-https"},
		}
		services[service] = map[string]interface{}{
			"loadBalancer": map[string]interface{}{"servers": []map[string]string{{"url": fmt.Sprintf("http://10.0.%d.%d:80", i/250, i%250)}}},
		}
	}
	payload, err := json.Marshal(map[string]interface{}{
		"http": map[string]interface{}{
			"routers":  routers,
			"services": services,
			"middlewares": map[string]interface{}{
				"redirect-to-https": map[string]interface{}{"redirectScheme": map[string]interface{}{"scheme": "https"}},
				"badger":            map[string]interface{}{"plugin": map[string]interface{}{"badger": map[string]interface{}{}}},
			},
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	return payload
}

// benchmarkProxy serves payload as Pangolin and returns a proxy reading it,
// with resources rows for the first resources of the payload, each carrying
// two of this service's middlewares.
func benchmarkProxy(b *testing.B, payload []byte, resources int) *ConfigProxy {
	b.Helper()
	db := newTestDB(b)
	for _, mw := range []string{"mw-headers", "mw-limit"} {
		if _, err := db.Exec(`INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, 'headers', '{"customRequestHeaders":{"X-Bench":"1"}}')`, mw, mw); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < resources; i++ {
		id := fmt.Sprintf("res-%d", i)
		if _, err := db.Exec(
			`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints, router_priority)
			 VALUES (?, ?, ?, ?, 'org', 'site', 'active', 'websecure', 100)`,
			id, fmt.Sprintf("%d-router", i), fmt.Sprintf("app%d.example.com", i), fmt.Sprintf("%d-service", i),
		); err != nil {
			b.Fatal(err)
		}
		for p, mw := range []string{"mw-headers", "mw-limit"} {
			if _, err := db.Exec(`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES (?, ?, ?)`, id, mw, 100-p); err != nil {
				b.Fatal(err)
			}
		}
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	b.Cleanup(server.Close)

	cp := NewConfigProxy(db, newTestConfigManager(b), server.URL)
	cp.httpClient = server.Client()
	return cp
}

// BenchmarkConfigParse measures reading and decoding Pangolin's configuration,
// the step every Traefik poll pays for when the cache is cold.
func BenchmarkConfigParse(b *testing.B) {
	for _, n := range benchmarkSizes {
		b.Run(fmt.Sprintf("resources=%d", n), func(b *testing.B) {
			payload := pangolinPayload(b, n)
			cp := benchmarkProxy(b, payload, 0)
			ctx := context.Background()
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := cp.fetchPangolinConfig(ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkConfigMerge measures the whole answer Traefik receives: the parse,
// the merge of every resource's middlewares and overrides, and the encoding,
// with the cache invalidated each time as a change in the UI does.
func BenchmarkConfigMerge(b *testing.B) {
	for _, n := range benchmarkSizes {
		b.Run(fmt.Sprintf("resources=%d", n), func(b *testing.B) {
			cp := benchmarkProxy(b, pangolinPayload(b, n), n)
			ctx := context.Background()
			config, err := cp.GetMergedConfig(ctx)
			if err != nil {
				b.Fatal(err)
			}
			served, err := json.Marshal(config)
			if err != nil {
				b.Fatal(err)
			}
			if !bytes.Contains(served, []byte(`"mw-headers"`)) {
				b.Fatalf("the merge attached none of the resources' middlewares: %.300s", served)
			}
			b.ReportAllocs()
			for b.Loop() {
				cp.InvalidateCache()
				config, err := cp.GetMergedConfig(ctx)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := json.Marshal(config); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkConfigGenerate measures writing the file provider configuration
// for n middlewares, the work the generator does on each tick.
func BenchmarkConfigGenerate(b *testing.B) {
	for _, n := range benchmarkSizes {
		b.Run(fmt.Sprintf("middlewares=%d", n), func(b *testing.B) {
			db := newTestDB(b)
			for i := 0; i < n; i++ {
				if _, err := db.Exec(
					`INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, 'headers', '{"customRequestHeaders":{"X-Bench":"1"},"stsSeconds":31536000}')`,
					fmt.Sprintf("mw-%d", i), fmt.Sprintf("Bench %d", i),
				); err != nil {
					b.Fatal(err)
				}
			}
			cg := NewConfigGenerator(db, b.TempDir(), newTestConfigManager(b), true)
			b.ReportAllocs()
			for b.Loop() {
				if err := cg.generateConfig(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
