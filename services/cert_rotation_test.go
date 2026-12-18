package services

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestANewCAGivesTraefikANewPath covers replacing the CA while Traefik runs.
// Traefik skips a provider configuration equal to the one it has, so the new
// CA has to reach it under a path of its own: the file is named after its
// content, the old name ca.crt is kept up to date beside it, and the TLS
// option this service writes changes with the CA.
func TestANewCAGivesTraefikANewPath(t *testing.T) {
	root := t.TempDir()
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	cg.SetCertsRoot(root)
	base := filepath.Join(root, "certs")

	first, err := cg.GenerateCA(models.CreateCARequest{CommonName: "First CA", ValidityDays: 30}, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := cg.EnableMTLS(); err != nil {
		t.Fatal(err)
	}
	if err := cg.DeleteCA(); err != nil {
		t.Fatal(err)
	}
	second, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Second CA", ValidityDays: 30}, base)
	if err != nil {
		t.Fatal(err)
	}

	if first.CACertPath == second.CACertPath {
		t.Fatalf("both CAs are at %s; a running Traefik would keep the first", first.CACertPath)
	}
	for _, ca := range []*models.MTLSConfig{first, second} {
		if !strings.HasPrefix(filepath.Base(ca.CACertPath), "ca-") {
			t.Errorf("CA path %s is not named after its content", ca.CACertPath)
		}
	}
	got, err := os.ReadFile(second.CACertPath)
	if err != nil || !strings.Contains(string(got), second.CACert) {
		t.Errorf("%s = %q, %v; want its CA", second.CACertPath, got, err)
	}
	// Deleting the first authority removed its file, so nothing reading the
	// folder trusts it any more.
	if _, err := os.Stat(first.CACertPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the deleted CA's file %s is still there: %v", first.CACertPath, err)
	}
	legacy, err := os.ReadFile(filepath.Join(base, "ca", "ca.crt"))
	if err != nil || !strings.Contains(string(legacy), second.CACert) || strings.Contains(string(legacy), first.CACert) {
		t.Errorf("ca/ca.crt = %q, %v; want the current CA", legacy, err)
	}

	stored, err := cg.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if stored.CACertPath != second.CACertPath {
		t.Errorf("stored path = %s, want %s", stored.CACertPath, second.CACertPath)
	}
	option := mtlsVerifyOptions(&mtlsConfigData{CACertPath: stored.CACertPath})
	caFiles := option["clientAuth"].(map[string]interface{})["caFiles"].([]string)
	if len(caFiles) != 1 || caFiles[0] != second.CACertPath {
		t.Errorf("the TLS option names %v, want the new CA's path", caFiles)
	}
}

// TestEnablingMovesAnEarlierCAToItsOwnName covers a CA saved by an earlier
// release, whose path is ca/ca.crt: enabling mTLS writes it under its own
// name and points Traefik there.
func TestEnablingMovesAnEarlierCAToItsOwnName(t *testing.T) {
	root := t.TempDir()
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	cg.SetCertsRoot(root)
	ca, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Old CA", ValidityDays: 30}, filepath.Join(root, "certs"))
	if err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(root, "certs", "ca", "ca.crt")
	if _, err := db.Exec(`UPDATE mtls_config SET ca_cert_path = ? WHERE id = 1`, legacy); err != nil {
		t.Fatal(err)
	}
	if err := cg.EnableMTLS(); err != nil {
		t.Fatal(err)
	}
	stored, err := cg.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if stored.CACertPath != ca.CACertPath {
		t.Errorf("after enabling, path = %s, want %s", stored.CACertPath, ca.CACertPath)
	}

	// A stored path that can't be saved is reported.
	if _, err := db.Exec(`UPDATE mtls_config SET ca_cert_path = ? WHERE id = 1`, legacy); err != nil {
		t.Fatal(err)
	}
	drop := blockWrites(t, db, "UPDATE", "mtls_config")
	defer drop()
	if err := cg.EnableMTLS(); err == nil {
		t.Error("EnableMTLS() with the table blocked = nil, want an error")
	}
}
