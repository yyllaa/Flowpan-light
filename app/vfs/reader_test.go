package vfs

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestReaderLazySingleflightSeekLRUAndInvalidation(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 16384)
	var calls, resolve atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(20 * time.Millisecond)
		if r.Method != "GET" || r.UserAgent() != UserAgent {
			t.Errorf("unexpected request %s ua=%s", r.Method, r.UserAgent())
		}
		http.ServeContent(w, r, "movie", time.Time{}, bytes.NewReader(data))
	}))
	defer s.Close()
	r := NewReader(s.Client(), func(context.Context, string, bool) (string, error) { resolve.Add(1); return s.URL, nil }, 64<<10, 128<<10)
	e := core.CloudIndexEntry{ID: 1, Size: int64(len(data)), Pickcode: "pc", SHA1: "sha"}
	if calls.Load() != 0 || resolve.Load() != 0 {
		t.Fatal("eager content request")
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			b := make([]byte, 4096)
			n, err := r.Read(context.Background(), e, b, 5)
			if err != nil || n != len(b) || !bytes.Equal(b, data[5:5+len(b)]) {
				t.Errorf("read n=%d err=%v", n, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if calls.Load() != 1 || resolve.Load() != 1 {
		t.Fatal("duplicate cold reads", calls.Load(), resolve.Load())
	}
	b := make([]byte, 100)
	for _, offset := range []int64{1, 65536, 131072, 65536} {
		if _, err := r.Read(context.Background(), e, b, offset); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("seek/cache count=%d", calls.Load())
	}
	if _, err := r.Read(context.Background(), e, b, 0); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 4 {
		t.Fatal("LRU did not evict oldest chunk")
	}
	r.Invalidate(e.ID)
	if _, err := r.Read(context.Background(), e, b, 0); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 5 {
		t.Fatal("changed file kept stale cache")
	}
	if n, err := r.Read(context.Background(), e, b, e.Size); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if calls.Load() != 5 {
		t.Fatal("EOF requested content")
	}
	t.Log("24 cold reads: ranges=1; cached read=0 additional; seek+LRU total=4; invalidation total=5; EOF=0 additional")
}

func TestReaderValidatesRangeAndRefreshesForbiddenURLOnce(t *testing.T) {
	var resolves, fresh, calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/old" {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/bad" {
			w.WriteHeader(200)
			fmt.Fprint(w, "bad")
			return
		}
		w.Header().Set("Content-Range", "bytes 0-3/4")
		w.WriteHeader(206)
		fmt.Fprint(w, "good")
	}))
	defer s.Close()
	r := NewReader(s.Client(), func(_ context.Context, _ string, force bool) (string, error) {
		resolves.Add(1)
		if force {
			fresh.Add(1)
			return s.URL + "/new", nil
		}
		return s.URL + "/old", nil
	}, 65536, 65536)
	b := make([]byte, 4)
	e := core.CloudIndexEntry{ID: 1, Size: 4, Pickcode: "pc"}
	if n, err := r.Read(context.Background(), e, b, 0); err != nil || n != 4 || string(b) != "good" {
		t.Fatal(n, err, string(b))
	}
	if calls.Load() != 2 || resolves.Load() != 2 || fresh.Load() != 1 {
		t.Fatal("refresh was not bounded")
	}
	bad := NewReader(s.Client(), func(context.Context, string, bool) (string, error) { return s.URL + "/bad", nil }, 65536, 65536)
	e.Size = 100000
	if _, err := bad.Read(context.Background(), e, b, 65536); err == nil {
		t.Fatal("accepted server ignoring Range")
	}
}

func TestReaderWaiterCancellationDoesNotCancelSharedRead(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.Header().Set("Content-Range", "bytes 0-3/4")
		w.WriteHeader(206)
		fmt.Fprint(w, "test")
	}))
	defer s.Close()
	r := NewReader(s.Client(), func(context.Context, string, bool) (string, error) { return s.URL, nil }, 65536, 65536)
	e := core.CloudIndexEntry{ID: 1, Size: 4, Pickcode: "pc"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := r.Read(ctx, e, make([]byte, 4), 0); done <- err }()
	<-started
	// Keep another actual waiter attached before cancelling the first one.
	second := make(chan error, 1)
	go func() {
		b := make([]byte, 4)
		_, err := r.Read(context.Background(), e, b, 0)
		if err == nil && string(b) != "test" {
			err = fmt.Errorf("bad shared data")
		}
		second <- err
	}()
	deadline := time.Now().Add(time.Second)
	for {
		r.mu.Lock()
		joined := false
		for _, run := range r.runs {
			joined = run.waiters == 2
		}
		r.mu.Unlock()
		if joined {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second waiter not attached")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatal(err)
	}
	close(release)
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 4)
	if _, err := r.Read(context.Background(), e, b, 0); err != nil || string(b) != "test" {
		t.Fatal(err, string(b))
	}
}

func TestReaderBoundsConcurrencyAndRejectsInvalidatedInflightCache(t *testing.T) {
	var active, peak, calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		now := active.Add(1)
		defer active.Add(-1)
		for {
			old := peak.Load()
			if now <= old || peak.CompareAndSwap(old, now) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		w.Header().Set("Content-Range", "bytes 0-3/4")
		w.WriteHeader(206)
		fmt.Fprint(w, "data")
	}))
	defer s.Close()
	r := NewReader(s.Client(), func(context.Context, string, bool) (string, error) { return s.URL, nil }, 65536, 65536)
	var wg sync.WaitGroup
	for i := int64(1); i <= 8; i++ {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			if _, err := r.Read(context.Background(), core.CloudIndexEntry{ID: id, Pickcode: fmt.Sprint(id), Size: 4}, make([]byte, 4), 0); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if calls.Load() != 8 || peak.Load() > 2 {
		t.Fatal("unbounded content concurrency", calls.Load(), peak.Load())
	}
	t.Logf("8 different files: range_requests=%d peak_concurrency=%d", calls.Load(), peak.Load())
	started, release := make(chan struct{}), make(chan struct{})
	var version atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := version.Add(1)
		if n == 1 {
			close(started)
			<-release
		}
		w.Header().Set("Content-Range", "bytes 0-3/4")
		w.WriteHeader(206)
		if n == 1 {
			fmt.Fprint(w, "old!")
		} else {
			fmt.Fprint(w, "new!")
		}
	}))
	defer other.Close()
	r = NewReader(other.Client(), func(context.Context, string, bool) (string, error) { return other.URL, nil }, 65536, 65536)
	e := core.CloudIndexEntry{ID: 1, Pickcode: "pc", Size: 4}
	done := make(chan struct{})
	go func() { defer close(done); _, _ = r.Read(context.Background(), e, make([]byte, 4), 0) }()
	<-started
	r.Invalidate(e.ID)
	close(release)
	<-done
	b := make([]byte, 4)
	if _, err := r.Read(context.Background(), e, b, 0); err != nil || string(b) != "new!" || version.Load() != 2 {
		t.Fatal("stale in-flight content cached", string(b), err, version.Load())
	}
}
