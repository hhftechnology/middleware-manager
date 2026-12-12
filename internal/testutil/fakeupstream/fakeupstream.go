// Package fakeupstream serves what Middleware Manager reads from outside: a
// Pangolin traefik-config endpoint, the Traefik API and the Traefik plugin
// catalogue. The integration test,
// the browser tests and the screenshots all run against it, so they see the
// same, fixed data.
//
// One handler serves both. Pangolin lives under /api/v1, so a manager is
// pointed at base+"/api/v1" for Pangolin and at base for Traefik.
package fakeupstream

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
)

//go:embed fixtures/*.json
var fixtures embed.FS

// PangolinPath is where the Pangolin fixture is served, below the address a
// manager is given as PANGOLIN_API_URL.
const PangolinPath = "/api/v1"

// CataloguePath is where the plugin catalogue fixture is served. A manager is
// pointed at base+CataloguePath as PLUGIN_CATALOGUE_URL.
const CataloguePath = "/plugin-catalogue"

// WithoutGrafanaPath serves the Pangolin fixture with the Grafana routers
// left out, as Pangolin does once a resource is deleted. A manager pointed at
// base+WithoutGrafanaPath marks the Grafana resource disabled.
const WithoutGrafanaPath = "/without-grafana" + PangolinPath

// grafanaRouters are the routers WithoutGrafanaPath leaves out.
var grafanaRouters = []string{"2-grafana-router", "2-grafana-router-redirect"}

// Options changes what the fake answers.
type Options struct {
	// PangolinDown makes the Pangolin endpoint answer 502, as an unreachable
	// Pangolin does behind a proxy. The Traefik API keeps answering.
	PangolinDown bool
}

// traefikFixture holds the Traefik API's answers, one field per endpoint.
// Each is kept as raw JSON so it is served exactly as written.
type traefikFixture struct {
	Version         json.RawMessage `json:"version"`
	Overview        json.RawMessage `json:"overview"`
	Entrypoints     json.RawMessage `json:"entrypoints"`
	HTTPRouters     json.RawMessage `json:"httpRouters"`
	HTTPServices    json.RawMessage `json:"httpServices"`
	HTTPMiddlewares json.RawMessage `json:"httpMiddlewares"`
	TCPRouters      json.RawMessage `json:"tcpRouters"`
	TCPServices     json.RawMessage `json:"tcpServices"`
	TCPMiddlewares  json.RawMessage `json:"tcpMiddlewares"`
	UDPRouters      json.RawMessage `json:"udpRouters"`
	UDPServices     json.RawMessage `json:"udpServices"`
}

// Handler returns the fake. It fails only if the embedded fixtures do not
// read, which a test of this package catches.
func Handler(opts Options) (http.Handler, error) {
	pangolin, err := fixtures.ReadFile("fixtures/pangolin.json")
	if err != nil {
		return nil, fmt.Errorf("read the pangolin fixture: %w", err)
	}
	raw, err := fixtures.ReadFile("fixtures/traefik.json")
	if err != nil {
		return nil, fmt.Errorf("read the traefik fixture: %w", err)
	}
	catalogue, err := fixtures.ReadFile("fixtures/catalogue.json")
	if err != nil {
		return nil, fmt.Errorf("read the catalogue fixture: %w", err)
	}
	var traefik traefikFixture
	if err := json.Unmarshal(raw, &traefik); err != nil {
		return nil, fmt.Errorf("decode the traefik fixture: %w", err)
	}

	withoutGrafana, err := withoutRouters(pangolin, grafanaRouters)
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+PangolinPath+"/traefik-config", func(w http.ResponseWriter, r *http.Request) {
		if opts.PangolinDown {
			http.Error(w, "pangolin is unreachable", http.StatusBadGateway)
			return
		}
		writeJSON(w, pangolin)
	})

	mux.HandleFunc("GET "+WithoutGrafanaPath+"/traefik-config", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, withoutGrafana)
	})

	for path, body := range map[string]json.RawMessage{
		"/api/version":          traefik.Version,
		"/api/overview":         traefik.Overview,
		"/api/entrypoints":      traefik.Entrypoints,
		"/api/http/routers":     traefik.HTTPRouters,
		"/api/http/services":    traefik.HTTPServices,
		"/api/http/middlewares": traefik.HTTPMiddlewares,
		"/api/tcp/routers":      traefik.TCPRouters,
		"/api/tcp/services":     traefik.TCPServices,
		"/api/tcp/middlewares":  traefik.TCPMiddlewares,
		"/api/udp/routers":      traefik.UDPRouters,
		"/api/udp/services":     traefik.UDPServices,
		CataloguePath:           catalogue,
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, body)
		})
	}
	return mux, nil
}

// withoutRouters is the Pangolin configuration with the named HTTP routers
// removed and everything else as written.
func withoutRouters(pangolin []byte, names []string) ([]byte, error) {
	var config map[string]json.RawMessage
	if err := json.Unmarshal(pangolin, &config); err != nil {
		return nil, fmt.Errorf("decode the pangolin fixture: %w", err)
	}
	var section map[string]json.RawMessage
	if err := json.Unmarshal(config["http"], &section); err != nil {
		return nil, fmt.Errorf("decode the pangolin fixture's http section: %w", err)
	}
	var routers map[string]json.RawMessage
	if err := json.Unmarshal(section["routers"], &routers); err != nil {
		return nil, fmt.Errorf("decode the pangolin fixture's routers: %w", err)
	}
	for _, name := range names {
		delete(routers, name)
	}
	var err error
	if section["routers"], err = json.Marshal(routers); err != nil {
		return nil, fmt.Errorf("encode the routers: %w", err)
	}
	if config["http"], err = json.Marshal(section); err != nil {
		return nil, fmt.Errorf("encode the http section: %w", err)
	}
	return json.Marshal(config)
}

func writeJSON(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}
