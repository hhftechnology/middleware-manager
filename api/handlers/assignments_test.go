package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// Attaching a middleware to a resource is the product's core operation, so
// every refusal it encodes is pinned here alongside the happy path.
func TestResourceHandler_AssignMiddleware(t *testing.T) {
	tests := []struct {
		name         string
		resourceID   string
		body         string
		wantStatus   int
		wantCode     string
		wantPriority float64
	}{
		{
			name:         "a priority the caller chose",
			resourceID:   "res-active",
			body:         `{"middleware_id":"mw-1","priority":50}`,
			wantStatus:   http.StatusOK,
			wantPriority: 50,
		},
		{
			name:         "no priority falls back to 200",
			resourceID:   "res-active",
			body:         `{"middleware_id":"mw-1"}`,
			wantStatus:   http.StatusOK,
			wantPriority: 200,
		},
		{
			name:         "a zero priority falls back to 200",
			resourceID:   "res-active",
			body:         `{"middleware_id":"mw-1","priority":0}`,
			wantStatus:   http.StatusOK,
			wantPriority: 200,
		},
		{
			name:         "a negative priority falls back to 200",
			resourceID:   "res-active",
			body:         `{"middleware_id":"mw-1","priority":-5}`,
			wantStatus:   http.StatusOK,
			wantPriority: 200,
		},
		{
			name:       "a body that is not json",
			resourceID: "res-active",
			body:       `{"middleware_id":`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "a body with no middleware id",
			resourceID: "res-active",
			body:       `{"priority":10}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "a resource that does not exist",
			resourceID: "res-missing",
			body:       `{"middleware_id":"mw-1"}`,
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "a middleware that does not exist",
			resourceID: "res-active",
			body:       `{"middleware_id":"mw-missing"}`,
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "a disabled resource",
			resourceID: "res-disabled",
			body:       `{"middleware_id":"mw-1"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "a resource id the allowlist refuses",
			resourceID: "res active",
			body:       `{"middleware_id":"mw-1"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewResourceHandler(db.DB)
			seedResource(t, db, "res-active", "active")
			seedResource(t, db, "res-disabled", "disabled")
			seedMiddleware(t, db, "mw-1", "headers")

			rec := call(t, handler.AssignMiddleware, http.MethodPost,
				"/api/resources/"+url.PathEscape(tt.resourceID)+"/middlewares", tt.body,
				params("id", tt.resourceID))

			if tt.wantStatus != http.StatusOK {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
				if count := countRows(t, db, "SELECT COUNT(*) FROM resource_middlewares"); count != 0 {
					t.Fatalf("a refused assignment left %d rows behind", count)
				}
				return
			}

			body := wantStatus(t, rec, http.StatusOK)
			if body["resource_id"] != tt.resourceID {
				t.Fatalf("expected resource_id %q, got %v", tt.resourceID, body["resource_id"])
			}
			if body["middleware_id"] != "mw-1" {
				t.Fatalf("expected middleware_id mw-1, got %v", body["middleware_id"])
			}
			if body["priority"] != tt.wantPriority {
				t.Fatalf("expected priority %v, got %v", tt.wantPriority, body["priority"])
			}

			var stored int
			if err := db.QueryRow(
				"SELECT priority FROM resource_middlewares WHERE resource_id = ? AND middleware_id = ?",
				tt.resourceID, "mw-1",
			).Scan(&stored); err != nil {
				t.Fatalf("the assignment was not stored: %v", err)
			}
			if float64(stored) != tt.wantPriority {
				t.Fatalf("expected the stored priority to be %v, got %d", tt.wantPriority, stored)
			}
		})
	}
}

// Assigning the same middleware twice must change its priority rather than
// add a second row, because the chain is keyed by the pair.
func TestResourceHandler_AssignMiddlewareReplacesTheExistingRow(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewResourceHandler(db.DB)
	seedResource(t, db, "res-1", "active")
	seedMiddleware(t, db, "mw-1", "headers")

	for _, priority := range []string{`{"middleware_id":"mw-1","priority":10}`, `{"middleware_id":"mw-1","priority":90}`} {
		rec := call(t, handler.AssignMiddleware, http.MethodPost,
			"/api/resources/res-1/middlewares", priority, params("id", "res-1"))
		wantStatus(t, rec, http.StatusOK)
	}

	if count := countRows(t, db, "SELECT COUNT(*) FROM resource_middlewares WHERE resource_id = 'res-1'"); count != 1 {
		t.Fatalf("expected one assignment row, got %d", count)
	}
	var stored int
	if err := db.QueryRow(
		"SELECT priority FROM resource_middlewares WHERE resource_id = 'res-1' AND middleware_id = 'mw-1'",
	).Scan(&stored); err != nil {
		t.Fatalf("the assignment was not stored: %v", err)
	}
	if stored != 90 {
		t.Fatalf("expected the second priority to win, got %d", stored)
	}
}

func TestResourceHandler_AssignMultipleMiddlewares(t *testing.T) {
	tests := []struct {
		name       string
		resourceID string
		body       string
		wantStatus int
		wantCode   string
		wantStored int
	}{
		{
			name:       "two middlewares at once",
			resourceID: "res-active",
			body:       `{"middlewares":[{"middleware_id":"mw-1","priority":10},{"middleware_id":"mw-2","priority":20}]}`,
			wantStatus: http.StatusOK,
			wantStored: 2,
		},
		{
			name:       "a middleware that does not exist is skipped, not fatal",
			resourceID: "res-active",
			body:       `{"middlewares":[{"middleware_id":"mw-1"},{"middleware_id":"mw-missing"}]}`,
			wantStatus: http.StatusOK,
			wantStored: 1,
		},
		{
			name:       "a body that is not json",
			resourceID: "res-active",
			body:       `{"middlewares":[`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "an empty list changes nothing",
			resourceID: "res-active",
			body:       `{"middlewares":[]}`,
			wantStatus: http.StatusOK,
			wantStored: 0,
		},
		{
			name:       "a resource that does not exist",
			resourceID: "res-missing",
			body:       `{"middlewares":[{"middleware_id":"mw-1"}]}`,
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "a disabled resource",
			resourceID: "res-disabled",
			body:       `{"middlewares":[{"middleware_id":"mw-1"}]}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "a resource id the allowlist refuses",
			resourceID: "res/active",
			body:       `{"middlewares":[{"middleware_id":"mw-1"}]}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewResourceHandler(db.DB)
			seedResource(t, db, "res-active", "active")
			seedResource(t, db, "res-disabled", "disabled")
			seedMiddleware(t, db, "mw-1", "headers")
			seedMiddleware(t, db, "mw-2", "basicAuth")

			rec := call(t, handler.AssignMultipleMiddlewares, http.MethodPost,
				"/api/resources/"+url.PathEscape(tt.resourceID)+"/middlewares/bulk", tt.body,
				params("id", tt.resourceID))

			if tt.wantStatus != http.StatusOK {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
				return
			}

			body := wantStatus(t, rec, http.StatusOK)
			assigned, ok := body["middlewares"].([]interface{})
			if !ok {
				t.Fatalf("expected a middlewares array, got %v", body["middlewares"])
			}
			if len(assigned) != tt.wantStored {
				t.Fatalf("expected %d middlewares reported, got %d", tt.wantStored, len(assigned))
			}
			if count := countRows(t, db,
				"SELECT COUNT(*) FROM resource_middlewares WHERE resource_id = ?", tt.resourceID); count != tt.wantStored {
				t.Fatalf("expected %d rows stored, got %d", tt.wantStored, count)
			}
		})
	}
}

// A bulk entry with no priority takes the same 200 default the single
// assignment takes, so the two routes cannot drift apart.
func TestResourceHandler_AssignMultipleMiddlewaresDefaultsThePriority(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewResourceHandler(db.DB)
	seedResource(t, db, "res-1", "active")
	seedMiddleware(t, db, "mw-1", "headers")

	rec := call(t, handler.AssignMultipleMiddlewares, http.MethodPost,
		"/api/resources/res-1/middlewares/bulk", `{"middlewares":[{"middleware_id":"mw-1"}]}`,
		params("id", "res-1"))
	wantStatus(t, rec, http.StatusOK)

	var stored int
	if err := db.QueryRow(
		"SELECT priority FROM resource_middlewares WHERE resource_id = 'res-1' AND middleware_id = 'mw-1'",
	).Scan(&stored); err != nil {
		t.Fatalf("the assignment was not stored: %v", err)
	}
	if stored != 200 {
		t.Fatalf("expected the default priority 200, got %d", stored)
	}
}

func TestResourceHandler_RemoveMiddleware(t *testing.T) {
	tests := []struct {
		name          string
		routeParams   pathParams
		wantStatus    int
		wantCode      string
		wantRemaining int
	}{
		{
			name:          "an assignment that exists",
			routeParams:   params("id", "res-1", "middlewareId", "mw-1"),
			wantStatus:    http.StatusOK,
			wantRemaining: 1,
		},
		{
			name:          "a pair with no assignment between them",
			routeParams:   params("id", "res-1", "middlewareId", "mw-unassigned"),
			wantStatus:    http.StatusNotFound,
			wantCode:      "not_found",
			wantRemaining: 2,
		},
		{
			name:          "a resource id the allowlist refuses",
			routeParams:   params("id", "res 1", "middlewareId", "mw-1"),
			wantStatus:    http.StatusBadRequest,
			wantCode:      "invalid_request",
			wantRemaining: 2,
		},
		{
			name:          "a middleware id the allowlist refuses",
			routeParams:   params("id", "res-1", "middlewareId", ".."),
			wantStatus:    http.StatusBadRequest,
			wantCode:      "invalid_request",
			wantRemaining: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewResourceHandler(db.DB)
			seedResource(t, db, "res-1", "active")
			seedMiddleware(t, db, "mw-1", "headers")
			seedMiddleware(t, db, "mw-2", "basicAuth")
			seedMiddleware(t, db, "mw-unassigned", "headers")
			testutil.MustExec(t, db,
				"INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1','mw-1',10)")
			testutil.MustExec(t, db,
				"INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1','mw-2',20)")

			rec := call(t, handler.RemoveMiddleware, http.MethodDelete,
				"/api/resources/res-1/middlewares/mw-1", "", tt.routeParams)

			if tt.wantStatus != http.StatusOK {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
			} else {
				body := wantStatus(t, rec, http.StatusOK)
				if _, ok := body["message"].(string); !ok {
					t.Fatalf("expected a message, got %v", body["message"])
				}
			}

			if count := countRows(t, db, "SELECT COUNT(*) FROM resource_middlewares"); count != tt.wantRemaining {
				t.Fatalf("expected %d assignments left, got %d", tt.wantRemaining, count)
			}
		})
	}
}

func TestResourceHandler_DeleteDisabledResources(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantStatus  int
		wantCode    string
		wantDeleted float64
		wantLeft    int
	}{
		{
			name:        "both disabled resources",
			body:        `{"ids":["res-off-1","res-off-2"]}`,
			wantStatus:  http.StatusOK,
			wantDeleted: 2,
			wantLeft:    1,
		},
		{
			name:        "an active resource in the list is left alone",
			body:        `{"ids":["res-off-1","res-on"]}`,
			wantStatus:  http.StatusOK,
			wantDeleted: 1,
			wantLeft:    2,
		},
		{
			name:       "only active resources",
			body:       `{"ids":["res-on"]}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
			wantLeft:   3,
		},
		{
			name:       "ids that match nothing",
			body:       `{"ids":["res-nowhere"]}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
			wantLeft:   3,
		},
		{
			name:       "an empty list",
			body:       `{"ids":[]}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
			wantLeft:   3,
		},
		{
			name:       "a body that is not json",
			body:       `{"ids":[`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
			wantLeft:   3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewResourceHandler(db.DB)
			seedResource(t, db, "res-off-1", "disabled")
			seedResource(t, db, "res-off-2", "disabled")
			seedResource(t, db, "res-on", "active")
			seedMiddleware(t, db, "mw-1", "headers")
			testutil.MustExec(t, db,
				"INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-off-1','mw-1',10)")

			rec := call(t, handler.DeleteDisabledResources, http.MethodPost,
				"/api/resources/disabled/delete", tt.body, nil)

			if tt.wantStatus != http.StatusOK {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
			} else {
				body := wantStatus(t, rec, http.StatusOK)
				if body["deleted"] != tt.wantDeleted {
					t.Fatalf("expected %v deleted, got %v", tt.wantDeleted, body["deleted"])
				}
				if _, ok := body["ids"].([]interface{}); !ok {
					t.Fatalf("expected the deleted ids, got %v", body["ids"])
				}
			}

			if count := countRows(t, db, "SELECT COUNT(*) FROM resources"); count != tt.wantLeft {
				t.Fatalf("expected %d resources left, got %d", tt.wantLeft, count)
			}
		})
	}
}

// Deleting a disabled resource must take its middleware assignments with it,
// or the chain rows outlive the resource they belong to.
func TestResourceHandler_DeleteDisabledResourcesClearsTheAssignments(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewResourceHandler(db.DB)
	seedResource(t, db, "res-off", "disabled")
	seedMiddleware(t, db, "mw-1", "headers")
	testutil.MustExec(t, db,
		"INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-off','mw-1',10)")

	rec := call(t, handler.DeleteDisabledResources, http.MethodPost,
		"/api/resources/disabled/delete", `{"ids":["res-off"]}`, nil)
	wantStatus(t, rec, http.StatusOK)

	if count := countRows(t, db, "SELECT COUNT(*) FROM resource_middlewares WHERE resource_id = 'res-off'"); count != 0 {
		t.Fatalf("expected the assignments to go with the resource, %d left", count)
	}
}

func TestServiceHandler_AssignServiceToResource(t *testing.T) {
	tests := []struct {
		name          string
		resourceID    string
		body          string
		wantStatus    int
		wantCode      string
		wantServiceID string
	}{
		{
			name:          "a service that exists",
			resourceID:    "res-active",
			body:          `{"service_id":"svc-1"}`,
			wantStatus:    http.StatusOK,
			wantServiceID: "svc-1",
		},
		{
			name:          "a service addressed without its provider suffix",
			resourceID:    "res-active",
			body:          `{"service_id":"websvc"}`,
			wantStatus:    http.StatusOK,
			wantServiceID: "websvc@file",
		},
		{
			name:       "a body that is not json",
			resourceID: "res-active",
			body:       `{"service_id":`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "a body with no service id",
			resourceID: "res-active",
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "a resource that does not exist",
			resourceID: "res-missing",
			body:       `{"service_id":"svc-1"}`,
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "a service that does not exist",
			resourceID: "res-active",
			body:       `{"service_id":"svc-missing"}`,
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "a disabled resource",
			resourceID: "res-disabled",
			body:       `{"service_id":"svc-1"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "a resource id the allowlist refuses",
			resourceID: "res active",
			body:       `{"service_id":"svc-1"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewServiceHandler(db.DB)
			seedResource(t, db, "res-active", "active")
			seedResource(t, db, "res-disabled", "disabled")
			seedService(t, db, "svc-1")
			seedService(t, db, "websvc@file")

			rec := call(t, handler.AssignServiceToResource, http.MethodPost,
				"/api/resources/"+url.PathEscape(tt.resourceID)+"/service", tt.body,
				params("id", tt.resourceID))

			if tt.wantStatus != http.StatusOK {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
				if count := countRows(t, db, "SELECT COUNT(*) FROM resource_services"); count != 0 {
					t.Fatalf("a refused assignment left %d rows behind", count)
				}
				return
			}

			body := wantStatus(t, rec, http.StatusOK)
			if body["resource_id"] != tt.resourceID {
				t.Fatalf("expected resource_id %q, got %v", tt.resourceID, body["resource_id"])
			}
			if body["service_id"] != tt.wantServiceID {
				t.Fatalf("expected service_id %q, got %v", tt.wantServiceID, body["service_id"])
			}

			var stored string
			if err := db.QueryRow(
				"SELECT service_id FROM resource_services WHERE resource_id = ?", tt.resourceID,
			).Scan(&stored); err != nil {
				t.Fatalf("the assignment was not stored: %v", err)
			}
			if stored != tt.wantServiceID {
				t.Fatalf("expected the stored service to be %q, got %q", tt.wantServiceID, stored)
			}
		})
	}
}

// A resource carries one service, so a second assignment replaces the first.
func TestServiceHandler_AssignServiceToResourceReplacesTheExistingRow(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewServiceHandler(db.DB)
	seedResource(t, db, "res-1", "active")
	seedService(t, db, "svc-1")
	seedService(t, db, "svc-2")

	for _, body := range []string{`{"service_id":"svc-1"}`, `{"service_id":"svc-2"}`} {
		rec := call(t, handler.AssignServiceToResource, http.MethodPost,
			"/api/resources/res-1/service", body, params("id", "res-1"))
		wantStatus(t, rec, http.StatusOK)
	}

	if count := countRows(t, db, "SELECT COUNT(*) FROM resource_services WHERE resource_id = 'res-1'"); count != 1 {
		t.Fatalf("expected one service assignment, got %d", count)
	}
	var stored string
	if err := db.QueryRow(
		"SELECT service_id FROM resource_services WHERE resource_id = 'res-1'",
	).Scan(&stored); err != nil {
		t.Fatalf("the assignment was not stored: %v", err)
	}
	if stored != "svc-2" {
		t.Fatalf("expected the second service to win, got %q", stored)
	}
}

func TestServiceHandler_RemoveServiceFromResource(t *testing.T) {
	tests := []struct {
		name          string
		resourceID    string
		wantStatus    int
		wantCode      string
		wantRemaining int
	}{
		{
			name:          "a resource with a service",
			resourceID:    "res-1",
			wantStatus:    http.StatusOK,
			wantRemaining: 0,
		},
		{
			name:          "a resource with no service",
			resourceID:    "res-2",
			wantStatus:    http.StatusNotFound,
			wantCode:      "not_found",
			wantRemaining: 1,
		},
		{
			name:          "a resource id the allowlist refuses",
			resourceID:    "res 1",
			wantStatus:    http.StatusBadRequest,
			wantCode:      "invalid_request",
			wantRemaining: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewServiceHandler(db.DB)
			seedResource(t, db, "res-1", "active")
			seedResource(t, db, "res-2", "active")
			seedService(t, db, "svc-1")
			testutil.MustExec(t, db,
				"INSERT INTO resource_services (resource_id, service_id) VALUES ('res-1','svc-1')")

			rec := call(t, handler.RemoveServiceFromResource, http.MethodDelete,
				"/api/resources/"+url.PathEscape(tt.resourceID)+"/service", "", params("id", tt.resourceID))

			if tt.wantStatus != http.StatusOK {
				wantError(t, rec, tt.wantStatus, tt.wantCode)
			} else {
				body := wantStatus(t, rec, http.StatusOK)
				if _, ok := body["message"].(string); !ok {
					t.Fatalf("expected a message, got %v", body["message"])
				}
			}

			if count := countRows(t, db, "SELECT COUNT(*) FROM resource_services"); count != tt.wantRemaining {
				t.Fatalf("expected %d assignments left, got %d", tt.wantRemaining, count)
			}
		})
	}
}

func TestServiceHandler_GetResourceService(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewServiceHandler(db.DB)
	seedResource(t, db, "res-1", "active")
	seedService(t, db, "svc-1")
	testutil.MustExec(t, db,
		"INSERT INTO resource_services (resource_id, service_id) VALUES ('res-1','svc-1')")

	rec := call(t, handler.GetResourceService, http.MethodGet,
		"/api/resources/res-1/service", "", params("id", "res-1"))

	body := wantStatus(t, rec, http.StatusOK)
	if body["resource_id"] != "res-1" {
		t.Fatalf("expected resource_id res-1, got %v", body["resource_id"])
	}
	service, ok := body["service"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected a service object, got %v", body["service"])
	}
	if service["id"] != "svc-1" || service["name"] != "svc-1" || service["type"] != "loadBalancer" {
		t.Fatalf("expected the stored service back, got %v", service)
	}
	config, ok := service["config"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected the configuration parsed into an object, got %v", service["config"])
	}
	if _, present := config["servers"]; !present {
		t.Fatalf("expected the servers list in the configuration, got %v", config)
	}
}

func TestServiceHandler_GetResourceServiceRefusals(t *testing.T) {
	tests := []struct {
		name       string
		resourceID string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "a resource with no service assigned",
			resourceID: "res-bare",
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "a resource id the allowlist refuses",
			resourceID: "res bare",
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			handler := NewServiceHandler(db.DB)
			seedResource(t, db, "res-bare", "active")

			rec := call(t, handler.GetResourceService, http.MethodGet,
				"/api/resources/"+url.PathEscape(tt.resourceID)+"/service", "", params("id", tt.resourceID))
			wantError(t, rec, tt.wantStatus, tt.wantCode)
		})
	}
}

// A service row whose stored configuration is not JSON must still answer, with
// an empty configuration rather than a 500.
func TestServiceHandler_GetResourceServiceSurvivesAnUnparsableConfig(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewServiceHandler(db.DB)
	seedResource(t, db, "res-1", "active")
	testutil.MustExec(t, db, `
		INSERT INTO services (id, name, type, config, status, source_type)
		VALUES ('svc-bad', 'svc-bad', 'loadBalancer', 'not json at all', 'active', 'manual')
	`)
	testutil.MustExec(t, db,
		"INSERT INTO resource_services (resource_id, service_id) VALUES ('res-1','svc-bad')")

	rec := call(t, handler.GetResourceService, http.MethodGet,
		"/api/resources/res-1/service", "", params("id", "res-1"))

	body := wantStatus(t, rec, http.StatusOK)
	service, ok := body["service"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected a service object, got %v", body["service"])
	}
	config, ok := service["config"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected an object for the configuration, got %v", service["config"])
	}
	if len(config) != 0 {
		t.Fatalf("expected an empty configuration, got %v", config)
	}
}

// A request that has ended writes nothing: its transaction is bound to it.
func TestWritesStopWithTheirRequest(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewServiceHandler(db.DB)
	seedResource(t, db, "res-1", "active")
	seedService(t, db, "svc-1")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		path    string
		body    string
		id      string
	}{
		{"a new service", handler.CreateService, "/api/services", `{"name":"late","type":"loadBalancer","config":{"servers":[{"url":"http://a:80"}]}}`, ""},
		{"a service assignment", handler.AssignServiceToResource, "/api/resources/res-1/service", `{"service_id":"svc-1"}`, "res-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			if tc.id != "" {
				req.SetPathValue("id", tc.id)
			}
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			if rec.Code < 500 {
				t.Errorf("status = %d, want a failure for an ended request", rec.Code)
			}
		})
	}
	if n := countRows(t, db, "SELECT COUNT(*) FROM services WHERE name = 'late'"); n != 0 {
		t.Errorf("services written after the request ended = %d, want 0", n)
	}
	if n := countRows(t, db, "SELECT COUNT(*) FROM resource_services WHERE resource_id = 'res-1'"); n != 0 {
		t.Errorf("assignments written after the request ended = %d, want 0", n)
	}
}
