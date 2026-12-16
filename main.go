// Command middleware-manager serves the Middleware Manager API and UI.
package main

import (
	"context"
	"flag"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/hhftechnology/middleware-manager/app"
	"github.com/hhftechnology/middleware-manager/internal/buildinfo"
	"github.com/hhftechnology/middleware-manager/internal/logging"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.LookupEnv, os.Stderr))
}

// run reads the command line and the environment, configures logging and runs
// the service until ctx ends. It returns the process's exit code.
func run(ctx context.Context, args []string, lookup func(string) (string, bool), stderr io.Writer) int {
	flags := flag.NewFlagSet("middleware-manager", flag.ContinueOnError)
	flags.SetOutput(stderr)
	debug := flags.Bool("debug", false, "Enable debug mode")
	if err := flags.Parse(args); err != nil {
		return 2
	}

	cfg := app.LoadConfig(lookup, *debug)

	// Before anything is logged. Every line the process writes goes through
	// this handler, the standard log package's included, so the level and the
	// redaction apply to all of it.
	logging.Configure(stderr, cfg.LogLevel, cfg.Debug)

	slog.Info("starting middleware manager",
		slog.String("version", buildinfo.Version),
		slog.String("commit", buildinfo.Revision()),
		slog.String("built", buildinfo.Built()),
	)

	if err := app.Run(ctx, cfg, nil); err != nil {
		slog.Error("middleware manager could not run", slog.String("error", err.Error()))
		return 1
	}
	return 0
}
