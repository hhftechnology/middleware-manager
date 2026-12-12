package services

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/hhftechnology/middleware-manager/internal/logging"
)

// captureLogs routes the default logger, at debug, into a buffer for the rest
// of the test. Tests in this package do not run in parallel, so swapping the
// process-wide logger is safe here.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{
		Level: slog.LevelDebug,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

// logLines returns each line written, without the trailing newline.
func logLines(buf *bytes.Buffer) []string {
	text := strings.TrimSpace(buf.String())
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func TestLogOutcome(t *testing.T) {
	refused := errors.New("connection refused")
	tests := []struct {
		name string
		errs []error
		want []string
	}{
		{
			name: "passes that work write nothing",
			errs: []error{nil, nil},
		},
		{
			name: "a repeated failure is a warning once and then debug",
			errs: []error{refused, refused},
			want: []string{
				`level=WARN msg="pass failed" source=pangolin error="connection refused"`,
				`level=DEBUG msg="pass failed" source=pangolin error="connection refused"`,
			},
		},
		{
			name: "the pass after a failure that works says so once",
			errs: []error{refused, nil, nil},
			want: []string{
				`level=WARN msg="pass failed" source=pangolin error="connection refused"`,
				`level=INFO msg="pass works again" source=pangolin`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := captureLogs(t)
			var failures logging.Failures
			for _, err := range tt.errs {
				logOutcome(&failures, "check", err, "pass failed", "pass works again", slog.String("source", "pangolin"))
			}
			got := logLines(buf)
			if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
				t.Fatalf("logged:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}
