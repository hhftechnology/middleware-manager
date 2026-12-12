package handlers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// TestHandlersAnswerADatabaseFailure runs every handler that reads or writes
// the database against one that can no longer be reached. Each must answer
// with the internal error envelope, and none may pass the driver's text to
// the caller, whichever query in the handler is the first to fail.
func TestHandlersAnswerADatabaseFailure(t *testing.T) {
	db := testutil.NewTempDB(t)
	cm := testutil.NewTestConfigManager(t)
	if err := db.Close(); err != nil {
		t.Fatalf("closing the database: %v", err)
	}

	middlewares := NewMiddlewareHandler(db.DB)
	svcs := NewServiceHandler(db.DB)
	resources := NewResourceHandler(db.DB)
	config := NewConfigHandler(db.DB)
	security := NewSecurityHandler(db.DB, cm)
	mtls := NewMTLSHandler(db.DB)
	// Nothing is written: the database fails before any certificate file.
	mtls.CertGenerator.SetCertsRoot("/etc/traefik/certs")

	const (
		middlewareBody = `{"name":"m","type":"headers","config":{"customRequestHeaders":{"X-Test":"1"}}}`
		serviceBody    = `{"name":"s","type":"loadBalancer","config":{"servers":[{"url":"http://10.0.0.1:80"}]}}`
	)

	tests := []struct {
		name    string
		handler gin.HandlerFunc
		method  string
		body    string
		params  gin.Params
		path    string // empty means "/"
	}{
		{"list middlewares", middlewares.GetMiddlewares, http.MethodGet, "", nil, ""},
		{"list middlewares, one page", middlewares.GetMiddlewares, http.MethodGet, "", nil, "/?page=1"},
		{"list services, one page", svcs.GetServices, http.MethodGet, "", nil, "/?page=1"},
		{"list resources, one page", resources.GetResources, http.MethodGet, "", nil, "/?page=1"},
		{"create middleware", middlewares.CreateMiddleware, http.MethodPost, middlewareBody, nil, ""},
		{"get middleware", middlewares.GetMiddleware, http.MethodGet, "", params("id", "mw-1"), ""},
		{"update middleware", middlewares.UpdateMiddleware, http.MethodPut, middlewareBody, params("id", "mw-1"), ""},
		{"delete middleware", middlewares.DeleteMiddleware, http.MethodDelete, "", params("id", "mw-1"), ""},

		{"list services", svcs.GetServices, http.MethodGet, "", nil, ""},
		{"create service", svcs.CreateService, http.MethodPost, serviceBody, nil, ""},
		{"get service", svcs.GetService, http.MethodGet, "", params("id", "svc-1"), ""},
		{"update service", svcs.UpdateService, http.MethodPut, serviceBody, params("id", "svc-1"), ""},
		{"delete service", svcs.DeleteService, http.MethodDelete, "", params("id", "svc-1"), ""},
		{"get resource service", svcs.GetResourceService, http.MethodGet, "", params("id", "res-1"), ""},
		{"assign service", svcs.AssignServiceToResource, http.MethodPost, `{"service_id":"svc-1"}`, params("id", "res-1"), ""},
		{"remove service", svcs.RemoveServiceFromResource, http.MethodDelete, "", params("id", "res-1"), ""},

		{"list resources", resources.GetResources, http.MethodGet, "", nil, ""},
		{"get resource", resources.GetResource, http.MethodGet, "", params("id", "res-1"), ""},
		{"delete resource", resources.DeleteResource, http.MethodDelete, "", params("id", "res-1"), ""},
		{"delete disabled resources", resources.DeleteDisabledResources, http.MethodPost, `{"ids":["res-1"]}`, nil, ""},
		{"assign middleware", resources.AssignMiddleware, http.MethodPost, `{"middleware_id":"mw-1","priority":100}`, params("id", "res-1"), ""},
		{"assign middlewares", resources.AssignMultipleMiddlewares, http.MethodPost, `{"middlewares":[{"middleware_id":"mw-1","priority":100}]}`, params("id", "res-1"), ""},
		{"remove middleware", resources.RemoveMiddleware, http.MethodDelete, "", params("id", "res-1", "middlewareId", "mw-1"), ""},
		{"list external middlewares", resources.GetExternalMiddlewares, http.MethodGet, "", params("id", "res-1"), ""},
		{"assign external middleware", resources.AssignExternalMiddleware, http.MethodPost, `{"middleware_name":"ext@file","priority":100}`, params("id", "res-1"), ""},
		{"remove external middleware", resources.RemoveExternalMiddleware, http.MethodDelete, "", params("id", "res-1", "name", "ext@file"), ""},

		{"update http config", config.UpdateHTTPConfig, http.MethodPut, `{"entrypoints":"websecure"}`, params("id", "res-1"), ""},
		{"update router priority", config.UpdateRouterPriority, http.MethodPut, `{"router_priority":200}`, params("id", "res-1"), ""},

		{"security config", security.GetConfig, http.MethodGet, "", nil, ""},
		{"resource tls hardening", security.UpdateResourceTLSHardening, http.MethodPut, `{"tls_hardening_enabled":true}`, params("id", "res-1"), ""},

		{"mtls config", mtls.GetConfig, http.MethodGet, "", nil, ""},
		{"disable mtls", mtls.DisableMTLS, http.MethodPut, "", nil, ""},
		{"delete ca", mtls.DeleteCA, http.MethodDelete, "", nil, ""},
		{"list clients", mtls.GetClients, http.MethodGet, "", nil, ""},
		{"create ca", mtls.CreateCA, http.MethodPost, `{"common_name":"Test CA","validity_days":1}`, nil, ""},
		{"create client", mtls.CreateClient, http.MethodPost, `{"name":"laptop","p12_password":"secret","validity_days":1}`, nil, ""},
		{"update certificates path", mtls.UpdateCertsBasePath, http.MethodPut, `{"certs_base_path":"/etc/traefik/certs/next"}`, nil, ""},
		{"update mtls middleware", mtls.UpdateMiddlewareConfig, http.MethodPut, `{"rules":"*.example.com"}`, nil, ""},

		{"update secure headers", security.UpdateSecureHeadersConfig, http.MethodPut, `{"x_frame_options":"DENY"}`, nil, ""},
		{"resource secure headers", security.UpdateResourceSecureHeaders, http.MethodPut, `{"enabled":false}`, params("id", "res-1"), ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.path
			if path == "" {
				path = "/"
			}
			rec := call(t, tt.handler, tt.method, path, tt.body, tt.params)
			wantError(t, rec, http.StatusInternalServerError, "internal_error")
			if strings.Contains(rec.Body.String(), "database is closed") {
				t.Errorf("the response carries the driver's error: %q", rec.Body.String())
			}
		})
	}
}

// TestHandlersReleaseTheirTransaction covers the refusals a handler can only
// reach after it has begun a transaction: the row to delete or unassign is not
// there. Such a refusal used to return with the transaction still open, which
// kept its connection, and the write lock SQLite gave it, until the process
// stopped, so every later write waited out the busy timeout and failed.
func TestHandlersReleaseTheirTransaction(t *testing.T) {
	db := testutil.NewTempDB(t)
	seedResource(t, db, "res-1", "active")
	seedMiddleware(t, db, "mw-1", "headers")
	seedService(t, db, "svc-1")

	middlewares := NewMiddlewareHandler(db.DB)
	svcs := NewServiceHandler(db.DB)
	resources := NewResourceHandler(db.DB)

	tests := []struct {
		name    string
		handler gin.HandlerFunc
		method  string
		body    string
		params  gin.Params
		status  int
		code    string
	}{
		{"delete an unknown middleware", middlewares.DeleteMiddleware, http.MethodDelete, "", params("id", "mw-missing"), http.StatusNotFound, "not_found"},
		{"delete an unknown resource", resources.DeleteResource, http.MethodDelete, "", params("id", "res-missing"), http.StatusNotFound, "not_found"},
		{"delete resources none of which is disabled", resources.DeleteDisabledResources, http.MethodPost, `{"ids":["res-1"]}`, nil, http.StatusBadRequest, "invalid_request"},
		{"remove a middleware that is not assigned", resources.RemoveMiddleware, http.MethodDelete, "", params("id", "res-1", "middlewareId", "mw-1"), http.StatusNotFound, "not_found"},
		{"remove an external middleware that is not assigned", resources.RemoveExternalMiddleware, http.MethodDelete, "", params("id", "res-1", "name", "ext@file"), http.StatusNotFound, "not_found"},
		{"remove a service that is not assigned", svcs.RemoveServiceFromResource, http.MethodDelete, "", params("id", "res-1"), http.StatusNotFound, "not_found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, call(t, tt.handler, tt.method, "/", tt.body, tt.params), tt.status, tt.code)
			if inUse := db.Stats().InUse; inUse != 0 {
				t.Fatalf("connections still in use after the refusal = %d, want 0", inUse)
			}
		})
	}
}
