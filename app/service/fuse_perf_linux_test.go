//go:build linux

package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/vfs"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type perf100Transport struct {
	base            http.RoundTripper
	calls, received atomic.Int64
}
type perf100Body struct {
	io.ReadCloser
	received *atomic.Int64
}

func (b perf100Body) Read(p []byte) (int, error) {
	n, e := b.ReadCloser.Read(p)
	b.received.Add(int64(n))
	return n, e
}
func (c *perf100Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.calls.Add(1)
	resp, e := c.base.RoundTrip(r)
	if e == nil {
		resp.Body = perf100Body{resp.Body, &c.received}
	}
	return resp, e
}

type perf100Writer struct {
	fuseWriter
	reused, multipart bool
	uploadSeconds     float64
	progress          map[int64]bool
	t                 *testing.T
}

func (w *perf100Writer) CookieUploadFile(ctx context.Context, o p115.CookieUploadOptions) (p115.CookieUploadResult, error) {
	w.progress = map[int64]bool{}
	o.State = func(s p115.CookieUploadState) {
		if s.UploadID != "" {
			w.multipart = true
		}
	}
	o.Progress = func(n, total int64) {
		if n > 0 && !w.progress[n] {
			w.progress[n] = true
			w.t.Logf("PERF_UPLOAD_PROGRESS bytes=%d total=%d", n, total)
		}
	}
	start := time.Now()
	r, e := w.fuseWriter.CookieUploadFile(ctx, o)
	w.uploadSeconds = time.Since(start).Seconds()
	w.reused = r.Reused
	return r, e
}
func perf100RSS() uint64 {
	b, e := os.ReadFile("/proc/self/status")
	if e != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				n, _ := strconv.ParseUint(f[1], 10, 64)
				return n * 1024
			}
		}
	}
	return 0
}

// Explicit opt-in; a single random 100 MiB object and its server-side copy are
// created ONLY in a unique subdirectory of existing cloud /test, then removed.
// No production code or tuning is changed for this measurement.
func TestFuseReal100MiBPerformance(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_PERF_100M") != "1" {
		t.Skip("100 MiB real-account performance opt-in required")
	}
	const size int64 = 100 * 1024 * 1024
	metrics := map[string]any{"status": "FAIL", "bytes": size, "chunk_bytes": int64(1 << 20), "cache_bytes": int64(64 << 20), "api_wait_seconds": 1, "client_timezone": "Asia/Shanghai", "start_time": time.Now().In(time.FixedZone("CST", 8*3600)).Format(time.RFC3339)}
	defer func() {
		if dir := os.Getenv("FLOWPAN_FUSE_EVIDENCE"); dir != "" {
			if b, e := json.MarshalIndent(metrics, "", "  "); e == nil {
				if e = os.WriteFile(filepath.Join(dir, "metrics.json"), b, 0600); e != nil {
					t.Log("EVIDENCE_WRITE_FAILED")
				}
			}
		}
	}()
	check := func(e error, op string) {
		t.Helper()
		if e != nil {
			t.Fatalf("%s: %v", op, e)
		}
	}
	secret, e := os.ReadFile(os.Getenv("FLOWPAN_FUSE_SECRET"))
	if e != nil {
		t.Fatal("secret read failed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	paths, e := core.NewPaths(t.TempDir())
	check(e, "isolated paths")
	cfg, e := core.LoadConfig(paths)
	check(e, "isolated config")
	cfg.CookieString = string(secret)
	cfg.CookieFilePath = ""
	cfg.APIWaitTime = 1
	cfg.UseOpenAPI = false
	check(core.SaveConfig(paths, cfg), "save isolated config")
	f, e := New(paths.ConfigDir)
	if e != nil {
		t.Fatal("isolated client initialization failed")
	}
	cl := f.client
	if _, e = cl.LoginInfo(ctx); e != nil {
		t.Fatal("authentication failed")
	}
	roots, e := cl.RefreshWebList(ctx, 0)
	if e != nil {
		t.Fatal("root list failed")
	}
	var root p115.Entry
	for _, x := range roots {
		if x.IsDir && x.Name == "test" {
			if root.ID != 0 {
				t.Fatal("ambiguous /test")
			}
			root = x
		}
	}
	if root.ID <= 0 || root.ParentID != 0 {
		t.Fatal("existing root /test not found")
	}
	before, e := cl.RefreshWebList(ctx, root.ID)
	if e != nil {
		t.Fatal("/test list failed")
	}
	fingerprint := realTestFingerprint(before)
	metrics["initial_test_fingerprint"] = fingerprint
	v, e := f.NewFuseVolume(FuseConfig{Enabled: true, Writable: true, PanPath: "/test", Mountpoint: t.TempDir(), PollSeconds: 60})
	check(e, "new volume")
	if e = v.Initialize(ctx); e != nil {
		t.Fatal("initialize real metadata failed")
	}
	if v.Root().ID != root.ID {
		t.Fatal("root identity mismatch")
	}
	transport := &perf100Transport{base: cl.ContentHTTPClient().Transport}
	v.reader = vfs.NewReader(&http.Client{Transport: transport, Timeout: 45 * time.Second}, func(ctx context.Context, pc string, fresh bool) (string, error) {
		if fresh {
			return cl.CookieDownloadURLFresh(ctx, pc, vfs.UserAgent)
		}
		return cl.CookieDownloadURL(ctx, pc, vfs.UserAgent)
	}, v.Config.ChunkBytes, v.Config.CacheBytes)
	writer := &perf100Writer{fuseWriter: v.writer, t: t}
	v.writer = writer
	mount, e := vfs.Mount(ctx, v.Config.Mountpoint, v, false)
	check(e, "mount")
	defer func() { mount.Unmount(); mount.Wait() }()
	runName := "flowpan-perf-100m-" + time.Now().UTC().Format("20060102T150405") + fmt.Sprintf("-%d", os.Getpid())
	run := filepath.Join(v.Config.Mountpoint, runName)
	metrics["cloud_run_path"] = "/test/" + runName
	metrics["test_root_id"] = root.ID
	created := []string{}
	defer func() {
		for i := len(created) - 1; i >= 0; i-- {
			if err := os.Remove(created[i]); err != nil && !os.IsNotExist(err) {
				t.Logf("CLEANUP_PENDING path=%s", strings.TrimPrefix(created[i], v.Config.Mountpoint))
				metrics["cleanup_pending"] = true
			}
		}
	}()
	check(os.Mkdir(run, 0755), "mkdir run")
	created = append(created, run)
	runEntry, ok := v.Lookup(root.ID, runName)
	if !ok {
		t.Fatal("run missing")
	}
	metrics["cloud_run_id"] = runEntry.ID
	copyDir := filepath.Join(run, "copy")
	check(os.Mkdir(copyDir, 0755), "mkdir copy")
	created = append(created, copyDir)
	moveDir := filepath.Join(run, "move")
	check(os.Mkdir(moveDir, 0755), "mkdir move")
	created = append(created, moveDir)
	t.Logf("PERF_SCOPE path=/test/%s bytes=%d chunk=%d cache=%d", runName, size, v.Config.ChunkBytes, v.Config.CacheBytes)
	// Streaming random generation and hashing are excluded from upload timing.
	local := filepath.Join(t.TempDir(), "random-100m.bin")
	fixture, e := os.Create(local)
	check(e, "create local fixture")
	hash := sha256.New()
	gen := time.Now()
	n, e := io.CopyN(io.MultiWriter(fixture, hash), rand.Reader, size)
	check(e, "generate random fixture")
	check(fixture.Close(), "close fixture")
	if n != size {
		t.Fatal("fixture length mismatch")
	}
	expected := hash.Sum(nil)
	metrics["sha256"] = hex.EncodeToString(expected)
	metrics["fixture_generation_seconds"] = time.Since(gen).Seconds()
	var peakRSS, peakHeap atomic.Uint64
	stopSample := make(chan struct{})
	var sampleWG sync.WaitGroup
	sampleWG.Add(1)
	sample := func() {
		rss := perf100RSS()
		if rss > peakRSS.Load() {
			peakRSS.Store(rss)
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if m.HeapAlloc > peakHeap.Load() {
			peakHeap.Store(m.HeapAlloc)
		}
	}
	sample()
	metrics["initial_rss_bytes"] = perf100RSS()
	go func() {
		defer sampleWG.Done()
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				sample()
			case <-stopSample:
				return
			}
		}
	}()
	defer func() {
		close(stopSample)
		sampleWG.Wait()
		sample()
		metrics["peak_rss_bytes"] = peakRSS.Load()
		metrics["peak_go_heap_bytes"] = peakHeap.Load()
	}()
	file := filepath.Join(run, "random-100m.bin")
	created = append(created, file)
	src, e := os.Open(local)
	check(e, "upload input")
	start := time.Now()
	out, e := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	check(e, "create mounted file")
	a := p115.APIRequestStats().Total
	n, e = io.Copy(out, src)
	check(e, "FUSE staging write")
	check(src.Close(), "close input")
	staged := time.Since(start).Seconds()
	closeStart := time.Now()
	check(out.Close(), "FUSE close/upload")
	commit := time.Since(closeStart).Seconds()
	elapsed := time.Since(start).Seconds()
	if n != size || writer.reused || !writer.multipart {
		t.Fatal("expected actual multipart content upload")
	}
	metrics["staging_seconds"] = staged
	metrics["close_commit_seconds"] = commit
	metrics["upload_sdk_seconds"] = writer.uploadSeconds
	metrics["upload_total_seconds"] = elapsed
	metrics["upload_total_mib_s"] = 100 / elapsed
	metrics["upload_sdk_mib_s"] = 100 / writer.uploadSeconds
	metrics["rapid_upload"] = writer.reused
	metrics["multipart"] = writer.multipart
	metrics["upload_progress_boundaries"] = len(writer.progress)
	metrics["upload_api_requests"] = p115.APIRequestStats().Total - a
	t.Logf("PERF_UPLOAD staging_s=%.6f close_commit_s=%.6f sdk_s=%.6f total_s=%.6f throughput_mib_s=%.3f multipart=%t rapid=%t boundaries=%d api=%d", staged, commit, writer.uploadSeconds, elapsed, 100/elapsed, writer.multipart, writer.reused, len(writer.progress), p115.APIRequestStats().Total-a)
	entry, ok := v.Lookup(runEntry.ID, "random-100m.bin")
	if !ok || entry.Size != size || entry.ID <= 0 {
		t.Fatal("upload identity mismatch")
	}
	metrics["uploaded_id"] = entry.ID
	// Verify metadata/open stay local with production defaults.
	a = p115.APIRequestStats().Total
	c := transport.calls.Load()
	metaStart := time.Now()
	for i := 0; i < 100; i++ {
		_, e = os.ReadDir(run)
		check(e, "readdir")
		_, e = os.Stat(file)
		check(e, "stat")
		fd, x := os.Open(file)
		check(x, "open")
		check(fd.Close(), "close reader")
	}
	metaSec := time.Since(metaStart).Seconds()
	if transport.calls.Load() != c || p115.APIRequestStats().Total != a {
		t.Fatal("metadata caused outbound requests")
	}
	metrics["metadata_100_rounds_seconds"] = metaSec
	t.Logf("PERF_METADATA rounds=100 seconds=%.6f api=0 cdn=0", metaSec)
	// Cold sequential read: count time to first 64 KiB and all actual CDN bytes.
	fd, e := os.Open(file)
	check(e, "download open")
	buf := make([]byte, 64<<10)
	hash = sha256.New()
	c = transport.calls.Load()
	cb := transport.received.Load()
	a = p115.APIRequestStats().Total
	start = time.Now()
	first, e := io.ReadFull(fd, buf)
	check(e, "first read")
	ttfb := time.Since(start).Seconds()
	hash.Write(buf[:first])
	rest, e := io.CopyBuffer(hash, fd, make([]byte, 1<<20))
	check(e, "full FUSE download")
	check(fd.Close(), "download close")
	downloadSec := time.Since(start).Seconds()
	if int64(first)+rest != size || !bytes.Equal(hash.Sum(nil), expected) {
		t.Fatal("download SHA256 mismatch")
	}
	metrics["first_64k_seconds"] = ttfb
	metrics["download_seconds"] = downloadSec
	metrics["download_mib_s"] = 100 / downloadSec
	metrics["download_cdn_requests"] = transport.calls.Load() - c
	metrics["download_cdn_bytes"] = transport.received.Load() - cb
	metrics["download_api_requests"] = p115.APIRequestStats().Total - a
	t.Logf("PERF_DOWNLOAD seconds=%.6f throughput_mib_s=%.3f first_64k_s=%.6f cdn_requests=%d cdn_bytes=%d api=%d sha256=PASS", downloadSec, 100/downloadSec, ttfb, transport.calls.Load()-c, transport.received.Load()-cb, p115.APIRequestStats().Total-a)
	// Last block is hot; first block was evicted because file >64 MiB cache.
	localFD, e := os.Open(local)
	check(e, "local sample open")
	hot := make([]byte, 1<<20)
	expectedHot := make([]byte, len(hot))
	_, e = localFD.ReadAt(expectedHot, size-int64(len(hot)))
	check(e, "expected hot sample")
	fd, e = os.Open(file)
	check(e, "hot read open")
	c = transport.calls.Load()
	a = p115.APIRequestStats().Total
	start = time.Now()
	for i := 0; i < 10; i++ {
		_, e = fd.ReadAt(hot, size-int64(len(hot)))
		check(e, "hot block read")
		if !bytes.Equal(hot, expectedHot) {
			t.Fatal("hot block mismatch")
		}
	}
	hotSec := time.Since(start).Seconds()
	if c != transport.calls.Load() || a != p115.APIRequestStats().Total {
		t.Fatal("hot cache issued requests")
	}
	metrics["hot_10x1m_seconds"] = hotSec
	metrics["hot_10x1m_mib_s"] = 10 / hotSec
	t.Logf("PERF_CACHE hot_reads=10 bytes_each=1048576 seconds=%.6f throughput_mib_s=%.3f api=0 cdn=0", hotSec, 10/hotSec)
	c = transport.calls.Load()
	start = time.Now()
	_, e = fd.ReadAt(buf, 0)
	check(e, "evicted first block read")
	head := make([]byte, len(buf))
	_, e = localFD.ReadAt(head, 0)
	check(e, "expected first block")
	if !bytes.Equal(head, buf) || transport.calls.Load()-c != 1 {
		t.Fatal("cache eviction verification failed")
	}
	metrics["evicted_first_64k_seconds"] = time.Since(start).Seconds()
	metrics["evicted_first_cdn_requests"] = transport.calls.Load() - c
	fd.Close()
	localFD.Close()
	renamed := filepath.Join(run, "renamed-100m.bin")
	created = append(created, renamed)
	start = time.Now()
	check(os.Rename(file, renamed), "rename")
	metrics["rename_seconds"] = time.Since(start).Seconds()
	copied := filepath.Join(copyDir, "renamed-100m.bin")
	created = append(created, copied)
	src, e = os.Open(renamed)
	check(e, "copy source")
	out, e = os.OpenFile(copied, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	check(e, "copy target")
	c = transport.calls.Load()
	cb = transport.received.Load()
	a = p115.APIRequestStats().Total
	copyBefore := p115.APIRequestStats().ByPath["POST https://webapi.115.com/files/copy"]
	start = time.Now()
	n, e = io.Copy(out, src)
	check(e, "server copy")
	check(out.Close(), "copy close")
	src.Close()
	copySec := time.Since(start).Seconds()
	copyPosts := p115.APIRequestStats().ByPath["POST https://webapi.115.com/files/copy"] - copyBefore
	if n != size || copyPosts != 1 || transport.calls.Load() != c || transport.received.Load() != cb {
		t.Fatal("copy retransferred content")
	}
	metrics["server_copy_seconds"] = copySec
	metrics["server_copy_posts"] = copyPosts
	metrics["server_copy_api_requests"] = p115.APIRequestStats().Total - a
	metrics["server_copy_cdn_bytes"] = 0
	t.Logf("PERF_COPY seconds=%.6f bytes=%d copy_posts=1 cdn_bytes=0", copySec, n)
	moved := filepath.Join(moveDir, "renamed-100m.bin")
	created = append(created, moved)
	start = time.Now()
	check(os.Rename(renamed, moved), "move")
	metrics["move_seconds"] = time.Since(start).Seconds()
	copiedParent, _ := v.Lookup(runEntry.ID, "copy")
	movedParent, _ := v.Lookup(runEntry.ID, "move")
	for _, id := range []int64{copiedParent.ID, movedParent.ID} {
		items, x := cl.RefreshWebList(ctx, id)
		if x != nil {
			t.Fatal("cloud verification list failed")
		}
		if len(items) != 1 || items[0].Size != size || !strings.EqualFold(items[0].SHA1, entry.SHA1) {
			t.Fatal("cloud size/hash mismatch")
		}
	}
	start = time.Now()
	check(os.Remove(copied), "delete copied")
	check(os.Remove(moved), "delete moved")
	metrics["delete_two_files_seconds"] = time.Since(start).Seconds()
	check(os.Remove(copyDir), "rmdir copy")
	check(os.Remove(moveDir), "rmdir move")
	check(os.Remove(run), "rmdir run")
	after, x := cl.RefreshWebList(ctx, root.ID)
	if x != nil || realTestFingerprint(after) != fingerprint {
		t.Fatal("/test did not return to initial state")
	}
	metrics["cleanup_verified"] = true
	check(mount.Unmount(), "unmount")
	mount.Wait()
	metrics["unmount_verified"] = true
	metrics["sha256_verified"] = true
	metrics["status"] = "PASS"
	t.Logf("PERF_100M_OK sha256=%x upload=PASS download=PASS copy=PASS cleanup=PASS unmount=PASS", expected)
}
