package api

import (
	"context"
	"log/slog"
	"net/http"
	"runtime"
	"time"

	apierrors "github.com/hhftechnology/middleware-manager/api/errors"
	"github.com/hhftechnology/middleware-manager/internal/buildinfo"
	"github.com/hhftechnology/middleware-manager/internal/httpjson"
)

// Version is the release this binary belongs to, re-exported from
// internal/buildinfo so a client of this package does not have to import it.
const Version = buildinfo.Version

// readyCheckTimeout bounds the readiness probe. A probe that hangs is worse
// than one that fails: an orchestrator waiting on it cannot tell the service is
// unhealthy, so every check it makes has a deadline.
const readyCheckTimeout = 3 * time.Second

// health answers whether the process is alive, and nothing else.
//
// Liveness and readiness are different questions and had been answered by one
// endpoint. Liveness must not depend on the database or on the upstream data
// source: if it did, a database locked by a long write, or an upstream that is
// down, would make an orchestrator kill and restart a process that was working
// correctly and would have recovered on its own. This is why the container's
// health check stays on this endpoint.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	httpjson.Write(w, http.StatusOK, map[string]interface{}{"status": "ok"})
}

// ready answers whether the process can currently serve requests properly: the
// database responds, and the active data source is reachable.
//
// It reports every check rather than stopping at the first failure, because
// "not ready" on its own does not say what to fix. A failure is a 503, which is
// what a load balancer needs in order to stop sending traffic without the
// process being restarted.
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), readyCheckTimeout)
	defer cancel()

	checks := map[string]string{}
	ok := true

	// Each check reports "ok" or "failed" and nothing more. The reason goes to
	// the log with the request id: this endpoint is unauthenticated, and the
	// reasons here name the data source's address and the database's path.
	// An orchestrator asks every few seconds, so a check that keeps failing is
	// a warning once, then debug, and its first pass after that is info.
	fail := func(check string, err error) {
		checks[check] = "failed"
		ok = false
		slog.Log(r.Context(), s.readiness.Failed(check, err), "readiness check failed",
			slog.String("check", check),
			slog.String("request_id", apierrors.RequestIDFrom(r.Context())),
			slog.String("error", err.Error()),
		)
	}
	pass := func(check string) {
		checks[check] = "ok"
		if level, back := s.readiness.Succeeded(check); back {
			slog.Log(r.Context(), level, "readiness check passes again", slog.String("check", check))
		}
	}

	if err := s.db.PingContext(ctx); err != nil {
		fail("database", err)
	} else {
		pass("database")
	}

	source, err := s.configManager.GetActiveDataSourceConfig()
	switch {
	case err != nil:
		fail("data_source", err)
	default:
		if err := s.configManager.TestDataSourceConnectionContext(ctx, source); err != nil {
			fail("data_source", err)
		} else {
			pass("data_source")
		}
	}

	status := http.StatusOK
	state := "ready"
	if !ok {
		status = http.StatusServiceUnavailable
		state = "not_ready"
	}
	httpjson.Write(w, status, map[string]interface{}{"status": state, "checks": checks})
}

// version reports what is running, so an operator comparing a deployment
// against a release does not have to infer it from an image tag.
func (s *Server) version(w http.ResponseWriter, r *http.Request) {
	httpjson.Write(w, http.StatusOK, map[string]interface{}{
		"version":    Version,
		"commit":     buildinfo.Revision(),
		"built_at":   buildinfo.Built(),
		"go_version": runtime.Version(),
	})
}
