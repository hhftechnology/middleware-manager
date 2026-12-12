package util

import (
	"strings"
	"testing"
)

func TestTraefikObjectName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"already valid", "rate-limit", "rate-limit"},
		{"hex id", "9f8c1d2e3a4b5c6d", "9f8c1d2e3a4b5c6d"},
		{"display name with spaces", "Allow List", "Allow-List"},
		{"display name with punctuation", "Allow List (internal)", "Allow-List-internal"},
		{"collapses runs", "Secure   Headers!!!v2", "Secure-Headers-v2"},
		{"keeps dots and underscores", "headers.standard_v2", "headers.standard_v2"},
		{"trims the edges", "  -Rate Limit-  ", "Rate-Limit"},
		{"keeps a provider suffix", "chain-internal@file", "chain-internal@file"},
		{"sanitises both sides of the suffix", "My Chain@my file", "My-Chain@my-file"},
		{"drops an unusable provider suffix", "my-chain@!!", "my-chain"},
		{"non-ascii letters are not in the permitted set", "café-auth", "caf-auth"},
		{"nothing usable", "!!! ???", ""},
		{"empty", "", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := TraefikObjectName(tc.in); got != tc.want {
				t.Errorf("TraefikObjectName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestTraefikObjectNameIsIdempotent holds the property the callers rely on: a
// name that has already been through the sanitiser is left alone, so a config
// rendered twice does not drift.
func TestTraefikObjectNameIsIdempotent(t *testing.T) {
	inputs := []string{
		"Allow List", "rate-limit", "chain-internal@file", "a.b_c-d", "9f8c1d2e", "Mixed Case @ Provider",
	}
	for _, in := range inputs {
		once := TraefikObjectName(in)
		if twice := TraefikObjectName(once); twice != once {
			t.Errorf("TraefikObjectName(%q) = %q, but applying it again gives %q", in, once, twice)
		}
	}
}

// permittedNameCharacters is written out here rather than taken from the code
// under test, so a change to what the sanitiser allows shows up as a failure.
const permittedNameCharacters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._-"

// FuzzMiddlewareNameSanitise checks the promises TraefikObjectName makes for
// any input: the result uses only characters Traefik resolves, holds at most
// one provider separator, has no hyphen at either edge of a segment, and is
// already in its own final form.
func FuzzMiddlewareNameSanitise(f *testing.F) {
	for _, seed := range []string{
		"rate-limit", "Allow List (internal)", "  -Rate Limit-  ", "chain-internal@file",
		"My Chain@my file", "my-chain@!!", "café-auth", "!!! ???", "", "a@b@c", "@file", "a--b",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, id string) {
		got := TraefikObjectName(id)
		if again := TraefikObjectName(got); again != got {
			t.Fatalf("TraefikObjectName(%q) = %q, which changes again to %q", id, got, again)
		}
		if strings.Count(got, "@") > 1 {
			t.Fatalf("TraefikObjectName(%q) = %q has more than one @", id, got)
		}
		for _, segment := range strings.Split(got, "@") {
			if got != "" && segment == "" {
				t.Fatalf("TraefikObjectName(%q) = %q has an empty segment", id, got)
			}
			if strings.HasPrefix(segment, "-") || strings.HasSuffix(segment, "-") {
				t.Fatalf("TraefikObjectName(%q) = %q has a segment edged with a hyphen", id, got)
			}
			if strings.Trim(segment, permittedNameCharacters) != "" {
				t.Fatalf("TraefikObjectName(%q) = %q holds a character outside [A-Za-z0-9._-]", id, got)
			}
		}
	})
}
