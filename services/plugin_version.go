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
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	var v pluginVersion
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		v.pre = s[dash+1:]
		s = s[:dash]
		if v.pre == "" {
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

// comparePrerelease follows semantic versioning: identifiers compared one by
// one, numbers as numbers and below words, and a shorter list first.
func comparePrerelease(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, errA := strconv.Atoi(pa[i])
		nb, errB := strconv.Atoi(pb[i])
		switch {
		case errA == nil && errB == nil:
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
		case errA == nil:
			return -1
		case errB == nil:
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
