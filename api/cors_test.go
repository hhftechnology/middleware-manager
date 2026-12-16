package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCORS(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	named := cors(corsConfigFor("https://admin.example.com"))(ok)
	wildcard := cors(corsConfigFor(""))(ok)

	tests := []struct {
		name        string
		handler     http.Handler
		method      string
		origin      string
		wantStatus  int
		wantOrigin  string
		wantCreds   string
		wantMethods string
		wantExpose  string
		wantVary    bool
	}{
		{name: "no origin passes through", handler: named, method: http.MethodGet, wantStatus: http.StatusOK},
		{name: "same origin passes through", handler: named, method: http.MethodGet, origin: "http://example.com", wantStatus: http.StatusOK},
		{name: "an unknown origin is refused", handler: named, method: http.MethodGet, origin: "https://evil.example.net", wantStatus: http.StatusForbidden},
		{
			name: "a named origin with credentials", handler: named, method: http.MethodGet, origin: "https://admin.example.com",
			wantStatus: http.StatusOK, wantOrigin: "https://admin.example.com", wantCreds: "true",
			wantExpose: "Content-Length," + requestIDHeader, wantVary: true,
		},
		{
			name: "a preflight from a named origin", handler: named, method: http.MethodOptions, origin: "https://admin.example.com",
			wantStatus: http.StatusNoContent, wantOrigin: "https://admin.example.com", wantCreds: "true",
			wantMethods: "GET,POST,PUT,DELETE,OPTIONS", wantVary: true,
		},
		{
			name: "any origin without credentials", handler: wildcard, method: http.MethodGet, origin: "https://anywhere.example.org",
			wantStatus: http.StatusOK, wantOrigin: "*", wantExpose: "Content-Length," + requestIDHeader,
		},
		{
			name: "a preflight under the wildcard", handler: wildcard, method: http.MethodOptions, origin: "https://anywhere.example.org",
			wantStatus: http.StatusNoContent, wantOrigin: "*", wantMethods: "GET,POST,PUT,DELETE,OPTIONS",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, "http://example.com/api/middlewares", nil)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := httptest.NewRecorder()
			tt.handler.ServeHTTP(rec, req)
			h := rec.Header()
			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			for header, want := range map[string]string{
				"Access-Control-Allow-Origin":      tt.wantOrigin,
				"Access-Control-Allow-Credentials": tt.wantCreds,
				"Access-Control-Allow-Methods":     tt.wantMethods,
				"Access-Control-Expose-Headers":    tt.wantExpose,
			} {
				if got := h.Get(header); got != want {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
			if gotVary := h.Get("Vary") == "Origin"; gotVary != tt.wantVary {
				t.Errorf("Vary = %q, want Origin: %v", h.Values("Vary"), tt.wantVary)
			}
			if tt.wantMethods != "" && h.Get("Access-Control-Max-Age") != "43200" {
				t.Errorf("Access-Control-Max-Age = %q, want 43200", h.Get("Access-Control-Max-Age"))
			}
		})
	}
}
