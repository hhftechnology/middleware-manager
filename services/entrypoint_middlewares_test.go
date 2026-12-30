package services

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil/fakeupstream"
	"github.com/hhftechnology/middleware-manager/models"
)

func staticReader(config map[string]interface{}, err error) func() (map[string]interface{}, error) {
	return func() (map[string]interface{}, error) { return config, err }
}

// reporterStatic is the static configuration from the report: CrowdSec from
// the file provider on websecure, and only the HTTP provider declared.
func reporterStatic(withFile bool) map[string]interface{} {
	providers := map[string]interface{}{"http": map[string]interface{}{"endpoint": "http://middleware-manager:3456/api/v1/traefik-config"}}
	if withFile {
		providers["file"] = map[string]interface{}{"filename": "/etc/traefik/dynamic_config.yml"}
	}
	return map[string]interface{}{
		"providers": providers,
		"entryPoints": map[string]interface{}{
			"web":       map[string]interface{}{"address": ":80"},
			"websecure": map[string]interface{}{"address": ":443", "http": map[string]interface{}{"middlewares": []interface{}{"crowdsec@file", " "}}},
		},
	}
}

func problemCodes(s *EntrypointSnapshot) []string {
	var out []string
	for _, p := range s.Problems {
		out = append(out, p.Code+" "+p.Entrypoint+" "+p.Middleware)
	}
	return out
}

func TestEntrypointReaderStaticFileWithoutFileProvider(t *testing.T) {
	r := NewEntrypointReader(nil, staticReader(reporterStatic(false), nil), nil)
	r.Refresh(context.Background())
	s := r.Snapshot()
	if s.Source != EntrypointSourceStaticFile {
		t.Fatalf("source = %q", s.Source)
	}
	want := []EntrypointInfo{{Name: "websecure", Middlewares: []EntrypointMiddleware{{Ref: "crowdsec@file", Status: "unknown"}}}}
	if !reflect.DeepEqual(s.Entrypoints, want) {
		t.Fatalf("entrypoints = %+v, want %+v", s.Entrypoints, want)
	}
	if got := problemCodes(s); !reflect.DeepEqual(got, []string{"entrypoint_file_provider_missing websecure crowdsec@file"}) {
		t.Fatalf("problems = %v", got)
	}
	if msg := s.Problems[0].Message; !strings.Contains(msg, "turns off every router on websecure") {
		t.Errorf("message = %q", msg)
	}
}

func TestEntrypointReaderStaticFileWithFileProvider(t *testing.T) {
	r := NewEntrypointReader(nil, staticReader(reporterStatic(true), nil), nil)
	r.Refresh(context.Background())
	if got := problemCodes(r.Snapshot()); got != nil {
		t.Fatalf("problems = %v, want none", got)
	}
}

func TestEntrypointReaderNothingToRead(t *testing.T) {
	for name, static := range map[string]func() (map[string]interface{}, error){
		"no file":     staticReader(nil, nil),
		"unreadable":  staticReader(nil, errors.New("permission denied")),
		"no reader":   nil,
		"no sections": staticReader(map[string]interface{}{"entryPoints": "not a map"}, nil),
	} {
		r := NewEntrypointReader(nil, static, nil)
		r.Refresh(context.Background())
		s := r.Snapshot()
		if len(s.Entrypoints) != 0 || len(s.Problems) != 0 {
			t.Errorf("%s: %+v", name, s)
		}
	}
	var nilReader *EntrypointReader
	if s := nilReader.Snapshot(); s.Source != EntrypointSourceNone {
		t.Errorf("nil reader source = %q", s.Source)
	}
	var nilSnapshot *EntrypointSnapshot
	if nilSnapshot.Middlewares([]string{"websecure"}) != nil || nilSnapshot.KindOf("x@file") != "" {
		t.Error("a nil snapshot reported middlewares")
	}
}

// traefikAPI serves the fake Traefik with its entry points and middlewares
// replaced.
func traefikAPI(t *testing.T, entrypoints, middlewares any) *TraefikFetcher {
	t.Helper()
	handler, err := fakeupstream.Handler(fakeupstream.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/entrypoints":
			_ = json.NewEncoder(w).Encode(entrypoints)
		case "/api/http/middlewares":
			_ = json.NewEncoder(w).Encode(middlewares)
		default:
			handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return newTraefikFetcherForTest(t, server)
}

// newTraefikFetcherForTest reads the test server through its own client,
// which reaches the loopback address the fetcher's guarded client refuses.
func newTraefikFetcherForTest(t *testing.T, server *httptest.Server) *TraefikFetcher {
	t.Helper()
	f := NewTraefikFetcher(models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL})
	f.httpClient = server.Client()
	return f
}

func TestEntrypointReaderPrefersTraefikAPI(t *testing.T) {
	entrypoints := []map[string]any{
		{"name": "web", "address": ":80"},
		{"name": "websecure", "address": ":443", "http": map[string]any{"middlewares": []string{"crowdsec@file", "ghost@file", "broken@file"}}},
	}
	middlewares := []map[string]any{
		{"name": "crowdsec@file", "provider": "file", "type": "crowdsec", "status": "enabled"},
		{"name": "broken@file", "provider": "file", "type": "bouncer", "status": "disabled"},
		{"name": "1-app-headers@http", "provider": "http", "type": "headers", "status": "enabled"},
	}
	fetcher := traefikAPI(t, entrypoints, middlewares)
	// The static file says something else; the API wins.
	r := NewEntrypointReader(func() *TraefikFetcher { return fetcher }, staticReader(reporterStatic(true), nil), nil)
	r.Refresh(context.Background())
	s := r.Snapshot()
	if s.Source != EntrypointSourceTraefikAPI {
		t.Fatalf("source = %q", s.Source)
	}
	want := []EntrypointMiddleware{
		{Ref: "crowdsec@file", Kind: "crowdsec", Status: "enabled", Backend: BackendUnchecked},
		{Ref: "ghost@file", Status: "missing"},
		{Ref: "broken@file", Kind: "bouncer", Status: "error"},
	}
	if got := s.Middlewares([]string{"websecure", "web", "websecure"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("websecure middlewares = %+v, want %+v", got, want)
	}
	if got := s.Middlewares([]string{"web"}); len(got) != 0 {
		t.Errorf("web middlewares = %+v, want none", got)
	}
	if got := problemCodes(s); !reflect.DeepEqual(got, []string{
		"entrypoint_middleware_missing websecure ghost@file",
		"entrypoint_middleware_error websecure broken@file",
	}) {
		t.Fatalf("problems = %v", got)
	}
	if s.KindOf("1-app-headers@http") != "headers" {
		t.Errorf("kind of a router's own middleware = %q", s.KindOf("1-app-headers@http"))
	}
}

// With HTTP and no file provider, Traefik's API lists crowdsec@file on the
// entry point but has no such middleware: both problems are reported.
func TestEntrypointReaderReporterCaseFromTraefikAPI(t *testing.T) {
	entrypoints := []map[string]any{{"name": "websecure", "http": map[string]any{"middlewares": []string{"crowdsec@file"}}}}
	fetcher := traefikAPI(t, entrypoints, []map[string]any{})
	r := NewEntrypointReader(func() *TraefikFetcher { return fetcher }, staticReader(reporterStatic(false), nil), nil)
	r.Refresh(context.Background())
	if got := problemCodes(r.Snapshot()); !reflect.DeepEqual(got, []string{
		"entrypoint_file_provider_missing websecure crowdsec@file",
	}) {
		t.Fatalf("problems = %v, want the missing file provider named first", got)
	}
}

func TestEntrypointReaderFallsBackWhenTraefikDoesNotAnswer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	t.Cleanup(server.Close)
	fetcher := newTraefikFetcherForTest(t, server)
	r := NewEntrypointReader(func() *TraefikFetcher { return fetcher }, staticReader(reporterStatic(true), nil), nil)
	r.Refresh(context.Background())
	if s := r.Snapshot(); s.Source != EntrypointSourceStaticFile || len(s.Entrypoints) != 1 {
		t.Fatalf("snapshot = %+v, want the static file", s)
	}
	r = NewEntrypointReader(func() *TraefikFetcher { return nil }, nil, nil)
	r.Refresh(context.Background())
	if s := r.Snapshot(); s.Source != EntrypointSourceNone {
		t.Fatalf("source = %q, want none", s.Source)
	}
}

func TestEntrypointReaderCallsChangedOnlyOnChange(t *testing.T) {
	var calls atomic.Int32
	config := reporterStatic(false)
	r := NewEntrypointReader(nil, func() (map[string]interface{}, error) { return config, nil }, func() { calls.Add(1) })
	r.Refresh(context.Background())
	r.Refresh(context.Background())
	if calls.Load() != 1 {
		t.Fatalf("changed called %d times for one change", calls.Load())
	}
	config = reporterStatic(true)
	r.Refresh(context.Background())
	if calls.Load() != 1 {
		t.Fatalf("changed called %d times; a new file provider changes no served router", calls.Load())
	}
	config["entryPoints"].(map[string]interface{})["web"] = map[string]interface{}{"http": map[string]interface{}{"middlewares": []interface{}{"x@file"}}}
	r.Refresh(context.Background())
	if calls.Load() != 2 {
		t.Fatalf("changed called %d times, want 2 after an entry point middleware was added", calls.Load())
	}
}

func TestEntrypointReaderStartStop(t *testing.T) {
	var reads atomic.Int32
	r := NewEntrypointReader(nil, func() (map[string]interface{}, error) {
		reads.Add(1)
		return reporterStatic(false), nil
	}, nil)
	go r.Start(5 * time.Millisecond)
	deadline := time.Now().Add(5 * time.Second)
	for reads.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	r.Stop()
	if reads.Load() == 0 || r.Snapshot().Source != EntrypointSourceStaticFile {
		t.Fatal("Start did not read the static file on its tick")
	}
	NewEntrypointReader(nil, nil, nil).Stop() // stopping a reader that never started returns
}

func TestQualifyRefAndMiddlewareKind(t *testing.T) {
	if QualifyRef("crowdsec", "http") != "crowdsec@http" || QualifyRef("crowdsec@file", "http") != "crowdsec@file" {
		t.Error("QualifyRef")
	}
	for want, definition := range map[string]map[string]interface{}{
		"crowdsec":  {"plugin": map[string]interface{}{"crowdsec": map[string]interface{}{}}},
		"ratelimit": {"rateLimit": map[string]interface{}{}},
		"":          {},
	} {
		if got := MiddlewareKind(definition); got != want {
			t.Errorf("MiddlewareKind(%v) = %q, want %q", definition, got, want)
		}
	}
	for _, odd := range []map[string]interface{}{
		{"plugin": "not a map"},
		{"plugin": map[string]interface{}{"a": 1, "b": 2}},
		{"headers": 1, "rateLimit": 2},
	} {
		if got := MiddlewareKind(odd); got != "" {
			t.Errorf("MiddlewareKind(%v) = %q, want empty", odd, got)
		}
	}
}

// Reading the same nothing from another source, or finding a problem, does
// not end the configuration cache: neither changes what Traefik is served.
func TestEntrypointReaderIgnoresChangesThatDoNotReachTraefik(t *testing.T) {
	var calls atomic.Int32
	config := map[string]interface{}{"providers": map[string]interface{}{}}
	r := NewEntrypointReader(nil, func() (map[string]interface{}, error) { return config, nil }, func() { calls.Add(1) })
	r.Refresh(context.Background())
	if calls.Load() != 0 {
		t.Fatalf("an empty static file ended the cache %d times", calls.Load())
	}
}

// When Traefik answers its entry points but not its middleware list, what the
// entry points add is not known to be missing. It reads as unknown, with no
// "missing" problem, and nothing is left off a router on it.
func TestEntrypointReaderPartialTraefikAnswerIsUnknownNotMissing(t *testing.T) {
	handler, err := fakeupstream.Handler(fakeupstream.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/entrypoints":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"name": "websecure", "address": ":443", "http": map[string]any{"middlewares": []string{"crowdsec@file"}}},
			})
		case "/api/http/middlewares":
			http.Error(w, "down", http.StatusServiceUnavailable)
		default:
			handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	fetcher := newTraefikFetcherForTest(t, server)
	r := NewEntrypointReader(func() *TraefikFetcher { return fetcher }, nil, nil)
	r.Refresh(context.Background())
	s := r.Snapshot()
	if s.Source != EntrypointSourceTraefikAPI {
		t.Fatalf("source = %q", s.Source)
	}
	if got := s.Entrypoints[0].Middlewares[0]; got.Status != "unknown" || got.Kind != "" {
		t.Fatalf("middleware = %+v, want status unknown", got)
	}
	for _, p := range s.Problems {
		if p.Code == EntrypointProblemMissing {
			t.Fatalf("a middleware Traefik did not list was reported missing: %+v", p)
		}
	}
	if c := s.Coverage([]string{"websecure"}, "crowdsec@file", time.Now()); c != CoverageUnconfirmed {
		t.Fatalf("coverage = %v, want unconfirmed", c)
	}
}
