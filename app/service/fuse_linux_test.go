//go:build linux

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/p115"
	"flowpan/app/vfs"
)

// Real kernel FUSE test, opt-in because CI needs /dev/fuse and mount capability.
// All cloud/content endpoints are local fixtures; no account or cloud reads.
func TestFuseKernelIntegration(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_INTEGRATION") != "1" {
		t.Skip("set FLOWPAN_FUSE_INTEGRATION=1 with /dev/fuse and mount capability")
	}
	v, source := fixtureFuse(t)
	data := bytes.Repeat([]byte("0123456789abcdef"), 16384)
	var contentCalls atomic.Int32
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contentCalls.Add(1)
		http.ServeContent(w, r, "movie", time.Time{}, bytes.NewReader(data))
	}))
	defer cdn.Close()
	v.reader = vfs.NewReader(cdn.Client(), func(context.Context, string, bool) (string, error) { return cdn.URL, nil }, 65536, 131072)
	source.events = []p115.LifeEvent{{ID: 101, Type: 2, FileID: 30, ParentID: 20, FileName: "movie.mkv", Pickcode: "pc", Size: int64(len(data)), SHA1: "fixture", FileCategory: 1}}
	if err := syncFixtureFuse(v, context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	point := t.TempDir()
	mount, err := vfs.Mount(ctx, point, v, false)
	if err != nil {
		t.Fatal(err)
	}
	unmounted := false
	defer func() {
		if !unmounted {
			_ = mount.Unmount()
			mount.Wait()
		}
	}()
	file := filepath.Join(point, "sub", "movie.mkv")
	for i := 0; i < 20; i++ {
		if _, err := os.ReadDir(point); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(file)
		if err != nil || st.Size() != int64(len(data)) {
			t.Fatal(st, err)
		}
		fd, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		fd.Close()
	}
	if contentCalls.Load() != 0 {
		t.Fatal("metadata/open requested cloud bytes", contentCalls.Load())
	}
	fd, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 16)
	if _, err := fd.ReadAt(b, 3); err != nil || !bytes.Equal(b, data[3:19]) {
		t.Fatal(string(b), err)
	}
	if _, err := fd.ReadAt(b, 131075); err != nil || !bytes.Equal(b, data[131075:131091]) {
		t.Fatal(string(b), err)
	}
	fd.Close()
	if contentCalls.Load() != 2 {
		t.Fatal("random seek expected two chunks", contentCalls.Load())
	}
	v.reader.Invalidate(30)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fd, err := os.Open(file)
			if err != nil {
				t.Error(err)
				return
			}
			defer fd.Close()
			b := make([]byte, 16)
			if _, err := io.ReadFull(fd, b); err != nil || !bytes.Equal(b, data[:16]) {
				t.Error(err, string(b))
			}
		}()
	}
	close(start)
	wg.Wait()
	if contentCalls.Load() != 3 {
		t.Fatal("concurrent kernel reads not coalesced", contentCalls.Load())
	}
	if fd, err := os.OpenFile(file, os.O_WRONLY, 0); err == nil {
		fd.Close()
		t.Fatal("write open accepted")
	}
	if err := os.Remove(file); err == nil {
		t.Fatal("read-only filesystem accepted delete")
	}
	source.events = append(source.events, p115.LifeEvent{ID: 102, Type: 20, FileID: 20, ParentID: 10, FileName: "renamed"})
	if err := syncFixtureFuse(v, ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("old rename path visible", err)
	}
	renamed := filepath.Join(point, "renamed", "movie.mkv")
	if _, err := os.Stat(renamed); err != nil {
		t.Fatal(err)
	}
	source.events = append(source.events, p115.LifeEvent{ID: 103, Type: 22, FileID: 30})
	if err := syncFixtureFuse(v, ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(renamed); !os.IsNotExist(err) {
		t.Fatal("deleted file visible", err)
	}
	if contentCalls.Load() != 3 {
		t.Fatal("metadata sync read content", contentCalls.Load())
	}
	if err := mount.Unmount(); err != nil {
		t.Fatal(err)
	}
	mount.Wait()
	unmounted = true
	entries, err := os.ReadDir(point)
	if err != nil || len(entries) != 0 {
		t.Fatal("mount not restored to empty directory", entries, err)
	}
	t.Log("KERNEL_FUSE_OK metadata_and_open_ranges=0 seek_ranges=2 concurrent16_total_ranges=3 writes=EROFS rename=visible delete=visible unmount=empty")
}
