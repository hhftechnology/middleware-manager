package services

import (
	"encoding/json"
	"reflect"
)

// OrderedRouter represents a Traefik HTTP router with the fields this service
// knows in the order the upstream writes them, and everything else after.
//
// Extra carries every field that is not named here: `observability`,
// `ruleSyntax`, anything a newer Pangolin or Traefik adds. It is not optional
// polish. This type replaces the router in the response, so a field missing
// from it is a field removed from the configuration Traefik receives, and the
// router silently loses behaviour the operator configured somewhere else.
type OrderedRouter struct {
	EntryPoints []string
	Middlewares []string
	Service     string
	Rule        string
	Priority    int
	TLS         *OrderedTLSConfig
	// Raw holds the upstream's own value for a named field whose shape this
	// service does not model: `tls: true` from a provider that writes it that
	// way, a priority sent as a string, entry points sent as one name instead
	// of a list. The value is written in that field's place, unexamined.
	// Dropping it would quietly discard what the operator configured, and
	// reshaping it would answer something the upstream never said.
	Raw   map[string]interface{}
	Extra map[string]interface{}
}

// MarshalJSON writes the known fields in the upstream's order, then the rest.
func (r *OrderedRouter) MarshalJSON() ([]byte, error) {
	var tlsValue interface{}
	if r.TLS != nil {
		tlsValue = r.TLS
	}
	return marshalOrderedObject([]orderedField{
		rawOr(r.Raw, "entryPoints", r.EntryPoints, len(r.EntryPoints) == 0),
		rawOr(r.Raw, "middlewares", r.Middlewares, len(r.Middlewares) == 0),
		rawOr(r.Raw, "service", r.Service, r.Service == ""),
		rawOr(r.Raw, "rule", r.Rule, r.Rule == ""),
		rawOr(r.Raw, "priority", r.Priority, r.Priority == 0),
		rawOr(r.Raw, "tls", tlsValue, tlsValue == nil),
	}, r.Extra)
}

// OrderedTLSConfig represents a router's TLS block, unknown fields included.
type OrderedTLSConfig struct {
	CertResolver string
	Domains      []interface{}
	Options      string
	// Raw serves the same purpose as OrderedRouter.Raw: a field whose shape
	// this service does not model is written as the upstream sent it.
	Raw   map[string]interface{}
	Extra map[string]interface{}
}

// MarshalJSON writes the known fields in the upstream's order, then the rest.
func (t *OrderedTLSConfig) MarshalJSON() ([]byte, error) {
	return marshalOrderedObject([]orderedField{
		rawOr(t.Raw, "certResolver", t.CertResolver, t.CertResolver == ""),
		rawOr(t.Raw, "domains", t.Domains, len(t.Domains) == 0),
		rawOr(t.Raw, "options", t.Options, t.Options == ""),
	}, t.Extra)
}

// OrderedMiddleware represents a middleware, unknown fields included.
//
// The three named fields are the ones Pangolin emits first; a middleware of any
// other type carries its configuration in Extra and reaches Traefik unchanged.
type OrderedMiddleware struct {
	RedirectScheme map[string]interface{}
	Plugin         map[string]interface{}
	Headers        map[string]interface{}
	Extra          map[string]interface{}
}

// MarshalJSON writes the known fields in the upstream's order, then the rest.
func (m *OrderedMiddleware) MarshalJSON() ([]byte, error) {
	return marshalOrderedObject([]orderedField{
		{name: "redirectScheme", value: m.RedirectScheme, omit: m.RedirectScheme == nil},
		{name: "plugin", value: m.Plugin, omit: m.Plugin == nil},
		{name: "headers", value: m.Headers, omit: m.Headers == nil},
	}, m.Extra)
}

// normalizeRouterOrder converts all HTTP routers to OrderedRouter structs
// to ensure consistent JSON field ordering matching Pangolin's output.
func (cp *ConfigProxy) normalizeRouterOrder(config *ProxiedTraefikConfig) {
	if config == nil || config.HTTP == nil || config.HTTP.Routers == nil {
		return
	}

	for routerKey, routerVal := range config.HTTP.Routers {
		router, ok := routerVal.(map[string]interface{})
		if !ok {
			continue
		}

		ordered := cp.mapToOrderedRouter(router)
		// A router whose TLS this service left as the upstream sent it keeps
		// the upstream's bytes for it.
		if raw, ok := config.HTTP.routerTLS[routerKey]; ok {
			var sent interface{}
			if json.Unmarshal(raw, &sent) == nil && reflect.DeepEqual(sent, router["tls"]) {
				ordered.keepRaw("tls", raw)
			}
		}
		config.HTTP.Routers[routerKey] = ordered
	}
}

// mapToOrderedRouter converts a router map to OrderedRouter, keeping every
// field it does not name in Extra.
func (cp *ConfigProxy) mapToOrderedRouter(router map[string]interface{}) *OrderedRouter {
	ordered := &OrderedRouter{
		Extra: collectExtra(router, "entryPoints", "middlewares", "service", "rule", "priority", "tls"),
	}

	// EntryPoints
	if eps, ok := router["entryPoints"]; ok {
		if list, ok := stringList(eps); ok && len(list) > 0 {
			ordered.EntryPoints = list
		} else {
			// An empty list the upstream sent is kept as it stands: a field
			// written out as absent is not the field that arrived.
			ordered.keepRaw("entryPoints", eps)
		}
	}

	// Middlewares
	if mws, ok := router["middlewares"]; ok {
		if list, ok := stringList(mws); ok && len(list) > 0 {
			ordered.Middlewares = list
		} else {
			ordered.keepRaw("middlewares", mws)
		}
	}

	// Service
	if svc, ok := router["service"]; ok {
		if name, ok := svc.(string); ok && name != "" {
			ordered.Service = name
		} else {
			ordered.keepRaw("service", svc)
		}
	}

	// Rule
	if rule, ok := router["rule"]; ok {
		if expr, ok := rule.(string); ok && expr != "" {
			ordered.Rule = expr
		} else {
			ordered.keepRaw("rule", rule)
		}
	}

	// Priority
	if priority, ok := router["priority"]; ok {
		parsed, readable := intValue(priority)
		if readable && parsed != 0 {
			ordered.Priority = parsed
		} else {
			ordered.keepRaw("priority", priority)
		}
	}

	// TLS. A tls value that is not an object (Traefik accepts `tls: true` from
	// some providers) is kept as it stands rather than reshaped into one.
	if tlsVal, ok := router["tls"]; ok {
		switch tls := tlsVal.(type) {
		case map[string]interface{}:
			ordered.TLS = cp.mapToOrderedTLS(tls)
		default:
			ordered.keepRaw("tls", tlsVal)
		}
	}

	return ordered
}

// keepRaw records the upstream's own value for a named field.
func (r *OrderedRouter) keepRaw(name string, value interface{}) {
	if r.Raw == nil {
		r.Raw = make(map[string]interface{}, 1)
	}
	r.Raw[name] = value
}

// keepRaw records the upstream's own value for a named field.
func (t *OrderedTLSConfig) keepRaw(name string, value interface{}) {
	if t.Raw == nil {
		t.Raw = make(map[string]interface{}, 1)
	}
	t.Raw[name] = value
}

// mapToOrderedTLS converts a map[string]interface{} TLS config to OrderedTLSConfig
func (cp *ConfigProxy) mapToOrderedTLS(tls map[string]interface{}) *OrderedTLSConfig {
	ordered := &OrderedTLSConfig{
		Extra: collectExtra(tls, "certResolver", "domains", "options"),
	}

	// CertResolver
	if cr, ok := tls["certResolver"]; ok {
		if name, ok := cr.(string); ok && name != "" {
			ordered.CertResolver = name
		} else {
			ordered.keepRaw("certResolver", cr)
		}
	}

	// Domains. Traefik's own shape is a list of objects carrying `main` and
	// `sans`, so each entry is kept whole: reading only the strings dropped
	// every domain Pangolin sends for a wildcard certificate.
	if domains, ok := tls["domains"]; ok {
		switch v := domains.(type) {
		case []interface{}:
			ordered.Domains = v
		case []string:
			for _, d := range v {
				ordered.Domains = append(ordered.Domains, d)
			}
		default:
			ordered.keepRaw("domains", domains)
		}
		if len(ordered.Domains) == 0 {
			ordered.keepRaw("domains", domains)
		}
	}

	// Options
	if opts, ok := tls["options"]; ok {
		if name, ok := opts.(string); ok && name != "" {
			ordered.Options = name
		} else {
			ordered.keepRaw("options", opts)
		}
	}

	return ordered
}

// normalizeMiddlewareOrder gives the HTTP middlewares the field order the
// upstream uses, so two renders of one configuration read the same.
//
// Every middleware goes through it, whatever its type. The conversion used to
// be skipped for anything carrying a field OrderedMiddleware did not name,
// because the conversion would have dropped that field; OrderedMiddleware now
// keeps the rest in Extra, so there is nothing left to opt out of.
func (cp *ConfigProxy) normalizeMiddlewareOrder(config *ProxiedTraefikConfig) {
	if config == nil || config.HTTP == nil || config.HTTP.Middlewares == nil {
		return
	}

	for mwKey, mwVal := range config.HTTP.Middlewares {
		mw, ok := mwVal.(map[string]interface{})
		if !ok {
			continue
		}
		config.HTTP.Middlewares[mwKey] = cp.mapToOrderedMiddleware(mw)
	}
}

// mapToOrderedMiddleware converts a middleware map to OrderedMiddleware,
// keeping every field it does not name in Extra.
func (cp *ConfigProxy) mapToOrderedMiddleware(mw map[string]interface{}) *OrderedMiddleware {
	ordered := &OrderedMiddleware{
		Extra: collectExtra(mw, "redirectScheme", "plugin", "headers"),
	}

	// RedirectScheme (comes first in Pangolin output)
	if rs, ok := mw["redirectScheme"].(map[string]interface{}); ok {
		ordered.RedirectScheme = rs
	}

	// Plugin (comes second in Pangolin output)
	if plugin, ok := mw["plugin"].(map[string]interface{}); ok {
		ordered.Plugin = plugin
	}

	// Headers (for custom headers middleware)
	if headers, ok := mw["headers"].(map[string]interface{}); ok {
		ordered.Headers = headers
	}

	return ordered
}
