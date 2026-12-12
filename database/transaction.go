package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"
)

// TxFn represents a function that uses a transaction
type TxFn func(*sql.Tx) error

// WithTransaction wraps a function with a transaction
func (db *DB) WithTransaction(fn TxFn) error {
	return db.withTx(context.Background(), fn)
}

// withTx runs fn in a transaction bound to ctx. Once ctx is done the
// transaction is rolled back and cannot commit, whatever fn does next.
func (db *DB) withTx(ctx context.Context, fn TxFn) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}

	defer func() {
		if p := recover(); p != nil {
			// Ensure rollback on panic
			log.Printf("Recovered from panic in transaction: %v", p)
			tx.Rollback()
			panic(p) // Re-throw panic after rollback
		}
	}()

	if err := fn(tx); err != nil {
		// ErrTxDone means the transaction already ended, because its
		// context did, and that ending was a rollback.
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			log.Printf("Warning: Rollback failed: %v (original error: %v)", rbErr, err)
			// Both errors are wrapped: the caller needs the original to
			// decide what to do, and the rollback failure to know the
			// transaction may still be open.
			return fmt.Errorf("%w (rollback also failed: %w)", err, rbErr)
		}
		log.Printf("Transaction rolled back due to error: %v", err)
		return err
	}

	if err := tx.Commit(); err != nil {
		// When the context ends, database/sql rolls the transaction back on
		// a goroutine of its own. If that rollback wins the race, Commit only
		// says the transaction is done, so report why it ended instead.
		if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, sql.ErrTxDone) {
			err = ctxErr
		}
		log.Printf("Error committing transaction: %v", err)
		return fmt.Errorf("commit failed: %w", err)
	}

	return nil
}

// WithTimeoutTransaction runs fn in a transaction that is rolled back if it
// has not committed within timeout. The deadline is on the transaction
// itself, so work that outlives it is never committed afterwards.
func (db *DB) WithTimeoutTransaction(ctx context.Context, timeout time.Duration, fn TxFn) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	err := db.withTx(ctx, fn)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("transaction timed out after %v: %w", timeout, err)
	}
	return err
}
