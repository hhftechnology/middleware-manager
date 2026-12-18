package services

import (
	"reflect"
	"testing"
)

// A CA deleted while the configuration is being built must not leave the old
// trust bundle in place with its revocations gone: both come from one read.
func TestMTLSConfigReadsTheBundleAndRevocationsTogether(t *testing.T) {
	db := newTestDB(t)
	mustExec(t, db.DB, `UPDATE mtls_config SET enabled = 1, ca_cert_path = '/certs/ca.crt' WHERE id = 1`)
	mustExec(t, db.DB, `INSERT INTO mtls_revoked (serial, name, expiry) VALUES ('12345', 'phone', '2999-01-01 00:00:00')`)

	afterMTLSConfigRead = func() {
		// Another connection deletes the authority and its revocations.
		mustExec(t, db.DB, `DELETE FROM mtls_revoked`)
		mustExec(t, db.DB, `UPDATE mtls_config SET enabled = 0, ca_cert_path = '' WHERE id = 1`)
	}
	t.Cleanup(func() { afterMTLSConfigRead = func() {} })

	cfg, err := NewConfigProxy(db, nil, "").loadGlobalMTLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil || cfg.CACertPath != "/certs/ca.crt" {
		t.Fatalf("config = %+v, want the bundle read before the deletion", cfg)
	}
	if !reflect.DeepEqual(cfg.RevokedSerials, []string{"12345"}) {
		t.Errorf("revoked serials = %v, want those of the same read", cfg.RevokedSerials)
	}

	// The next build sees the deletion whole.
	afterMTLSConfigRead = func() {}
	if cfg, err := NewConfigProxy(db, nil, "").loadGlobalMTLSConfig(); err != nil || cfg != nil {
		t.Errorf("after the deletion = %+v, %v; want no mTLS", cfg, err)
	}
}
