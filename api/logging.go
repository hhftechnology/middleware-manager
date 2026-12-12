package api

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
)

// statusWriter remembers the status a handler answered with, for the request
// log and for recovery to know whether a response has already begun.
type statusWriter struct {
	http.ResponseWriter
	status int
}

// WriteHeader records the status and passes it on.
func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write records an implicit 200 when no status was set first.
func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Status is the status written, or 200 when the handler wrote nothing.
func (w *statusWriter) Status() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

// recovery turns a panic in a handler into a 500 with the error envelope, so
// one bad request cannot take the process down and the caller still gets a
// body it can parse. http.ErrAbortHandler is the standard library's way of
// abandoning a response on purpose and is passed on unchanged.
func recovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			if err, ok := recovered.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(recovered)
			}
			slog.Error("a handler panicked",
				slog.String("request_id", apierrors.RequestIDFrom(r.Context())),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Any("panic", recovered),
			)
			if sw.status == 0 {
				apierrors.Respond(sw, r, apierrors.CodeInternal, nil)
			}
		}()
		next.ServeHTTP(sw, r)
	})
}

// requestLogger logs requests. With all set it logs every request, which is
// what debug mode wants; otherwise only requests that failed, because the
// rest say nothing an operator needs and probes would drown everything else.
func requestLogger(all bool) middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sw := &statusWriter{ResponseWriter: w}
			next.ServeHTTP(sw, r)

			status := sw.Status()
			if !all && (isProbePath(r.URL.Path) || status < http.StatusBadRequest) {
				return
			}
			message := "request served"
			if status >= http.StatusBadRequest {
				message = "request failed"
			}
			slog.Info(message,
				slog.String("request_id", apierrors.RequestIDFrom(r.Context())),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", status),
				slog.Duration("took", time.Since(start)),
				slog.String("client_ip", clientIP(r)),
			)
		})
	}
}

// clientIP is the address the connection came from. Forwarding headers are
// not read: nothing here knows which proxies to trust, and a header any
// caller can set is no basis for a log line meant to identify one.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// isProbePath reports whether a path is one an orchestrator polls.
func isProbePath(path string) bool {
	switch path {
	case "/health", "/ready", "/ping":
		return true
	default:
		return false
	}
}
