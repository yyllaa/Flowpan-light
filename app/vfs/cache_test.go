package vfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

func testDisk(t *testing.T, limit int64) *diskCache {
	t.Helper()
	d, err := newDiskCache(t.TempDir(), limit)
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.space = func(string, uint64) bool { return true }
	d.mu.Unlock()
	t.Cleanup(func() { close(d.stop); <-d.done })
	return d
}

func testCachedReader(t *testing.T, d *diskCache, scope string, client *http.Client, resolve func(context.Context, string, bool) (string, error)) *Reader {
	t.Helper()
	r := NewReader(client, resolve, 4, 4)
	r.memory = newMemoryCache(8)
	sum := sha256.Sum256([]byte(scope))
	r.disk, r.diskScope = d, hex.EncodeToString(sum[:])
	t.Cleanup(r.Close)
	return r
}

func waitDisk(t *testing.T, d *diskCache, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		d.mu.Lock()
		n := len(d.entries)
		d.mu.Unlock()
		if n == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("disk entries=%d want=%d", n, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func cacheRead(t *testing.T, r *Reader, e core.CloudIndexEntry, offset int64, want string) {
	t.Helper()
	b := make([]byte, len(want))
	if n, err := r.Read(context.Background(), e, b, offset); err != nil || n != len(b) || string(b) != want {
		t.Fatalf("read=%q n=%d err=%v", b, n, err)
	}
}

func TestTierCacheDiskHitAfterMemoryEvictionAndReaderRestart(t *testing.T) {
	d := testDisk(t, 4096)
	var cdn, resolves atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		cdn.Add(1)
		if req.UserAgent() != UserAgent || req.Method != "GET" {
			t.Errorf("UA/method mismatch")
		}
		http.ServeContent(w, req, "file", time.Time{}, bytes.NewReader([]byte("aaaabbbbcccc")))
	}))
	defer s.Close()
	r := testCachedReader(t, d, "account-1\x00"+UserAgent, s.Client(), func(context.Context, string, bool) (string, error) { resolves.Add(1); return s.URL, nil })
	e := core.CloudIndexEntry{ID: 1, Size: 12, SHA1: "v1", Pickcode: "pc"}
	cacheRead(t, r, e, 0, "aaaa")
	cacheRead(t, r, e, 4, "bbbb")
	waitDisk(t, d, 2)
	cacheRead(t, r, e, 0, "aaaa")
	if cdn.Load() != 2 || resolves.Load() != 2 {
		t.Fatal("disk hit requested URL/CDN", cdn.Load(), resolves.Load())
	}
	r.Close()
	r2 := testCachedReader(t, d, "account-1\x00"+UserAgent, s.Client(), func(context.Context, string, bool) (string, error) {
		t.Error("expired URL resolved despite disk hit")
		return "", fmt.Errorf("expired")
	})
	cacheRead(t, r2, e, 4, "bbbb")
	// Reopen the actual persisted files, not just the in-memory disk index.
	other, err := newDiskCache(d.dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(other.stop); <-other.done })
	r3 := testCachedReader(t, other, "account-1\x00"+UserAgent, s.Client(), func(context.Context, string, bool) (string, error) {
		t.Error("persisted hit resolved URL")
		return "", fmt.Errorf("expired")
	})
	cacheRead(t, r3, e, 0, "aaaa")
	t.Log("TIER_HIT cold_blocks=2 CDN=2 memory_eviction_reread=0_API_0_CDN reader_restart=0_API_0_CDN disk_index_reopen=0_API_0_CDN")
}

func TestTierCacheMemoryGlobalBudgetIdleAndClose(t *testing.T) {
	m := newMemoryCache(8)
	k1 := memoryKey{1, chunkKey{id: 1}}
	k2 := memoryKey{2, chunkKey{id: 1}}
	k3 := memoryKey{2, chunkKey{id: 2}}
	m.put(k1, []byte("aaaa"), 8)
	m.put(k2, []byte("bbbb"), 8)
	m.put(k3, []byte("cccc"), 8)
	if m.used != 8 || m.get(k1) != nil || string(m.get(k2)) != "bbbb" {
		t.Fatal("shared ceiling/LRU")
	}
	m.mu.Lock()
	el := m.items[k2]
	b := el.Value.(memoryBlock)
	b.at = time.Now().Add(-61 * time.Second)
	el.Value = b
	m.mu.Unlock()
	if m.get(k2) != nil {
		t.Fatal("idle memory hit")
	}
	m.sweep(time.Now().Add(61 * time.Second))
	if m.used != 0 || len(m.items) != 0 || len(m.owners) != 0 {
		t.Fatal("idle memory retained")
	}
	r := NewReader(http.DefaultClient, nil, 4, 8)
	r.memory = m
	m.put(memoryKey{r.owner, chunkKey{id: 1}}, []byte("data"), 8)
	r.Close()
	if m.used != 0 {
		t.Fatal("close retained owner data")
	}
	if MemoryCacheLimit != 1<<30 {
		t.Fatal("wrong process limit")
	}
	t.Log("MEMORY_BUDGET process_limit=1073741824 scaled_limit=8 multi_owner_peak=8 idle_60s=discard close=discard")
}

func TestTierCacheDiskTTLTouchCorruptionAndCapacity(t *testing.T) {
	d := testDisk(t, 2*(4+diskHeaderSize))
	r := testCachedReader(t, d, "account-ttl", http.DefaultClient, nil)
	job := func(id int64, data string) diskJob {
		key := chunkKey{id: id, size: 4, sha: "s", pickcode: "pc"}
		name, inode := r.diskIdentity(key)
		return diskJob{name: name, inode: inode, generation: d.generation(inode), data: []byte(data), at: time.Now()}
	}
	a, b, c := job(1, "aaaa"), job(2, "bbbb"), job(3, "cccc")
	d.write(a)
	d.write(b)
	d.mu.Lock()
	old := d.entries[a.name]
	old.at = time.Now().Add(-14 * time.Minute)
	d.entries[a.name] = old
	d.mu.Unlock()
	d.touch(a.name)
	d.write(c)
	d.mu.Lock()
	_, keep := d.entries[a.name]
	_, evict := d.entries[b.name]
	used := d.used
	d.mu.Unlock()
	if !keep || evict || used > d.limit {
		t.Fatal("disk LRU/touch/capacity", keep, evict, used)
	}
	if !bytes.Equal(d.get(a.name, a.inode, a.generation, 4), []byte("aaaa")) {
		t.Fatal("disk read")
	}
	f, err := os.OpenFile(filepath.Join(d.dir, a.name), os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte("x"), diskHeaderSize)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if d.get(a.name, a.inode, a.generation, 4) != nil {
		t.Fatal("corrupt payload accepted")
	}
	d.mu.Lock()
	e := d.entries[c.name]
	e.at = time.Now().Add(-DiskCacheTTL - time.Second)
	d.entries[c.name] = e
	d.mu.Unlock()
	if d.get(c.name, c.inode, c.generation, 4) != nil {
		t.Fatal("expired payload served")
	}
	waitDisk(t, d, 0)
	// Expiry while idle is removed by the local sweeper without any read.
	d.write(a)
	d.mu.Lock()
	d.pruneLocked(time.Now().Add(DiskCacheTTL+time.Second), 0)
	d.mu.Unlock()
	waitDisk(t, d, 0)
	t.Log("DISK_POLICY idle_TTL_seconds=900 access=renewed capacity=bounded oldest=evicted corruption=rejected idle_sweep=deleted")
}

func TestTierCacheAccountUAAndVersionIsolation(t *testing.T) {
	d := testDisk(t, 4096)
	r := testCachedReader(t, d, "account-1\x00"+UserAgent, http.DefaultClient, nil)
	key := chunkKey{id: 1, size: 4, sha: "one", pickcode: "pc"}
	name, inode := r.diskIdentity(key)
	d.write(diskJob{name: name, inode: inode, data: []byte("aaaa"), at: time.Now()})
	for _, scope := range []string{"account-2\x00" + UserAgent, "account-1\x00PlayerUA"} {
		other := testCachedReader(t, d, scope, http.DefaultClient, nil)
		n, i := other.diskIdentity(key)
		if d.get(n, i, 0, 4) != nil || n == name {
			t.Fatal("account/UA collision")
		}
	}
	for _, changed := range []chunkKey{{id: 1, size: 4, sha: "two", pickcode: "pc"}, {id: 1, size: 5, sha: "one", pickcode: "pc"}, {id: 1, size: 4, sha: "one", pickcode: "other"}, {id: 1, size: 4, pickcode: "pc", updated: 1}, {id: 1, size: 4, pickcode: "pc", updated: 2}} {
		n, _ := r.diskIdentity(changed)
		if n == name {
			t.Fatal("version collision")
		}
	}
	unknown1, _ := r.diskIdentity(chunkKey{id: 2, size: 4, pickcode: "pc", updated: 1})
	unknown2, _ := r.diskIdentity(chunkKey{id: 2, size: 4, pickcode: "pc", updated: 2})
	if unknown1 == unknown2 {
		t.Fatal("unknown SHA mtime collision")
	}
	r.Invalidate(1)
	d.write(diskJob{name: name, inode: inode, generation: 0, data: []byte("old!"), at: time.Now()})
	waitDisk(t, d, 0)
	t.Log("CACHE_IDENTITY account=isolated exact_UA=isolated size_SHA_pickcode_geometry_mtime=versioned invalidated_queued_write=rejected")
}

func TestTierCacheDiskSpaceFailureAndQueueBound(t *testing.T) {
	d := testDisk(t, 4096)
	r := testCachedReader(t, d, "space", http.DefaultClient, nil)
	name, inode := r.diskIdentity(chunkKey{id: 1, size: 4})
	d.mu.Lock()
	d.space = func(string, uint64) bool { return false }
	d.mu.Unlock()
	d.write(diskJob{name: name, inode: inode, data: []byte("data"), at: time.Now()})
	waitDisk(t, d, 0)
	d.mu.Lock()
	for i := 0; i < 100; i++ {
		d.enqueue(diskJob{name: name, inode: inode, data: []byte("data"), at: time.Now()})
	}
	n := len(d.queue)
	d.mu.Unlock()
	if n > 8 {
		t.Fatal("unbounded disk queue", n)
	}
	d2 := testDisk(t, 4096)
	if err := os.Remove(d2.dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d2.dir, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	r2 := testCachedReader(t, d2, "write-failure", http.DefaultClient, nil)
	name, inode = r2.diskIdentity(chunkKey{id: 1, size: 4})
	d2.write(diskJob{name: name, inode: inode, data: []byte("data"), at: time.Now()})
	waitDisk(t, d2, 0)
	t.Log("DISK_FAILURE low_space=skip write_error=skip queued_blocks_max=8 no_unbounded_backlog=true")
}
