package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

func TestReadRevocationLoad(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if prefix, ok := strings.CutSuffix(r.URL.Path, "/api/version"); ok {
			if prefix == "/noversion" {
				_, _ = w.Write([]byte(`{"Version":"3.6.12"}`))
				return
			}
			_, _ = w.Write([]byte(`{"Version":"3.6.12","startDate":"2026-12-01T00:00:00Z"}`))
			return
		}
		switch strings.TrimSuffix(r.URL.Path, "/api/http/middlewares") {
		case "/paged", "/brokenpage":
			if r.URL.Query().Get("per_page") != "100" {
				t.Errorf("per_page = %q, want 100", r.URL.Query().Get("per_page"))
			}
			if r.URL.Query().Get("page") == "1" {
				w.Header().Set("X-Next-Page", "2")
				_, _ = w.Write([]byte(`[{"name":"a@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":["7"]}}}]`))
				return
			}
			if strings.HasPrefix(r.URL.Path, "/brokenpage") {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Header().Set("X-Next-Page", "1")
			_, _ = w.Write([]byte(`[{"name":"b@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":[]}}}]`))
		case "/denied":
			w.WriteHeader(http.StatusUnauthorized)
		case "/junk":
			_, _ = w.Write([]byte(`not json`))
		case "/serials":
			_, _ = w.Write([]byte(`[{"name":"m@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":"7"}}}]`))
		case "/keyed":
			_, _ = w.Write([]byte(`[{"name":"m@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":{"0":"7"}}}}]`))
		default:
			_, _ = w.Write([]byte(`[{"name":"m@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":["7"]}}}]`))
		}
	}))
	defer server.Close()
	ctx := context.Background()

	basic := models.DataSourceConfig{URL: server.URL}
	basic.BasicAuth.Username, basic.BasicAuth.Password = "admin", "pw"
	load, err := ReadRevocationLoad(ctx, server.Client(), basic)
	if err != nil || !load.Carries("7") || load.Carries("8") {
		t.Fatalf("load = %+v, %v; want serial 7 listed and 8 not", load, err)
	}
	if !strings.HasPrefix(gotAuth, "Basic ") {
		t.Errorf("Authorization = %q, want basic auth", gotAuth)
	}
	if _, err := ReadRevocationLoad(ctx, server.Client(), models.DataSourceConfig{URL: server.URL, BearerToken: "tok"}); err != nil || gotAuth != "Bearer tok" {
		t.Errorf("Authorization = %q (%v), want the bearer token", gotAuth, err)
	}

	if !load.StartedAt.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !load.StartedBefore(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("StartedAt = %v, want Traefik's start date", load.StartedAt)
	}

	// Every page counts: the middleware on the second page lists nothing.
	paged, err := ReadRevocationLoad(ctx, server.Client(), models.DataSourceConfig{URL: server.URL + "/paged"})
	if err != nil || paged.Middlewares != 2 || paged.Carries("7") {
		t.Errorf("paged load = %+v, %v; want both pages read and 7 not carried by all", paged, err)
	}

	if keyed, err := ReadRevocationLoad(ctx, server.Client(), models.DataSourceConfig{URL: server.URL + "/keyed"}); err != nil || !keyed.Carries("7") {
		t.Errorf("a list written as an object = %+v, %v; want serial 7 listed", keyed, err)
	}

	for _, c := range []struct{ name, url, want string }{
		{"refused", server.URL + "/denied", "answered 401"},
		{"not JSON", server.URL + "/junk", "could not be read"},
		{"serials not a list", server.URL + "/serials", "revoked serials of m@http"},
		{"a later page fails", server.URL + "/brokenpage", "answered 502"},
		{"no start date", server.URL + "/noversion", "did not say when Traefik started"},
		{"bad address", "http://[::1", "create the request"},
		{"unreachable", "http://127.0.0.1:1", "could not be reached"},
	} {
		t.Run(c.name, func(t *testing.T) {
			source := models.DataSourceConfig{URL: c.url}
			_, err := ReadRevocationLoad(ctx, server.Client(), source)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}

	if (RevocationLoad{}).Carries("7") {
		t.Error("with no middleware nothing refuses the certificate")
	}
}

func TestTraefikAPISources(t *testing.T) {
	traefik := models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://traefik:8080"}
	edge := models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://edge:8080"}
	pangolin := models.DataSourceConfig{Type: models.PangolinAPI, URL: "http://pangolin"}
	lone := models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://lone:8080"}

	for _, c := range []struct {
		name    string
		active  models.DataSourceConfig
		sources map[string]models.DataSourceConfig
		want    []string
	}{
		{"every Traefik source by name", pangolin, map[string]models.DataSourceConfig{"traefik": traefik, "edge": edge, "p": pangolin, "blank": {Type: models.TraefikAPI}}, []string{"blank", "edge", "traefik"}},
		{"unaddressed active source", models.DataSourceConfig{Type: models.TraefikAPI}, map[string]models.DataSourceConfig{"edge": edge}, []string{"edge", "active"}},
		{"an address listed twice is read once", traefik, map[string]models.DataSourceConfig{"a": traefik, "b": traefik}, []string{"a"}},
		{"an active Traefik no named source reaches", lone, map[string]models.DataSourceConfig{"traefik": traefik}, []string{"traefik", "active"}},
		{"none", pangolin, map[string]models.DataSourceConfig{"p": pangolin}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, instance := range TraefikAPISources(c.active, c.sources) {
				got = append(got, instance.Name)
			}
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("TraefikAPISources = %v, want %v", got, c.want)
			}
		})
	}

	var load RevocationLoad
	load.Add(RevocationLoad{Middlewares: 1, serials: []map[string]bool{{"7": true}}})
	if !load.Carries("7") {
		t.Fatal("one Traefik that lists the serial carries it")
	}
	load.Add(RevocationLoad{Middlewares: 1, serials: []map[string]bool{{}}})
	if load.Carries("7") {
		t.Error("a second Traefik that does not list the serial still accepts the certificate")
	}
}

// TestReadRevocationLoadAcrossARestart covers a Traefik that restarts while
// its middlewares are read, as it does to load a plugin upgrade: the start
// read before and after must agree, so the old process's middlewares are
// never paired with the new process's start.
func TestReadRevocationLoadAcrossARestart(t *testing.T) {
	var versions atomic.Int32
	// restarts is how many reads of the start each give a new one.
	restarts := int32(0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			n := versions.Add(1)
			start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			if n <= restarts {
				start = start.Add(time.Duration(n) * time.Minute)
			} else {
				start = start.Add(time.Duration(restarts) * time.Minute)
			}
			_, _ = fmt.Fprintf(w, `{"startDate":%q}`, start.Format(time.RFC3339))
			return
		}
		_, _ = w.Write([]byte(`[{"name":"m@http","status":"enabled","plugin":{"mtlswhitelist":{"revokedSerials":["7"]}}}]`))
	}))
	defer server.Close()
	source := models.DataSourceConfig{URL: server.URL}

	// One restart under the first read: the second read agrees with itself.
	restarts = 2
	load, err := ReadRevocationLoad(context.Background(), server.Client(), source)
	if err != nil || !load.Carries("7") {
		t.Fatalf("load = %+v, %v; want it read again after the restart", load, err)
	}
	if want := time.Date(2026, 12, 1, 0, 2, 0, 0, time.UTC); !load.StartedAt.Equal(want) {
		t.Errorf("StartedAt = %v, want the start that both reads agree on, %v", load.StartedAt, want)
	}

	// A Traefik that keeps restarting under every read is reported.
	versions.Store(0)
	restarts = 100
	if _, err := ReadRevocationLoad(context.Background(), server.Client(), source); !errors.Is(err, errTraefikRestarting) {
		t.Errorf("error = %v, want errTraefikRestarting", err)
	}
}
