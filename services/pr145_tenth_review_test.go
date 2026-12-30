package services

import (
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestEveryBuiltInMiddlewareIsKnown covers Traefik v3.8's own middlewares,
// encodedCharacters among them, which call no backend of their own, apart
// from ForwardAuth and Tap, which do.
func TestEveryBuiltInMiddlewareIsKnown(t *testing.T) {
	for _, kind := range []string{"encodedcharacters", "headers", "ratelimit"} {
		if callsOwnBackend(kind, false) {
			t.Errorf("callsOwnBackend(%q) = true, want a built-in", kind)
		}
	}
	for _, kind := range []string{"forwardauth", "tap", "crowdsec"} {
		if !callsOwnBackend(kind, false) {
			t.Errorf("callsOwnBackend(%q) = false, want its backend unchecked", kind)
		}
	}
}

// TestThePluginFetcherUsesTheSourcesClient checks skip_tls_verify picks the
// client that does not check the certificate, as other readers do.
func TestThePluginFetcherUsesTheSourcesClient(t *testing.T) {
	skip := models.DataSourceConfig{Type: models.TraefikAPI, URL: "https://traefik.example.test", SkipTLSVerify: true}
	if got := NewPluginFetcher(skip).httpClient; got != ClientFor(skip) || got == GetHTTPClient() {
		t.Error("a source with skip_tls_verify does not get the client that skips verification")
	}
	check := models.DataSourceConfig{Type: models.TraefikAPI, URL: "https://traefik.example.test"}
	if NewPluginFetcher(check).httpClient != GetHTTPClient() {
		t.Error("a source that checks certificates does not get the shared client")
	}
}
