package services

import (
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
)

// findRouterByPangolinID finds a router by its Pangolin router ID (direct name match).
// Prefers the main websecure router over redirect routers (-redirect suffix).
func (cp *ConfigProxy) findRouterByPangolinID(routers map[string]interface{}, pangolinRouterID string) (string, map[string]interface{}) {
	if pangolinRouterID == "" {
		return "", nil
	}

	// Try direct match first
	if routerConfig, ok := routers[pangolinRouterID]; ok {
		if router, ok := routerConfig.(map[string]interface{}); ok {
			// Verify it's not a redirect router - prefer websecure
			if !strings.HasSuffix(pangolinRouterID, "-redirect") {
				return pangolinRouterID, router
			}
		}
	}

	// The stored id is normalized to end in "-router-auth" (util.NormalizeID),
	// while current Pangolin names its main router "...-router". Without this
	// step the lookup fell through to host matching, which rightly refuses a
	// host shared by several path routers (#113), so an override on one of
	// those resources reached no router at all.
	if base, ok := strings.CutSuffix(pangolinRouterID, "-router-auth"); ok {
		if router, ok := routers[base+"-router"].(map[string]interface{}); ok {
			return base + "-router", router
		}
	}

	// Try to find the non-redirect version
	// If pangolinRouterID ends with "-redirect", try the base name
	baseName := strings.TrimSuffix(pangolinRouterID, "-redirect")
	if baseName != pangolinRouterID {
		if routerConfig, ok := routers[baseName]; ok {
			if router, ok := routerConfig.(map[string]interface{}); ok {
				return baseName, router
			}
		}
	}

	// Try the -redirect version if we have the base name
	redirectName := pangolinRouterID + "-redirect"
	if routerConfig, ok := routers[redirectName]; ok {
		if router, ok := routerConfig.(map[string]interface{}); ok {
			// But only return redirect router if we can't find the main one
			if _, ok := routers[pangolinRouterID]; !ok {
				return redirectName, router
			}
		}
	}

	// Return direct match even if it's a redirect router (better than nothing)
	if routerConfig, ok := routers[pangolinRouterID]; ok {
		if router, ok := routerConfig.(map[string]interface{}); ok {
			return pangolinRouterID, router
		}
	}

	return "", nil
}

// validateProtectedRouterBindings refuses a new snapshot if attaching
// security policy would depend on a hostname guess or redirect. A route that
// vanished along with its hostname has nothing left to protect in this snapshot.
func (cp *ConfigProxy) validateProtectedRouterBindings(routers map[string]interface{}, resources []*resourceData) error {
	activeHosts := make(map[string]struct{})
	for _, entry := range routers {
		if router, ok := entry.(map[string]interface{}); ok {
			if rule, ok := router["rule"].(string); ok {
				activeHosts[extractHostFromRule(rule)] = struct{}{}
			}
		}
	}
	// The browser gateways that still have a router in this snapshot.
	gateways := make(map[string]bool)
	for name := range routers {
		if group, ok := models.ClassifyRouter(string(models.PangolinAPI), name); ok {
			gateways[group.Key] = true
		}
	}
	for _, resource := range resources {
		if !resource.MTLSEnabled && !resource.TLSHardeningEnabled && !resource.SecureHeadersEnabled &&
			len(resource.Middlewares) == 0 && len(resource.ExternalMiddlewares) == 0 {
			continue
		}
		key, router := cp.findRouterByPangolinID(routers, resource.PangolinRouterID)
		if key != "" && !strings.HasSuffix(key, "-redirect") {
			rule, _ := router["rule"].(string)
			if resource.Host != "" && extractHostFromRule(rule) == resource.Host {
				continue
			}
			return fmt.Errorf("router %q no longer matches the stored host for protected resource %q", key, resource.ID)
		}
		// A gateway router that is gone while its gateway is still served
		// under its own id (Pangolin's maintenance mode) has nothing to
		// protect here: the gateway's other routers are named, not guessed.
		if group, ok := models.ClassifyRouter(resource.SourceType, resource.PangolinRouterID); ok && gateways[group.Key] {
			continue
		}
		if _, present := activeHosts[resource.Host]; present {
			return fmt.Errorf("no verified router for protected resource %q; review its assignment", resource.ID)
		}
	}
	return nil
}

// findMatchingRouter finds the router a host belongs to, for a resource whose
// stored router id no longer matches. It only reads the Host(...) predicate.
//
// A main router (no -redirect suffix) is preferred, so overrides land on the
// router that carries the traffic and not on the HTTP to HTTPS redirect. When
// more than one main router names the host, as Pangolin's multi-target path
// routing produces (one resource, several PathPrefix routers on one host),
// the host cannot say which router the resource owns. Picking one would put
// the resource's priority on an unrelated sibling and reorder the catch-all
// against the specific route (#113), so there is no match and the caller
// leaves Pangolin's routers as they are.
func (cp *ConfigProxy) findMatchingRouter(routers map[string]interface{}, host string) (string, map[string]interface{}) {
	// Host matching regex
	hostRegex := regexp.MustCompile(`Host\(\x60([^` + "`" + `]+)\x60\)`)

	// Collect every router whose rule names this host, in a fixed order.
	//
	// Ranging over the map directly and returning the first acceptable match
	// is what made this selection flap: Go randomises map iteration, so with
	// two routers for one host the answer changed between reads of the same
	// data, and so did the priority written onto the resource. Sorting the
	// names before the scan, and then ranking the matches, means the same
	// input always produces the same answer.
	type matchedRouter struct {
		name   string
		router map[string]interface{}
		rank   int
	}
	var matches []matchedRouter

	for _, routerName := range sortedKeys(routers) {
		router, ok := routers[routerName].(map[string]interface{})
		if !ok {
			continue
		}

		rule, ok := router["rule"].(string)
		if !ok {
			continue
		}

		// Extract host from rule
		hostMatches := hostRegex.FindStringSubmatch(rule)
		if len(hostMatches) > 1 && hostMatches[1] == host {
			matches = append(matches, matchedRouter{
				name:   routerName,
				router: router,
				rank:   routerRank(routerName, cp.getRouterEntryPoints(router)),
			})
		}
	}

	if len(matches) == 0 {
		return "", nil
	}

	var main []matchedRouter
	for _, m := range matches {
		if !strings.HasSuffix(m.name, "-redirect") {
			main = append(main, m)
		}
	}
	switch len(main) {
	case 1:
		return main[0].name, main[0].router
	case 0:
		// Only redirects name the host. Rank, then name, so the same input
		// always gives the same answer.
		sort.SliceStable(matches, func(i, j int) bool {
			if matches[i].rank != matches[j].rank {
				return matches[i].rank < matches[j].rank
			}
			return matches[i].name < matches[j].name
		})
		return matches[0].name, matches[0].router
	default:
		notice(&cp.notices, "host-routers:"+host,
			"the host is served by more than one router, so the resource's settings are not applied to any of them; leave one router for the host",
			slog.String("host", host), slog.Int("routers", len(main)))
		return "", nil
	}
}

// routerRank orders the kinds of router that can match one host. A lower rank
// wins. The main router is the one an override belongs on; a redirect router
// exists only to send a plain request to the secure entrypoint, so attaching
// middlewares or a priority to it would apply them to the redirect rather than
// to the traffic.
func routerRank(name string, entryPoints []string) int {
	redirect := strings.HasSuffix(name, "-redirect")
	secure := false
	for _, ep := range entryPoints {
		if ep == "websecure" {
			secure = true
			break
		}
	}
	switch {
	case !redirect && secure:
		return 0
	case !redirect:
		return 1
	case secure:
		return 2
	default:
		return 3
	}
}

// sortedKeys returns a map's keys in ascending order, so a scan over it is
// repeatable. Go randomises map iteration deliberately, which is fine until
// the first acceptable element is taken as the answer.
func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// getRouterEntryPoints extracts the entryPoints list from a router config
func (cp *ConfigProxy) getRouterEntryPoints(router map[string]interface{}) []string {
	entryPoints, ok := router["entryPoints"]
	if !ok {
		return nil
	}

	switch v := entryPoints.(type) {
	case []interface{}:
		result := make([]string, 0, len(v))
		for _, ep := range v {
			if s, ok := ep.(string); ok {
				result = append(result, s)
			}
		}
		return result
	case []string:
		return v
	default:
		return nil
	}
}

// getRouterMiddlewares extracts the middleware list from a router config
func (cp *ConfigProxy) getRouterMiddlewares(router map[string]interface{}) []string {
	middlewares, ok := router["middlewares"]
	if !ok {
		return nil
	}

	switch v := middlewares.(type) {
	case []interface{}:
		result := make([]string, 0, len(v))
		for _, m := range v {
			if s, ok := m.(string); ok {
				result = append(result, s)
			}
		}
		return result
	case []string:
		return v
	default:
		return nil
	}
}
