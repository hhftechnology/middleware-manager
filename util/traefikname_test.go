package util

import "testing"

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
