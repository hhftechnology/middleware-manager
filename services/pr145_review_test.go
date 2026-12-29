package services

import (
	"testing"

	"github.com/hhftechnology/middleware-manager/models"
)

// CodeRabbit on PR 145: a router coming back from maintenance had its saved
// TLS domains and TCP settings replaced by the blanks of a data source that
// does not supply them (Pangolin supplies neither).
func TestResourceWatcherKeepsSavedTLSAndTCPSettingsWhenARouterReturns(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type, entrypoints,
		tls_domains, tcp_enabled, tcp_entrypoints, tcp_sni_rule)
		VALUES ('kept', '5-app-router-auth', 'app.example.test', 'svc', 'org', 'site', 'disabled', 'pangolin', 'websecure',
		'app.example.test,*.example.test', 1, 'tcp', 'HostSNI(` + "`app.example.test`" + `)')`); err != nil {
		t.Fatal(err)
	}
	app := models.Resource{ID: "5-app-router", Host: "app.example.test", ServiceID: "svc", SourceType: "pangolin", Entrypoints: "websecure"}
	rw := &ResourceWatcher{db: db, fetcher: fixedResources{app}}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	var status, domains, tcpEntrypoints string
	var tcp bool
	if err := db.QueryRow(`SELECT status, tls_domains, tcp_enabled, tcp_entrypoints FROM resources WHERE id = 'kept'`).
		Scan(&status, &domains, &tcp, &tcpEntrypoints); err != nil {
		t.Fatal(err)
	}
	if status != "active" || domains != "app.example.test,*.example.test" || !tcp || tcpEntrypoints != "tcp" {
		t.Fatalf("after return: status %q, tls_domains %q, tcp_enabled %v, tcp_entrypoints %q; want active with the saved settings",
			status, domains, tcp, tcpEntrypoints)
	}
}

// Traefik as the data source does read a router's TLS domains, so its value
// still replaces the stored one.
func TestResourceWatcherTakesTLSDomainsFromTraefik(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Exec(`INSERT INTO resources (id, pangolin_router_id, host, service_id, org_id, site_id, status, source_type, entrypoints, tls_domains)
		VALUES ('t1', 'app', 'old.example.test', 'svc', 'org', 'site', 'active', 'traefik', 'websecure', 'old.example.test')`); err != nil {
		t.Fatal(err)
	}
	app := models.Resource{ID: "app", Host: "new.example.test", ServiceID: "svc", SourceType: string(models.TraefikAPI),
		Entrypoints: "websecure", TLSDomains: "new.example.test"}
	rw := &ResourceWatcher{db: db, fetcher: fixedResources{app}}
	if err := rw.checkResources(); err != nil {
		t.Fatal(err)
	}
	var domains string
	if err := db.QueryRow(`SELECT tls_domains FROM resources WHERE pangolin_router_id = 'app' AND status = 'active'`).Scan(&domains); err != nil {
		t.Fatal(err)
	}
	if domains != "new.example.test" {
		t.Fatalf("tls_domains = %q, want Traefik's new.example.test", domains)
	}
}
