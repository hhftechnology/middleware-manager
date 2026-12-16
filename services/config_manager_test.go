package services

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
// and reports a refused, failing or unknown source as an error. An answer of
// 200 that is not what the source sends, a login page for example, fails too.
// The reason the test gives names the kind of failure without the address.
func TestConfigManagerTestsADataSourceConnection(t *testing.T) {
	var gotPath, gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		switch {
		case strings.Contains(gotAuth, "wrong"):
			w.WriteHeader(http.StatusUnauthorized)
		case strings.Contains(gotAuth, "html"):
			_, _ = w.Write([]byte("<html><body>Sign in</body></html>"))
		case strings.Contains(gotAuth, "object"):
			_, _ = w.Write([]byte(`{"http":{}}`))
		case r.URL.Path == "/api/version":
			_, _ = w.Write([]byte(`{"Version":"3.6.0","Codename":"ramequin"}`))
		default:
			_, _ = w.Write([]byte(`{"http":{"routers":{}}}`))
		}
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
		{"a source that refuses the credentials", models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL, BearerToken: "wrong"}, "refused the credentials (status 401)", "/api/version", "Bearer wrong"},
		{"a page that is not Pangolin's configuration", models.DataSourceConfig{Type: models.PangolinAPI, URL: server.URL, BearerToken: "html"}, "not the JSON expected", "/traefik-config", "Bearer html"},
		{"JSON that is not Traefik's version", models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL, BearerToken: "object"}, "not Traefik's version", "/api/version", "Bearer object"},
		{"an unknown kind of source", models.DataSourceConfig{Type: "ftp", URL: server.URL}, "is not supported", "", ""},
		{"a source nobody answers", models.DataSourceConfig{Type: models.TraefikAPI, URL: closedURL}, "refused the connection", "", ""},
		{"an address that is not a URL", models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://bad host"}, "address is not valid", "", ""},
	}
	cm := newTestConfigManager(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotPath, gotAuth = "", ""
			err := cm.TestDataSourceConnectionContext(context.Background(), tt.config)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("error = %v, want none", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error = %v, want it to mention %q", err, tt.wantErr)
			}
			if gotPath != tt.wantPath || gotAuth != tt.wantAuth {
				t.Errorf("request = %q with %q, want %q with %q", gotPath, gotAuth, tt.wantPath, tt.wantAuth)
			}
			if err != nil {
				reason := ConnectionProblem(err)
				if strings.Contains(reason, "127.0.0.1") || strings.Contains(reason, "bad host") {
					t.Errorf("the reason %q names the address", reason)
				}
			}
		})
	}
}

// writeConfigFile stores a configuration file with the given contents and
// returns its path.
func writeConfigFile(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("writing the config file: %v", err)
	}
	return path
}

// TestConfigManagerRepairsAnOldConfig checks that a configuration written by
// an older version, with no types and no active source, is completed when the
// defaults are ensured, and that a Traefik that answers is probed.
func TestConfigManagerRepairsAnOldConfig(t *testing.T) {
	var probed atomic.Bool
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			probed.Store(true)
		}
	}))
	defer traefik.Close()

	path := writeConfigFile(t, `{"data_sources":{"pangolin":{"url":""},"traefik":{"url":"http://old.example"}}}`)
	cm, err := NewConfigManager(path)
	if err != nil {
		t.Fatalf("NewConfigManager() error = %v", err)
	}
	if err := cm.EnsureDefaultDataSources("http://pangolin.example", traefik.URL); err != nil {
		t.Fatalf("EnsureDefaultDataSources() error = %v", err)
	}

	sources := cm.GetDataSources()
	if got := sources["pangolin"]; got.Type != models.PangolinAPI || got.URL != "http://pangolin.example" {
		t.Errorf("pangolin = %+v, want its type and the given address", got)
	}
	if got := sources["traefik"]; got.Type != models.TraefikAPI || got.URL != traefik.URL {
		t.Errorf("traefik = %+v, want its type and the given address", got)
	}
	if got := cm.GetActiveSourceName(); got != "pangolin" {
		t.Errorf("active source = %q, want pangolin", got)
	}
	if !probed.Load() {
		t.Error("the Traefik API was not probed")
	}

	reloaded, err := NewConfigManager(path)
	if err != nil {
		t.Fatalf("reloading: %v", err)
	}
	if got := reloaded.GetDataSources()["traefik"].Type; got != models.TraefikAPI {
		t.Errorf("saved traefik type = %q, want it written to the file", got)
	}
}

// TestConfigManagerAddsMissingSources checks that a configuration with no
// data sources gets both defaults.
func TestConfigManagerAddsMissingSources(t *testing.T) {
	cm, err := NewConfigManager(writeConfigFile(t, `{"active_data_source":"traefik"}`))
	if err != nil {
		t.Fatalf("NewConfigManager() error = %v", err)
	}
	if err := cm.EnsureDefaultDataSources("http://pangolin.example", ""); err != nil {
		t.Fatalf("EnsureDefaultDataSources() error = %v", err)
	}
	sources := cm.GetDataSources()
	if sources["pangolin"].Type != models.PangolinAPI || sources["traefik"].Type != models.TraefikAPI {
		t.Errorf("sources = %+v, want both defaults", sources)
	}
	if got := cm.GetActiveSourceName(); got != "traefik" {
		t.Errorf("active source = %q, want traefik kept", got)
	}
}

// TestConfigManagerActiveSourceWithoutAType checks the type inferred for an
// active source stored without one.
func TestConfigManagerActiveSourceWithoutAType(t *testing.T) {
	tests := []struct {
		active   string
		wantType models.DataSourceType
		wantErr  bool
	}{
		{"pangolin", models.PangolinAPI, false},
		{"traefik", models.TraefikAPI, false},
		{"custom", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.active, func(t *testing.T) {
			cm, err := NewConfigManager(writeConfigFile(t,
				`{"active_data_source":"`+tt.active+`","data_sources":{"`+tt.active+`":{"url":"http://a.example"}}}`))
			if err != nil {
				t.Fatalf("NewConfigManager() error = %v", err)
			}
			got, err := cm.GetActiveDataSourceConfig()
			if (err != nil) != tt.wantErr {
				t.Fatalf("GetActiveDataSourceConfig() error = %v, want error %v", err, tt.wantErr)
			}
			if got.Type != tt.wantType {
				t.Errorf("type = %q, want %q", got.Type, tt.wantType)
			}
		})
	}
}

// TestConfigManagerUnusableFile checks that a configuration file that cannot
// be read or parsed is reported.
func TestConfigManagerUnusableFile(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantErr string
	}{
		{"a directory", t.TempDir(), "failed to read config file"},
		{"not JSON", writeConfigFile(t, `not json`), "failed to parse config"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewConfigManager(tt.path); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("NewConfigManager() error = %v, want one naming %q", err, tt.wantErr)
			}
		})
	}
}

// TestConfigManagerSaveFailures checks that a configuration that cannot be
// written back is reported rather than kept only in memory.
func TestConfigManagerSaveFailures(t *testing.T) {
	tests := []struct {
		name    string
		replace func(t *testing.T, dir, path string)
		wantErr string
	}{
		{"its folder is now a file", func(t *testing.T, dir, _ string) {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatalf("removing the folder: %v", err)
			}
			if err := os.WriteFile(dir, nil, 0o600); err != nil {
				t.Fatalf("writing a file in its place: %v", err)
			}
		}, "failed to create config directory"},
		{"its file is now a folder", func(t *testing.T, _, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatalf("removing the file: %v", err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatalf("making a folder in its place: %v", err)
			}
		}, "failed to write config file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "conf")
			path := filepath.Join(dir, "config.json")
			cm, err := NewConfigManager(path)
			if err != nil {
				t.Fatalf("NewConfigManager() error = %v", err)
			}
			tt.replace(t, dir, path)
			if err := cm.EnsureDefaultDataSources("", ""); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("EnsureDefaultDataSources() error = %v, want one naming %q", err, tt.wantErr)
			}
		})
	}
}

// TestConfigManagerDataSourceLookup checks reading one data source back, its
// address stored without a trailing slash.
func TestConfigManagerDataSourceLookup(t *testing.T) {
	cm := newTestConfigManager(t)
	if err := cm.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://traefik.example/"}); err != nil {
		t.Fatalf("UpdateDataSource() error = %v", err)
	}
	got, err := cm.GetDataSource("traefik")
	if err != nil || got.URL != "http://traefik.example" {
		t.Errorf("GetDataSource(traefik) = %+v, %v, want the address without its slash", got, err)
	}
	if _, err := cm.GetDataSource("missing"); err == nil || !strings.Contains(err.Error(), "is not configured") {
		t.Errorf("GetDataSource(missing) error = %v, want not configured", err)
	}
}

// TestEnsureDefaultDataSourcesPangolinURL covers where the Pangolin address
// comes from. On a fresh install the configured PANGOLIN_API_URL is the only
// address there is, so it is used. Once a config file exists, the address
// stored in it stands, because it may have been changed in the UI since.
func TestEnsureDefaultDataSourcesPangolinURL(t *testing.T) {
	tests := []struct {
		name   string
		stored string
		want   string
	}{
		{name: "fresh install takes the configured address", want: "http://pangolin.internal:3001/api/v1"},
		{name: "stored address stands", stored: `{"active_data_source":"pangolin","data_sources":{"pangolin":{"type":"pangolin","url":"http://kept.example/api/v1"}}}`, want: "http://kept.example/api/v1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if tt.stored != "" {
				if err := os.WriteFile(path, []byte(tt.stored), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cm, err := NewConfigManager(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := cm.EnsureDefaultDataSources("http://pangolin.internal:3001/api/v1", ""); err != nil {
				t.Fatalf("EnsureDefaultDataSources() error = %v", err)
			}
			if got := cm.GetDataSources()["pangolin"].URL; got != tt.want {
				t.Errorf("pangolin url = %q, want %q", got, tt.want)
			}

			reloaded, err := NewConfigManager(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := reloaded.GetDataSources()["pangolin"].URL; got != tt.want {
				t.Errorf("pangolin url after a restart = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestConnectionTestEndsWithItsCaller covers a test asked for by a request
// that ends first: the test ends with it rather than running to its own
// timeout.
func TestConnectionTestEndsWithItsCaller(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); server.Close() })
	cm := newTestConfigManager(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := cm.TestDataSourceConnectionContext(ctx, models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL})
	if err == nil || ConnectionProblem(err) != "the data source did not answer in time" {
		t.Fatalf("error = %v, want the time limit", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("the test ran %v, past its caller's limit", elapsed)
	}
	if got := ConnectionProblem(errors.New("anything else")); got != "the data source could not be reached" {
		t.Errorf("ConnectionProblem(other) = %q", got)
	}
}
