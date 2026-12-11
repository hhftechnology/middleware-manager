package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// TestNewDataSourceHandler tests data source handler creation
func TestNewDataSourceHandler(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	if handler == nil {
		t.Fatal("NewDataSourceHandler() returned nil")
	}
	if handler.ConfigManager == nil {
		t.Error("handler.ConfigManager is nil")
	}
}

// TestDataSourceHandler_GetDataSources tests fetching all data sources
func TestDataSourceHandler_GetDataSources(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	c, rec := testutil.NewContext(t, http.MethodGet, "/api/datasource", nil)
	handler.GetDataSources(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	// Should have active_source and sources
	if response["active_source"] == nil {
		t.Error("expected active_source in response")
	}
	if response["sources"] == nil {
		t.Error("expected sources in response")
	}
}

// TestDataSourceHandler_GetActiveDataSource tests fetching active data source
func TestDataSourceHandler_GetActiveDataSource(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	c, rec := testutil.NewContext(t, http.MethodGet, "/api/datasource/active", nil)
	handler.GetActiveDataSource(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &response)

	if response["name"] == nil {
		t.Error("expected name in response")
	}
	if response["config"] == nil {
		t.Error("expected config in response")
	}
}

// TestDataSourceHandler_SetActiveDataSource tests setting active data source
func TestDataSourceHandler_SetActiveDataSource(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{
			name:       "switch to traefik",
			body:       `{"name": "traefik"}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "switch to pangolin",
			body:       `{"name": "pangolin"}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "invalid source",
			body:       `{"name": "invalid-source"}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing name",
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid JSON",
			body:       `{invalid}`,
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, rec := testutil.NewContext(t, http.MethodPut, "/api/datasource/active", bytes.NewBufferString(tt.body))
			handler.SetActiveDataSource(c)

			if rec.Code != tt.wantStatus {
				t.Errorf("expected %d, got %d: %s", tt.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestDataSourceHandler_SetActiveDataSource_Response tests response structure
func TestDataSourceHandler_SetActiveDataSource_Response(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	body := bytes.NewBufferString(`{"name": "traefik"}`)
	c, rec := testutil.NewContext(t, http.MethodPut, "/api/datasource/active", body)
	handler.SetActiveDataSource(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var response map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &response)

	if response["message"] == nil {
		t.Error("expected message in response")
	}
	if response["name"] != "traefik" {
		t.Errorf("expected name traefik, got %v", response["name"])
	}
	if response["refresh_needed"] == nil {
		t.Error("expected refresh_needed in response")
	}
}

// TestDataSourceHandler_UpdateDataSource tests updating a data source
func TestDataSourceHandler_UpdateDataSource(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	body := bytes.NewBufferString(`{
		"type": "traefik",
		"url": "http://new-traefik:8080",
		"skip_tls_verify": true
	}`)

	c, rec := testutil.NewContext(t, http.MethodPut, "/api/datasource/traefik", body)
	c.Params = gin.Params{{Key: "name", Value: "traefik"}}
	handler.UpdateDataSource(c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &response)

	if response["message"] == nil {
		t.Error("expected message in response")
	}
}

// TestDataSourceHandler_UpdateDataSource_EmptyName tests missing name parameter
func TestDataSourceHandler_UpdateDataSource_EmptyName(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	body := bytes.NewBufferString(`{"type": "traefik", "url": "http://localhost:8080"}`)
	c, rec := testutil.NewContext(t, http.MethodPut, "/api/datasource/", body)
	c.Params = gin.Params{{Key: "name", Value: ""}}
	handler.UpdateDataSource(c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestDataSourceHandler_UpdateDataSource_InvalidJSON tests invalid JSON body
func TestDataSourceHandler_UpdateDataSource_InvalidJSON(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	body := bytes.NewBufferString(`{invalid json}`)
	c, rec := testutil.NewContext(t, http.MethodPut, "/api/datasource/traefik", body)
	c.Params = gin.Params{{Key: "name", Value: "traefik"}}
	handler.UpdateDataSource(c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestDataSourceHandler_TestDataSourceConnection_EmptyName tests missing name
func TestDataSourceHandler_TestDataSourceConnection_EmptyName(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	c, rec := testutil.NewContext(t, http.MethodPost, "/api/datasource/test/", nil)
	c.Params = gin.Params{{Key: "name", Value: ""}}
	handler.TestDataSourceConnection(c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestDataSourceHandler_TestDataSourceConnection_NotFound tests non-existent source
func TestDataSourceHandler_TestDataSourceConnection_NotFound(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	c, rec := testutil.NewContext(t, http.MethodPost, "/api/datasource/test/nonexistent", nil)
	c.Params = gin.Params{{Key: "name", Value: "nonexistent"}}
	handler.TestDataSourceConnection(c)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// TestDataSourceHandler_TestDataSourceConnection covers the connection test.
// The body carries an explicit success flag in both directions, so a client
// can report the outcome from the payload rather than inferring it from
// transport state, and the handler delegates to the config manager so the test
// reaches the data source exactly the way real traffic does.
func TestDataSourceHandler_TestDataSourceConnection(t *testing.T) {
	gin.SetMode(gin.TestMode)

	reachable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"http":{}}`))
	}))
	defer reachable.Close()

	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer refusing.Close()

	unreachable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	unreachableURL := unreachable.URL
	unreachable.Close()

	tests := []struct {
		name        string
		sourceName  string
		body        map[string]interface{}
		wantStatus  int
		wantSuccess bool
	}{
		{
			name:        "reachable source",
			sourceName:  "pangolin",
			body:        map[string]interface{}{"type": "pangolin", "url": reachable.URL},
			wantStatus:  http.StatusOK,
			wantSuccess: true,
		},
		{
			name:        "source answering with an error status",
			sourceName:  "pangolin",
			body:        map[string]interface{}{"type": "pangolin", "url": refusing.URL},
			wantStatus:  http.StatusBadRequest,
			wantSuccess: false,
		},
		{
			name:        "unreachable source",
			sourceName:  "pangolin",
			body:        map[string]interface{}{"type": "pangolin", "url": unreachableURL},
			wantStatus:  http.StatusBadRequest,
			wantSuccess: false,
		},
		{
			name:        "unsupported type",
			sourceName:  "pangolin",
			body:        map[string]interface{}{"type": "nonsense", "url": reachable.URL},
			wantStatus:  http.StatusBadRequest,
			wantSuccess: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cm := testutil.NewTestConfigManager(t)
			handler := NewDataSourceHandler(cm)

			payload, err := json.Marshal(tt.body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			c, rec := testutil.NewContext(t, http.MethodPost, "/api/datasource/"+tt.sourceName+"/test", bytes.NewReader(payload))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Params = gin.Params{{Key: "name", Value: tt.sourceName}}

			handler.TestDataSourceConnection(c)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			var response map[string]interface{}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatalf("parse response %q: %v", rec.Body.String(), err)
			}
			got, ok := response["success"]
			if !ok {
				t.Fatalf("response %q carries no success flag", rec.Body.String())
			}
			if got != tt.wantSuccess {
				t.Errorf("success = %v, want %v (body %q)", got, tt.wantSuccess, rec.Body.String())
			}
			if response["name"] != tt.sourceName {
				t.Errorf("name = %v, want %q", response["name"], tt.sourceName)
			}
		})
	}
}

// TestDataSourceHandler_TestDataSourceConnectionUnknownName covers an empty
// body, which means "test the source already stored under this name".
func TestDataSourceHandler_TestDataSourceConnectionUnknownName(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm)

	c, rec := testutil.NewContext(t, http.MethodPost, "/api/datasource/absent/test", nil)
	c.Params = gin.Params{{Key: "name", Value: "absent"}}

	handler.TestDataSourceConnection(c)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}
