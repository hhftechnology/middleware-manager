package main

import (
	"context"
	"io"
	"path/filepath"
	"testing"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{
		"DB_PATH":          filepath.Join(dir, "mm.db"),
		"CONFIG_DIR":       filepath.Join(dir, "config"),
		"TRAEFIK_CONF_DIR": filepath.Join(dir, "conf"),
		"TRAEFIK_API_URL":  "http://127.0.0.1:1",
		"PANGOLIN_API_URL": "http://127.0.0.1:1/api/v1",
		"PORT":             "0",
	}
	lookup := func(key string) (string, bool) { v, ok := env[key]; return v, ok }
	broken := func(key string) (string, bool) {
		if key == "DB_PATH" {
			return filepath.Join(dir, "missing", "\x00"), true
		}
		return lookup(key)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name   string
		args   []string
		lookup func(string) (string, bool)
		want   int
	}{
		{name: "an unknown flag", args: []string{"-nope"}, lookup: lookup, want: 2},
		{name: "a clean start and stop", args: []string{"-debug"}, lookup: lookup, want: 0},
		{name: "a database it cannot open", lookup: broken, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := run(cancelled, tt.args, tt.lookup, io.Discard); got != tt.want {
				t.Fatalf("run() = %d, want %d", got, tt.want)
			}
		})
	}
}
