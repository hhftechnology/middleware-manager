package util

import (
	"fmt"
	"testing"
)

// resetNormalizationCache empties the memo so each case computes its result
// instead of reading one an earlier case stored.
func resetNormalizationCache() {
	cacheMu.Lock()
	normalizedIDCache = make(map[string]string, maxCacheSize)
	cacheMu.Unlock()
}

func TestNormalizeID(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"service@http", "service"},
		{"service@docker", "service"},
		{"my-app-auth-auth", "my-app-auth"},
		{"my-app-router-auth-auth", "my-app-router-auth"},
		{"my-app-router-redirect-auth", "my-app-router-redirect"},
		{"simple-id", "simple-id"},
		{"", ""},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			resetNormalizationCache()
			result := NormalizeID(tt.input)
			if result != tt.expected {
				t.Errorf("NormalizeID(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestNormalizeIDCacheHit(t *testing.T) {
	resetNormalizationCache()
	first := NormalizeID("test@http")
	second := NormalizeID("test@http")
	if first != second {
		t.Errorf("cache returned different results: %q vs %q", first, second)
	}
}

func TestCacheBoundedness(t *testing.T) {
	resetNormalizationCache()

	// Fill cache beyond maxCacheSize
	for i := 0; i < maxCacheSize+100; i++ {
		NormalizeID(fmt.Sprintf("id-%d@http", i))
	}

	// Cache should have been flushed, so size <= maxCacheSize
	cacheMu.RLock()
	size := len(normalizedIDCache)
	cacheMu.RUnlock()

	if size > maxCacheSize {
		t.Errorf("cache size %d exceeds max %d", size, maxCacheSize)
	}
}

func BenchmarkNormalizeIDUnique(b *testing.B) {
	resetNormalizationCache()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		NormalizeID(fmt.Sprintf("unique-id-%d@http", i))
	}
}

func BenchmarkNormalizeIDRepeated(b *testing.B) {
	resetNormalizationCache()
	NormalizeID("repeated-id@http")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		NormalizeID("repeated-id@http")
	}
}

// TestProviderSuffixPattern checks the pattern matches the id under any
// provider suffix and nothing else, with LIKE's wildcards in the id taken
// literally.
func TestProviderSuffixPattern(t *testing.T) {
	tests := []struct {
		id   string
		want string
	}{
		{"web", `web@%`},
		{"my_svc", `my\_svc@%`},
		{"100%", `100\%@%`},
		{`back\slash`, `back\\slash@%`},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			if got := ProviderSuffixPattern(tt.id); got != tt.want {
				t.Errorf("ProviderSuffixPattern(%q) = %q, want %q", tt.id, got, tt.want)
			}
		})
	}
}
