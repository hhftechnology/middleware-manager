package services

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
)

// One protected member (including a dormant one) expresses gateway-wide
// intent for pre-upgrade databases. Use only exact Pangolin identities.
// A new role gets shared rules until it has a row of its own. Existing roles
// retain their per-router rules, assigned middlewares and service settings.
func (cp *ConfigProxy) gatewayMTLSResources(routers map[string]any, resources, dormant []*resourceData) ([]*resourceData, map[string]*resourceData) {
	protected := map[string]bool{}
	for _, list := range [][]*resourceData{resources, dormant} {
		for _, r := range list {
			if r.MTLSEnabled {
				if group, ok := models.ClassifyRouter(r.SourceType, r.PangolinRouterID); ok {
					protected[group.Key] = true
				}
			}
		}
	}
	if len(protected) == 0 {
		return resources, nil
	}
	covered := map[string]*resourceData{}
	for _, r := range resources {
		group, ok := models.ClassifyRouter(r.SourceType, r.PangolinRouterID)
		if !ok || !protected[group.Key] {
			continue
		}
		if key, _ := cp.findRouterByPangolinID(routers, r.PangolinRouterID); key != "" && !strings.HasSuffix(key, "-redirect") {
			r.MTLSEnabled = true
			covered[key] = r
		}
	}
	for _, name := range sortedKeys(routers) {
		group, ok := models.ClassifyRouter(string(models.PangolinAPI), name)
		if !ok || !protected[group.Key] || covered[name] != nil {
			continue
		}
		r := &resourceData{ID: "gateway-" + name, PangolinRouterID: name, SourceType: string(models.PangolinAPI), MTLSEnabled: true}
		covered[name] = r
		resources = append(resources, r)
	}
	return resources, covered
}

// holdUnprotectedGateways takes a gateway that asked for mutual TLS and
// cannot have it on every router out of the configuration, and says why.
//
// Traefik chooses TLS options by host, before routing paths, so one router
// that names another option makes it fall back to its default certificate
// policy for all of them. Serving the gateway would open it, and changing
// the other router's TLS would change someone else's setting. Only that
// gateway is held: refusing the whole configuration would leave Traefik with
// nothing to serve for every other site once it restarts.
func (cp *ConfigProxy) holdUnprotectedGateways(config *ProxiedTraefikConfig, state *mergeState, covered map[string]*resourceData) {
	members := map[string][]string{}
	hosts := map[string]map[string]string{}
	problems := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(covered)) {
		r := covered[name]
		group, _ := models.ClassifyRouter(r.SourceType, r.PangolinRouterID)
		members[group.Key] = append(members[group.Key], name)
		served, option, problem := cp.gatewayRouterTLS(config, state, name, r)
		if problem != "" && problems[group.Key] == "" {
			problems[group.Key] = problem
		}
		if hosts[group.Key] == nil {
			hosts[group.Key] = map[string]string{}
		}
		for _, host := range served {
			hosts[group.Key][host] = option
		}
	}
	for _, name := range sortedKeys(config.HTTP.Routers) {
		router, _ := config.HTTP.Routers[name].(map[string]any)
		if _, present := router["tls"]; !present {
			continue // The redirect to HTTPS.
		}
		rule, _ := router["rule"].(string)
		tls, _ := router["tls"].(map[string]any)
		option, _ := state.effectiveTLSOption(tls)
		for key, wanted := range hosts {
			for _, host := range hostsFromRule(rule) {
				want, same := wanted[host]
				if same && problems[key] == "" && (tls == nil || option != want) {
					problems[key] = fmt.Sprintf("router %s serves the same host with other TLS options", name)
				}
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(problems)) {
		for _, name := range members[key] {
			warning := ProxyWarning{Router: name, Code: warnGatewayHeld, Message: fmt.Sprintf(
				"Mutual TLS is on for this gateway but cannot cover all of its routers, because %s. "+
					"The gateway is not served until that is fixed or its mutual TLS is turned off.", problems[key])}
			// A router with no stored resource yet has no host here.
			if r := covered[name]; r.Host != "" {
				warning.ResourceID = r.ID
			}
			state.warn(warning)
			delete(config.HTTP.Routers, name)
		}
	}
}

// gatewayRouterTLS returns the hosts and the TLS option a gateway's router is
// served with, and what keeps mutual TLS off it, if anything does.
func (cp *ConfigProxy) gatewayRouterTLS(config *ProxiedTraefikConfig, state *mergeState, name string, r *resourceData) (hosts []string, option, problem string) {
	router, _ := config.HTTP.Routers[name].(map[string]any)
	rule, _ := router["rule"].(string)
	hosts = hostsFromRule(rule)
	tls, _ := router["tls"].(map[string]any)
	if len(hosts) == 0 || tls == nil {
		return hosts, "", fmt.Sprintf("router %s has no host or does not use TLS", name)
	}
	option, upstream := state.effectiveTLSOption(tls)
	if upstream && state.upstreamClientAuth(config, option) {
		return hosts, option, ""
	}
	chain := cp.getRouterMiddlewares(router)
	guard := resourceMTLSName(r.ID)
	if option != mtlsVerifyOption || len(chain) == 0 || chain[0] != guard || !state.isOurs(guard) {
		return hosts, option, fmt.Sprintf("router %s uses the TLS option %q", name, option)
	}
	return hosts, option, ""
}
