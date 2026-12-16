package services

import (
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// maxUpstreamResponse caps a response this service reads from Pangolin,
// Traefik or the plugin catalogue before parsing it.
//
// The caps used to be written at each read and had drifted to three different
// values, the largest of which was 50 MiB — a body that size is parsed into
// memory several times over by the time it is a configuration. Ten megabytes
// is far more than any of these endpoints returns; a response that exceeds it
// is reported as too large rather than silently truncated, because a truncated
// body is reported as a parse error, which sends a reader looking for a syntax
// mistake in a document that was never delivered whole.
const maxUpstreamResponse = 10 << 20

var (
	defaultHTTPClient *http.Client
	httpClientOnce    sync.Once

	insecureHTTPClient *http.Client
	insecureClientOnce sync.Once
)

// HTTPClientConfig contains configuration for the HTTP client pool
type HTTPClientConfig struct {
	Timeout             time.Duration
	MaxIdleConns        int
	MaxIdleConnsPerHost int
	IdleConnTimeout     time.Duration
	DisableKeepAlives   bool
}

// DefaultHTTPClientConfig returns the default HTTP client configuration
func DefaultHTTPClientConfig() HTTPClientConfig {
	return HTTPClientConfig{
		Timeout:             10 * time.Second,
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     90 * time.Second,
		DisableKeepAlives:   false,
	}
}

// GetHTTPClient returns the shared HTTP client instance
// This client is configured for optimal connection pooling
func GetHTTPClient() *http.Client {
	httpClientOnce.Do(func() {
		config := DefaultHTTPClientConfig()
		defaultHTTPClient = NewHTTPClient(config)
	})
	return defaultHTTPClient
}

// NewHTTPClient creates a new HTTP client with the given configuration
func NewHTTPClient(config HTTPClientConfig) *http.Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          config.MaxIdleConns,
		MaxIdleConnsPerHost:   config.MaxIdleConnsPerHost,
		IdleConnTimeout:       config.IdleConnTimeout,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DisableKeepAlives:     config.DisableKeepAlives,
		ForceAttemptHTTP2:     true,
	}

	return &http.Client{
		Transport:     transport,
		Timeout:       config.Timeout,
		CheckRedirect: credentialRedirectPolicy,
	}
}

// maxRedirects is Go's own default limit, kept when the policy is set.
const maxRedirects = 10

// credentialRedirectPolicy refuses a redirect that would carry credentials
// somewhere they are not sent in the first place: Go forwards Authorization
// to the same host even when the redirect drops from https to http.
func credentialRedirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	if req.Header.Get("Authorization") != "" && !util.CredentialsSafeOver(req.URL) {
		return fmt.Errorf("the redirect to %s was not followed: credentials are not sent over plain http to it", req.URL.Hostname())
	}
	return nil
}

// HTTPClientWithTimeout returns a client with custom timeout
// Note: This reuses the transport from the shared client for connection pooling
func HTTPClientWithTimeout(timeout time.Duration) *http.Client {
	client := GetHTTPClient()
	return &http.Client{
		Transport:     client.Transport,
		Timeout:       timeout,
		CheckRedirect: client.CheckRedirect,
	}
}

// ClientFor returns the client to use for a data source.
//
// It exists because skip_tls_verify was honoured by one fetcher and ignored by
// the others: the Traefik fetcher built its own client from the setting while
// the Pangolin and service fetchers used the shared one, so the same source
// was verified or not depending on which part of this service was talking to
// it. Both answers are now decided here, once.
func ClientFor(config models.DataSourceConfig) *http.Client {
	if !config.SkipTLSVerify {
		return GetHTTPClient()
	}

	insecureClientOnce.Do(func() {
		client := NewHTTPClient(DefaultHTTPClientConfig())
		if transport, ok := client.Transport.(*http.Transport); ok {
			// The operator asked for this, per data source, and it is the only
			// way to reach an upstream with a self-signed certificate.
			transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // #nosec G402 -- opt-in per data source
		}
		insecureHTTPClient = client
		slog.Warn("certificate verification is disabled for data sources that set skip_tls_verify")
	})
	return insecureHTTPClient
}

// readUpstreamBody reads a response body that is about to be parsed, up to
// maxUpstreamResponse, and reports a body that exceeds it.
func readUpstreamBody(body io.Reader) ([]byte, error) {
	// One byte past the cap, so a body exactly at the cap is accepted and
	// anything larger is known to be larger rather than assumed.
	data, err := io.ReadAll(io.LimitReader(body, maxUpstreamResponse+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read the response: %w", err)
	}
	if len(data) > maxUpstreamResponse {
		return nil, fmt.Errorf("the response is larger than the %d byte limit this service reads", maxUpstreamResponse)
	}
	return data, nil
}
