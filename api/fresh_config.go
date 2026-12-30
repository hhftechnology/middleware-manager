package api

import "net/http"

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
// API request that is not a read, nor a preview (?dry_run=true), which rolls
// its change back. Ending the cache drops the last good build that a poll
// falls back on while the upstream cannot be read, so a preview leaves it.
func changes(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	if r.URL.Query().Get("dry_run") == "true" {
		return false
	}
	return isAPIPath(r.URL.Path)
}
