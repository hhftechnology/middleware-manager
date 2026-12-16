package util

import (
	"regexp"
	"strings"
	"sync"
)

const maxCacheSize = 1000

var (
	// Regular expression to match cascading auth suffixes
	authCascadeRegex = regexp.MustCompile(`(-auth)+$`)

	// Regular expression for router suffix with auth patterns
	routerAuthRegex = regexp.MustCompile(`-router(-auth)*$`)

	// Bounded memoization cache for normalized IDs
	cacheMu           sync.RWMutex
	normalizedIDCache = make(map[string]string, maxCacheSize)
)

// NormalizeID provides a standard way to normalize any ID across the application
// It removes provider suffixes and handles special cases like auth cascades
// Uses memoization for improved performance on repeated calls
func NormalizeID(id string) string {
	// Check cache first (read lock)
	cacheMu.RLock()
	if cached, ok := normalizedIDCache[id]; ok {
		cacheMu.RUnlock()
		return cached
	}
	cacheMu.RUnlock()

	// Perform normalization
	normalized := normalizeIDInternal(id)

	// Store in cache (write lock), flush if full
	cacheMu.Lock()
	if len(normalizedIDCache) >= maxCacheSize {
		normalizedIDCache = make(map[string]string, maxCacheSize)
	}
	normalizedIDCache[id] = normalized
	cacheMu.Unlock()

	return normalized
}

// normalizeIDInternal performs the actual normalization logic
func normalizeIDInternal(id string) string {
	// First, remove any provider suffix (if present)
	baseName := id
	if idx := strings.Index(baseName, "@"); idx > 0 {
		baseName = baseName[:idx]
	}

	// Handle cascading auth patterns
	baseName = authCascadeRegex.ReplaceAllString(baseName, "-auth")

	// Special handling for router resources
	if strings.Contains(baseName, "-router") {
		// For router-auth, router-auth-auth patterns, normalize to router-auth
		baseName = routerAuthRegex.ReplaceAllString(baseName, "-router-auth")

		// Handle redirect suffixes in routers
		if strings.Contains(baseName, "-redirect") {
			// Normalize router-redirect-auth to router-redirect
			baseName = strings.TrimSuffix(baseName, "-auth")
		}
	}

	return baseName
}

// likeEscaper escapes the characters a SQL LIKE pattern treats as wildcards.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// ProviderSuffixPattern returns a LIKE pattern, for use with ESCAPE '\', that
// matches id followed by a provider suffix such as @file, and nothing else:
// any _ or % in id is matched literally.
func ProviderSuffixPattern(id string) string {
	return likeEscaper.Replace(id) + "@%"
}
