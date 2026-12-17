package api

import (
	"net"
	"net/http"
	"strconv"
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

// clientAddress is the address a request came from. Forwarded headers are
// not read: anyone can set them, so trusting them would let one client
// spread its guesses over as many addresses as it likes.
func clientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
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
func (l *failureLimiter) refuseWhileWaiting(w http.ResponseWriter, r *http.Request) bool {
	left := l.wait(clientAddress(r))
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
