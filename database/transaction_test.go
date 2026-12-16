package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// itemCount returns how many rows the items table holds.
func itemCount(t *testing.T, db *DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&n); err != nil {
		t.Fatalf("count items: %v", err)
	}
	return n
}

func newItemsDB(t *testing.T) *DB {
	t.Helper()
	db := newTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	mustExec(t, db, `CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT)`)
	return db
}

func insertItem(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT INTO items (name) VALUES ('x')`)
	return err
}

func TestWithTransaction(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name      string
		fn        TxFn
		wantErr   error
		wantItems int
	}{
		{name: "work that succeeds is committed", fn: insertItem, wantItems: 1},
		{
			name: "work that fails is rolled back and its error returned",
			fn: func(tx *sql.Tx) error {
				if err := insertItem(tx); err != nil {
					return err
				}
				return boom
			},
			wantErr: boom,
		},
		{
			// The work ended the transaction itself, so the rollback finds
			// nothing to do; that is not a second failure.
			name: "work that ends the transaction itself reports only its own error",
			fn: func(tx *sql.Tx) error {
				if err := tx.Rollback(); err != nil {
					return err
				}
				return boom
			},
			wantErr: boom,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newItemsDB(t)
			err := db.WithTransaction(tc.fn)
			if tc.wantErr == nil && err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if tc.wantErr != nil && (err == nil || err.Error() != tc.wantErr.Error()) {
				t.Fatalf("err = %v, want exactly %v", err, tc.wantErr)
			}
			if got := itemCount(t, db); got != tc.wantItems {
				t.Errorf("items = %d, want %d", got, tc.wantItems)
			}
		})
	}
}

func TestWithTransaction_Panic(t *testing.T) {
	db := newItemsDB(t)
	func() {
		defer func() {
			if p := recover(); p != "kaboom" {
				t.Errorf("recovered %v, want the original panic", p)
			}
		}()
		_ = db.WithTransaction(func(tx *sql.Tx) error {
			if err := insertItem(tx); err != nil {
				return err
			}
			panic("kaboom")
		})
	}()
	if got := itemCount(t, db); got != 0 {
		t.Errorf("items = %d after a panic, want 0", got)
	}
}

func TestWithTransaction_ClosedDatabase(t *testing.T) {
	db := newTestDB(t)
	_ = db.Close()
	err := db.WithTransaction(insertItem)
	if err == nil || !strings.HasPrefix(err.Error(), "failed to begin transaction") {
		t.Fatalf("err = %v, want a begin failure", err)
	}
}

func TestWithTimeoutTransaction(t *testing.T) {
	t.Run("work inside the deadline is committed", func(t *testing.T) {
		db := newItemsDB(t)
		if err := db.WithTimeoutTransaction(context.Background(), time.Minute, insertItem); err != nil {
			t.Fatalf("err = %v", err)
		}
		if got := itemCount(t, db); got != 1 {
			t.Errorf("items = %d, want 1", got)
		}
	})

	t.Run("work whose context ends first is never committed", func(t *testing.T) {
		// The bubble lets the test wait until database/sql has rolled the
		// transaction back on its own goroutine, which is the ordering that
		// used to surface as "transaction has already been committed or
		// rolled back" in place of the caller's error.
		synctest.Test(t, func(t *testing.T) {
			db := newItemsDB(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := db.WithTimeoutTransaction(ctx, time.Minute, func(tx *sql.Tx) error {
				if err := insertItem(tx); err != nil {
					return err
				}
				// The caller gives up while the work is still running; the
				// work then finishes and reports success.
				cancel()
				synctest.Wait()
				return nil
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			if got := itemCount(t, db); got != 0 {
				t.Errorf("items = %d, want 0: the transaction committed after its caller gave up", got)
			}
		})
	})

	t.Run("work whose context ends just before the commit is never committed", func(t *testing.T) {
		db := newItemsDB(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		err := db.WithTimeoutTransaction(ctx, time.Minute, func(tx *sql.Tx) error {
			if err := insertItem(tx); err != nil {
				return err
			}
			cancel()
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if got := itemCount(t, db); got != 0 {
			t.Errorf("items = %d, want 0: the transaction committed after its caller gave up", got)
		}
	})

	t.Run("a deadline that has passed is reported as a timeout", func(t *testing.T) {
		db := newItemsDB(t)
		ctx, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
		defer cancel()
		ran := false
		err := db.WithTimeoutTransaction(ctx, time.Minute, func(tx *sql.Tx) error {
			ran = true
			return insertItem(tx)
		})
		if err == nil || !strings.HasPrefix(err.Error(), "transaction timed out after 1m0s") {
			t.Fatalf("err = %v, want a timeout", err)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want it to wrap context.DeadlineExceeded", err)
		}
		if ran {
			t.Error("the work ran although the deadline had already passed")
		}
		if got := itemCount(t, db); got != 0 {
			t.Errorf("items = %d, want 0", got)
		}
	})
}
