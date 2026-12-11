package api

import (
	"context"
	"net/http"
	"runtime"
	"time"

	"github.com/gin-gonic/gin"
)

// Version is the release this binary belongs to.
//
// It is a plain constant rather than something stamped at build time, because
// the release number is a fact about the source: the changelog, the image tag
// and this string have to agree, and a value injected by whoever ran the build
// can disagree with the tree it was built from. Commit and BuildTime are the
// opposite case and are injected.
const Version = "5.0.0"

// Commit and BuildTime are set with -ldflags -X at build time and left empty
// otherwise, which is what a local `go build` or `go test` produces. An empty
// value is reported as "unknown" rather than guessed at.
var (
	Commit    = ""
	BuildTime = ""
)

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
func (s *Server) health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// ready answers whether the process can currently serve requests properly: the
// database responds, and the active data source is reachable.
//
// It reports every check rather than stopping at the first failure, because
// "not ready" on its own does not say what to fix. A failure is a 503, which is
// what a load balancer needs in order to stop sending traffic without the
// process being restarted.
func (s *Server) ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), readyCheckTimeout)
	defer cancel()

	checks := gin.H{}
	ok := true

	if err := s.db.PingContext(ctx); err != nil {
		checks["database"] = err.Error()
		ok = false
	} else {
		checks["database"] = "ok"
	}

	source, err := s.configManager.GetActiveDataSourceConfig()
	switch {
	case err != nil:
		checks["data_source"] = err.Error()
		ok = false
	default:
		if err := s.configManager.TestDataSourceConnection(source); err != nil {
			checks["data_source"] = err.Error()
			ok = false
		} else {
			checks["data_source"] = "ok"
		}
	}

	status := http.StatusOK
	state := "ready"
	if !ok {
		status = http.StatusServiceUnavailable
		state = "not_ready"
	}
	c.JSON(status, gin.H{"status": state, "checks": checks})
}

// version reports what is running, so an operator comparing a deployment
// against a release does not have to infer it from an image tag.
func (s *Server) version(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"version":    Version,
		"commit":     orUnknown(Commit),
		"built_at":   orUnknown(BuildTime),
		"go_version": runtime.Version(),
	})
}

// orUnknown reports a value that was never stamped as unknown rather than as
// an empty string, which reads as a missing field.
func orUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}
