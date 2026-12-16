package api

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/httpjson"
)

// newMiddlewareTestRouter builds a router carrying the cross-cutting
// middleware and one echo route, so each test exercises the middleware rather
// than a handler.
func newMiddlewareTestRouter(t *testing.T) http.Handler {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/middlewares", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			httpjson.Write(w, http.StatusRequestEntityTooLarge, map[string]string{"error": err.Error()})
			return
		}
		httpjson.Write(w, http.StatusOK, map[string]interface{}{"read": len(body), "request_id": apierrors.RequestIDFrom(r.Context())})
	})
	mux.HandleFunc("GET /api/middlewares", func(w http.ResponseWriter, r *http.Request) {
		httpjson.Write(w, http.StatusOK, map[string]string{"request_id": apierrors.RequestIDFrom(r.Context())})
	})
	return chain(mux, requestID, securityHeaders, bodyLimit)
}

func TestSanitiseRequestID(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "plain", raw: "abc123", want: "abc123"},
		{name: "punctuation kept", raw: "req-1_2.3", want: "req-1_2.3"},
		{name: "newline dropped", raw: "abc\ndef", want: "abcdef"},
		{name: "carriage return dropped", raw: "abc\r\ndef", want: "abcdef"},
		{name: "control characters dropped", raw: "a\x00b\x1bc", want: "abc"},
		{name: "spaces and quotes dropped", raw: `a b "c"`, want: "abc"},
		{name: "nothing usable", raw: "   ", want: ""},
		{name: "truncated", raw: strings.Repeat("a", 200), want: strings.Repeat("a", maxRequestIDLength)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitiseRequestID(tt.raw); got != tt.want {
				t.Errorf("sanitiseRequestID(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestRequestIDMiddleware(t *testing.T) {
	r := newMiddlewareTestRouter(t)

	t.Run("generates an id when none is sent", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/middlewares", nil))
		got := rec.Header().Get(requestIDHeader)
		if got == "" {
			t.Fatal("response carries no request id")
		}
		if !strings.Contains(rec.Body.String(), got) {
			t.Errorf("handler saw a different id from the one echoed: header %q, body %q", got, rec.Body.String())
		}
	})

	t.Run("keeps a usable id from the caller", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/middlewares", nil)
		req.Header.Set(requestIDHeader, "edge-proxy-42")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if got := rec.Header().Get(requestIDHeader); got != "edge-proxy-42" {
			t.Errorf("request id = %q, want the caller's %q", got, "edge-proxy-42")
		}
	})

	t.Run("strips what a caller must not put in a header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/middlewares", nil)
		req.Header.Set(requestIDHeader, "ok-part\r\nX-Injected: yes")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		got := rec.Header().Get(requestIDHeader)
		if strings.ContainsAny(got, "\r\n :") {
			t.Errorf("request id = %q, want no header separators", got)
		}
		if rec.Header().Get("X-Injected") != "" {
			t.Error("a header the caller smuggled through the request id was set on the response")
		}
	})
}

func TestSecurityHeaders(t *testing.T) {
	r := newMiddlewareTestRouter(t)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/middlewares", nil))

	want := map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "no-referrer",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	for header, value := range want {
		if got := rec.Header().Get(header); got != value {
			t.Errorf("%s = %q, want %q", header, got, value)
		}
	}

	csp := rec.Header().Get("Content-Security-Policy")
	if csp == "" {
		t.Fatal("no Content-Security-Policy on the response")
	}
	for _, forbidden := range []string{"unsafe-eval", "http://", "https://", "*"} {
		if strings.Contains(csp, forbidden) {
			t.Errorf("Content-Security-Policy contains %q: %s", forbidden, csp)
		}
	}
	for _, required := range []string{"default-src 'self'", "object-src 'none'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, required) {
			t.Errorf("Content-Security-Policy lacks %q: %s", required, csp)
		}
	}
}

func TestBodyLimitFor(t *testing.T) {
	tests := []struct {
		path string
		want int64
	}{
		{path: "/api/middlewares", want: bodyLimitDefault},
		{path: "/api/resources/1/config/http", want: bodyLimitDefault},
		{path: "/api/mtls/clients", want: bodyLimitUpload},
		{path: "/api/plugins/install", want: bodyLimitUpload},
		{path: "/api/config/import", want: bodyLimitUpload},
		{path: "/api/mtlsother", want: bodyLimitDefault},
	}
	for _, tt := range tests {
		if got := bodyLimitFor(tt.path); got != tt.want {
			t.Errorf("bodyLimitFor(%q) = %d, want %d", tt.path, got, tt.want)
		}
	}
}

func TestBodyLimitRejectsAnOversizedBody(t *testing.T) {
	r := newMiddlewareTestRouter(t)

	t.Run("a body within the cap is read", func(t *testing.T) {
		body := bytes.Repeat([]byte("a"), 1024)
		req := httptest.NewRequest(http.MethodPost, "/api/middlewares", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("a body over the cap is not read whole", func(t *testing.T) {
		// Two megabytes against a one megabyte cap. What matters is that the
		// read stops: the handler must not receive the whole body, so the
		// process cannot be made to buffer an arbitrary amount.
		body := bytes.Repeat([]byte("a"), 2*bodyLimitDefault)
		req := httptest.NewRequest(http.MethodPost, "/api/middlewares", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("status = 200, want a failure; the handler read the whole body: %s", rec.Body.String())
		}
	})
}

func TestCORSConfigFor(t *testing.T) {
	t.Run("named origins allow credentials", func(t *testing.T) {
		config := corsConfigFor("https://admin.example.com, https://ops.example.com")
		if config.AllowAllOrigins {
			t.Error("AllowAllOrigins = true, want false once origins are named")
		}
		if !config.AllowCredentials {
			t.Error("AllowCredentials = false, want true for named origins")
		}
		want := []string{"https://admin.example.com", "https://ops.example.com"}
		if len(config.AllowOrigins) != len(want) {
			t.Fatalf("AllowOrigins = %v, want %v", config.AllowOrigins, want)
		}
		for i := range want {
			if config.AllowOrigins[i] != want[i] {
				t.Errorf("AllowOrigins[%d] = %q, want %q", i, config.AllowOrigins[i], want[i])
			}
		}
	})

	t.Run("no origin means wildcard without credentials", func(t *testing.T) {
		config := corsConfigFor("")
		if !config.AllowAllOrigins {
			t.Error("AllowAllOrigins = false, want true when no origin is named")
		}
		if config.AllowCredentials {
			t.Error("AllowCredentials = true with a wildcard origin: any page could send credentials and read the reply")
		}
	})

	t.Run("a literal star is not treated as a named origin", func(t *testing.T) {
		config := corsConfigFor("*")
		if config.AllowCredentials {
			t.Error("AllowCredentials = true for CORS_ORIGIN=*, which is the wildcard-with-credentials case")
		}
		if !config.AllowAllOrigins {
			t.Error("AllowAllOrigins = false, want the star to fall through to the credential-free wildcard")
		}
	})

	t.Run("allowed headers are an explicit list", func(t *testing.T) {
		config := corsConfigFor("https://admin.example.com")
		for _, header := range config.AllowHeaders {
			if header == "*" {
				t.Error("AllowHeaders contains a wildcard")
			}
		}
		if len(config.AllowHeaders) == 0 {
			t.Error("AllowHeaders is empty")
		}
	})
}
