package fakeupstream

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandlerServesEachEndpoint(t *testing.T) {
	handler, err := Handler(Options{})
	if err != nil {
		t.Fatalf("Handler(): %v", err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	tests := []struct {
		path string
		want int
	}{
		{PangolinPath + "/traefik-config", http.StatusOK},
		{"/api/version", http.StatusOK},
		{"/api/overview", http.StatusOK},
		{"/api/entrypoints", http.StatusOK},
		{"/api/http/routers", http.StatusOK},
		{"/api/http/services", http.StatusOK},
		{"/api/http/middlewares", http.StatusOK},
		{"/api/tcp/routers", http.StatusOK},
		{"/api/tcp/services", http.StatusOK},
		{"/api/tcp/middlewares", http.StatusOK},
		{"/api/udp/routers", http.StatusOK},
		{"/api/udp/services", http.StatusOK},
		{CataloguePath, http.StatusOK},
		{"/api/absent", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			resp, err := srv.Client().Get(srv.URL + tt.path)
			if err != nil {
				t.Fatalf("GET %s: %v", tt.path, err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Fatalf("GET %s = %d, want %d", tt.path, resp.StatusCode, tt.want)
			}
			if tt.want != http.StatusOK {
				return
			}
			if got := resp.Header.Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if !json.Valid(body) || len(body) == 0 {
				t.Errorf("GET %s answered with a body that is not JSON: %q", tt.path, body)
			}
		})
	}
}

func TestHandlerPangolinDown(t *testing.T) {
	handler, err := Handler(Options{PangolinDown: true})
	if err != nil {
		t.Fatalf("Handler(): %v", err)
	}
	for path, want := range map[string]int{
		PangolinPath + "/traefik-config": http.StatusBadGateway,
		"/api/version":                   http.StatusOK,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("GET %s with Pangolin down = %d, want %d", path, rec.Code, want)
		}
	}
}
