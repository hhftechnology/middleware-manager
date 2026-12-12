package handlers

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

func TestMiddlewareHandlerCreateAndGet(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	body := bytes.NewBufferString(`{"name":"test-mw","type":"headers","config":{"customRequestHeaders":{"X-Test":"1"}}}`)
	c, rec := testutil.NewContext(t, http.MethodPost, "/api/middlewares", body)
	handler.CreateMiddleware(c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}

	var created map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("failed to parse create response: %v", err)
	}

	id, ok := created["id"].(string)
	if !ok || id == "" {
		t.Fatalf("expected generated id, got %v", created["id"])
	}

	cGet, recGet := testutil.NewContext(t, http.MethodGet, "/api/middlewares/"+id, nil)
	cGet.Params = gin.Params{{Key: "id", Value: id}}
	handler.GetMiddleware(cGet)

	if recGet.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recGet.Code)
	}

	var fetched map[string]interface{}
	if err := json.Unmarshal(recGet.Body.Bytes(), &fetched); err != nil {
		t.Fatalf("failed to parse get response: %v", err)
	}
	if fetched["name"] != "test-mw" {
		t.Fatalf("expected middleware name to match, got %v", fetched["name"])
	}
}

func TestDataSourceHandlerGetAndSetActive(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)

	// Initial active should be pangolin
	cActive, recActive := testutil.NewContext(t, http.MethodGet, "/api/datasource/active", nil)
	handler.GetActiveDataSource(cActive)
	if recActive.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recActive.Code)
	}

	// Switch to traefik
	cSet, recSet := testutil.NewContext(t, http.MethodPut, "/api/datasource/active", bytes.NewBufferString(`{"name":"traefik"}`))
	handler.SetActiveDataSource(cSet)
	if recSet.Code != http.StatusOK {
		t.Fatalf("expected 200 from SetActiveDataSource, got %d", recSet.Code)
	}

	cActive2, recActive2 := testutil.NewContext(t, http.MethodGet, "/api/datasource/active", nil)
	handler.GetActiveDataSource(cActive2)
	if recActive2.Code != http.StatusOK {
		t.Fatalf("expected 200 on second active, got %d", recActive2.Code)
	}

	var activeResp map[string]interface{}
	if err := json.Unmarshal(recActive2.Body.Bytes(), &activeResp); err != nil {
		t.Fatalf("failed to parse active response: %v", err)
	}
	if activeResp["name"] != "traefik" {
		t.Fatalf("expected active source traefik, got %v", activeResp["name"])
	}
}

// TestHandlersRefuseWhatTheyCannotDo runs each handler against a request it
// must turn down: an id or a query value the allowlists refuse, a body that is
// not what the handler takes, a row that is not there, or a row that is still
// in use. Every refusal must be the error envelope with the right status and
// code, and none may change anything.
func TestHandlersRefuseWhatTheyCannotDo(t *testing.T) {
	const (
		middlewareBody = `{"name":"m","type":"headers","config":{}}`
		serviceBody    = `{"name":"s","type":"loadBalancer","config":{"servers":[]}}`
	)

	tests := []struct {
		name    string
		handler func(db *sql.DB) gin.HandlerFunc
		method  string
		path    string
		body    string
		params  gin.Params
		status  int
		code    string
	}{
		{"middlewares, a page that is not a number", func(db *sql.DB) gin.HandlerFunc { return NewMiddlewareHandler(db).GetMiddlewares }, http.MethodGet, "/?page=first", "", nil, http.StatusBadRequest, "invalid_request"},
		{"update middleware, a refused id", func(db *sql.DB) gin.HandlerFunc { return NewMiddlewareHandler(db).UpdateMiddleware }, http.MethodPut, "/", middlewareBody, params("id", "mw one"), http.StatusBadRequest, "invalid_request"},
		{"update middleware, a body that is not json", func(db *sql.DB) gin.HandlerFunc { return NewMiddlewareHandler(db).UpdateMiddleware }, http.MethodPut, "/", `{"broken`, params("id", "mw-free"), http.StatusBadRequest, "invalid_request"},
		{"update middleware, an unknown type", func(db *sql.DB) gin.HandlerFunc { return NewMiddlewareHandler(db).UpdateMiddleware }, http.MethodPut, "/", `{"name":"m","type":"teleport","config":{}}`, params("id", "mw-free"), http.StatusBadRequest, "invalid_request"},
		{"update middleware, one that is not there", func(db *sql.DB) gin.HandlerFunc { return NewMiddlewareHandler(db).UpdateMiddleware }, http.MethodPut, "/", middlewareBody, params("id", "mw-missing"), http.StatusNotFound, "not_found"},
		{"delete middleware, a refused id", func(db *sql.DB) gin.HandlerFunc { return NewMiddlewareHandler(db).DeleteMiddleware }, http.MethodDelete, "/", "", params("id", "mw one"), http.StatusBadRequest, "invalid_request"},
		{"delete middleware, one still in use", func(db *sql.DB) gin.HandlerFunc { return NewMiddlewareHandler(db).DeleteMiddleware }, http.MethodDelete, "/", "", params("id", "mw-used"), http.StatusConflict, "conflict"},

		{"services, a page that is not a number", func(db *sql.DB) gin.HandlerFunc { return NewServiceHandler(db).GetServices }, http.MethodGet, "/?page=first", "", nil, http.StatusBadRequest, "invalid_request"},
		{"services, an unknown status", func(db *sql.DB) gin.HandlerFunc { return NewServiceHandler(db).GetServices }, http.MethodGet, "/?status=sleeping", "", nil, http.StatusBadRequest, "invalid_request"},
		{"get service, a refused id", func(db *sql.DB) gin.HandlerFunc { return NewServiceHandler(db).GetService }, http.MethodGet, "/", "", params("id", "svc one"), http.StatusBadRequest, "invalid_request"},
		{"update service, a refused id", func(db *sql.DB) gin.HandlerFunc { return NewServiceHandler(db).UpdateService }, http.MethodPut, "/", serviceBody, params("id", "svc one"), http.StatusBadRequest, "invalid_request"},
		{"update service, a body that is not json", func(db *sql.DB) gin.HandlerFunc { return NewServiceHandler(db).UpdateService }, http.MethodPut, "/", `{"broken`, params("id", "svc-free"), http.StatusBadRequest, "invalid_request"},
		{"update service, an unknown type", func(db *sql.DB) gin.HandlerFunc { return NewServiceHandler(db).UpdateService }, http.MethodPut, "/", `{"name":"s","type":"teleport","config":{}}`, params("id", "svc-free"), http.StatusBadRequest, "invalid_request"},
		{"update service, one that is not there", func(db *sql.DB) gin.HandlerFunc { return NewServiceHandler(db).UpdateService }, http.MethodPut, "/", serviceBody, params("id", "svc-missing"), http.StatusNotFound, "not_found"},
		{"delete service, a refused id", func(db *sql.DB) gin.HandlerFunc { return NewServiceHandler(db).DeleteService }, http.MethodDelete, "/", "", params("id", "svc one"), http.StatusBadRequest, "invalid_request"},
		{"delete service, one still in use", func(db *sql.DB) gin.HandlerFunc { return NewServiceHandler(db).DeleteService }, http.MethodDelete, "/", "", params("id", "svc-used"), http.StatusConflict, "conflict"},

		{"resources, a page that is not a number", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).GetResources }, http.MethodGet, "/?page=first", "", nil, http.StatusBadRequest, "invalid_request"},
		{"resources, an unknown source", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).GetResources }, http.MethodGet, "/?source_type=docker", "", nil, http.StatusBadRequest, "invalid_request"},
		{"resources, an unknown status", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).GetResources }, http.MethodGet, "/?status=sleeping", "", nil, http.StatusBadRequest, "invalid_request"},
		{"delete resource, a refused id", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).DeleteResource }, http.MethodDelete, "/", "", params("id", "res one"), http.StatusBadRequest, "invalid_request"},
		{"delete resource, one still active", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).DeleteResource }, http.MethodDelete, "/", "", params("id", "res-1"), http.StatusBadRequest, "invalid_request"},
		{"assign external middleware, a refused id", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).AssignExternalMiddleware }, http.MethodPost, "/", `{"middleware_name":"ext@file"}`, params("id", "res one"), http.StatusBadRequest, "invalid_request"},
		{"assign external middleware, a blank name", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).AssignExternalMiddleware }, http.MethodPost, "/", `{"middleware_name":"   "}`, params("id", "res-1"), http.StatusBadRequest, "invalid_request"},
		{"assign external middleware, a resource that is not there", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).AssignExternalMiddleware }, http.MethodPost, "/", `{"middleware_name":"ext@file"}`, params("id", "res-missing"), http.StatusNotFound, "not_found"},
		{"remove external middleware, a refused id", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).RemoveExternalMiddleware }, http.MethodDelete, "/", "", params("id", "res one", "name", "ext@file"), http.StatusBadRequest, "invalid_request"},
		{"remove external middleware, a refused name", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).RemoveExternalMiddleware }, http.MethodDelete, "/", "", params("id", "res-1", "name", "ext file"), http.StatusBadRequest, "invalid_request"},
		{"external middlewares, a refused id", func(db *sql.DB) gin.HandlerFunc { return NewResourceHandler(db).GetExternalMiddlewares }, http.MethodGet, "/", "", params("id", "res one"), http.StatusBadRequest, "invalid_request"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			seedResource(t, db, "res-1", "active")
			seedMiddleware(t, db, "mw-used", "headers")
			seedMiddleware(t, db, "mw-free", "headers")
			seedService(t, db, "svc-used")
			seedService(t, db, "svc-free")
			testutil.MustExec(t, db, `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('res-1', 'mw-used', 100)`)
			testutil.MustExec(t, db, `INSERT INTO resource_services (resource_id, service_id) VALUES ('res-1', 'svc-used')`)
			before := snapshot(t, db)

			wantError(t, call(t, tt.handler(db.DB), tt.method, tt.path, tt.body, tt.params), tt.status, tt.code)

			if after := snapshot(t, db); after != before {
				t.Errorf("a refusal changed the data\nbefore:\n%safter:\n%s", before, after)
			}
		})
	}
}

// TestHandlersReadAConfigThatIsNotJSON pins that a stored configuration that
// does not parse is shown as empty, in the list and on its own, rather than
// failing the read or hiding the row.
func TestHandlersReadAConfigThatIsNotJSON(t *testing.T) {
	db := testutil.NewTempDB(t)
	testutil.MustExec(t, db, `INSERT INTO middlewares (id, name, type, config) VALUES ('mw-1', 'mw-1', 'headers', 'not json')`)
	testutil.MustExec(t, db, `INSERT INTO services (id, name, type, config, status, source_type) VALUES ('svc-1', 'svc-1', 'loadBalancer', 'not json', 'active', 'manual')`)
	middlewares := NewMiddlewareHandler(db.DB)
	services := NewServiceHandler(db.DB)

	reads := []struct {
		name    string
		handler gin.HandlerFunc
		params  gin.Params
		list    bool
	}{
		{"middleware list", middlewares.GetMiddlewares, nil, true},
		{"one middleware", middlewares.GetMiddleware, params("id", "mw-1"), false},
		{"service list", services.GetServices, nil, true},
		{"one service", services.GetService, params("id", "svc-1"), false},
	}
	for _, tt := range reads {
		t.Run(tt.name, func(t *testing.T) {
			rec := call(t, tt.handler, http.MethodGet, "/", "", tt.params)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
			}
			var row map[string]interface{}
			if tt.list {
				var rows []map[string]interface{}
				if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil || len(rows) != 1 {
					t.Fatalf("list = %s, want one row", rec.Body.String())
				}
				row = rows[0]
			} else {
				row = decodeJSON(t, rec)
			}
			if config, ok := row["config"].(map[string]interface{}); !ok || len(config) != 0 {
				t.Errorf("config = %v, want an empty object", row["config"])
			}
		})
	}
}
