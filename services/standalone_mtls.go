package services

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hhftechnology/middleware-manager/models"
	"github.com/hhftechnology/middleware-manager/util"
)

const standaloneMTLSOption = mtlsVerifyOption + "@http"

func resourceMTLSName(id string) string {
	return util.TraefikObjectName(id + "-mtlsauth")
}

func originOption(router map[string]interface{}) string {
	tls, _ := router["tls"].(map[string]interface{})
	option, _ := tls["options"].(string)
	return option
}

func originGuarded(router map[string]interface{}, id string) bool {
	chain, _ := router["middlewares"].([]interface{})
	return id != "" && len(chain) > 0 && chain[0] == resourceMTLSName(id)+"@http"
}

// guardedByAny reports whether a chain starts with some resource's own mTLS
// middleware. Without it the shared option lets a missing certificate pass.
func guardedByAny(chain []interface{}) bool {
	if len(chain) == 0 {
		return false
	}
	first, _ := chain[0].(string)
	return strings.HasSuffix(first, "-mtlsauth@http")
}

// Traefik can disable a copied router independently of the original. The
// shared option requests a certificate but permits a missing one, so only
// publish it when every original using it has its own policy as the guard.
func unsafeMTLSOrigins(routers []map[string]interface{}, resources []*resourceData) []ProxyWarning {
	ids := make(map[string]string)
	for _, res := range resources {
		if res.SourceType != string(models.PangolinAPI) {
			ids[res.PangolinRouterID] = res.ID
		}
	}
	var warnings []ProxyWarning
	for _, router := range routers {
		if originOption(router) != standaloneMTLSOption {
			continue
		}
		name, _ := router["name"].(string)
		id := ids[util.NormalizeID(name)]
		if originGuarded(router, id) {
			continue
		}
		action := "Remove the option from this unmanaged router or sync its resource first."
		if id != "" {
			action = fmt.Sprintf("Set %s@http as its first middleware.", resourceMTLSName(id))
		}
		warnings = append(warnings, ProxyWarning{
			ResourceID: id, Router: name, Code: warnStandaloneTLS,
			Message: fmt.Sprintf("The shared %s option is withheld because the original router %s can bypass client checks. %s", standaloneMTLSOption, name, action),
		})
	}
	return warnings
}

// CheckStandaloneMTLS checks the owner's routers before a policy change.
// An empty resource ID means the global switch is being turned off.
func CheckStandaloneMTLS(ctx context.Context, ds models.DataSourceConfig, id, routerID, host string, enable bool) error {
	routers, err := standaloneOriginals(ctx, ds)
	if err != nil {
		return fmt.Errorf("cannot verify the original routers, check the Traefik API connection")
	}
	guard := resourceMTLSName(id) + "@http"
	hosts := []string{strings.ToLower(host)}
	for _, router := range routers {
		name, _ := router["name"].(string)
		if rule, _ := router["rule"].(string); util.NormalizeID(name) == routerID {
			hosts = append(hosts, hostsFromRule(rule)...)
		}
	}
	matches := 0
	for _, router := range routers {
		name, _ := router["name"].(string)
		option := originOption(router)
		chain, _ := router["middlewares"].([]interface{})
		if id == "" {
			if option == standaloneMTLSOption || option == mtlsVerifyOption+"@file" || slices.Contains(chain, "mtls-auth@file") {
				return fmt.Errorf("remove the mTLS option and middleware from original router %s in Traefik before turning off mutual TLS", name)
			}
			for _, item := range chain {
				if mw, ok := item.(string); ok && strings.HasSuffix(mw, "-mtlsauth@http") {
					return fmt.Errorf("remove %s from original router %s before turning off mutual TLS", mw, name)
				}
			}
			continue
		}
		same := util.NormalizeID(name) == routerID
		if !enable {
			if (same && option == standaloneMTLSOption) || slices.Contains(chain, any(guard)) {
				return fmt.Errorf("remove %s and %s from original router %s in Traefik before turning off mutual TLS", standaloneMTLSOption, guard, name)
			}
			continue
		}
		rule, _ := router["rule"].(string)
		if same {
			matches++
			if host == "" || !strings.EqualFold(extractHostFromRule(rule), host) || option != standaloneMTLSOption || !originGuarded(router, id) {
				return fmt.Errorf("on original router %s for %s, set tls.options to %s and put %s first in middlewares before enabling mutual TLS", name, host, standaloneMTLSOption, guard)
			}
			continue
		}
		if router["tls"] == nil || (option == standaloneMTLSOption && guardedByAny(chain)) {
			continue
		}
		for _, shared := range hostsFromRule(rule) {
			if slices.Contains(hosts, shared) {
				return fmt.Errorf("router %s shares %s and must also use %s with its own mTLS middleware first", name, shared, standaloneMTLSOption)
			}
		}
	}
	if enable && matches != 1 {
		return fmt.Errorf("expected one original router named %s for %s, found %d", routerID, host, matches)
	}
	return nil
}
