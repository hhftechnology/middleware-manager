package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRunRefusesWhatItCannotUse(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want int
	}{
		{name: "an unknown flag", args: []string{"-nope"}, want: 2},
		{name: "an address it cannot listen on", args: []string{"-addr", "256.0.0.1:0"}, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if got := run(context.Background(), tt.args, io.Discard, &stderr); got != tt.want {
				t.Fatalf("run(%v) = %d, want %d; stderr: %s", tt.args, got, tt.want, stderr.String())
			}
		})
	}
}

// TestRunServesUntilCancelled reads the address from the first line, makes one
// request, then cancels and expects a clean exit.
func TestRunServesUntilCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stdoutReader, stdoutWriter := io.Pipe()
	exited := make(chan int, 1)
	go func() {
		exited <- run(ctx, []string{"-pangolin-down"}, stdoutWriter, io.Discard)
		stdoutWriter.Close()
	}()

	line, err := bufio.NewReader(stdoutReader).ReadString('\n')
	if err != nil {
		t.Fatalf("read the address line: %v", err)
	}
	base := strings.TrimSpace(line)

	resp, err := http.Get(base + "/api/v1/traefik-config")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("Pangolin with -pangolin-down = %d, want 502", resp.StatusCode)
	}

	cancel()
	go func() { _, _ = io.Copy(io.Discard, stdoutReader) }()
	if code := <-exited; code != 0 {
		t.Fatalf("run() after cancel = %d, want 0", code)
	}
}
