package vfs

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/audiobook"
	"flowpan/app/core"
)

func TestAudiobookFormatsRetainRequestedBlocks(t *testing.T) {
	for _, ext := range []string{".m4b", ".oga", ".aiff", ".aif", ".mka", ".caf", ".MP3", ".flac", ".ape", ".alac", ".dsf", ".dff", ".webm"} {
		t.Run(ext, func(t *testing.T) {
			name := "chapter" + ext
			if !audiobook.IsAudioFile(name) {
				t.Fatalf("audiobook scanner rejected %s", name)
			}
			d := testDisk(t, 4096)
			var requests atomic.Int32
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				requests.Add(1)
				http.ServeContent(w, req, name, time.Time{}, bytes.NewReader([]byte("aaaabbbb")))
			}))
			defer source.Close()
			r := testCachedReader(t, d, "audio", source.Client(), func(context.Context, string, bool) (string, error) { return source.URL, nil })
			e := core.CloudIndexEntry{ID: 1, Name: name, Size: 8, SHA1: "audio-v1", Pickcode: "pc"}
			cacheRead(t, r, e, 0, "aaaa")
			waitDisk(t, d, 1)
			r.Close()
			d.mu.Lock()
			d.pruneLocked(time.Now().Add(16*time.Minute), 0)
			d.mu.Unlock()
			reread := testCachedReader(t, d, "audio", source.Client(), func(context.Context, string, bool) (string, error) { return source.URL, nil })
			cacheRead(t, reread, e, 0, "aaaa")
			if requests.Load() != 1 {
				t.Fatalf("expired cache repeated CDN request: %d", requests.Load())
			}
			cacheRead(t, reread, e, 4, "bbbb")
			if requests.Load() != 2 {
				t.Fatalf("unread block must still be fetched on demand: %d", requests.Load())
			}
		})
	}
	if mediaFile("book.strm") || mediaFile("cover.jpg") || mediaFile("metadata.json") {
		t.Fatal("sidecar content must not enter retained media cache")
	}
	t.Log("AUDIO_CACHE formats=13 retained_reread_CDN=0 unread_block_CDN=1 sidecars=excluded")
}

func TestMediaCachePersistsReuseAcrossExpiryAndRestart(t *testing.T) {
	d := testDisk(t, 4096)
	var cdn, urls atomic.Int32
	payload := []byte("aaaabbbbcccc")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		cdn.Add(1)
		http.ServeContent(w, req, "song.flac", time.Time{}, bytes.NewReader(payload))
	}))
	defer s.Close()
	resolve := func(context.Context, string, bool) (string, error) { urls.Add(1); return s.URL, nil }
	r := testCachedReader(t, d, "account", s.Client(), resolve)
	e := core.CloudIndexEntry{ID: 1, Name: "song.flac", Path: "/music/song.flac", Size: 12, SHA1: "v1", Pickcode: "pc"}
	lookup := func(id int64) (core.CloudIndexEntry, bool) { return e, id == e.ID }
	cacheRead(t, r, e, 0, string(payload))
	waitDisk(t, d, 3)
	// Expire ordinary playback data and memory, without waiting 15 minutes.
	r.memory.sweep(time.Now().Add(2 * time.Hour))
	d.mu.Lock()
	for name, item := range d.entries {
		item.at = time.Now().Add(-24 * time.Hour)
		d.entries[name] = item
		if err := os.Chtimes(filepath.Join(d.dir, item.filename), item.at, item.at); err != nil {
			t.Fatal(err)
		}
	}
	d.pruneLocked(time.Now(), 0)
	d.mu.Unlock()
	cacheRead(t, r, e, 0, "aaaa")
	cacheRead(t, r, e, 0, "aaaa")
	report := r.CacheReport(lookup)
	if cdn.Load() != 3 || urls.Load() != 3 || report.CDNRequests != 3 || report.URLResolutions != 3 || report.DiskHits != 1 || report.MemoryHits != 1 || report.ReadBytes != 20 || report.ReusedBytes != 8 || report.ReuseRate != 40 || !report.Files[0].Complete || report.RetainedBytes != 12 {
		t.Fatalf("reuse counters/coverage: %+v files=%+v CDN=%d URL=%d", report, report.Files, cdn.Load(), urls.Load())
	}
	r.Close()
	other, err := newDiskCache(d.dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(other.stop); <-other.done })
	r2 := testCachedReader(t, other, "account", s.Client(), func(context.Context, string, bool) (string, error) {
		t.Error("persisted hit resolved URL")
		return "", fmt.Errorf("expired URL")
	})
	e.Name, e.Path = "renamed.flac", "/moved/renamed.flac"
	cacheRead(t, r2, e, 8, "cccc")
	report = r2.CacheReport(lookup)
	if report.DiskHits != 1 || report.CDNRequests != 0 || report.RetainedBytes != 12 || !report.Files[0].Complete || report.Files[0].Name != e.Name {
		t.Fatalf("restart/rename: %+v", report)
	}
	// A new content version must not claim the old byte ranges as cached.
	e.SHA1 = "v2"
	if report = r2.CacheReport(lookup); report.CachedFiles != 0 || report.RetainedBytes != 0 {
		t.Fatalf("stale coverage: %+v", report)
	}
	r2.Invalidate(e.ID)
	waitDisk(t, other, 0)
	t.Log("MEDIA_REUSE cold=3_CDN expired_24h_reread=0_CDN restart_rename=0_CDN rate=40% complete=verified content_change=invalidated")
}

func TestMediaCachePerFileBudgetNeverLimitsPlaybackReads(t *testing.T) {
	d := testDisk(t, 32<<20)
	r := testCachedReader(t, d, "budget", http.DefaultClient, nil)
	r.chunkBytes = 4 << 20
	data := bytes.Repeat([]byte("a"), int(r.chunkBytes))
	e := core.CloudIndexEntry{ID: 1, Name: "movie.mkv", Size: 12 << 20, SHA1: "v1", Pickcode: "pc"}
	var jobs []diskJob
	for off := int64(0); off < e.Size; off += r.chunkBytes {
		key := chunkKey{id: e.ID, size: e.Size, sha: e.SHA1, pickcode: e.Pickcode, offset: off}
		name, inode := r.diskIdentity(key)
		job := diskJob{name: name, inode: inode, data: data, at: time.Now(), retain: true, offset: off}
		d.write(job)
		jobs = append(jobs, job)
	}
	d.mu.Lock()
	d.pruneLocked(time.Now().Add(16*time.Minute), 0)
	d.mu.Unlock()
	report := r.CacheReport(func(id int64) (core.CloudIndexEntry, bool) { return e, id == e.ID })
	if report.RetainedBytes != MediaCacheFileLimit || report.Files[0].Complete || report.Files[0].CachedBytes != 8<<20 {
		t.Fatalf("budget: %+v", report)
	}
	// Ordinary offset remains readable and is not rejected by admission policy.
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		http.ServeContent(w, req, "movie", time.Time{}, bytes.NewReader(bytes.Repeat([]byte("a"), int(e.Size))))
	}))
	defer s.Close()
	r.client = s.Client()
	r.resolve = func(context.Context, string, bool) (string, error) { return s.URL, nil }
	cacheRead(t, r, e, 8<<20, "aaaa")
	if calls.Load() != 1 {
		t.Fatal("uncached seek did not use normal read")
	}
	t.Log("MEDIA_BUDGET retained=8MiB ordinary_expiry=15min uncached_seek=normal_CDN_read playback_bytes=correct")
}

func TestMediaCacheDiskWriteDoesNotHoldIndexOrResurrectInvalidation(t *testing.T) {
	d := testDisk(t, 4096)
	r := testCachedReader(t, d, "race", http.DefaultClient, nil)
	name, inode := r.diskIdentity(chunkKey{id: 1, size: 4, sha: "s"})
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	d.mu.Lock()
	d.space = func(string, uint64) bool { close(started); <-release; return true }
	d.mu.Unlock()
	go func() {
		d.write(diskJob{name: name, inode: inode, data: []byte("data"), at: time.Now(), retain: true})
		close(done)
	}()
	<-started
	invalidated := make(chan struct{})
	go func() { r.Invalidate(1); close(invalidated) }()
	select {
	case <-invalidated:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("slow disk held cache index lock")
	}
	close(release)
	<-done
	waitDisk(t, d, 0)
	t.Log("MEDIA_DISK slow_write=index_unblocked concurrent_invalidation=old_write_rejected")
}

func TestMediaCacheConcurrentIdenticalReadCountsOneCDN(t *testing.T) {
	d := testDisk(t, 4096)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		once.Do(func() { close(started) })
		<-release
		http.ServeContent(w, req, "song", time.Time{}, bytes.NewReader([]byte("aaaa")))
	}))
	defer s.Close()
	r := testCachedReader(t, d, "shared", s.Client(), func(context.Context, string, bool) (string, error) { return s.URL, nil })
	e := core.CloudIndexEntry{ID: 1, Name: "song.mp3", Size: 4, SHA1: "v1", Pickcode: "pc"}
	var wg sync.WaitGroup
	wg.Add(2)
	read := func() {
		defer wg.Done()
		b := make([]byte, 4)
		if n, err := r.Read(context.Background(), e, b, 0); err != nil || n != 4 || string(b) != "aaaa" {
			t.Errorf("read %q %d %v", b, n, err)
		}
	}
	go read()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		wg.Done()
		t.Fatal("local content source did not receive request")
	}
	go read()
	deadline := time.Now().Add(time.Second)
	for {
		r.mu.Lock()
		waiters := 0
		for _, run := range r.runs {
			waiters = run.waiters
		}
		r.mu.Unlock()
		if waiters == 2 {
			break
		}
		if time.Now().After(deadline) {
			close(release)
			t.Fatal("follower did not join")
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()
	report := r.CacheReport(func(id int64) (core.CloudIndexEntry, bool) { return e, id == 1 })
	if report.CDNRequests != 1 || report.SharedHits != 1 || report.ReusedBytes != 4 || report.ReuseRate != 50 {
		t.Fatalf("shared metrics %+v", report)
	}
	t.Log("MEDIA_CONCURRENT readers=2 CDN=1 shared_hit=1 reused_bytes=4 rate=50%")
}
