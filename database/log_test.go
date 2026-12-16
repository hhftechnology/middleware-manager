package database

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
)

// TestInitDBIsQuietAtInfo checks what opening a new database writes at the
// default level: one line saying which file was opened. Each column an
// upgrade adds is debug, because an operator acts on none of them.
func TestInitDBIsQuietAtInfo(t *testing.T) {
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	db, err := InitDB(filepath.Join(t.TempDir(), "mm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	var msgs []string
	dec := json.NewDecoder(&buf)
	for dec.More() {
		var line struct {
			Level string `json:"level"`
			Msg   string `json:"msg"`
		}
		if err := dec.Decode(&line); err != nil {
			t.Fatalf("log line is not JSON: %v", err)
		}
		msgs = append(msgs, line.Level+" "+line.Msg)
	}
	if want := []string{"INFO database opened"}; !slices.Equal(msgs, want) {
		t.Errorf("log at info = %q, want %q", msgs, want)
	}
}
