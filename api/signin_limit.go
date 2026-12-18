package api

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
)

// The failure limiter holds back an address that keeps sending wrong admin
// tokens. failedSignInDelay slows each wrong guess, but only per request:
// guesses sent side by side are not slowed at all. The limiter counts them
// per address, so after freeFailures in a row each further one makes the
// address wait, twice as long each time up to maxFailureBackoff.
const (
	freeFailures      = 5
	firstBackoff      = time.Second
	maxFailureBackoff = time.Minute
	// failureMemory is how long an address's failures are remembered after
	// its last one.
	failureMemory = 15 * time.Minute
	// maxTrackedAddresses caps the memory the limiter can be made to use.
	// Past it, addresses whose failures have aged out are dropped first,
	// then the ones least recently seen.
	maxTrackedAddresses = 4096
)

type failureRecord struct {
	count        int
	last         time.Time
	blockedUntil time.Time
}

type failureLimiter struct {
	mu      sync.Mutex
	now     func() time.Time
	records map[string]*failureRecord
}

func newFailureLimiter(now func() time.Time) *failureLimiter {
	return &failureLimiter{now: now, records: map[string]*failureRecord{}}
}

// TrustedProxies are the reverse proxies whose X-Forwarded-For header is
// believed. Every client of a proxy reaches this service from the proxy's
// address, so without this each would share one failure count.
type TrustedProxies []netip.Prefix

// ParseTrustedProxies reads a comma-separated list of addresses and CIDR
// ranges. It returns the entries it understood and the ones it did not.
func ParseTrustedProxies(list string) (TrustedProxies, []string) {
	var proxies TrustedProxies
	var bad []string
	for _, entry := range strings.Split(list, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			// Addresses are compared unmapped, so an IPv4-mapped range such
			// as ::ffff:10.0.0.0/104 is kept as the IPv4 range it names.
			if addr := prefix.Addr(); addr.Is4In6() && prefix.Bits() >= 96 {
				prefix = netip.PrefixFrom(addr.Unmap(), prefix.Bits()-96)
			}
			proxies = append(proxies, prefix.Masked())
			continue
		}
		if addr, err := netip.ParseAddr(entry); err == nil {
			addr = addr.Unmap().WithZone("")
			proxies = append(proxies, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		bad = append(bad, entry)
	}
	return proxies, bad
}

func (p TrustedProxies) trusts(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	for _, prefix := range p {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// parseHop reads one address: a bare IP, or an IP with a port.
func parseHop(value string) (netip.Addr, bool) {
	value = strings.TrimSpace(value)
	if addr, err := netip.ParseAddr(value); err == nil {
		return addr.Unmap(), true
	}
	if host, _, err := net.SplitHostPort(value); err == nil {
		if addr, err := netip.ParseAddr(host); err == nil {
			return addr.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

// address is the client a request came from. A forwarded header is read only
// when the connection comes from a trusted proxy, and then only from the
// right: each trusted proxy appends the address it was reached from, so the
// first entry from the right that is not a trusted proxy is the client. What
// lies further left was sent by the client itself and is ignored, so one
// client cannot spread its guesses over addresses it makes up.
func (p TrustedProxies) address(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, ok := parseHop(host)
	if !ok || len(p) == 0 || !p.trusts(peer) {
		return host
	}
	var hops []string
	for _, value := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(value, ",")...)
	}
	nearest := peer
	for i := len(hops) - 1; i >= 0; i-- {
		hop, ok := parseHop(hops[i])
		if !ok {
			// A trusted proxy wrote something that is not an address, so
			// nothing further left can be believed.
			break
		}
		if !p.trusts(hop) {
			return hop.WithZone("").String()
		}
		nearest = hop
	}
	return nearest.WithZone("").String()
}

// wait returns how long the address must still wait before it may try again.
func (l *failureLimiter) wait(address string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	record, ok := l.records[address]
	if !ok {
		return 0
	}
	if left := record.blockedUntil.Sub(l.now()); left > 0 {
		return left
	}
	return 0
}

// fail records a wrong token from the address.
func (l *failureLimiter) fail(address string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	record, ok := l.records[address]
	if ok && now.Sub(record.last) > failureMemory {
		record.count = 0
	}
	if !ok {
		if len(l.records) >= maxTrackedAddresses {
			l.pruneLocked(now)
		}
		record = &failureRecord{}
		l.records[address] = record
	}
	record.count++
	record.last = now
	if record.count > freeFailures {
		backoff := maxFailureBackoff
		if shift := record.count - freeFailures - 1; shift < 6 {
			backoff = min(firstBackoff<<shift, maxFailureBackoff)
		}
		record.blockedUntil = now.Add(backoff)
	}
}

// succeed forgets the address's failures once it signs in.
func (l *failureLimiter) succeed(address string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.records, address)
}

// pruneLocked drops the addresses whose failures have aged out, and, if that
// is not enough, the one seen least recently. The caller holds l.mu.
func (l *failureLimiter) pruneLocked(now time.Time) {
	var oldest string
	var oldestAt time.Time
	for address, record := range l.records {
		if now.Sub(record.last) > failureMemory {
			delete(l.records, address)
			continue
		}
		if oldest == "" || record.last.Before(oldestAt) {
			oldest, oldestAt = address, record.last
		}
	}
	if len(l.records) >= maxTrackedAddresses {
		delete(l.records, oldest)
	}
}

// refuseWhileWaiting answers 429 when the request's address must still wait,
// and reports whether it did.
func (l *failureLimiter) refuseWhileWaiting(w http.ResponseWriter, r *http.Request, address string) bool {
	left := l.wait(address)
	if left <= 0 {
		return false
	}
	seconds := int(left.Round(time.Second) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	apierrors.RespondMessage(w, r, apierrors.CodeTooManyRequests,
		"Too many wrong admin tokens from this address. Wait "+strconv.Itoa(seconds)+" seconds and try again.", nil)
	return true
}
