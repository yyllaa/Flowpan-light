//go:build linux

package vfs

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/core"
)

type cacheMountBackend struct {
	r *Reader
	e core.CloudIndexEntry
}

func (b *cacheMountBackend) Root() core.CloudIndexEntry {
	return core.CloudIndexEntry{ID: 1, Name: "root", IsDir: true}
}
func (b *cacheMountBackend) Get(id int64) (core.CloudIndexEntry, bool) {
	if id == 1 {
		return b.Root(), true
	}
	return b.e, id == b.e.ID
}
func (b *cacheMountBackend) Lookup(id int64, name string) (core.CloudIndexEntry, bool) {
	return b.e, id == 1 && name == b.e.Name
}
func (b *cacheMountBackend) List(id int64) []core.CloudIndexEntry {
	if id == 1 {
		return []core.CloudIndexEntry{b.e}
	}
	return nil
}
func (b *cacheMountBackend) Read(ctx context.Context, id int64, dest []byte, off int64) (int, error) {
	if id != b.e.ID {
		return 0, os.ErrNotExist
	}
	return b.r.Read(ctx, b.e, dest, off)
}
func (b *cacheMountBackend) CancelReads() { b.r.Close() }

func TestTierCacheRealFuseMount(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_CACHE_MOUNT_TEST") != "1" {
		t.Skip("opt-in /dev/fuse local fixture")
	}
	var calls, resolves atomic.Int32
	var content atomic.Value
	content.Store(bytes.Repeat([]byte("0123456789abcdef"), 16384))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.UserAgent() != UserAgent || r.Method != "GET" {
			t.Error("UA/method mismatch")
		}
		http.ServeContent(w, r, "media", time.Time{}, bytes.NewReader(content.Load().([]byte)))
	}))
	defer s.Close()
	d := testDisk(t, 8<<20)
	newReader := func() *Reader {
		r := testCachedReader(t, d, "mount-account\x00"+UserAgent, s.Client(), func(context.Context, string, bool) (string, error) { resolves.Add(1); return s.URL, nil })
		r.chunkBytes, r.capacity = 65536, 65536
		r.memory = newMemoryCache(1 << 20)
		return r
	}
	b := &cacheMountBackend{r: newReader(), e: core.CloudIndexEntry{ID: 2, ParentID: 1, Name: "media.bin", Size: int64(len(content.Load().([]byte))), Pickcode: "pc", SHA1: "v1"}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	point := t.TempDir()
	mount, err := Mount(ctx, point, b, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mount.Unmount(); mount.Wait() }()
	f, err := os.Open(filepath.Join(point, b.e.Name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Stat(); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 || resolves.Load() != 0 {
		t.Fatal("stat/open fetched remote content")
	}
	read := func(file *os.File, offset int64) {
		t.Helper()
		buf := make([]byte, 4096)
		n, err := file.ReadAt(buf, offset)
		want := content.Load().([]byte)[offset : offset+4096]
		if err != nil || n != len(buf) || !bytes.Equal(buf, want) {
			t.Fatalf("mounted read at %d n=%d err=%v", offset, n, err)
		}
	}
	read(f, 0)
	read(f, 65536)
	waitDisk(t, d, 2)
	read(f, 0)
	if calls.Load() != 2 || resolves.Load() != 2 {
		t.Fatal("mounted disk hit fetched remote", calls.Load(), resolves.Load())
	}
	b.r.Invalidate(b.e.ID)
	read(f, 0)
	waitDisk(t, d, 1)
	if calls.Load() != 3 {
		t.Fatal("invalidation retained old block")
	}
	f.Close()
	if err := mount.Unmount(); err != nil {
		t.Fatal(err)
	}
	mount.Wait()
	// A new Reader and a new kernel mount retain valid disk blocks, not memory.
	b2 := &cacheMountBackend{r: newReader(), e: b.e}
	point2 := t.TempDir()
	m2, err := Mount(ctx, point2, b2, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m2.Unmount(); m2.Wait() }()
	f2, err := os.Open(filepath.Join(point2, b2.e.Name))
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()
	read(f2, 0)
	if calls.Load() != 3 {
		t.Fatal("remount eagerly fetched")
	}
	t.Log(fmt.Sprintf("FUSE_MOUNT local_fixture=true stat_open=0_requests two_cold_blocks=2_CDN disk_reread=0_CDN invalidation=1_CDN remount_read=0_CDN UA=%s remote_account=NOT_USED", UserAgent))
}
