// Command fakeupstream serves the fake Pangolin, Traefik API and plugin
// catalogue on one address, for the browser tests and for running the UI by
// hand without a real Pangolin.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hhftechnology/middleware-manager/internal/testutil/fakeupstream"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// run serves until ctx ends. It prints the address it listens on as its first
// line, so a caller that asked for port 0 learns the port.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("fakeupstream", flag.ContinueOnError)
	flags.SetOutput(stderr)
	addr := flags.String("addr", "127.0.0.1:0", "address to listen on")
	pangolinDown := flags.Bool("pangolin-down", false, "answer 502 on the Pangolin endpoint")
	if err := flags.Parse(args); err != nil {
		return 2
	}

	handler, err := fakeupstream.Handler(fakeupstream.Options{PangolinDown: *pangolinDown})
	var listener net.Listener
	if err == nil {
		listener, err = net.Listen("tcp", *addr)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "http://%s\n", listener.Addr())

	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	if serveErr := <-served; !errors.Is(serveErr, http.ErrServerClosed) {
		shutdownErr = errors.Join(shutdownErr, serveErr)
	}
	if shutdownErr != nil {
		fmt.Fprintln(stderr, shutdownErr)
		return 1
	}
	return 0
}
