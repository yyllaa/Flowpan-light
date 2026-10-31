//go:build linux

package vfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestMediaCacheRealProbeAndPlayback(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_MEDIA_MOUNT_TEST") != "1" {
		t.Skip("opt-in real kernel FUSE + ffprobe/ffmpeg local media fixture")
	}
	run := func(args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, args[0], args[1:]...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s failed: %v %s", args[0], err, out)
		}
		return out
	}
	for _, format := range []string{"flac", "mp4"} {
		t.Run(format, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "sample."+format)
			if format == "flac" {
				run("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "2", "-c:a", "flac", file)
			} else {
				run("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=size=320x180:rate=12", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "2", "-c:v", "mpeg4", "-c:a", "aac", file)
			}
			payload, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var requests atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				requests.Add(1)
				http.ServeContent(w, req, "sample", time.Time{}, bytes.NewReader(payload))
			}))
			defer s.Close()
			d := testDisk(t, 16<<20)
			r := testCachedReader(t, d, "real-media-"+format, s.Client(), func(context.Context, string, bool) (string, error) { return s.URL, nil })
			r.chunkBytes, r.capacity = 64<<10, 1<<20
			b := &cacheMountBackend{r: r, e: core.CloudIndexEntry{ID: 2, ParentID: 1, Name: "sample." + format, Size: int64(len(payload)), SHA1: "fixture-v1", Pickcode: "fixture-pc"}}
			point := t.TempDir()
			mount, err := Mount(context.Background(), point, b, false)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = mount.Unmount(); mount.Wait() }()
			mounted := filepath.Join(point, b.e.Name)
			first := run("ffprobe", "-v", "error", "-show_format", "-show_streams", "-of", "json", mounted)
			run("ffmpeg", "-v", "error", "-i", mounted, "-f", "null", "-")
			all, err := os.ReadFile(mounted)
			if err != nil || sha256.Sum256(all) != sha256.Sum256(payload) {
				t.Fatal("mounted content differs", err)
			}
			waitDisk(t, d, (len(payload)+int(r.chunkBytes)-1)/int(r.chunkBytes))
			cold := requests.Load()
			r.memory.sweep(time.Now().Add(24 * time.Hour))
			d.mu.Lock()
			for name, e := range d.entries {
				e.at = time.Now().Add(-24 * time.Hour)
				d.entries[name] = e
			}
			d.pruneLocked(time.Now(), 0)
			d.mu.Unlock()
			second := run("ffprobe", "-v", "error", "-show_format", "-show_streams", "-of", "json", mounted)
			if !bytes.Equal(first, second) {
				t.Fatal("media metadata changed across cache reuse")
			}
			// Normal decoding and input seeking exercise playback beyond metadata reads.
			run("ffmpeg", "-v", "error", "-ss", "1", "-i", mounted, "-f", "null", "-")
			if requests.Load() != cold {
				t.Fatalf("repeat probe/playback requested CDN: %d -> %d", cold, requests.Load())
			}
			report := r.CacheReport(b.Get)
			if report.CachedFiles != 1 || !report.Files[0].Complete || report.DiskHits == 0 {
				t.Fatalf("coverage %+v", report)
			}
			t.Logf("REAL_MEDIA format=%s bytes=%d cold_CDN=%d repeat_ffprobe=0_CDN seek_decode=0_CDN metadata=identical SHA256=identical", format, len(payload), cold)
		})
	}
}
