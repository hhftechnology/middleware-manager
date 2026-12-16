package models

import (
	"encoding/json"
	"testing"
)

func TestDefaultSecureHeaders(t *testing.T) {
	h := DefaultSecureHeaders()

	checks := map[string]string{
		"XContentTypeOptions": h.XContentTypeOptions,
		"XFrameOptions":       h.XFrameOptions,
		"XXSSProtection":      h.XXSSProtection,
		"HSTS":                h.HSTS,
		"ReferrerPolicy":      h.ReferrerPolicy,
	}

	expected := map[string]string{
		"XContentTypeOptions": "nosniff",
		"XFrameOptions":       "SAMEORIGIN",
		"XXSSProtection":      "1; mode=block",
		"HSTS":                "max-age=31536000; includeSubDomains",
		"ReferrerPolicy":      "strict-origin-when-cross-origin",
	}

	for field, got := range checks {
		want := expected[field]
		if got != want {
			t.Errorf("%s = %q, want %q", field, got, want)
		}
	}

	// CSP and PermissionsPolicy default to empty
	if h.CSP != "" {
		t.Errorf("CSP = %q, want empty", h.CSP)
	}
	if h.PermissionsPolicy != "" {
		t.Errorf("PermissionsPolicy = %q, want empty", h.PermissionsPolicy)
	}
}

func TestTLSHardeningOptions(t *testing.T) {
	opts := TLSHardeningOptions()

	if opts["minVersion"] != "VersionTLS12" {
		t.Errorf("minVersion = %v", opts["minVersion"])
	}
	if opts["maxVersion"] != "VersionTLS13" {
		t.Errorf("maxVersion = %v", opts["maxVersion"])
	}
	if opts["sniStrict"] != true {
		t.Errorf("sniStrict = %v", opts["sniStrict"])
	}

	ciphers, ok := opts["cipherSuites"].([]string)
	if !ok {
		t.Fatal("cipherSuites should be []string")
	}
	if len(ciphers) != 6 {
		t.Errorf("len(cipherSuites) = %d, want 6", len(ciphers))
	}

	// A curve list replaces Go's defaults, and a list of classical curves
	// alone turns post-quantum key exchange off.
	if curves, ok := opts["curvePreferences"]; ok {
		t.Errorf("curvePreferences = %v, want none so Go's post-quantum defaults apply", curves)
	}
}

func TestRequirePostQuantum(t *testing.T) {
	tests := []struct {
		name string
		opts map[string]interface{}
		want string
	}{
		{
			name: "hardened options",
			opts: TLSHardeningOptions(),
			want: `{"curvePreferences":["X25519MLKEM768"],"maxVersion":"VersionTLS13","minVersion":"VersionTLS13","sniStrict":true}`,
		},
		{
			name: "client certificate options keep their client authentication",
			opts: map[string]interface{}{
				"clientAuth": map[string]interface{}{"caFiles": []string{"/certs/ca.pem"}, "clientAuthType": "VerifyClientCertIfGiven"},
				"minVersion": "VersionTLS12",
				"sniStrict":  true,
			},
			want: `{"clientAuth":{"caFiles":["/certs/ca.pem"],"clientAuthType":"VerifyClientCertIfGiven"},"curvePreferences":["X25519MLKEM768"],"minVersion":"VersionTLS13","sniStrict":true}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RequirePostQuantum(tt.opts)
			raw, err := json.Marshal(tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != tt.want {
				t.Errorf("options =\n%s\nwant\n%s", raw, tt.want)
			}
		})
	}
}
