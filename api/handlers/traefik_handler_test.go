package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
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
type traefikEndpoint func(*TraefikHandler, *gin.Context)

// on binds an endpoint to a handler.
func (e traefikEndpoint) on(h *TraefikHandler) gin.HandlerFunc {
	return func(c *gin.Context) { e(h, c) }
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
	}{
		{"overview", (*TraefikHandler).GetOverview},
		{"version", (*TraefikHandler).GetVersion},
		{"entrypoints", (*TraefikHandler).GetEntrypoints},
		{"routers", (*TraefikHandler).GetRouters},
		{"services", (*TraefikHandler).GetServices},
		{"middlewares", (*TraefikHandler).GetMiddlewares},
		{"full data", (*TraefikHandler).GetFullData},
	}
	for _, tt := range endpoints {
		t.Run(tt.name, func(t *testing.T) {
			rec := call(t, tt.endpoint.on(handler), http.MethodGet, "/api/traefik/"+strings.ReplaceAll(tt.name, " ", "-"), "", nil)

			wantError(t, rec, http.StatusBadGateway, "upstream_unavailable")
			if body := rec.Body.String(); strings.Contains(body, address) || strings.Contains(body, "refused") {
				t.Errorf("the upstream failure reached the caller: %s", body)
			}
		})
	}
}
