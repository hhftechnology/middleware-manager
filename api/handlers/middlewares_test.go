package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// TestNewMiddlewareHandler tests middleware handler creation
func TestNewMiddlewareHandler(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	if handler == nil {
		t.Fatal("NewMiddlewareHandler() returned nil")
	}
	if handler.DB == nil {
		t.Error("handler.DB is nil")
	}
}

// TestMiddlewareHandler_GetMiddlewares tests fetching all middlewares
func TestMiddlewareHandler_GetMiddlewares(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	// Insert test middlewares
	testutil.MustExec(t, db, `
		INSERT INTO middlewares (id, name, type, config)
		VALUES ('mw-1', 'rate-limiter', 'rateLimit', '{"average":100,"burst":50}')
	`)
	testutil.MustExec(t, db, `
		INSERT INTO middlewares (id, name, type, config)
		VALUES ('mw-2', 'custom-headers', 'headers', '{"customRequestHeaders":{"X-Custom":"value"}}')
	`)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/middlewares", nil)
	handler.GetMiddlewares(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var middlewares []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &middlewares); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(middlewares) != 2 {
		t.Errorf("expected 2 middlewares, got %d", len(middlewares))
	}
}

// TestMiddlewareHandler_GetMiddlewares_Pagination tests paginated results
func TestMiddlewareHandler_GetMiddlewares_Pagination(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	// Insert 5 test middlewares
	for i := 1; i <= 5; i++ {
		testutil.MustExec(t, db, `
			INSERT INTO middlewares (id, name, type, config)
			VALUES (?, ?, 'headers', '{}')
		`, "mw-"+string(rune('0'+i)), "middleware-"+string(rune('0'+i)))
	}

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/middlewares?page=1&page_size=2", nil)
	handler.GetMiddlewares(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var response map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &response)

	// Check pagination metadata
	if response["total"] == nil {
		t.Error("expected total in paginated response")
	}
	if response["page"] == nil {
		t.Error("expected page in paginated response")
	}
	if response["data"] == nil {
		t.Error("expected data array in paginated response")
	}
}

// TestMiddlewareHandler_GetMiddleware tests fetching a single middleware
func TestMiddlewareHandler_GetMiddleware(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	testutil.MustExec(t, db, `
		INSERT INTO middlewares (id, name, type, config)
		VALUES ('test-mw-id', 'test-middleware', 'headers', '{"customRequestHeaders":{"X-Test":"1"}}')
	`)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/middlewares/test-mw-id", nil)
	c.SetPathValue("id", "test-mw-id")
	handler.GetMiddleware(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var middleware map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &middleware)

	if middleware["name"] != "test-middleware" {
		t.Errorf("expected name test-middleware, got %v", middleware["name"])
	}
	if middleware["type"] != "headers" {
		t.Errorf("expected type headers, got %v", middleware["type"])
	}
}

// TestMiddlewareHandler_GetMiddleware_NotFound tests fetching non-existent middleware
func TestMiddlewareHandler_GetMiddleware_NotFound(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/middlewares/non-existent", nil)
	c.SetPathValue("id", "non-existent")
	handler.GetMiddleware(rec, c)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// TestMiddlewareHandler_GetMiddleware_EmptyID tests missing middleware ID
func TestMiddlewareHandler_GetMiddleware_EmptyID(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/middlewares/", nil)
	c.SetPathValue("id", "")
	handler.GetMiddleware(rec, c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestMiddlewareHandler_CreateMiddleware tests creating a new middleware
func TestMiddlewareHandler_CreateMiddleware(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	body := bytes.NewBufferString(`{
		"name": "new-middleware",
		"type": "headers",
		"config": {
			"customRequestHeaders": {"X-New": "value"}
		}
	}`)

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/middlewares", body)
	handler.CreateMiddleware(rec, c)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var created map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &created)

	if created["id"] == nil || created["id"] == "" {
		t.Error("expected generated ID")
	}
	if created["name"] != "new-middleware" {
		t.Errorf("expected name new-middleware, got %v", created["name"])
	}
}

// TestMiddlewareHandler_CreateMiddleware_InvalidType tests invalid middleware type
func TestMiddlewareHandler_CreateMiddleware_InvalidType(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	body := bytes.NewBufferString(`{
		"name": "invalid-middleware",
		"type": "invalidType",
		"config": {}
	}`)

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/middlewares", body)
	handler.CreateMiddleware(rec, c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestMiddlewareHandler_CreateMiddleware_ValidationError tests missing required fields
func TestMiddlewareHandler_CreateMiddleware_ValidationError(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	// Missing name field
	body := bytes.NewBufferString(`{
		"type": "headers",
		"config": {}
	}`)

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/middlewares", body)
	handler.CreateMiddleware(rec, c)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rec.Code)
	}
}

// TestMiddlewareHandler_UpdateMiddleware tests updating a middleware
func TestMiddlewareHandler_UpdateMiddleware(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	// Create middleware first
	testutil.MustExec(t, db, `
		INSERT INTO middlewares (id, name, type, config)
		VALUES ('update-test', 'old-name', 'headers', '{}')
	`)

	body := bytes.NewBufferString(`{
		"name": "updated-name",
		"type": "headers",
		"config": {"customRequestHeaders": {"X-Updated": "true"}}
	}`)

	c, rec := testutil.NewRequest(t, http.MethodPut, "/api/middlewares/update-test", body)
	c.SetPathValue("id", "update-test")
	handler.UpdateMiddleware(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var updated map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &updated)

	if updated["name"] != "updated-name" {
		t.Errorf("expected updated name, got %v", updated["name"])
	}
}

// TestMiddlewareHandler_DeleteMiddleware tests deleting a middleware
func TestMiddlewareHandler_DeleteMiddleware(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	testutil.MustExec(t, db, `
		INSERT INTO middlewares (id, name, type, config)
		VALUES ('delete-test', 'delete-me', 'headers', '{}')
	`)

	c, rec := testutil.NewRequest(t, http.MethodDelete, "/api/middlewares/delete-test", nil)
	c.SetPathValue("id", "delete-test")
	handler.DeleteMiddleware(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify middleware is deleted
	var count int
	db.DB.QueryRow("SELECT COUNT(*) FROM middlewares WHERE id = 'delete-test'").Scan(&count)
	if count != 0 {
		t.Error("middleware was not deleted")
	}

	// Verify deleted_templates entry was created
	var templateCount int
	db.DB.QueryRow("SELECT COUNT(*) FROM deleted_templates WHERE id = 'delete-test' AND type = 'middleware'").Scan(&templateCount)
	if templateCount != 1 {
		t.Error("deleted_templates entry was not created")
	}
}

// TestMiddlewareHandler_DeleteMiddleware_NotFound tests deleting non-existent middleware
func TestMiddlewareHandler_DeleteMiddleware_NotFound(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "middleware-delete-notfound")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	dbPath := filepath.Join(tmpDir, "test.db")
	db, err := database.InitDB(dbPath)
	if err != nil {
		t.Fatalf("failed to init temp db: %v", err)
	}
	t.Cleanup(func() {
		db.Close()
		os.RemoveAll(tmpDir)
	})

	handler := NewMiddlewareHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodDelete, "/api/middlewares/non-existent", nil)
	c.SetPathValue("id", "non-existent")
	handler.DeleteMiddleware(rec, c)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// TestMiddlewareHandler_GetMiddlewares_Empty tests empty database
func TestMiddlewareHandler_GetMiddlewares_Empty(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/middlewares", nil)
	handler.GetMiddlewares(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var middlewares []map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &middlewares)

	// Should return empty array, not null
	if middlewares == nil {
		t.Error("expected empty array, got nil")
	}
}

// TestMiddlewareHandler_GetMiddlewares_ConfigParsing tests config JSON parsing
func TestMiddlewareHandler_GetMiddlewares_ConfigParsing(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	testutil.MustExec(t, db, `
		INSERT INTO middlewares (id, name, type, config)
		VALUES ('mw-config', 'config-test', 'rateLimit', '{"average":100,"burst":50,"period":"1s"}')
	`)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/middlewares", nil)
	handler.GetMiddlewares(rec, c)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var middlewares []map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &middlewares)

	if len(middlewares) != 1 {
		t.Fatalf("expected 1 middleware, got %d", len(middlewares))
	}

	config, ok := middlewares[0]["config"].(map[string]interface{})
	if !ok {
		t.Fatal("config should be a map")
	}

	if config["average"] == nil {
		t.Error("config should contain 'average' field")
	}
	if config["burst"] == nil {
		t.Error("config should contain 'burst' field")
	}
}

// TestMiddlewareHandler_ValidMiddlewareTypes tests all valid middleware types
func TestMiddlewareHandler_ValidMiddlewareTypes(t *testing.T) {
	validTypes := []string{
		"basicAuth",
		"digestAuth",
		"forwardAuth",
		"ipAllowList",
		"rateLimit",
		"headers",
		"stripPrefix",
		"stripPrefixRegex",
		"addPrefix",
		"redirectRegex",
		"redirectScheme",
		"replacePath",
		"replacePathRegex",
		"buffering",
		"circuitBreaker",
		"compress",
		"contentType",
		"retry",
		"chain",
		"plugin",
		"errors",
		"grpcWeb",
		"inFlightReq",
		"passTLSClientCert",
	}

	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	for _, mwType := range validTypes {
		t.Run(mwType, func(t *testing.T) {
			body := bytes.NewBufferString(`{
				"name": "test-` + mwType + `",
				"type": "` + mwType + `",
				"config": {}
			}`)

			c, rec := testutil.NewRequest(t, http.MethodPost, "/api/middlewares", body)
			handler.CreateMiddleware(rec, c)

			if rec.Code != http.StatusCreated {
				t.Errorf("expected 201 for type %s, got %d: %s", mwType, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestMiddlewareSecretsAreWriteOnly covers saved secrets, such as a CrowdSec
// bouncer key: no answer carries them, a save that sends the stand-in back
// keeps them, a save with a new value replaces them, and a stand-in with
// nothing saved under it is refused.
func TestMiddlewareSecretsAreWriteOnly(t *testing.T) {
	const key = "zzbouncerkeyzz"
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)
	testutil.MustExec(t, db, `INSERT INTO middlewares (id, name, type, config) VALUES ('cs', 'crowdsec', 'plugin',
		'{"plugin":{"crowdsec":{"enabled":true,"crowdsecLapiKey":"`+key+`","captchaSiteKey":"public-site-key","list":[{"redisCachePassword":"zzredispwzz"}]}}}')`)

	saved := func() string {
		var config string
		if err := db.QueryRow("SELECT config FROM middlewares WHERE id = 'cs'").Scan(&config); err != nil {
			t.Fatalf("reading the saved config: %v", err)
		}
		return config
	}
	noSecret := func(what, body string) {
		t.Helper()
		if bytes.Contains([]byte(body), []byte("zz")) {
			t.Errorf("%s carries a saved secret: %s", what, body)
		}
	}

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/middlewares", nil)
	handler.GetMiddlewares(rec, c)
	noSecret("the list", rec.Body.String())

	c, rec = testutil.NewRequest(t, http.MethodGet, "/api/middlewares/cs", nil)
	c.SetPathValue("id", "cs")
	handler.GetMiddleware(rec, c)
	body := rec.Body.String()
	noSecret("the detail", body)
	if !bytes.Contains([]byte(body), []byte(SecretKept)) || !bytes.Contains([]byte(body), []byte("public-site-key")) {
		t.Fatalf("the detail should show the stand-in and leave the public site key: %s", body)
	}

	// Saving what was read keeps both secrets.
	var read struct {
		Name   string                 `json:"name"`
		Type   string                 `json:"type"`
		Config map[string]interface{} `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &read); err != nil {
		t.Fatalf("decode: %v", err)
	}
	put := func(config map[string]interface{}) *bytes.Buffer {
		b, _ := json.Marshal(map[string]interface{}{"name": read.Name, "type": read.Type, "config": config})
		return bytes.NewBuffer(b)
	}
	c, rec = testutil.NewRequest(t, http.MethodPut, "/api/middlewares/cs", put(read.Config))
	c.SetPathValue("id", "cs")
	handler.UpdateMiddleware(rec, c)
	if rec.Code != http.StatusOK {
		t.Fatalf("saving what was read = %d: %s", rec.Code, rec.Body.String())
	}
	noSecret("the save answer", rec.Body.String())
	if got := saved(); !bytes.Contains([]byte(got), []byte(key)) || !bytes.Contains([]byte(got), []byte("zzredispwzz")) {
		t.Fatalf("saving what was read lost a secret: %s", got)
	}

	// A new value replaces the saved one.
	read.Config["plugin"].(map[string]interface{})["crowdsec"].(map[string]interface{})["crowdsecLapiKey"] = "new-key"
	c, rec = testutil.NewRequest(t, http.MethodPut, "/api/middlewares/cs", put(read.Config))
	c.SetPathValue("id", "cs")
	handler.UpdateMiddleware(rec, c)
	if rec.Code != http.StatusOK || !bytes.Contains([]byte(saved()), []byte(`"new-key"`)) {
		t.Fatalf("a new key was not saved: %d %s", rec.Code, saved())
	}

	// A stand-in where nothing is saved is refused, on create and on update.
	c, rec = testutil.NewRequest(t, http.MethodPost, "/api/middlewares", bytes.NewBufferString(
		`{"name":"copy","type":"plugin","config":{"plugin":{"crowdsec":{"crowdsecLapiKey":"`+SecretKept+`"}}}}`))
	handler.CreateMiddleware(rec, c)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("creating with the stand-in = %d, want 400", rec.Code)
	}
	read.Config["plugin"].(map[string]interface{})["crowdsec"].(map[string]interface{})["apiToken"] = SecretKept
	c, rec = testutil.NewRequest(t, http.MethodPut, "/api/middlewares/cs", put(read.Config))
	c.SetPathValue("id", "cs")
	handler.UpdateMiddleware(rec, c)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a stand-in with nothing saved under it = %d, want 400", rec.Code)
	}
}

// TestMiddlewareCredentialsAreWriteOnly covers the other places a credential
// sits in a middleware: request and response headers that carry one, and the
// hashes in basicAuth and digestAuth user lists. None leaves through create,
// list or detail; saving what was read keeps every one, also with the users
// in another order and one added.
func TestMiddlewareCredentialsAreWriteOnly(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)

	create := `{"name":"creds","type":"headers","config":{
		"customRequestHeaders":{"Authorization":"Bearer zzbearerzz","X-Api-Key":"zzapikeyzz","X-Auth-Token":"zzauthtokenzz",
			"X-Service-Auth":"zzserviceauthzz","Cookie":"session=zzcookiezz","Proxy-Authorization":"Basic zzproxyzz","X-Golden":"public-value"},
		"customResponseHeaders":{"Set-Cookie":"zzsetcookiezz"},
		"basicAuth":{"users":["alice:$apr1$zzalicehashzz","bob:$2y$05$zzbobhashzz"],"realm":"public-realm"},
		"digestAuth":{"users":["carol:office:zzcarolhashzz"]}}}`
	noSecret := func(what, body string) {
		t.Helper()
		if strings.Contains(body, "zz") {
			t.Errorf("%s carries a credential: %s", what, body)
		}
	}

	c, rec := testutil.NewRequest(t, http.MethodPost, "/api/middlewares", bytes.NewBufferString(create))
	handler.CreateMiddleware(rec, c)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	noSecret("the create answer", rec.Body.String())
	var made struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &made); err != nil || made.ID == "" {
		t.Fatalf("create answer has no id: %v %s", err, rec.Body.String())
	}

	c, rec = testutil.NewRequest(t, http.MethodGet, "/api/middlewares", nil)
	handler.GetMiddlewares(rec, c)
	noSecret("the list", rec.Body.String())

	c, rec = testutil.NewRequest(t, http.MethodGet, "/api/middlewares/"+made.ID, nil)
	c.SetPathValue("id", made.ID)
	handler.GetMiddleware(rec, c)
	body := rec.Body.String()
	noSecret("the detail", body)
	for _, visible := range []string{"public-value", "public-realm", `"alice:` + SecretKept + `"`, `"carol:office:` + SecretKept + `"`} {
		if !strings.Contains(body, visible) {
			t.Errorf("the detail should show %s: %s", visible, body)
		}
	}

	saved := func() string {
		var config string
		if err := db.QueryRow("SELECT config FROM middlewares WHERE id = ?", made.ID).Scan(&config); err != nil {
			t.Fatalf("reading the saved config: %v", err)
		}
		return config
	}
	var read struct {
		Name   string                 `json:"name"`
		Type   string                 `json:"type"`
		Config map[string]interface{} `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &read); err != nil {
		t.Fatalf("decode: %v", err)
	}
	put := func() (int, string) {
		b, _ := json.Marshal(map[string]interface{}{"name": read.Name, "type": read.Type, "config": read.Config})
		c, rec := testutil.NewRequest(t, http.MethodPut, "/api/middlewares/"+made.ID, bytes.NewBuffer(b))
		c.SetPathValue("id", made.ID)
		handler.UpdateMiddleware(rec, c)
		return rec.Code, rec.Body.String()
	}

	// The users in another order, with one added.
	basic := read.Config["basicAuth"].(map[string]interface{})
	users := basic["users"].([]interface{})
	basic["users"] = []interface{}{users[1], "dave:$apr1$newdavehash", users[0]}
	if code, answer := put(); code != http.StatusOK {
		t.Fatalf("saving what was read = %d: %s", code, answer)
	} else {
		noSecret("the save answer", answer)
	}
	got := saved()
	for _, want := range []string{"zzbearerzz", "zzapikeyzz", "zzauthtokenzz", "zzserviceauthzz", "zzcookiezz", "zzproxyzz", "zzsetcookiezz",
		`bob:$2y$05$zzbobhashzz`, `alice:$apr1$zzalicehashzz`, `carol:office:zzcarolhashzz`, "dave:$apr1$newdavehash"} {
		if !strings.Contains(got, want) {
			t.Errorf("saving what was read lost %s: %s", want, got)
		}
	}

	// A user who was never saved can't keep a hash.
	basic["users"] = []interface{}{"erin:" + SecretKept}
	if code, _ := put(); code != http.StatusBadRequest {
		t.Errorf("a user kept with nothing saved = %d, want 400", code)
	}
}

func TestSecretSettingNames(t *testing.T) {
	tests := []struct {
		path []string
		want bool
	}{
		{[]string{"plugin", "crowdsec", "crowdsecLapiKey"}, true},
		{[]string{"plugin", "crowdsec", "captchaSiteKey"}, false},
		{[]string{"plugin", "x", "api_key"}, true},
		{[]string{"customRequestHeaders", "Authorization"}, true},
		{[]string{"customRequestHeaders", "X-Forwarded-Auth"}, true},
		{[]string{"customResponseHeaders", "Set-Cookie"}, true},
		{[]string{"customRequestHeaders", "X-Real-Ip"}, false},
		{[]string{"plugin", "x", "authorization"}, false},
		{[]string{"plugin", "x", "defaultAuth"}, false},
		{nil, false},
	}
	for _, tt := range tests {
		if got := isSecretSetting(tt.path); got != tt.want {
			t.Errorf("isSecretSetting(%v) = %v, want %v", tt.path, got, tt.want)
		}
	}
	if visible, hash := splitUser("nocolon"); visible != "" || hash != "nocolon" {
		t.Errorf("splitUser without a colon = %q %q", visible, hash)
	}
}
