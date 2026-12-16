package services

import "testing"

// TestConfigProxyTLSOptionKeyExchange covers the key exchange the TLS options
// this service creates allow. With the switch off they set no curve list, so
// Go's defaults apply and a client that offers post-quantum key exchange gets
// it. With post_quantum_only on they accept nothing else. Pangolin's own
// options are covered by the golden test, which the switch must not change.
func TestConfigProxyTLSOptionKeyExchange(t *testing.T) {
	const (
		globalMTLS  = `UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.crt' WHERE id = 1`
		pqOnly      = `UPDATE security_config SET post_quantum_only = 1 WHERE id = 1`
		ciphers     = `"cipherSuites":["TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256","TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256","TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384","TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384","TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256","TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256"]`
		clientAuth  = `"clientAuth":{"caFiles":["/certs/ca.crt"],"clientAuthType":"VerifyClientCertIfGiven"}`
		hardenedRes = `UPDATE resources SET tls_hardening_enabled = 1 WHERE id = 'res-1'`
		mtlsRes     = `UPDATE resources SET mtls_enabled = 1 WHERE id = 'res-1'`
	)
	tests := []struct {
		name       string
		statements []string
		option     string
		want       string
	}{
		{
			name:       "hardened TLS leaves the key exchange to Go's defaults",
			statements: []string{hardenedRes},
			option:     tlsHardenedOption,
			want:       `{` + ciphers + `,"maxVersion":"VersionTLS13","minVersion":"VersionTLS12","sniStrict":true}`,
		},
		{
			name:       "hardened TLS with post-quantum only",
			statements: []string{pqOnly, hardenedRes},
			option:     tlsHardenedOption,
			want:       `{"curvePreferences":["X25519MLKEM768"],"maxVersion":"VersionTLS13","minVersion":"VersionTLS13","sniStrict":true}`,
		},
		{
			name:       "client certificates leave the key exchange to Go's defaults",
			statements: []string{globalMTLS, mtlsRes},
			option:     mtlsVerifyOption,
			want:       `{` + ciphers + `,` + clientAuth + `,"maxVersion":"VersionTLS13","minVersion":"VersionTLS12","sniStrict":true}`,
		},
		{
			name:       "client certificates with post-quantum only",
			statements: []string{globalMTLS, pqOnly, mtlsRes},
			option:     mtlsVerifyOption,
			want:       `{` + clientAuth + `,"curvePreferences":["X25519MLKEM768"],"maxVersion":"VersionTLS13","minVersion":"VersionTLS13","sniStrict":true}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := mergedSecurityConfig(t, tt.statements...)
			if got := jsonOf(t, at(doc, "tls", "options", tt.option)); got != tt.want {
				t.Errorf("%s =\n%s\nwant\n%s", tt.option, got, tt.want)
			}
		})
	}
}
