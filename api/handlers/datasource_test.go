package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
	"github.com/hhftechnology/middleware-manager/models"
)

// TestNewDataSourceHandler tests data source handler creation
func TestNewDataSourceHandler(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)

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
	handler := NewDataSourceHandler(cm, true)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/datasource", nil)
	handler.GetDataSources(rec, c)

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
	handler := NewDataSourceHandler(cm, true)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/datasource/active", nil)
	handler.GetActiveDataSource(rec, c)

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
	handler := NewDataSourceHandler(cm, true)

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
			c, rec := testutil.NewRequest(t, http.MethodPut, "/api/datasource/active", bytes.NewBufferString(tt.body))
			handler.SetActiveDataSource(rec, c)

			if rec.Code != tt.wantStatus {
				t.Errorf("expected %d, got %d: %s", tt.wantStatus, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestDataSourceHandler_SetActiveDataSource_Response tests response structure
func TestDataSourceHandler_SetActiveDataSource_Response(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)

	body := bytes.NewBufferString(`{"name": "traefik"}`)
	c, rec := testutil.NewRequest(t, http.MethodPut, "/api/datasource/active", body)
	handler.SetActiveDataSource(rec, c)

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
	handler := NewDataSourceHandler(cm, true)

	body := bytes.NewBufferString(`{
		"type": "traefik",
		"url": "http://new-traefik:8080",
		"skip_tls_verify": true
	}`)

	c, rec := testutil.NewRequest(t, http.MethodPut, "/api/datasource/traefik", body)
	c.SetPathValue("name", "traefik")
	handler.UpdateDataSource(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var response map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &response)

	if response["message"] == nil {
		t.Error("expected message in response")
	}
}

// TestDataSourceHandler_UpdateDataSource_EmptyName covers a request that
// addresses no data source. The set of data sources is closed, so an empty
// name and an unknown one get the same answer: there is nothing there.
func TestDataSourceHandler_UpdateDataSource_EmptyName(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)

	body := bytes.NewBufferString(`{"type": "traefik", "url": "http://localhost:8080"}`)
	c, rec := testutil.NewRequest(t, http.MethodPut, "/api/datasource/", body)
	c.SetPathValue("name", "")
	handler.UpdateDataSource(rec, c)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// TestDataSourceHandler_UpdateDataSource_InvalidJSON tests invalid JSON body
func TestDataSourceHandler_UpdateDataSource_InvalidJSON(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)

	body := bytes.NewBufferString(`{invalid json}`)
	c, rec := testutil.NewRequest(t, http.MethodPut, "/api/datasource/traefik", body)
	c.SetPathValue("name", "traefik")
	handler.UpdateDataSource(rec, c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestDataSourceHandler_TestDataSourceConnection_EmptyName covers the same
// closed set on the connection test.
func TestDataSourceHandler_TestDataSourceConnection_EmptyName(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/datasource/test/", nil)
	c.SetPathValue("name", "")
	handler.TestDataSourceConnection(rec, c)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// TestDataSourceHandler_TestDataSourceConnection_NotFound tests non-existent source
func TestDataSourceHandler_TestDataSourceConnection_NotFound(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/datasource/test/nonexistent", nil)
	c.SetPathValue("name", "nonexistent")
	handler.TestDataSourceConnection(rec, c)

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
		// wantCode is the shared envelope's code on a failed test.
		wantCode string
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
			wantStatus:  http.StatusBadGateway,
			wantCode:    "upstream_unavailable",
			wantSuccess: false,
		},
		{
			name:        "unreachable source",
			sourceName:  "pangolin",
			body:        map[string]interface{}{"type": "pangolin", "url": unreachableURL},
			wantStatus:  http.StatusBadGateway,
			wantCode:    "upstream_unavailable",
			wantSuccess: false,
		},
		{
			name:        "unsupported type",
			sourceName:  "pangolin",
			body:        map[string]interface{}{"type": "nonsense", "url": reachable.URL},
			wantStatus:  http.StatusBadRequest,
			wantCode:    "invalid_request",
			wantSuccess: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cm := testutil.NewTestConfigManager(t)
			handler := NewDataSourceHandler(cm, true)

			payload, err := json.Marshal(tt.body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			c, rec := testutil.NewRequest(t, http.MethodPost, "/api/datasource/"+tt.sourceName+"/test", bytes.NewReader(payload))
			c.Header.Set("Content-Type", "application/json")
			c.SetPathValue("name", tt.sourceName)
			c = c.WithContext(apierrors.WithRequestID(c.Context(), "req-datasource-test"))

			handler.TestDataSourceConnection(rec, c)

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
			if tt.wantCode != "" {
				// A failure is the shared error envelope, with the earlier
				// fields beside it.
				if response["code"] != tt.wantCode || response["status"] != float64(tt.wantStatus) ||
					response["request_id"] != "req-datasource-test" || response["message"] == "" ||
					response["message"] != response["error"] {
					t.Errorf("failure body = %s, want the error envelope with code %s", rec.Body.String(), tt.wantCode)
				}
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

	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/datasource/absent/test", nil)
	c.SetPathValue("name", "absent")

	handler.TestDataSourceConnection(rec, c)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusNotFound, rec.Body.String())
	}
}

// TestDataSourceHandler_RefusesLocalTargets covers the guard on an address
// this service has been asked to call. The API is unauthenticated, so a URL in
// a request body is attacker-controllable, and a request issued to it comes
// from inside the network this service runs in.
func TestDataSourceHandler_RefusesLocalTargets(t *testing.T) {

	refused := []struct{ name, url string }{
		{"loopback", "http://127.0.0.1:8080"},
		{"localhost", "http://localhost:8080"},
		{"cloud metadata", "http://169.254.169.254/latest/meta-data/iam/security-credentials/"},
		{"a file url", "file:///etc/passwd"},
		{"credentials in the url", "http://admin:hunter2@traefik.example.com:8080"},
	}

	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			cm := testutil.NewTestConfigManager(t)
			handler := NewDataSourceHandler(cm, false)

			before, err := cm.GetDataSource("traefik")
			if err != nil {
				t.Fatalf("read the stored data source: %v", err)
			}

			body, _ := json.Marshal(map[string]interface{}{"type": "traefik", "url": tc.url})
			c, rec := testutil.NewRequest(t, http.MethodPut, "/api/datasource/traefik", bytes.NewReader(body))
			c.SetPathValue("name", "traefik")
			handler.UpdateDataSource(rec, c)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("UpdateDataSource with %s = %d, want 400: %s", tc.url, rec.Code, rec.Body.String())
			}
			if rec.Body.Len() > 0 && bytes.Contains(rec.Body.Bytes(), []byte("169.254")) {
				t.Errorf("the refusal repeats the address back: %s", rec.Body.String())
			}

			after, err := cm.GetDataSource("traefik")
			if err != nil {
				t.Fatalf("read the stored data source: %v", err)
			}
			if after.URL != before.URL {
				t.Errorf("the refused address was stored anyway: %q", after.URL)
			}

			// The test endpoint refuses the same address without calling it.
			cTest, recTest := testutil.NewRequest(t, http.MethodPost, "/api/datasource/traefik/test", bytes.NewReader(body))
			cTest.SetPathValue("name", "traefik")
			handler.TestDataSourceConnection(recTest, cTest)
			if recTest.Code != http.StatusBadRequest {
				t.Fatalf("TestDataSourceConnection with %s = %d, want 400: %s", tc.url, recTest.Code, recTest.Body.String())
			}
			var testBody map[string]interface{}
			if err := json.Unmarshal(recTest.Body.Bytes(), &testBody); err != nil {
				t.Fatalf("parse the test response: %v", err)
			}
			if testBody["success"] != false {
				t.Errorf("success = %v, want false", testBody["success"])
			}
		})
	}
}

// TestDataSourceHandler_AllowsLocalTargetsWhenConfigured covers the opt-in a
// deployment on the host network needs.
func TestDataSourceHandler_AllowsLocalTargetsWhenConfigured(t *testing.T) {

	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)

	body, _ := json.Marshal(map[string]interface{}{"type": "traefik", "url": "http://127.0.0.1:8080"})
	c, rec := testutil.NewRequest(t, http.MethodPut, "/api/datasource/traefik", bytes.NewReader(body))
	c.SetPathValue("name", "traefik")
	handler.UpdateDataSource(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("UpdateDataSource = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	stored, err := cm.GetDataSource("traefik")
	if err != nil {
		t.Fatalf("read the stored data source: %v", err)
	}
	if stored.URL != "http://127.0.0.1:8080" {
		t.Errorf("stored url = %q, want the address that was sent", stored.URL)
	}
}

// TestDataSourceHandler_SecretsAreWriteOnly holds that a credential sent to
// this API is never handed back, and that one already stored is not lost by an
// update that has no copy of it to send.
func TestDataSourceHandler_SecretsAreWriteOnly(t *testing.T) {

	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)

	const (
		password = "zzpasswordzz"
		token    = "zztokenzz"
	)

	body, _ := json.Marshal(map[string]interface{}{
		"type":         "pangolin",
		"url":          "https://pangolin.example.com:3001/api/v1",
		"basic_auth":   map[string]string{"username": "admin", "password": password},
		"bearer_token": token,
	})
	c, rec := testutil.NewRequest(t, http.MethodPut, "/api/datasource/pangolin", bytes.NewReader(body))
	c.SetPathValue("name", "pangolin")
	handler.UpdateDataSource(rec, c)
	if rec.Code != http.StatusOK {
		t.Fatalf("UpdateDataSource = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Stored, so the upstream can be reached.
	stored, err := cm.GetDataSource("pangolin")
	if err != nil {
		t.Fatalf("read the stored data source: %v", err)
	}
	if stored.BasicAuth.Password != password || stored.BearerToken != token {
		t.Fatalf("the credentials were not stored: %#v", stored)
	}

	// Not returned, by any of the three endpoints that answer with a config.
	responses := map[string]*httptest.ResponseRecorder{"update": rec}

	cActive, recActive := testutil.NewRequest(t, http.MethodGet, "/api/datasource/active", nil)
	handler.GetActiveDataSource(recActive, cActive)
	responses["active"] = recActive

	cList, recList := testutil.NewRequest(t, http.MethodGet, "/api/datasource", nil)
	handler.GetDataSources(recList, cList)
	responses["list"] = recList

	for name, recorded := range responses {
		for _, secret := range []string{password, token} {
			if bytes.Contains(recorded.Body.Bytes(), []byte(secret)) {
				t.Errorf("the %s response carries the secret %q: %s", name, secret, recorded.Body.String())
			}
		}
		if !bytes.Contains(recorded.Body.Bytes(), []byte("password_set")) {
			t.Errorf("the %s response does not say whether a password is stored: %s", name, recorded.Body.String())
		}
	}

	// An update that has no secret to send keeps the stored one.
	nextBody, _ := json.Marshal(map[string]interface{}{
		"type":       "pangolin",
		"url":        "https://pangolin.example.com:3002/api/v1",
		"basic_auth": map[string]string{"username": "admin", "password": ""},
	})
	cNext, recNext := testutil.NewRequest(t, http.MethodPut, "/api/datasource/pangolin", bytes.NewReader(nextBody))
	cNext.SetPathValue("name", "pangolin")
	handler.UpdateDataSource(recNext, cNext)
	if recNext.Code != http.StatusOK {
		t.Fatalf("second UpdateDataSource = %d, want 200: %s", recNext.Code, recNext.Body.String())
	}

	after, err := cm.GetDataSource("pangolin")
	if err != nil {
		t.Fatalf("read the stored data source: %v", err)
	}
	if after.URL != "https://pangolin.example.com:3002/api/v1" {
		t.Errorf("stored url = %q, want the new one", after.URL)
	}
	if after.BasicAuth.Password != password {
		t.Errorf("stored password = %q, want the one already stored to be kept", after.BasicAuth.Password)
	}
	if after.BearerToken != token {
		t.Errorf("stored bearer token = %q, want the one already stored to be kept", after.BearerToken)
	}
}

// TestDataSourceHandler_TestDataSourceConnectionBodies pins how the request
// body chooses what is tested: no body tests the stored source, and a body
// that is not json is refused without testing anything.
func TestDataSourceHandler_TestDataSourceConnectionBodies(t *testing.T) {
	var probes int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Version":"3.2.0"}`))
	}))
	t.Cleanup(server.Close)

	cm := testutil.NewTestConfigManager(t)
	if err := cm.UpdateDataSource("traefik", models.DataSourceConfig{Type: models.TraefikAPI, URL: server.URL}); err != nil {
		t.Fatalf("UpdateDataSource: %v", err)
	}
	handler := NewDataSourceHandler(cm, true)

	stored := wantStatus(t, call(t, handler.TestDataSourceConnection, http.MethodPost, "/api/datasource/traefik/test", "", params("name", "traefik")), http.StatusOK)
	if stored["success"] != true || probes != 1 {
		t.Fatalf("testing the stored source = %v after %d probes, want success after one", stored, probes)
	}

	wantError(t, call(t, handler.TestDataSourceConnection, http.MethodPost, "/api/datasource/traefik/test", `{"broken`, params("name", "traefik")), http.StatusBadRequest, "invalid_request")
	if probes != 1 {
		t.Errorf("a refused body still probed the source: %d probes", probes)
	}
}

// TestDataSourceHandler_TestDataSourceConnection_NoAddressUsesStored covers a
// body that names no address: an empty object, or one carrying only the
// type, tests the stored settings just as an empty body does.
func TestDataSourceHandler_TestDataSourceConnection_NoAddressUsesStored(t *testing.T) {
	reachable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"http":{}}`))
	}))
	defer reachable.Close()

	for _, body := range []string{`{}`, `{"type":"pangolin"}`, ``} {
		cm := testutil.NewTestConfigManager(t)
		stored := cm.GetDataSources()["pangolin"]
		stored.URL = reachable.URL
		if err := cm.UpdateDataSource("pangolin", stored); err != nil {
			t.Fatalf("store source: %v", err)
		}
		handler := NewDataSourceHandler(cm, true)
		c, rec := testutil.NewRequest(t, http.MethodPost, "/api/datasource/pangolin/test", strings.NewReader(body))
		c.Header.Set("Content-Type", "application/json")
		c.SetPathValue("name", "pangolin")
		handler.TestDataSourceConnection(rec, c)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"success":true`) {
			t.Errorf("body %q: got %d %s, want the stored source tested successfully", body, rec.Code, rec.Body.String())
		}
	}
}

// TestDataSourceHandler_CredentialsNeedHTTPS holds that a data source is not
// saved, or tested, with credentials it would send in clear text to a public
// host, and that the answer says what to change.
func TestDataSourceHandler_CredentialsNeedHTTPS(t *testing.T) {
	cm := testutil.NewTestConfigManager(t)
	handler := NewDataSourceHandler(cm, true)
	body, _ := json.Marshal(map[string]interface{}{
		"type":         "traefik",
		"url":          "http://traefik.example.com:8080",
		"bearer_token": "zztokenzz",
	})

	c, rec := testutil.NewRequest(t, http.MethodPut, "/api/datasource/traefik", bytes.NewReader(body))
	c.SetPathValue("name", "traefik")
	handler.UpdateDataSource(rec, c)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "https") {
		t.Errorf("UpdateDataSource = %d %s, want 400 asking for https", rec.Code, rec.Body.String())
	}

	c, rec = testutil.NewRequest(t, http.MethodPost, "/api/datasource/traefik/test", bytes.NewReader(body))
	c.SetPathValue("name", "traefik")
	handler.TestDataSourceConnection(rec, c)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "https") {
		t.Errorf("TestDataSourceConnection = %d %s, want 400 asking for https", rec.Code, rec.Body.String())
	}
}
