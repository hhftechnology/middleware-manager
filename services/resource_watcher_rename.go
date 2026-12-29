package services

import (
	"fmt"
	"log/slog"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// fetchIndex describes one fetch from the data source, so the watcher can
// tell a renamed router from a new one on a host it already knows.
type fetchIndex struct {
	// present holds every router id in the fetch.
	present map[string]bool
	// newOnHost counts, per host, the routers in the fetch that no active
	// resource is stored under yet.
	newOnHost map[string]int
	// groups holds the logical resources (models.ClassifyRouter) that have
	// at least one router in the fetch.
	groups map[string]bool
}

// indexFetch builds the fetchIndex for one pass over the data source.
func (rw *ResourceWatcher) indexFetch(resources []models.Resource) (fetchIndex, error) {
	index := fetchIndex{present: map[string]bool{}, newOnHost: map[string]int{}, groups: map[string]bool{}}

	rows, err := rw.db.Query(`SELECT COALESCE(pangolin_router_id, '') FROM resources WHERE status = 'active'`)
	if err != nil {
		return index, fmt.Errorf("failed to query stored router ids: %w", err)
	}
	defer rows.Close()
	stored := map[string]bool{}
	for rows.Next() {
		var routerID string
		if err := rows.Scan(&routerID); err != nil {
			return index, fmt.Errorf("failed to scan stored router id: %w", err)
		}
		stored[routerID] = true
	}
	if err := rows.Err(); err != nil {
		return index, fmt.Errorf("failed to read stored router ids: %w", err)
	}

	for _, resource := range resources {
		if resource.Host == "" || resource.ServiceID == "" {
			continue
		}
		routerID := util.NormalizeID(resource.ID)
		if index.present[routerID] {
			continue
		}
		index.present[routerID] = true
		if group, ok := models.ClassifyRouter(resource.SourceType, routerID); ok {
			index.groups[group.Key] = true
		}
		if !stored[routerID] {
			index.newOnHost[resource.Host]++
		}
	}
	return index, nil
}

// storedSecurityPolicy is true when rebinding the row could transfer protections
// to another route. This host-only compatibility path cannot prove that.
const storedSecurityPolicy = `
	COALESCE(r.mtls_enabled, 0) != 0 OR
	COALESCE(r.tls_hardening_enabled, 0) != 0 OR
	COALESCE(r.secure_headers_enabled, 0) != 0 OR
	EXISTS (SELECT 1 FROM resource_middlewares m WHERE m.resource_id = r.id) OR
	EXISTS (SELECT 1 FROM resource_external_middlewares m WHERE m.resource_id = r.id)`

// renamedResource returns the resource a router on this host was renamed
// from, or "" when the fetch does not say so unambiguously.
//
// A rename looks like this: exactly one router on the host is new, and
// exactly one active resource on the host is stored under a router id that is
// no longer in the fetch. Anything else is left alone. Several routers on one
// host is Pangolin's multi-target path routing, and taking "any resource with
// this host" there handed one router's resource, with its overrides, to its
// sibling on every pass (#113). When the host alone cannot say which old
// resource became which new router, new resources are made and the old ones
// are marked disabled, so no override lands on the wrong router.
func (rw *ResourceWatcher) renamedResource(host string, index fetchIndex) (string, error) {
	if index.newOnHost[host] == 0 {
		return "", nil
	}

	rows, err := rw.db.Query(`
        SELECT r.id, COALESCE(r.pangolin_router_id, ''), COALESCE(r.source_type, ''), (`+storedSecurityPolicy+`)
        FROM resources r WHERE r.host = ? AND r.status = 'active'
        ORDER BY r.id`, host)
	if err != nil {
		return "", fmt.Errorf("failed to query resources for host %s: %w", host, err)
	}
	defer rows.Close()

	var stale []string
	for rows.Next() {
		var internalID, routerID, sourceType string
		var hasPolicy bool
		if err := rows.Scan(&internalID, &routerID, &sourceType, &hasPolicy); err != nil {
			return "", fmt.Errorf("failed to scan resource for host %s: %w", host, err)
		}
		if !index.present[routerID] {
			// A browser gateway that changes mode (into or out of
			// maintenance) swaps its routers on the same host. The routers
			// still in the fetch carry the gateway's id in their exact
			// names, so the change is proven: the old router is simply gone,
			// not renamed, and nothing is rebound to a new router.
			if group, ok := models.ClassifyRouter(sourceType, routerID); ok && index.groups[group.Key] {
				continue
			}
			if hasPolicy {
				return "", fmt.Errorf("cannot rebind resource %s: the host does not prove the identity of its protected route", internalID)
			}
			stale = append(stale, internalID)
		}
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("failed to read resources for host %s: %w", host, err)
	}

	if index.newOnHost[host] != 1 {
		slog.Info("several new routers on one host; not treating any as a rename", "host", host, "new_routers", index.newOnHost[host])
		return "", nil
	}
	if len(stale) != 1 {
		if len(stale) > 1 {
			slog.Info("several resources on one host lost their router; not guessing which was renamed", "host", host, "resources", len(stale))
		}
		return "", nil
	}
	return stale[0], nil
}
