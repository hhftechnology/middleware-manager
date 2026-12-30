package api

import (
	"net/http"
	"strings"
)

// freshConfig ends the cached Traefik configuration after every change the
// API takes, so the change reaches Traefik on its next poll rather than one
// cache lifetime later. Reads, refused changes and the UI's own pages leave
// the cache alone: nothing they do alters what Traefik is handed.
func freshConfig(endCache func()) middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !changes(r) {
				next.ServeHTTP(w, r)
				return
			}
			sw := &statusWriter{ResponseWriter: w}
			next.ServeHTTP(sw, r)
			if sw.Status() < http.StatusBadRequest {
				endCache()
			}
		})
	}
}

// changes reports whether a request can alter what Traefik is handed: any
// API request that is not a read, nor a browser gateway preview
// (?dry_run=true), which rolls its change back. Ending the cache drops the
// last good build that a poll falls back on while the upstream cannot be
// read, so a preview leaves it. Other routes take their change whatever the
// query says, so dry_run on them still ends the cache.
func changes(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	if gatewayPreview(r) {
		return false
	}
	return isAPIPath(r.URL.Path)
}

// gatewayPreview reports whether a request is a preview on the browser
// gateway routes, the only ones that roll a change back on ?dry_run=true.
func gatewayPreview(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, "/api/browser-gateways/") && r.URL.Query().Get("dry_run") == "true"
}
