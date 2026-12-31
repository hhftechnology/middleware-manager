package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// In standalone-Traefik mode the routers belong to Traefik's own providers
// (Docker labels, files), and this service cannot change them. To put a
// resource's middlewares, service and TLS settings in front of its traffic it
// serves a copy of the router, under its own name and one priority step above
// the original, with those changes made. Traefik then sends the host's traffic
// to the copy, and the original stays as it was, so removing the copy hands
// the traffic straight back. For mTLS the original must enforce the very
// same policy independently of that priority decision.

// standaloneRouterSuffix ends the name of every router this service serves in
// standalone mode. It is the suffix the file generator of earlier releases gave
// the routers it wrote for the same purpose.
const standaloneRouterSuffix = "-auth"

// standaloneRouterName is the name this service gives its copy of the router
// Traefik runs as routerName. The provider is dropped, because the copy is
// served by this service's own provider, and the rest is reduced to what
// Traefik accepts in a name.
func standaloneRouterName(routerName string) string {
	name := util.TraefikObjectName(util.NormalizeID(routerName))
	if name == "" {
		return ""
	}
	return name + standaloneRouterSuffix
}

// standaloneRouterNames lists, by their full names, the routers among these
// that are copies this service served: routers of the http provider named as
// the copy of another router in the list would be.
func standaloneRouterNames(routers []models.TraefikRouter) map[string]struct{} {
	copies := make(map[string]struct{})
	for _, router := range routers {
		if router.Provider == httpProviderName {
			continue
		}
		if name := standaloneRouterName(router.Name); name != "" {
			copies[name+"@"+httpProviderName] = struct{}{}
		}
	}
	own := make(map[string]struct{})
	for _, router := range routers {
		if _, ok := copies[router.Name]; ok && router.Provider == httpProviderName {
			own[router.Name] = struct{}{}
		}
	}
	return own
}

// httpProviderName is the name Traefik gives its HTTP provider, the one that
// polls this service.
const httpProviderName = "http"

// routerConfigFields are the keys of a router's own configuration that
// Traefik's HTTP provider reads, as dynamic.Router names them from v3.2 to
// v3.8. Traefik's API reports more than these for a running router: its name
// and provider, its status, the entry points it uses and its errors, its
// priority again as a string (priorityStr, from v3.7), and Kubernetes
// metadata (v3.8). The HTTP provider refuses the whole configuration over
// the first key it does not know, so a copy carries these keys and no other.
var routerConfigFields = []string{
	"entryPoints", "middlewares", "service", "rule", "parentRefs", "ruleSyntax",
	"priority", "tls", "observability", "respondingTimeouts",
}

// routerTLSConfigFields are the keys of a router's TLS block that the HTTP
// provider reads.
var routerTLSConfigFields = []string{"options", "certResolver", "domains"}

// standaloneRouter builds this service's copy of a router Traefik is running.
//
// Every setting the original is configured with is kept, so the copy routes
// exactly as the original does, and nothing else the API reports about it,
// which Traefik would refuse to load (see routerConfigFields). The names it
// refers to are qualified with the original's provider: served from the http
// provider, an unqualified "auth" would mean a middleware of this service's,
// not the Docker middleware the original uses. Dropping one of the original's
// own middlewares would take, say, its authentication off the host.
//
// The copy outranks the original by one priority step, or takes the
// resource's own priority when that is higher. A lower resource priority
// cannot put the copy below the original, because then nothing this service
// adds would reach the traffic.
func standaloneRouter(running map[string]interface{}, resourcePriority int) (map[string]interface{}, error) {
	raw, err := json.Marshal(running)
	if err != nil {
		return nil, fmt.Errorf("failed to copy the running router: %w", err)
	}
	var reported map[string]interface{}
	if err := json.Unmarshal(raw, &reported); err != nil {
		return nil, fmt.Errorf("failed to copy the running router: %w", err)
	}

	provider, _ := reported["provider"].(string)
	router := keepFields(reported, routerConfigFields)
	if tls, ok := router["tls"].(map[string]interface{}); ok {
		router["tls"] = keepFields(tls, routerTLSConfigFields)
	}

	if service, ok := router["service"].(string); ok {
		router["service"] = qualifyName(service, provider)
	}
	if middlewares, ok := router["middlewares"].([]interface{}); ok {
		for i, mw := range middlewares {
			if name, ok := mw.(string); ok {
				middlewares[i] = qualifyName(name, provider)
			}
		}
	}
	if tls, ok := router["tls"].(map[string]interface{}); ok {
		// Traefik keeps its default options under "default" whichever
		// provider declares them, and the API reports "default" for a
		// router that names none. Qualified, the name would match nothing
		// and Traefik would not build the copy.
		if options, ok := tls["options"].(string); ok && options != defaultTLSOption {
			tls["options"] = qualifyName(options, provider)
		}
	}

	router["priority"] = standalonePriority(running, resourcePriority)
	return router, nil
}

// keepFields returns the entries of m under the given keys.
func keepFields(m map[string]interface{}, keys []string) map[string]interface{} {
	kept := make(map[string]interface{}, len(keys))
	for _, key := range keys {
		if value, ok := m[key]; ok {
			kept[key] = value
		}
	}
	return kept
}

// qualifyName gives name the provider it belongs to, unless it already names
// one or there is none to give.
func qualifyName(name, provider string) string {
	if name == "" || provider == "" || strings.Contains(name, "@") {
		return name
	}
	return name + "@" + provider
}

// standalonePriority is the priority of the copy of running. Traefik gives a
// router with no priority of its own the length of its rule, so that is the
// original's priority when the API reports none.
func standalonePriority(running map[string]interface{}, resourcePriority int) int {
	original := 0
	if p, ok := running["priority"].(float64); ok {
		original = int(p)
	}
	if original <= 0 {
		rule, _ := running["rule"].(string)
		original = len(rule)
	}
	if resourcePriority > original+1 {
		return resourcePriority
	}
	return original + 1
}

// resourceChangesItsRouter reports whether a resource has anything for its
// router: a middleware, a service, headers or a TLS setting. A resource with
// none needs no copy, so its host is left to the original router alone.
func resourceChangesItsRouter(resource *resourceData) bool {
	switch {
	case len(resource.Middlewares) > 0, len(resource.ExternalMiddlewares) > 0:
		return true
	case resource.CustomServiceID.Valid && resource.CustomServiceID.String != "":
		return true
	case resource.CustomHeaders != "" && resource.CustomHeaders != "{}" && resource.CustomHeaders != "null":
		return true
	default:
		return resource.MTLSEnabled || resource.TLSHardeningEnabled || resource.SecureHeadersEnabled
	}
}

// standaloneBaseConfig is the base configuration in standalone-Traefik mode:
// a copy of the running router of each resource that changes its router, and
// nothing else. owned maps each such resource's id to the name of its copy.
//
// Traefik's API is read only when some resource needs a copy. When it cannot
// be read, the error is returned rather than a configuration without the
// copies, because serving that would take a resource's middlewares, its
// authentication among them, off its host; the caller serves the last good
// configuration instead, and Traefik keeps the one it has.
func (cp *ConfigProxy) standaloneBaseConfig(ctx context.Context, ds models.DataSourceConfig) (*ProxiedTraefikConfig, map[string]string, error) {
	config := &ProxiedTraefikConfig{}
	cp.initializeConfigMaps(config)
	owned := make(map[string]string)

	resources, err := cp.fetchResourceData()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read the resources: %w", err)
	}
	var wanting []*resourceData
	for _, resource := range resources {
		if resource.SourceType != string(models.PangolinAPI) && resourceChangesItsRouter(resource) {
			wanting = append(wanting, resource)
		}
	}
	if len(wanting) == 0 {
		return config, owned, nil
	}

	originals, err := standaloneOriginals(ctx, ds)
	if err != nil {
		return nil, nil, err
	}
	running := runningRoutersByID(originals)
	config.unsafeOrigins = unsafeMTLSOrigins(originals, resources)

	for _, resource := range wanting {
		key, router := cp.findRouterByPangolinID(running, resource.PangolinRouterID)
		if key == "" {
			key, router = cp.findMatchingRouter(running, resource.Host)
		}
		if key == "" {
			notice(&cp.notices, "standalone-router:"+resource.ID, "no running Traefik router serves the resource, so its settings are not applied",
				slog.String("resource", resource.ID), slog.String("router", resource.PangolinRouterID), slog.String("host", resource.Host))
			continue
		}
		name := standaloneRouterName(key)
		if name == "" {
			continue
		}
		if _, exists := config.HTTP.Routers[name]; !exists {
			copied, err := standaloneRouter(router, resource.RouterPriority)
			if err != nil {
				return nil, nil, err
			}
			config.HTTP.Routers[name] = copied
		}
		owned[resource.ID] = name
	}
	return config, owned, nil
}

// standaloneOriginals retains duplicate names across providers so a check
// of references to the shared TLS option cannot overlook one of them.
func standaloneOriginals(ctx context.Context, ds models.DataSourceConfig) ([]map[string]interface{}, error) {
	routers, err := NewTraefikFetcher(ds).RunningHTTPRouters(ctx)
	if err != nil {
		return nil, err
	}

	typed := make([]models.TraefikRouter, 0, len(routers))
	for _, router := range routers {
		name, _ := router["name"].(string)
		provider, _ := router["provider"].(string)
		typed = append(typed, models.TraefikRouter{Name: name, Provider: provider})
	}
	own := standaloneRouterNames(typed)

	sort.SliceStable(routers, func(i, j int) bool {
		a, _ := routers[i]["name"].(string)
		b, _ := routers[j]["name"].(string)
		return a < b
	})
	originals := routers[:0]
	for _, router := range routers {
		name, _ := router["name"].(string)
		provider, _ := router["provider"].(string)
		if name == "" || provider == "internal" {
			continue
		}
		if _, ok := own[name]; ok {
			continue
		}
		originals = append(originals, router)
	}
	return originals, nil
}

// When names coincide, keep the first by full name for copying.
func runningRoutersByID(routers []map[string]interface{}) map[string]interface{} {
	byID := make(map[string]interface{}, len(routers))
	for _, router := range routers {
		name, _ := router["name"].(string)
		id := util.NormalizeID(name)
		if _, taken := byID[id]; taken {
			continue
		}
		byID[id] = router
	}
	return byID
}

// dropUnchangedRouters removes each copy the merge left as it was built: a
// resource whose settings came to nothing, such as secure headers with the
// global switch off, has no reason to stand in front of the original.
func dropUnchangedRouters(config *ProxiedTraefikConfig, built map[string][]byte) error {
	for name, before := range built {
		after, err := json.Marshal(config.HTTP.Routers[name])
		if err != nil {
			return fmt.Errorf("failed to compare router %s: %w", name, err)
		}
		if string(after) == string(before) {
			delete(config.HTTP.Routers, name)
		}
	}
	return nil
}

// snapshotRouters records the routers named in owned as they are now, for
// dropUnchangedRouters to compare against.
func snapshotRouters(config *ProxiedTraefikConfig, owned map[string]string) (map[string][]byte, error) {
	built := make(map[string][]byte, len(owned))
	for _, name := range owned {
		if _, done := built[name]; done {
			continue
		}
		raw, err := json.Marshal(config.HTTP.Routers[name])
		if err != nil {
			return nil, fmt.Errorf("failed to record router %s: %w", name, err)
		}
		built[name] = raw
	}
	return built, nil
}
