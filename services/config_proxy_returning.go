package services

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
)

// returningResources finds, for each router Pangolin serves that no active
// resource stands for, the disabled resource the watcher will make active for
// it on its next pass (pickDormant), and returns them so the router is served
// with its stored policies from the first configuration built after it comes
// back. Only an exact router id match counts, never the host.
//
// A router whose stored resources are ambiguous (several with policies) is
// removed from the configuration and reported: serving it without its
// policies, or with another router's, would remove a protection.
//
// active and dormant must come from one read of the database.
func (cp *ConfigProxy) returningResources(config *ProxiedTraefikConfig, state *mergeState, active, dormant []*resourceData) []*resourceData {
	if len(dormant) == 0 {
		return nil
	}
	covered := map[string]bool{}
	for _, resource := range active {
		if key, _ := cp.findRouterByPangolinID(config.HTTP.Routers, resource.PangolinRouterID); key != "" {
			covered[key] = true
		}
	}

	byRouter := map[string][]*resourceData{}
	var order []string
	for _, resource := range dormant {
		// The stored id has no provider; Pangolin's routers have none either.
		if !revivableSource(resource.SourceType, resource.PangolinRouterID) || resource.SourceType != string(models.PangolinAPI) {
			continue
		}
		key, _ := cp.findRouterByPangolinID(config.HTTP.Routers, resource.PangolinRouterID)
		if key == "" || covered[key] || strings.HasSuffix(key, "-redirect") {
			continue
		}
		if _, seen := byRouter[key]; !seen {
			order = append(order, key)
		}
		byRouter[key] = append(byRouter[key], resource)
	}

	var out []*resourceData
	for _, key := range order {
		candidates := make([]dormantCandidate, 0, len(byRouter[key]))
		byID := map[string]*resourceData{}
		for _, resource := range byRouter[key] {
			candidates = append(candidates, dormantCandidate{ID: resource.ID, HasPolicy: resource.hasPolicy()})
			byID[resource.ID] = resource
		}
		id, err := pickDormant(candidates)
		if err != nil {
			if router, ok := config.HTTP.Routers[key].(map[string]interface{}); ok {
				rule, _ := router["rule"].(string)
				state.holdHost(extractHostFromRule(rule))
			}
			delete(config.HTTP.Routers, key)
			state.warn(ProxyWarning{Router: key, Code: warnReturningHeld, Message: fmt.Sprintf(
				"Pangolin serves %s again, and more than one stored resource with middlewares or TLS settings has its id, "+
					"so it is not served until one is chosen. Open each under Resources, Disabled, and delete the ones that no longer apply.", key)})
			continue
		}
		if id == "" {
			continue
		}
		slog.Debug("a returning router is served with its stored resource before the watcher makes it active",
			slog.String("router", key), slog.String("resource", id))
		out = append(out, byID[id])
	}
	return out
}
