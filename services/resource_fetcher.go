package services

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
)

// ResourceFetcher defines the basic interface for fetching resources
type ResourceFetcher interface {
	FetchResources(ctx context.Context) (*models.ResourceCollection, error)
}

// NewResourceFetcher creates the appropriate resource fetcher based on type
func NewResourceFetcher(config models.DataSourceConfig) (ResourceFetcher, error) {
	switch config.Type {
	case models.PangolinAPI:
		return NewPangolinFetcher(config), nil
	case models.TraefikAPI:
		return NewTraefikFetcher(config), nil
	default:
		return nil, fmt.Errorf("unknown data source type: %s", config.Type)
	}
}

var (
	hostMatcher = regexp.MustCompile(`(?i)\bHost\(([^)]*)\)`)
	hostValue   = regexp.MustCompile("[`\"]([^`\"]+)[`\"]")
)

// hostsFromRule returns every host a rule names, in lower case. Traefik
// chooses TLS options for each of them, so a check on one host must not stop
// at the first.
func hostsFromRule(rule string) []string {
	var hosts []string
	for _, matcher := range hostMatcher.FindAllStringSubmatch(rule, -1) {
		for _, value := range hostValue.FindAllStringSubmatch(matcher[1], -1) {
			hosts = append(hosts, strings.ToLower(value[1]))
		}
	}
	if host := extractHostFromRule(rule); len(hosts) == 0 && host != "" {
		hosts = append(hosts, strings.ToLower(host))
	}
	return hosts
}

// Helper function to extract host from a Traefik rule
func extractHostFromRule(rule string) string {
	// Handle Host pattern - the original implementation
	hostStart := "Host(`"
	if start := strings.Index(rule, hostStart); start != -1 {
		start += len(hostStart)
		if end := strings.Index(rule[start:], "`)"); end != -1 {
			return rule[start : start+end]
		}
	}

	// Handle HostRegexp pattern
	hostRegexpStart := "HostRegexp(`"
	if start := strings.Index(rule, hostRegexpStart); start != -1 {
		start += len(hostRegexpStart)
		if end := strings.Index(rule[start:], "`)"); end != -1 {
			// Extract the regexp pattern
			pattern := rule[start : start+end]
			// Handle patterns like .+ by returning a useful name
			if pattern == ".+" {
				return "any-host" // Placeholder for wildcard
			}
			// Handle more specific patterns
			return cleanupRegexChars(pattern)
		}
	}

	// Handle legacy Host:example.com pattern (no backticks)
	//
	// Each pattern above is searched for anywhere in the rule, so a rule that
	// joins matchers with && needs no splitting: its Host matcher is found as is.
	legacyHostStart := "Host:"
	if start := strings.Index(rule, legacyHostStart); start != -1 {
		start += len(legacyHostStart)
		// Extract until space, comma, or end of string
		end := len(rule)
		for i, c := range rule[start:] {
			if c == ' ' || c == ',' || c == ')' {
				end = start + i
				break
			}
		}
		if start < end {
			return rule[start:end]
		}
	}

	return ""
}

// Helper function to clean up regex characters for readability
func cleanupRegexChars(s string) string {
	// Replace common regex patterns with simpler representations
	replacements := []struct {
		from string
		to   string
	}{
		{`\d+`, "N"},          // digit sequences
		{`[0-9]+`, "N"},       // digit class sequences
		{`[a-z0-9]+`, "x"},    // alphanumeric lowercase class
		{`[a-zA-Z0-9]+`, "x"}, // alphanumeric class
		{`[a-z]+`, "x"},       // alpha lowercase class
		{`[A-Z]+`, "X"},       // alpha uppercase class
		{`[a-zA-Z]+`, "X"},    // alpha class
		{`\w+`, "x"},          // word char sequences
		{`[^/]+`, "x"},        // non-slash sequences
		{`.*`, "x"},           // any char sequences
		{`.+`, "x"},           // one or more any char
		{`^`, ""},             // start anchor
		{`$`, ""},             // end anchor
		{`\`, ""},             // escapes
		{`(`, ""},             // groups
		{`)`, ""},
		{`{`, ""}, // repetition
		{`}`, ""},
		{`[`, ""}, // character classes
		{`]`, ""},
		{`?`, ""},  // optional
		{`*`, ""},  // zero or more
		{`+`, ""},  // one or more
		{`|`, "-"}, // alternation
	}

	result := s
	for _, r := range replacements {
		result = strings.ReplaceAll(result, r.from, r.to)
	}

	return result
}

// Helper function to join entrypoints into a comma-separated string
func joinEntrypoints(entrypoints []string) string {
	return strings.Join(entrypoints, ",")
}
