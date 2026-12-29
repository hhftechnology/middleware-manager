package services

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// CodeRabbit's fourth review of PR 145: the base kept for a rebuild was not
// tied to the setup it was read under. When the cache was invalidated during
// the build, as a data-source change does, the rebuild merged the old
// source's answer again and published it as current. It now reads the source
// configured now.
func TestARebuildAfterAnInvalidationReadsTheSourceAgain(t *testing.T) {
	var switched atomic.Bool
	var hits atomic.Int32
	cp := omissionSetupServing(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		answer := omissionAnswer
		if switched.Load() {
			answer = strings.Replace(omissionAnswer, `"router-1":`, `"router-2":{"rule":"Host(`+"`new.example.com`"+`)","service":"app-svc"},"router-1":`, 1)
		}
		_, _ = w.Write([]byte(answer))
	})
	expireDuringFirstBuild(t, cp, func() {
		switched.Store(true)
		cp.InvalidateCache()
	})

	config, err := cp.GetMergedConfig(t.Context())
	if err != nil {
		t.Fatalf("GetMergedConfig() error = %v", err)
	}
	if _, ok := serveConfig(t, config).routers["router-2"]; !ok {
		t.Fatal("the answer is the old source's, want the one read after the invalidation")
	}
	if n := hits.Load(); n != 2 {
		t.Fatalf("Pangolin was asked %d times, want twice", n)
	}
}
