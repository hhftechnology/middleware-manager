package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

// fakeTraefikAPI serves a small, fixed Traefik API: one router and service
// per protocol and one middleware for each protocol that has them.
func fakeTraefikAPI(t *testing.T) *httptest.Server {
	t.Helper()
	bodies := map[string]string{
		"/api/version":          `{"Version":"3.2.0","Codename":"testing"}`,
		"/api/overview":         `{"http":{"routers":{"total":1,"warnings":0,"errors":0}},"features":{},"providers":["file"]}`,
		"/api/entrypoints":      `[{"name":"websecure","address":":443"}]`,
		"/api/http/routers":     `[{"name":"app@file","rule":"Host(` + "`app.example.com`" + `)","service":"app@file","status":"enabled"}]`,
		"/api/http/services":    `[{"name":"app@file","status":"enabled"}]`,
		"/api/http/middlewares": `[{"name":"auth@file","type":"basicauth","status":"enabled"}]`,
		"/api/tcp/routers":      `[{"name":"db@file","rule":"HostSNI(` + "`*`" + `)","service":"db@file","status":"enabled"}]`,
		"/api/tcp/services":     `[{"name":"db@file","status":"enabled"}]`,
		"/api/tcp/middlewares":  `[{"name":"allow@file","status":"enabled"}]`,
		"/api/udp/routers":      `[{"name":"dns@file","service":"dns@file","status":"enabled"}]`,
		"/api/udp/services":     `[{"name":"dns@file","status":"enabled"}]`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

// newTraefikHandlerFor returns a handler whose active data source is the
// Traefik API at url.
func newTraefikHandlerFor(t *testing.T, url string) *TraefikHandler {
	t.Helper()
	cm := testutil.NewTestConfigManager(t)
	if err := cm.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: url}); err != nil {
		t.Fatalf("UpdateDataSource: %v", err)
	}
	if err := cm.SetActiveDataSource("traefik"); err != nil {
		t.Fatalf("SetActiveDataSource: %v", err)
	}
	return NewTraefikHandler(testutil.NewTempDB(t).DB, cm)
}

// traefikEndpoint is one of the handler's methods, taken as a method
// expression so a table can name it.
type traefikEndpoint func(*TraefikHandler, http.ResponseWriter, *http.Request)

// on binds an endpoint to a handler.
func (e traefikEndpoint) on(h *TraefikHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { e(h, w, r) }
}

func TestTraefikHandler_Endpoints(t *testing.T) {
	handler := newTraefikHandlerFor(t, fakeTraefikAPI(t).URL)

	tests := []struct {
		name       string
		endpoint   traefikEndpoint
		path       string
		wantStatus int
		wantCode   string
		wantInBody []string
	}{
		{name: "overview", endpoint: (*TraefikHandler).GetOverview, path: "/api/traefik/overview", wantStatus: http.StatusOK, wantInBody: []string{`"providers"`}},
		{name: "version", endpoint: (*TraefikHandler).GetVersion, path: "/api/traefik/version", wantStatus: http.StatusOK, wantInBody: []string{"3.2.0"}},
		{name: "entrypoints", endpoint: (*TraefikHandler).GetEntrypoints, path: "/api/traefik/entrypoints", wantStatus: http.StatusOK, wantInBody: []string{"websecure"}},
		{name: "http routers by default", endpoint: (*TraefikHandler).GetRouters, path: "/api/traefik/routers", wantStatus: http.StatusOK, wantInBody: []string{"app@file"}},
		{name: "tcp routers", endpoint: (*TraefikHandler).GetRouters, path: "/api/traefik/routers?type=tcp", wantStatus: http.StatusOK, wantInBody: []string{"db@file"}},
		{name: "udp routers", endpoint: (*TraefikHandler).GetRouters, path: "/api/traefik/routers?type=udp", wantStatus: http.StatusOK, wantInBody: []string{"dns@file"}},
		{name: "every router", endpoint: (*TraefikHandler).GetRouters, path: "/api/traefik/routers?type=all", wantStatus: http.StatusOK, wantInBody: []string{"app@file", "db@file", "dns@file", `"total"`}},
		{name: "routers of an unknown protocol", endpoint: (*TraefikHandler).GetRouters, path: "/api/traefik/routers?type=sctp", wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "http services by default", endpoint: (*TraefikHandler).GetServices, path: "/api/traefik/services", wantStatus: http.StatusOK, wantInBody: []string{"app@file"}},
		{name: "tcp services", endpoint: (*TraefikHandler).GetServices, path: "/api/traefik/services?type=tcp", wantStatus: http.StatusOK, wantInBody: []string{"db@file"}},
		{name: "udp services", endpoint: (*TraefikHandler).GetServices, path: "/api/traefik/services?type=udp", wantStatus: http.StatusOK, wantInBody: []string{"dns@file"}},
		{name: "every service", endpoint: (*TraefikHandler).GetServices, path: "/api/traefik/services?type=all", wantStatus: http.StatusOK, wantInBody: []string{"app@file", "db@file", "dns@file"}},
		{name: "services of an unknown protocol", endpoint: (*TraefikHandler).GetServices, path: "/api/traefik/services?type=sctp", wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "http middlewares by default", endpoint: (*TraefikHandler).GetMiddlewares, path: "/api/traefik/middlewares", wantStatus: http.StatusOK, wantInBody: []string{"auth@file"}},
		{name: "tcp middlewares", endpoint: (*TraefikHandler).GetMiddlewares, path: "/api/traefik/middlewares?type=tcp", wantStatus: http.StatusOK, wantInBody: []string{"allow@file"}},
		{name: "every middleware", endpoint: (*TraefikHandler).GetMiddlewares, path: "/api/traefik/middlewares?type=all", wantStatus: http.StatusOK, wantInBody: []string{"auth@file", "allow@file"}},
		{name: "udp has no middlewares", endpoint: (*TraefikHandler).GetMiddlewares, path: "/api/traefik/middlewares?type=udp", wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "everything at once", endpoint: (*TraefikHandler).GetFullData, path: "/api/traefik/data", wantStatus: http.StatusOK, wantInBody: []string{"app@file", "db@file", "dns@file", "websecure"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := call(t, tt.endpoint.on(handler), http.MethodGet, tt.path, "", nil)

			if tt.wantCode != "" {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
				return
			}
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if !json.Valid(rec.Body.Bytes()) {
				t.Fatalf("the body is not json: %s", rec.Body.String())
			}
			for _, want := range tt.wantInBody {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("the body lacks %s: %s", want, rec.Body.String())
				}
			}
		})
	}
}

// TestTraefikHandler_UpstreamUnreachable pins that a Traefik that cannot be
// reached is reported as an upstream failure, the same answer the proxy
// endpoint gives, and that its address and the network error stay in the log.
func TestTraefikHandler_UpstreamUnreachable(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	address := down.Listener.Addr().String()
	down.Close()
	handler := newTraefikHandlerFor(t, down.URL)

	endpoints := []struct {
		name     string
		endpoint traefikEndpoint
		path     string
	}{
		{"overview", (*TraefikHandler).GetOverview, "/api/traefik/overview"},
		{"version", (*TraefikHandler).GetVersion, "/api/traefik/version"},
		{"entrypoints", (*TraefikHandler).GetEntrypoints, "/api/traefik/entrypoints"},
		{"routers", (*TraefikHandler).GetRouters, "/api/traefik/routers"},
		{"tcp routers", (*TraefikHandler).GetRouters, "/api/traefik/routers?type=tcp"},
		{"udp routers", (*TraefikHandler).GetRouters, "/api/traefik/routers?type=udp"},
		{"every router", (*TraefikHandler).GetRouters, "/api/traefik/routers?type=all"},
		{"services", (*TraefikHandler).GetServices, "/api/traefik/services"},
		{"tcp services", (*TraefikHandler).GetServices, "/api/traefik/services?type=tcp"},
		{"udp services", (*TraefikHandler).GetServices, "/api/traefik/services?type=udp"},
		{"every service", (*TraefikHandler).GetServices, "/api/traefik/services?type=all"},
		{"middlewares", (*TraefikHandler).GetMiddlewares, "/api/traefik/middlewares"},
		{"tcp middlewares", (*TraefikHandler).GetMiddlewares, "/api/traefik/middlewares?type=tcp"},
		{"every middleware", (*TraefikHandler).GetMiddlewares, "/api/traefik/middlewares?type=all"},
		{"full data", (*TraefikHandler).GetFullData, "/api/traefik/data"},
	}
	for _, tt := range endpoints {
		t.Run(tt.name, func(t *testing.T) {
			rec := call(t, tt.endpoint.on(handler), http.MethodGet, tt.path, "", nil)

			wantError(t, rec, http.StatusBadGateway, "upstream_unavailable")
			if body := rec.Body.String(); strings.Contains(body, address) || strings.Contains(body, "refused") {
				t.Errorf("the upstream failure reached the caller: %s", body)
			}
		})
	}
}

// traefikEndpoints lists every endpoint of the handler with a path to call it on.
var traefikEndpoints = []struct {
	name     string
	endpoint traefikEndpoint
}{
	{"overview", (*TraefikHandler).GetOverview},
	{"version", (*TraefikHandler).GetVersion},
	{"entrypoints", (*TraefikHandler).GetEntrypoints},
	{"routers", (*TraefikHandler).GetRouters},
	{"services", (*TraefikHandler).GetServices},
	{"middlewares", (*TraefikHandler).GetMiddlewares},
	{"full data", (*TraefikHandler).GetFullData},
}

// TestTraefikHandler_ActiveSourceUnusable pins that a configuration whose
// active data source cannot be read is reported as an internal failure by
// every endpoint, before any request leaves for Traefik.
func TestTraefikHandler_ActiveSourceUnusable(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	if err := cm.UpdateDataSource("custom", models.DataSourceConfig{URL: "http://127.0.0.1:1"}); err != nil {
		t.Fatalf("UpdateDataSource: %v", err)
	}
	if err := cm.SetActiveDataSource("custom"); err != nil {
		t.Fatalf("SetActiveDataSource: %v", err)
	}
	handler := NewTraefikHandler(testutil.NewTempDB(t).DB, cm)

	for _, tt := range traefikEndpoints {
		t.Run(tt.name, func(t *testing.T) {
			rec := call(t, tt.endpoint.on(handler), http.MethodGet, "/api/traefik/"+strings.ReplaceAll(tt.name, " ", "-"), "", nil)
			wantError(t, rec, http.StatusInternalServerError, "internal_error")
		})
	}
}

// TestTraefikHandler_PangolinActiveReadsTraefik pins that while Pangolin is
// the active source, the Traefik endpoints read the Traefik source, since
// Pangolin does not serve the Traefik API.
func TestTraefikHandler_PangolinActiveReadsTraefik(t *testing.T) {
	traefik := fakeTraefikAPI(t)
	pangolin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the Pangolin source was asked for %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	t.Cleanup(pangolin.Close)

	cm := testutil.NewTestConfigManager(t)
	for name, source := range map[string]models.DataSourceConfig{
		"pangolin": {Type: models.PangolinAPI, URL: pangolin.URL},
		"traefik":  {Type: models.TraefikAPI, URL: traefik.URL},
	} {
		if err := cm.UpdateDataSource(name, source); err != nil {
			t.Fatalf("UpdateDataSource(%s): %v", name, err)
		}
	}
	if err := cm.SetActiveDataSource("pangolin"); err != nil {
		t.Fatalf("SetActiveDataSource: %v", err)
	}
	handler := NewTraefikHandler(testutil.NewTempDB(t).DB, cm)

	rec := call(t, traefikEndpoint((*TraefikHandler).GetRouters).on(handler), http.MethodGet, "/api/traefik/routers", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "app@file") {
		t.Fatalf("routers = %d %s, want the Traefik source's router", rec.Code, rec.Body.String())
	}
}

// TestTraefikHandler_EmptyOverviewAndVersion pins the answers given when
// Traefik serves no overview and a version that cannot be read: zero counts
// in every protocol, and a version of unknown.
func TestTraefikHandler_EmptyOverviewAndVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_, _ = w.Write([]byte(`["not a version"]`))
		case "/api/http/routers":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	handler := newTraefikHandlerFor(t, server.URL)

	overview := wantStatus(t, call(t, traefikEndpoint((*TraefikHandler).GetOverview).on(handler), http.MethodGet, "/api/traefik/overview", "", nil), http.StatusOK)
	for _, protocol := range []string{"http", "tcp", "udp"} {
		counts, ok := overview[protocol].(map[string]interface{})
		if !ok {
			t.Fatalf("overview lacks %s: %v", protocol, overview)
		}
		for _, kind := range []string{"routers", "services", "middlewares"} {
			if got, _ := counts[kind].(map[string]interface{}); got["total"] != float64(0) {
				t.Errorf("%s %s = %v, want a total of 0", protocol, kind, counts[kind])
			}
		}
	}

	version := wantStatus(t, call(t, traefikEndpoint((*TraefikHandler).GetVersion).on(handler), http.MethodGet, "/api/traefik/version", "", nil), http.StatusOK)
	if version["version"] != "unknown" || version["codename"] != "unknown" {
		t.Errorf("version = %v, want unknown", version)
	}
}
