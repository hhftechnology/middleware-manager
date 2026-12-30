package services

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
)

func text(s string) sql.NullString { return sql.NullString{String: s, Valid: true} }

// TestResourceMTLSMiddleware builds the mtlswhitelist middleware of one
// resource from the global mTLS settings and the resource's own. A resource
// setting replaces the global one; an empty one, as the screen saves a field
// left blank, keeps the global one; a resource setting that is not valid JSON
// is left out with a warning, so the global one still applies.
func TestResourceMTLSMiddleware(t *testing.T) {
	global := &mtlsConfigData{
		CACertPath:      "/certs/ca.crt",
		Rules:           []interface{}{map[string]interface{}{"type": "header"}},
		RequestHeaders:  map[string]string{"X-Client": "[[.Cert.Subject.CommonName]]"},
		RefreshInterval: "10m",
	}
	tests := []struct {
		name      string
		global    *mtlsConfigData
		resource  resourceData
		want      string
		wantWarns []string
	}{
		{
			name:     "only the CA file",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt"},
			resource: resourceData{ID: "res-1"},
			want:     `{"caFiles":["/certs/ca.crt"]}`,
		},
		{
			name:     "global settings with a message and no code reject with 403",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt", RejectMessage: "no"},
			resource: resourceData{ID: "res-1"},
			want:     `{"caFiles":["/certs/ca.crt"],"rejectMessage":{"code":403,"message":"no"}}`,
		},
		{
			name:     "global code with no message",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt", RejectCode: 451},
			resource: resourceData{ID: "res-1"},
			want:     `{"caFiles":["/certs/ca.crt"],"rejectMessage":{"code":451}}`,
		},
		{
			name:     "every global setting",
			global:   global,
			resource: resourceData{ID: "res-1"},
			want: `{"caFiles":["/certs/ca.crt"],"refreshInterval":"10m","requestHeaders":{"X-Client":"[[.Cert.Subject.CommonName]]"},` +
				`"rules":[{"type":"header"}]}`,
		},
		{
			name:   "resource settings replace the global ones",
			global: global,
			resource: resourceData{ID: "res-1",
				MTLSRules: text(`[{"type":"ip"}]`), MTLSRequestHdrs: text(`{"X-Org":"[[.Cert.Subject.Organization]]"}`),
				MTLSRejectMsg: text("go away"), MTLSRejectCode: sql.NullInt64{Int64: 401, Valid: true},
				MTLSRefresh: text("1m"), MTLSExternal: text(`{"url":"https://allow.example.com"}`)},
			want: `{"caFiles":["/certs/ca.crt"],"externalData":{"url":"https://allow.example.com"},"refreshInterval":"1m",` +
				`"rejectMessage":{"code":401,"message":"go away"},"requestHeaders":{"X-Org":"[[.Cert.Subject.Organization]]"},"rules":[{"type":"ip"}]}`,
		},
		{
			name:     "revoked serials go to every resource's middleware",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt", RevokedSerials: []string{"7", "123456789"}},
			resource: resourceData{ID: "res-1", MTLSRules: text(`[{"type":"ip"}]`)},
			want:     `{"caFiles":["/certs/ca.crt"],"revokedSerials":["7","123456789"],"rules":[{"type":"ip"}]}`,
		},
		{
			name:     "a resource message alone takes the global code, or 403",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt"},
			resource: resourceData{ID: "res-1", MTLSRejectMsg: text("denied")},
			want:     `{"caFiles":["/certs/ca.crt"],"rejectMessage":{"code":403,"message":"denied"}}`,
		},
		{
			name:     "a resource code of 0 still rejects with 403",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt", RejectCode: 451},
			resource: resourceData{ID: "res-1", MTLSRejectCode: sql.NullInt64{Valid: true}},
			want:     `{"caFiles":["/certs/ca.crt"],"rejectMessage":{"code":403}}`,
		},
		{
			name:   "blank resource settings change nothing",
			global: global,
			resource: resourceData{ID: "res-1", MTLSRules: text("  "), MTLSRequestHdrs: text(`{}`),
				MTLSRejectMsg: text(" "), MTLSRefresh: text(""), MTLSExternal: text(" ")},
			want: `{"caFiles":["/certs/ca.crt"],"refreshInterval":"10m","requestHeaders":{"X-Client":"[[.Cert.Subject.CommonName]]"},` +
				`"rules":[{"type":"header"}]}`,
		},
		{
			name:   "a resource saved with its rules and message left empty keeps the global ones",
			global: &mtlsConfigData{CACertPath: "/certs/ca.crt", Rules: global.Rules, RejectMessage: "Certificate needed", RejectCode: 403},
			resource: resourceData{ID: "res-1", MTLSRules: text(`[]`), MTLSRequestHdrs: text(`{}`),
				MTLSRejectMsg: text(""), MTLSRejectCode: sql.NullInt64{Int64: 403, Valid: true}, MTLSRefresh: text(""), MTLSExternal: text("")},
			want: `{"caFiles":["/certs/ca.crt"],"rejectMessage":{"code":403,"message":"Certificate needed"},"rules":[{"type":"header"}]}`,
		},
		{
			name:     "a resource row never saved keeps the global message",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt", RejectMessage: "Certificate needed", RejectCode: 403},
			resource: resourceData{ID: "res-1", MTLSRules: text(""), MTLSRejectCode: sql.NullInt64{Int64: 403, Valid: true}},
			want:     `{"caFiles":["/certs/ca.crt"],"rejectMessage":{"code":403,"message":"Certificate needed"}}`,
		},
		{
			name:     "external data saved empty, as the screen saves a blank field, is left out",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt"},
			resource: resourceData{ID: "res-1", MTLSExternal: text(`{}`)},
			want:     `{"caFiles":["/certs/ca.crt"]}`,
		},
		{
			name:     "external data saved as null is left out",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt"},
			resource: resourceData{ID: "res-1", MTLSExternal: text(`null`)},
			want:     `{"caFiles":["/certs/ca.crt"]}`,
		},
		{
			name:     "an empty object inside external data is left out and the rest kept",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt"},
			resource: resourceData{ID: "res-1", MTLSExternal: text(`{"url":"https://allow.example.com","headers":{},"skipTlsVerify":false}`)},
			want:     `{"caFiles":["/certs/ca.crt"],"externalData":{"skipTlsVerify":false,"url":"https://allow.example.com"}}`,
		},
		{
			name:     "empty objects and lists inside rules are left out",
			global:   &mtlsConfigData{CACertPath: "/certs/ca.crt"},
			resource: resourceData{ID: "res-1", MTLSRules: text(`[{"type":"header","headers":{}},{"type":"ipRange","ranges":[]},{"type":"anyOf","rules":[{"type":"header","headers":{"X":"1"},"extra":null}]}]`)},
			want:     `{"caFiles":["/certs/ca.crt"],"rules":[{"type":"header"},{"type":"ipRange"},{"rules":[{"headers":{"X":"1"},"type":"header"}],"type":"anyOf"}]}`,
		},
		{
			name: "empty objects inside the global rules and headers are left out",
			global: &mtlsConfigData{CACertPath: "/certs/ca.crt",
				Rules:          []interface{}{map[string]interface{}{"type": "header", "headers": map[string]interface{}{}}},
				RequestHeaders: map[string]string{}},
			resource: resourceData{ID: "res-1"},
			want:     `{"caFiles":["/certs/ca.crt"],"rules":[{"type":"header"}]}`,
		},
		{
			name:   "resource settings that are not JSON are left out with a warning",
			global: global,
			resource: resourceData{ID: "res-1", MTLSRules: text(`[{`), MTLSRequestHdrs: text(`{"X":1}`),
				MTLSExternal: text(`not json`)},
			want: `{"caFiles":["/certs/ca.crt"],"refreshInterval":"10m","requestHeaders":{"X-Client":"[[.Cert.Subject.CommonName]]"},` +
				`"rules":[{"type":"header"}]}`,
			wantWarns: []string{"mTLS rules are not valid JSON", "mTLS request headers are not valid JSON", "mTLS external data is not valid JSON"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLogs(t)
			var notices logging.Notices
			name, entry := resourceMTLSMiddleware(&tt.resource, tt.global, &notices)
			if name != "res-1-mtlsauth" {
				t.Errorf("name = %q, want res-1-mtlsauth", name)
			}
			body, err := json.Marshal(entry["plugin"].(map[string]interface{})["mtlswhitelist"])
			if err != nil {
				t.Fatal(err)
			}
			if string(body) != tt.want {
				t.Errorf("mtlswhitelist =\n%s\nwant\n%s", body, tt.want)
			}
			if path := emptyValuePath(entry, ""); path != "" {
				t.Errorf("the middleware holds an empty value at %s, which Traefik reads as an empty string", path)
			}
			warnings := 0
			for _, line := range logLines(logs) {
				if strings.Contains(line, "level=WARN") {
					warnings++
				}
			}
			if warnings != len(tt.wantWarns) {
				t.Errorf("%d warnings, want %d:\n%s", warnings, len(tt.wantWarns), logs)
			}
			for _, want := range tt.wantWarns {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("no warning saying %q:\n%s", want, logs)
				}
			}
		})
	}
}

func TestSecureHeadersMiddleware(t *testing.T) {
	resource := &resourceData{ID: "res-1"}
	tests := []struct {
		name    string
		headers models.SecureHeadersConfig
		want    string
	}{
		{"nothing configured", models.SecureHeadersConfig{}, ""},
		{"one header", models.SecureHeadersConfig{PermissionsPolicy: "camera=()"}, `{"Permissions-Policy":"camera=()"}`},
		{"every header", models.SecureHeadersConfig{XContentTypeOptions: "nosniff", XFrameOptions: "DENY", XXSSProtection: "0",
			HSTS: "max-age=63072000", ReferrerPolicy: "no-referrer", CSP: "default-src 'self'", PermissionsPolicy: "camera=()"},
			`{"Content-Security-Policy":"default-src 'self'","Permissions-Policy":"camera=()","Referrer-Policy":"no-referrer",` +
				`"Strict-Transport-Security":"max-age=63072000","X-Content-Type-Options":"nosniff","X-Frame-Options":"DENY","X-XSS-Protection":"0"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, entry := secureHeadersMiddleware(resource, &securityConfigData{SecureHeaders: tt.headers})
			if tt.want == "" {
				if name != "" || entry != nil {
					t.Fatalf("secureHeadersMiddleware() = %q, %v; want nothing", name, entry)
				}
				return
			}
			body, _ := json.Marshal(entry["headers"].(map[string]interface{})["customResponseHeaders"])
			if name != "res-1-secureheaders" || string(body) != tt.want {
				t.Fatalf("secureHeadersMiddleware() = %q, %s; want res-1-secureheaders, %s", name, body, tt.want)
			}
		})
	}
}

// emptyValuePath returns where in a configuration there is a nil, an empty
// object or an empty list, or "" when there is none. Traefik's HTTP and file
// providers read an empty object or list as an empty string, so a plugin that
// wants an object there refuses its whole configuration.
func emptyValuePath(value interface{}, at string) string {
	switch v := value.(type) {
	case nil:
		return at + " (null)"
	case map[string]interface{}:
		if len(v) == 0 {
			return at + " (empty object)"
		}
		for key, inner := range v {
			if path := emptyValuePath(inner, at+"."+key); path != "" {
				return path
			}
		}
	case map[string]string:
		if len(v) == 0 {
			return at + " (empty object)"
		}
	case []interface{}:
		if len(v) == 0 {
			return at + " (empty list)"
		}
		for i, inner := range v {
			if path := emptyValuePath(inner, fmt.Sprintf("%s[%d]", at, i)); path != "" {
				return path
			}
		}
	case []string:
		if len(v) == 0 {
			return at + " (empty list)"
		}
	}
	return ""
}
