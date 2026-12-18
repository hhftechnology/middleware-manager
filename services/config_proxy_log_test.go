package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// linesWith returns the logged lines that contain any of the fragments, so a
// test can follow one kind of line among the debug lines around it.
func linesWith(lines []string, fragments ...string) []string {
	var out []string
	for _, line := range lines {
		for _, fragment := range fragments {
			if strings.Contains(line, fragment) {
				out = append(out, line)
				break
			}
		}
	}
	return out
}

// levelsOf returns the level field of each line.
func levelsOf(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		level, _, _ := strings.Cut(strings.TrimPrefix(line, "level="), " ")
		out = append(out, level)
	}
	return out
}

// TestConfigProxyLogsAFailedBuildOnce: Traefik polls every few seconds, so an
// upstream that stays down is a warning once and debug after that, and the
// first build that works again is written once.
func TestConfigProxyLogsAFailedBuildOnce(t *testing.T) {
	var down atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"http":{}}`))
	}))
	t.Cleanup(upstream.Close)
	cp := newProxyAt(t, newTestDB(t), newTestConfigManager(t), upstream.URL)
	buf := captureLogs(t)

	steps := []struct {
		down      bool
		wantErr   bool
		wantLines []string
	}{
		{true, true, []string{"level=WARN msg=\"the Traefik configuration could not be built, so Traefik gets an error"}},
		{true, true, []string{"level=DEBUG msg=\"the Traefik configuration could not be built, so Traefik gets an error"}},
		{false, false, []string{"level=INFO msg=\"the Traefik configuration can be built again\""}},
		{false, false, nil},
		{true, false, []string{"level=WARN msg=\"the Traefik configuration could not be built, so Traefik keeps the last one built"}},
		{true, false, []string{"level=DEBUG msg=\"the Traefik configuration could not be built, so Traefik keeps the last one built"}},
		{false, false, []string{"level=INFO msg=\"the Traefik configuration can be built again\""}},
	}
	for i, step := range steps {
		buf.Reset()
		down.Store(step.down)
		cp.cacheExpiry = time.Now().Add(-time.Second)
		_, err := cp.GetMergedConfig(context.Background())
		if (err != nil) != step.wantErr {
			t.Fatalf("step %d: err = %v, want error %v", i, err, step.wantErr)
		}
		got := linesWith(logLines(buf), "configuration could not be built", "configuration can be built again")
		if len(got) != len(step.wantLines) {
			t.Fatalf("step %d: logged %q, want %d line(s) like %q", i, got, len(step.wantLines), step.wantLines)
		}
		for j, want := range step.wantLines {
			if !strings.HasPrefix(got[j], want) {
				t.Errorf("step %d: logged %q, want it to start %q", i, got[j], want)
			}
		}
	}
}

// TestConfigProxyLogsABrokenMiddlewareOnce: a stored middleware that cannot
// be served is a warning on the build that first finds it, debug while it
// stays, and a warning again if it comes back after being fixed.
func TestConfigProxyLogsABrokenMiddlewareOnce(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"http":{}}`))
	}))
	t.Cleanup(upstream.Close)
	db := newTestDB(t)
	for _, stmt := range []string{
		`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, entrypoints)
		 VALUES ('res-1', 'router-1', 'app.example.com', 'app-svc', 'org', 'site', 'active', 'websecure')`,
		`INSERT INTO middlewares (id, name, type, config) VALUES ('broken', 'Broken', 'headers', '{not json')`,
		`INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'broken', 100)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	cp := newProxyAt(t, db, newTestConfigManager(t), upstream.URL)
	buf := captureLogs(t)

	setConfig := func(config string) {
		if _, err := db.Exec(`UPDATE middlewares SET config = ? WHERE id = 'broken'`, config); err != nil {
			t.Fatalf("update middleware: %v", err)
		}
	}
	steps := []struct {
		config string
		want   []string
	}{
		{"{not json", []string{"WARN"}},
		{"{not json", []string{"DEBUG"}},
		{`{"frameDeny":true}`, nil},
		{"{not json", []string{"WARN"}},
	}
	for i, step := range steps {
		buf.Reset()
		setConfig(step.config)
		cp.InvalidateCache()
		if _, err := cp.GetMergedConfig(context.Background()); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		got := linesWith(logLines(buf), "stored configuration is not valid JSON")
		if strings.Join(levelsOf(got), ",") != strings.Join(step.want, ",") {
			t.Errorf("step %d: logged %q, want levels %v", i, got, step.want)
		}
		for _, line := range got {
			if !strings.Contains(line, "id=broken") || !strings.Contains(line, "middlewares screen") {
				t.Errorf("step %d: %q does not name the middleware and what to do", i, line)
			}
		}
	}
}
