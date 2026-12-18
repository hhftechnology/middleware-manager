package services

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil/faultdb"
)

// TestMergeAnswersEachStoredFault runs the merge against settings that are
// missing, unreadable or broken, one at a time. A part that only adds
// protection the operator asked for elsewhere, or one stored object, may be
// left out with a notice; a read that would leave a router without a
// middleware or service it was given must fail the whole merge, so Traefik
// keeps the last good configuration.
func TestMergeAnswersEachStoredFault(t *testing.T) {
	type served struct {
		HTTP struct {
			Services map[string]json.RawMessage `json:"services"`
		} `json:"http"`
		TCP struct {
			Services map[string]json.RawMessage `json:"services"`
		} `json:"tcp"`
	}
	tests := []struct {
		name    string
		sql     []string
		fault   func(*faultdb.Faults)
		wantErr string
		http    []string
		tcp     []string
	}{
		{name: "everything readable", http: []string{"app-svc", "web-svc"}, tcp: []string{"db-svc"}},
		{name: "no security settings saved yet", sql: []string{`ALTER TABLE security_config RENAME TO saved`, `CREATE TABLE security_config AS SELECT * FROM saved WHERE 0`},
			http: []string{"app-svc", "web-svc"}, tcp: []string{"db-svc"}},
		{name: "security settings unreadable", sql: []string{`ALTER TABLE security_config RENAME TO unreadable`},
			http: []string{"app-svc", "web-svc"}, tcp: []string{"db-svc"}},
		{name: "mTLS settings unreadable while a resource uses mTLS",
			sql:     []string{`UPDATE resources SET mtls_enabled = 1 WHERE id = 'res-1'`, `ALTER TABLE mtls_config RENAME TO unreadable`},
			wantErr: "failed to load global mTLS config"},
		{name: "one resource policy row unreadable", fault: func(f *faultdb.Faults) {
			f.NullRow("FROM resources r", 0)
		}, wantErr: "failed to scan resource policy"},
		{name: "a protected router cannot fall back to a surviving same-host route",
			sql:     []string{`UPDATE resources SET pangolin_router_id = 'retired-router' WHERE id = 'res-1'`},
			wantErr: "no verified router for protected resource"},
		{name: "middlewares unreadable", fault: func(f *faultdb.Faults) { f.BreakRows("SELECT id, name, type, config FROM middlewares", 0) },
			wantErr: "failed to apply middlewares"},
		{name: "services list stops partway", fault: func(f *faultdb.Faults) { f.BreakRows("SELECT id, name, type, config FROM services", 1) },
			wantErr: "failed to apply services"},
		{name: "one service row unreadable", fault: func(f *faultdb.Faults) { f.NullRow("SELECT id, name, type, config FROM services", 0) },
			http: []string{"app-svc"}, tcp: []string{"db-svc"}},
		{name: "one service stored as broken JSON", sql: []string{`UPDATE services SET config = '{' WHERE id = 'db-svc'`},
			http: []string{"app-svc", "web-svc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, server := externalProxySetup(t)
			for _, statement := range append([]string{
				`INSERT INTO services (id, name, type, config, source_type) VALUES ('web-svc', 'Web', 'loadBalancer', '{"servers":[{"url":"http://10.0.0.5"}]}', 'manual')`,
				`INSERT INTO services (id, name, type, config, source_type) VALUES ('db-svc', 'Database', 'loadBalancer', '{"servers":[{"address":"10.0.0.6:5432"}]}', 'manual')`,
				`INSERT INTO resource_services (resource_id, service_id) VALUES ('res-1', 'web-svc')`,
				`INSERT INTO resource_services (resource_id, service_id) VALUES ('res-2', 'db-svc')`,
			}, tt.sql...) {
				if _, err := db.Exec(statement); err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
			}
			proxyDB := db
			if tt.fault != nil {
				faulty, faults := faultdb.Wrap(t, db)
				tt.fault(faults)
				proxyDB = faulty
			}
			cp := newProxyAt(t, proxyDB, newTestConfigManager(t), server.URL)
			cp.httpClient = server.Client()

			config, err := cp.GetMergedConfig(context.Background())
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("GetMergedConfig() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("GetMergedConfig() error = %v", err)
			}
			body, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			var got served
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			for section, pair := range map[string]struct {
				got  map[string]json.RawMessage
				want []string
			}{"http": {got.HTTP.Services, tt.http}, "tcp": {got.TCP.Services, tt.tcp}} {
				if len(pair.got) != len(pair.want) {
					t.Errorf("%s services = %d entries, want %v:\n%s", section, len(pair.got), pair.want, body)
				}
				for _, name := range pair.want {
					if _, ok := pair.got[name]; !ok {
						t.Errorf("%s service %q is missing:\n%s", section, name, body)
					}
				}
			}
		})
	}
}
