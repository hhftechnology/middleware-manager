package handlers

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// seedMaintenance stores gateway 17 in maintenance: its page and SSH routers
// are disabled with their middlewares and come back when Pangolin ends
// maintenance; its maintenance router is active. Gateway 18 is gone from
// Pangolin; app is an ordinary removed router; shell is a disabled copy of a
// router another row now serves.
func seedMaintenance(t *testing.T) *database.DB {
	t.Helper()
	db := testutil.NewTempDB(t)
	for _, row := range [][3]string{
		{"gw17-ui", "bg-r17-ui-router-auth", "disabled"},
		{"gw17-ssh", "bg-r17-ssh-router-auth", "disabled"},
		{"gw17-maint", "bg-r17-maintenance-router-auth", "active"},
		{"gw18-ui", "bg-r18-ui-router-auth", "disabled"},
		{"app", "5-app-router-auth", "disabled"},
		{"gw19-ui", "bg-r19-ui-router-auth", "active"},
		{"shell", "bg-r19-ui-router-auth", "disabled"},
	} {
		testutil.MustExec(t, db, `INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type)
			VALUES (?, ?, 'h.example.test', 'svc', 'org', 'site', ?, 'pangolin')`, row[0], row[1], row[2])
	}
	testutil.MustExec(t, db, `INSERT INTO middlewares (id, name, type, config) VALUES ('crowdsec', 'Crowdsec', 'plugin', '{}')`)
	testutil.MustExec(t, db, `INSERT INTO resource_middlewares (resource_id, middleware_id, priority) VALUES ('gw17-ui', 'crowdsec', 100)`)
	return db
}

func remaining(t *testing.T, db *database.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT id FROM resources ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Review finding 9: deleting disabled resources in bulk keeps the routers of
// a gateway Pangolin still serves (in maintenance mode), with their
// middlewares, unless the request asks for them by name of the option.
func TestBulkDeleteKeepsDormantGatewayRouters(t *testing.T) {
	db := seedMaintenance(t)
	h := NewResourceHandler(db.DB)
	call := func(body string) (int, map[string]any) {
		req, rec := testutil.NewRequest(t, http.MethodPost, "/x", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		h.DeleteDisabledResources(rec, req)
		var answer map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &answer)
		return rec.Code, answer
	}

	code, answer := call(`{"ids":["gw17-ui","gw17-ssh","gw18-ui","app","shell"]}`)
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, answer)
	}
	kept := []string{}
	for _, id := range answer["kept_dormant"].([]any) {
		kept = append(kept, id.(string))
	}
	sort.Strings(kept)
	if !reflect.DeepEqual(kept, []string{"gw17-ssh", "gw17-ui"}) {
		t.Fatalf("kept_dormant = %v", kept)
	}
	if got, want := remaining(t, db), []string{"gw17-maint", "gw17-ssh", "gw17-ui", "gw19-ui"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("left = %v, want %v", got, want)
	}
	var policy int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resource_middlewares WHERE resource_id = 'gw17-ui'`).Scan(&policy); err != nil || policy != 1 {
		t.Fatalf("the dormant page router's middleware: %d, %v", policy, err)
	}

	// Only dormant ones asked for: refused, with the reason.
	if code, answer := call(`{"ids":["gw17-ui"]}`); code != http.StatusConflict || !strings.Contains(answer["message"].(string), "maintenance") {
		t.Fatalf("only dormant: %d %v, want 409 saying why", code, answer)
	}
	// Asked for explicitly, they go.
	if code, answer := call(`{"ids":["gw17-ui","gw17-ssh"],"include_dormant":true}`); code != http.StatusOK || answer["deleted"].(float64) != 2 {
		t.Fatalf("with include_dormant: %d %v", code, answer)
	}
}
