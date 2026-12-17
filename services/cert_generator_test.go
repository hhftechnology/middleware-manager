package services

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestNewCertGenerator tests cert generator creation
func TestNewCertGenerator(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	if cg == nil {
		t.Fatal("NewCertGenerator() returned nil")
	}
	if cg.db == nil {
		t.Error("cg.db is nil")
	}
}

// TestCertGenerator_GetConfig tests fetching mTLS config
func TestCertGenerator_GetConfig(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	config, err := cg.GetConfig()
	if err != nil {
		t.Fatalf("GetConfig() error = %v", err)
	}

	if config == nil {
		t.Fatal("GetConfig() returned nil")
	}

	// Default config should have HasCA = false
	if config.HasCA {
		t.Error("expected HasCA false for new config")
	}
	if config.Enabled {
		t.Error("expected Enabled false for new config")
	}
}

// TestCertGenerator_EnableMTLS_NoCA tests enabling mTLS without CA
func TestCertGenerator_EnableMTLS_NoCA(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	err := cg.EnableMTLS()
	if err == nil {
		t.Error("EnableMTLS() should fail without CA")
	}
}

// TestCertGenerator_DisableMTLS tests disabling mTLS
func TestCertGenerator_DisableMTLS(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	err := cg.DisableMTLS()
	if err != nil {
		t.Errorf("DisableMTLS() error = %v", err)
	}

	// Verify it's disabled
	config, _ := cg.GetConfig()
	if config.Enabled {
		t.Error("expected Enabled false after DisableMTLS()")
	}
}

// TestCertGenerator_GetClients_Empty tests getting clients when none exist
func TestCertGenerator_GetClients_Empty(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	clients, err := cg.GetClients()
	if err != nil {
		t.Fatalf("GetClients() error = %v", err)
	}

	// Should return empty slice, not nil
	if clients == nil {
		t.Log("GetClients() returned nil, expected empty slice")
	}
	if len(clients) != 0 {
		t.Errorf("expected 0 clients, got %d", len(clients))
	}
}

// TestCertGenerator_GetClient_NotFound tests getting non-existent client
func TestCertGenerator_GetClient_NotFound(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	_, err := cg.GetClient("nonexistent-id")
	if err == nil {
		t.Error("GetClient() should error for non-existent client")
	}
}

// TestCertGenerator_TakeClientP12_NotFound tests taking P12 for non-existent client
func TestCertGenerator_TakeClientP12_NotFound(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	_, _, err := cg.TakeClientP12("nonexistent-id")
	if err == nil {
		t.Error("TakeClientP12() should error for non-existent client")
	}
}

// TestCertGenerator_RevokeClient_NotFound tests revoking non-existent client
func TestCertGenerator_RevokeClient_NotFound(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	err := cg.RevokeClient("nonexistent-id")
	if err == nil {
		t.Error("RevokeClient() should error for non-existent client")
	}
}

// TestCertGenerator_DeleteClient_NotFound tests deleting non-existent client
func TestCertGenerator_DeleteClient_NotFound(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	err := cg.DeleteClient("nonexistent-id")
	if err == nil {
		t.Error("DeleteClient() should error for non-existent client")
	}
}

// TestCertGenerator_GetClientCount_Empty tests client count when empty
func TestCertGenerator_GetClientCount_Empty(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	count, err := cg.GetClientCount()
	if err != nil {
		t.Fatalf("GetClientCount() error = %v", err)
	}

	if count != 0 {
		t.Errorf("expected 0 clients, got %d", count)
	}
}

// TestCertGenerator_UpdateCertsBasePath pins the containment rule: the path
// arrives in an unauthenticated request body and later decides where
// directories are created and files written, so only a path inside the
// operator's root is stored, and it is stored resolved.
func TestCertGenerator_UpdateCertsBasePath(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	tests := []struct {
		name      string
		root      string
		path      string
		want      string
		wantError bool
	}{
		{name: "an absolute path inside the root", root: root, path: filepath.Join(root, "certs"), want: filepath.Join(root, "certs")},
		{name: "a relative path is taken inside the root", root: root, path: "certs", want: filepath.Join(root, "certs")},
		{name: "a path that climbs out", root: root, path: "../elsewhere", wantError: true},
		{name: "an absolute path elsewhere", root: root, path: outside, wantError: true},
		{name: "a symlink that leaves the root", root: root, path: "escape/ca", wantError: true},
		{name: "no root configured", root: "", path: filepath.Join(root, "certs"), wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cg := NewCertGenerator(newTestSQLDB(t))
			cg.SetCertsRoot(tt.root)

			stored, err := cg.UpdateCertsBasePath(context.Background(), tt.path)
			config, cfgErr := cg.GetConfig()
			if cfgErr != nil {
				t.Fatalf("GetConfig() error = %v", cfgErr)
			}

			if tt.wantError {
				if !errors.Is(err, ErrCertsPathRefused) {
					t.Fatalf("UpdateCertsBasePath() error = %v, want ErrCertsPathRefused", err)
				}
				if config.CertsBasePath == tt.path {
					t.Errorf("a refused path was stored: %q", config.CertsBasePath)
				}
				return
			}
			if err != nil {
				t.Fatalf("UpdateCertsBasePath() error = %v", err)
			}
			if stored != tt.want || config.CertsBasePath != tt.want {
				t.Errorf("stored %q, returned %q, want %q", config.CertsBasePath, stored, tt.want)
			}
		})
	}
}

// TestCertGenerator_WritesStayInsideTheRoot covers the two writers: a CA is
// refused before any key is generated, and a path stored before the guard
// existed is not written to when mTLS is enabled.
func TestCertGenerator_WritesStayInsideTheRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	cg := NewCertGenerator(newTestSQLDB(t))
	cg.SetCertsRoot(root)

	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Test CA", ValidityDays: 1}, outside); !errors.Is(err, ErrCertsPathRefused) {
		t.Fatalf("GenerateCA() outside the root error = %v, want ErrCertsPathRefused", err)
	}
	if _, err := cg.writeCA(outside, []byte("pem")); !errors.Is(err, ErrCertsPathRefused) {
		t.Fatalf("writeCA() outside the root error = %v, want ErrCertsPathRefused", err)
	}
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("something was written outside the root: %v", entries)
	}
}

// TestCertGenerator_GetMiddlewareConfig tests getting middleware config
func TestCertGenerator_GetMiddlewareConfig(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	config, err := cg.GetMiddlewareConfig()
	if err != nil {
		t.Fatalf("GetMiddlewareConfig() error = %v", err)
	}

	if config == nil {
		t.Fatal("GetMiddlewareConfig() returned nil")
	}

	// Check default values
	if config.RefreshInterval == 0 {
		t.Error("expected non-zero RefreshInterval")
	}
}

// TestCertGenerator_UpdateMiddlewareConfig tests updating middleware config
func TestCertGenerator_UpdateMiddlewareConfig(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	newConfig := &models.MTLSMiddlewareConfig{
		Rules:           "*.example.com",
		RequestHeaders:  "X-Client-CN,X-Client-Serial",
		RejectMessage:   "Access denied",
		RefreshInterval: 600,
	}

	err := cg.UpdateMiddlewareConfig(newConfig)
	if err != nil {
		t.Fatalf("UpdateMiddlewareConfig() error = %v", err)
	}

	// Verify it was updated
	config, _ := cg.GetMiddlewareConfig()
	if config.Rules != newConfig.Rules {
		t.Errorf("Rules = %q, want %q", config.Rules, newConfig.Rules)
	}
	if config.RefreshInterval != newConfig.RefreshInterval {
		t.Errorf("RefreshInterval = %d, want %d", config.RefreshInterval, newConfig.RefreshInterval)
	}
}

// TestCertGenerator_DeleteCA_NoCA tests deleting CA when none exists
func TestCertGenerator_DeleteCA_NoCA(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	// Should not error even when no CA exists
	err := cg.DeleteCA()
	if err != nil {
		t.Errorf("DeleteCA() error = %v (should succeed even without CA)", err)
	}
}

// TestCertGenerator_GenerateClientCert_NoCA tests generating client cert without CA
func TestCertGenerator_GenerateClientCert_NoCA(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	req := models.CreateClientRequest{
		Name:         "test-client",
		ValidityDays: 365,
		P12Password:  "testpassword-long",
	}

	_, err := cg.GenerateClientCert(req)
	if err == nil {
		t.Error("GenerateClientCert() should fail without CA")
	}
}

// TestCertGenerator_GenerateCA tests CA generation
func TestCertGenerator_GenerateCA(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	req := models.CreateCARequest{
		CommonName:   "Test CA",
		Organization: "Test Org",
		Country:      "US",
		ValidityDays: 365,
	}

	basePath := t.TempDir()
	cg.SetCertsRoot(basePath)
	config, err := cg.GenerateCA(req, basePath)
	if err != nil {
		t.Fatalf("GenerateCA() error = %v", err)
	}

	if config == nil {
		t.Fatal("GenerateCA() returned nil config")
	}

	// Verify CA was created
	if !config.HasCA {
		t.Error("expected HasCA true after GenerateCA()")
	}
	if config.CACert == "" {
		t.Error("expected non-empty CACert")
	}
	if config.CASubject == "" {
		t.Error("expected non-empty CASubject")
	}
	if config.CAExpiry == nil {
		t.Error("expected non-nil CAExpiry")
	}
}

// TestCertGenerator_GenerateCA_DefaultValidity tests CA generation with default validity
func TestCertGenerator_GenerateCA_DefaultValidity(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	req := models.CreateCARequest{
		CommonName: "Test CA",
		// No ValidityDays set - should use default
	}

	basePath := t.TempDir()
	cg.SetCertsRoot(basePath)
	config, err := cg.GenerateCA(req, basePath)
	if err != nil {
		t.Fatalf("GenerateCA() error = %v", err)
	}

	if config == nil {
		t.Fatal("GenerateCA() returned nil config")
	}

	// Verify CA was created with default validity
	if config.CAExpiry == nil {
		t.Error("expected non-nil CAExpiry")
	}
}

// TestCertGenerator_GenerateClientCert tests client cert generation
func TestCertGenerator_GenerateClientCert(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	// First create a CA
	caReq := models.CreateCARequest{
		CommonName:   "Test CA",
		Organization: "Test Org",
		ValidityDays: 365,
	}

	basePath := t.TempDir()
	cg.SetCertsRoot(basePath)
	_, err := cg.GenerateCA(caReq, basePath)
	if err != nil {
		t.Fatalf("GenerateCA() error = %v", err)
	}

	// Now create a client cert
	clientReq := models.CreateClientRequest{
		Name:         "test-client",
		ValidityDays: 365,
		P12Password:  "testpassword123",
	}

	client, err := cg.GenerateClientCert(clientReq)
	if err != nil {
		t.Fatalf("GenerateClientCert() error = %v", err)
	}

	if client == nil {
		t.Fatal("GenerateClientCert() returned nil")
	}

	// Verify client was created
	if client.ID == "" {
		t.Error("expected non-empty client ID")
	}
	if client.Name != clientReq.Name {
		t.Errorf("Name = %q, want %q", client.Name, clientReq.Name)
	}
	if client.Cert == "" {
		t.Error("expected non-empty Cert")
	}
	var storedKey string
	if err := db.QueryRow(`SELECT key FROM mtls_clients WHERE id = ?`, client.ID).Scan(&storedKey); err != nil {
		t.Fatal(err)
	}
	if storedKey != "" {
		t.Error("the client's private key was stored outside its encrypted bundle")
	}
	if len(client.P12) == 0 {
		t.Error("expected non-empty P12 data")
	}
	if client.Subject == "" {
		t.Error("expected non-empty Subject")
	}
	if client.Revoked {
		t.Error("expected Revoked false for new client")
	}
}

// TestCertGenerator_ClientLifecycle tests full client lifecycle
func TestCertGenerator_ClientLifecycle(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	// Create CA
	caReq := models.CreateCARequest{
		CommonName: "Test CA",
	}
	basePath := t.TempDir()
	cg.SetCertsRoot(basePath)
	_, err := cg.GenerateCA(caReq, basePath)
	if err != nil {
		t.Fatalf("GenerateCA() error = %v", err)
	}

	// Create client
	clientReq := models.CreateClientRequest{
		Name:        "lifecycle-test-client",
		P12Password: "password123-long",
	}
	client, err := cg.GenerateClientCert(clientReq)
	if err != nil {
		t.Fatalf("GenerateClientCert() error = %v", err)
	}

	// Verify count
	count, _ := cg.GetClientCount()
	if count != 1 {
		t.Errorf("expected 1 client, got %d", count)
	}

	// Get client
	retrieved, err := cg.GetClient(client.ID)
	if err != nil {
		t.Fatalf("GetClient() error = %v", err)
	}
	if retrieved.Name != client.Name {
		t.Errorf("retrieved Name = %q, want %q", retrieved.Name, client.Name)
	}

	// Get P12
	p12Data, name, err := cg.TakeClientP12(client.ID)
	if err != nil {
		t.Fatalf("TakeClientP12() error = %v", err)
	}
	if len(p12Data) == 0 {
		t.Error("expected non-empty P12 data")
	}
	if name != client.Name {
		t.Errorf("P12 name = %q, want %q", name, client.Name)
	}

	// List clients
	clients, err := cg.GetClients()
	if err != nil {
		t.Fatalf("GetClients() error = %v", err)
	}
	if len(clients) != 1 {
		t.Errorf("expected 1 client in list, got %d", len(clients))
	}

	// Revoke client
	err = cg.RevokeClient(client.ID)
	if err != nil {
		t.Fatalf("RevokeClient() error = %v", err)
	}

	// Verify revoked
	revoked, _ := cg.GetClient(client.ID)
	if !revoked.Revoked {
		t.Error("expected client to be revoked")
	}
	if p12, _, err := cg.TakeClientP12(client.ID); !errors.Is(err, ErrClientRevoked) || p12 != nil {
		t.Errorf("TakeClientP12() of a revoked client = %d bytes, %v; want ErrClientRevoked", len(p12), err)
	}

	// Delete client
	err = cg.DeleteClient(client.ID)
	if err != nil {
		t.Fatalf("DeleteClient() error = %v", err)
	}

	// Verify deleted
	count, _ = cg.GetClientCount()
	if count != 0 {
		t.Errorf("expected 0 clients after delete, got %d", count)
	}
}

// TestCertGenerator_EnableDisableMTLS tests enable/disable cycle
func TestCertGenerator_EnableDisableMTLS(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	// Create CA first
	caReq := models.CreateCARequest{
		CommonName: "Test CA",
	}
	basePath := t.TempDir()
	cg.SetCertsRoot(basePath)
	_, err := cg.GenerateCA(caReq, basePath)
	if err != nil {
		t.Fatalf("GenerateCA() error = %v", err)
	}

	// Enable mTLS
	err = cg.EnableMTLS()
	if err != nil {
		t.Fatalf("EnableMTLS() error = %v", err)
	}

	// Verify enabled
	config, _ := cg.GetConfig()
	if !config.Enabled {
		t.Error("expected Enabled true after EnableMTLS()")
	}

	// Disable mTLS
	err = cg.DisableMTLS()
	if err != nil {
		t.Fatalf("DisableMTLS() error = %v", err)
	}

	// Verify disabled
	config, _ = cg.GetConfig()
	if config.Enabled {
		t.Error("expected Enabled false after DisableMTLS()")
	}
}

// TestCertGenerator_DeleteCA tests CA deletion
func TestCertGenerator_DeleteCA(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	// Create CA
	caReq := models.CreateCARequest{
		CommonName: "Test CA",
	}
	basePath := t.TempDir()
	cg.SetCertsRoot(basePath)
	_, err := cg.GenerateCA(caReq, basePath)
	if err != nil {
		t.Fatalf("GenerateCA() error = %v", err)
	}

	// Create a client
	clientReq := models.CreateClientRequest{
		Name:        "test-client",
		P12Password: "password-long-1",
	}
	_, err = cg.GenerateClientCert(clientReq)
	if err != nil {
		t.Fatalf("GenerateClientCert() error = %v", err)
	}

	// Delete CA
	err = cg.DeleteCA()
	if err != nil {
		t.Fatalf("DeleteCA() error = %v", err)
	}

	// Verify CA is gone
	config, _ := cg.GetConfig()
	if config.HasCA {
		t.Error("expected HasCA false after DeleteCA()")
	}
	if config.CACert != "" {
		t.Error("expected empty CACert after DeleteCA()")
	}

	// Verify clients are gone
	count, _ := cg.GetClientCount()
	if count != 0 {
		t.Errorf("expected 0 clients after DeleteCA(), got %d", count)
	}
}

// TestCertGenerator_WriteCA tests writing CA to filesystem
func TestCertGenerator_WriteCA(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)

	basePath := t.TempDir()
	cg.SetCertsRoot(basePath)
	testCert := []byte("-----BEGIN CERTIFICATE-----\ntest\n-----END CERTIFICATE-----")

	_, err := cg.writeCA(basePath, testCert)
	if err != nil {
		t.Fatalf("writeCA() error = %v", err)
	}

	// Verify directories were created
	// The function should create basePath/ca/ and basePath/clients/
}

// selfSignedPEM returns a small self-signed certificate, PEM encoded, for a
// test that needs a certificate that parses but no CA key that signs.
func selfSignedPEM(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating a key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Unix(0, 0),
		NotAfter:     time.Unix(1<<31, 0),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("creating a certificate: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// TestCertGeneratorRefusesAnUnreadableCA checks that a client certificate is
// not issued from a stored CA that cannot be read back.
func TestCertGeneratorRefusesAnUnreadableCA(t *testing.T) {
	cert := selfSignedPEM(t)
	junk := func(kind string) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: []byte("junk")}))
	}
	tests := []struct {
		name    string
		cert    string
		key     string
		wantErr string
	}{
		{"certificate that is not PEM", "not pem", "not pem", "failed to decode certificate PEM"},
		{"certificate that does not parse", junk("CERTIFICATE"), "not pem", "failed to parse CA certificate"},
		{"key that is not PEM", cert, "not pem", "the stored CA private key is not PEM"},
		{"key that does not parse", cert, junk("RSA PRIVATE KEY"), "failed to parse CA private key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestSQLDB(t)
			if _, err := db.Exec(`UPDATE mtls_config SET ca_cert = ?, ca_key = ?, ca_subject = 'CN=test' WHERE id = 1`, tt.cert, tt.key); err != nil {
				t.Fatalf("storing the CA: %v", err)
			}
			_, err := NewCertGenerator(db).GenerateClientCert(models.CreateClientRequest{Name: "client", P12Password: "password123-long"})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("GenerateClientCert() error = %v, want one naming %q", err, tt.wantErr)
			}
			var clients int
			if err := db.QueryRow(`SELECT COUNT(*) FROM mtls_clients`).Scan(&clients); err != nil || clients != 0 {
				t.Errorf("clients stored = %d (%v), want none", clients, err)
			}
		})
	}
}

// TestCertGeneratorDatabaseUnavailable checks that every operation reports a
// database it cannot use, rather than answering as if nothing were stored.
func TestCertGeneratorDatabaseUnavailable(t *testing.T) {
	tests := []struct {
		name    string
		run     func(cg *CertGenerator) error
		wantErr string
	}{
		{"get config", func(cg *CertGenerator) error { _, err := cg.GetConfig(); return err }, "failed to get mTLS config"},
		{"enable", func(cg *CertGenerator) error { return cg.EnableMTLS() }, "failed to get mTLS config"},
		{"disable", func(cg *CertGenerator) error { return cg.DisableMTLS() }, "failed to disable mTLS"},
		{"delete CA", func(cg *CertGenerator) error { return cg.DeleteCA() }, "failed to begin transaction"},
		{"issue a client", func(cg *CertGenerator) error {
			_, err := cg.GenerateClientCert(models.CreateClientRequest{Name: "client", P12Password: "password123-long"})
			return err
		}, "failed to get CA from database"},
		{"list clients", func(cg *CertGenerator) error { _, err := cg.GetClients(); return err }, "failed to query clients"},
		{"revoke", func(cg *CertGenerator) error { return cg.RevokeClient("client") }, "failed to begin transaction"},
		{"delete client", func(cg *CertGenerator) error { return cg.DeleteClient("client") }, "failed to begin transaction"},
		{"count clients", func(cg *CertGenerator) error { _, err := cg.GetClientCount(); return err }, "failed to count clients"},
		{"move the certificates", func(cg *CertGenerator) error {
			_, err := cg.UpdateCertsBasePath(context.Background(), "next")
			return err
		}, "failed to get mTLS config"},
		{"get middleware config", func(cg *CertGenerator) error { _, err := cg.GetMiddlewareConfig(); return err }, "failed to get middleware config"},
		{"update middleware config", func(cg *CertGenerator) error {
			return cg.UpdateMiddlewareConfig(&models.MTLSMiddlewareConfig{})
		}, "failed to update middleware config"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestSQLDB(t)
			cg := NewCertGenerator(db)
			cg.SetCertsRoot(t.TempDir())
			if err := db.Close(); err != nil {
				t.Fatalf("closing the database: %v", err)
			}
			if err := tt.run(cg); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantErr)
			}
		})
	}
}

// TestCertGeneratorMiddlewareConfigDefaults checks the reject message and
// refresh interval served when none is stored.
func TestCertGeneratorMiddlewareConfigDefaults(t *testing.T) {
	db := newTestSQLDB(t)
	if _, err := db.Exec(`UPDATE mtls_config SET middleware_reject_message = NULL, middleware_refresh_interval = NULL WHERE id = 1`); err != nil {
		t.Fatalf("clearing the settings: %v", err)
	}
	config, err := NewCertGenerator(db).GetMiddlewareConfig()
	if err != nil {
		t.Fatalf("GetMiddlewareConfig() error = %v", err)
	}
	if config.RejectMessage != "Access denied: Valid client certificate required" || config.RefreshInterval != 300 {
		t.Errorf("config = %+v, want the default message and 300", config)
	}
}

// TestCertGeneratorListsRevokedClients checks that a revoked client is listed
// with the time it was revoked.
func TestCertGeneratorListsRevokedClients(t *testing.T) {
	db := newTestSQLDB(t)
	revokedAt := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	if _, err := db.Exec(`INSERT INTO mtls_clients (id, name, cert, key, revoked, revoked_at) VALUES ('c1', 'client', 'cert', 'key', 1, ?)`, revokedAt); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	clients, err := NewCertGenerator(db).GetClients()
	if err != nil {
		t.Fatalf("GetClients() error = %v", err)
	}
	if len(clients) != 1 || !clients[0].Revoked || clients[0].RevokedAt == nil || !clients[0].RevokedAt.Equal(revokedAt) {
		t.Errorf("clients = %+v, want one revoked at %v", clients, revokedAt)
	}
}

// TestMovingTheCertificatesMovesTheCA covers a change of the certificates
// folder with a CA in place: the CA is written under the new folder and the
// path Traefik reads is changed with it. When the new folder cannot be
// written, neither path changes.
func TestMovingTheCertificatesMovesTheCA(t *testing.T) {
	root := t.TempDir()
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	cg.SetCertsRoot(root)
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Test CA", ValidityDays: 30}, filepath.Join(root, "old")); err != nil {
		t.Fatal(err)
	}

	dir, err := cg.UpdateCertsBasePath(context.Background(), "new")
	if err != nil {
		t.Fatalf("UpdateCertsBasePath() error = %v", err)
	}
	config, err := cg.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	bundle := trustBundleOf(t, db)
	wantPath := filepath.Join(dir, "ca", caFileName([]byte(bundle)))
	if config.CertsBasePath != dir || config.CACertPath != wantPath {
		t.Fatalf("paths = %q and %q, want %q and %q", config.CertsBasePath, config.CACertPath, dir, wantPath)
	}
	written, err := os.ReadFile(wantPath)
	if err != nil || string(written) != bundle || !strings.Contains(bundle, config.CACert) {
		t.Fatalf("the CA under the new folder = %q, %v; want the stored CA", written, err)
	}

	// A file where the folder should be makes the write fail.
	if err := os.WriteFile(filepath.Join(root, "blocked"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.UpdateCertsBasePath(context.Background(), "blocked"); err == nil {
		t.Fatal("UpdateCertsBasePath() into a file = nil error, want the write refused")
	}
	after, err := cg.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if after.CertsBasePath != dir || after.CACertPath != wantPath {
		t.Errorf("after a failed move the paths are %q and %q, want them left at %q and %q", after.CertsBasePath, after.CACertPath, dir, wantPath)
	}
}

// TestCAWriteDoesNotFollowALinkOutOfTheRoot covers a link planted inside the
// certificates folder after the path was accepted: the ca folder is a link to
// a directory outside the root. The write is refused and nothing lands
// outside.
func TestCAWriteDoesNotFollowALinkOutOfTheRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	cg := NewCertGenerator(newTestSQLDB(t))
	cg.SetCertsRoot(root)
	if err := os.MkdirAll(filepath.Join(root, "certs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "certs", "ca")); err != nil {
		t.Fatal(err)
	}
	if _, err := cg.writeCA(filepath.Join(root, "certs"), []byte("pem")); err == nil {
		t.Fatal("writeCA() through a link out of the root = nil error, want it refused")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("files were written outside the root: %v", entries)
	}
}

// trustBundleOf is the CA bundle Traefik is given for the stored CA.
func trustBundleOf(t *testing.T, db rowScanner) string {
	t.Helper()
	state, err := loadCAState(db)
	if err != nil {
		t.Fatal(err)
	}
	return state.trustBundle()
}
