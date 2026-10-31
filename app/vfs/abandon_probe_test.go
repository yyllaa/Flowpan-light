package vfs

import (
	"context"
	"flowpan/app/core"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestReaderAbandonProbe(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		w.WriteHeader(503)
	}))
	defer s.Close()
	r := NewReader(s.Client(), func(context.Context, string, bool) (string, error) { return s.URL, nil }, 65536, 65536)
	defer r.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := r.Read(ctx, core.CloudIndexEntry{ID: 1, Size: 4, Pickcode: "pc"}, make([]byte, 4), 0)
		done <- err
	}()
	<-started
	cancel()
	<-done
	time.Sleep(2300 * time.Millisecond)
	retried := calls.Load() > 1
	legacy := os.Getenv("FLOWPAN_FUSE_EXPECT_LEGACY_ISOLATION") == "1"
	if retried != legacy {
		t.Fatal(calls.Load(), legacy)
	}
	t.Logf("ABANDON_PROBE orphan_retry=%t", retried)
}
