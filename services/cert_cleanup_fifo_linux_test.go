//go:build linux

package services

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestDeletePreservesSpecialFileAndFinishesCleanup(t *testing.T) {
	cg, _, base := newCA(t, "")
	fifo := filepath.Join(base, "ca", crlFileName)
	if err := os.Remove(fifo); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cg.DeleteCA() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("CA cleanup blocked on a named pipe")
	}
	info, err := os.Lstat(fifo)
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("special file was removed or replaced: %v, %v", info, err)
	}
	if bundles := caFiles(t, base); len(bundles) != 0 {
		t.Errorf("ordinary CA bundles were not cleaned: %v", bundles)
	}
}
