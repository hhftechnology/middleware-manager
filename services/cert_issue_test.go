package services

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
	"software.sslmate.com/src/go-pkcs12"
)

// pbes2 is the DER encoding of the PBES2 algorithm identifier
// (1.2.840.113549.1.5.13) that the modern PKCS#12 encoder uses and the
// legacy one, for older Apple and Android devices, does not.
var pbes2 = []byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x05, 0x0d}

// TestClientCertificatesCarryTheirCA issues a client certificate from a CA
// with an organisation and a country, in each PKCS#12 form, and reads both
// back the way a device importing the file would.
func TestClientCertificatesCarryTheirCA(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	root := t.TempDir()
	cg.SetCertsRoot(root)
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Home CA", Organization: "Home", Country: "IN", ValidityDays: 30}, root); err != nil {
		t.Fatalf("GenerateCA() error = %v", err)
	}

	for _, tt := range []struct {
		name      string
		legacy    bool
		wantPBES2 bool
	}{
		{"modern", false, true},
		{"legacy", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, err := cg.GenerateClientCert(models.CreateClientRequest{Name: "phone-" + tt.name, ValidityDays: 30, P12Password: "pass-" + tt.name, LegacyP12: tt.legacy})
			if err != nil {
				t.Fatalf("GenerateClientCert() error = %v", err)
			}
			if want := "CN=phone-" + tt.name + ".Home CA, O=Home, C=IN"; client.Subject != want {
				t.Errorf("subject = %q, want %q", client.Subject, want)
			}
			block, _ := pem.Decode([]byte(client.Cert))
			if block == nil {
				t.Fatal("the client certificate is not PEM")
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(cert.Subject.Country, ",") != "IN" || strings.Join(cert.Subject.Organization, ",") != "Home" {
				t.Errorf("certificate subject = %v, want the CA's organisation and country", cert.Subject)
			}

			key, leaf, chain, err := pkcs12.DecodeChain(client.P12, "pass-"+tt.name)
			if err != nil {
				t.Fatalf("the .p12 file does not open with its password: %v", err)
			}
			if key == nil || leaf.Subject.CommonName != "phone-"+tt.name+".Home CA" || len(chain) != 2 ||
				chain[0].Subject.CommonName != "Home CA Intermediate" || chain[1].Subject.CommonName != "Home CA" {
				t.Errorf(".p12 holds %v and chain %v, want the client, its intermediate CA and the root", leaf.Subject, chain)
			}
			if err := leaf.CheckSignatureFrom(chain[0]); err != nil {
				t.Errorf("the client is not signed by the intermediate: %v", err)
			}
			if got := bytes.Contains(client.P12, pbes2); got != tt.wantPBES2 {
				t.Errorf("modern (PBES2) encryption = %v, want %v", got, tt.wantPBES2)
			}
		})
	}
}

// TestCertificatesAreNotReportedWhenTheyCannotBeSaved checks that a CA or a
// client certificate the database refused is reported as an error rather
// than handed back as if it were kept.
func TestCertificatesAreNotReportedWhenTheyCannotBeSaved(t *testing.T) {
	t.Run("CA", func(t *testing.T) {
		db := newTestDB(t)
		cg := NewCertGenerator(db.DB)
		root := t.TempDir()
		cg.SetCertsRoot(root)
		refuseWrites(t, db, "UPDATE", "mtls_config")
		if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Home CA", ValidityDays: 1}, root); err == nil || !strings.Contains(err.Error(), "failed to save CA") {
			t.Fatalf("GenerateCA() error = %v, want the save failure", err)
		}
		if _, err := os.Stat(filepath.Join(root, "ca", "ca.crt")); !os.IsNotExist(err) {
			t.Errorf("a CA the database refused was written for Traefik (stat error %v)", err)
		}
	})
	t.Run("client", func(t *testing.T) {
		db := newTestDB(t)
		cg := NewCertGenerator(db.DB)
		root := t.TempDir()
		cg.SetCertsRoot(root)
		if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Home CA", ValidityDays: 1}, root); err != nil {
			t.Fatal(err)
		}
		refuseWrites(t, db, "INSERT", "mtls_clients")
		if _, err := cg.GenerateClientCert(models.CreateClientRequest{Name: "phone", P12Password: "x"}); err == nil || !strings.Contains(err.Error(), "failed to save client") {
			t.Fatalf("GenerateClientCert() error = %v, want the save failure", err)
		}
		if count, err := cg.GetClientCount(); err != nil || count != 0 {
			t.Errorf("client count = %d, %v; want 0", count, err)
		}
	})
}

// TestCAIsKeptWhenTraefiksCopyCannotBeWritten covers a certificates folder
// that cannot be written: the CA is still saved, with a warning, because the
// file Traefik reads can be written again later from the database.
func TestCAIsKeptWhenTraefiksCopyCannotBeWritten(t *testing.T) {
	logs := captureLogs(t)
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	root := t.TempDir()
	cg.SetCertsRoot(root)
	// A file where the ca folder should be stops the folder being made.
	if err := os.WriteFile(filepath.Join(root, "ca"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	config, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Home CA", ValidityDays: 1}, root)
	if err != nil || !config.HasCA {
		t.Fatalf("GenerateCA() = %+v, %v; want the CA saved", config, err)
	}
	stored, err := cg.GetConfig()
	if err != nil || stored.CACert != config.CACert {
		t.Fatalf("stored CA = %v, %v; want the one just made", stored, err)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "could not be written for Traefik") {
		t.Errorf("no warning that Traefik's copy is missing:\n%s", logs)
	}
}
