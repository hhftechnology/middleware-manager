package faultdb

import (
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

func seeded(t *testing.T) *database.DB {
	t.Helper()
	// The schema file is looked up from the working directory, which for this
	// package is three levels below the module root.
	t.Chdir("../../..")
	db := testutil.NewTempDB(t)
	for _, id := range []string{"a", "b", "c"} {
		testutil.MustExec(t, db, `INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, 'headers', '{}')`, id, id)
	}
	return db
}

// countRows reads every middleware and returns how many it read before the
// first error, the ids it read (an empty string for a NULL), and that error.
func countRows(db *database.DB) (int, []string, error) {
	rows, err := db.Query(`SELECT id FROM middlewares ORDER BY id`)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = rows.Close() }()
	n := 0
	var ids []string
	for rows.Next() {
		n++
		var id sql.NullString
		if err := rows.Scan(&id); err != nil {
			return n, ids, err
		}
		ids = append(ids, id.String)
	}
	return n, ids, rows.Err()
}

func TestFaults(t *testing.T) {
	tests := []struct {
		name         string
		set          func(*Faults)
		beginErr     error
		affectedErr  error
		rowsRead     int
		rowsErr      error
		affectedWant int64
		ids          []string
	}{
		{"no faults: everything works", func(*Faults) {}, nil, nil, 3, nil, 1, []string{"a", "b", "c"}},
		{"a transaction cannot begin", (*Faults).FailBegin, ErrInjected, nil, 3, nil, 1, []string{"a", "b", "c"}},
		{"a write cannot say what it changed", (*Faults).FailRowsAffected, nil, ErrInjected, 3, nil, 0, []string{"a", "b", "c"}},
		{"a read stops after one row", func(f *Faults) { f.BreakRows("FROM middlewares", 1) }, nil, nil, 1, ErrInjected, 1, []string{"a"}},
		{"a read stops before its first row", func(f *Faults) { f.BreakRows("FROM middlewares", 0) }, nil, nil, 0, ErrInjected, 1, nil},
		{"a break for another query leaves this one whole", func(f *Faults) { f.BreakRows("FROM services", 0) }, nil, nil, 3, nil, 1, []string{"a", "b", "c"}},
		{"the second row reads as NULL", func(f *Faults) { f.NullRow("FROM middlewares", 1) }, nil, nil, 3, nil, 1, []string{"a", "", "c"}},
		{"a NULL row for another query leaves this one whole", func(f *Faults) { f.NullRow("FROM services", 0) }, nil, nil, 3, nil, 1, []string{"a", "b", "c"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, faults := Wrap(t, seeded(t))
			tt.set(faults)

			tx, err := db.Begin()
			if !errors.Is(err, tt.beginErr) {
				t.Fatalf("Begin error = %v, want %v", err, tt.beginErr)
			}
			if err == nil {
				if _, err := tx.Exec(`UPDATE middlewares SET name = 'x' WHERE id = 'a'`); err != nil {
					t.Fatalf("writing in a transaction: %v", err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatalf("commit: %v", err)
				}
			}

			res, err := db.Exec(`UPDATE middlewares SET name = ? WHERE id = ?`, "y", "b")
			if err != nil {
				t.Fatalf("writing: %v", err)
			}
			affected, err := res.RowsAffected()
			if !errors.Is(err, tt.affectedErr) || affected != tt.affectedWant {
				t.Errorf("RowsAffected = %d, %v; want %d, %v", affected, err, tt.affectedWant, tt.affectedErr)
			}
			res, err = db.Exec(`UPDATE middlewares SET name = 'z' WHERE id = 'c'`)
			if err != nil {
				t.Fatalf("writing with no arguments: %v", err)
			}
			if _, err := res.RowsAffected(); !errors.Is(err, tt.affectedErr) {
				t.Errorf("RowsAffected with no arguments error = %v, want %v", err, tt.affectedErr)
			}

			n, ids, err := countRows(db)
			if n != tt.rowsRead || !errors.Is(err, tt.rowsErr) {
				t.Errorf("read %d rows, error %v; want %d, %v", n, err, tt.rowsRead, tt.rowsErr)
			}
			if !reflect.DeepEqual(ids, tt.ids) {
				t.Errorf("ids read = %q, want %q", ids, tt.ids)
			}
		})
	}
}

func TestWrapUsesTheSameFile(t *testing.T) {
	db := seeded(t)
	wrapped, _ := Wrap(t, db)
	testutil.MustExec(t, wrapped, `DELETE FROM middlewares WHERE id = 'a'`)
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM middlewares`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("rows seen through the original handle = %d, want 2", n)
	}
}
