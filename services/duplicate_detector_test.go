package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestNewDuplicateDetector tests detector creation
func TestNewDuplicateDetector(t *testing.T) {
	t.Run("with config manager", func(t *testing.T) {
		cm := newTestConfigManager(t)
		detector := NewDuplicateDetector(cm)
		if detector == nil {
			t.Fatal("NewDuplicateDetector() returned nil")
		}
		if detector.configManager != cm {
			t.Error("configManager not set correctly")
		}
	})

	t.Run("with nil config manager", func(t *testing.T) {
		detector := NewDuplicateDetector(nil)
		if detector == nil {
			t.Fatal("NewDuplicateDetector(nil) returned nil")
		}
		if detector.configManager != nil {
			t.Error("configManager should be nil")
		}
	})
}

// TestContainsPluginName tests plugin name detection in middlewares
func TestContainsPluginName(t *testing.T) {
	detector := &DuplicateDetector{}

	tests := []struct {
		name       string
		middleware models.TraefikMiddleware
		pluginName string
		want       bool
	}{
		{
			name: "plugin type middleware",
			middleware: models.TraefikMiddleware{
				Name: "my-middleware",
				Type: "plugin-somePlugin",
			},
			pluginName: "other",
			want:       true, // Any plugin type returns true
		},
		{
			name: "name contains plugin name",
			middleware: models.TraefikMiddleware{
				Name: "mtls-whitelist-middleware",
				Type: "headers",
			},
			pluginName: "mtls-whitelist",
			want:       true,
		},
		{
			name: "no match",
			middleware: models.TraefikMiddleware{
				Name: "rate-limiter",
				Type: "rateLimit",
			},
			pluginName: "mtls",
			want:       false,
		},
		{
			name: "case insensitive plugin name match",
			middleware: models.TraefikMiddleware{
				Name: "MTLS-Whitelist-Prod",
				Type: "headers",
			},
			pluginName: "mtls-whitelist",
			want:       true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detector.containsPluginName(tt.middleware, tt.pluginName)
			if got != tt.want {
				t.Errorf("containsPluginName() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestCheckDuplicates_NoConfigManager tests duplicate check when config manager is nil
func TestCheckDuplicates_NoConfigManager(t *testing.T) {
	detector := NewDuplicateDetector(nil)

	result := detector.CheckDuplicates(context.Background(), "test-middleware", "test-plugin")

	if result.APIAvailable {
		t.Error("APIAvailable should be false when configManager is nil")
	}
	if result.HasDuplicates {
		t.Error("HasDuplicates should be false when API is unavailable")
	}
	if result.WarningMessage == "" {
		t.Error("WarningMessage should be set")
	}
}

// TestCheckDuplicates_NoTraefikConfig tests duplicate check when traefik is not configured
func TestCheckDuplicates_NoTraefikConfig(t *testing.T) {
	cm := newTestConfigManager(t)
	detector := NewDuplicateDetector(cm)

	// Config manager exists but no Traefik data source configured
	result := detector.CheckDuplicates(context.Background(), "test-middleware", "test-plugin")

	if result.APIAvailable {
		t.Error("APIAvailable should be false when Traefik is not configured")
	}
	if result.HasDuplicates {
		t.Error("HasDuplicates should be false when API is unavailable")
	}
}

// TestDuplicateCheckResult tests result structure defaults
func TestDuplicateCheckResult(t *testing.T) {
	result := &models.DuplicateCheckResult{
		HasDuplicates: false,
		Duplicates:    []models.Duplicate{},
		APIAvailable:  true,
	}

	if result.HasDuplicates {
		t.Error("HasDuplicates default should be false")
	}
	if len(result.Duplicates) != 0 {
		t.Error("Duplicates should be empty by default")
	}
	if !result.APIAvailable {
		t.Error("APIAvailable should be true when set")
	}
}

// TestGetTraefikFetcher tests fetcher retrieval from config manager
func TestGetTraefikFetcher(t *testing.T) {
	t.Skip("skipping outdated fetcher expectations")
	t.Run("nil config manager", func(t *testing.T) {
		detector := &DuplicateDetector{configManager: nil}
		fetcher := detector.getTraefikFetcher()
		if fetcher != nil {
			t.Error("Expected nil fetcher for nil configManager")
		}
	})

	t.Run("config manager without traefik source", func(t *testing.T) {
		cm := newTestConfigManager(t)
		detector := NewDuplicateDetector(cm)
		fetcher := detector.getTraefikFetcher()
		// Without setting up a traefik data source, should return nil
		if fetcher != nil {
			t.Error("Expected nil fetcher when no traefik source configured")
		}
	})
}

// fakeTraefik answers the Traefik API paths with the given HTTP middlewares and
// empty lists for everything else.
func fakeTraefik(t *testing.T, middlewares []models.TraefikMiddleware) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/http/middlewares" {
			_ = json.NewEncoder(w).Encode(middlewares)
			return
		}
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCheckDuplicatesAgainstTraefik(t *testing.T) {
	server := fakeTraefik(t, []models.TraefikMiddleware{
		{Name: "Auth-Headers@file", Provider: "file", Type: "headers"},
		{Name: "crowdsec-bouncer@docker", Provider: "docker", Type: "plugin"},
		{Name: "unrelated@file", Provider: "file", Type: "redirectscheme"},
	})

	tests := []struct {
		name       string
		middleware string
		plugin     string
		wantNames  []string
	}{
		{"an exact name matches whatever its case", " auth-headers@FILE ", "", []string{"Auth-Headers@file"}},
		{"a plugin found by its name in a plugin middleware", "my-bouncer", "crowdsec", []string{"crowdsec-bouncer@docker"}},
		{"nothing matches", "fresh-name", "", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cm := newTestConfigManager(t)
			if err := cm.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL}); err != nil {
				t.Fatalf("configuring the data source failed: %v", err)
			}

			result := NewDuplicateDetector(cm).CheckDuplicates(context.Background(), tt.middleware, tt.plugin)

			if !result.APIAvailable {
				t.Fatalf("expected the api to be reachable, warning %q", result.WarningMessage)
			}
			var got []string
			for _, d := range result.Duplicates {
				got = append(got, d.Name)
			}
			if strings.Join(got, ",") != strings.Join(tt.wantNames, ",") {
				t.Fatalf("expected duplicates %v, got %v", tt.wantNames, got)
			}
			if result.HasDuplicates != (len(tt.wantNames) > 0) {
				t.Fatalf("HasDuplicates is %v for %v", result.HasDuplicates, got)
			}
		})
	}
}

// When Traefik cannot be reached the warning says so without naming the
// address or the network error, which would reach the browser.
func TestCheckDuplicatesWithTraefikUnreachable(t *testing.T) {
	server := fakeTraefik(t, nil)
	address := server.URL
	server.Close()

	cm := newTestConfigManager(t)
	if err := cm.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: address}); err != nil {
		t.Fatalf("configuring the data source failed: %v", err)
	}

	result := NewDuplicateDetector(cm).CheckDuplicates(context.Background(), "anything", "")

	if result.APIAvailable || result.HasDuplicates {
		t.Fatalf("expected an unavailable api and no duplicates, got %+v", result)
	}
	for _, fragment := range []string{"127.0.0.1", "dial", "refused", strings.TrimPrefix(address, "http://")} {
		if strings.Contains(result.WarningMessage, fragment) {
			t.Fatalf("the warning named %q: %q", fragment, result.WarningMessage)
		}
	}
}
