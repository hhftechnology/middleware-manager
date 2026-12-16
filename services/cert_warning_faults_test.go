package services

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil/faultdb"
	"github.com/hhftechnology/middleware-manager/models"
)

// TestMTLSWarningsSkipAFailedRead checks that a client list that cannot be
// read whole drops the warning that depends on it, and keeps the others.
func TestMTLSWarningsSkipAFailedRead(t *testing.T) {
	const overlapQuery = "SELECT name, cert FROM mtls_clients"
	const expiryQuery = "SELECT name, expiry FROM mtls_clients"
	tests := []struct {
		name    string
		fault   func(*faultdb.Faults)
		missing string
	}{
		{"overlap read stops", func(f *faultdb.Faults) { f.BreakRows(overlapQuery, 0) }, warnMTLSOverlapEnding},
		{"overlap row cannot be read", func(f *faultdb.Faults) { f.NullRow(overlapQuery, 0) }, warnMTLSOverlapEnding},
		{"expiry read stops", func(f *faultdb.Faults) { f.BreakRows(expiryQuery, 0) }, warnMTLSClientExpiring},
		{"expiry row cannot be read", func(f *faultdb.Faults) { f.NullRow(expiryQuery, 0) }, warnMTLSClientExpiring},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestDB(t)
			cg := NewCertGenerator(db.DB)
			root := t.TempDir()
			cg.SetCertsRoot(root)
			if _, err := cg.GenerateCA(models.CreateCARequest{CommonName: "Short CA", ValidityDays: 10}, filepath.Join(root, "certs")); err != nil {
				t.Fatal(err)
			}
			issue(t, cg, "laptop")
			tablet := issue(t, cg, "tablet")
			if _, err := db.Exec(`UPDATE mtls_clients SET expiry = ? WHERE id = ?`, time.Now().Add(-time.Hour), tablet.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := cg.RolloverCA(models.RolloverCARequest{CreateCARequest: models.CreateCARequest{CommonName: "Next CA", ValidityDays: 10}, OverlapDays: 3}); err != nil {
				t.Fatalf("RolloverCA() error = %v", err)
			}

			faulty, faults := faultdb.Wrap(t, db)
			tt.fault(faults)
			state := &mergeState{}
			NewConfigProxy(faulty, nil, "").addMTLSWarnings(state, time.Now())
			var codes []string
			for _, w := range state.warnings {
				codes = append(codes, w.Code)
			}
			if slices.Contains(codes, tt.missing) {
				t.Errorf("warnings = %v, want no %s after a failed read", codes, tt.missing)
			}
			if !slices.Contains(codes, warnMTLSCAExpiring) {
				t.Errorf("warnings = %v, want the CA's expiry still reported", codes)
			}
		})
	}
}
