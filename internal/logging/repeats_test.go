package logging

import (
	"errors"
	"log/slog"
	"testing"
)

func TestChangesLevel(t *testing.T) {
	type step struct {
		key   string
		value string
		want  slog.Level
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{
			name:  "the first report of a key is written at its level",
			steps: []step{{"pangolin", "2 resources", slog.LevelInfo}},
		},
		{
			name: "the same report again drops to debug",
			steps: []step{
				{"pangolin", "2 resources", slog.LevelInfo},
				{"pangolin", "2 resources", slog.LevelDebug},
				{"pangolin", "2 resources", slog.LevelDebug},
			},
		},
		{
			name: "a changed report is written at its level again",
			steps: []step{
				{"pangolin", "2 resources", slog.LevelInfo},
				{"pangolin", "3 resources", slog.LevelInfo},
				{"pangolin", "3 resources", slog.LevelDebug},
				{"pangolin", "2 resources", slog.LevelInfo},
			},
		},
		{
			name:  "an empty first report is still new",
			steps: []step{{"pangolin", "", slog.LevelInfo}, {"pangolin", "", slog.LevelDebug}},
		},
		{
			name: "keys are tracked apart",
			steps: []step{
				{"pangolin", "2 resources", slog.LevelInfo},
				{"traefik", "2 resources", slog.LevelInfo},
				{"pangolin", "2 resources", slog.LevelDebug},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var changes Changes
			for i, s := range tt.steps {
				if got := changes.Level(s.key, s.value, slog.LevelInfo); got != s.want {
					t.Fatalf("step %d: Level(%q, %q) = %v, want %v", i, s.key, s.value, got, s.want)
				}
			}
		})
	}
}

func TestFailures(t *testing.T) {
	type step struct {
		key           string
		err           error
		wantLevel     slog.Level
		wantRecovered bool
	}
	refused := errors.New("connection refused")
	blank := errors.New("")
	timeout := errors.New("timeout")
	tests := []struct {
		name  string
		steps []step
	}{
		{
			name:  "a success with no failure before it is not a recovery",
			steps: []step{{key: "resources", wantLevel: slog.LevelDebug}},
		},
		{
			name: "a failure is a warning once, then debug while it repeats",
			steps: []step{
				{key: "resources", err: refused, wantLevel: slog.LevelWarn},
				{key: "resources", err: refused, wantLevel: slog.LevelDebug},
				{key: "resources", err: refused, wantLevel: slog.LevelDebug},
			},
		},
		{
			name: "a different failure is a warning again",
			steps: []step{
				{key: "resources", err: refused, wantLevel: slog.LevelWarn},
				{key: "resources", err: timeout, wantLevel: slog.LevelWarn},
				{key: "resources", err: timeout, wantLevel: slog.LevelDebug},
			},
		},
		{
			name: "the first success after a failure is a recovery, once",
			steps: []step{
				{key: "resources", err: refused, wantLevel: slog.LevelWarn},
				{key: "resources", wantLevel: slog.LevelInfo, wantRecovered: true},
				{key: "resources", wantLevel: slog.LevelDebug},
				{key: "resources", err: refused, wantLevel: slog.LevelWarn},
			},
		},
		{
			name: "a failure with an empty message is still new",
			steps: []step{
				{key: "resources", err: blank, wantLevel: slog.LevelWarn},
				{key: "resources", err: blank, wantLevel: slog.LevelDebug},
			},
		},
		{
			name: "keys are tracked apart",
			steps: []step{
				{key: "resources", err: refused, wantLevel: slog.LevelWarn},
				{key: "services", err: refused, wantLevel: slog.LevelWarn},
				{key: "services", wantLevel: slog.LevelInfo, wantRecovered: true},
				{key: "resources", err: refused, wantLevel: slog.LevelDebug},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var failures Failures
			for i, s := range tt.steps {
				if s.err != nil {
					if got := failures.Failed(s.key, s.err); got != s.wantLevel {
						t.Fatalf("step %d: Failed = %v, want %v", i, got, s.wantLevel)
					}
					continue
				}
				got, recovered := failures.Succeeded(s.key)
				if got != s.wantLevel || recovered != s.wantRecovered {
					t.Fatalf("step %d: Succeeded = %v, %v, want %v, %v", i, got, recovered, s.wantLevel, s.wantRecovered)
				}
			}
		})
	}
}

func TestNoticesLevel(t *testing.T) {
	type notice struct {
		key   string
		value string
		want  slog.Level
	}
	tests := []struct {
		name   string
		passes [][]notice
	}{
		{
			name:   "a notice is written at its level on the first pass",
			passes: [][]notice{{{"middleware:a", "bad JSON", slog.LevelWarn}}},
		},
		{
			name: "the same notice on the next passes drops to debug",
			passes: [][]notice{
				{{"middleware:a", "bad JSON", slog.LevelWarn}},
				{{"middleware:a", "bad JSON", slog.LevelDebug}},
				{{"middleware:a", "bad JSON", slog.LevelDebug}},
			},
		},
		{
			name: "a notice that changes is written at its level again",
			passes: [][]notice{
				{{"middleware:a", "bad JSON", slog.LevelWarn}},
				{{"middleware:a", "empty id", slog.LevelWarn}},
			},
		},
		{
			name: "a notice that stops and comes back is written at its level again",
			passes: [][]notice{
				{{"middleware:a", "bad JSON", slog.LevelWarn}},
				{},
				{{"middleware:a", "bad JSON", slog.LevelWarn}},
			},
		},
		{
			name: "a different notice for the same key in one pass is written too",
			passes: [][]notice{
				{{"middleware:a", "bad JSON", slog.LevelWarn}, {"middleware:a", "empty id", slog.LevelWarn}},
			},
		},
		{
			name: "the same notice twice in one pass is written once",
			passes: [][]notice{
				{{"middleware:a", "bad JSON", slog.LevelWarn}, {"middleware:a", "bad JSON", slog.LevelDebug}},
			},
		},
		{
			name: "notices are tracked apart",
			passes: [][]notice{
				{{"middleware:a", "bad JSON", slog.LevelWarn}},
				{{"middleware:a", "bad JSON", slog.LevelDebug}, {"middleware:b", "bad JSON", slog.LevelWarn}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var notices Notices
			for p, pass := range tt.passes {
				for i, n := range pass {
					if got := notices.Level(n.key, n.value, slog.LevelWarn); got != n.want {
						t.Fatalf("pass %d notice %d: Level(%q, %q) = %v, want %v", p, i, n.key, n.value, got, n.want)
					}
				}
				notices.EndPass()
			}
		})
	}
}

func TestNilNoticesKeepsTheLevel(t *testing.T) {
	var notices *Notices
	for i := 0; i < 2; i++ {
		if got := notices.Level("middleware:a", "bad JSON", slog.LevelWarn); got != slog.LevelWarn {
			t.Fatalf("call %d: Level = %v, want warn", i, got)
		}
		notices.EndPass()
	}
}
