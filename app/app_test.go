package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/internal/testutil/fakeupstream"
)

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name  string
		env   map[string]string
		debug bool
		check func(t *testing.T, cfg Config)
	}{
		{
			name: "defaults",
			check: func(t *testing.T, cfg Config) {
				if cfg.PluginCatalogueURL != "https://plugins.traefik.io/api/services/plugins" {
					t.Errorf("default plugin catalogue = %q, want the public catalogue", cfg.PluginCatalogueURL)
				}
				if cfg.Port != "3456" || cfg.DBPath != "/data/middleware.db" || cfg.TraefikAPIURL != "" {
					t.Errorf("defaults = port %q, db %q, traefik %q", cfg.Port, cfg.DBPath, cfg.TraefikAPIURL)
				}
				if cfg.CheckInterval != 30*time.Second || cfg.GenerateInterval != 10*time.Second || cfg.ServiceInterval != 30*time.Second {
					t.Errorf("default intervals = %v, %v, %v", cfg.CheckInterval, cfg.GenerateInterval, cfg.ServiceInterval)
				}
				if cfg.AllowCORS || cfg.AllowLocalDataSources || cfg.EnableFileConfig || cfg.Debug || cfg.ProviderToken != "" {
					t.Error("a switch is on by default")
				}
			},
		},
		{
			name: "every value set",
			env: map[string]string{
				"PORT": "9000", "TRAEFIK_API_URL": "http://t:8080", "CHECK_INTERVAL_SECONDS": "5",
				"GENERATE_INTERVAL_SECONDS": "6", "SERVICE_INTERVAL_SECONDS": "7", "ALLOW_CORS": "TRUE",
				"ALLOW_LOCAL_DATA_SOURCES": "true", "ENABLE_FILE_CONFIG": "true", "DEBUG": "true",
				"ACTIVE_DATA_SOURCE": "traefik", "MTLS_CERTS_ROOT": "/certs",
				"PLUGIN_CATALOGUE_URL": "https://mirror.example.com/plugins", "PROVIDER_TOKEN": " zzprovider ",
			},
			check: func(t *testing.T, cfg Config) {
				if cfg.ProviderToken != "zzprovider" {
					t.Errorf("provider token = %q, want the one set, trimmed", cfg.ProviderToken)
				}
				if cfg.PluginCatalogueURL != "https://mirror.example.com/plugins" {
					t.Errorf("plugin catalogue = %q, want the one set", cfg.PluginCatalogueURL)
				}
				if cfg.Port != "9000" || cfg.TraefikAPIURL != "http://t:8080" || cfg.ActiveDataSource != "traefik" || cfg.MTLSCertsRoot != "/certs" {
					t.Errorf("values not read: %+v", cfg)
				}
				if cfg.CheckInterval != 5*time.Second || cfg.GenerateInterval != 6*time.Second || cfg.ServiceInterval != 7*time.Second {
					t.Errorf("intervals = %v, %v, %v", cfg.CheckInterval, cfg.GenerateInterval, cfg.ServiceInterval)
				}
				if !cfg.AllowCORS || !cfg.AllowLocalDataSources || !cfg.EnableFileConfig || !cfg.Debug {
					t.Error("a switch set to true was not read")
				}
			},
		},
		{
			name:  "an unusable interval keeps the default and DEBUG overrides the flag",
			env:   map[string]string{"CHECK_INTERVAL_SECONDS": "soon", "SERVICE_INTERVAL_SECONDS": "-1", "DEBUG": "false"},
			debug: true,
			check: func(t *testing.T, cfg Config) {
				if cfg.CheckInterval != 30*time.Second || cfg.ServiceInterval != 30*time.Second {
					t.Errorf("intervals = %v, %v, want the defaults", cfg.CheckInterval, cfg.ServiceInterval)
				}
				if cfg.Debug {
					t.Error("DEBUG=false did not override -debug")
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookup := func(key string) (string, bool) {
				v, ok := tt.env[key]
				return v, ok
			}
			tt.check(t, LoadConfig(lookup, tt.debug))
		})
	}
}

func TestDiscoverTraefikAPI(t *testing.T) {
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer traefik.Close()
	refusing := httptest.NewServer(http.NotFoundHandler())
	defer refusing.Close()

	tests := []struct {
		name      string
		addresses []string
		want      string
	}{
		{name: "the first that answers", addresses: []string{refusing.URL, "http://%zz", traefik.URL}, want: traefik.URL},
		{name: "none answers", addresses: []string{refusing.URL, "http://127.0.0.1:1"}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DiscoverTraefikAPI(context.Background(), tt.addresses)
			if err != nil || got != tt.want {
				t.Fatalf("DiscoverTraefikAPI() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DiscoverTraefikAPI(ctx, []string{traefik.URL}); err == nil {
		t.Error("DiscoverTraefikAPI() with a cancelled context returned no error")
	}
	if got := TraefikDiscoveryAddresses(); len(got) == 0 || got[len(got)-1] != defaultTraefikAPIURL {
		t.Errorf("TraefikDiscoveryAddresses() = %v, want the default last", got)
	}
}

// testConfig points every path at a temporary directory and both data sources
// at the fake upstream.
func testConfig(t *testing.T, upstream string) Config {
	t.Helper()
	dir := t.TempDir()
	lookup := func(key string) (string, bool) {
		v, ok := map[string]string{
			"DB_PATH":                  filepath.Join(dir, "mm.db"),
			"CONFIG_DIR":               filepath.Join(dir, "config"),
			"TRAEFIK_CONF_DIR":         filepath.Join(dir, "conf"),
			"UI_PATH":                  filepath.Join(dir, "ui"),
			"PANGOLIN_API_URL":         upstream + fakeupstream.PangolinPath,
			"TRAEFIK_API_URL":          upstream,
			"ALLOW_LOCAL_DATA_SOURCES": "true",
			"LOG_LEVEL":                "error",
		}[key]
		return v, ok
	}
	return LoadConfig(lookup, false)
}

// TestRunServesAndStops boots the whole service against the fake upstream,
// reads the endpoints Traefik and the probes read, then cancels and expects a
// clean stop.
func TestRunServesAndStops(t *testing.T) {
	handler, err := fakeupstream.Handler(fakeupstream.Options{})
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(handler)
	defer upstream.Close()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + listener.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- Run(ctx, testConfig(t, upstream.URL), listener) }()

	for _, path := range []string{"/health", "/api/version", "/api/traefik-config", "/api/v1/traefik-config"} {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s = %d: %s", path, resp.StatusCode, body)
			continue
		}
		if !json.Valid(body) {
			t.Errorf("GET %s answered with a body that is not JSON", path)
		}
	}

	cancel()
	if err := <-stopped; err != nil {
		t.Fatalf("Run() after cancel = %v, want nil", err)
	}
	if resp, err := http.Get(base + "/health"); err == nil {
		resp.Body.Close()
		t.Error("the server still answers after Run returned")
	}
}

// TestRunStandaloneWithPangolinDown boots the whole service with the Traefik
// source active and Pangolin unreachable, as on a host with no Pangolin at
// all (issue #107). Traefik reads its configuration from this service, so the
// endpoint answers with JSON and the service never asks Pangolin.
func TestRunStandaloneWithPangolinDown(t *testing.T) {
	handler, err := fakeupstream.Handler(fakeupstream.Options{PangolinDown: true})
	if err != nil {
		t.Fatal(err)
	}
	var pangolinHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, fakeupstream.PangolinPath+"/") {
			pangolinHits.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer upstream.Close()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + listener.Addr().String()
	cfg := testConfig(t, upstream.URL)
	cfg.ActiveDataSource = "traefik"

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- Run(ctx, cfg, listener) }()

	for _, path := range []string{"/api/traefik-config", "/api/v1/traefik-config"} {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s with Pangolin down = %d: %s", path, resp.StatusCode, body)
			continue
		}
		// No resource is configured, so the answer holds only the shipped
		// middleware templates, which standalone mode serves for routers
		// in other providers to use, and no router or service.
		var config struct {
			HTTP map[string]map[string]json.RawMessage `json:"http"`
		}
		if err := json.Unmarshal(body, &config); err != nil {
			t.Errorf("GET %s answered %s, want JSON: %v", path, body, err)
			continue
		}
		if len(config.HTTP) != 1 || config.HTTP["middlewares"]["rate-limit"] == nil {
			t.Errorf("GET %s answered %s, want only the shipped middlewares", path, body)
		}
	}

	cancel()
	if err := <-stopped; err != nil {
		t.Fatalf("Run() after cancel = %v, want nil", err)
	}
	if got := pangolinHits.Load(); got != 0 {
		t.Errorf("Pangolin was asked %d times with the Traefik source active", got)
	}
}

func TestRunRefusesWhatItCannotOpen(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	_, busyPort, _ := net.SplitHostPort(busy.Addr().String())

	tests := []struct {
		name   string
		change func(cfg *Config)
	}{
		{name: "a database it cannot create", change: func(cfg *Config) { cfg.DBPath = filepath.Join(blocker, "mm.db") }},
		{name: "a config folder it cannot create", change: func(cfg *Config) { cfg.ConfigDir = filepath.Join(blocker, "config") }},
		{name: "a port already in use", change: func(cfg *Config) { cfg.Port = busyPort }},
		{name: "an address this machine does not have", change: func(cfg *Config) { cfg.ListenAddr = "203.0.113.1" }},
		{name: "an admin token file it cannot read", change: func(cfg *Config) { cfg.AdminTokenUnreadable = true }},
		{name: "an admin token too short to keep out a guess", change: func(cfg *Config) { cfg.AdminToken = "short" }},
		{name: "an admin token equal to the provider token", change: func(cfg *Config) {
			cfg.AdminToken = "the-same-long-secret"
			cfg.ProviderToken = cfg.AdminToken
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(t, "http://127.0.0.1:1")
			tt.change(&cfg)
			if err := Run(context.Background(), cfg, nil); err == nil {
				t.Fatal("Run() returned no error")
			}
		})
	}
}

// TestRunFallsBackWithoutTraefik covers an unset TRAEFIK_API_URL with nothing
// answering discovery before the context ends: Run still starts and stops.
func TestRunFallsBackWithoutTraefik(t *testing.T) {
	cfg := testConfig(t, "http://127.0.0.1:1")
	cfg.TraefikAPIURL = ""
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, cfg, listener); err != nil {
		t.Fatalf("Run() = %v, want nil", err)
	}
}

// TestWarnOpenProvider covers the start-up warning: it is written when
// Pangolin's configuration needs a credential and this service would hand it
// out without one, and not otherwise.
func TestWarnOpenProvider(t *testing.T) {
	tests := []struct {
		name     string
		bearer   string
		password string
		provider string
		want     bool
	}{
		{name: "Pangolin open", want: false},
		{name: "Pangolin token, no provider token", bearer: "zzup", want: true},
		{name: "Pangolin password, no provider token", password: "zzpw", want: true},
		{name: "Pangolin token and a provider token", bearer: "zzup", provider: "zzdown", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cm := testutil.NewTestConfigManager(t)
			ds, err := cm.GetDataSource("pangolin")
			if err != nil {
				t.Fatal(err)
			}
			ds.BearerToken = tt.bearer
			ds.BasicAuth.Password = tt.password
			if tt.password != "" {
				ds.BasicAuth.Username = "admin"
			}
			if err := cm.UpdateDataSource("pangolin", ds); err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
			defer slog.SetDefault(previous)
			warnOpenProvider(cm, tt.provider)
			if got := strings.Contains(buf.String(), "PROVIDER_TOKEN"); got != tt.want {
				t.Errorf("warned = %v, want %v: %s", got, tt.want, buf.String())
			}
		})
	}
}

// TestMTLSKeyPassphrase covers where the CA key passphrase is read from, and
// a passphrase file that is set but cannot be used, which must keep new CA
// keys from being stored in plain.
func TestMTLSKeyPassphrase(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "passphrase")
	if err := os.WriteFile(good, []byte("from the file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		env        map[string]string
		want       string
		unreadable bool
	}{
		{name: "none set"},
		{name: "from the environment", env: map[string]string{"MTLS_CA_KEY_PASSPHRASE": "from the env"}, want: "from the env"},
		{name: "the file wins", env: map[string]string{"MTLS_CA_KEY_PASSPHRASE": "from the env", "MTLS_CA_KEY_PASSPHRASE_FILE": good}, want: "from the file"},
		{name: "a missing file", env: map[string]string{"MTLS_CA_KEY_PASSPHRASE": "from the env", "MTLS_CA_KEY_PASSPHRASE_FILE": filepath.Join(dir, "missing")}, unreadable: true},
		{name: "an empty file", env: map[string]string{"MTLS_CA_KEY_PASSPHRASE_FILE": empty}, unreadable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := LoadConfig(func(key string) (string, bool) {
				v, ok := tt.env[key]
				return v, ok
			}, false)
			if string(cfg.MTLSKeyPassphrase) != tt.want || cfg.MTLSKeyPassphraseUnreadable != tt.unreadable {
				t.Errorf("passphrase = %q, unreadable %v; want %q, %v", cfg.MTLSKeyPassphrase, cfg.MTLSKeyPassphraseUnreadable, tt.want, tt.unreadable)
			}
		})
	}
}

func TestReadAdminToken(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "token")
	if err := os.WriteFile(good, []byte(" from-the-file-0123456789\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		env        map[string]string
		want       string
		unreadable bool
	}{
		{name: "none set"},
		{name: "from the environment, trimmed", env: map[string]string{"ADMIN_TOKEN": " from-the-env-0123456789 "}, want: "from-the-env-0123456789"},
		{name: "the file wins", env: map[string]string{"ADMIN_TOKEN": "from-the-env-0123456789", "ADMIN_TOKEN_FILE": good}, want: "from-the-file-0123456789"},
		{name: "a missing file", env: map[string]string{"ADMIN_TOKEN": "from-the-env-0123456789", "ADMIN_TOKEN_FILE": filepath.Join(dir, "missing")}, unreadable: true},
		{name: "an empty file", env: map[string]string{"ADMIN_TOKEN_FILE": empty}, unreadable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := LoadConfig(func(key string) (string, bool) {
				v, ok := tt.env[key]
				return v, ok
			}, false)
			if cfg.AdminToken != tt.want || cfg.AdminTokenUnreadable != tt.unreadable {
				t.Errorf("admin token = %q, unreadable %v; want %q, %v", cfg.AdminToken, cfg.AdminTokenUnreadable, tt.want, tt.unreadable)
			}
		})
	}
}

func TestCheckAdminToken(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{name: "no token starts with a warning", cfg: Config{}},
		{name: "a long token apart from the provider's", cfg: Config{AdminToken: "admin-0123456789abcdef", ProviderToken: "provider-0123456789"}},
		{name: "an unreadable file", cfg: Config{AdminTokenUnreadable: true}, wantErr: true},
		{name: "a short token", cfg: Config{AdminToken: "0123456789abcde"}, wantErr: true},
		{name: "the provider's token", cfg: Config{AdminToken: "shared-0123456789abc", ProviderToken: "shared-0123456789abc"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkAdminToken(tt.cfg); (err != nil) != tt.wantErr {
				t.Errorf("checkAdminToken() = %v, want error %v", err, tt.wantErr)
			}
		})
	}
}

func TestDiscoveryCandidatesFollowTheLocalSetting(t *testing.T) {
	all := TraefikDiscoveryAddresses()
	if got := discoveryCandidates(true); len(got) != len(all) {
		t.Fatalf("with local data sources allowed every address should be tried, got %v", got)
	}
	for _, address := range discoveryCandidates(false) {
		if strings.Contains(address, "localhost") || strings.Contains(address, "127.0.0.1") {
			t.Errorf("%s is tried though local data sources are not allowed", address)
		}
	}
}

func TestPreviousMTLSKeyPassphrase(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "previous")
	if err := os.WriteFile(good, []byte("old from the file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "none set"},
		{name: "from the environment", env: map[string]string{"MTLS_CA_KEY_PASSPHRASE_PREVIOUS": "old"}, want: "old"},
		{name: "the file wins", env: map[string]string{"MTLS_CA_KEY_PASSPHRASE_PREVIOUS": "old", "MTLS_CA_KEY_PASSPHRASE_PREVIOUS_FILE": good}, want: "old from the file"},
		{name: "a missing file", env: map[string]string{"MTLS_CA_KEY_PASSPHRASE_PREVIOUS": "old", "MTLS_CA_KEY_PASSPHRASE_PREVIOUS_FILE": filepath.Join(dir, "missing")}},
		{name: "an empty file", env: map[string]string{"MTLS_CA_KEY_PASSPHRASE_PREVIOUS_FILE": empty}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := LoadConfig(func(key string) (string, bool) {
				v, ok := tt.env[key]
				return v, ok
			}, false)
			if string(cfg.MTLSKeyPassphrasePrevious) != tt.want {
				t.Errorf("previous passphrase = %q, want %q", cfg.MTLSKeyPassphrasePrevious, tt.want)
			}
		})
	}
}

func TestListenAddrDefaultsToThisMachine(t *testing.T) {
	lookup := func(env map[string]string) func(string) (string, bool) {
		return func(key string) (string, bool) { v, ok := env[key]; return v, ok }
	}
	if got := LoadConfig(lookup(nil), false).ListenAddr; got != "127.0.0.1" {
		t.Errorf("ListenAddr with LISTEN_ADDR unset = %q, want 127.0.0.1", got)
	}
	if got := LoadConfig(lookup(map[string]string{"LISTEN_ADDR": " 0.0.0.0 "}), false).ListenAddr; got != "0.0.0.0" {
		t.Errorf("ListenAddr = %q, want 0.0.0.0", got)
	}
}
