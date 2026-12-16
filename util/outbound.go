package util

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// Errors a data-source URL can be rejected with. Each is a sentinel so a
// caller can tell an operator mistake from a blocked target.
var (
	ErrURLUnparsable  = errors.New("the address could not be read as a URL")
	ErrURLScheme      = errors.New("only http and https addresses are allowed")
	ErrURLNoHost      = errors.New("the address names no host")
	ErrURLCredentials = errors.New("credentials in the address are not accepted; configure them as basic auth or a bearer token")
	ErrURLLocalTarget = errors.New("loopback, link-local and metadata addresses are not allowed")
)

// metadataHosts are the names cloud providers answer instance credentials on.
// They resolve to a link-local address, which is blocked anyway, but a name is
// blocked by name as well so the refusal does not depend on what DNS says at
// the moment the check runs.
var metadataHosts = map[string]struct{}{
	"metadata":                 {},
	"metadata.google.internal": {},
	"metadata.goog":            {},
	"instance-data":            {},
}

// ValidateOutboundURL checks an address this service has been asked to call.
//
// There is no authentication in front of the API (see SECURITY.md), so a URL
// arriving in a request body is attacker-controllable, and the service will
// then issue requests to it from inside the network it runs in. The checks
// here are what stops that from becoming a way to reach the host's own
// services or a cloud provider's instance-credentials endpoint.
//
// Private ranges stay allowed: a data source is normally another container on
// the same network, and 10.0.0.0/8 or a Docker network address is the ordinary
// case rather than the suspicious one. Loopback and link-local are refused
// unless allowLocal says the operator has opted in, which is what a
// deployment on the host network needs.
//
// A name is resolved and every address it answers with is checked. This is not
// proof against a name that resolves differently a moment later; it is the
// check that catches a URL pointing somewhere it should not, which is what a
// request body can do.
func ValidateOutboundURL(raw string, allowLocal bool) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrURLUnparsable, err)
	}

	switch parsed.Scheme {
	case "http", "https":
	default:
		return fmt.Errorf("%w: %q", ErrURLScheme, parsed.Scheme)
	}

	if parsed.User != nil {
		return ErrURLCredentials
	}

	host := parsed.Hostname()
	if host == "" {
		return ErrURLNoHost
	}

	if _, blocked := metadataHosts[strings.ToLower(host)]; blocked && !allowLocal {
		return fmt.Errorf("%w: %q", ErrURLLocalTarget, host)
	}

	if ip := net.ParseIP(host); ip != nil {
		if !allowLocal && isLocalAddress(ip) {
			return fmt.Errorf("%w: %s", ErrURLLocalTarget, ip)
		}
		return nil
	}

	if allowLocal {
		return nil
	}

	// A name that does not resolve is accepted, so the lookup error is not
	// read: there is nothing to check against. A data source is usually
	// another container, and it is ordinary for it to be down, renamed or not
	// started yet when its address is configured; refusing the address then
	// would make the service unconfigurable exactly when the operator is
	// trying to fix it. It is not a way around the check either: a name an
	// attacker controls does resolve, and then every address it answers with
	// is checked below.
	addresses, _ := net.LookupIP(host)
	for _, ip := range addresses {
		if isLocalAddress(ip) {
			return fmt.Errorf("%w: %q resolves to %s", ErrURLLocalTarget, host, ip)
		}
	}
	return nil
}

// isLocalAddress reports whether an address names this machine, its link, or a
// cloud provider's metadata service.
func isLocalAddress(ip net.IP) bool {
	switch {
	case ip.IsLoopback():
		return true
	case ip.IsUnspecified():
		// 0.0.0.0 and :: reach a local listener on most stacks.
		return true
	case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast():
		// Covers 169.254.169.254, where AWS, Azure and GCP answer with
		// credentials for the instance this container runs on.
		return true
	case ip.IsInterfaceLocalMulticast():
		return true
	default:
		return false
	}
}

// ErrCredentialsOverHTTP refuses a data source that would send its basic
// auth or bearer token in clear text across a network this service does not
// own.
var ErrCredentialsOverHTTP = errors.New("credentials are sent only over https, or over http to a container name or a private address; use an https address or remove the credentials")

// CredentialsSafeOver reports whether a request to u may carry a data
// source's credentials. https always may. Plain http may only when the host
// is on this machine or its private network: a container or service name
// with no dot, localhost, or a loopback or private address. Anywhere else a
// password or token over http can be read on the way.
func CredentialsSafeOver(u *url.URL) bool {
	if u == nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return true
	case "http":
	default:
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	// netip reads an IPv6 address with a zone too, which net.ParseIP does
	// not, so a zoned public address is not mistaken for a name with no dot.
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		return addr.IsLoopback() || addr.IsPrivate()
	}
	if strings.Contains(host, ":") {
		return false // an address that could not be read
	}
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || !strings.Contains(host, ".")
}

// CheckCredentialTransport refuses an address that would carry credentials
// in clear text, as CredentialsSafeOver decides. An address with no
// credentials to send is not checked.
//
// An empty address is not checked either: nothing is sent to it, and a data
// source without one uses the address given at start, without credentials.
func CheckCredentialTransport(raw string, hasCredentials bool) error {
	if !hasCredentials || strings.TrimSpace(raw) == "" {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrURLUnparsable, err)
	}
	if !CredentialsSafeOver(u) {
		return ErrCredentialsOverHTTP
	}
	return nil
}
