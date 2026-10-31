package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRE0NetworkConnectionReuseAndDiagnostics(t *testing.T) {
	peers := map[string]bool{}
	var mu sync.Mutex
	var logs []string
	f := re0Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		peers[r.RemoteAddr] = true
		mu.Unlock()
		fmt.Fprint(w, `{"code":200,"success":true,"data":{"ok":true}}`)
	})
	f.SetLogger(func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) })
	for i := 0; i < 3; i++ {
		if _, err := f.RE0Action(context.Background(), "me", "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(peers) != 1 {
		t.Fatalf("three account reads opened %d connections; want 1", len(peers))
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "reused=true") || !strings.Contains(joined, "phase=body status=200") || strings.Contains(joined, "old-access") || strings.Contains(joined, "127.0.0.1") {
		t.Fatal(joined)
	}
	t.Logf("account requests=3; TCP connections=%d; reused=true; credentials absent", len(peers))
}

func TestRE0NetworkReadRetriesAndBoundedFailure(t *testing.T) {
	for _, action := range []string{"me", "resources"} {
		t.Run(action, func(t *testing.T) {
			var calls atomic.Int32
			f := re0Fixture(t, func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					conn, _, _ := w.(http.Hijacker).Hijack()
					conn.Close()
					return
				}
				fmt.Fprint(w, `{"code":200,"success":true,"data":{}}`)
			})
			if _, err := f.RE0Action(context.Background(), action, "movie", "123", ""); err != nil || calls.Load() != 2 {
				t.Fatal(err, calls.Load())
			}
			t.Logf("%s: EOF then success; outbound calls=%d", action, calls.Load())
		})
	}
	var calls atomic.Int32
	f := re0Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(502)
		fmt.Fprint(w, `{"code":502,"message":"fixture gateway failure"}`)
	})
	if _, err := f.RE0Action(context.Background(), "me", "", "", ""); err == nil || calls.Load() != 3 {
		t.Fatal(err, calls.Load())
	}
	t.Logf("persistent 502: outbound calls=%d; stopped", calls.Load())
}

func TestRE0NetworkDoesNotReplayMutations(t *testing.T) {
	for _, action := range []string{"checkin", "unlock"} {
		t.Run(action, func(t *testing.T) {
			var calls atomic.Int32
			f := re0Fixture(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				conn, _, _ := w.(http.Hijacker).Hijack()
				conn.Close()
			})
			_, err := f.RE0Action(context.Background(), action, "", "", "fixture-slug")
			if err == nil || calls.Load() != 1 {
				t.Fatal("ambiguous mutation replayed", err, calls.Load())
			}
			if strings.Contains(err.Error(), "old-access") || strings.Contains(err.Error(), "127.0.0.1") {
				t.Fatal("request details leaked", err)
			}
			t.Logf("%s: EOF; outbound calls=%d; no replay", action, calls.Load())
		})
	}
}

func TestRE0NetworkCancellationAndAuthFailures(t *testing.T) {
	var calls atomic.Int32
	f := re0Fixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(403)
		fmt.Fprint(w, `{"code":403,"message":"denied"}`)
	})
	_, err := f.RE0Action(context.Background(), "me", "", "", "")
	if err == nil || calls.Load() != 1 {
		t.Fatal("auth denial retried", err, calls.Load())
	}
	f = re0Fixture(t, func(w http.ResponseWriter, r *http.Request) { io.Copy(io.Discard, r.Body); <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = f.RE0Action(ctx, "me", "", "", "")
	if err == nil || time.Since(start) > time.Second {
		t.Fatal("cancellation ignored", err, time.Since(start))
	}
}

func TestRE0NetworkProxyChangeTakesEffect(t *testing.T) {
	var origin, first, second atomic.Int32
	f := re0Fixture(t, func(w http.ResponseWriter, r *http.Request) { origin.Add(1); fmt.Fprint(w, `{"code":200,"data":{}}`) })
	proxy := func(counter *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			counter.Add(1)
			if !r.URL.IsAbs() {
				t.Error("proxy did not receive absolute URL")
			}
			fmt.Fprint(w, `{"code":200,"success":true,"data":{}}`)
		}))
	}
	a, b := proxy(&first), proxy(&second)
	defer a.Close()
	defer b.Close()
	setProxy := func(value string) { f.configMu.Lock(); f.config.HTTPProxy = value; f.configMu.Unlock() }
	setProxy(a.URL)
	for i := 0; i < 2; i++ {
		if _, err := f.RE0Action(context.Background(), "me", "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	setProxy(b.URL)
	if _, err := f.RE0Action(context.Background(), "me", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if first.Load() != 2 || second.Load() != 1 || origin.Load() != 0 {
		t.Fatal(first.Load(), second.Load(), origin.Load())
	}
	t.Log("proxy change: first=2 second=1 origin=0; no stale proxy reuse")
}
