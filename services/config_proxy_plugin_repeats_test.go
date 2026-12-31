package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// repeatSetup serves router-1, on websecure, for resource res-1. The upstream
// router carries Pangolin's badger plugin, declared upstream. statements add
// middlewares and assignments.
func repeatSetup(t *testing.T, statements ...string) (*ConfigProxy, func()) {
	t.Helper()
	db := newTestDB(t)
	statements = append([]string{
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-1', 'router-1', 'app.example.com', 'app-svc', 'org', 'site', 'active', 'websecure')`,
	}, statements...)
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"http": map[string]interface{}{
			"routers": map[string]interface{}{"router-1": map[string]interface{}{
				"rule": "Host(`app.example.com`)", "service": "app-svc",
				"entryPoints": []string{"websecure"}, "middlewares": []string{"badger"},
			}},
			"middlewares": map[string]interface{}{
				"badger": map[string]interface{}{"plugin": map[string]interface{}{"badger": map[string]interface{}{"apiBaseUrl": "http://pangolin:3001"}}},
			},
			"services": map[string]interface{}{"app-svc": map[string]interface{}{
				"loadBalancer": map[string]interface{}{"servers": []map[string]string{{"url": "http://10.0.0.1"}}},
			}},
		}})
	}))
	t.Cleanup(server.Close)
	cp := newProxyAt(t, db, newTestConfigManager(t), server.URL)
	cp.httpClient = server.Client()
	return cp, server.Close
}

// servedRepeats builds the configuration and returns router-1's middlewares,
// the repeated plugin notices as "middleware: message", and the codes of the
// other notices about res-1.
func servedRepeats(t *testing.T, cp *ConfigProxy) (served, repeats, others []string) {
	t.Helper()
	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	for _, w := range cp.Warnings() {
		if w.ResourceID != "res-1" {
			continue
		}
		if w.Code == RepeatedPlugin {
			if w.Router != "router-1" {
				t.Errorf("notice on router %q, want router-1", w.Router)
			}
			repeats = append(repeats, w.Middleware+": "+w.Message)
		} else {
			others = append(others, w.Code+" "+w.Middleware)
		}
	}
	return serveConfig(t, config).routerMiddlewares(t, "router-1"), repeats, others
}

// pluginSnapshot is what Traefik's API reports: crowdsec@file is the
// CrowdSec plugin, and nothing is on an entry point unless added.
func pluginSnapshot() *EntrypointSnapshot {
	return &EntrypointSnapshot{
		Source:  EntrypointSourceTraefikAPI,
		ReadAt:  time.Now(),
		kinds:   map[string]string{"crowdsec@file": "crowdsec", "badger@http": "badger"},
		plugins: map[string]string{"crowdsec@file": "crowdsec", "badger@http": "badger"},
		chains:  map[string][]string{},
	}
}

const (
	crowdsecHere   = `INSERT INTO middlewares (id, name, type, config) VALUES ('crowdsec', 'Crowdsec', 'plugin', '{"crowdsec":{"enabled":true}}')`
	assignCrowdsec = `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'crowdsec', 100)`
	assignFileOne  = `INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('res-1', 'crowdsec@file', 100)`
	crowdsecModule = "github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin"
)

func expectServed(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("router-1 middlewares = %v, want %v", got, want)
	}
}

// Middleware Manager's Crowdsec and crowdsec@file, both assigned, run the
// CrowdSec bouncer twice. Both stay on the router, in the order they had,
// and one notice names both.
func TestTwoProvidersRunningOnePluginGetANoticeAndKeepBoth(t *testing.T) {
	cp, _ := repeatSetup(t, crowdsecHere, assignCrowdsec, assignFileOne)
	cp.SetEntrypointSource(pluginSnapshot)

	served, repeats, others := servedRepeats(t, cp)
	expectServed(t, served, "crowdsec", "crowdsec@file", "badger")
	want := []string{`crowdsec@http: This router runs the crowdsec plugin twice, as "Crowdsec" and crowdsec@file. ` +
		"Each is a middleware of its own, so each one handles every request. " +
		"Nothing was removed: if they are meant to run together, such as with different settings, leave them; otherwise remove one."}
	if !reflect.DeepEqual(repeats, want) {
		t.Fatalf("notices = %q, want %q", repeats, want)
	}
	if len(others) != 0 {
		t.Errorf("other notices = %v, want none", others)
	}
}

// A middleware from another provider counts as a plugin only when Traefik
// reported its plugin settings. A name alone, or a kind that matches a
// plugin's key with no plugin settings reported, does not make it one.
func TestAMiddlewareIsAPluginOnlyWhenTraefikSaysSo(t *testing.T) {
	for name, source := range map[string]func() *EntrypointSnapshot{
		"no snapshot": nil,
		"not read":    func() *EntrypointSnapshot { return &EntrypointSnapshot{Source: EntrypointSourceNone} },
		"kind only": func() *EntrypointSnapshot {
			s := pluginSnapshot()
			delete(s.plugins, "crowdsec@file")
			return s
		},
	} {
		t.Run(name, func(t *testing.T) {
			cp, _ := repeatSetup(t, crowdsecHere, assignCrowdsec, assignFileOne)
			if source != nil {
				cp.SetEntrypointSource(source)
			}
			served, repeats, _ := servedRepeats(t, cp)
			expectServed(t, served, "crowdsec", "crowdsec@file", "badger")
			if len(repeats) != 0 {
				t.Fatalf("notices = %q, want none", repeats)
			}
		})
	}
}

// A middleware named like a plugin is not one: crowdsec@docker here is a
// ForwardAuth to the old bouncer container. Different plugins on one router
// are not repeats either.
func TestDifferentPluginsAndLookAlikeNamesAreNotRepeats(t *testing.T) {
	cp, _ := repeatSetup(t, crowdsecHere, assignCrowdsec,
		`INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('res-1', 'crowdsec@docker', 90)`,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('waf', 'WAF', 'plugin', '{"coraza":{"directives":["SecRuleEngine On"]}}')`,
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'waf', 80)`,
	)
	cp.SetEntrypointSource(func() *EntrypointSnapshot {
		s := pluginSnapshot()
		s.kinds["crowdsec@docker"] = "forwardauth"
		return s
	})
	served, repeats, _ := servedRepeats(t, cp)
	expectServed(t, served, "crowdsec", "crowdsec@docker", "waf", "badger")
	if len(repeats) != 0 {
		t.Fatalf("notices = %q, want none", repeats)
	}
}

// Two keys in Traefik's static configuration can load one module. The plugin
// is told by the module then, and the notice names it. Without the static
// configuration two keys are two plugins, as nothing says otherwise.
func TestOnePluginUnderTwoKeysIsToldByItsModule(t *testing.T) {
	bouncer := `INSERT INTO middlewares (id, name, type, config) VALUES ('bouncer', 'Bouncer', 'plugin', '{"bouncer":{"enabled":true}}')`
	assignBouncer := `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'bouncer', 100)`

	cp, _ := repeatSetup(t, bouncer, assignBouncer, assignFileOne)
	cp.SetEntrypointSource(func() *EntrypointSnapshot {
		s := pluginSnapshot()
		s.modules = map[string]string{"crowdsec": crowdsecModule, "bouncer": crowdsecModule, "badger": "github.com/fosrl/badger"}
		return s
	})
	served, repeats, _ := servedRepeats(t, cp)
	expectServed(t, served, "bouncer", "crowdsec@file", "badger")
	if len(repeats) != 1 || !strings.Contains(repeats[0], `runs the bouncer plugin (`+crowdsecModule+`) twice, as "Bouncer" and crowdsec@file.`) {
		t.Fatalf("notices = %q, want one naming the module", repeats)
	}

	cp, _ = repeatSetup(t, bouncer, assignBouncer, assignFileOne)
	cp.SetEntrypointSource(pluginSnapshot)
	if _, repeats, _ := servedRepeats(t, cp); len(repeats) != 0 {
		t.Fatalf("without the static configuration, notices = %q, want none", repeats)
	}
}

// Two instances of one plugin with settings of their own, such as two
// CrowdSec bouncers with different modes, can be meant. Both are served as
// assigned, and the notice says nothing was removed.
func TestIndependentInstancesOfOnePluginAreServedAsAssigned(t *testing.T) {
	cp, _ := repeatSetup(t, crowdsecHere, assignCrowdsec,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('crowdsec-stream', 'Crowdsec stream', 'plugin', '{"crowdsec":{"enabled":true,"crowdsecMode":"stream"}}')`,
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'crowdsec-stream', 50)`,
	)
	config, err := cp.GetMergedConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	served := serveConfig(t, config)
	expectServed(t, served.routerMiddlewares(t, "router-1"), "crowdsec", "crowdsec-stream", "badger")
	for _, name := range []string{"crowdsec", "crowdsec-stream"} {
		if _, declared := served.middlewares[name]; !declared {
			t.Errorf("%s is not declared", name)
		}
	}
	var repeats []string
	for _, w := range cp.Warnings() {
		if w.Code == RepeatedPlugin {
			repeats = append(repeats, w.Message)
		}
	}
	if len(repeats) != 1 || !strings.Contains(repeats[0], `as "Crowdsec" and "Crowdsec stream"`) || !strings.Contains(repeats[0], "Nothing was removed") {
		t.Fatalf("notices = %q, want one naming both and saying nothing was removed", repeats)
	}
}

// What the entry point adds runs on the router too. A repeat the entry point
// check already reports, Middleware Manager's Crowdsec beside the entry
// point's crowdsec@file, gets no second notice; a repeat it cannot see, one
// plugin under another key, gets this one; and the entry point itself adding
// two of one plugin is named as the entry point's.
func TestEntrypointMiddlewaresCountAsPartOfTheRouter(t *testing.T) {
	onEntrypoint := func(refs ...string) func() *EntrypointSnapshot {
		return func() *EntrypointSnapshot {
			s := pluginSnapshot()
			s.modules = map[string]string{"crowdsec": crowdsecModule, "bouncer": crowdsecModule}
			info := EntrypointInfo{Name: "websecure"}
			for _, ref := range refs {
				info.Middlewares = append(info.Middlewares, EntrypointMiddleware{Ref: ref, Kind: "crowdsec", Status: "enabled", Backend: BackendUnchecked})
				s.kinds[ref], s.plugins[ref] = "crowdsec", "crowdsec"
			}
			s.Entrypoints = []EntrypointInfo{info}
			return s
		}
	}

	t.Run("same key already reported", func(t *testing.T) {
		cp, _ := repeatSetup(t, crowdsecHere, assignCrowdsec)
		cp.SetEntrypointSource(onEntrypoint("crowdsec@file"))
		served, repeats, others := servedRepeats(t, cp)
		expectServed(t, served, "crowdsec", "badger")
		if len(repeats) != 0 {
			t.Errorf("notices = %q, want none", repeats)
		}
		if !reflect.DeepEqual(others, []string{"entrypoint_same_kind crowdsec@http"}) {
			t.Errorf("other notices = %v, want the same-kind one", others)
		}
	})

	t.Run("another key for the same module", func(t *testing.T) {
		cp, _ := repeatSetup(t,
			`INSERT INTO middlewares (id, name, type, config) VALUES ('bouncer', 'Bouncer', 'plugin', '{"bouncer":{"enabled":true}}')`,
			`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'bouncer', 100)`)
		cp.SetEntrypointSource(onEntrypoint("crowdsec@file"))
		served, repeats, others := servedRepeats(t, cp)
		expectServed(t, served, "bouncer", "badger")
		want := `bouncer@http: This router runs the crowdsec plugin (` + crowdsecModule + `) twice, ` +
			`as crowdsec@file (added by the entry point websecure) and "Bouncer".`
		if len(repeats) != 1 || !strings.HasPrefix(repeats[0], want) {
			t.Fatalf("notices = %q, want one starting %q", repeats, want)
		}
		if len(others) != 0 {
			t.Errorf("other notices = %v, want none", others)
		}
	})

	t.Run("two on the entry point", func(t *testing.T) {
		cp, _ := repeatSetup(t)
		cp.SetEntrypointSource(onEntrypoint("crowdsec@file", "crowdsec-appsec@file"))
		served, repeats, _ := servedRepeats(t, cp)
		expectServed(t, served, "badger")
		want := "crowdsec@file: This router runs the crowdsec plugin (" + crowdsecModule + ") twice, " +
			"as crowdsec@file (added by the entry point websecure) and crowdsec-appsec@file (added by the entry point websecure)."
		if len(repeats) != 1 || !strings.HasPrefix(repeats[0], want) {
			t.Fatalf("notices = %q, want one starting %q", repeats, want)
		}
	})

	t.Run("the very one is still left out", func(t *testing.T) {
		cp, _ := repeatSetup(t, assignFileOne)
		cp.SetEntrypointSource(onEntrypoint("crowdsec@file"))
		served, repeats, others := servedRepeats(t, cp)
		expectServed(t, served, "badger")
		if len(repeats) != 0 {
			t.Errorf("notices = %q, want none", repeats)
		}
		if !reflect.DeepEqual(others, []string{"entrypoint_duplicate crowdsec@file"}) {
			t.Errorf("other notices = %v, want the duplicate one", others)
		}
	})
}

// A chain is followed: one made here, through another chain, and one from
// another provider that Traefik reported, whose members belong to that
// provider. The notice says which chains a member is reached through, and the
// chain is served whole.
func TestRepeatsInsideChainsAreFound(t *testing.T) {
	t.Run("chains made here", func(t *testing.T) {
		cp, _ := repeatSetup(t, crowdsecHere, assignCrowdsec,
			`INSERT INTO middlewares (id, name, type, config) VALUES ('edge', 'Edge', 'chain', '{"middlewares":["inner"]}')`,
			`INSERT INTO middlewares (id, name, type, config) VALUES ('inner', 'Inner', 'chain', '{"middlewares":["crowdsec@file","edge"]}')`,
			`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'edge', 50)`)
		cp.SetEntrypointSource(pluginSnapshot)
		served, repeats, _ := servedRepeats(t, cp)
		expectServed(t, served, "crowdsec", "edge", "badger")
		want := `crowdsec@http: This router runs the crowdsec plugin twice, as "Crowdsec" and crowdsec@file (through "Edge", then "Inner").`
		if len(repeats) != 1 || !strings.HasPrefix(repeats[0], want) {
			t.Fatalf("notices = %q, want one starting %q", repeats, want)
		}
	})

	t.Run("a chain from another provider", func(t *testing.T) {
		cp, _ := repeatSetup(t, crowdsecHere, assignCrowdsec,
			`INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority) VALUES ('res-1', 'security@file', 50)`)
		cp.SetEntrypointSource(func() *EntrypointSnapshot {
			s := pluginSnapshot()
			s.kinds["security@file"] = "chain"
			s.chains["security@file"] = []string{"headers@file", "crowdsec@file", "security@file"}
			return s
		})
		served, repeats, _ := servedRepeats(t, cp)
		expectServed(t, served, "crowdsec", "security@file", "badger")
		want := `crowdsec@http: This router runs the crowdsec plugin twice, as "Crowdsec" and crowdsec@file (through security@file).`
		if len(repeats) != 1 || !strings.HasPrefix(repeats[0], want) {
			t.Fatalf("notices = %q, want one starting %q", repeats, want)
		}
	})

	t.Run("the same middleware twice is one instance", func(t *testing.T) {
		cp, _ := repeatSetup(t, assignFileOne,
			`INSERT INTO middlewares (id, name, type, config) VALUES ('edge', 'Edge', 'chain', '{"middlewares":["crowdsec@file"]}')`,
			`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'edge', 50)`)
		cp.SetEntrypointSource(pluginSnapshot)
		served, repeats, _ := servedRepeats(t, cp)
		expectServed(t, served, "crowdsec@file", "edge", "badger")
		if len(repeats) != 0 {
			t.Fatalf("notices = %q, want none", repeats)
		}
	})
}

// The reader keeps which middlewares Traefik reported as plugins, what
// chains from any provider hold, qualified by the chain's provider, and
// which module each plugin key in the static configuration loads, without
// its version.
func TestTheReaderKeepsPluginsChainsAndModules(t *testing.T) {
	middlewares := []map[string]any{
		{"name": "crowdsec@file", "provider": "file", "type": "crowdsec", "status": "enabled",
			"plugin": map[string]any{"crowdsec": map[string]any{"crowdsecLapiKey": "secret"}}},
		{"name": "security@file", "provider": "file", "type": "chain", "status": "enabled",
			"chain": map[string]any{"middlewares": []string{"crowdsec", "auth@docker"}}},
		{"name": "secure@file", "provider": "file", "type": "headers", "status": "enabled"},
	}
	fetcher := traefikAPI(t, []map[string]any{{"name": "websecure"}}, middlewares)
	static := func() (map[string]interface{}, error) {
		return map[string]interface{}{"experimental": map[string]interface{}{
			"plugins": map[string]interface{}{
				"crowdsec": map[string]interface{}{"moduleName": "github.com/maxlerebourg/Crowdsec-Bouncer-Traefik-Plugin", "version": "v1.4.2"},
			},
			"localPlugins": map[string]interface{}{
				"Bouncer": map[string]interface{}{"moduleName": crowdsecModule + "@v1.4.2"},
			},
		}}, nil
	}
	r := NewEntrypointReader(func() *TraefikFetcher { return fetcher }, static, nil)
	r.Refresh(context.Background())
	s := r.Snapshot()
	if got := s.PluginOf("crowdsec@file"); got != "crowdsec" {
		t.Errorf("PluginOf(crowdsec@file) = %q, want crowdsec", got)
	}
	if got := s.PluginOf("secure@file"); got != "" {
		t.Errorf("PluginOf(secure@file) = %q, want none", got)
	}
	if got, ok := s.ChainOf("security@file"); !ok || !reflect.DeepEqual(got, []string{"crowdsec@file", "auth@docker"}) {
		t.Errorf("ChainOf(security@file) = %v, %v, want its members qualified by file", got, ok)
	}
	for _, key := range []string{"crowdsec", "bouncer", "BOUNCER"} {
		if got := s.ModuleOf(key); got != crowdsecModule {
			t.Errorf("ModuleOf(%q) = %q, want %q", key, got, crowdsecModule)
		}
	}
}

// A change in which middlewares are plugins, what a chain holds or which
// module a key loads changes the notices, so it ends the cache even when no
// entry point adds anything.
func TestThePluginPictureChangingEndsTheCache(t *testing.T) {
	base := pluginSnapshot
	for name, change := range map[string]func(*EntrypointSnapshot){
		"a new plugin":   func(s *EntrypointSnapshot) { s.plugins["bouncer@file"] = "crowdsec" },
		"a chain member": func(s *EntrypointSnapshot) { s.chains["security@file"] = []string{"crowdsec@file"} },
		"a module":       func(s *EntrypointSnapshot) { s.modules = map[string]string{"crowdsec": crowdsecModule} },
	} {
		changed := base()
		change(changed)
		if sameSnapshot(base(), changed) {
			t.Errorf("%s: snapshots compare the same", name)
		}
	}
	if !sameSnapshot(base(), base()) {
		t.Error("two equal snapshots compare different")
	}
}
