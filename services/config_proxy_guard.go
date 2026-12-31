package services

import (
	"fmt"
	"sort"
	"time"
)

// The TLS options this service declares. They carry this service's prefix so
// they can never share a name with an object Pangolin sends.
const (
	mtlsVerifyOption  = "mm-mtls-verify"
	tlsHardenedOption = "mm-tls-hardened"
)

// The reasons an override was left out, as the status endpoint reports them.
const (
	warnPangolinMTLS     = "pangolin_mtls"
	warnUpstreamTLS      = "upstream_tls_options"
	warnRouterWithoutTLS = "router_without_tls"
	warnStandaloneTLS    = "standalone_tls_option"
	warnNameInUse        = "name_in_use"
	warnFileReference    = "file_provider_reference"
	// A router came back from Pangolin and more than one stored resource
	// with policies could be its own, so it is not served.
	warnReturningHeld = "returning_router_held"
	// A gateway asked for mutual TLS that cannot cover all of its routers,
	// so none of them is served.
	warnGatewayHeld      = "gateway_mtls_held"
	objectKindMiddleware = "middleware"
	objectKindService    = "service"
	objectKindTLSOption  = "TLS option"
)

// mergeState is what one merge knows about the upstream configuration it
// started from. Every object the upstream sent belongs to the upstream: this
// service may add objects beside them and amend a router's middleware list,
// priority and service when the operator asks, but it never replaces one, and
// it never changes a router's TLS settings away from what the upstream chose.
type mergeState struct {
	upstream map[string]map[string]struct{}
	// ours names the middlewares this merge added, the only ones it may
	// rewrite afterwards.
	ours map[string]struct{}
	// refused names the objects this merge did not add because the upstream
	// owns the name, so no router is pointed at the upstream's object by
	// mistake.
	refused  map[string]struct{}
	warnings []ProxyWarning
	// names maps a middleware this merge added to the name a person gave
	// it, for notices.
	names map[string]string
	// pangolinMTLS names the resources whose router uses a TLS option of
	// Pangolin's that asks for client certificates.
	pangolinMTLS map[string]struct{}
	// heldHosts names the hosts of routers this merge held back. Upstream
	// they had those routers too, so finding a router for them by host
	// would pick from fewer than Pangolin sent.
	heldHosts map[string]struct{}
	// omitUntil is when the earliest Traefik read this merge left a
	// router's own middleware out on stops counting; zero if none.
	omitUntil time.Time
}

// newMergeState records the names the upstream sent, before anything is
// added to them.
func newMergeState(config *ProxiedTraefikConfig) *mergeState {
	s := &mergeState{
		upstream: map[string]map[string]struct{}{},
		ours:     map[string]struct{}{},
		refused:  map[string]struct{}{},
		names:    map[string]string{},

		pangolinMTLS: map[string]struct{}{},
	}
	s.upstream[objectKindMiddleware] = namesOf(config.HTTP.Middlewares)
	services := namesOf(config.HTTP.Services)
	for name := range namesOf(config.TCP.Services) {
		services[name] = struct{}{}
	}
	for name := range namesOf(config.UDP.Services) {
		services[name] = struct{}{}
	}
	s.upstream[objectKindService] = services
	s.upstream[objectKindTLSOption] = namesOf(config.TLS.Options)
	return s
}

func namesOf(objects map[string]interface{}) map[string]struct{} {
	names := make(map[string]struct{}, len(objects))
	for name := range objects {
		names[name] = struct{}{}
	}
	return names
}

// claim reports whether this service may use name for an object of kind,
// which it may unless the upstream already sent one. A refused name is
// warned about once.
func (s *mergeState) claim(kind, name, resourceID string) bool {
	if _, taken := s.upstream[kind][name]; !taken {
		return true
	}
	if _, warned := s.refused[name]; !warned {
		s.warn(ProxyWarning{
			ResourceID: resourceID,
			Code:       warnNameInUse,
			Message:    fmt.Sprintf("Pangolin already has a %s named %q, so Pangolin's is kept and this one is not added.", kind, name),
		})
	}
	s.refused[name] = struct{}{}
	return false
}

// add puts entry into section under name, unless the upstream already sent an
// object of that kind with that name.
func (s *mergeState) add(section map[string]interface{}, kind, name, resourceID string, entry interface{}) bool {
	if !s.claim(kind, name, resourceID) {
		return false
	}
	section[name] = entry
	if kind == objectKindMiddleware {
		s.ours[name] = struct{}{}
	}
	return true
}

// isOurs reports whether this merge added the middleware name.
func (s *mergeState) isOurs(name string) bool {
	_, ours := s.ours[name]
	return ours
}

// isRefused reports whether name was left out because the upstream owns it.
func (s *mergeState) isRefused(name string) bool {
	_, refused := s.refused[name]
	return refused
}

// nameOf returns the name a person gave a middleware this merge added, in
// quotes, or the object's own name when it has none.
func (s *mergeState) nameOf(object string) string {
	if name := s.names[object]; name != "" {
		return fmt.Sprintf("%q", name)
	}
	return object
}

func (s *mergeState) warn(w ProxyWarning) {
	s.warnings = append(s.warnings, w)
}

// sortedWarnings returns the warnings in a stable order, so the status
// endpoint answers the same way for the same configuration.
func (s *mergeState) sortedWarnings() []ProxyWarning {
	out := append([]ProxyWarning(nil), s.warnings...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.ResourceID != b.ResourceID {
			return a.ResourceID < b.ResourceID
		}
		if a.Router != b.Router {
			return a.Router < b.Router
		}
		if a.Middleware != b.Middleware {
			return a.Middleware < b.Middleware
		}
		return a.Code < b.Code
	})
	return out
}

// defaultTLSOption is the TLS option Traefik gives a TLS router that names
// none. When the upstream declares it, such a router is using the upstream's
// settings, client certificates included, even though it names no option.
const defaultTLSOption = "default"

// effectiveTLSOption names the TLS option a router's TLS block is actually
// served with, and whether the upstream owns it. A router that names no
// option inherits the upstream's "default" when the upstream declares one.
func (s *mergeState) effectiveTLSOption(tlsConfig map[string]interface{}) (name string, upstream bool) {
	name, _ = tlsConfig["options"].(string)
	if name == "" {
		name = defaultTLSOption
		if _, declared := s.upstream[objectKindTLSOption][name]; !declared {
			return "", false
		}
	}
	_, upstream = s.upstream[objectKindTLSOption][name]
	return name, upstream
}

// routerTLSBlock says why this service may not choose a router's TLS options,
// or returns "" when it may: the router uses TLS, and the option it is served
// with, named or inherited, is not one the upstream declared. A router whose
// options the upstream chose keeps them, and Pangolin's mutual TLS in
// particular is never replaced or weakened, even when the option's name looks
// like one of this service's.
func (s *mergeState) routerTLSBlock(config *ProxiedTraefikConfig, router map[string]interface{}) (code, message string) {
	raw, present := router["tls"]
	if !present {
		return warnRouterWithoutTLS, "The router does not use TLS, so mutual TLS and hardened TLS cannot apply to it."
	}
	tlsConfig, ok := raw.(map[string]interface{})
	if !ok {
		return warnUpstreamTLS, "Pangolin set this router's TLS in a form this service does not change, so mutual TLS and hardened TLS are not applied."
	}
	current, upstream := s.effectiveTLSOption(tlsConfig)
	if current == "" {
		return "", ""
	}
	if !upstream && (current == mtlsVerifyOption || current == tlsHardenedOption) {
		return "", ""
	}
	if upstream && s.upstreamClientAuth(config, current) {
		return warnPangolinMTLS, fmt.Sprintf("Pangolin's mutual TLS is on for this resource (TLS option %q), so its TLS settings are left as Pangolin set them and this service's mutual TLS and hardened TLS are not applied.", current)
	}
	return warnUpstreamTLS, fmt.Sprintf("The router already uses the TLS option %q from Pangolin, so this service's mutual TLS and hardened TLS are not applied.", current)
}

// upstreamClientAuth reports whether option is a TLS option the upstream sent
// that asks for client certificates, which is how Pangolin's own mutual TLS
// reaches Traefik.
func (s *mergeState) upstreamClientAuth(config *ProxiedTraefikConfig, option string) bool {
	if _, upstream := s.upstream[objectKindTLSOption][option]; !upstream {
		return false
	}
	settings, ok := tlsOptionSettings(config.TLS.Options[option])
	if !ok {
		return false
	}
	return asksForClientCert(settings["clientAuth"])
}

// asksForClientCert follows Traefik's own reading of a TLS option's
// clientAuth: an explicit clientAuthType decides, NoClientCert meaning no
// client certificate is asked for, and without one a list of CA files makes
// Traefik require and verify a certificate. An empty clientAuth asks for
// nothing.
func asksForClientCert(raw interface{}) bool {
	clientAuth, ok := raw.(map[string]interface{})
	if !ok {
		return raw != nil
	}
	if kind, set := clientAuth["clientAuthType"].(string); set && kind != "" {
		return kind != "NoClientCert"
	}
	switch files := clientAuth["caFiles"].(type) {
	case []interface{}:
		return len(files) > 0
	case []string:
		return len(files) > 0
	}
	return false
}

// notePangolinMTLS records the resource when its router is served with
// Pangolin's own mutual TLS, by name or through the inherited default. It
// runs for every resource, so the screen can say a setting will not apply
// before anyone turns it on, and it decides with the same rule the merge
// uses.
func (s *mergeState) notePangolinMTLS(config *ProxiedTraefikConfig, resourceID string, router map[string]interface{}) {
	tlsConfig, ok := router["tls"].(map[string]interface{})
	if !ok {
		return
	}
	if option, upstream := s.effectiveTLSOption(tlsConfig); upstream && s.upstreamClientAuth(config, option) {
		s.pangolinMTLS[resourceID] = struct{}{}
	}
}

// sortedPangolinMTLS returns the resources under Pangolin's mutual TLS in a
// stable order, or nil when there are none.
func (s *mergeState) sortedPangolinMTLS() []string {
	if len(s.pangolinMTLS) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.pangolinMTLS))
	for id := range s.pangolinMTLS {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// ProxyWarning reports an override this service did not apply, so the
// operator can see why a setting has no effect.
type ProxyWarning struct {
	ResourceID string `json:"resource_id,omitempty"`
	Router     string `json:"router,omitempty"`
	Middleware string `json:"middleware,omitempty"`
	Code       string `json:"code"`
	Message    string `json:"message"`
}

// Warnings returns the overrides the last merge left out.
func (cp *ConfigProxy) Warnings() []ProxyWarning {
	cp.cacheMutex.RLock()
	defer cp.cacheMutex.RUnlock()
	return append([]ProxyWarning(nil), cp.warnings...)
}

// PangolinMTLSResources names, in order, the resources whose router the last
// merge found under Pangolin's own mutual TLS, whether or not anything of this
// service's was asked for them.
func (cp *ConfigProxy) PangolinMTLSResources() []string {
	cp.cacheMutex.RLock()
	defer cp.cacheMutex.RUnlock()
	return append([]string(nil), cp.pangolinMTLS...)
}

// holdHost records the host of a router this merge held back.
func (s *mergeState) holdHost(host string) {
	if host == "" {
		return
	}
	if s.heldHosts == nil {
		s.heldHosts = map[string]struct{}{}
	}
	s.heldHosts[host] = struct{}{}
}

// omitOn records that a router's own middleware was left out on a Traefik
// read that counts until until.
func (s *mergeState) omitOn(until time.Time) {
	if s.omitUntil.IsZero() || until.Before(s.omitUntil) {
		s.omitUntil = until
	}
}
