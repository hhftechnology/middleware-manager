package services

import (
	"crypto/x509"
	"database/sql"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// newCA makes a generator with a CA under a temporary certificates root.
func newCA(t *testing.T, passphrase string) (*CertGenerator, *sql.DB, string) {
	t.Helper()
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	root := t.TempDir()
	cg.SetCertsRoot(root)
	if passphrase != "" {
		cg.SetKeyPassphrase([]byte(passphrase))
	}
	base := filepath.Join(root, "certs")
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Home CA", ValidityDays: 90}, base); err != nil {
		t.Fatalf("GenerateCA() error = %v", err)
	}
	return cg, db, base
}

func issue(t *testing.T, cg *CertGenerator, name string) *models.MTLSClient {
	t.Helper()
	client, err := cg.GenerateClientCert(models.CreateClientRequest{Name: name, ValidityDays: 30, P12Password: "secret-" + name})
	if err != nil {
		t.Fatalf("GenerateClientCert(%s) error = %v", name, err)
	}
	return client
}

// readCRLs parses every CRL in a PEM file.
func readCRLs(t *testing.T, data []byte) []*x509.RevocationList {
	t.Helper()
	var out []*x509.RevocationList
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}
		crl, err := x509.ParseRevocationList(block.Bytes)
		if err != nil {
			t.Fatalf("parsing a CRL: %v", err)
		}
		out = append(out, crl)
	}
	return out
}

func crlSerials(crl *x509.RevocationList) []string {
	var out []string
	for _, entry := range crl.RevokedCertificateEntries {
		out = append(out, entry.SerialNumber.String())
	}
	return out
}

// TestRevokingAClientListsItForTraefikAndInTheCRL covers the whole of a
// revocation: the serial is stored when the certificate is issued, the
// revoked list Traefik's middleware is given names it, and the CRL written
// beside the CA, signed by the CA that issued it, lists it.
func TestRevokingAClientListsItForTraefikAndInTheCRL(t *testing.T) {
	cg, db, base := newCA(t, "")
	kept := issue(t, cg, "laptop")
	gone := issue(t, cg, "phone")
	if gone.Serial == "" {
		t.Fatal("the issued certificate has no serial recorded")
	}

	if err := cg.RevokeClient(gone.ID); err != nil {
		t.Fatalf("RevokeClient() error = %v", err)
	}
	serials, err := ActiveRevokedSerials(db)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(serials, []string{gone.Serial}) {
		t.Errorf("revoked serials = %v, want only %s", serials, gone.Serial)
	}

	data, err := os.ReadFile(filepath.Join(base, "ca", crlFileName))
	if err != nil {
		t.Fatalf("the CRL was not written: %v", err)
	}
	crls := readCRLs(t, data)
	if len(crls) != 1 {
		t.Fatalf("%d CRLs, want 1", len(crls))
	}
	issuer, err := parseCertPEM(mustQuery(t, db, `SELECT ca_cert FROM mtls_config WHERE id = 1`))
	if err != nil {
		t.Fatal(err)
	}
	if err := crls[0].CheckSignatureFrom(issuer); err != nil {
		t.Errorf("the CRL is not signed by the issuing CA: %v", err)
	}
	if got := crlSerials(crls[0]); !slices.Equal(got, []string{gone.Serial}) {
		t.Errorf("CRL lists %v, want %s", got, gone.Serial)
	}
	if crls[0].NextUpdate.Before(time.Now().Add(6 * 24 * time.Hour)) {
		t.Errorf("the CRL expires at %v, want about a week ahead", crls[0].NextUpdate)
	}
	before := crls[0].Number

	// Served by the API too, with a newer number after the next signing.
	if err := refreshCRL(cg); err != nil {
		t.Fatal(err)
	}
	served, err := cg.CRL()
	if err != nil {
		t.Fatal(err)
	}
	if after := readCRLs(t, served)[0].Number; after.Cmp(before) <= 0 {
		t.Errorf("CRL number went from %v to %v, want it to grow", before, after)
	}

	// Revoking twice changes nothing.
	if err := cg.RevokeClient(gone.ID); err != nil {
		t.Fatalf("second RevokeClient() error = %v", err)
	}
	if serials, _ := ActiveRevokedSerials(db); len(serials) != 1 {
		t.Errorf("revoked serials after a second revoke = %v", serials)
	}
	client, err := cg.GetClient(kept.ID)
	if err != nil || client.Revoked || client.Serial != kept.Serial {
		t.Errorf("the other client = %+v, %v; want it untouched", client, err)
	}

	if err := cg.RevokeClient("no-such-client"); !errors.Is(err, ErrClientNotFound) {
		t.Errorf("RevokeClient(unknown) error = %v, want ErrClientNotFound", err)
	}
}

// TestDeletingAClientRevokesIt checks that deleting a certificate that still
// works revokes it, so it does not stay valid with nothing left to show it.
func TestDeletingAClientRevokesIt(t *testing.T) {
	cg, db, _ := newCA(t, "")
	client := issue(t, cg, "tablet")
	if err := cg.DeleteClient(client.ID); err != nil {
		t.Fatalf("DeleteClient() error = %v", err)
	}
	serials, err := ActiveRevokedSerials(db)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(serials, []string{client.Serial}) {
		t.Errorf("revoked serials = %v, want the deleted certificate's %s", serials, client.Serial)
	}
	if err := cg.DeleteClient(client.ID); !errors.Is(err, ErrClientNotFound) {
		t.Errorf("second DeleteClient() error = %v, want ErrClientNotFound", err)
	}

	// A record with no readable certificate can still be deleted.
	if _, err := db.Exec(`INSERT INTO mtls_clients (id, name, cert, key) VALUES ('junk', 'junk', 'not pem', '')`); err != nil {
		t.Fatal(err)
	}
	if err := cg.DeleteClient("junk"); err != nil {
		t.Errorf("DeleteClient(unreadable) error = %v", err)
	}

	// A new CA starts with nothing revoked.
	if err := cg.DeleteCA(); err != nil {
		t.Fatal(err)
	}
	if serials, _ := ActiveRevokedSerials(db); len(serials) != 0 {
		t.Errorf("revoked serials after the CA was deleted = %v", serials)
	}
}

// TestCAKeysAreEncryptedWithThePassphrase covers the keys at rest: sealed
// when a passphrase is set, refused for issuing when it is missing or wrong,
// and sealed at start for a CA made before the passphrase.
func TestCAKeysAreEncryptedWithThePassphrase(t *testing.T) {
	cg, db, _ := newCA(t, "correct horse")
	for _, column := range []string{"ca_key", "ca_root_key"} {
		stored := mustQuery(t, db, `SELECT `+column+` FROM mtls_config WHERE id = 1`)
		if !isSealedKey(stored) || strings.Contains(stored, "PRIVATE KEY-----") {
			t.Errorf("%s is not encrypted: %.60q", column, stored)
		}
	}
	config, err := cg.GetConfig()
	if err != nil || config.KeyProtection != KeyProtectionEncrypted || config.Layout != "intermediate" {
		t.Fatalf("config = %+v, %v; want encrypted keys and an intermediate", config, err)
	}
	issue(t, cg, "with-passphrase")

	locked := NewCertGenerator(db)
	locked.SetCertsRoot(cg.certsRoot)
	if _, err := locked.GenerateClientCert(models.CreateClientRequest{Name: "x", P12Password: "password123"}); !errors.Is(err, ErrCAKeyLocked) {
		t.Errorf("issuing with no passphrase: error = %v, want ErrCAKeyLocked", err)
	}
	if c, _ := locked.GetConfig(); c.KeyProtection != KeyProtectionLocked {
		t.Errorf("key protection with no passphrase = %q", c.KeyProtection)
	}
	wrong := NewCertGenerator(db)
	wrong.SetKeyPassphrase([]byte("wrong"))
	if _, err := wrong.GenerateClientCert(models.CreateClientRequest{Name: "x", P12Password: "password123"}); !errors.Is(err, ErrCAKeyPassphrase) {
		t.Errorf("issuing with the wrong passphrase: error = %v, want ErrCAKeyPassphrase", err)
	}

	// A CA made without a passphrase is sealed once one is set.
	plain, plainDB, _ := newCA(t, "")
	if c, _ := plain.GetConfig(); c.KeyProtection != KeyProtectionUnencrypted {
		t.Errorf("key protection without a passphrase = %q", c.KeyProtection)
	}
	later := NewCertGenerator(plainDB)
	later.SetCertsRoot(plain.certsRoot)
	later.SetKeyPassphrase([]byte("set later"))
	sealed, err := later.SealStoredKeys()
	if err != nil || sealed != 2 {
		t.Fatalf("SealStoredKeys() = %d, %v; want both keys sealed", sealed, err)
	}
	if again, _ := later.SealStoredKeys(); again != 0 {
		t.Errorf("a second SealStoredKeys() sealed %d", again)
	}
	issue(t, later, "after-sealing")
}

// TestRolloverKeepsTheOldCATrustedForTheOverlap covers a CA rollover: during
// the overlap Traefik trusts both CAs and the clients show which signed
// them; a second rollover is refused; once the overlap ends the old CA leaves
// the trust bundle.
func TestRolloverKeepsTheOldCATrustedForTheOverlap(t *testing.T) {
	cg, db, _ := newCA(t, "")
	old := issue(t, cg, "old-phone")
	oldIssuer := mustQuery(t, db, `SELECT ca_cert FROM mtls_config WHERE id = 1`)

	config, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Home CA 2027", ValidityDays: 90}, OverlapDays: 10})
	if err != nil {
		t.Fatalf("RolloverCA() error = %v", err)
	}
	if config.PreviousCAUntil == nil || config.PreviousCASubject == "" {
		t.Errorf("config after the rollover = %+v, want the previous CA described", config)
	}
	bundle, err := os.ReadFile(config.CACertPath)
	if err != nil {
		t.Fatal(err)
	}
	certs, err := parseCertsPEM(string(bundle))
	if err != nil || len(certs) != 4 {
		t.Fatalf("trust bundle holds %d certificates (%v), want the new root and intermediate and the old ones", len(certs), err)
	}
	if !strings.Contains(string(bundle), oldIssuer) {
		t.Error("the trust bundle does not hold the old issuing CA")
	}
	fresh := issue(t, cg, "new-phone")

	clients, err := cg.GetClients()
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	for _, c := range clients {
		status[c.ID] = c.CAStatus
	}
	if status[old.ID] != CAStatusPrevious || status[fresh.ID] != CAStatusCurrent {
		t.Errorf("CA status = %v, want old previous and new current", status)
	}

	// A revocation of a client of the old CA reaches the old CA's CRL.
	if err := cg.RevokeClient(old.ID); err != nil {
		t.Fatal(err)
	}
	crl, err := cg.CRL()
	if err != nil {
		t.Fatal(err)
	}
	if lists := readCRLs(t, crl); len(lists) != 2 || !slices.Contains(crlSerials(lists[1]), old.Serial) {
		t.Errorf("CRLs = %d, want the old CA's to list %s", len(lists), old.Serial)
	}

	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Again"}}); !errors.Is(err, ErrRolloverInProgress) {
		t.Errorf("second RolloverCA() error = %v, want ErrRolloverInProgress", err)
	}

	// The overlap runs out: maintenance takes the old CA out.
	if _, err := db.Exec(`UPDATE mtls_config SET previous_ca_until = ? WHERE id = 1`, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	cg.maintain()
	after, err := cg.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if after.PreviousCAUntil != nil {
		t.Errorf("previous CA still described after the overlap: %+v", after)
	}
	bundle, err = os.ReadFile(after.CACertPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bundle), oldIssuer) {
		t.Error("the old issuing CA is still trusted after the overlap")
	}
	if got, _ := cg.GetClient(fresh.ID); got.CAStatus != CAStatusCurrent {
		t.Errorf("new client status = %q", got.CAStatus)
	}
	if got, _ := cg.GetClient(old.ID); got.CAStatus != CAStatusRetired {
		t.Errorf("old client status = %q, want retired", got.CAStatus)
	}
}

// TestMaintenanceStartsAndStops checks the maintenance loop signs a CRL and
// stops when asked.
func TestMaintenanceStartsAndStops(t *testing.T) {
	cg, _, base := newCA(t, "")
	if err := os.Remove(filepath.Join(base, "ca", crlFileName)); err != nil {
		t.Fatal(err)
	}
	cg.StartMaintenance()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(base, "ca", crlFileName)); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the maintenance loop did not sign a CRL")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cg.StopMaintenance()
	cg.StopMaintenance()
}

func mustQuery(t *testing.T, db *sql.DB, query string) string {
	t.Helper()
	var out string
	if err := db.QueryRow(query).Scan(&out); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return out
}
