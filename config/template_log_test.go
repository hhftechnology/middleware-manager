package config

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// TestOnlyAddedTemplatesAreLogged loads the templates twice. The first load
// logs each template it adds; the second adds none, so it logs none, rather
// than a line per template on every start.
func TestOnlyAddedTemplatesAreLogged(t *testing.T) {
	middlewares := len(shippedIDs(t, "templates.yaml", "middlewares"))
	services := len(shippedIDs(t, "templates_services.yaml", "services"))
	db := testutil.NewTempDB(t)
	dir := t.TempDir()

	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	load := func() int {
		buf.Reset()
		if err := LoadDefaultTemplates(db, dir); err != nil {
			t.Fatalf("LoadDefaultTemplates: %v", err)
		}
		if err := LoadDefaultServiceTemplates(db, dir); err != nil {
			t.Fatalf("LoadDefaultServiceTemplates: %v", err)
		}
		return strings.Count(buf.String(), "default template added")
	}

	for _, tc := range []struct {
		name string
		want int
	}{
		{"fresh database", middlewares + services},
		{"second start", 0},
	} {
		if got := load(); got != tc.want {
			t.Errorf("%s logged %d added templates, want %d", tc.name, got, tc.want)
		}
	}
}
