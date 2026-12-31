package services

import (
	"os"
	"strings"
	"testing"
)

// A partial pre-upgrade policy must cover every gateway role even before the
// watcher sees a new one, including both sides of maintenance.
func TestGatewayMTLSFirstSnapshot(t *testing.T) {
	db := newTestDB(t)
	const normal = "pangolin-1.28.3-20-resources.json"
	const maintenance = "pangolin-1.28.3-gateway17-maintenance.json"
	sync := func(fixture string) {
		t.Helper()
		_, resources := pangolinFixture(t, fixture)
		rw := ResourceWatcher{db: db, fetcher: resources}
		if err := rw.checkResources(); err != nil {
			t.Fatal(err)
		}
	}
	sync(normal)
	if _, err := db.Exec(`UPDATE mtls_config SET enabled=1, ca_cert_path='/certs/test.pem';
        UPDATE resources SET mtls_enabled=1 WHERE pangolin_router_id IN
        ('bg-r17-ui-router-auth','bg-r18-ui-router-auth','bg-r19-ui-router-auth')`); err != nil {
		t.Fatal(err)
	}
	cp := newProxyAt(t, db, newTestConfigManager(t), "")
	check := func(fixture string, names ...string) {
		t.Helper()
		raw, err := os.ReadFile("testdata/" + fixture)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := cp.decodePangolinConfig(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := cp.mergeMiddlewareManagerConfig(cfg, nil); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			router := cfg.HTTP.Routers[name].(map[string]any)
			chain := cp.getRouterMiddlewares(router)
			if router["tls"].(map[string]any)["options"] != "mm-mtls-verify" ||
				len(chain) == 0 || !strings.HasSuffix(chain[0], "-mtlsauth") || cfg.HTTP.Middlewares[chain[0]] == nil {
				t.Errorf("%s missing gateway protection: %v", name, router)
			}
		}
		for _, name := range []string{"bg-r17-redirect", "bg-r20-ui-router"} {
			r := cfg.HTTP.Routers[name].(map[string]any)
			tls, _ := r["tls"].(map[string]any)
			if tls["options"] != nil {
				t.Errorf("changed %s: %v", name, r)
			}
		}
	}
	check(normal, "bg-r17-assets-router", "bg-r17-ssh-router", "bg-r18-vnc-router", "bg-r19-rdp-router")
	check(maintenance, "bg-r17-maintenance-router", "bg-r17-maintenance-router-assets")
	sync(maintenance)
	var protected int
	if err := db.QueryRow("SELECT COUNT(*) FROM resources WHERE host='gw17.lab.test' AND status='active' AND mtls_enabled=1").Scan(&protected); err != nil || protected != 2 {
		t.Errorf("protected maintenance routers = %d, err=%v", protected, err)
	}
	check(normal, "bg-r17-ui-router", "bg-r17-assets-router", "bg-r17-ssh-router")
}

func TestGatewayMTLSHostConsistency(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`UPDATE mtls_config SET enabled=1,ca_cert_path='/test.pem';
        INSERT INTO resources(id,pangolin_router_id,source_type,status,host,service_id,org_id,site_id,mtls_enabled)
        VALUES('gw','bg-r17-ui-router-auth','pangolin','active','gw17.lab.test','svc','org','site',1)`); err != nil {
		t.Fatal(err)
	}
	cp := newProxyAt(t, db, newTestConfigManager(t), "")
	raw, err := os.ReadFile("testdata/pangolin-1.28.3-20-resources.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"native", "mixed", "unknown", "unrelated", "second-host", "own-second-host", "missing-tls"} {
		t.Run(mode, func(t *testing.T) {
			cfg, err := cp.decodePangolinConfig(raw)
			if err != nil {
				t.Fatal(err)
			}
			cfg.TLS.Options["pangolin"] = map[string]any{"clientAuth": map[string]any{"clientAuthType": "RequireAndVerifyClientCert"}}
			routers := cfg.HTTP.Routers
			for _, name := range []string{"bg-r17-ui-router", "bg-r17-assets-router", "bg-r17-ssh-router"} {
				router := routers[name].(map[string]any)
				if mode == "native" || mode == "mixed" && name == "bg-r17-ui-router" {
					router["tls"].(map[string]any)["options"] = "pangolin"
				}
				if mode == "missing-tls" && name == "bg-r17-assets-router" {
					delete(router, "tls")
				}
				if mode == "unknown" {
					router["tls"].(map[string]any)["options"] = "upstream@file"
				}
			}
			if mode == "unrelated" {
				routers["unrelated"] = map[string]any{"rule": "Host(\x60gw17.lab.test\x60)", "tls": map[string]any{}}
			}
			if mode == "second-host" { // Traefik reads every host of a rule, not only the first.
				routers["unrelated"] = map[string]any{"rule": "Host(\x60other.lab.test\x60) || Host(\x60GW17.lab.test\x60)", "tls": map[string]any{}}
			}
			if mode == "own-second-host" {
				routers["bg-r17-ui-router"].(map[string]any)["rule"] = "Host(\x60gw17.lab.test\x60) || Host(\x60alias.lab.test\x60)"
				routers["unrelated"] = map[string]any{"rule": "Host(\x60alias.lab.test\x60)", "tls": map[string]any{}}
			}
			others := len(routers) - 3
			warnings, _, err := cp.mergeMiddlewareManagerConfig(cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			if mode != "native" {
				// The gateway is held, and every other site is still served.
				held := 0
				for _, w := range warnings {
					if w.Code == warnGatewayHeld {
						held++
					}
				}
				for _, name := range []string{"bg-r17-ui-router", "bg-r17-assets-router", "bg-r17-ssh-router"} {
					if routers[name] != nil {
						t.Errorf("served %s of a gateway mutual TLS cannot cover", name)
					}
				}
				if held != 3 || len(routers) != others {
					t.Errorf("held %d routers and served %d others, want 3 and %d: %+v", held, len(routers), others, warnings)
				}
				return
			}
			for _, name := range []string{"bg-r17-ui-router", "bg-r17-assets-router", "bg-r17-ssh-router"} {
				router := routers[name].(map[string]any)
				if router["tls"].(map[string]any)["options"] != "pangolin" || cp.getRouterMiddlewares(router)[0] != "badger" {
					t.Fatalf("native policy changed: %v", router)
				}
			}
		})
	}
}

// The watcher spreads mutual TLS to every role of one gateway and to
// nothing else, and never turns back on what was turned off.
func TestGatewayMTLSWatcherSync(t *testing.T) {
	db := newTestDB(t)
	_, resources := pangolinFixture(t, "pangolin-1.28.3-20-resources.json")
	rw := ResourceWatcher{db: db, fetcher: resources}
	sync := func() {
		t.Helper()
		if err := rw.checkResources(); err != nil {
			t.Fatal(err)
		}
	}
	count := func(where string) (n int) {
		t.Helper()
		if err := db.QueryRow("SELECT COUNT(*) FROM resources WHERE " + where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	sync()
	if n := count("mtls_enabled=1"); n != 0 {
		t.Fatalf("%d routers protected before anyone asked", n)
	}
	mustExec(t, db.DB, `UPDATE resources SET tls_hardening_enabled=1 WHERE pangolin_router_id LIKE 'bg-r17-%'`)
	mustExec(t, db.DB, `UPDATE resources SET mtls_enabled=1, tls_hardening_enabled=0 WHERE pangolin_router_id='bg-r17-ui-router-auth'`)
	mustExec(t, db.DB, `INSERT INTO resources (id,pangolin_router_id,source_type,status,host,service_id,org_id,site_id) VALUES
		('far','bg-r170-ui-router-auth','pangolin','active','gw170.lab.test','s','o','s'),
		('plain','17-ssh-router-auth','pangolin','active','app17.lab.test','s','o','s'),
		('origin','bg-r17-rdp-router-auth','traefik','active','gw17.lab.test','s','o','s')`)
	sync()
	if n := count("pangolin_router_id IN ('bg-r17-ui-router-auth','bg-r17-assets-router-auth','bg-r17-ssh-router-auth') AND mtls_enabled=1 AND tls_hardening_enabled=0"); n != 3 {
		t.Errorf("%d of gateway 17's 3 routers are protected without separate hardening", n)
	}
	if n := count("mtls_enabled=1"); n != 3 {
		t.Errorf("%d routers protected in all, want only gateway 17's 3", n)
	}
	mustExec(t, db.DB, "UPDATE resources SET mtls_enabled=0")
	sync()
	if n := count("mtls_enabled=1"); n != 0 {
		t.Errorf("%d routers got mutual TLS back after it was turned off", n)
	}
}
