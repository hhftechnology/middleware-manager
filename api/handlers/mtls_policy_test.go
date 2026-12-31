package handlers

import (
	"net/http"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

func TestMTLSSharedPolicyValidation(t *testing.T) {
	db := testutil.NewTempDB(t)
	h := NewMTLSHandler(db.DB)
	const path = "/api/mtls/middleware/config"
	const good = `{"rules":"[{\"type\":\"ipRange\",\"ranges\":[\"192.0.2.0/24\"]}]","reject_message":"Denied","refresh_interval":60}`
	wantStatus(t, call(t, h.UpdateMiddlewareConfig, http.MethodPut, path, good, nil), http.StatusOK)
	before, err := h.CertGenerator.GetMiddlewareConfig()
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"negative seconds":    `{"refresh_interval":-1}`,
		"overflow in seconds": `{"refresh_interval":9223372037}`,
		"invalid rules json":  `{"rules":"["}`,
		"rules object":        `{"rules":"{}"}`,
		"empty group":         `{"rules":"[{\"type\":\"allOf\",\"rules\":[]}]"}`,
		"bad header map":      `{"request_headers":"X-Cert"}`,
		"bad header template": `{"request_headers":"{\"X-Cert\":\"[[.Cert\"}"}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := call(t, h.UpdateMiddlewareConfig, http.MethodPut, path, body, nil)
			wantError(t, rec, http.StatusBadRequest, "invalid_request")
			after, err := h.CertGenerator.GetMiddlewareConfig()
			if err != nil || *after != *before {
				t.Fatalf("invalid update changed defaults to %+v, err %v", after, err)
			}
		})
	}
	wantStatus(t, call(t, h.UpdateMiddlewareConfig, http.MethodPut, path, `{"refresh_interval":0}`, nil), http.StatusOK)
}

func TestMTLSResourcePolicyValidation(t *testing.T) {
	db := testutil.NewTempDB(t)
	h := NewConfigHandler(db.DB)
	seedResource(t, db, "res-1", "active")
	const path = "/api/resources/res-1/config/mtlswhitelist"
	const good = `{"rules":[{"type":"anyOf","rules":[
		{"type":"header","headers":{"X-Tenant":"^staff$"}},
		{"type":"ipRange","ranges":["192.0.2.0/24, 2001:db8::/32","[[ index .data \"allowed\" ]]"],"trustedProxies":["10.0.0.0/8"]},
		{"type":"ipRange","addInterface":true}]}],
		"refresh_interval":"1m30.5s","reject_code":0,
		"external_data":{"url":"https://policy.example.org/list","headers":{"Authorization":"Bearer [[ file \"/token\" ]]"},"dataKey":"data","caFile":"/ca.pem","skipTlsVerify":false}}`
	wantStatus(t, call(t, h.UpdateMTLSWhitelistConfig, http.MethodPut, path, good, params("id", "res-1")), http.StatusOK)
	before := map[string]string{}
	for _, column := range []string{"mtls_rules", "mtls_external_data", "mtls_refresh_interval", "mtls_reject_code", "updated_at"} {
		before[column] = resourceColumn(t, db, "res-1", column)
	}
	for name, body := range map[string]string{
		"malformed duration":     `{"refresh_interval":"abc"}`,
		"zero duration":          `{"refresh_interval":"0s"}`,
		"negative duration":      `{"refresh_interval":"-1m"}`,
		"overflow duration":      `{"refresh_interval":"9223372037s"}`,
		"null rule":              `{"rules":[null]}`,
		"unknown rule":           `{"rules":[{"type":"allowAll"}]}`,
		"empty header":           `{"rules":[{"type":"header","headers":{}}]}`,
		"blank pattern":          `{"rules":[{"type":"header","headers":{"X-A":""}}]}`,
		"bad pattern":            `{"rules":[{"type":"header","headers":{"X-A":"("}}]}`,
		"nested empty group":     `{"rules":[{"type":"allOf","rules":[{"type":"noneOf","rules":[]}]}]}`,
		"no ranges":              `{"rules":[{"type":"ipRange","ranges":[]}]}`,
		"invalid cidr":           `{"rules":[{"type":"ipRange","ranges":["bad"]}]}`,
		"invalid range template": `{"rules":[{"type":"ipRange","ranges":["[[.data"]}]}`,
		"trust all":              `{"rules":[{"type":"ipRange","addInterface":true,"trustedProxies":["::/0"]}]}`,
		"unknown rule field":     `{"rules":[{"type":"ipRange","ranges":["192.0.2.0/24"],"rnages":[]}]}`,
		"interface not a bool":   `{"rules":[{"type":"ipRange","addInterface":"yes"}]}`,
		"proxies not a list":     `{"rules":[{"type":"ipRange","addInterface":true,"trustedProxies":"10.0.0.0/8"}]}`,
		"bad proxy":              `{"rules":[{"type":"ipRange","addInterface":true,"trustedProxies":["10.0.0.1"]}]}`,
		"external header list":   `{"external_data":{"url":"https://policy.example.org","headers":["X-A"]}}`,
		"bad port":               `{"external_data":{"url":"https://policy.example.org:0"}}`,
		"bad header":             `{"request_headers":{"Bad Name":"x"}}`,
		"bad status":             `{"reject_code":200}`,
		"bad URL":                `{"external_data":{"url":"https://"}}`,
		"missing URL":            `{"external_data":{"dataKey":"x"}}`,
		"plain HTTP":             `{"external_data":{"url":"http://policy.example.org"}}`,
		"credentials":            `{"external_data":{"url":"https://user:pass@policy.example.org"}}`,
		"skip verification":      `{"external_data":{"url":"https://policy.example.org","skipTlsVerify":true}}`,
		"bad external header":    `{"external_data":{"url":"https://policy.example.org","headers":{"X-A":3}}}`,
		"bad external template":  `{"external_data":{"url":"https://policy.example.org","headers":{"X-A":"[[invalid]]"}}}`,
		"bad ca file type":       `{"external_data":{"url":"https://policy.example.org","caFile":1}}`,
		"unknown setting":        `{"external_data":{"url":"https://policy.example.org","insecure":true}}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := call(t, h.UpdateMTLSWhitelistConfig, http.MethodPut, path, body, params("id", "res-1"))
			wantError(t, rec, http.StatusBadRequest, "invalid_request")
			for column, old := range before {
				if got := resourceColumn(t, db, "res-1", column); got != old {
					t.Errorf("invalid update changed %s to %q", column, got)
				}
			}
		})
	}
}
