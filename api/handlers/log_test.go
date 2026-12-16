package handlers

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/testutil"
)

// logLine is one line the default logger wrote during a test.
type logLine struct {
	Level string `json:"level"`
	Msg   string `json:"msg"`
	Error string `json:"error"`
}

// captureLogs sends the default logger's output, at level and above, to a
// buffer for one test, and returns a function that reads what was written
// since the last call.
func captureLogs(t *testing.T, level slog.Level) func() []logLine {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return func() []logLine {
		t.Helper()
		var lines []logLine
		dec := json.NewDecoder(&buf)
		for dec.More() {
			var line logLine
			if err := dec.Decode(&line); err != nil {
				t.Fatalf("log line is not JSON: %v", err)
			}
			lines = append(lines, line)
		}
		buf.Reset()
		return lines
	}
}

// levels lists the level of each line, in order.
func levels(lines []logLine) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, line.Level)
	}
	return out
}

// TestFailedRequestLogsOnce checks that a request the database cannot answer
// is written to the log once, at error level, with what was being done when it
// failed. Each handler used to log the error itself and then answer, which
// logged the answer too.
func TestFailedRequestLogsOnce(t *testing.T) {
	db := testutil.NewTempDB(t)
	handler := NewMiddlewareHandler(db.DB)
	db.Close()
	read := captureLogs(t, slog.LevelDebug)

	c, rec := testutil.NewRequest(t, http.MethodGet, "/api/middlewares", nil)
	handler.GetMiddlewares(rec, c)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	lines := read()
	if len(lines) != 1 {
		t.Fatalf("log = %+v, want one line", lines)
	}
	if lines[0].Level != "ERROR" || !strings.Contains(lines[0].Error, "fetching middlewares") {
		t.Errorf("line = %+v, want an error naming what failed", lines[0])
	}
	if strings.Contains(rec.Body.String(), "fetching middlewares") {
		t.Errorf("the answer carries the error behind it: %s", rec.Body.String())
	}
}

// TestPluginHandlerLogsAnUnreadableSourceOnce checks that opening the plugins
// screen again and again while the static configuration cannot be read warns
// once, and warns again only when it breaks anew after being read.
func TestPluginHandlerLogsAnUnreadableSourceOnce(t *testing.T) {
	db := testutil.NewTempDB(t)
	path := filepath.Join(t.TempDir(), "traefik.yml")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// No config manager, so the plugin list cannot come from a data source
	// either: that failure repeats on every request too.
	handler := NewPluginHandler(db.DB, path, nil)
	read := captureLogs(t, slog.LevelDebug)
	get := func() []string {
		t.Helper()
		c, rec := testutil.NewRequest(t, http.MethodGet, "/api/plugins", nil)
		handler.GetPlugins(rec, c)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
		return levels(read())
	}

	steps := []struct {
		name    string
		content string
		want    []string
	}{
		{"both fail for the first time", ":", []string{"WARN", "WARN"}},
		{"both fail again", ":", []string{"DEBUG", "DEBUG"}},
		{"the static configuration is fixed", "experimental: {}\n", []string{"DEBUG"}},
		{"it breaks again", ":", []string{"DEBUG", "WARN"}},
	}
	for _, step := range steps {
		write(step.content)
		if got := get(); !slices.Equal(got, step.want) {
			t.Fatalf("%s: levels = %v, want %v", step.name, got, step.want)
		}
	}
}
