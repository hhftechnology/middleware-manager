package services

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestMergeStateOrdersWarnings checks that warnings come out in one order for
// one configuration, by resource, then router, then code, so the status
// endpoint does not reshuffle its list between polls. A warning about a
// middleware, which names no resource, sorts by the middleware's name.
func TestMergeStateOrdersWarnings(t *testing.T) {
	want := []ProxyWarning{
		{Code: warnNameInUse},
		{Middleware: "a-chain", Code: warnFileReference},
		{Middleware: "b-chain", Code: warnFileReference},
		{ResourceID: "res-1", Router: "a", Code: warnPangolinMTLS},
		{ResourceID: "res-1", Router: "a", Code: warnRouterWithoutTLS},
		{ResourceID: "res-1", Router: "b", Code: warnNameInUse},
		{ResourceID: "res-2", Code: warnNameInUse},
	}
	tests := []struct {
		name  string
		given []int
	}{
		{name: "reversed", given: []int{6, 5, 4, 3, 2, 1, 0}},
		{name: "interleaved", given: []int{2, 0, 6, 4, 1, 5, 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &mergeState{}
			for _, i := range tt.given {
				s.warn(want[i])
			}
			if got := s.sortedWarnings(); !reflect.DeepEqual(got, want) {
				t.Errorf("sortedWarnings() = %+v, want %+v", got, want)
			}
		})
	}
}

// TestConfigSectionsRejectAMalformedSection checks that a section of the
// wrong shape is reported, naming the section, rather than served empty.
func TestConfigSectionsRejectAMalformedSection(t *testing.T) {
	tests := []struct {
		name    string
		doc     string
		wantErr string
	}{
		{name: "not an object", doc: `[]`, wantErr: "cannot unmarshal array"},
		{name: "http as a list", doc: `{"http":[]}`, wantErr: "read http"},
		{name: "routers as a string", doc: `{"http":{"routers":"x"}}`, wantErr: "read routers"},
		{name: "tls options as a number", doc: `{"tls":{"options":1}}`, wantErr: "read options"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var config ProxiedTraefikConfig
			err := json.Unmarshal([]byte(tt.doc), &config)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Unmarshal() error = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}
