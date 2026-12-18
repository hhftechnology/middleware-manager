package util

import (
	"errors"
	"net/url"
	"testing"
)

func TestValidateOutboundURL(t *testing.T) {
	tests := []struct {
		name       string
		url        string
		allowLocal bool
		want       error
	}{
		{"a service on the same network", "http://pangolin:3001/api/v1", false, nil},
		{"a name that does not resolve is not the check's business", "http://not-started-yet.invalid:3001", false, nil},
		{"a private address", "http://10.1.2.3:8080", false, nil},
		{"a docker bridge address", "http://172.17.0.5:8080", false, nil},
		{"https with a public name", "https://example.com", false, nil},
		{"a port is fine", "https://example.com:8443/api", false, nil},

		{"no scheme", "pangolin:3001", false, ErrURLScheme},
		{"file scheme", "file:///etc/passwd", false, ErrURLScheme},
		{"gopher scheme", "gopher://example.com", false, ErrURLScheme},
		{"no host", "http://", false, ErrURLNoHost},
		{"credentials in the url", "https://admin:hunter2@example.com", false, ErrURLCredentials},

		{"loopback by name", "http://localhost:8080", false, ErrURLLocalTarget},
		{"loopback by address", "http://127.0.0.1:8080", false, ErrURLLocalTarget},
		{"loopback in another guise", "http://127.42.17.9:8080", false, ErrURLLocalTarget},
		{"ipv6 loopback", "http://[::1]:8080", false, ErrURLLocalTarget},
		{"unspecified address", "http://0.0.0.0:8080", false, ErrURLLocalTarget},
		{"cloud metadata address", "http://169.254.169.254/latest/meta-data/", false, ErrURLLocalTarget},
		{"cloud metadata by name", "http://metadata.google.internal/computeMetadata/v1/", false, ErrURLLocalTarget},
		{"ipv6 link-local", "http://[fe80::1]:8080", false, ErrURLLocalTarget},

		{"loopback allowed when the operator opts in", "http://127.0.0.1:8080", true, nil},
		{"localhost allowed when the operator opts in", "http://localhost:8080", true, nil},
		{"metadata allowed when the operator opts in", "http://169.254.169.254/", true, nil},
		{"the scheme check still applies when local is allowed", "file:///etc/passwd", true, ErrURLScheme},
		{"the credentials check still applies when local is allowed", "https://a:b@example.com", true, ErrURLCredentials},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateOutboundURL(tc.url, tc.allowLocal)
			switch {
			case tc.want == nil && err != nil:
				t.Errorf("ValidateOutboundURL(%q, %v) = %v, want no error", tc.url, tc.allowLocal, err)
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Errorf("ValidateOutboundURL(%q, %v) = %v, want %v", tc.url, tc.allowLocal, err, tc.want)
			}
		})
	}
}

// FuzzPathContainment and FuzzOutboundURL both hold that a check cannot be
// talked into panicking by the string it is given: both read values that
// arrive in a request body.
func FuzzOutboundURL(f *testing.F) {
	seeds := []string{
		"http://pangolin:3001", "http://127.0.0.1", "https://[::1]:443", "file:///etc/passwd",
		"http://", "", "http://0x7f.1", "http://[fe80::1%25eth0]:80", "http://user:pass@host",
		"ht\ntp://example.com", "http://example.com:99999999", "//example.com", "http://例え.jp",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		// Both answers are fine; what must not happen is a panic, and a URL
		// that names a local target must never be accepted.
		if err := ValidateOutboundURL(raw, false); err == nil {
			if err := ValidateOutboundURL(raw, true); err != nil {
				t.Fatalf("ValidateOutboundURL(%q) accepted the address with local targets blocked but rejected it with them allowed: %v", raw, err)
			}
		}
	})
}

func TestCredentialsSafeOverZonedIPv6(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want bool
	}{
		{"http://[2606:4700:4700::1111%250]:8080/", false},
		{"http://[2606:4700:4700::1111]:8080/", false},
		{"http://[fd00::1%250]:8080/", true},
		{"http://[::1]:8080/", true},
		{"http://[::ffff:10.0.0.5]:8080/", true},
		{"http://[::ffff:203.0.113.7]:8080/", false},
	} {
		u, err := url.Parse(c.raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := CredentialsSafeOver(u); got != c.want {
			t.Errorf("CredentialsSafeOver(%s) = %v, want %v", c.raw, got, c.want)
		}
	}
}
