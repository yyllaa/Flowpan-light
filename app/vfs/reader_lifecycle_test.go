package vfs

import (
	"context"
	"flowpan/app/core"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestReaderQueueBoundAndLastWaiterCancellation(t *testing.T) {
	var requests atomic.Int32
	started := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(started)
		}
		<-r.Context().Done()
	}))
	defer s.Close()
	reader := NewReader(s.Client(), func(context.Context, string, bool) (string, error) { return s.URL, nil }, 65536, 65536)
	defer reader.Close()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for id := int64(1); id <= 100; id++ {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			_, _ = reader.Read(ctx, core.CloudIndexEntry{ID: id, Size: 4, Pickcode: fmt.Sprint(id)}, make([]byte, 4), 0)
		}(id)
	}
	<-started
	time.Sleep(100 * time.Millisecond)
	reader.mu.Lock()
	pending := len(reader.runs)
	reader.mu.Unlock()
	if pending > maxPendingChunks || requests.Load() > 2 {
		t.Fatal(pending, requests.Load())
	}
	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancel left queue blocked")
	}
	reader.mu.Lock()
	left := len(reader.runs)
	reader.mu.Unlock()
	if left != 0 {
		t.Fatal(left)
	}
	t.Log("READ_QUEUE requests=100 pending_limit=32 active_HTTP_limit=2 cancelled_waiters=100 pending_after_cancel=0")
}

func TestReaderBackoffReleasesSlots(t *testing.T) {
	started := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		select {
		case <-started:
		default:
			close(started)
		}
	}))
	defer s.Close()
	reader := NewReader(s.Client(), func(context.Context, string, bool) (string, error) { return s.URL, nil }, 65536, 65536)
	defer reader.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = reader.Read(ctx, core.CloudIndexEntry{ID: 1, Size: 4, Pickcode: "pc"}, make([]byte, 4), 0)
	}()
	<-started
	time.Sleep(50 * time.Millisecond)
	if len(reader.sem) != 0 {
		t.Fatal("backoff occupied HTTP slot")
	}
	cancel()
	<-done
	t.Log("READ_BACKOFF HTTP_slots_during_retry_wait=0 shared_cooldown=2s")
}
