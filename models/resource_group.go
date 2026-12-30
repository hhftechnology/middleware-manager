package models

import (
	"regexp"
	"strconv"
	"strings"
)

// Pangolin serves one browser gateway (an SSH, VNC or RDP resource used from
// the browser) as several routers on the same host. Middleware Manager stores
// each of them as its own resource, because each is a real router with its own
// rule, priority and middlewares. A ResourceGroup names the one Pangolin
// resource such routers belong to, so the list can show it once.
//
// The grouping is a view only. It changes no stored row, assignment or served
// router.
const (
	// GroupKindBrowserGateway is a Pangolin browser gateway.
	GroupKindBrowserGateway = "browser_gateway"

	GatewayRoleUI                = "ui"
	GatewayRoleAssets            = "assets"
	GatewayRoleSSH               = "ssh"
	GatewayRoleVNC               = "vnc"
	GatewayRoleRDP               = "rdp"
	GatewayRoleMaintenance       = "maintenance"
	GatewayRoleMaintenanceAssets = "maintenance_assets"
)

// ResourceGroup is the logical resource a stored router belongs to.
type ResourceGroup struct {
	// Key identifies the logical resource, such as "pangolin:browser-gateway:17".
	Key string
	// Kind is GroupKindBrowserGateway.
	Kind string
	// Role says which of the gateway's routers this is.
	Role string
	// PangolinResourceID is the resource's id in Pangolin.
	PangolinResourceID int
}

// gatewayRouter matches exactly the router names Pangolin 1.28.3 writes in
// server/lib/traefik/browserGateway.ts: bg-r<resourceId>-ui-router,
// -assets-router, -<ssh|vnc|rdp>-router, -maintenance-router and
// -maintenance-router-assets. A name ending in -router may carry the -auth the
// watcher adds when it stores it. The id is a positive number without a leading
// zero, so two spellings of one id cannot meet. The web redirect router
// (bg-r<id>-redirect) is never stored, so it is not matched.
var gatewayRouter = regexp.MustCompile(
	`^bg-r([1-9][0-9]{0,9})-(?:(ui|assets|ssh|vnc|rdp|maintenance)-router(?:-auth)?|(maintenance)-router-assets)$`)

// ClassifyRouter returns the logical resource a stored router belongs to, and
// false for a router that stands on its own. Only routers read from Pangolin
// are grouped, and only by their exact generated name: never by host, display
// name, path or protocol, so unrelated routers on one host stay separate.
func ClassifyRouter(sourceType, routerID string) (ResourceGroup, bool) {
	if sourceType != string(PangolinAPI) {
		return ResourceGroup{}, false
	}
	if base, provider, found := strings.Cut(routerID, "@"); found {
		if provider == "" || strings.Contains(provider, "@") {
			return ResourceGroup{}, false
		}
		routerID = base
	}
	match := gatewayRouter.FindStringSubmatch(routerID)
	if match == nil {
		return ResourceGroup{}, false
	}
	id, err := strconv.Atoi(match[1])
	if err != nil {
		return ResourceGroup{}, false
	}
	role := match[2]
	if match[3] != "" {
		role = GatewayRoleMaintenanceAssets
	}
	return ResourceGroup{
		Key:                "pangolin:browser-gateway:" + match[1],
		Kind:               GroupKindBrowserGateway,
		Role:               role,
		PangolinResourceID: id,
	}, true
}
