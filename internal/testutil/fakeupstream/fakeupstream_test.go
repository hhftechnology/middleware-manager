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
		{WithoutGrafanaPath + "/traefik-config", http.StatusOK},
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

// TestHandlerWithoutGrafana checks the trimmed Pangolin answer drops only the
// Grafana routers, so a manager reading it disables just that resource.
func TestHandlerWithoutGrafana(t *testing.T) {
	handler, err := Handler(Options{})
	if err != nil {
		t.Fatalf("Handler(): %v", err)
	}
	routers := func(path string) map[string]json.RawMessage {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+"/traefik-config", nil))
		var config struct {
			HTTP struct {
				Routers map[string]json.RawMessage `json:"routers"`
			} `json:"http"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &config); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		return config.HTTP.Routers
	}
	full, trimmed := routers(PangolinPath), routers(WithoutGrafanaPath)
	tests := []struct {
		router string
		want   bool
	}{
		{"1-app-router", true},
		{"5-vault-router", true},
		{"2-grafana-router", false},
		{"2-grafana-router-redirect", false},
	}
	for _, tt := range tests {
		t.Run(tt.router, func(t *testing.T) {
			if _, ok := full[tt.router]; !ok {
				t.Fatalf("the full fixture has no %s", tt.router)
			}
			if _, ok := trimmed[tt.router]; ok != tt.want {
				t.Errorf("trimmed has %s = %v, want %v", tt.router, ok, tt.want)
			}
		})
	}
	if len(trimmed) != len(full)-len(grafanaRouters) {
		t.Errorf("trimmed has %d routers, want %d", len(trimmed), len(full)-len(grafanaRouters))
	}
}

func TestWithoutRoutersRefusesAMalformedFixture(t *testing.T) {
	for name, raw := range map[string]string{
		"not JSON":                 `{`,
		"http is not an object":    `{"http":[]}`,
		"routers is not an object": `{"http":{"routers":[]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := withoutRouters([]byte(raw), []string{"a"}); err == nil {
				t.Fatal("a malformed fixture was accepted")
			}
		})
	}
}

func TestWithoutRoutersKeepsTheRest(t *testing.T) {
	got, err := withoutRouters([]byte(`{"http":{"routers":{"a":{},"b":{}},"services":{}},"tcp":{}}`), []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"http":{"routers":{"b":{}},"services":{}},"tcp":{}}`
	if string(got) != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
