package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/internal/testutil/faultdb"
)

// ignore makes the database skip every statement of one kind on one table
// without an error, the way a row another request removed first looks.
func ignore(t *testing.T, db *database.DB, operation, table string) {
	t.Helper()
	testutil.MustExec(t, db, `CREATE TRIGGER ignore_write BEFORE `+operation+` ON `+table+` BEGIN SELECT RAISE(IGNORE); END`)
}

// listField reads one field from every object of a JSON array response.
func listField(t *testing.T, rec *httptest.ResponseRecorder, field string) []string {
	t.Helper()
	var items []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
		t.Fatalf("response body is not a JSON array: %v (body %q)", err, rec.Body.String())
	}
	out := []string{}
	for _, item := range items {
		value, _ := item[field].(string)
		out = append(out, value)
	}
	return out
}

func wantField(t *testing.T, rec *httptest.ResponseRecorder, field string, want []string) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := listField(t, rec, field); !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %q, want %q", field, got, want)
	}
}

// TestHandlersAnswerADatabaseFault runs handlers against a database that
// fails in the ways a healthy SQLite file never does on its own: a
// transaction that cannot begin, a write that cannot say what it changed, a
// read that stops partway, and a row that reads as NULL. A failed write must
// answer with the internal error envelope and change nothing; a list must
// leave out what it could not read and still answer.
func TestHandlersAnswerADatabaseFault(t *testing.T) {
	const middlewareBody = `{"name":"m","type":"headers","config":{"customRequestHeaders":{"X-Test":"1"}}}`
	const serviceBody = `{"name":"s","type":"loadBalancer","config":{"servers":[{"url":"http://10.0.0.1:80"}]}}`

	disabled := func(t *testing.T, db *database.DB) { seedResource(t, db, "res-1", "disabled") }
	withMiddleware := func(t *testing.T, db *database.DB) {
		seedResource(t, db, "res-1", "active")
		seedMiddleware(t, db, "mw-1", "headers")
		linkMiddleware(t, db)
	}
	withExternal := func(t *testing.T, db *database.DB) {
		seedResource(t, db, "res-1", "active")
		linkExternalMiddleware(t, db)
	}
	twoExternal := func(t *testing.T, db *database.DB) {
		withExternal(t, db)
		testutil.MustExec(t, db, `INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority, provider) VALUES ('res-1', 'other@file', 50, 'file')`)
	}
	withService := func(t *testing.T, db *database.DB) {
		seedResource(t, db, "res-1", "active")
		seedService(t, db, "svc-1")
		linkService(t, db)
	}
	twoMiddlewares := func(t *testing.T, db *database.DB) {
		seedMiddleware(t, db, "mw-1", "headers")
		seedMiddleware(t, db, "mw-2", "headers")
	}
	twoResources := func(t *testing.T, db *database.DB) {
		seedResource(t, db, "res-1", "active")
		seedResource(t, db, "res-2", "active")
	}
	middleware := func(t *testing.T, db *database.DB) { seedMiddleware(t, db, "mw-1", "headers") }
	service := func(t *testing.T, db *database.DB) { seedService(t, db, "svc-1") }

	resources := func(db *database.DB) *ResourceHandler { return NewResourceHandler(db.DB) }
	svcs := func(db *database.DB) *ServiceHandler { return NewServiceHandler(db.DB) }
	mws := func(db *database.DB) *MiddlewareHandler { return NewMiddlewareHandler(db.DB) }

	failBegin := func(f *faultdb.Faults, _ *testing.T, _ *database.DB) { f.FailBegin() }
	failAffected := func(f *faultdb.Faults, _ *testing.T, _ *database.DB) { f.FailRowsAffected() }
	breakRows := func(query string, after int) func(*faultdb.Faults, *testing.T, *database.DB) {
		return func(f *faultdb.Faults, _ *testing.T, _ *database.DB) { f.BreakRows(query, after) }
	}
	nullRow := func(query string, row int) func(*faultdb.Faults, *testing.T, *database.DB) {
		return func(f *faultdb.Faults, _ *testing.T, _ *database.DB) { f.NullRow(query, row) }
	}
	ignoreWrite := func(operation, table string) func(*faultdb.Faults, *testing.T, *database.DB) {
		return func(_ *faultdb.Faults, t *testing.T, db *database.DB) { ignore(t, db, operation, table) }
	}
	internalError := func(t *testing.T, rec *httptest.ResponseRecorder) {
		t.Helper()
		wantError(t, rec, http.StatusInternalServerError, "internal_error")
	}
	notFound := func(t *testing.T, rec *httptest.ResponseRecorder) {
		t.Helper()
		wantError(t, rec, http.StatusNotFound, "not_found")
	}

	tests := []struct {
		name    string
		seed    func(*testing.T, *database.DB)
		fault   func(*faultdb.Faults, *testing.T, *database.DB)
		handler func(*database.DB) http.HandlerFunc
		method  string
		body    string
		params  pathParams
		check   func(*testing.T, *httptest.ResponseRecorder)
		changes bool // the handler may write even though its answer is not a success
	}{
		// A transaction that cannot begin.
		{name: "delete resource, no transaction", seed: disabled, fault: failBegin,
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).DeleteResource },
			method:  http.MethodDelete, params: params("id", "res-1"), check: internalError},
		{name: "assign middleware, no transaction", seed: withMiddleware, fault: failBegin,
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).AssignMiddleware },
			method:  http.MethodPost, body: `{"middleware_id":"mw-1","priority":200}`, params: params("id", "res-1"), check: internalError},
		{name: "assign middlewares, no transaction", seed: withMiddleware, fault: failBegin,
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).AssignMultipleMiddlewares },
			method:  http.MethodPost, body: `{"middlewares":[{"middleware_id":"mw-1","priority":200}]}`, params: params("id", "res-1"), check: internalError},
		{name: "assign external middleware, no transaction", seed: withExternal, fault: failBegin,
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).AssignExternalMiddleware },
			method:  http.MethodPost, body: `{"middleware_name":"ext@file","priority":200}`, params: params("id", "res-1"), check: internalError},
		{name: "assign service, no transaction", seed: withService, fault: failBegin,
			handler: func(db *database.DB) http.HandlerFunc { return svcs(db).AssignServiceToResource },
			method:  http.MethodPost, body: `{"service_id":"svc-1"}`, params: params("id", "res-1"), check: internalError},
		{name: "update middleware, no transaction", seed: middleware, fault: failBegin,
			handler: func(db *database.DB) http.HandlerFunc { return mws(db).UpdateMiddleware },
			method:  http.MethodPut, body: middlewareBody, params: params("id", "mw-1"), check: internalError},
		{name: "delete middleware, no transaction", seed: middleware, fault: failBegin,
			handler: func(db *database.DB) http.HandlerFunc { return mws(db).DeleteMiddleware },
			method:  http.MethodDelete, params: params("id", "mw-1"), check: internalError},
		{name: "update service, no transaction", seed: service, fault: failBegin,
			handler: func(db *database.DB) http.HandlerFunc { return svcs(db).UpdateService },
			method:  http.MethodPut, body: serviceBody, params: params("id", "svc-1"), check: internalError},
		{name: "delete service, no transaction", seed: service, fault: failBegin,
			handler: func(db *database.DB) http.HandlerFunc { return svcs(db).DeleteService },
			method:  http.MethodDelete, params: params("id", "svc-1"), check: internalError},

		// A delete that cannot say what it removed is rolled back.
		{name: "delete resource, rows unknown", seed: disabled, fault: failAffected,
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).DeleteResource },
			method:  http.MethodDelete, params: params("id", "res-1"), check: internalError},
		{name: "delete disabled resources, rows unknown", seed: disabled, fault: failAffected,
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).DeleteDisabledResources },
			method:  http.MethodPost, body: `{"ids":["res-1"]}`, check: internalError},
		{name: "remove middleware, rows unknown", seed: withMiddleware, fault: failAffected,
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).RemoveMiddleware },
			method:  http.MethodDelete, params: params("id", "res-1", "middlewareId", "mw-1"), check: internalError},
		{name: "remove external middleware, rows unknown", seed: withExternal, fault: failAffected,
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).RemoveExternalMiddleware },
			method:  http.MethodDelete, params: params("id", "res-1", "name", "ext@file"), check: internalError},
		{name: "remove service, rows unknown", seed: withService, fault: failAffected,
			handler: func(db *database.DB) http.HandlerFunc { return svcs(db).RemoveServiceFromResource },
			method:  http.MethodDelete, params: params("id", "res-1"), check: internalError},
		{name: "delete middleware, rows unknown", seed: middleware, fault: failAffected,
			handler: func(db *database.DB) http.HandlerFunc { return mws(db).DeleteMiddleware },
			method:  http.MethodDelete, params: params("id", "mw-1"), check: internalError},
		{name: "delete service, rows unknown", seed: service, fault: failAffected,
			handler: func(db *database.DB) http.HandlerFunc { return svcs(db).DeleteService },
			method:  http.MethodDelete, params: params("id", "svc-1"), check: internalError},

		// A row removed by another request between the check and the delete.
		{name: "delete resource already gone", seed: disabled, fault: ignoreWrite("DELETE", "resources"),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).DeleteResource },
			method:  http.MethodDelete, params: params("id", "res-1"), check: notFound},
		{name: "delete service already gone", seed: service, fault: ignoreWrite("DELETE", "services"),
			handler: func(db *database.DB) http.HandlerFunc { return svcs(db).DeleteService },
			method:  http.MethodDelete, params: params("id", "svc-1"), check: notFound},
		{name: "assign middlewares, a link that is not written is not reported", seed: withMiddleware,
			fault:   ignoreWrite("INSERT", "resource_middlewares"),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).AssignMultipleMiddlewares },
			method:  http.MethodPost, body: `{"middlewares":[{"middleware_id":"mw-1","priority":200}]}`, params: params("id", "res-1"),
			changes: true,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				t.Helper()
				body := wantStatus(t, rec, http.StatusOK)
				if assigned, _ := body["middlewares"].([]interface{}); len(assigned) != 0 {
					t.Errorf("reported as assigned: %v", assigned)
				}
			}},

		// A lookup that fails partway.
		{name: "assign middleware, the middleware lookup fails", seed: withMiddleware,
			fault:   breakRows("SELECT 1 FROM middlewares WHERE id", 0),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).AssignMiddleware },
			method:  http.MethodPost, body: `{"middleware_id":"mw-1","priority":200}`, params: params("id", "res-1"), check: internalError},
		{name: "assign middlewares, the middleware lookup fails", seed: withMiddleware,
			fault:   breakRows("SELECT 1 FROM middlewares WHERE id", 0),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).AssignMultipleMiddlewares },
			method:  http.MethodPost, body: `{"middlewares":[{"middleware_id":"mw-1","priority":200}]}`, params: params("id", "res-1"), check: internalError},
		{name: "assign service, the service lookup fails", seed: withService,
			fault:   breakRows("FROM services WHERE", 0),
			handler: func(db *database.DB) http.HandlerFunc { return svcs(db).AssignServiceToResource },
			method:  http.MethodPost, body: `{"service_id":"svc-1"}`, params: params("id", "res-1"), check: internalError},
		{name: "resource service, the service lookup fails", seed: withService,
			fault:   breakRows("SELECT name, type, config FROM services WHERE id", 0),
			handler: func(db *database.DB) http.HandlerFunc { return svcs(db).GetResourceService },
			method:  http.MethodGet, params: params("id", "res-1"), check: internalError},
		{name: "delete disabled resources, the status check stops partway", seed: disabled,
			fault:   breakRows("SELECT id, status, COALESCE(source_type, ''), COALESCE(pangolin_router_id, '') FROM resources WHERE id IN", 0),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).DeleteDisabledResources },
			method:  http.MethodPost, body: `{"ids":["res-1"]}`, check: internalError},
		{name: "delete disabled resources, a status row is unreadable", seed: disabled,
			fault:   nullRow("SELECT id, status, COALESCE(source_type, ''), COALESCE(pangolin_router_id, '') FROM resources WHERE id IN", 0),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).DeleteDisabledResources },
			method:  http.MethodPost, body: `{"ids":["res-1"]}`, check: internalError},
		{name: "delete disabled resources, the live gateways read stops partway", seed: disabled,
			fault:   breakRows("FROM resources WHERE status = 'active'", 0),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).DeleteDisabledResources },
			method:  http.MethodPost, body: `{"ids":["res-1"]}`, check: internalError},

		// Lists: a read that stops is an error, an unreadable row is left out.
		{name: "list middlewares, the read stops partway", seed: twoMiddlewares,
			fault:   breakRows("FROM middlewares ORDER BY name", 1),
			handler: func(db *database.DB) http.HandlerFunc { return mws(db).GetMiddlewares },
			method:  http.MethodGet, check: internalError},
		{name: "list middlewares, an unreadable row is left out", seed: twoMiddlewares,
			fault:   nullRow("FROM middlewares ORDER BY name", 0),
			handler: func(db *database.DB) http.HandlerFunc { return mws(db).GetMiddlewares },
			method:  http.MethodGet,
			check:   func(t *testing.T, rec *httptest.ResponseRecorder) { wantField(t, rec, "id", []string{"mw-2"}) }},
		{name: "list resources, the read stops partway", seed: twoResources,
			fault:   breakRows("FROM resources r", 1),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).GetResources },
			method:  http.MethodGet, check: internalError},
		{name: "list resources, an unreadable row is left out", seed: twoResources,
			fault:   nullRow("FROM resources r", 0),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).GetResources },
			method:  http.MethodGet,
			check:   func(t *testing.T, rec *httptest.ResponseRecorder) { wantField(t, rec, "id", []string{"res-2"}) }},
		{name: "list resources, external middlewares stop partway", seed: twoExternal,
			fault:   breakRows("FROM resource_external_middlewares ORDER BY", 1),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).GetResources },
			method:  http.MethodGet,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				wantField(t, rec, "external_middlewares", []string{"ext@file:100:file"})
			}},
		{name: "list resources, an unreadable external middleware is left out", seed: twoExternal,
			fault:   nullRow("FROM resource_external_middlewares ORDER BY", 0),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).GetResources },
			method:  http.MethodGet,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				wantField(t, rec, "external_middlewares", []string{"other@file:50:file"})
			}},
		{name: "external middlewares, the read stops partway", seed: twoExternal,
			fault:   breakRows("FROM resource_external_middlewares WHERE resource_id", 1),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).GetExternalMiddlewares },
			method:  http.MethodGet, params: params("id", "res-1"), check: internalError},
		{name: "external middlewares, an unreadable row is left out", seed: twoExternal,
			fault:   nullRow("FROM resource_external_middlewares WHERE resource_id", 0),
			handler: func(db *database.DB) http.HandlerFunc { return resources(db).GetExternalMiddlewares },
			method:  http.MethodGet, params: params("id", "res-1"),
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				wantField(t, rec, "middleware_name", []string{"other@file"})
			}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			tt.seed(t, db)
			faulty, faults := faultdb.Wrap(t, db)
			tt.fault(faults, t, db)
			before := snapshot(t, db)

			rec := call(t, tt.handler(faulty), tt.method, "/", tt.body, tt.params)

			tt.check(t, rec)
			if strings.Contains(rec.Body.String(), "injected") {
				t.Errorf("the response carries the driver's error: %s", rec.Body.String())
			}
			if after := snapshot(t, db); !tt.changes && after != before {
				t.Errorf("the data changed\nbefore:\n%safter:\n%s", before, after)
			}
		})
	}
}
