package services

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/hhftechnology/middleware-manager/internal/logging"
	"github.com/hhftechnology/middleware-manager/models"
)

// logOutcome writes the outcome of one pass of a task that runs on a timer.
// A failure is written at the level failures gives it, so a data source that
// stays unreachable is reported once rather than on every pass. The first
// pass that works after a failure is written once, at info, so the log shows
// when the task came back. A pass that works after another that worked
// writes nothing. ctx is the request's when a request set the pass off, so
// the line carries its request id; a pass on a timer passes its own.
func logOutcome(ctx context.Context, failures *logging.Failures, key string, err error, failed, recovered string, args ...any) {
	if err != nil {
		attrs := append(append([]any{}, args...), slog.String("error", err.Error()))
		slog.Log(ctx, failures.Failed(key, err), failed, attrs...)
		return
	}
	if level, ok := failures.Succeeded(key); ok {
		slog.Log(ctx, level, recovered, args...)
	}
}

// notice writes something a pass of a recurring task found wrong with what it
// read, such as a stored row it had to skip. It is a warning on the pass where
// it first appears and debug while it repeats, so a problem that stays is in
// the log once rather than every few seconds. notices may be nil, which writes
// every notice as a warning.
func notice(notices *logging.Notices, key, msg string, args ...any) {
	level := notices.Level(key, msg+fmt.Sprint(args...), slog.LevelWarn)
	slog.Log(context.Background(), level, msg, args...)
}

// dataSourceAttrs names a data source in a log line by its type and address.
// Credentials stay out: the address is scrubbed of user information by the
// log handler, and the token and password are not passed at all.
func dataSourceAttrs(cfg models.DataSourceConfig) []any {
	return []any{slog.String("data_source", string(cfg.Type)), slog.String("url", cfg.URL)}
}
