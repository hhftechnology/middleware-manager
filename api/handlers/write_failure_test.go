package handlers

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// snapshotTables lists every table a handler under test can write to.
var snapshotTables = []string{
	"resources",
	"middlewares",
	"services",
	"resource_middlewares",
	"resource_services",
	"resource_external_middlewares",
}

// snapshot returns every row of the tables above as text, in a fixed order,
// so two snapshots are equal only when no handler changed anything.
func snapshot(t *testing.T, db *database.DB) string {
	t.Helper()
	var out strings.Builder
	for _, table := range snapshotTables {
		dumpTable(t, db, table, &out)
	}
	return out.String()
}

// dumpTable writes one line per row of table to out.
func dumpTable(t *testing.T, db *database.DB, table string, out *strings.Builder) {
	t.Helper()
	rows, err := db.Query(`SELECT * FROM ` + table + ` ORDER BY 1, 2`)
	if err != nil {
		t.Fatalf("reading %s: %v", table, err)
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		t.Fatalf("columns of %s: %v", table, err)
	}
	values := make([]interface{}, len(cols))
	pointers := make([]interface{}, len(cols))
	for i := range values {
		pointers[i] = &values[i]
	}
	for rows.Next() {
		if err := rows.Scan(pointers...); err != nil {
			t.Fatalf("scanning %s: %v", table, err)
		}
		fmt.Fprintf(out, "%s %v\n", table, values)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterating %s: %v", table, err)
	}
}

// refuse makes the database turn down every statement of one kind on one
// table, the way a full disk or a constraint would, while reads still work.
func refuse(t *testing.T, db *database.DB, operation, table string) {
	t.Helper()
	testutil.MustExec(t, db, fmt.Sprintf(
		`CREATE TRIGGER refuse_write BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'write refused'); END`,
		operation, table))
}

// refuseCommit makes the database accept every statement of one kind on one
// table and then turn down the commit, the way a full disk or a lost lock
// would at the last moment. The statement records a row that breaks a
// foreign key checked only at commit, so the refusal needs a connection that
// enforces foreign keys: the returned handle is one, to the same file.
func refuseCommit(t *testing.T, db *database.DB, operation, table string) *database.DB {
	t.Helper()
	var seq int
	var name, file string
	if err := db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &file); err != nil {
		t.Fatalf("finding the database file: %v", err)
	}
	testutil.MustExec(t, db, `CREATE TABLE commit_guard (id TEXT PRIMARY KEY)`)
	testutil.MustExec(t, db, `CREATE TABLE commit_breaker (guard_id TEXT REFERENCES commit_guard(id) DEFERRABLE INITIALLY DEFERRED)`)
	testutil.MustExec(t, db, fmt.Sprintf(
		`CREATE TRIGGER refuse_commit AFTER %s ON %s BEGIN INSERT INTO commit_breaker VALUES ('missing'); END`,
		operation, table))

	dsn := (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: file}).EscapedPath(), RawQuery: url.Values{"_pragma": []string{
		"busy_timeout(5000)", "foreign_keys(1)",
	}}.Encode()}).String()
	strict, err := sql.Open("sqlite3", dsn)
	if err != nil {
		t.Fatalf("opening a strict handle: %v", err)
	}
	t.Cleanup(func() { _ = strict.Close() })
	return &database.DB{DB: strict}
}

func linkMiddleware(t *testing.T, db *database.DB) {
	t.Helper()
	testutil.MustExec(t, db, `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'mw-1', 100)`)
}

func linkExternalMiddleware(t *testing.T, db *database.DB) {
	t.Helper()
	testutil.MustExec(t, db, `INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority, provider) VALUES ('res-1', 'ext@file', 100, 'file')`)
}

func linkService(t *testing.T, db *database.DB) {
	t.Helper()
	testutil.MustExec(t, db, `INSERT INTO resource_services (resource_id, service_id) VALUES ('res-1', 'svc-1')`)
}

// TestHandlersAnswerARefusedWrite runs each handler that writes inside a
// transaction against a database that turns down one of its statements, and
// again against one that accepts the statements and turns down the commit.
// Every one must answer with the internal error envelope, show the caller
// none of the driver's text, and leave every table as it was before.
func TestHandlersAnswerARefusedWrite(t *testing.T) {
	const (
		middlewareBody = `{"name":"m","type":"headers","config":{"customRequestHeaders":{"X-Test":"1"}}}`
		serviceBody    = `{"name":"s","type":"loadBalancer","config":{"servers":[{"url":"http://10.0.0.1:80"}]}}`
	)

	disabledResource := func(t *testing.T, db *database.DB) { seedResource(t, db, "res-1", "disabled") }
	activeResource := func(t *testing.T, db *database.DB) { seedResource(t, db, "res-1", "active") }
	resourceWithMiddleware := func(status string) func(*testing.T, *database.DB) {
		return func(t *testing.T, db *database.DB) {
			seedResource(t, db, "res-1", status)
			seedMiddleware(t, db, "mw-1", "headers")
			linkMiddleware(t, db)
		}
	}
	resourceWithExternal := func(t *testing.T, db *database.DB) {
		activeResource(t, db)
		linkExternalMiddleware(t, db)
	}
	resourceWithService := func(t *testing.T, db *database.DB) {
		activeResource(t, db)
		seedService(t, db, "svc-1")
		linkService(t, db)
	}
	middleware := func(t *testing.T, db *database.DB) { seedMiddleware(t, db, "mw-1", "headers") }
	service := func(t *testing.T, db *database.DB) { seedService(t, db, "svc-1") }
	nothing := func(*testing.T, *database.DB) {}

	tests := []struct {
		name      string
		seed      func(*testing.T, *database.DB)
		operation string
		table     string
		handler   func(*database.DB) gin.HandlerFunc
		method    string
		body      string
		params    gin.Params
	}{
		{
			name: "delete resource, its middleware links", seed: resourceWithMiddleware("disabled"),
			operation: "DELETE", table: "resource_middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).DeleteResource },
			method:  http.MethodDelete, params: params("id", "res-1"),
		},
		{
			name: "delete resource, the resource", seed: disabledResource,
			operation: "DELETE", table: "resources",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).DeleteResource },
			method:  http.MethodDelete, params: params("id", "res-1"),
		},
		{
			name: "delete disabled resources, their middleware links", seed: resourceWithMiddleware("disabled"),
			operation: "DELETE", table: "resource_middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).DeleteDisabledResources },
			method:  http.MethodPost, body: `{"ids":["res-1"]}`,
		},
		{
			name: "delete disabled resources, the resources", seed: disabledResource,
			operation: "DELETE", table: "resources",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).DeleteDisabledResources },
			method:  http.MethodPost, body: `{"ids":["res-1"]}`,
		},
		{
			name: "assign middleware, replacing the old link", seed: resourceWithMiddleware("active"),
			operation: "DELETE", table: "resource_middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).AssignMiddleware },
			method:  http.MethodPost, body: `{"middleware_id":"mw-1","priority":200}`, params: params("id", "res-1"),
		},
		{
			name: "assign middleware, adding the link", seed: resourceWithMiddleware("active"),
			operation: "INSERT", table: "resource_middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).AssignMiddleware },
			method:  http.MethodPost, body: `{"middleware_id":"mw-1","priority":200}`, params: params("id", "res-1"),
		},
		{
			name: "assign middlewares, replacing the old link", seed: resourceWithMiddleware("active"),
			operation: "DELETE", table: "resource_middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).AssignMultipleMiddlewares },
			method:  http.MethodPost, body: `{"middlewares":[{"middleware_id":"mw-1","priority":200}]}`, params: params("id", "res-1"),
		},
		{
			name: "assign middlewares, adding the link", seed: resourceWithMiddleware("active"),
			operation: "INSERT", table: "resource_middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).AssignMultipleMiddlewares },
			method:  http.MethodPost, body: `{"middlewares":[{"middleware_id":"mw-1","priority":200}]}`, params: params("id", "res-1"),
		},
		{
			name: "remove middleware", seed: resourceWithMiddleware("active"),
			operation: "DELETE", table: "resource_middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).RemoveMiddleware },
			method:  http.MethodDelete, params: params("id", "res-1", "middlewareId", "mw-1"),
		},
		{
			name: "assign external middleware, replacing the old link", seed: resourceWithExternal,
			operation: "DELETE", table: "resource_external_middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).AssignExternalMiddleware },
			method:  http.MethodPost, body: `{"middleware_name":"ext@file","priority":200}`, params: params("id", "res-1"),
		},
		{
			name: "assign external middleware, adding the link", seed: resourceWithExternal,
			operation: "INSERT", table: "resource_external_middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).AssignExternalMiddleware },
			method:  http.MethodPost, body: `{"middleware_name":"ext@file","priority":200}`, params: params("id", "res-1"),
		},
		{
			name: "remove external middleware", seed: resourceWithExternal,
			operation: "DELETE", table: "resource_external_middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewResourceHandler(db.DB).RemoveExternalMiddleware },
			method:  http.MethodDelete, params: params("id", "res-1", "name", "ext@file"),
		},
		{
			name: "create service", seed: nothing,
			operation: "INSERT", table: "services",
			handler: func(db *database.DB) gin.HandlerFunc { return NewServiceHandler(db.DB).CreateService },
			method:  http.MethodPost, body: serviceBody,
		},
		{
			name: "update service", seed: service,
			operation: "UPDATE", table: "services",
			handler: func(db *database.DB) gin.HandlerFunc { return NewServiceHandler(db.DB).UpdateService },
			method:  http.MethodPut, body: serviceBody, params: params("id", "svc-1"),
		},
		{
			name: "delete service", seed: service,
			operation: "DELETE", table: "services",
			handler: func(db *database.DB) gin.HandlerFunc { return NewServiceHandler(db.DB).DeleteService },
			method:  http.MethodDelete, params: params("id", "svc-1"),
		},
		{
			name: "assign service, replacing the old link", seed: resourceWithService,
			operation: "DELETE", table: "resource_services",
			handler: func(db *database.DB) gin.HandlerFunc { return NewServiceHandler(db.DB).AssignServiceToResource },
			method:  http.MethodPost, body: `{"service_id":"svc-1"}`, params: params("id", "res-1"),
		},
		{
			name: "assign service, adding the link", seed: resourceWithService,
			operation: "INSERT", table: "resource_services",
			handler: func(db *database.DB) gin.HandlerFunc { return NewServiceHandler(db.DB).AssignServiceToResource },
			method:  http.MethodPost, body: `{"service_id":"svc-1"}`, params: params("id", "res-1"),
		},
		{
			name: "remove service", seed: resourceWithService,
			operation: "DELETE", table: "resource_services",
			handler: func(db *database.DB) gin.HandlerFunc { return NewServiceHandler(db.DB).RemoveServiceFromResource },
			method:  http.MethodDelete, params: params("id", "res-1"),
		},
		{
			name: "create middleware", seed: nothing,
			operation: "INSERT", table: "middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewMiddlewareHandler(db.DB).CreateMiddleware },
			method:  http.MethodPost, body: middlewareBody,
		},
		{
			name: "update middleware", seed: middleware,
			operation: "UPDATE", table: "middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewMiddlewareHandler(db.DB).UpdateMiddleware },
			method:  http.MethodPut, body: middlewareBody, params: params("id", "mw-1"),
		},
		{
			name: "delete middleware", seed: middleware,
			operation: "DELETE", table: "middlewares",
			handler: func(db *database.DB) gin.HandlerFunc { return NewMiddlewareHandler(db.DB).DeleteMiddleware },
			method:  http.MethodDelete, params: params("id", "mw-1"),
		},
	}

	modes := []struct {
		name   string
		refuse func(t *testing.T, db *database.DB, operation, table string) *database.DB
		driver string
	}{
		{"statement", func(t *testing.T, db *database.DB, operation, table string) *database.DB {
			refuse(t, db, operation, table)
			return db
		}, "write refused"},
		{"commit", refuseCommit, "FOREIGN KEY"},
	}

	for _, mode := range modes {
		for _, tt := range tests {
			t.Run(mode.name+"/"+tt.name, func(t *testing.T) {
				db := testutil.NewTempDB(t)
				tt.seed(t, db)
				handlerDB := mode.refuse(t, db, tt.operation, tt.table)
				before := snapshot(t, db)

				rec := call(t, tt.handler(handlerDB), tt.method, "/", tt.body, tt.params)

				wantError(t, rec, http.StatusInternalServerError, "internal_error")
				if body := rec.Body.String(); strings.Contains(body, mode.driver) {
					t.Errorf("the response passes the driver's text to the caller: %s", body)
				}
				if after := snapshot(t, db); after != before {
					t.Errorf("a refused write changed the data\nbefore:\n%safter:\n%s", before, after)
				}
			})
		}
	}
}
