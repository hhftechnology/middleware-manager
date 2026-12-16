package api

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// corsConfig is the cross-origin policy for an ALLOW_CORS=true deployment.
type corsConfig struct {
	// AllowAllOrigins answers every origin with a wildcard. It is never set
	// together with AllowCredentials.
	AllowAllOrigins bool
	// AllowOrigins are the origins allowed when AllowAllOrigins is off.
	AllowOrigins []string
	// AllowCredentials lets the browser send cookies with a cross-origin
	// request to one of AllowOrigins.
	AllowCredentials bool
	// AllowMethods, AllowHeaders and ExposeHeaders are sent as they are.
	AllowMethods  []string
	AllowHeaders  []string
	ExposeHeaders []string
	// MaxAge is how long a browser may keep a preflight answer.
	MaxAge time.Duration
}

// corsConfigFor builds the CORS configuration for an ALLOW_CORS=true
// deployment.
//
// With CORS_ORIGIN set, those origins are allowed and credentials with them,
// which is what a separate front end on a known host needs. With CORS_ORIGIN
// empty, the only safe reading of "allow CORS" is a wildcard origin without
// credentials: the browser will then refuse to send cookies, which is the
// point. Combining the two is what the specification forbids and what the
// previous configuration did.
func corsConfigFor(originList string) corsConfig {
	config := corsConfig{
		AllowMethods:  []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:  []string{"Origin", "Content-Type", "Accept", requestIDHeader},
		ExposeHeaders: []string{"Content-Length", requestIDHeader},
		MaxAge:        12 * time.Hour,
	}

	origins := parseOrigins(originList)
	if len(origins) > 0 {
		config.AllowOrigins = origins
		config.AllowCredentials = true
		return config
	}

	slog.Warn("ALLOW_CORS is set with no CORS_ORIGIN, so any origin may call this API; credentials are refused in that mode")
	config.AllowAllOrigins = true
	config.AllowCredentials = false
	return config
}

// parseOrigins splits a comma-separated origin list, dropping blanks and a
// literal "*", which would otherwise reintroduce the wildcard with credentials
// through the named-origin path.
func parseOrigins(originList string) []string {
	var origins []string
	for _, candidate := range strings.Split(originList, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if candidate == "*" {
			slog.Warn("CORS_ORIGIN=\"*\" is ignored; leave it empty to allow any origin without credentials")
			continue
		}
		origins = append(origins, candidate)
	}
	return origins
}

// cors applies a corsConfig.
//
// A request without an Origin header, or from this service's own origin, is
// not a cross-origin request and passes through untouched. A cross-origin
// request from an origin the policy does not allow is refused with 403
// before any handler runs. An OPTIONS request from an allowed origin is a
// preflight and is answered here with 204, since no route handles OPTIONS.
func cors(config corsConfig) middleware {
	allowed := make(map[string]bool, len(config.AllowOrigins))
	for _, origin := range config.AllowOrigins {
		allowed[origin] = true
	}
	methods := strings.Join(config.AllowMethods, ",")
	headers := strings.Join(config.AllowHeaders, ",")
	expose := strings.Join(config.ExposeHeaders, ",")
	maxAge := strconv.FormatInt(int64(config.MaxAge/time.Second), 10)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" || origin == "http://"+r.Host || origin == "https://"+r.Host {
				next.ServeHTTP(w, r)
				return
			}
			if !config.AllowAllOrigins && !allowed[origin] {
				w.WriteHeader(http.StatusForbidden)
				return
			}

			h := w.Header()
			if config.AllowAllOrigins {
				h.Set("Access-Control-Allow-Origin", "*")
			} else {
				h.Set("Access-Control-Allow-Origin", origin)
				h.Add("Vary", "Origin")
			}
			if config.AllowCredentials {
				h.Set("Access-Control-Allow-Credentials", "true")
			}

			if r.Method == http.MethodOptions {
				h.Add("Vary", "Access-Control-Request-Method")
				h.Add("Vary", "Access-Control-Request-Headers")
				h.Set("Access-Control-Allow-Methods", methods)
				h.Set("Access-Control-Allow-Headers", headers)
				h.Set("Access-Control-Max-Age", maxAge)
				w.WriteHeader(http.StatusNoContent)
				return
			}

			h.Set("Access-Control-Expose-Headers", expose)
			next.ServeHTTP(w, r)
		})
	}
}

// trustedOrigins are the origins, besides this service's own, that may make
// changes with a session cookie: those CORS_ORIGIN names when CORS is on.
func trustedOrigins(config ServerConfig) []string {
	if !config.AllowCORS {
		return nil
	}
	return parseOrigins(config.CORSOrigin)
}
