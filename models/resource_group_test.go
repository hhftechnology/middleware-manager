package models

import "testing"

// Pangolin 1.28.3 serves a browser gateway (an SSH, VNC or RDP resource used
// from the browser) as several routers: the page, its assets, the protocol's
// WebSocket path and, in maintenance, the maintenance page. These are names
// the stored resource rows carry, so they are written as the watcher stores
// them: a name ending in -router gains -auth.
func TestClassifyRouter_BrowserGatewayRoles(t *testing.T) {
	cases := []struct {
		router string
		role   string
	}{
		{"bg-r17-ui-router-auth", GatewayRoleUI},
		{"bg-r17-assets-router-auth", GatewayRoleAssets},
		{"bg-r17-ssh-router-auth", GatewayRoleSSH},
		{"bg-r17-vnc-router-auth", GatewayRoleVNC},
		{"bg-r17-rdp-router-auth", GatewayRoleRDP},
		{"bg-r17-maintenance-router-auth", GatewayRoleMaintenance},
		{"bg-r17-maintenance-router-assets", GatewayRoleMaintenanceAssets},
		// As Pangolin names them, before the watcher stores them.
		{"bg-r17-ui-router", GatewayRoleUI},
		{"bg-r17-ssh-router", GatewayRoleSSH},
		// As Traefik's API names them, with the provider.
		{"bg-r17-rdp-router@http", GatewayRoleRDP},
	}
	for _, tc := range cases {
		group, ok := ClassifyRouter("pangolin", tc.router)
		if !ok {
			t.Errorf("%s: not grouped, want role %s", tc.router, tc.role)
			continue
		}
		if group.Kind != GroupKindBrowserGateway || group.Role != tc.role ||
			group.Key != "pangolin:browser-gateway:17" || group.PangolinResourceID != 17 {
			t.Errorf("%s: got %+v, want gateway 17 role %s", tc.router, group, tc.role)
		}
	}
}

// Only the exact names Pangolin generates are grouped. Ordinary resources,
// look-alikes and anything malformed stay on their own, so no unrelated router
// is ever folded into a gateway.
func TestClassifyRouter_LeavesEverythingElseAlone(t *testing.T) {
	for _, router := range []string{
		"17-ssh-router-auth",                 // an ordinary resource named ssh
		"1-App-1-router-auth",                // an ordinary HTTPS resource
		"1-api-prefix-App-1-router-auth",     // a path-based router of an ordinary resource
		"bg-r17-redirect",                    // the web redirect, never stored
		"bg-r17-router-auth",                 // no role
		"bg-r17-telnet-router-auth",          // not a protocol Pangolin serves
		"bg-r17-ui-router-extra",             // trailing text
		"xbg-r17-ui-router-auth",             // leading text
		"bg-r-ui-router-auth",                // no id
		"bg-rabc-ui-router-auth",             // id not a number
		"bg-r017-ui-router-auth",             // a leading zero would let r17 and r017 meet
		"bg-r0-ui-router-auth",               // Pangolin ids start at 1
		"bg-r12345678901-ui-router-auth",     // longer than any id Pangolin issues
		"bg-r17-maintenance-router-assets-auth",
		"BG-R17-UI-ROUTER-AUTH", // case matters to Traefik
		"bg-r17-ui-router@http@file",
		"",
	} {
		if group, ok := ClassifyRouter("pangolin", router); ok {
			t.Errorf("%q grouped as %+v, want it left alone", router, group)
		}
	}
}

// A router with the same name read from Traefik's own API (standalone mode)
// is not Pangolin's gateway: grouping is scoped to the Pangolin data source.
func TestClassifyRouter_OnlyPangolinSource(t *testing.T) {
	for _, source := range []string{"traefik", "", "file"} {
		if _, ok := ClassifyRouter(source, "bg-r17-ui-router-auth"); ok {
			t.Errorf("source %q: grouped, want only the Pangolin source grouped", source)
		}
	}
}
