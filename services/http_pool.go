package services

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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
		Proxy:                 guardedProxy(http.ProxyFromEnvironment),
		DialContext:           guardedDialContext,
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

// allowLocalTargets is whether this service may connect to a loopback,
// link-local, unspecified or metadata address. It starts true so a client made
// before startup has decided, a test's included, behaves as it always did;
// Run sets it from ALLOW_LOCAL_DATA_SOURCES before any data source is called.
var allowLocalTargets atomic.Bool

// proxyHosts are the host:port of the proxies named in the environment. A
// connection to one of them is a connection to the proxy, which the operator
// chose, not to the target, so it is not checked: a proxy on this host is an
// ordinary setup.
var proxyHosts atomic.Pointer[map[string]struct{}]

func init() {
	allowLocalTargets.Store(true)
}

// SetAllowLocalTargets decides whether connections to loopback, link-local,
// unspecified and metadata addresses are allowed. When they are not, the
// check runs on the address actually dialled, after DNS has answered, so a
// name that resolved to a public address when it was saved and to 127.0.0.1
// now is refused at the moment it would be used, and so is a redirect to one.
func SetAllowLocalTargets(allow bool) {
	hosts := map[string]struct{}{}
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		raw := strings.TrimSpace(os.Getenv(name))
		if raw == "" {
			continue
		}
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			port := u.Port()
			if port == "" {
				port = defaultProxyPort(u.Scheme)
			}
			hosts[net.JoinHostPort(strings.ToLower(u.Hostname()), port)] = struct{}{}
		}
	}
	proxyHosts.Store(&hosts)
	allowLocalTargets.Store(allow)
}

// defaultProxyPort is the port Go's transport dials for a proxy URL that
// names none.
func defaultProxyPort(scheme string) string {
	switch strings.ToLower(scheme) {
	case "https":
		return "443"
	case "socks5", "socks5h":
		return "1080"
	default:
		return "80"
	}
}

// errLocalTarget is returned when a connection to a local address is refused.
var errLocalTarget = errors.New("the connection was refused: loopback, link-local and metadata addresses are not allowed unless ALLOW_LOCAL_DATA_SOURCES=true")

// baseDialer is the dialer every client of this service uses.
var baseDialer = &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}

// checkedDialer is baseDialer with the local-address check applied to the
// address each connection is about to be made to.
var checkedDialer = &net.Dialer{
	Timeout:   30 * time.Second,
	KeepAlive: 30 * time.Second,
	Control: func(_, address string, _ syscall.RawConn) error {
		return checkDialAddress(address)
	},
}

// checkDialAddress refuses an address that is local, unless local targets are
// allowed. address is host:port with the host already an IP.
func checkDialAddress(address string) error {
	if allowLocalTargets.Load() {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	ip := parseIP(host)
	if ip == nil || util.IsLocalAddress(ip) {
		return fmt.Errorf("%w (%s)", errLocalTarget, address)
	}
	return nil
}

// parseIP reads an IP address, an IPv6 one with a zone included, and drops
// the zone, so fd00::1%eth0 is judged as fd00::1 and fe80::1%eth0 is still
// link-local. It returns nil for anything that is not an address.
func parseIP(host string) net.IP {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return nil
	}
	return net.IP(addr.Unmap().WithZone("").AsSlice())
}

// guardedProxy wraps the transport's choice of proxy. A request sent through
// a proxy is dialled to the proxy, not to its destination, so the dial-time
// check never sees where it is going. When local targets are not allowed,
// the destination is checked here instead, before anything is sent: an
// address as it is, and a name by what it resolves to on this host. A name
// this host cannot resolve is left to the proxy, which may know names this
// host does not.
func guardedProxy(next func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		proxy, err := next(req)
		if err != nil || proxy == nil || allowLocalTargets.Load() {
			return proxy, err
		}
		if err := checkProxiedDestination(req.Context(), req.URL.Hostname()); err != nil {
			return nil, err
		}
		return proxy, nil
	}
}

// lookupIP resolves a name for checkProxiedDestination.
var lookupIP = net.DefaultResolver.LookupIPAddr

// checkProxiedDestination refuses a proxied request whose host is, or
// resolves to, a local address.
func checkProxiedDestination(ctx context.Context, host string) error {
	if ip := parseIP(host); ip != nil {
		if util.IsLocalAddress(ip) {
			return fmt.Errorf("%w (%s, through a proxy)", errLocalTarget, host)
		}
		return nil
	}
	// A name this host cannot resolve gives no addresses and is left to the
	// proxy.
	addrs, _ := lookupIP(ctx, host)
	for _, addr := range addrs {
		if util.IsLocalAddress(addr.IP) {
			return fmt.Errorf("%w (%s resolves to %s, through a proxy)", errLocalTarget, host, addr.IP)
		}
	}
	return nil
}

// guardedDialContext dials a connection for an HTTP client of this service:
// unchecked to a configured proxy, checked to anywhere else.
func guardedDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if allowLocalTargets.Load() || isProxyAddress(address) {
		return baseDialer.DialContext(ctx, network, address)
	}
	return checkedDialer.DialContext(ctx, network, address)
}

// isProxyAddress reports whether address is one of the configured proxies.
func isProxyAddress(address string) bool {
	hosts := proxyHosts.Load()
	if hosts == nil {
		return false
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	_, ok := (*hosts)[net.JoinHostPort(strings.ToLower(host), port)]
	return ok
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
