package services

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

// entrypointSnapshot is a snapshot of an entry point that adds crowdsec@file,
// as Traefik's API reports Pangolin's stock CrowdSec setup.
func entrypointSnapshot() *EntrypointSnapshot {
	return &EntrypointSnapshot{
		Source: EntrypointSourceTraefikAPI,
		ReadAt: time.Now(),
		Entrypoints: []EntrypointInfo{{Name: "websecure", Middlewares: []EntrypointMiddleware{
			{Ref: "crowdsec@file", Kind: "crowdsec", Status: "enabled"},
		}}},
		kinds: map[string]string{"crowdsec@file": "crowdsec", "auth@docker": "forwardauth"},
	}
}

// A middleware the entry point already adds is not served on the router a
// second time; Traefik would run it twice (seen live on Traefik v3.8.2). A
// middleware of the same kind is still served, with a notice, and nothing else
// changes.
func TestConfigProxyLeavesOutEntrypointRepeats(t *testing.T) {
	db, server := externalProxySetup(t)
	if _, err := db.Exec(`INSERT INTO middlewares (id, name, type, config) VALUES ('crowdsec', 'Crowdsec', 'plugin', '{"crowdsec":{"enabled":true}}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-2', 'crowdsec', 100)`); err != nil {
		t.Fatal(err)
	}
	cp := newProxyAt(t, db, newTestConfigManager(t), server.URL)
	cp.httpClient = server.Client()
	cp.SetEntrypointSource(entrypointSnapshot)

	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	served := serveConfig(t, config)
	want := map[string][]string{
		"router-1": {"allow-list", "auth@docker", "pangolin-badger"},
		"router-2": {"crowdsec", "only-other@file"},
	}
	for router, wantRefs := range want {
		if got := served.routerMiddlewares(t, router); !reflect.DeepEqual(got, wantRefs) {
			t.Errorf("%s middlewares = %v, want %v", router, got, wantRefs)
		}
	}

	var codes []string
	for _, w := range cp.Warnings() {
		if strings.HasPrefix(w.Code, "entrypoint_") {
			codes = append(codes, w.ResourceID+" "+w.Code+" "+w.Middleware)
		}
	}
	wantCodes := []string{"res-1 entrypoint_duplicate crowdsec@file", "res-2 entrypoint_same_kind crowdsec@http"}
	if !reflect.DeepEqual(codes, wantCodes) {
		t.Fatalf("warnings = %v, want %v", codes, wantCodes)
	}
}

// When nothing is known about the entry points, or a router is on another
// entry point, everything assigned is served as before.
func TestConfigProxyEntrypointFilterNeedsAKnownRepeat(t *testing.T) {
	for name, source := range map[string]func() *EntrypointSnapshot{
		"no source":    nil,
		"empty":        func() *EntrypointSnapshot { return &EntrypointSnapshot{Source: EntrypointSourceNone} },
		"other entry":  func() *EntrypointSnapshot { s := entrypointSnapshot(); s.Entrypoints[0].Name = "web"; return s },
		"nil snapshot": func() *EntrypointSnapshot { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			db, server := externalProxySetup(t)
			cp := newProxyAt(t, db, newTestConfigManager(t), server.URL)
			cp.httpClient = server.Client()
			if source != nil {
				cp.SetEntrypointSource(source)
			}
			config, err := cp.GetMergedConfig(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			got := serveConfig(t, config).routerMiddlewares(t, "router-1")
			if want := []string{"crowdsec@file", "allow-list", "auth@docker", "pangolin-badger"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("router-1 middlewares = %v, want %v", got, want)
			}
		})
	}
}

func TestRouterEntrypoints(t *testing.T) {
	for want, router := range map[string]map[string]interface{}{
		"websecure":     {"entryPoints": []interface{}{"websecure", 7}},
		"web,websecure": {"entryPoints": []string{"web", "websecure"}},
		"":              {"entryPoints": "websecure"},
	} {
		if got := strings.Join(routerEntrypoints(router), ","); got != want {
			t.Errorf("routerEntrypoints(%v) = %q, want %q", router, got, want)
		}
	}
}

// A chain that runs the entry point's middleware, directly or through another
// chain, runs it a second time on every router it is on. The chain is shared,
// so it is still served whole, with a notice that names the chain and the
// member; a member of the same kind gets the same-kind notice.
func TestConfigProxyWarnsAboutAnEntrypointMiddlewareInAChain(t *testing.T) {
	db, server := externalProxySetup(t)
	for _, statement := range []string{
		`INSERT INTO middlewares (id, name, type, config) VALUES ('edge', 'Edge', 'chain', '{"middlewares":["inner"]}')`,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('inner', 'Inner', 'chain', '{"middlewares":["crowdsec@file","allow-list","bouncer","edge"]}')`,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('bouncer', 'Bouncer', 'plugin', '{"crowdsec":{"enabled":true}}')`,
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-2', 'edge', 100)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	cp := newProxyAt(t, db, newTestConfigManager(t), server.URL)
	cp.httpClient = server.Client()
	cp.SetEntrypointSource(entrypointSnapshot)

	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	if got, want := serveConfig(t, config).routerMiddlewares(t, "router-2"), []string{"edge", "only-other@file"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("router-2 middlewares = %v, want %v", got, want)
	}

	var got []string
	for _, w := range cp.Warnings() {
		if w.ResourceID == "res-2" && strings.HasPrefix(w.Code, "entrypoint_") {
			got = append(got, w.Code+" "+w.Middleware+": "+w.Message)
		}
	}
	want := []string{
		"entrypoint_in_chain edge@http: The entry point already adds crowdsec@file, and the chain \"Edge\" runs it too (through \"Inner\"), " +
			"so it runs twice on this router. Take crowdsec@file out of the chain, or leave the chain off routers on this entry point.",
		"entrypoint_same_kind edge@http: The entry point already adds crowdsec@file, and the chain \"Edge\" runs \"Bouncer\", of the same kind " +
			"(through \"Inner\"), so both run on this router. Remove one unless running both is what you want.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("warnings =\n%v\nwant\n%v", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
