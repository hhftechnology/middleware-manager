package models

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestPublicDropsSecrets holds the write-only rule: the API shape says whether
// a secret is stored, never what it is.
func TestPublicDropsSecrets(t *testing.T) {
	t.Run("a stored password is reported but not returned", func(t *testing.T) {
		dc := DataSourceConfig{Type: PangolinAPI, URL: "https://pangolin.example.com/api/v1"}
		dc.BasicAuth.Username = "admin"
		dc.BasicAuth.Password = "secret123"
		dc.BearerToken = "tok_live_abcdef"

		public := dc.Public()

		encoded, err := json.Marshal(public)
		if err != nil {
			t.Fatalf("marshal public config: %v", err)
		}
		for _, secret := range []string{"secret123", "tok_live_abcdef"} {
			if strings.Contains(string(encoded), secret) {
				t.Errorf("the public shape carries the secret %q: %s", secret, encoded)
			}
		}
		if !public.BasicAuth.PasswordSet {
			t.Error("password_set = false, want true when a password is stored")
		}
		if !public.BearerTokenSet {
			t.Error("bearer_token_set = false, want true when a token is stored")
		}
		if public.BasicAuth.Username != "admin" {
			t.Errorf("username = %q, want it kept", public.BasicAuth.Username)
		}
		if public.URL != "https://pangolin.example.com/api/v1" {
			t.Errorf("url = %q, want it kept", public.URL)
		}
	})

	t.Run("no secrets stored", func(t *testing.T) {
		public := DataSourceConfig{Type: TraefikAPI, URL: "http://traefik:8080"}.Public()
		if public.BasicAuth.PasswordSet || public.BearerTokenSet {
			t.Errorf("public = %#v, want both flags false", public)
		}
	})

	t.Run("credentials written into the url are redacted", func(t *testing.T) {
		public := DataSourceConfig{URL: "https://admin:hunter2@pangolin.example.com/api/v1"}.Public()
		if strings.Contains(public.URL, "hunter2") {
			t.Errorf("url = %q, want the password out of it", public.URL)
		}
		if !strings.Contains(public.URL, "pangolin.example.com") {
			t.Errorf("url = %q, want the host kept", public.URL)
		}
	})

	t.Run("an unparsable url is not echoed", func(t *testing.T) {
		if got := RedactURLCredentials("http://[::1"); got == "http://[::1" {
			t.Errorf("RedactURLCredentials(%q) returned it unchanged", got)
		}
		if got := RedactURLCredentials(""); got != "" {
			t.Errorf("RedactURLCredentials(\"\") = %q, want empty", got)
		}
	})
}

// TestPublicDataSources covers the whole-set helper the API uses.
func TestPublicDataSources(t *testing.T) {
	pangolin := DataSourceConfig{Type: PangolinAPI, URL: "http://pangolin:3001"}
	pangolin.BearerToken = "zzsecretzz"
	sources := map[string]DataSourceConfig{
		"pangolin": pangolin,
		"traefik":  {Type: TraefikAPI, URL: "http://traefik:8080"},
	}

	public := PublicDataSources(sources)
	if len(public) != len(sources) {
		t.Fatalf("PublicDataSources returned %d entries, want %d", len(public), len(sources))
	}
	if !public["pangolin"].BearerTokenSet {
		t.Error("pangolin bearer_token_set = false, want true")
	}
	if public["traefik"].BearerTokenSet {
		t.Error("traefik bearer_token_set = true, want false")
	}

	encoded, err := json.Marshal(public)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), "zzsecretzz") {
		t.Errorf("the encoded set carries a token: %s", encoded)
	}
}

func TestJoinTLSDomains(t *testing.T) {
	tests := []struct {
		name     string
		domains  []TraefikTLSDomain
		expected string
	}{
		{
			name:     "single domain",
			domains:  []TraefikTLSDomain{{Main: "example.com"}},
			expected: "example.com",
		},
		{
			name:     "domain with SANs",
			domains:  []TraefikTLSDomain{{Main: "example.com", Sans: []string{"www.example.com", "api.example.com"}}},
			expected: "example.com,www.example.com,api.example.com",
		},
		{
			name: "multiple domains",
			domains: []TraefikTLSDomain{
				{Main: "a.com"},
				{Main: "b.com"},
			},
			expected: "a.com,b.com",
		},
		{
			name:     "empty slice",
			domains:  []TraefikTLSDomain{},
			expected: "",
		},
		{
			name:     "domain with empty Main",
			domains:  []TraefikTLSDomain{{Main: "", Sans: []string{"alt.com"}}},
			expected: "alt.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := JoinTLSDomains(tt.domains)
			if got != tt.expected {
				t.Errorf("JoinTLSDomains() = %q, want %q", got, tt.expected)
			}
		})
	}
}
