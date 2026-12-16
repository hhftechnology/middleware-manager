package util

import "strings"

// traefikNameAllowed reports whether r may appear in a Traefik object name.
//
// Traefik resolves a middleware, service or router by the key it was declared
// under, and a reference to it is parsed as name@provider. A key holding a
// space, a bracket or a comma either fails to parse or never matches the
// reference written beside it, which is how a chain built from display names
// ends up pointing at nothing.
func traefikNameAllowed(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z':
		return true
	case r >= 'A' && r <= 'Z':
		return true
	case r >= '0' && r <= '9':
		return true
	case r == '.' || r == '_' || r == '-':
		return true
	default:
		return false
	}
}

// TraefikObjectName converts an identifier into a name Traefik can resolve.
//
// Every run of characters outside [A-Za-z0-9._-] collapses to a single hyphen,
// and leading and trailing hyphens are dropped, so "Allow List (internal)"
// becomes "Allow-List-internal". Letter case is kept: Traefik accepts it, and
// changing it would make the emitted name harder to recognise than it needs to
// be.
//
// A provider suffix is preserved when the name carries one: "chain-a@file"
// keeps its "@file", because that names a middleware another provider owns and
// rewriting it would break the reference. The suffix itself is sanitised the
// same way.
//
// An identifier with nothing usable in it returns the empty string. Callers
// must treat that as a refusal and leave the object out rather than emit one
// under a name no reference can match.
func TraefikObjectName(id string) string {
	name, provider, hasProvider := strings.Cut(id, "@")
	cleaned := sanitiseTraefikName(name)
	if cleaned == "" {
		return ""
	}
	if !hasProvider {
		return cleaned
	}
	cleanedProvider := sanitiseTraefikName(provider)
	if cleanedProvider == "" {
		return cleaned
	}
	return cleaned + "@" + cleanedProvider
}

// sanitiseTraefikName reduces one segment of a name to the permitted set.
func sanitiseTraefikName(segment string) string {
	var b strings.Builder
	b.Grow(len(segment))
	pendingHyphen := false
	for _, r := range segment {
		if !traefikNameAllowed(r) {
			pendingHyphen = true
			continue
		}
		// A hyphen already standing where the dropped characters were is the
		// separator; adding another would turn "caf\u00e9-auth" into "caf--auth".
		if pendingHyphen && b.Len() > 0 && !strings.HasSuffix(b.String(), "-") && r != '-' {
			b.WriteByte('-')
		}
		pendingHyphen = false
		b.WriteRune(r)
	}
	return strings.Trim(b.String(), "-")
}
