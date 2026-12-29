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
	// HasPolicy is true when the resource carries anything set here for its
	// router: assigned middlewares, mutual TLS, hardened TLS, secure headers
	// (storedSecurityPolicy), custom headers, a priority set by hand or a
	// custom service (storedSettings).
	HasPolicy bool
}

// errAmbiguousDormant means more than one stored resource with policies
// could be meant for a returning router, so none is taken.
var errAmbiguousDormant = errors.New("more than one stored resource with policies has this router's id; " +
	"open each under Resources, Disabled, and delete the ones that no longer apply, so its settings can come back")

// revivableSource reports whether a router from this source, under this id
// as the source names it, can take back a stored resource. Only Pangolin
// names its routers without a provider: a router from Traefik as the data
// source carries one ("app@docker") that the stored id drops, so the same
// stored id can stand for routers of different providers.
func revivableSource(sourceType, rawRouterID string) bool {
	return sourceType == string(models.PangolinAPI) && !strings.Contains(rawRouterID, "@")
}

// pickDormant returns the stored resource a returning router takes back from
// the candidates of its source, given most recently changed first: the only
// one, or the only one that carries settings. Copies that carry nothing are
// interchangeable, so the most recent comes back; making a new row instead
// would add one more copy on every maintenance cycle. Several that carry
// settings are ambiguous: none is taken.
func pickDormant(candidates []dormantCandidate) (string, error) {
	if len(candidates) == 0 {
		return "", nil
	}
	var withPolicy []string
	for _, c := range candidates {
		if c.HasPolicy {
			withPolicy = append(withPolicy, c.ID)
		}
	}
	switch len(withPolicy) {
	case 0:
		return candidates[0].ID, nil
	case 1:
		return withPolicy[0], nil
	default:
		return "", errAmbiguousDormant
	}
}

// storedSettings extends storedSecurityPolicy with the other settings a
// resource can carry for its router.
const storedSettings = storedSecurityPolicy + ` OR
	COALESCE(r.custom_headers, '') NOT IN ('', '{}', 'null') OR
	COALESCE(r.router_priority_manual, 0) != 0 OR
	EXISTS (SELECT 1 FROM resource_services s WHERE s.resource_id = r.id)`

// hasPolicy is storedSettings for a resource the proxy loaded.
func (r *resourceData) hasPolicy() bool {
	headers := strings.TrimSpace(r.CustomHeaders)
	return r.MTLSEnabled || r.TLSHardeningEnabled || r.SecureHeadersEnabled ||
		len(r.Middlewares) > 0 || len(r.ExternalMiddlewares) > 0 ||
		(headers != "" && headers != "{}" && headers != "null") || r.RouterPriorityManual ||
		r.CustomServiceID.Valid && r.CustomServiceID.String != ""
}
