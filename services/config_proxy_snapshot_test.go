package services

import (
	"bytes"
	"os"
	"reflect"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

func TestProtectedCADeletionDuringProviderPoll(t *testing.T) {
	db := newTestDB(t)
	cg := NewCertGenerator(db.DB)
	root := t.TempDir()
	cg.SetCertsRoot(root)
	ca, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Home", ValidityDays: 90}, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cg.EnableMTLS(); err != nil {
		t.Fatal(err)
	}
	client := issue(t, cg, "phone")
	if err := cg.RevokeClient(client.ID); err != nil {
		t.Fatal(err)
	}
	before, err := cg.CRL()
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db.DB, `INSERT INTO resources (id,host,service_id,org_id,site_id,mtls_enabled)
		VALUES ('private','private.test','service','org','site',1)`)
	afterMTLSConfigRead = func() {
		if err := cg.DeleteCA(); err == nil {
			t.Error("deleted an authority still needed by a protected resource")
		}
	}
	t.Cleanup(func() { afterMTLSConfigRead = func() {} })
	proxy := NewConfigProxy(db, nil, "")
	for range 2 {
		cfg, err := proxy.loadGlobalMTLSConfig()
		if err != nil || cfg == nil || cfg.CACertPath != ca.CACertPath || !reflect.DeepEqual(cfg.RevokedSerials, []string{client.Serial}) {
			t.Fatalf("poll lost its CA or revoked serial: %+v, %v", cfg, err)
		}
		afterMTLSConfigRead = func() {}
	}
	if _, err := os.Stat(ca.CACertPath); err != nil {
		t.Fatal(err)
	}
	if n, err := cg.GetClientCount(); err != nil || n != 1 {
		t.Errorf("clients after refused delete = %d, %v", n, err)
	}
	if after, err := cg.CRL(); err != nil || !bytes.Equal(before, after) {
		t.Errorf("refused delete changed the signed CRL: %v", err)
	}
}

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
