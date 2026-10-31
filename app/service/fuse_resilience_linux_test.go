//go:build linux

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/vfs"
)

func TestFuseNetworkRecoveryKernel(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_INTEGRATION") != "1" {
		t.Skip("kernel FUSE opt-in required")
	}
	v, _ := fixtureFuse(t)
	var requests atomic.Int32
	var online atomic.Bool
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !online.Load() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Range", "bytes 0-3/4")
		w.WriteHeader(206)
		fmt.Fprint(w, "data")
	}))
	defer cdn.Close()
	v.reader = vfs.NewReader(cdn.Client(), func(context.Context, string, bool) (string, error) { return cdn.URL, nil }, 65536, 65536)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	point := t.TempDir()
	m, err := vfs.Mount(ctx, point, v, false)
	if err != nil {
		t.Fatal(err)
	}
	unmounted := false
	defer func() {
		if !unmounted {
			_ = m.Unmount()
			m.Wait()
		}
	}()
	file := filepath.Join(point, "sub", "movie.mkv")
	start := time.Now()
	if _, err := os.ReadFile(file); err == nil {
		t.Fatal("read succeeded while offline")
	}
	if requests.Load() != 9 || time.Since(start) < 16*time.Second {
		t.Fatal(requests.Load(), time.Since(start))
	}
	if _, err := os.ReadDir(filepath.Join(point, "sub")); err != nil {
		t.Fatal("mount lost metadata after retries", err)
	}
	online.Store(true)
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "data" {
		t.Fatal(string(data), err)
	}
	if requests.Load() != 10 {
		t.Fatal(requests.Load())
	}
	if err := m.Unmount(); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	unmounted = true
	if entries, err := os.ReadDir(point); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	t.Log("KERNEL_NETWORK_RECOVERY offline_attempts=9 waits=8 interval=2s mount_after_exhaustion=alive metadata=retained next_read=data total_HTTP=10 unmount=empty")
}
