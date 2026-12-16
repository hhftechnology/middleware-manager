package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

func TestReadRevocationLoad(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch strings.TrimSuffix(r.URL.Path, "/api/http/middlewares") {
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

	if keyed, err := ReadRevocationLoad(ctx, server.Client(), models.DataSourceConfig{URL: server.URL + "/keyed"}); err != nil || !keyed.Carries("7") {
		t.Errorf("a list written as an object = %+v, %v; want serial 7 listed", keyed, err)
	}

	for _, c := range []struct{ name, url, want string }{
		{"refused", server.URL + "/denied", "answered 401"},
		{"not JSON", server.URL + "/junk", "could not be read"},
		{"serials not a list", server.URL + "/serials", "revoked serials of m@http"},
		{"bad address", "http://[::1", "create the request"},
		{"unreachable", "http://127.0.0.1:1", "could not be reached"},
	} {
		t.Run(c.name, func(t *testing.T) {
			source := models.DataSourceConfig{URL: c.url}
			_, err := ReadRevocationLoad(ctx, http.DefaultClient, source)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}

	if (RevocationLoad{}).Carries("7") {
		t.Error("with no middleware nothing refuses the certificate")
	}
}

func TestTraefikAPISource(t *testing.T) {
	traefik := models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://traefik:8080"}
	other := models.DataSourceConfig{Type: models.TraefikAPI, URL: "http://edge:8080"}
	pangolin := models.DataSourceConfig{Type: models.PangolinAPI, URL: "http://pangolin"}

	for _, c := range []struct {
		name    string
		active  models.DataSourceConfig
		sources map[string]models.DataSourceConfig
		want    string
	}{
		{"the active Traefik source", other, map[string]models.DataSourceConfig{"traefik": traefik}, other.URL},
		{"the one named traefik", pangolin, map[string]models.DataSourceConfig{"edge": other, "traefik": traefik}, traefik.URL},
		{"the first Traefik source by name", pangolin, map[string]models.DataSourceConfig{"b": other, "a": traefik, "p": pangolin, "traefik": {Type: models.TraefikAPI}}, traefik.URL},
		{"none", pangolin, map[string]models.DataSourceConfig{"p": pangolin}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := TraefikAPISource(c.active, c.sources)
			if got.URL != c.want || ok != (c.want != "") {
				t.Fatalf("TraefikAPISource = %q, %v; want %q", got.URL, ok, c.want)
			}
		})
	}
}
