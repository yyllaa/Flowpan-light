package vfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestNetworkRetryBudgetClassificationAndCancellation(t *testing.T) {
	for _, err := range []error{io.EOF, io.ErrUnexpectedEOF, syscall.ECONNRESET, syscall.ECONNREFUSED, context.DeadlineExceeded, networkHTTPError(408), networkHTTPError(500), networkHTTPError(502), networkHTTPError(503), networkHTTPError(504)} {
		calls, waits := 0, 0
		got := retryNetwork(context.Background(), func() error { calls++; return err }, func(_ context.Context, delay time.Duration) error {
			if delay != 2*time.Second {
				t.Fatal(delay)
			}
			waits++
			return nil
		})
		if !errors.Is(got, err) || calls != 9 || waits != 8 {
			t.Fatalf("%v calls=%d waits=%d got=%v", err, calls, waits, got)
		}
	}
	for _, err := range []error{context.Canceled, networkHTTPError(401), networkHTTPError(403), networkHTTPError(404), networkHTTPError(429), errors.New("invalid range"), errors.New("code=99: login expired")} {
		calls := 0
		_ = retryNetwork(context.Background(), func() error { calls++; return err }, func(context.Context, time.Duration) error { t.Fatal("permanent error retried"); return nil })
		if calls != 1 {
			t.Fatal(calls)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	err := retryNetwork(ctx, func() error { calls++; return io.EOF }, func(ctx context.Context, _ time.Duration) error { cancel(); return waitNetworkRetry(ctx, time.Hour) })
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
	t.Log("RETRY_POLICY attempts=9 retries=8 interval=2s auth_and_429_attempts=1 cancellation=PASS")
}

func TestReaderNetworkEightRetriesSingleflightAndRecovery(t *testing.T) {
	var calls, resolves atomic.Int32
	var online atomic.Bool
	started := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		if !online.Load() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Range", "bytes 0-3/4")
		w.WriteHeader(206)
		fmt.Fprint(w, "data")
	}))
	defer s.Close()
	r := NewReader(s.Client(), func(context.Context, string, bool) (string, error) { resolves.Add(1); return s.URL, nil }, 65536, 65536)
	defer r.Close()
	e := core.CloudIndexEntry{ID: 1, Size: 4, Pickcode: "pc"}
	var wg sync.WaitGroup
	begin := time.Now()
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.Read(context.Background(), e, make([]byte, 4), 0)
			if err == nil {
				t.Error("accepted unavailable CDN")
			}
		}()
	}
	<-started
	wg.Wait()
	elapsed := time.Since(begin)
	if calls.Load() != 9 || resolves.Load() != 1 || elapsed < 16*time.Second {
		t.Fatal(calls.Load(), resolves.Load(), elapsed)
	}
	online.Store(true)
	b := make([]byte, 4)
	if n, err := r.Read(context.Background(), e, b, 0); err != nil || n != 4 || string(b) != "data" {
		t.Fatal(n, err, string(b))
	}
	if _, err := r.Read(context.Background(), e, b, 0); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 10 || resolves.Load() != 2 {
		t.Fatal(calls.Load(), resolves.Load())
	}
	t.Log("NETWORK_RECOVERY concurrent_readers=16 failed_attempts=9 retry_waits=8 interval=2s elapsed_at_least=16s later_read=PASS cached_additional_HTTP=0")
}

func TestReaderTruncatedChunkRetriesExactRangeAndCloseCancels(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=65536-65539" {
			t.Error(r.Header.Get("Range"))
		}
		w.Header().Set("Content-Range", "bytes 65536-65539/65540")
		w.WriteHeader(206)
		if calls.Add(1) == 1 {
			fmt.Fprint(w, "ba")
			return
		}
		fmt.Fprint(w, "good")
	}))
	defer s.Close()
	r := NewReader(s.Client(), func(context.Context, string, bool) (string, error) { return s.URL, nil }, 65536, 65536)
	defer r.Close()
	b := make([]byte, 4)
	e := core.CloudIndexEntry{ID: 1, Size: 65540, Pickcode: "pc"}
	if n, err := r.Read(context.Background(), e, b, 65536); err != nil || n != 4 || !bytes.Equal(b, []byte("good")) {
		t.Fatal(n, err, string(b))
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
	started := make(chan struct{})
	closed := NewReader(http.DefaultClient, func(context.Context, string, bool) (string, error) { close(started); return "", io.EOF }, 65536, 65536)
	done := make(chan error, 1)
	go func() { _, err := closed.Read(context.Background(), e, b, 0); done <- err }()
	<-started
	closed.Close()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("close left retry running")
	}
	t.Log("CHUNK_RECOVERY truncated_attempts=2 same_range=PASS partial_cache=discarded unmount_cancel=PASS")
}
