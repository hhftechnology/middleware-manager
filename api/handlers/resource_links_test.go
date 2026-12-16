package handlers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/database"
	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// TestResourceReadsShowTheirLinks checks what a resource carries in the list
// and on its own: the middlewares and external middlewares linked to it, and
// an empty field, not an error, when the external middlewares cannot be read.
func TestResourceReadsShowTheirLinks(t *testing.T) {
	linked := func(t *testing.T, db *database.DB) {
		seedResource(t, db, "res-1", "active")
		seedMiddleware(t, db, "mw-1", "headers")
		linkMiddleware(t, db)
		linkExternalMiddleware(t, db)
		testutil.MustExec(t, db, `INSERT INTO resource_external_middlewares (resource_id, middleware_name, priority, provider) VALUES ('res-1', 'other@file', 50, 'file')`)
	}
	noExternalTable := func(t *testing.T, db *database.DB) {
		linked(t, db)
		testutil.MustExec(t, db, `ALTER TABLE resource_external_middlewares RENAME TO unreadable`)
	}
	tests := []struct {
		name        string
		seed        func(*testing.T, *database.DB)
		middlewares string
		externals   string
	}{
		{"linked middlewares are shown", linked, "mw-1:mw-1:100", "ext@file:100:file,other@file:50:file"},
		{"unreadable external middlewares are shown as none", noExternalTable, "mw-1:mw-1:100", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			tt.seed(t, db)
			h := NewResourceHandler(db.DB)

			list := call(t, h.GetResources, http.MethodGet, "/", "", nil)
			wantField(t, list, "middlewares", []string{tt.middlewares})
			wantField(t, list, "external_middlewares", []string{tt.externals})

			one := wantStatus(t, call(t, h.GetResource, http.MethodGet, "/", "", params("id", "res-1")), http.StatusOK)
			if one["middlewares"] != tt.middlewares || one["external_middlewares"] != tt.externals {
				t.Errorf("resource = middlewares %v, external %v; want %q, %q",
					one["middlewares"], one["external_middlewares"], tt.middlewares, tt.externals)
			}
		})
	}
}

// TestResourceListFiltersCombine checks that a status filter and a source
// filter narrow the list together.
func TestResourceListFiltersCombine(t *testing.T) {
	db := testutil.NewTempDB(t)
	seedResource(t, db, "res-1", "active")
	seedResource(t, db, "res-2", "disabled")
	seedResource(t, db, "res-3", "active")
	testutil.MustExec(t, db, `UPDATE resources SET source_type = 'traefik' WHERE id = 'res-3'`)

	rec := call(t, NewResourceHandler(db.DB).GetResources, http.MethodGet, "/?status=active&source_type=pangolin", "", nil)
	wantField(t, rec, "id", []string{"res-1"})
}

// TestDeleteSucceedsWhenItsTombstoneCannotBeWritten checks that deleting a
// middleware or a service still succeeds when the record that stops its
// template coming back cannot be written. The log says to delete it again.
func TestDeleteSucceedsWhenItsTombstoneCannotBeWritten(t *testing.T) {
	tests := []struct {
		name    string
		seed    func(*testing.T, *database.DB)
		handler func(*database.DB) http.HandlerFunc
		id      string
		table   string
	}{
		{"middleware", func(t *testing.T, db *database.DB) { seedMiddleware(t, db, "mw-1", "headers") },
			func(db *database.DB) http.HandlerFunc { return NewMiddlewareHandler(db.DB).DeleteMiddleware }, "mw-1", "middlewares"},
		{"service", func(t *testing.T, db *database.DB) { seedService(t, db, "svc-1") },
			func(db *database.DB) http.HandlerFunc { return NewServiceHandler(db.DB).DeleteService }, "svc-1", "services"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testutil.NewTempDB(t)
			tt.seed(t, db)
			refuse(t, db, "INSERT", "deleted_templates")

			wantStatus(t, call(t, tt.handler(db), http.MethodDelete, "/", "", params("id", tt.id)), http.StatusOK)
			if n := countRows(t, db, `SELECT COUNT(*) FROM `+tt.table+` WHERE id = ?`, tt.id); n != 0 {
				t.Errorf("rows left = %d, want 0", n)
			}
			if n := countRows(t, db, `SELECT COUNT(*) FROM deleted_templates`); n != 0 {
				t.Errorf("tombstones = %d, want 0", n)
			}
		})
	}
}

// TestMustJSONRefusesAValueJSONCannotHold checks that mustJSON stops loudly,
// naming the cause, instead of writing a broken configuration.
func TestMustJSONRefusesAValueJSONCannotHold(t *testing.T) {
	defer func() {
		got, _ := recover().(string)
		if !strings.Contains(got, "re-encoding decoded JSON failed") {
			t.Errorf("panic = %q, want one naming the encoding failure", got)
		}
	}()
	mustJSON(map[string]interface{}{"c": make(chan int)})
	t.Error("mustJSON returned for a value JSON cannot hold")
}
