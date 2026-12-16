package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// The helpers below give every handler test the same five moves: seed a row,
// call one handler with the parameters the router would have bound, read the
// body, and assert either a success shape or the error envelope. Each handler
// test then says only what is particular to that handler.

// seedResource inserts a resource with the given id and status and returns the id.
func seedResource(t *testing.T, db *database.DB, id, status string) string {
	t.Helper()
	testutil.MustExec(t, db, `
		INSERT INTO resources (id, host, service_id, org_id, site_id, status, source_type)
		VALUES (?, ?, 'svc-1', 'org-1', 'site-1', ?, 'pangolin')
	`, id, id+".example.com", status)
	return id
}

// seedMiddleware inserts a middleware with an empty configuration and returns its id.
func seedMiddleware(t *testing.T, db *database.DB, id, middlewareType string) string {
	t.Helper()
	testutil.MustExec(t, db, `
		INSERT INTO middlewares (id, name, type, config) VALUES (?, ?, ?, '{}')
	`, id, id, middlewareType)
	return id
}

// seedService inserts a load-balancer service and returns its id.
func seedService(t *testing.T, db *database.DB, id string) string {
	t.Helper()
	testutil.MustExec(t, db, `
		INSERT INTO services (id, name, type, config, status, source_type)
		VALUES (?, ?, 'loadBalancer', '{"servers":[{"url":"http://10.0.0.1:80"}]}', 'active', 'manual')
	`, id, id)
	return id
}

// pathParam is one route parameter, as the router would bind it.
type pathParam struct {
	Key   string
	Value string
}

// pathParams is the set of route parameters a request carries.
type pathParams []pathParam

// setPathValues binds route parameters onto a request, which is what the
// server's router does before a handler runs.
func setPathValues(r *http.Request, ps pathParams) {
	for _, p := range ps {
		r.SetPathValue(p.Key, p.Value)
	}
}

// params builds the route parameters a handler reads, from key/value pairs.
func params(pairs ...string) pathParams {
	if len(pairs)%2 != 0 {
		panic("params needs an even number of arguments")
	}
	bound := make(pathParams, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		bound = append(bound, pathParam{Key: pairs[i], Value: pairs[i+1]})
	}
	return bound
}

// call runs one handler against a request built from the arguments. An empty
// body means no body at all, which is what a GET or DELETE route sends.
func call(t *testing.T, handler http.HandlerFunc, method, path, body string, routeParams pathParams) *httptest.ResponseRecorder {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	c, rec := testutil.NewRequest(t, method, path, reader)
	setPathValues(c, routeParams)
	if body != "" {
		c.Header.Set("Content-Type", "application/json")
	}
	handler(rec, c)
	return rec
}

// decodeJSON parses a response body as a JSON object.
func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()

	var decoded map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("response body is not a JSON object: %v (body %q)", err, rec.Body.String())
	}
	return decoded
}

// wantStatus fails unless the response carries the expected status code.
func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, status int) map[string]interface{} {
	t.Helper()

	if rec.Code != status {
		t.Fatalf("expected status %d, got %d (body %q)", status, rec.Code, rec.Body.String())
	}
	return decodeJSON(t, rec)
}

// wantError fails unless the response is the error envelope with this status
// and code. The envelope is the only shape a refusal may take, so every
// refusal in these tests is checked through here.
func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()

	body := wantStatus(t, rec, status)
	if body["code"] != code {
		t.Fatalf("expected code %q, got %v (body %q)", code, body["code"], rec.Body.String())
	}
	if gotStatus, ok := body["status"].(float64); !ok || int(gotStatus) != status {
		t.Fatalf("expected the envelope to carry status %d, got %v", status, body["status"])
	}
	message, ok := body["message"].(string)
	if !ok || message == "" {
		t.Fatalf("expected the envelope to carry a message, got %v", body["message"])
	}
	if _, present := body["details"]; present {
		t.Fatalf("the envelope must not carry details: %q", rec.Body.String())
	}
}

// countRows returns the number of rows a counting query reports.
func countRows(t *testing.T, db *database.DB, query string, args ...interface{}) int {
	t.Helper()

	var count int
	if err := db.QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("count query failed: %v", err)
	}
	return count
}
