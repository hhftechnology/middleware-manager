package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
)

// captureLogs sends slog's default output to a buffer for one test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

func TestRecovery(t *testing.T) {
	tests := []struct {
		name       string
		handler    http.HandlerFunc
		wantStatus int
		wantCode   apierrors.Code
		wantLogged bool
	}{
		{
			name:       "a panic before writing answers with the envelope",
			handler:    func(http.ResponseWriter, *http.Request) { panic("boom") },
			wantStatus: http.StatusInternalServerError,
			wantCode:   apierrors.CodeInternal,
			wantLogged: true,
		},
		{
			name: "a panic after writing keeps the status already sent",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusAccepted)
				panic("late")
			},
			wantStatus: http.StatusAccepted,
			wantLogged: true,
		},
		{
			name:       "no panic leaves the response alone",
			handler:    func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("fine")) },
			wantStatus: http.StatusOK,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLogs(t)
			rec := httptest.NewRecorder()
			chain(tt.handler, requestID, recovery).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/x", nil))
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantCode != "" {
				var body apierrors.APIError
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != tt.wantCode {
					t.Errorf("body = %s, want code %q", rec.Body.String(), tt.wantCode)
				}
				if body.RequestID == "" || body.RequestID != rec.Header().Get(requestIDHeader) {
					t.Errorf("request_id = %q, want the response's id", body.RequestID)
				}
			}
			if got := strings.Contains(logs.String(), "a handler panicked"); got != tt.wantLogged {
				t.Errorf("panic logged = %v, want %v: %s", got, tt.wantLogged, logs.String())
			}
		})
	}
}

func TestRecoveryPassesOnAnAbort(t *testing.T) {
	defer func() {
		err, _ := recover().(error)
		if !errors.Is(err, http.ErrAbortHandler) {
			t.Errorf("recovered %v, want http.ErrAbortHandler passed on", err)
		}
	}()
	handler := recovery(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
}

func TestRequestLogger(t *testing.T) {
	tests := []struct {
		name    string
		all     bool
		path    string
		status  int
		write   bool
		wantLog string
	}{
		{"a failure is logged", false, "/api/x", http.StatusNotFound, false, "request failed"},
		{"a success is not logged", false, "/api/x", http.StatusOK, false, ""},
		{"a body with no status is a success", false, "/api/x", 0, true, ""},
		{"a failing probe is not logged", false, "/ready", http.StatusServiceUnavailable, false, ""},
		{"debug logs a success", true, "/api/x", http.StatusOK, false, "request served"},
		{"debug logs a probe", true, "/health", 0, false, "request served"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLogs(t)
			handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}
				if tt.write {
					_, _ = w.Write([]byte("x"))
				}
			})
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			chain(handler, requestID, requestLogger(tt.all)).ServeHTTP(httptest.NewRecorder(), req)
			got := logs.String()
			if tt.wantLog == "" && got != "" {
				t.Errorf("logged %s, want nothing", got)
			}
			if tt.wantLog != "" && (!strings.Contains(got, tt.wantLog) || !strings.Contains(got, `"client_ip":"192.0.2.1"`)) {
				t.Errorf("logged %s, want %q with the client address", got, tt.wantLog)
			}
		})
	}
}

func TestStatusWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	sw := &statusWriter{ResponseWriter: rec}
	if sw.Status() != http.StatusOK || sw.Unwrap() != rec {
		t.Fatalf("a fresh writer reports %d", sw.Status())
	}
	sw.WriteHeader(http.StatusTeapot)
	sw.WriteHeader(http.StatusOK)
	if sw.Status() != http.StatusTeapot {
		t.Errorf("Status = %d, want the first status written", sw.Status())
	}
}

func TestClientIP(t *testing.T) {
	for _, tt := range []struct{ remote, want string }{
		{"203.0.113.9:4321", "203.0.113.9"},
		{"[2001:db8::1]:80", "2001:db8::1"},
		{"no-port", "no-port"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = tt.remote
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		if got := clientIP(req); got != tt.want {
			t.Errorf("clientIP(%q) = %q, want %q", tt.remote, got, tt.want)
		}
	}
}
