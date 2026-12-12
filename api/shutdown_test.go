package api

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// TestServerStopDrainsRequestsInFlight covers what graceful means here: a
// request already being served runs to completion, and nothing new is
// accepted afterwards.
func TestServerStopDrainsRequestsInFlight(t *testing.T) {
	srv := newTestServer(t)

	serving := make(chan struct{})
	release := make(chan struct{})
	srv.router.GET("/api/slow-for-the-test", func(c *gin.Context) {
		close(serving)
		<-release
		c.String(http.StatusOK, "finished")
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("could not open a listener: %v", err)
	}
	address := "http://" + listener.Addr().String()

	served := make(chan error, 1)
	go func() {
		served <- srv.serve(listener)
	}()

	type result struct {
		status int
		body   string
		err    error
	}
	answered := make(chan result, 1)
	go func() {
		resp, err := http.Get(address + "/api/slow-for-the-test")
		if err != nil {
			answered <- result{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		answered <- result{status: resp.StatusCode, body: string(body), err: err}
	}()

	select {
	case <-serving:
	case <-time.After(30 * time.Second):
		t.Fatal("the request never reached the handler")
	}

	stopped := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		stopped <- srv.Stop(ctx)
	}()

	// Stop must not abandon the request that is running.
	select {
	case <-stopped:
		t.Fatal("Stop returned while a request was still being served")
	case <-time.After(100 * time.Millisecond):
	}

	close(release)

	select {
	case err := <-stopped:
		if err != nil {
			t.Errorf("Stop() error = %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Stop did not return after the request finished")
	}

	select {
	case got := <-answered:
		if got.err != nil {
			t.Fatalf("the in-flight request failed: %v", got.err)
		}
		if got.status != http.StatusOK || got.body != "finished" {
			t.Errorf("the in-flight request got %d %q, want 200 %q", got.status, got.body, "finished")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the in-flight request never completed")
	}

	// Serve returns once the listener is closed, and a shutdown is not an
	// error.
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("serve() error = %v, want nil after a shutdown", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not return after Stop")
	}

	resp, err := http.Get(address + "/health")
	if err == nil {
		resp.Body.Close()
		t.Error("the server still accepts connections after Stop")
	}
}

// TestServerStopWithNothingInFlight covers the ordinary case, and that a
// second Stop is harmless: the process may call it after Start has already
// returned on its own.
func TestServerStopWithNothingInFlight(t *testing.T) {
	srv := newTestServer(t)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("could not open a listener: %v", err)
	}
	served := make(chan error, 1)
	go func() {
		served <- srv.serve(listener)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := srv.Stop(ctx); err != nil {
		t.Errorf("Stop() error = %v", err)
	}
	if err := srv.Stop(ctx); err != nil {
		t.Errorf("a second Stop() error = %v", err)
	}

	select {
	case err := <-served:
		if err != nil {
			t.Errorf("serve() error = %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not return")
	}
}

// TestServerStartReportsAnUnusableAddress covers the failure main reports
// rather than exits on: the port is already taken.
func TestServerStartReportsAnUnusableAddress(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("could not open a listener: %v", err)
	}
	defer taken.Close()

	srv := newTestServer(t)
	srv.srv.Addr = taken.Addr().String()

	if err := srv.Start(); err == nil {
		t.Error("Start() returned no error for an address already in use")
	}
}
