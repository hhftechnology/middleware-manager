package logging

import (
	"bytes"
	"context"
	"errors"
	"log"
	"log/slog"
	"strings"
	"testing"
)

func TestScrub(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{
			name:  "nothing to redact",
			value: "fetched 12 routers from the upstream",
			want:  "fetched 12 routers from the upstream",
		},
		{
			name:  "a url with user information",
			value: "connecting to https://admin:s3cret@pangolin.example:3001/api/v1/traefik-config",
			want:  "connecting to https://[redacted]@pangolin.example:3001/api/v1/traefik-config",
		},
		{
			name:  "a url with only a user name",
			value: "connecting to http://admin@traefik:8080",
			want:  "connecting to http://[redacted]@traefik:8080",
		},
		{
			name:  "a url with no user information is left alone",
			value: "connecting to http://traefik:8080/api/version",
			want:  "connecting to http://traefik:8080/api/version",
		},
		{
			name:  "two urls",
			value: "http://a:b@one/ then http://c:d@two/",
			want:  "http://[redacted]@one/ then http://[redacted]@two/",
		},
		{
			name:  "a bearer header",
			value: "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.signature",
			want:  "Authorization: Bearer [redacted]",
		},
		{
			name:  "a basic header",
			value: "Authorization: Basic YWRtaW46c2VjcmV0",
			want:  "Authorization: Basic [redacted]",
		},
		{
			name:  "a struct printed with %+v",
			value: "data source: {Type:pangolin URL:http://pangolin:3001 BearerToken:abc123def456}",
			want:  "data source: {Type:pangolin URL:http://pangolin:3001 BearerToken:[redacted]}",
		},
		{
			name:  "a json body",
			value: `{"username":"admin","password":"hunter2"}`,
			want:  `{"username":"admin","password":"[redacted]"}`,
		},
		{
			name:  "an api key assignment",
			value: "api_key=0123456789abcdef",
			want:  "api_key=[redacted]",
		},
		{
			name:  "certificate material",
			value: "client key: -----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAK\n-----END RSA PRIVATE KEY-----",
			want:  "[redacted certificate material]",
		},
		{
			name:  "empty",
			value: "",
			want:  "",
		},
		{
			name:  "a word that merely contains a secret name",
			value: "token_expiry is 2026-12-12",
			want:  "token_expiry is 2026-12-12",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Scrub(tt.value); got != tt.want {
				t.Errorf("Scrub(%q)\n got %q\nwant %q", tt.value, got, tt.want)
			}
		})
	}
}

func TestParseLevel(t *testing.T) {
	tests := []struct {
		raw       string
		want      slog.Level
		wantKnown bool
	}{
		{"", slog.LevelInfo, true},
		{"info", slog.LevelInfo, true},
		{"INFO", slog.LevelInfo, true},
		{" debug ", slog.LevelDebug, true},
		{"warn", slog.LevelWarn, true},
		{"warning", slog.LevelWarn, true},
		{"error", slog.LevelError, true},
		{"trace", slog.LevelInfo, false},
		{"verbose", slog.LevelInfo, false},
	}

	for _, tt := range tests {
		level, known := ParseLevel(tt.raw)
		if level != tt.want || known != tt.wantKnown {
			t.Errorf("ParseLevel(%q) = %v, %v; want %v, %v", tt.raw, level, known, tt.want, tt.wantKnown)
		}
	}
}

// TestHandlerRedactsAttributes covers the half of redaction that does not go
// through the message: an attribute named after a secret is replaced whatever
// its value looks like.
func TestHandlerRedactsAttributes(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(NewHandler(&buf, slog.LevelInfo))

	logger.Info("testing a data source",
		slog.String("url", "https://admin:s3cret@pangolin:3001"),
		slog.String("password", "hunter2"),
		slog.String("Authorization", "Bearer abc123"),
		slog.String("bearer_token", "abc123"),
		slog.String("name", "pangolin"),
		slog.Int("status", 200),
	)

	out := buf.String()
	for _, secret := range []string{"s3cret", "hunter2", "abc123"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log line holds %q: %s", secret, out)
		}
	}
	for _, kept := range []string{"name=pangolin", "status=200"} {
		if !strings.Contains(out, kept) {
			t.Errorf("the log line lost %q: %s", kept, out)
		}
	}
}

// TestConfigureRoutesTheStandardLogPackage is why this package exists: the
// service's existing lines are written with log.Printf, and they have to be
// filtered and redacted too.
func TestConfigureRoutesTheStandardLogPackage(t *testing.T) {
	restore := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(restore)
		log.SetFlags(log.LstdFlags)
	})

	var buf bytes.Buffer
	Configure(&buf, "info", false)

	log.Printf("connecting to %s", "https://admin:s3cret@pangolin:3001")

	out := buf.String()
	if strings.Contains(out, "s3cret") {
		t.Errorf("a log.Printf line kept the credential: %s", out)
	}
	if !strings.Contains(out, "[redacted]@pangolin:3001") {
		t.Errorf("a log.Printf line did not reach the handler: %s", out)
	}
	if !strings.Contains(out, "level=INFO") {
		t.Errorf("a log.Printf line is not structured: %s", out)
	}
}

func TestConfigureAppliesTheLevel(t *testing.T) {
	restore := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(restore)
		log.SetFlags(log.LstdFlags)
	})

	tests := []struct {
		name      string
		level     string
		debug     bool
		wantDebug bool
		wantWarn  bool
	}{
		{name: "info hides debug", level: "info", wantDebug: false, wantWarn: false},
		{name: "debug shows debug", level: "debug", wantDebug: true, wantWarn: false},
		{name: "the debug flag wins", level: "error", debug: true, wantDebug: true, wantWarn: false},
		{name: "an unknown level is reported", level: "trace", wantDebug: false, wantWarn: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := Configure(&buf, tt.level, tt.debug)
			logger.Debug("a debug line")

			out := buf.String()
			if got := strings.Contains(out, "a debug line"); got != tt.wantDebug {
				t.Errorf("debug line written = %v, want %v: %s", got, tt.wantDebug, out)
			}
			if got := strings.Contains(out, "LOG_LEVEL is not a level"); got != tt.wantWarn {
				t.Errorf("unknown-level warning = %v, want %v: %s", got, tt.wantWarn, out)
			}
		})
	}
}

// FuzzScrub holds the one property that matters: whatever Scrub is given, it
// does not return a string that still carries a URL's user information.
func FuzzScrub(f *testing.F) {
	for _, seed := range []string{
		"", "plain text", "http://u:p@h/", "https://admin:s3cret@pangolin:3001/api",
		"Bearer abcdefgh", "password=x", "-----BEGIN RSA PRIVATE KEY-----",
		"http://@h/", "http://a@b@c/", "scheme://u:p@host",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {
		got := Scrub(value)
		if urlUserInfo.MatchString(got) && !strings.Contains(got, redactedMarker) {
			t.Fatalf("Scrub(%q) = %q, which still carries user information", value, got)
		}
		if strings.Contains(got, pemHeader) {
			t.Fatalf("Scrub(%q) kept certificate material", value)
		}
	})
}

// TestHandlerScrubsErrors covers an error passed as an attribute, which the
// text handler would otherwise print as it is: its text is scrubbed like a
// string's.
func TestHandlerScrubsErrors(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(NewHandler(&buf, slog.LevelDebug))
	logger.Info("fetch failed",
		"error", errors.New(`Get "https://admin:hunter22@pangolin.example.test/api": refused`),
		"value", stringer("Bearer abcdefgh123"))
	out := buf.String()
	for _, secret := range []string{"hunter22", "abcdefgh123"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log line holds %q: %s", secret, out)
		}
	}
}

type stringer string

func (s stringer) String() string { return string(s) }

// TestHandlerAddsTheRequestID covers a line logged with a request's context:
// it names the request's id once, also when the call site named it already,
// and a context with no id, or an id of the wrong type, adds nothing.
func TestHandlerAddsTheRequestID(t *testing.T) {
	tests := []struct {
		name  string
		ctx   context.Context
		attrs []any
		want  int
	}{
		{"with an id", WithRequestID(context.Background(), "req-1"), nil, 1},
		{"named at the call site too", WithRequestID(context.Background(), "req-1"), []any{"request_id", "req-1"}, 1},
		{"without an id", context.Background(), nil, 0},
		{"an id of the wrong type", context.WithValue(context.Background(), requestIDKey{}, 42), nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(NewHandler(&buf, slog.LevelDebug)).With("component", "test")
			logger.InfoContext(tt.ctx, "something happened", tt.attrs...)
			if got := strings.Count(buf.String(), "request_id="); got != tt.want {
				t.Errorf("request_id appears %d times, want %d: %s", got, tt.want, buf.String())
			}
		})
	}
}
