package services

import "testing"

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"v1.8.0", "v1.8.0", 0},
		{"v1.8.0", "v1.9.0", -1},
		{"v1.10.0", "v1.9.0", 1},
		{"1.2.3", "v1.2.3", 0},
		{"v1.2", "v1.2.0", 0},
		{"v2", "v1.99.99", 1},
		{"v0.3.9", "v0.3.10", -1},
		{"v2.0.0-beta.1", "v2.0.0", -1},
		{"v2.0.0", "v2.0.0-beta.1", 1},
		{"v2.0.0-beta.2", "v2.0.0-beta.10", -1},
		{"v2.0.0-alpha", "v2.0.0-beta", -1},
		{"v2.0.0-1", "v2.0.0-alpha", -1},
		{"v2.0.0-beta", "v2.0.0-beta.1", -1},
		{"v2.0.0-beta.1", "v2.0.0-beta", 1},
		{"v2.0.0-rc.10", "v2.0.0-rc.9", 1},
		{"v2.0.0-alpha", "v2.0.0-1", 1},
		{"v2.0.0-rc.1", "v2.0.0-rc.1", 0},
		{"v2.0.0-b", "v2.0.0-a", 1},
		{"v1.0.0+build.5", "v1.0.0", 0},
		// Unreadable versions never claim an update either way.
		{"", "v1.0.0", 0},
		{"main", "v1.0.0", 0},
		{"v1.0.0", "latest", 0},
		{"v1.0.0-", "v1.0.0", 0},
		{"v1.2.3.4", "v1.2.3", 0},
		{"v-1.0.0", "v1.0.0", 0},
		// A malformed suffix is no version, so no update either way.
		{"v1.2.2", "v1.2.3+", 0},
		{"v1.2.2", "v1.2.3-rc..1", 0},
		{"v1.2.2", "v1.2.3-rc_1", 0},
		{"v1.2.2", "v1.2.3+build..1", 0},
		{"v1.2.2", "v1.2.3+build.1", -1},
		// Numeric identifiers of any length compare as numbers.
		{"v2.0.0-9223372036854775808", "v2.0.0-10000000000000000000", -1},
		{"v2.0.0-10000000000000000000", "v2.0.0-9223372036854775808", 1},
		{"v2.0.0-007", "v2.0.0-7", 0},
	}
	for _, tt := range tests {
		if got := CompareVersions(tt.a, tt.b); got != tt.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}
