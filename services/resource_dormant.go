package services

import (
	"errors"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
)

// A dormant resource is a disabled one whose router may come back, as a
// browser gateway's routers do when Pangolin takes the gateway out of
// maintenance mode. The watcher makes it active again, and until it has, the
// proxy serves the returning router with its stored policies, so the router
// is never served without them in between. Both use the one rule here.

// dormantCandidate is a disabled resource stored under a returning router's id.
type dormantCandidate struct {
	ID string
	// HasPolicy is true when the resource carries anything that protects
	// its router: assigned middlewares, mutual TLS, hardened TLS or secure
	// headers (storedSecurityPolicy).
	HasPolicy bool
}

// errAmbiguousDormant means more than one stored resource with policies
// could be meant for a returning router, so none is taken.
var errAmbiguousDormant = errors.New("more than one stored resource with policies has this router's id; " +
	"delete the ones that no longer apply under Resources, disabled, so its policies can come back")

// revivableSource reports whether a router from this source, under this id
// as the source names it, can take back a stored resource. Only Pangolin
// names its routers without a provider: a router from Traefik as the data
// source carries one ("app@docker") that the stored id drops, so the same
// stored id can stand for routers of different providers.
func revivableSource(sourceType, rawRouterID string) bool {
	return sourceType == string(models.PangolinAPI) && !strings.Contains(rawRouterID, "@")
}

// pickDormant returns the stored resource a returning router takes back from
// the candidates of its source: the only one, or the only one with policies
// when the others are empty shells. Several empty ones are none (a new,
// empty resource loses nothing). Several with policies are ambiguous.
func pickDormant(candidates []dormantCandidate) (string, error) {
	switch len(candidates) {
	case 0:
		return "", nil
	case 1:
		return candidates[0].ID, nil
	}
	var withPolicy []string
	for _, c := range candidates {
		if c.HasPolicy {
			withPolicy = append(withPolicy, c.ID)
		}
	}
	switch len(withPolicy) {
	case 0:
		return "", nil
	case 1:
		return withPolicy[0], nil
	default:
		return "", errAmbiguousDormant
	}
}

// hasPolicy is storedSecurityPolicy for a resource the proxy loaded.
func (r *resourceData) hasPolicy() bool {
	return r.MTLSEnabled || r.TLSHardeningEnabled || r.SecureHeadersEnabled ||
		len(r.Middlewares) > 0 || len(r.ExternalMiddlewares) > 0
}
