package services

import (
	"strconv"
	"strings"
)

// CompareVersions compares two plugin versions the way the catalogue numbers
// them, as semantic versions with or without a leading "v". It answers -1 when
// a is older, 1 when it is newer and 0 when they are the same or either one
// cannot be read as a version, so an unreadable version never offers an
// update. A pre-release is older than the release it leads to.
func CompareVersions(a, b string) int {
	va, okA := parsePluginVersion(a)
	vb, okB := parsePluginVersion(b)
	if !okA || !okB {
		return 0
	}
	for i := range 3 {
		if va.core[i] != vb.core[i] {
			if va.core[i] < vb.core[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case va.pre == "" && vb.pre == "":
		return 0
	case va.pre == "":
		return 1
	case vb.pre == "":
		return -1
	}
	return comparePrerelease(va.pre, vb.pre)
}

type pluginVersion struct {
	core [3]int
	pre  string
}

func parsePluginVersion(raw string) (pluginVersion, bool) {
	s := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(raw), "v"), "V")
	var v pluginVersion
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		// Build metadata takes no part in the order, but it must be well
		// formed, or the whole version is not one.
		if !validIdentifiers(s[plus+1:]) {
			return v, false
		}
		s = s[:plus]
	}
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		v.pre = s[dash+1:]
		s = s[:dash]
		if !validIdentifiers(v.pre) {
			return v, false
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return v, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return v, false
		}
		v.core[i] = n
	}
	return v, true
}

// validIdentifiers reports whether s is dot-separated identifiers, each one
// or more ASCII letters, digits or hyphens, as semantic versioning requires.
func validIdentifiers(s string) bool {
	if s == "" {
		return false
	}
	for _, id := range strings.Split(s, ".") {
		if id == "" {
			return false
		}
		for _, r := range id {
			if !identifierRune(r) {
				return false
			}
		}
	}
	return true
}

// identifierRune reports whether r may appear in a version identifier.
func identifierRune(r rune) bool {
	switch {
	case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-':
		return true
	}
	return false
}

// isNumeric reports whether an identifier is all digits.
func isNumeric(id string) bool {
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return id != ""
}

// compareNumeric compares two digit strings of any length as numbers.
func compareNumeric(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

// comparePrerelease follows semantic versioning: identifiers compared one by
// one, numbers as numbers and below words, and a shorter list first.
func comparePrerelease(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		numA, numB := isNumeric(pa[i]), isNumeric(pb[i])
		switch {
		case numA && numB:
			if c := compareNumeric(pa[i], pb[i]); c != 0 {
				return c
			}
		case numA:
			return -1
		case numB:
			return 1
		default:
			if c := strings.Compare(pa[i], pb[i]); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(pa) < len(pb):
		return -1
	case len(pa) > len(pb):
		return 1
	}
	return 0
}
