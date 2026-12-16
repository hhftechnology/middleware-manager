// Package faultdb opens a test database through a driver that can be told to
// fail one kind of operation, so tests can reach the error paths that a
// healthy SQLite database never takes: a transaction that cannot begin, a
// result that cannot say how many rows it changed, and a read that stops
// partway through its rows.
package faultdb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
)

// ErrInjected is the error every injected failure returns.
var ErrInjected = errors.New("faultdb: injected failure")

// Faults says which operations fail. The zero value fails nothing, and every
// method is safe to call while the database is in use.
type Faults struct {
	mu           sync.Mutex
	begin        bool
	rowsAffected bool
	breaks       []rowFault
	nulls        []rowFault
}

// rowFault names the queries it applies to by a piece of their text, and a
// row by its place, counted from 0.
type rowFault struct {
	query string
	row   int
}

// FailBegin makes every new transaction fail to begin.
func (f *Faults) FailBegin() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.begin = true
}

// FailRowsAffected makes every write report an error when asked how many rows
// it changed. The write itself still happens.
func (f *Faults) FailRowsAffected() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rowsAffected = true
}

// BreakRows makes every query whose text contains query return its first
// after rows and then fail.
func (f *Faults) BreakRows(query string, after int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.breaks = append(f.breaks, rowFault{query: query, row: after})
}

// NullRow makes every query whose text contains query return row (counted
// from 0) with every column NULL, the way a row written by an older schema
// without NOT NULL can read.
func (f *Faults) NullRow(query string, row int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nulls = append(f.nulls, rowFault{query: query, row: row})
}

func (f *Faults) failBegin() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.begin
}

func (f *Faults) failRowsAffected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rowsAffected
}

// rowsFor returns the faulty rows a query's results start with.
func (f *Faults) rowsFor(r driver.Rows, query string) *rows {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := &rows{Rows: r, nullRow: -1}
	if row, ok := firstRow(f.breaks, query); ok {
		out.left, out.broken = row, true
	}
	if row, ok := firstRow(f.nulls, query); ok {
		out.nullRow = row
	}
	return out
}

// firstRow returns the row of the first fault that applies to query, and
// whether one does.
func firstRow(faults []rowFault, query string) (int, bool) {
	for _, rf := range faults {
		if strings.Contains(query, rf.query) {
			return rf.row, true
		}
	}
	return 0, false
}

// Wrap opens a second handle to db's file through the faulty driver and
// returns it with the faults that drive it. The handle is closed when the
// test ends.
func Wrap(t testing.TB, db *database.DB) (*database.DB, *Faults) {
	t.Helper()
	var seq int
	var name, file string
	if err := db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &file); err != nil {
		t.Fatalf("finding the database file: %v", err)
	}
	dsn := (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: file}).EscapedPath(), RawQuery: url.Values{"_pragma": []string{
		"busy_timeout(5000)",
	}}.Encode()}).String()

	faults := &Faults{}
	wrapped := sql.OpenDB(connector{dsn: dsn, drv: db.Driver(), faults: faults})
	t.Cleanup(func() { _ = wrapped.Close() })
	return &database.DB{DB: wrapped}, faults
}

type connector struct {
	dsn    string
	drv    driver.Driver
	faults *Faults
}

func (c connector) Connect(context.Context) (driver.Conn, error) {
	cn, err := c.drv.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &conn{Conn: cn, faults: c.faults}, nil
}

func (c connector) Driver() driver.Driver { return c.drv }

// conn forwards to the SQLite connection, the optional interfaces included,
// and fails what the faults say.
type conn struct {
	driver.Conn
	faults *Faults
}

func (c *conn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *conn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if c.faults.failBegin() {
		return nil, ErrInjected
	}
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}

func (c *conn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *conn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	s, err := c.Conn.(driver.ConnPrepareContext).PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &stmt{Stmt: s, query: query, faults: c.faults}, nil
}

func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	r, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	return result{Result: r, faults: c.faults}, nil
}

func (c *conn) CheckNamedValue(v *driver.NamedValue) error {
	return c.Conn.(driver.NamedValueChecker).CheckNamedValue(v)
}

func (c *conn) ResetSession(ctx context.Context) error {
	return c.Conn.(driver.SessionResetter).ResetSession(ctx)
}

func (c *conn) IsValid() bool {
	return c.Conn.(driver.Validator).IsValid()
}

type stmt struct {
	driver.Stmt
	query  string
	faults *Faults
}

func (s *stmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	r, err := s.Stmt.(driver.StmtExecContext).ExecContext(ctx, args)
	if err != nil {
		return nil, err
	}
	return result{Result: r, faults: s.faults}, nil
}

func (s *stmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	r, err := s.Stmt.(driver.StmtQueryContext).QueryContext(ctx, args)
	if err != nil {
		return nil, err
	}
	return s.faults.rowsFor(r, s.query), nil
}

func (s *stmt) CheckNamedValue(v *driver.NamedValue) error {
	return s.Stmt.(driver.NamedValueChecker).CheckNamedValue(v)
}

type result struct {
	driver.Result
	faults *Faults
}

func (r result) RowsAffected() (int64, error) {
	if r.faults.failRowsAffected() {
		return 0, ErrInjected
	}
	return r.Result.RowsAffected()
}

type rows struct {
	driver.Rows
	left    int
	broken  bool
	nullRow int // -1 for none
	read    int
}

func (r *rows) Next(dest []driver.Value) error {
	if r.broken {
		if r.left == 0 {
			return ErrInjected
		}
		r.left--
	}
	if err := r.Rows.Next(dest); err != nil {
		return err
	}
	if r.read == r.nullRow {
		for i := range dest {
			dest[i] = nil
		}
	}
	r.read++
	return nil
}
