package services

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

// applyResourceOverrides applies middleware assignments and other overrides to
// routers. owned, in standalone mode, names the router this service built for
// a resource; that router's priority was set when it was built.
func (cp *ConfigProxy) applyResourceOverrides(config *ProxiedTraefikConfig, state *mergeState, resources []*resourceData, mtlsCfg *mtlsConfigData, securityCfg *securityConfigData, owned map[string]string) {
	for _, resource := range resources {
		var routerKey string
		var router map[string]interface{}
		ownRouter := false
		if name, ok := owned[resource.ID]; ok {
			if r, ok := config.HTTP.Routers[name].(map[string]interface{}); ok {
				routerKey, router, ownRouter = name, r, true
			}
		}

		// In standalone mode a resource's only router is the one built for
		// it. Looking further, by host, would find another resource's copy
		// and put this resource's settings on it.
		if owned != nil && !ownRouter {
			continue
		}

		// First try to find router by pangolin_router_id (direct match)
		if routerKey == "" {
			routerKey, router = cp.findRouterByPangolinID(config.HTTP.Routers, resource.PangolinRouterID)
		}

		// Fall back to host matching if no direct match found. A browser
		// gateway's routers are named, never guessed: one that is gone
		// (maintenance) has no stand-in. Nor does a host whose router was
		// held back: upstream it had more routers than are left.
		if routerKey == "" && !hostFallbackAllowed(state, resource) {
			slog.Debug("the resource's router is not served, and it is not matched by host",
				slog.String("resource", resource.ID), slog.String("router", resource.PangolinRouterID), slog.String("host", resource.Host))
			continue
		}
		if routerKey == "" {
			routerKey, router = cp.findMatchingRouter(config.HTTP.Routers, resource.Host)
		}

		if routerKey == "" {
			// No matching router found, might need to create one
			slog.Debug("no router in the configuration matches the resource", slog.String("resource", resource.ID),
				slog.String("router", resource.PangolinRouterID), slog.String("host", resource.Host))
			continue
		}

		// Build middleware list (mTLS first, then secure headers, then custom headers, then assigned)
		newMiddlewares := cp.applyRouterTLS(config, state, resource, routerKey, router, mtlsCfg, securityCfg != nil && securityCfg.PostQuantumOnly, ownRouter)

		// Add secure headers middleware if enabled for this resource
		if resource.SecureHeadersEnabled && securityCfg != nil && securityCfg.SecureHeadersEnabled {
			if name, entry := secureHeadersMiddleware(resource, securityCfg); entry != nil &&
				state.add(config.HTTP.Middlewares, objectKindMiddleware, name, resource.ID, entry) {
				newMiddlewares = append(newMiddlewares, name)
			}
		}

		// Add custom headers middleware if configured
		if resource.CustomHeaders != "" && resource.CustomHeaders != "{}" && resource.CustomHeaders != "null" {
			var headersMap map[string]string
			if err := json.Unmarshal([]byte(resource.CustomHeaders), &headersMap); err == nil && len(headersMap) > 0 {
				middlewareName := util.TraefikObjectName(fmt.Sprintf("%s-customheaders", resource.ID))
				entry := map[string]interface{}{
					"headers": map[string]interface{}{"customRequestHeaders": headersMap},
				}
				if state.add(config.HTTP.Middlewares, objectKindMiddleware, middlewareName, resource.ID, entry) {
					newMiddlewares = append(newMiddlewares, middlewareName)
				}
			}
		}

		// Build a combined list of internal + external middlewares sorted by priority
		var allAssigned []assignedMiddleware
		for _, mw := range resource.Middlewares {
			// The router must name the middleware the way the configuration
			// declares it, which is the sanitised id. Naming it by its display
			// name is what left a chain built in the UI pointing at nothing.
			objectName := util.TraefikObjectName(mw.ID)
			if objectName == "" {
				notice(&cp.notices, "assigned-name:"+resource.ID+":"+mw.ID,
					"an assigned middleware is left off the router because its id has no character Traefik accepts in a name; recreate the middleware",
					slog.String("resource", resource.ID), slog.String("middleware", mw.Name), slog.String("middleware_id", mw.ID))
				continue
			}
			if state.isRefused(objectName) {
				// The upstream owns this name; attaching it would run the
				// upstream's middleware in place of the one assigned.
				continue
			}
			allAssigned = append(allAssigned, assignedMiddleware{Name: objectName, Priority: mw.Priority})
		}
		for _, ext := range resource.ExternalMiddlewares {
			allAssigned = append(allAssigned, assignedMiddleware{Name: ext.Name, Priority: ext.Priority, External: true})
		}
		sortAssigned(allAssigned)
		allAssigned = cp.dropEntrypointDuplicates(config, state, resource, routerKey, router, allAssigned)

		// Add all assigned middlewares (internal by ID, external by name)
		for _, entry := range allAssigned {
			newMiddlewares = append(newMiddlewares, entry.Name)
		}

		// Get existing middlewares from router
		existingMiddlewares := cp.getRouterMiddlewares(router)

		// Merge middlewares (MW-manager additions first, then existing)
		finalMiddlewares := newMiddlewares
		for _, em := range existingMiddlewares {
			// Avoid duplicates
			found := false
			for _, nm := range newMiddlewares {
				if em == nm || (ownRouter && nm == resourceMTLSName(resource.ID) && em == nm+"@http") {
					found = true
					break
				}
			}
			if !found {
				finalMiddlewares = append(finalMiddlewares, em)
			}
		}

		cp.warnAboutRepeatedPluginsOn(config, state, resource.ID, routerKey, router, finalMiddlewares, allAssigned)

		// Update router
		if len(finalMiddlewares) > 0 {
			router["middlewares"] = finalMiddlewares
		}

		// A priority the operator chose wins over the upstream's. Any other
		// stored value is a copy of the upstream's and may be out of date.
		if resource.RouterPriorityManual && !ownRouter {
			router["priority"] = resource.RouterPriority
		}

		// Update custom service if configured
		if resource.CustomServiceID.Valid && resource.CustomServiceID.String != "" && !state.isRefused(resource.CustomServiceID.String) {
			router["service"] = resource.CustomServiceID.String
		}

		config.HTTP.Routers[routerKey] = router

		slog.Debug("applied the resource's settings to its router", slog.String("router", routerKey), slog.String("resource", resource.ID))
	}
}

// resourceMTLSMiddleware builds a resource's mtlswhitelist middleware.
func resourceMTLSMiddleware(resource *resourceData, mtlsCfg *mtlsConfigData, notices *logging.Notices) (string, map[string]interface{}) {

	pluginConfig := map[string]interface{}{
		"caFiles": []string{mtlsCfg.CACertPath},
	}

	if len(mtlsCfg.Rules) > 0 {
		pluginConfig["rules"] = append([]interface{}{}, mtlsCfg.Rules...)
	}
	if len(mtlsCfg.RequestHeaders) > 0 {
		pluginConfig["requestHeaders"] = mtlsCfg.RequestHeaders
	}
	if mtlsCfg.RejectMessage != "" || mtlsCfg.RejectCode > 0 {
		code := mtlsCfg.RejectCode
		if code == 0 {
			code = 403
		}
		entry := map[string]interface{}{
			"code": code,
		}
		if mtlsCfg.RejectMessage != "" {
			entry["message"] = mtlsCfg.RejectMessage
		}
		pluginConfig["rejectMessage"] = entry
	}
	if mtlsCfg.RefreshInterval != "" {
		pluginConfig["refreshInterval"] = mtlsCfg.RefreshInterval
	}
	// Left out while nothing is revoked, so the configuration of an install
	// that never revoked anything stays as it was.
	if len(mtlsCfg.RevokedSerials) > 0 {
		pluginConfig["revokedSerials"] = append([]string{}, mtlsCfg.RevokedSerials...)
	}

	// Resource-level overrides
	if resource.MTLSRules.Valid && strings.TrimSpace(resource.MTLSRules.String) != "" {
		// An empty list is what the screen saves when the rules field is left
		// blank, which means "use the shared rules".
		var rules []interface{}
		if err := json.Unmarshal([]byte(resource.MTLSRules.String), &rules); err == nil {
			if len(rules) > 0 {
				pluginConfig["rules"] = rules
			}
		} else {
			notice(notices, "mtls-rules:"+resource.ID, "the resource's mTLS rules are not valid JSON, so they are left out; save them again in the mTLS settings",
				slog.String("resource", resource.ID), slog.String("error", err.Error()))
		}
	}

	if resource.MTLSRequestHdrs.Valid && strings.TrimSpace(resource.MTLSRequestHdrs.String) != "" {
		var headers map[string]string
		if err := json.Unmarshal([]byte(resource.MTLSRequestHdrs.String), &headers); err == nil && len(headers) > 0 {
			pluginConfig["requestHeaders"] = headers
		} else if err != nil {
			notice(notices, "mtls-headers:"+resource.ID, "the resource's mTLS request headers are not valid JSON, so they are left out; save them again in the mTLS settings",
				slog.String("resource", resource.ID), slog.String("error", err.Error()))
		}
	}

	// Reject message + code
	if (resource.MTLSRejectMsg.Valid && strings.TrimSpace(resource.MTLSRejectMsg.String) != "") || resource.MTLSRejectCode.Valid {
		code := mtlsCfg.RejectCode
		if resource.MTLSRejectCode.Valid {
			code = int(resource.MTLSRejectCode.Int64)
		}
		if code == 0 {
			code = 403
		}
		entry := map[string]interface{}{
			"code": code,
		}
		// A blank message of the resource's own keeps the shared one.
		if resource.MTLSRejectMsg.Valid && strings.TrimSpace(resource.MTLSRejectMsg.String) != "" {
			entry["message"] = resource.MTLSRejectMsg.String
		} else if mtlsCfg.RejectMessage != "" {
			entry["message"] = mtlsCfg.RejectMessage
		}
		pluginConfig["rejectMessage"] = entry
	}

	if resource.MTLSRefresh.Valid && strings.TrimSpace(resource.MTLSRefresh.String) != "" {
		pluginConfig["refreshInterval"] = resource.MTLSRefresh.String
	}

	if resource.MTLSExternal.Valid && strings.TrimSpace(resource.MTLSExternal.String) != "" {
		var external map[string]interface{}
		if err := json.Unmarshal([]byte(resource.MTLSExternal.String), &external); err == nil {
			pluginConfig["externalData"] = external
		} else {
			notice(notices, "mtls-external:"+resource.ID, "the resource's mTLS external data is not valid JSON, so it is left out; save it again in the mTLS settings",
				slog.String("resource", resource.ID), slog.String("error", err.Error()))
		}
	}

	// An empty object here, such as the {} saved for an External Data field
	// left blank, would reach Traefik as an empty string and disable the route.
	dropEmptyPluginValues(pluginConfig)

	middlewareName := resourceMTLSName(resource.ID)
	return middlewareName, map[string]interface{}{
		"plugin": map[string]interface{}{
			"mtlswhitelist": pluginConfig,
		},
	}
}

// secureHeadersMiddleware builds a resource's secure headers middleware, or
// returns a nil entry when no header is configured.
func secureHeadersMiddleware(resource *resourceData, securityCfg *securityConfigData) (string, map[string]interface{}) {

	customResponseHeaders := make(map[string]string)

	// Only add headers that have values configured
	if securityCfg.SecureHeaders.XContentTypeOptions != "" {
		customResponseHeaders["X-Content-Type-Options"] = securityCfg.SecureHeaders.XContentTypeOptions
	}
	if securityCfg.SecureHeaders.XFrameOptions != "" {
		customResponseHeaders["X-Frame-Options"] = securityCfg.SecureHeaders.XFrameOptions
	}
	if securityCfg.SecureHeaders.XXSSProtection != "" {
		customResponseHeaders["X-XSS-Protection"] = securityCfg.SecureHeaders.XXSSProtection
	}
	if securityCfg.SecureHeaders.HSTS != "" {
		customResponseHeaders["Strict-Transport-Security"] = securityCfg.SecureHeaders.HSTS
	}
	if securityCfg.SecureHeaders.ReferrerPolicy != "" {
		customResponseHeaders["Referrer-Policy"] = securityCfg.SecureHeaders.ReferrerPolicy
	}
	if securityCfg.SecureHeaders.CSP != "" {
		customResponseHeaders["Content-Security-Policy"] = securityCfg.SecureHeaders.CSP
	}
	if securityCfg.SecureHeaders.PermissionsPolicy != "" {
		customResponseHeaders["Permissions-Policy"] = securityCfg.SecureHeaders.PermissionsPolicy
	}

	// Skip if no headers configured
	if len(customResponseHeaders) == 0 {
		return "", nil
	}

	middlewareName := util.TraefikObjectName(fmt.Sprintf("%s-secureheaders", resource.ID))
	return middlewareName, map[string]interface{}{
		"headers": map[string]interface{}{
			"customResponseHeaders": customResponseHeaders,
		},
	}
}

// assignedMiddleware is a middleware assigned to a resource, made here or
// named from another provider (External).
type assignedMiddleware struct {
	Name     string
	Priority int
	External bool
}

// sortAssigned puts a resource's assigned middlewares in the order they run:
// the highest priority first. Equal priorities used to keep the order the
// database returned them in, which can change, so an authentication step and
// a header middleware could swap places between two builds. A tie now puts
// the middlewares made here before those from other providers, then sorts by
// name, so the same assignments always give the same chain.
func sortAssigned(list []assignedMiddleware) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
		if a.External != b.External {
			return !a.External
		}
		return a.Name < b.Name
	})
}

// dropEntrypointDuplicates leaves out a middleware the router's entry points
// already add, because Traefik would run it twice. It does so only when
// Traefik itself confirmed, in a recent read, that every entry point of the
// router adds it and that it works: Traefik attaches entry point middlewares
// per entry point, so leaving it out on a router that is also on another
// entry point, or on what the static file alone says, would remove a
// protection. Anything short of that keeps the middleware and warns. One of
// the same kind is kept with a notice.
func (cp *ConfigProxy) dropEntrypointDuplicates(config *ProxiedTraefikConfig, state *mergeState, resource *resourceData,
	routerKey string, router map[string]interface{}, assigned []assignedMiddleware) []assignedMiddleware {
	if cp.entrypoints == nil {
		return assigned
	}
	snapshot := cp.entrypoints()
	entrypoints := routerEntrypoints(router)
	added := snapshot.Middlewares(entrypoints)
	if len(entrypoints) == 0 {
		added = snapshot.Middlewares(snapshot.names())
	}
	if len(added) == 0 {
		return assigned
	}
	now := cp.clock()
	kept := assigned[:0:0]
	for _, entry := range assigned {
		ref := QualifyRef(entry.Name, "http")
		kind := snapshot.KindOf(ref)
		if !entry.External {
			if definition, ok := config.HTTP.Middlewares[entry.Name].(map[string]interface{}); ok {
				kind = MiddlewareKind(definition)
			}
			if members := chainMembers(config.HTTP.Middlewares, snapshot, entry.Name); len(members) > 0 {
				warnAboutEntrypointMiddlewaresInChain(state, resource.ID, routerKey, ref, members, added, func(member string) bool {
					return snapshot.Coverage(entrypoints, member, now) == CoverageFull
				})
			}
		}
		warn := func(code, message string) {
			state.warn(ProxyWarning{ResourceID: resource.ID, Router: routerKey, Middleware: ref, Code: code, Message: message})
		}
		switch snapshot.Coverage(entrypoints, ref, now) {
		case CoverageFull:
			state.omitOn(snapshot.ReadAt.Add(EntrypointFreshFor))
			warn(EntrypointDuplicate, fmt.Sprintf("Every entry point of this router already adds %s, so it is not added to this router a second time.", ref))
			continue
		case CoveragePartial:
			warn(EntrypointPartial, fmt.Sprintf("Only some entry points of this router add %s, so it stays on the router, "+
				"where it also runs on the others. On the entry points that add it, it runs twice.", ref))
		case CoverageUnconfirmed:
			warn(EntrypointUnconfirmed, fmt.Sprintf("An entry point of this router is said to add %s, but Traefik has not confirmed "+
				"just now that it does and that it works, so it stays on the router. If the entry point does add it, it runs twice.", ref))
		}
		for _, mw := range added {
			if mw.Ref != ref && kind != "" && mw.Kind == kind {
				warn(EntrypointSameKind, fmt.Sprintf("The entry point already adds %s, of the same kind as %s, so both run on this router. "+
					"Remove one unless running both is what you want.", mw.Ref, ref))
			}
		}
		kept = append(kept, entry)
	}
	return kept
}

// warnAboutRepeatedPluginsOn warns when the router runs one plugin as two or
// more middlewares. It only warns: what is served stays as built.
func (cp *ConfigProxy) warnAboutRepeatedPluginsOn(config *ProxiedTraefikConfig, state *mergeState, resourceID, routerKey string,
	router map[string]interface{}, served []string, assigned []assignedMiddleware) {
	var snapshot *EntrypointSnapshot
	if cp.entrypoints != nil {
		snapshot = cp.entrypoints()
	}
	checked := map[string]bool{}
	if snapshot != nil {
		for _, entry := range assigned {
			checked[QualifyRef(entry.Name, "http")] = true
		}
	}
	instances := routerPluginInstances(config.HTTP.Middlewares, snapshot, routerEntrypoints(router), served, checked)
	warnAboutRepeatedPlugins(state, resourceID, routerKey, instances)
}

// routerEntrypoints returns a router's entry points as strings.
func routerEntrypoints(router map[string]interface{}) []string {
	var out []string
	switch list := router["entryPoints"].(type) {
	case []interface{}:
		for _, item := range list {
			if name, ok := item.(string); ok {
				out = append(out, name)
			}
		}
	case []string:
		out = append(out, list...)
	}
	return out
}

// hostFallbackAllowed reports whether a resource whose router is not in the
// configuration may be matched to one by its host.
func hostFallbackAllowed(state *mergeState, resource *resourceData) bool {
	if _, gateway := models.ClassifyRouter(resource.SourceType, resource.PangolinRouterID); gateway {
		return false
	}
	_, held := state.heldHosts[resource.Host]
	return !held
}
