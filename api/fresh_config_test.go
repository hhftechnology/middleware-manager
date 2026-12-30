package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestFreshConfigAfterWrites checks that a change taken through the API ends
// the cached Traefik configuration, so Traefik's next poll sees it, and that
// reads, refused changes and pages of the UI leave the cache alone.
func TestFreshConfigAfterWrites(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		status int
		want   int
	}{
		{name: "a change taken", method: http.MethodPost, path: "/api/resources/r/middlewares", status: http.StatusOK, want: 1},
		{name: "a delete taken", method: http.MethodDelete, path: "/api/middlewares/m", status: http.StatusNoContent, want: 1},
		{name: "an update taken", method: http.MethodPut, path: "/api/services/s", status: http.StatusCreated, want: 1},
		{name: "a refused change", method: http.MethodPost, path: "/api/middlewares", status: http.StatusBadRequest, want: 0},
		{name: "a failed change", method: http.MethodPut, path: "/api/services/s", status: http.StatusInternalServerError, want: 0},
		{name: "a read", method: http.MethodGet, path: "/api/v1/traefik-config", status: http.StatusOK, want: 0},
		{name: "a check of the allowed methods", method: http.MethodOptions, path: "/api/middlewares", status: http.StatusNoContent, want: 0},
		{name: "outside the API", method: http.MethodPost, path: "/resources", status: http.StatusOK, want: 0},
		// CodeRabbit on PR 145: a gateway preview rolls its change back, so
		// it must not drop the last good build Traefik falls back on.
		{name: "a gateway preview", method: http.MethodPost, path: "/api/browser-gateways/g/middlewares?dry_run=true", status: http.StatusOK, want: 0},
		{name: "a gateway preview with other parameters", method: http.MethodPost, path: "/api/browser-gateways/g/middlewares?dry_run=true&x=1", status: http.StatusOK, want: 0},
		{name: "a gateway change taken", method: http.MethodPost, path: "/api/browser-gateways/g/middlewares?dry_run=false", status: http.StatusOK, want: 1},
		{name: "a gateway removal preview", method: http.MethodDelete, path: "/api/browser-gateways/g/external-middlewares/crowdsec@file?dry_run=true", status: http.StatusOK, want: 0},
		// Only the gateway routes treat dry_run as a preview: any other
		// route takes the change, so it still ends the cache.
		{name: "a change elsewhere marked dry_run", method: http.MethodPost, path: "/api/resources/r/middlewares?dry_run=true", status: http.StatusOK, want: 1},
		{name: "a gateway-like path elsewhere", method: http.MethodPost, path: "/api/browser-gatewaysx/g?dry_run=true", status: http.StatusOK, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ended := 0
			handler := freshConfig(func() { ended++ })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
			}))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d passed through", rec.Code, tt.status)
			}
			if ended != tt.want {
				t.Fatalf("cache ended %d times, want %d", ended, tt.want)
			}
		})
	}
}
