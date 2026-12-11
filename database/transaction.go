package database

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"
)

// TxFn represents a function that uses a transaction
type TxFn func(*sql.Tx) error

// WithTransaction wraps a function with a transaction
func (db *DB) WithTransaction(fn TxFn) error {
	tx, err := db.Begin()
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
		if rbErr := tx.Rollback(); rbErr != nil {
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
		log.Printf("Error committing transaction: %v", err)
		return fmt.Errorf("commit failed: %w", err)
	}

	return nil
}

// WithTimeoutTransaction wraps a function with a transaction that has a timeout
func (db *DB) WithTimeoutTransaction(ctx context.Context, timeout time.Duration, fn TxFn) error {
	// Create a context with timeout
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Create a done channel to signal completion
	done := make(chan error, 1)

	// Run the transaction in a goroutine
	go func() {
		done <- db.WithTransaction(fn)
	}()

	// Wait for either context timeout or transaction completion
	select {
	case <-ctx.Done():
		// Context timed out
		return fmt.Errorf("transaction timed out after %v: %w", timeout, ctx.Err())
	case err := <-done:
		// Transaction completed
		return err
	}
}
