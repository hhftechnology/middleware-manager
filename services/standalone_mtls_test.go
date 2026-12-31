package services

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestStandaloneMTLSUnguardedOriginal(t *testing.T) {
	// A second, correctly configured router must not bring back the shared
	// option and silently enable an unguarded original.
	for _, first := range []string{"authelia", "res-1-mtlsauth@file", "other-mtlsauth@http"} {
		t.Run(first, func(t *testing.T) {
			routers := strings.Replace(runningRoutersJSON, `"modern"`, `"mm-mtls-verify@http"`, 1)
			routers = strings.Replace(routers, "authelia", first, 1)
			routers = strings.TrimSuffix(routers, "]") + `,{"name":"other@file","provider":"file","tls":{"options":"mm-mtls-verify@http"},"middlewares":["other-mtlsauth@http"],"rule":"Host(\u0060other.example.com\u0060)","service":"other"}]`
			f := newStandaloneFixture(t, routers)
			f.addResource(t, "res-1", "whoami", "app.example.com", 10)
			f.addResource(t, "other", "other", "other.example.com", 10)
			mustExec(t, f.db, "UPDATE mtls_config SET enabled=1, ca_cert_path='/ca.crt' WHERE id=1")
			mustExec(t, f.db, "UPDATE resources SET mtls_enabled=1")
			cfg, err := f.cp.GetMergedConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if cfg.TLS != nil && cfg.TLS.Options["mm-mtls-verify"] != nil {
				t.Error("shared option enabled an unguarded original")
			}
			for _, w := range f.cp.Warnings() {
				if w.ResourceID == "res-1" && strings.Contains(w.Message, "res-1-mtlsauth@http") {
					return
				}
			}
			t.Fatalf("no actionable warning for original: %+v", f.cp.Warnings())
		})
	}
}

// CheckStandaloneMTLS is what stops a policy change from opening a route
// this service cannot change itself, so each rule is held on its own.
func TestCheckStandaloneMTLS(t *testing.T) {
	const guard, option = "r-mtlsauth@http", "mm-mtls-verify@http"
	router := func(name, host, options string, chain ...string) string {
		tls := ""
		if options != "" {
			tls = fmt.Sprintf(`,"tls":{"options":%q}`, options)
		}
		return fmt.Sprintf(`{"name":%q,"provider":"file","rule":"Host(\u0060%s\u0060)"%s,"middlewares":["%s"],"service":"s"}`,
			name, host, tls, strings.Join(chain, `","`))
	}
	guarded := router("app@file", "app.test", option, guard, "auth@file")
	plain := router("app@file", "app.test", "default", "auth@file")
	for _, tc := range []struct {
		name    string
		routers []string
		id      string
		enable  bool
		wantErr string
	}{
		{"enable, guarded", []string{guarded}, "r", true, ""},
		{"enable, option without the middleware", []string{router("app@file", "app.test", option, "auth@file")}, "r", true, guard + " first"},
		{"enable, middleware not first", []string{router("app@file", "app.test", option, "auth@file", guard)}, "r", true, guard + " first"},
		{"enable, middleware without the option", []string{router("app@file", "app.test", "default", guard)}, "r", true, option},
		{"enable, router moved to another host", []string{router("app@file", "moved.test", option, guard)}, "r", true, "app.test"},
		{"enable, no such router", []string{router("other@file", "other.test", "")}, "r", true, "found 0"},
		{"enable, the name in two providers", []string{guarded, strings.Replace(guarded, "app@file", "app@docker", 1)}, "r", true, "found 2"},
		{"enable, a sibling on the host without the option", []string{guarded, router("api@file", "app.test", "default", "auth@file")}, "r", true, "api@file shares app.test"},
		{"enable, a sibling names the host second", []string{guarded, router("api@file", "other.test`) || Host(`APP.test", "default", "auth@file")}, "r", true, "api@file shares app.test"},
		{"enable, a sibling shares another host of the router", []string{router("app@file", "app.test`) || Host(`alias.test", option, guard, "auth@file"), router("api@file", "alias.test", "default", "auth@file")}, "r", true, "api@file shares alias.test"},
		{"enable, a sibling with the option and no middleware of its own", []string{guarded, router("api@file", "app.test", option, "auth@file")}, "r", true, "api@file shares app.test"},
		{"enable, a guarded sibling", []string{guarded, router("api@file", "app.test", option, "api-mtlsauth@http")}, "r", true, ""},
		{"enable, the plain HTTP redirect is no sibling", []string{guarded, router("app-http@file", "app.test", "", "redirect@file")}, "r", true, ""},
		{"disable, still referenced", []string{guarded}, "r", false, "remove " + option},
		{"disable, middleware left on another router", []string{plain, router("api@file", "app.test", "default", guard)}, "r", false, "api@file"},
		{"disable, references removed", []string{plain}, "r", false, ""},
		{"global off, option referenced", []string{router("x@file", "x.test", option)}, "", false, "x@file"},
		{"global off, file option referenced", []string{router("x@file", "x.test", "mm-mtls-verify@file")}, "", false, "x@file"},
		{"global off, file middleware referenced", []string{router("x@file", "x.test", "", "mtls-auth@file")}, "", false, "x@file"},
		{"global off, a resource's middleware referenced", []string{router("x@file", "x.test", "default", "any-mtlsauth@http")}, "", false, "any-mtlsauth@http"},
		{"global off, nothing referenced", []string{plain}, "", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStandaloneFixture(t, "["+strings.Join(tc.routers, ",")+"]")
			ds, err := f.cm.GetActiveDataSourceConfig()
			if err != nil {
				t.Fatal(err)
			}
			err = CheckStandaloneMTLS(t.Context(), ds, tc.id, "app", "app.test", tc.enable)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Errorf("err = %v, want it to name %q", err, tc.wantErr)
			}
			// Routers that cannot be read are never taken to be safe.
			f.traefikFails.Store(true)
			if err := CheckStandaloneMTLS(t.Context(), ds, tc.id, "app", "app.test", tc.enable); err == nil {
				t.Error("allowed a change without reading the original routers")
			}
		})
	}
}

// Two providers may run routers of one name. Only one is copied, but the
// other can still be reached, so its missing guard counts too.
func TestStandaloneMTLSUnguardedNamesake(t *testing.T) {
	routers := strings.Replace(runningRoutersJSON, `"modern"`, `"mm-mtls-verify@http"`, 1)
	routers = strings.Replace(routers, "authelia", "res-1-mtlsauth@http", 1)
	namesake := `,{"name":"whoami@file","provider":"file","tls":{"options":"mm-mtls-verify@http"},"middlewares":["authelia"],"rule":"Host(\u0060old.example.com\u0060)","service":"old"}]`
	for _, tc := range []struct {
		name, routers string
		published     bool
	}{
		{"alone", routers, true},
		{"with an unguarded namesake", strings.TrimSuffix(routers, "]") + namesake, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStandaloneFixture(t, tc.routers)
			f.addResource(t, "res-1", "whoami", "app.example.com", 10)
			mustExec(t, f.db, "UPDATE mtls_config SET enabled=1, ca_cert_path='/ca.crt' WHERE id=1")
			mustExec(t, f.db, "UPDATE resources SET mtls_enabled=1")
			cfg, err := f.cp.GetMergedConfig(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.TLS != nil && cfg.TLS.Options["mm-mtls-verify"] != nil; got != tc.published {
				t.Errorf("shared option published = %t, want %t", got, tc.published)
			}
		})
	}
}

// A rebuild from the last router read, while Traefik does not answer, must
// remember which original was unguarded.
func TestStandaloneMTLSStaysWithheldDuringAnOutage(t *testing.T) {
	f := newStandaloneFixture(t, strings.Replace(runningRoutersJSON, `"modern"`, `"mm-mtls-verify@http"`, 1))
	f.addResource(t, "res-1", "whoami", "app.example.com", 10)
	mustExec(t, f.db, "UPDATE mtls_config SET enabled=1, ca_cert_path='/ca.crt' WHERE id=1")
	mustExec(t, f.db, "UPDATE resources SET mtls_enabled=1")
	mustExec(t, f.db, `INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('res-1', 'crowdsec@file', 150)`)
	readAt := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := readAt.Add(time.Minute)
	f.cp.now = func() time.Time { return clock }
	f.cp.SetEntrypointSource(func() *EntrypointSnapshot {
		s := entrypointSnapshot()
		s.ReadAt = readAt
		return s
	})
	withCrowdsec := func() bool {
		t.Helper()
		cfg, err := f.cp.GetMergedConfig(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if cfg.TLS != nil && cfg.TLS.Options["mm-mtls-verify"] != nil {
			t.Error("shared option enabled an unguarded original")
		}
		served := serveConfig(t, cfg)
		for name := range served.routers {
			if slices.Contains(served.routerMiddlewares(t, name), "crowdsec@file") {
				return true
			}
		}
		return false
	}
	if withCrowdsec() {
		t.Fatal("crowdsec@file is on the copy while the entry point adds it")
	}
	f.traefikFails.Store(true)
	clock = readAt.Add(EntrypointFreshFor + time.Millisecond)
	if !withCrowdsec() {
		t.Fatal("the configuration was not built again from the kept routers")
	}
}
