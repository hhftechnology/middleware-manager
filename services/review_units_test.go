package services

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"
)

func TestConnectionErrorKeepsItsCause(t *testing.T) {
	cause := errors.New("dial tcp: refused")
	err := &ConnectionError{Reason: "the data source refused the connection", err: cause}
	if !errors.Is(err, cause) {
		t.Error("errors.Is does not reach the cause")
	}
	if got := err.Error(); got != "the data source refused the connection: dial tcp: refused" {
		t.Errorf("Error() = %q", got)
	}
	bare := &ConnectionError{Reason: "plain"}
	if bare.Error() != "plain" || bare.Unwrap() != nil {
		t.Errorf("a reason alone = %q, %v", bare.Error(), bare.Unwrap())
	}
	// Any other error gets the general reason, never its own text.
	if got := ConnectionProblem(errors.New("http://secret.example/api: token rejected")); got != "the data source could not be reached" {
		t.Errorf("ConnectionProblem(other) = %q", got)
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

func TestReachFailureNamesTheKind(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"deadline", fmt.Errorf("get: %w", context.DeadlineExceeded), "the data source did not answer in time"},
		{"network timeout", &net.OpError{Op: "dial", Err: timeoutError{}}, "the data source did not answer in time"},
		{"unknown host", &net.DNSError{Err: "no such host", Name: "nowhere.invalid"}, "the data source's host name could not be found"},
		{"refused", fmt.Errorf("dial: %w", syscall.ECONNREFUSED), "the data source refused the connection"},
		{"unknown authority", fmt.Errorf("tls: %w", x509.UnknownAuthorityError{}), "the data source's TLS certificate could not be verified"},
		{"host name mismatch", fmt.Errorf("tls: %w", x509.HostnameError{Host: "a.example"}), "the data source's TLS certificate could not be verified"},
		{"anything else", errors.New("unexpected EOF"), "the data source could not be reached"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := reachFailure(tt.err)
			if got.Reason != tt.want {
				t.Errorf("reason = %q, want %q", got.Reason, tt.want)
			}
			if !errors.Is(got, tt.err) {
				t.Error("the original error is not kept for the log")
			}
		})
	}
}

func TestVerbatimOnlyWhenSet(t *testing.T) {
	var none *ProxiedTraefikConfig
	if _, ok := none.Verbatim(); ok {
		t.Error("a nil configuration has verbatim bytes")
	}
	if _, ok := (&ProxiedTraefikConfig{upstream: []byte(`{}`)}).Verbatim(); ok {
		t.Error("upstream bytes alone count as verbatim")
	}
	got, ok := (&ProxiedTraefikConfig{verbatim: []byte(`{"a":1}`)}).Verbatim()
	if !ok || string(got) != `{"a":1}` {
		t.Errorf("Verbatim() = %q, %v", got, ok)
	}
}

func TestTLSOptionSettingsReadsBothForms(t *testing.T) {
	if s, ok := tlsOptionSettings(map[string]interface{}{"minVersion": "VersionTLS12"}); !ok || s["minVersion"] != "VersionTLS12" {
		t.Errorf("built option = %v, %v", s, ok)
	}
	if s, ok := tlsOptionSettings(json.RawMessage(`{"clientAuth":{"clientAuthType":"RequireAndVerifyClientCert"}}`)); !ok || s["clientAuth"] == nil {
		t.Errorf("upstream bytes = %v, %v", s, ok)
	}
	if _, ok := tlsOptionSettings(json.RawMessage(`[1,2]`)); ok {
		t.Error("bytes that are not an object were read")
	}
	if _, ok := tlsOptionSettings("text"); ok {
		t.Error("a string was read as an option")
	}
}

func TestRouterTLSBytesKeepsWhatWasSent(t *testing.T) {
	if routerTLSBytes([]byte(`not json`)) != nil {
		t.Error("unreadable section gave router TLS")
	}
	got := routerTLSBytes([]byte(`{"routers":{"a":{"tls":{ "options" : "x" }},"b":{"rule":"Host(` + "`b`" + `)"},"c":"odd"}}`))
	if len(got) != 1 || string(got["a"]) != `{ "options" : "x" }` {
		t.Errorf("routerTLSBytes = %v, want only a, with its spacing", got)
	}
}

func TestSameAsUpstream(t *testing.T) {
	if same, err := sameAsUpstream(&ProxiedTraefikConfig{}); same || err != nil {
		t.Errorf("no upstream = %v, %v", same, err)
	}
	if _, err := sameAsUpstream(&ProxiedTraefikConfig{upstream: []byte(`{broken`)}); err == nil {
		t.Error("unreadable upstream bytes were not reported")
	}
	var config ProxiedTraefikConfig
	raw := []byte(`{"http":{"routers":{"r":{"rule":"Host(` + "`a`" + `)","service":"s"}}}}`)
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	config.upstream = raw
	if same, err := sameAsUpstream(&config); !same || err != nil {
		t.Errorf("unchanged = %v, %v; want true", same, err)
	}
	config.HTTP.Routers["r"].(map[string]interface{})["priority"] = 5
	if same, err := sameAsUpstream(&config); same || err != nil {
		t.Errorf("changed = %v, %v; want false", same, err)
	}
}

func TestUpstreamClientAuth(t *testing.T) {
	config := &ProxiedTraefikConfig{TLS: &TLSConfig{Options: map[string]interface{}{
		"pangolin-mtls": json.RawMessage(`{"clientAuth":{"caFiles":["/ca.pem"]}}`),
		"plain":         json.RawMessage(`{"minVersion":"VersionTLS12"}`),
		"broken":        json.RawMessage(`[]`),
		"ours":          map[string]interface{}{"clientAuth": map[string]interface{}{}},
		"no-cert":       json.RawMessage(`{"clientAuth":{"caFiles":["/ca.pem"],"clientAuthType":"NoClientCert"}}`),
		"if-given":      json.RawMessage(`{"clientAuth":{"clientAuthType":"VerifyClientCertIfGiven"}}`),
		"empty":         json.RawMessage(`{"clientAuth":{}}`),
		"typed":         map[string]interface{}{"clientAuth": map[string]interface{}{"caFiles": []string{"/ca.pem"}}},
	}}}
	s := &mergeState{upstream: map[string]map[string]struct{}{objectKindTLSOption: {
		"pangolin-mtls": {}, "plain": {}, "broken": {}, "no-cert": {}, "if-given": {}, "empty": {}, "typed": {},
	}}}
	for option, want := range map[string]bool{
		"pangolin-mtls": true, "plain": false, "broken": false, "ours": false, "missing": false,
		"no-cert": false, "if-given": true, "empty": false, "typed": true,
	} {
		if got := s.upstreamClientAuth(config, option); got != want {
			t.Errorf("upstreamClientAuth(%q) = %v, want %v", option, got, want)
		}
	}
}

func TestPangolinTargetWithoutADataSource(t *testing.T) {
	t.Setenv("PANGOLIN_URL", "")
	cp := &ConfigProxy{pangolinURL: "http://start.example:3001"}
	if url, ds := cp.pangolinTarget(); url != "http://start.example:3001" || ds != nil {
		t.Errorf("start address = %q, %v; want it with no credentials", url, ds)
	}
	cp.pangolinURL = ""
	t.Setenv("PANGOLIN_URL", "http://env.example:3001")
	if url, ds := cp.pangolinTarget(); url != "http://env.example:3001" || ds != nil {
		t.Errorf("environment address = %q, %v", url, ds)
	}
	t.Setenv("PANGOLIN_URL", "")
	if url, ds := cp.pangolinTarget(); url != "http://pangolin:3001" || ds != nil {
		t.Errorf("default address = %q, %v", url, ds)
	}
}
