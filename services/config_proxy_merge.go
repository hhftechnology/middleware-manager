package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// mergeMiddlewareManagerConfig merges this service's own additions into the
// base configuration: the middlewares and services a resource is assigned,
// the TLS options mTLS and TLS hardening need, and the per-router overrides.
//
// Routers and services in the base configuration belong to whoever produced
// it. In Pangolin mode they are Pangolin's and are amended, never replaced. In
// standalone-Traefik mode (owned is not nil) the base holds this service's
// copies of the routers its resources change, and owned names each resource's
// copy. Every middleware and every service created here is served then, not
// only the assigned ones, because a router of Traefik's own may reference any
// of them by name with the `@http` provider suffix.
//
// It returns the overrides it left out and the resources it found under
// Pangolin's own mutual TLS.
func (cp *ConfigProxy) mergeMiddlewareManagerConfig(config *ProxiedTraefikConfig, owned map[string]string) ([]ProxyWarning, []string, error) {
	state := newMergeState(config)

	// Load resources and their middleware assignments
	resources, dormant, err := cp.fetchResourceSnapshot(context.Background())
	if err != nil {
		return nil, nil, fmt.Errorf("failed to fetch resources: %w", err)
	}

	// A source switch does not transfer assignments across providers.
	otherSource := models.PangolinAPI
	if owned == nil {
		otherSource = models.TraefikAPI
	}
	resources = slices.DeleteFunc(resources, func(resource *resourceData) bool {
		return resource.SourceType == string(otherSource)
	})

	var gatewayRouters map[string]*resourceData
	if owned == nil {
		if err := cp.validateProtectedRouterBindings(config.HTTP.Routers, resources); err != nil {
			return nil, nil, err
		}
		resources = append(resources, cp.returningResources(config, state, resources, dormant)...)
		resources, gatewayRouters = cp.gatewayMTLSResources(config.HTTP.Routers, resources, dormant)
	}

	// Load global security config
	securityCfg, err := cp.loadSecurityConfig()
	if err != nil {
		notice(&cp.notices, "security-config", "the security settings could not be read, so hardened TLS and secure headers are not applied",
			slog.String("error", err.Error()))
		securityCfg = nil
	}

	assignedMiddlewareIDs := make(map[string]struct{})
	assignedServiceIDs := make(map[string]struct{})
	hasMTLSResources := false

	for _, res := range resources {
		if res.MTLSEnabled {
			hasMTLSResources = true
		}
		for _, mw := range res.Middlewares {
			assignedMiddlewareIDs[mw.ID] = struct{}{}
		}
		if res.CustomServiceID.Valid && res.CustomServiceID.String != "" {
			assignedServiceIDs[res.CustomServiceID.String] = struct{}{}
		}
	}

	var mtlsCfg *mtlsConfigData
	if hasMTLSResources {
		cfg, err := cp.loadGlobalMTLSConfig()
		if err != nil {
			return nil, nil, fmt.Errorf("failed to load global mTLS config: %w", err)
		}
		mtlsCfg = cfg
		if mtlsCfg != nil {
			cp.addMTLSWarnings(state, time.Now())
		}
	}

	if owned != nil {
		if err := cp.addStandaloneDefinitions(assignedMiddlewareIDs, assignedServiceIDs); err != nil {
			return nil, nil, err
		}
	}

	// Only add MW-manager middlewares that are assigned to resources/routers,
	// and those an entry point names on this provider (name@http), which
	// Traefik needs defined whether or not a resource has them, or it turns
	// off every router on that entry point.
	var entrypointNames map[string]struct{}
	if owned == nil {
		entrypointNames = cp.entrypointHTTPNames()
	}
	if len(assignedMiddlewareIDs) > 0 || len(entrypointNames) > 0 {
		if err := cp.applyMiddlewares(config, state, assignedMiddlewareIDs, entrypointNames); err != nil {
			return nil, nil, fmt.Errorf("failed to apply middlewares: %w", err)
		}
	}

	// Add the definitions of the services those resources point at. Without
	// this, applyResourceOverrides sets a router's service to a custom service
	// id whose definition is nowhere in the config, and Traefik drops the
	// router for referencing a service it does not know.
	if len(assignedServiceIDs) > 0 {
		if err := cp.applyServices(config, state, assignedServiceIDs); err != nil {
			return nil, nil, fmt.Errorf("failed to apply services: %w", err)
		}
	}

	// Apply resource-specific overrides (middleware attachments, priorities, headers, mtls, security)
	if len(resources) > 0 {
		cp.applyResourceOverrides(config, state, resources, mtlsCfg, securityCfg, owned)
	}
	if mtlsCfg != nil && len(gatewayRouters) > 0 {
		cp.holdUnprotectedGateways(config, state, gatewayRouters)
	}

	// Never make an unguarded original routable, even through an option
	// emitted for a different resource. An unresolved option fails closed.
	if owned != nil && len(config.unsafeOrigins) != 0 {
		delete(config.TLS.Options, mtlsVerifyOption)
		for _, warning := range config.unsafeOrigins {
			state.warn(warning)
		}
	}

	// Sanitize mtlswhitelist requestHeaders to ensure map type (Traefik plugin is strict)
	cp.sanitizeMTLSWhitelist(config, state.ours)

	config.omitUntil = state.omitUntil
	return state.sortedWarnings(), state.sortedPangolinMTLS(), nil
}

// addStandaloneDefinitions adds to the wanted sets every middleware and every
// service created in this service, for standalone mode. Services the service
// watcher recorded from the upstream are left out: they are Traefik's own, and
// serving them again under this provider would only shadow them.
func (cp *ConfigProxy) addStandaloneDefinitions(middlewareIDs, serviceIDs map[string]struct{}) error {
	records, _, err := loadMiddlewareRecords(cp.db, &cp.notices)
	if err != nil {
		return err
	}
	for _, rec := range records {
		middlewareIDs[rec.ID] = struct{}{}
	}

	rows, err := cp.db.Query("SELECT id FROM services WHERE source_type = 'manual'")
	if err != nil {
		return fmt.Errorf("failed to list the services created here: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("failed to read a service id: %w", err)
		}
		serviceIDs[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("failed to list the services created here: %w", err)
	}
	return nil
}

// entrypointHTTPNames returns the object names the entry points name on this
// provider ("edge@http" gives "edge"), from whatever the reader last read: a
// definition served on that evidence takes nothing off a router.
func (cp *ConfigProxy) entrypointHTTPNames() map[string]struct{} {
	if cp.entrypoints == nil {
		return nil
	}
	snapshot := cp.entrypoints()
	if snapshot == nil {
		return nil
	}
	names := map[string]struct{}{}
	for _, ep := range snapshot.Entrypoints {
		for _, mw := range ep.Middlewares {
			if name, ours := strings.CutSuffix(mw.Ref, "@http"); ours && name != "" {
				names[name] = struct{}{}
			}
		}
	}
	return names
}

// applyMiddlewares adds custom middlewares from the database
//
// entrypointNames are object names an entry point names on this provider; a
// middleware made here under one of them is served as if it were assigned.
func (cp *ConfigProxy) applyMiddlewares(config *ProxiedTraefikConfig, state *mergeState, allowedIDs, entrypointNames map[string]struct{}) error {
	records, index, err := loadMiddlewareRecords(cp.db, &cp.notices)
	if err != nil {
		return err
	}
	// An entry point may name one by the name a person gave it rather than
	// the name it is served under (its id). That name is served as a chain of
	// the one middleware, unless another provider's object already has it.
	aliases := map[string]string{}
	if len(entrypointNames) > 0 {
		allowedIDs = maps.Clone(allowedIDs)
		byObjectName := make(map[string]string, len(records))
		for _, rec := range records {
			byObjectName[rec.ObjectName] = rec.ID
		}
		for name := range entrypointNames {
			objectName, found := index[name]
			id, ours := byObjectName[objectName]
			if !found || !ours {
				continue
			}
			allowedIDs[id] = struct{}{}
			if name != objectName {
				aliases[name] = objectName
			}
		}
	}

	// A chain is served with the middlewares it references, which are not
	// themselves assigned to the resource.
	wanted := withChainMembers(records, index, allowedIDs)

	for _, rec := range records {
		if _, ok := wanted[rec.ID]; !ok {
			continue
		}

		if !state.add(config.HTTP.Middlewares, objectKindMiddleware, rec.ObjectName, "", middlewareEntryFor(rec, index)) {
			continue
		}
		state.names[rec.ObjectName] = rec.Name
		if !cp.fileConfig {
			warnFileReferences(state, rec, index)
		}

		slog.Debug("added a middleware to the configuration", slog.String("middleware", rec.Name),
			slog.String("id", rec.ID), slog.String("type", rec.Type), slog.String("object", rec.ObjectName))
	}

	for _, alias := range slices.Sorted(maps.Keys(aliases)) {
		target := aliases[alias]
		if _, served := config.HTTP.Middlewares[target]; !served || !state.isOurs(target) {
			continue
		}
		state.add(config.HTTP.Middlewares, objectKindMiddleware, alias, "",
			map[string]interface{}{"chain": map[string]interface{}{"middlewares": []interface{}{target}}})
	}

	return nil
}

// warnFileReferences reports each member of a chain that names one of this
// service's middlewares on Traefik's file provider. With file output off this
// service serves its middlewares on the HTTP provider only, so Traefik finds
// no "<name>@file" and drops every router that uses the chain. The reference
// is still served as written, because a file provider the operator runs may
// declare that name.
func warnFileReferences(state *mergeState, rec middlewareRecord, index map[string]string) {
	seen := map[string]struct{}{}
	for _, ref := range chainReferences(rec) {
		name, onFile := strings.CutSuffix(ref, "@file")
		objectName, ours := index[name]
		if _, done := seen[ref]; !onFile || !ours || done {
			continue
		}
		seen[ref] = struct{}{}
		state.warn(ProxyWarning{
			Middleware: rec.ObjectName,
			Code:       warnFileReference,
			Message: fmt.Sprintf("Chain %q lists %q. This service serves that middleware as %q, and file output is off, "+
				"so Traefik drops the routers using this chain unless your own file provider declares %q. "+
				"Remove the @file suffix to use this service's middleware.", rec.Name, ref, objectName+"@http", name),
		})
	}
}

// applyServices adds the custom services in allowedIDs to the config.
//
// Only the services a resource actually points at are added, for the same
// reason applyMiddlewares restricts itself to assigned middlewares: the
// services table also holds entries discovered from the upstream provider, and
// writing all of them back would overwrite the upstream definition of any
// service whose id collides.
func (cp *ConfigProxy) applyServices(config *ProxiedTraefikConfig, state *mergeState, allowedIDs map[string]struct{}) error {
	rows, err := cp.db.Query("SELECT id, name, type, config FROM services")
	if err != nil {
		return fmt.Errorf("failed to fetch services: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id, name, typ, configStr string
		if err := rows.Scan(&id, &name, &typ, &configStr); err != nil {
			notice(&cp.notices, "service-scan", "a stored service could not be read, so it is left out", slog.String("error", err.Error()))
			continue
		}

		if _, ok := allowedIDs[id]; !ok {
			continue
		}

		var serviceConfig map[string]interface{}
		if err := json.Unmarshal([]byte(configStr), &serviceConfig); err != nil {
			notice(&cp.notices, "service-config:"+id, "a custom service's stored configuration is not valid JSON, so it is left out; save it again in the services screen",
				slog.String("service", name), slog.String("id", id), slog.String("error", err.Error()))
			continue
		}

		// Use the centralized processing logic from models package
		serviceConfig = models.ProcessServiceConfig(typ, serviceConfig)

		// Determine protocol based on service type and config
		protocol := cp.determineServiceProtocol(typ, serviceConfig)

		serviceEntry := map[string]interface{}{typ: serviceConfig}

		// No stored service says it is UDP: a UDP server is written as an
		// address, the same as a TCP one, so both are served as TCP. The
		// services screen would need a protocol choice to tell them apart.
		section := config.HTTP.Services
		if protocol == "tcp" {
			section = config.TCP.Services
		}
		if !state.add(section, objectKindService, id, "", serviceEntry) {
			continue
		}

		slog.Debug("added a service to the configuration", slog.String("id", id), slog.String("type", typ), slog.String("protocol", protocol))
	}

	return rows.Err()
}

// determineServiceProtocol determines which protocol section a service belongs to
func (cp *ConfigProxy) determineServiceProtocol(serviceType string, config map[string]interface{}) string {
	if serviceType == string(models.LoadBalancerType) {
		if servers, ok := config["servers"].([]interface{}); ok {
			for _, s := range servers {
				if serverMap, ok := s.(map[string]interface{}); ok {
					if _, hasAddress := serverMap["address"]; hasAddress {
						return "tcp"
					}
					if _, hasURL := serverMap["url"]; hasURL {
						return "http"
					}
				}
			}
		}
	}
	return "http"
}
