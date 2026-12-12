package services

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

func TestConfigManagerEnsureDefaults(t *testing.T) {
	cm := newTestConfigManager(t)

	if err := cm.EnsureDefaultDataSources("http://pangolin.local", "http://traefik.local"); err != nil {
		t.Fatalf("ensure defaults failed: %v", err)
	}

	sources := cm.GetDataSources()
	if len(sources) < 2 {
		t.Fatalf("expected default data sources to be present, got %d", len(sources))
	}

	if ds := cm.GetActiveSourceName(); ds != "pangolin" {
		t.Fatalf("expected pangolin to remain active, got %s", ds)
	}

	pangolin := sources["pangolin"]
	if pangolin.Type != models.PangolinAPI {
		t.Fatalf("expected pangolin type set, got %s", pangolin.Type)
	}
}

func TestConfigManagerSetActiveDataSource(t *testing.T) {
	cm := newTestConfigManager(t)
	if err := cm.SetActiveDataSource("traefik"); err != nil {
		t.Fatalf("set active failed: %v", err)
	}
	if cm.GetActiveSourceName() != "traefik" {
		t.Fatalf("expected active source to update to traefik")
	}

	if err := cm.SetActiveDataSource("unknown"); err == nil {
		t.Fatalf("expected error for unknown data source")
	}
}

// TestConfigManagerApplyActiveDataSourceOverride covers the ACTIVE_DATA_SOURCE
// override. The empty case is the one that matters most: it is what every
// deployment that does not set the variable gets, and it must leave the choice
// persisted in config.json alone.
func TestConfigManagerApplyActiveDataSourceOverride(t *testing.T) {
	tests := []struct {
		name       string
		start      string
		override   string
		wantActive string
		wantErr    bool
	}{
		{name: "empty override keeps the persisted source", start: "traefik", override: "", wantActive: "traefik"},
		{name: "override switches the source", start: "pangolin", override: "traefik", wantActive: "traefik"},
		{name: "override matching the persisted source is a no-op", start: "traefik", override: "traefik", wantActive: "traefik"},
		{name: "unknown source is refused", start: "pangolin", override: "nope", wantActive: "pangolin", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cm := newTestConfigManager(t)
			if err := cm.SetActiveDataSource(tt.start); err != nil {
				t.Fatalf("SetActiveDataSource(%q) error = %v", tt.start, err)
			}

			err := cm.ApplyActiveDataSourceOverride(tt.override)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ApplyActiveDataSourceOverride(%q) error = %v, wantErr = %v", tt.override, err, tt.wantErr)
			}
			if got := cm.GetActiveSourceName(); got != tt.wantActive {
				t.Errorf("GetActiveSourceName() = %q, want %q", got, tt.wantActive)
			}
		})
	}
}

// TestConfigManagerTestsADataSourceConnection checks the connection test asks
// each kind of source at its own health path, sends the source's credentials,
// and reports a refused, failing or unknown source as an error.
func TestConfigManagerTestsADataSourceConnection(t *testing.T) {
	var gotPath, gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		if strings.Contains(gotAuth, "wrong") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()

	basic := func(user, pass string) models.DataSourceConfig {
		c := models.DataSourceConfig{Type: models.PangolinAPI, URL: server.URL}
		c.BasicAuth.Username, c.BasicAuth.Password = user, pass
		return c
	}

	tests := []struct {
		name     string
		config   models.DataSourceConfig
		wantErr  string
		wantPath string
		wantAuth string
	}{
		{"pangolin with basic auth", basic("admin", "secret"), "", "/traefik-config", "Basic YWRtaW46c2VjcmV0"},
		{"traefik with a bearer token", models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL, BearerToken: "tok"}, "", "/api/version", "Bearer tok"},
		{"a source that refuses the credentials", models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL, BearerToken: "wrong"}, "status code: 401", "/api/version", "Bearer wrong"},
		{"an unknown kind of source", models.DataSourceConfig{Type: "ftp", URL: server.URL}, "unsupported data source type", "", ""},
		{"a source nobody answers", models.DataSourceConfig{Type: models.TraefikAPI, URL: closedURL}, "connection test failed", "", ""},
		{"an address that is not a URL", models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://bad host"}, "failed to create request", "", ""},
	}
	cm := newTestConfigManager(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotPath, gotAuth = "", ""
			err := cm.TestDataSourceConnection(tt.config)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("error = %v, want none", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error = %v, want it to mention %q", err, tt.wantErr)
			}
			if gotPath != tt.wantPath || gotAuth != tt.wantAuth {
				t.Errorf("request = %q with %q, want %q with %q", gotPath, gotAuth, tt.wantPath, tt.wantAuth)
			}
		})
	}
}
