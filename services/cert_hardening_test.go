package services

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/models"
)

// TestMTLSWarningsAndTheEndOfAnOverlap covers the dashboard's reminders: a CA
// that expires soon or has expired, a client certificate that expires soon or
// has, and an overlap that ends while clients still use the replaced CA; and
// the overlap ended by hand.
func TestMTLSWarningsAndTheEndOfAnOverlap(t *testing.T) {
	db := newTestDB(t)
	cg := NewCertGenerator(db.DB)
	root := t.TempDir()
	cg.SetCertsRoot(root)
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Short CA", ValidityDays: 10}, filepath.Join(root, "certs")); err != nil {
		t.Fatal(err)
	}
	laptop := issue(t, cg, "laptop")
	tablet := issue(t, cg, "tablet")
	if _, err := db.Exec(`UPDATE mtls_clients SET expiry = ? WHERE id = ?`, time.Now().Add(-time.Hour), tablet.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := NewCertGenerator(db.DB).RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next"}, OverlapDays: maxOverlapDays + 1}); !errors.Is(err, ErrOverlapTooLong) {
		t.Errorf("RolloverCA() with a long overlap error = %v, want ErrOverlapTooLong", err)
	}
	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next CA", ValidityDays: 10}, OverlapDays: 3}); err != nil {
		t.Fatalf("RolloverCA() error = %v", err)
	}

	cp := NewConfigProxy(db, nil, "")
	codes := func(now time.Time) ([]string, string) {
		state := &mergeState{}
		cp.addMTLSWarnings(state, now)
		var out []string
		var text strings.Builder
		for _, w := range state.warnings {
			out = append(out, w.Code)
			text.WriteString(w.Message + "\n")
		}
		return out, text.String()
	}

	got, text := codes(time.Now())
	for _, want := range []string{warnMTLSCAExpiring, warnMTLSOverlapEnding, warnMTLSClientExpiring} {
		if !slices.Contains(got, want) {
			t.Errorf("warnings = %v, want %s", got, want)
		}
	}
	for _, want := range []string{`"laptop" is still on it`, `client certificates of "tablet" have expired`, "expires on"} {
		if !strings.Contains(text, want) {
			t.Errorf("warnings %q do not say %q", text, want)
		}
	}
	if _, text := codes(time.Now().AddDate(0, 0, 20)); !strings.Contains(text, "expired on") {
		t.Errorf("warnings after the CA expired = %q, want it called expired", text)
	}

	if err := cg.EndCAOverlap(""); err != nil {
		t.Fatalf("EndCAOverlap() error = %v", err)
	}
	client, err := cg.GetClient(laptop.ID)
	if err != nil {
		t.Fatal(err)
	}
	if client.CAStatus != CAStatusRetired {
		t.Errorf("laptop's CA status after the overlap ended = %q, want %q", client.CAStatus, CAStatusRetired)
	}
	if got, _ := codes(time.Now()); slices.Contains(got, warnMTLSOverlapEnding) {
		t.Errorf("warnings after the overlap ended = %v", got)
	}

	// A generator that has signed no CRL since it started signs one when asked.
	if crl, err := NewCertGenerator(db.DB).CRL(); err != nil || len(readCRLs(t, crl)) != 1 {
		t.Errorf("CRL() from a fresh generator = %d bytes, %v", len(crl), err)
	}
}

func TestNoCRLWithoutACA(t *testing.T) {
	cg := NewCertGenerator(newTestSQLDB(t))
	if _, err := cg.CRL(); !errors.Is(err, ErrNoCRL) {
		t.Errorf("CRL() error = %v, want ErrNoCRL", err)
	}
	if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next"}}); !errors.Is(err, ErrNoCA) {
		t.Errorf("RolloverCA() error = %v, want ErrNoCA", err)
	}
	cg.maintain() // nothing to do, and nothing to fail
}

// TestALockedKeyStopsSigningButNotTheConfig covers a sealed key read with no
// passphrase and with the wrong one.
func TestALockedKeyStopsSigningButNotTheConfig(t *testing.T) {
	cg, db, _ := newCA(t, "right passphrase")
	stored := mustQuery(t, db, `SELECT ca_key FROM mtls_config WHERE id = 1`)

	for _, tc := range []struct {
		name, passphrase, protection string
		err                          error
	}{
		{"no passphrase", "", KeyProtectionLocked, ErrCAKeyLocked},
		{"the wrong passphrase", "wrong passphrase", KeyProtectionWrong, ErrCAKeyPassphrase},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := NewCertGenerator(db)
			other.SetCertsRoot(cg.certsRoot)
			other.SetKeyPassphrase([]byte(tc.passphrase))
			config, err := other.GetConfig()
			if err != nil {
				t.Fatal(err)
			}
			if config.KeyProtection != tc.protection {
				t.Errorf("KeyProtection = %q, want %q", config.KeyProtection, tc.protection)
			}
			if _, err := other.GenerateClientCert(models.CreateClientRequest{Name: "x", ValidityDays: 1, P12Password: "secret-passphrase"}); !errors.Is(err, tc.err) {
				t.Errorf("GenerateClientCert() error = %v, want %v", err, tc.err)
			}
			if _, err := other.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next"}}); !errors.Is(err, tc.err) {
				t.Errorf("RolloverCA() error = %v, want %v", err, tc.err)
			}
		})
	}

	// A sealed key whose headers were damaged is refused, not misread.
	block, _ := pem.Decode([]byte(stored))
	damage := map[string]func(h map[string]string){
		"cipher":          func(h map[string]string) { h["Cipher"] = "DES" },
		"iterations":      func(h map[string]string) { h["Iterations"] = "none" },
		"too few rounds":  func(h map[string]string) { h["Iterations"] = "1000" },
		"too many rounds": func(h map[string]string) { h["Iterations"] = "2000000000" },
		"short salt":      func(h map[string]string) { h["Salt"] = "00" },
		"long salt":       func(h map[string]string) { h["Salt"] = strings.Repeat("00", 65) },
		"salt":            func(h map[string]string) { h["Salt"] = "" },
		"nonce":           func(h map[string]string) { h["Nonce"] = "zz" },
		"nonce size":      func(h map[string]string) { h["Nonce"] = "00" },
	}
	for name, change := range damage {
		headers := map[string]string{}
		for k, v := range block.Headers {
			headers[k] = v
		}
		change(headers)
		broken := string(pem.EncodeToMemory(&pem.Block{Type: block.Type, Headers: headers, Bytes: block.Bytes}))
		if _, err := cg.openKey(broken); err == nil {
			t.Errorf("openKey() with a damaged %s opened the key", name)
		}
	}
	if _, err := cg.openKey("not a key"); err == nil {
		t.Error("openKey() opened text that is not PEM")
	}
	if _, err := cg.loadSigner(""); err == nil {
		t.Error("loadSigner() opened an empty key")
	}
}

func TestParsePrivateKeyPEM(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	xKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalECPrivateKey(ecKey)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8 := func(key any) []byte {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	}
	block := func(kind string, der []byte) []byte { return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}) }

	for _, tc := range []struct {
		name string
		pem  []byte
		ok   bool
	}{
		{"PKCS#1 RSA", block("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rsaKey)), true},
		{"SEC 1 EC", block("EC PRIVATE KEY", ecDER), true},
		{"PKCS#8 RSA", pkcs8(rsaKey), true},
		{"PKCS#8 EC", pkcs8(ecKey), true},
		{"PKCS#8 Ed25519", pkcs8(edKey), true},
		{"PKCS#8 X25519, which cannot sign", pkcs8(xKey), false},
		{"a damaged PKCS#1 key", block("RSA PRIVATE KEY", []byte("junk")), false},
		{"a damaged EC key", block("EC PRIVATE KEY", []byte("junk")), false},
		{"a damaged PKCS#8 key", block("PRIVATE KEY", []byte("junk")), false},
		{"a certificate", block("CERTIFICATE", []byte("junk")), false},
		{"no PEM at all", []byte("junk"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signer, err := parsePrivateKeyPEM(tc.pem)
			if tc.ok != (err == nil && signer != nil) {
				t.Errorf("parsePrivateKeyPEM() = %v, %v; want ok %v", signer, err, tc.ok)
			}
		})
	}
}

func TestSerialsSortByValueAndNamesAreListed(t *testing.T) {
	serials := []string{"100", "9", "21", "1000", "20"}
	sortSerials(serials)
	if want := []string{"9", "20", "21", "100", "1000"}; !slices.Equal(serials, want) {
		t.Errorf("sortSerials() = %v, want %v", serials, want)
	}

	for _, tc := range []struct {
		names []string
		want  string
	}{
		{[]string{"a"}, `"a"`},
		{[]string{"a", "b"}, `"a" and "b"`},
		{[]string{"a", "b", "c"}, `"a", "b" and "c"`},
		{[]string{"a", "b", "c", "d", "e", "f", "g"}, `"a", "b", "c", "d", "e" and 2 more`},
	} {
		if got := nameList(tc.names); got != tc.want {
			t.Errorf("nameList(%v) = %q, want %q", tc.names, got, tc.want)
		}
	}
	if got := clientList([]string{"a", "b"}); got != `"a" and "b" are` {
		t.Errorf("clientList() = %q", got)
	}
	if got := expiryClause([]string{"a"}); got != `the client certificate of "a" expires` {
		t.Errorf("expiryClause() = %q", got)
	}
}

// TestALegacyCAIsItsOwnBundle covers a CA made before the intermediate
// layout: it has no root, and Traefik is handed it alone.
func TestALegacyCAIsItsOwnBundle(t *testing.T) {
	if got := caBundle("", "issuer"); got != "issuer" {
		t.Errorf("caBundle() with no root = %q", got)
	}
	if got := caBundle("root", "issuer"); got != "rootissuer" {
		t.Errorf("caBundle() = %q", got)
	}
}

// TestSignCRLListsOnlyItsOwnReadableSerials covers the entries one CA's CRL
// takes, and a certificate that may not sign CRLs.
func TestSignCRLListsOnlyItsOwnReadableSerials(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	makeCert := func(usage x509.KeyUsage) *x509.Certificate {
		template := &x509.Certificate{
			SerialNumber:          big.NewInt(1),
			Subject:               pkix.Name{CommonName: "Test CA"},
			NotBefore:             time.Now().Add(-time.Hour),
			NotAfter:              time.Now().Add(time.Hour),
			IsCA:                  true,
			BasicConstraintsValid: true,
			KeyUsage:              usage,
		}
		der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return cert
	}
	ca := makeCert(x509.KeyUsageCertSign | x509.KeyUsageCRLSign)
	own := hex.EncodeToString(ca.RawSubject)
	now := time.Now()
	der, err := signCRL(crlIssuer{ca, key}, []revokedRow{
		{serial: "20", issuer: own, revokedAt: now.Add(-time.Minute)},
		{serial: "10"}, // stored before its issuer was recorded
		{serial: "30", issuer: "another CA"},
		{serial: "not a number", issuer: own},
	}, 7, now)
	if err != nil {
		t.Fatalf("signCRL() error = %v", err)
	}
	crl, err := x509.ParseRevocationList(der)
	if err != nil {
		t.Fatal(err)
	}
	if got := crlSerials(crl); !slices.Equal(got, []string{"10", "20"}) {
		t.Errorf("CRL serials = %v, want 10 and 20 in order", got)
	}
	if crl.Number.Int64() != 7 {
		t.Errorf("CRL number = %v, want 7", crl.Number)
	}

	if _, err := signCRL(crlIssuer{makeCert(x509.KeyUsageCertSign), key}, nil, 1, now); err == nil {
		t.Error("signCRL() signed with a certificate that may not sign CRLs")
	}

	cg := NewCertGenerator(newTestSQLDB(t))
	cg.SetCertsRoot(t.TempDir())
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Outside"}, t.TempDir()); err == nil {
		t.Error("GenerateCA() accepted a folder outside the certificates root")
	}
}

// TestNoPlainCAKeyWhenThePassphraseCannotBeRead covers a passphrase file that
// is configured but could not be read: no CA is made, since its key would be
// stored in plain, and a CA made earlier with a plain key still signs.
func TestNoPlainCAKeyWhenThePassphraseCannotBeRead(t *testing.T) {
	db := newTestSQLDB(t)
	cg := NewCertGenerator(db)
	root := t.TempDir()
	cg.SetCertsRoot(root)
	cg.RequireKeyPassphrase()
	if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Home CA", ValidityDays: 30}, filepath.Join(root, "certs")); !errors.Is(err, ErrCAKeyPassphraseUnreadable) {
		t.Fatalf("GenerateCA() error = %v, want %v", err, ErrCAKeyPassphraseUnreadable)
	}
	if got := mustQuery(t, db, `SELECT COALESCE(ca_key, '') FROM mtls_config WHERE id = 1`); got != "" {
		t.Error("a CA key was stored though the passphrase could not be read")
	}

	plain, _, _ := newCA(t, "")
	plain.RequireKeyPassphrase()
	if _, err := plain.GenerateClientCert(models.CreateClientRequest{Name: "laptop", ValidityDays: 1, P12Password: "secret-passphrase"}); err != nil {
		t.Errorf("GenerateClientCert() with a plain CA key = %v", err)
	}
	if _, err := plain.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next"}}); !errors.Is(err, ErrCAKeyPassphraseUnreadable) {
		t.Errorf("RolloverCA() error = %v, want %v", err, ErrCAKeyPassphraseUnreadable)
	}
}
