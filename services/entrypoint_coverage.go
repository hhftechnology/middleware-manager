package services

import (
	"slices"
	"strings"
	"time"
)

// EntrypointFreshFor is how long a read of Traefik's API counts as what
// Traefik runs now. The reader reads every 30 seconds, so a read older than
// this means the reads have stopped.
const EntrypointFreshFor = 2 * time.Minute

// EntrypointCoverage says how far a router's entry points are known to add a
// middleware already.
type EntrypointCoverage int

const (
	// CoverageNone: no entry point of the router is said to add it.
	CoverageNone EntrypointCoverage = iota
	// CoverageUnconfirmed: an entry point is said to add it, but Traefik has
	// not confirmed that just now (only the static file says so, the read is
	// old, Traefik reports the middleware as not working, or the router's
	// entry points are not known).
	CoverageUnconfirmed
	// CoveragePartial: Traefik confirms some of the router's entry points add
	// it, and not the others.
	CoveragePartial
	// CoverageFull: Traefik confirms, just now, that every one of the
	// router's entry points adds it and that it works.
	CoverageFull
)

func (c EntrypointCoverage) String() string {
	return [...]string{"none", "unconfirmed", "partial", "full"}[c]
}

// Coverage reports how far the given entry points add ref. Only CoverageFull
// is reason enough to leave a router's own copy out.
func (s *EntrypointSnapshot) Coverage(entrypoints []string, ref string, now time.Time) EntrypointCoverage {
	if s == nil {
		return CoverageNone
	}
	adds := func(name string) (EntrypointMiddleware, bool) {
		for _, ep := range s.Entrypoints {
			if ep.Name != name {
				continue
			}
			for _, mw := range ep.Middlewares {
				if mw.Ref == ref {
					return mw, true
				}
			}
		}
		return EntrypointMiddleware{}, false
	}
	var names []string
	for _, name := range entrypoints {
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		for _, ep := range s.Entrypoints {
			if _, found := adds(ep.Name); found {
				return CoverageUnconfirmed
			}
		}
		return CoverageNone
	}

	age := now.Sub(s.ReadAt)
	confirmed := s.Source == EntrypointSourceTraefikAPI && !s.ReadAt.IsZero() && age >= 0 && age <= EntrypointFreshFor
	listed, working := 0, 0
	for _, name := range names {
		if mw, found := adds(name); found {
			listed++
			if mw.Status == "enabled" {
				working++
			}
		}
	}
	switch {
	case listed == 0:
		return CoverageNone
	case !confirmed || working < listed:
		return CoverageUnconfirmed
	case working < len(names):
		return CoveragePartial
	default:
		return CoverageFull
	}
}
