package services

import (
	"log/slog"
	"reflect"

	"github.com/hhftechnology/middleware-manager/models"
)

// The TLS options this service declares for a resource's router.
const (
	mtlsVerifyOption  = "mtls-verify"
	tlsHardenedOption = "tls-hardened"
)

// hardenedSuffix names the option built from an upstream option with
// hardened TLS laid over it.
const hardenedSuffix = "-hardened"

// pointRouterAtTLSOptions sets the TLS option a router uses for this
// service's mutual TLS or hardened TLS. A router that already names an option
// of its own, as Pangolin's does when its mutual TLS is on for the resource,
// keeps that option's client certificate requirement: the router is pointed
// at a copy of the option with hardened TLS laid over it, and the original
// is left as Pangolin declared it. An option the configuration does not
// declare, such as one of another provider, is left as the router names it.
func pointRouterAtTLSOptions(config *ProxiedTraefikConfig, routerKey string, router map[string]interface{}, ours string) {
	tlsConfig, ok := router["tls"].(map[string]interface{})
	if !ok {
		router["tls"] = map[string]interface{}{"options": ours}
		return
	}
	current, _ := tlsConfig["options"].(string)
	if current == "" || current == mtlsVerifyOption || current == tlsHardenedOption {
		tlsConfig["options"] = ours
		return
	}

	base, ok := config.TLS.Options[current].(map[string]interface{})
	if !ok {
		slog.Warn("the router names a tls option this configuration does not declare, so hardened tls is not applied to it",
			slog.String("router", routerKey), slog.String("option", current))
		return
	}
	derived := make(map[string]interface{}, len(base)+5)
	for key, value := range base {
		derived[key] = value
	}
	for key, value := range models.TLSHardeningOptions() {
		derived[key] = value
	}

	name := current + hardenedSuffix
	if existing, taken := config.TLS.Options[name]; taken && !reflect.DeepEqual(existing, derived) {
		slog.Warn("the name for the hardened copy of the router's tls option is already in use, so the router keeps its option",
			slog.String("router", routerKey), slog.String("option", current), slog.String("name", name))
		return
	}
	config.TLS.Options[name] = derived
	tlsConfig["options"] = name
}
