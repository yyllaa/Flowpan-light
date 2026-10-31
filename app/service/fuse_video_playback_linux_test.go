//go:build linux

package service

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/p115"
	"flowpan/app/vfs"
)

// Opt-in, read-only media-stack verification of the existing /test video.
// No cloud mutation, private event polling, or production media probing is added.
type videoTransport struct {
	base                   http.RoundTripper
	calls, bytes, failures atomic.Int64
	mu                     sync.Mutex
	statuses               map[int]int
	maxSeconds             float64
}
type videoBody struct {
	io.ReadCloser
	owner *videoTransport
	start time.Time
}

func (b *videoBody) Read(p []byte) (int, error) {
	n, e := b.ReadCloser.Read(p)
	b.owner.bytes.Add(int64(n))
	return n, e
}
func (b *videoBody) Close() error {
	e := b.ReadCloser.Close()
	b.owner.mu.Lock()
	b.owner.maxSeconds = math.Max(b.owner.maxSeconds, time.Since(b.start).Seconds())
	b.owner.mu.Unlock()
	return e
}
func (s *videoTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	s.calls.Add(1)
	start := time.Now()
	resp, e := s.base.RoundTrip(r)
	if e != nil {
		s.failures.Add(1)
		return nil, e
	}
	s.mu.Lock()
	s.statuses[resp.StatusCode]++
	s.mu.Unlock()
	if resp.StatusCode != http.StatusPartialContent {
		s.failures.Add(1)
	}
	resp.Body = &videoBody{ReadCloser: resp.Body, owner: s, start: start}
	return resp, nil
}

type videoPhase struct {
	Name                  string   `json:"name"`
	Args                  []string `json:"args"`
	Seconds               float64  `json:"wall_seconds"`
	MediaSeconds          float64  `json:"decoded_media_seconds"`
	FirstProgressSeconds  float64  `json:"first_progress_seconds"`
	MaxProgressGapSeconds float64  `json:"max_progress_gap_seconds"`
	API                   int64    `json:"api_requests"`
	CDN                   int64    `json:"cdn_requests"`
	Bytes                 int64    `json:"cdn_bytes"`
	Exit                  int      `json:"exit"`
	ErrorOutput           string   `json:"error_output"`
}

func TestFuseRealVideoPlayback(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_VIDEO") != "1" {
		t.Skip("read-only video playback opt-in required")
	}
	_, f, root, before := liveRecoveryClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	var selected p115.Entry
	for _, e := range before {
		if !e.IsDir && strings.Contains("|.mkv|.mp4|.mov|.avi|.ts|.m2ts|.webm|.flv|.m4v|", "|"+strings.ToLower(filepath.Ext(e.Name))+"|") {
			if selected.ID != 0 {
				t.Fatal("expected exactly one video in /test")
			}
			selected = e
		}
	}
	if selected.ID == 0 || filepath.Base(selected.Name) != selected.Name {
		t.Fatal("existing /test video required")
	}
	evidence := os.Getenv("FLOWPAN_FUSE_EVIDENCE")
	if evidence == "" {
		t.Fatal("evidence directory required")
	}
	if err := os.MkdirAll(evidence, 0755); err != nil {
		t.Fatal(err)
	}
	report := map[string]any{"started_utc": time.Now().UTC().Format(time.RFC3339), "video_name": selected.Name, "video_id": selected.ID, "video_bytes": selected.Size, "read_only": true, "godebug": os.Getenv("GODEBUG"), "fingerprint_before": realTestFingerprint(before)}
	packetOnly := os.Getenv("FLOWPAN_FUSE_VIDEO_PACKET_ONLY") == "1"
	report["packet_only_not_decode"] = packetOnly
	phases := []videoPhase{}
	defer func() {
		report["phases"] = phases
		report["passed"] = !t.Failed()
		report["ended_utc"] = time.Now().UTC().Format(time.RFC3339)
		b, e := json.MarshalIndent(report, "", "  ")
		if e != nil {
			t.Error(e)
			return
		}
		if e = os.WriteFile(filepath.Join(evidence, "playback.json"), b, 0644); e != nil {
			t.Error(e)
		}
	}()
	defer func() {
		after, e := f.client.RefreshWebList(ctx, root.ID)
		if e != nil {
			t.Error("final cloud directory verification failed")
			return
		}
		report["fingerprint_after"] = realTestFingerprint(after)
		if realTestFingerprint(before) != realTestFingerprint(after) {
			t.Error("cloud directory fingerprint changed")
		} else {
			t.Log("VIDEO_CLOUD_UNCHANGED PASS")
		}
	}()
	v, e := f.NewFuseVolume(FuseConfig{Enabled: true, Writable: false, PanPath: "/test", Mountpoint: t.TempDir()})
	if e != nil {
		t.Fatal(e)
	}
	if e = v.Initialize(ctx); e != nil {
		t.Fatal("metadata initialization failed")
	}
	if v.Root().ID != root.ID {
		t.Fatal("root mismatch")
	}
	transport := &videoTransport{base: f.client.ContentHTTPClient().Transport, statuses: map[int]int{}}
	v.reader.Close()
	v.reader = vfs.NewReader(&http.Client{Transport: transport, Timeout: 45 * time.Second}, func(c context.Context, pc string, fresh bool) (string, error) {
		if fresh {
			return f.client.CookieDownloadURLFresh(c, pc, vfs.UserAgent)
		}
		return f.client.CookieDownloadURL(c, pc, vfs.UserAgent)
	}, v.Config.ChunkBytes, v.Config.CacheBytes, v.checkAccount)
	report["chunk_bytes"], report["cache_bytes"] = v.Config.ChunkBytes, v.Config.CacheBytes
	m, e := vfs.Mount(ctx, v.Config.Mountpoint, v, false)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		e := m.Unmount()
		m.Wait()
		report["unmount_passed"] = e == nil
		if e != nil {
			t.Error(e)
		}
	}()
	defer func() {
		report["health_after"] = v.Health()
		report["cdn_total"] = transport.calls.Load()
		report["cdn_bytes_total"] = transport.bytes.Load()
		report["cdn_failures"] = transport.failures.Load()
		transport.mu.Lock()
		report["cdn_statuses"] = transport.statuses
		report["max_cdn_request_seconds"] = transport.maxSeconds
		transport.mu.Unlock()
	}()
	path := filepath.Join(v.Config.Mountpoint, selected.Name)
	t.Logf("VIDEO_SCOPE path=/test/%s bytes=%d writable=false chunk=%d cache=%d godebug=%q", selected.Name, selected.Size, v.Config.ChunkBytes, v.Config.CacheBytes, os.Getenv("GODEBUG"))
	api, calls := p115.APIRequestStats().Total, transport.calls.Load()
	for i := 0; i < 20; i++ {
		if _, e = os.ReadDir(v.Config.Mountpoint); e != nil {
			t.Fatal(e)
		}
		if _, e = os.Stat(path); e != nil {
			t.Fatal(e)
		}
		fd, e := os.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		if e = fd.Close(); e != nil {
			t.Fatal(e)
		}
	}
	if api != p115.APIRequestStats().Total || calls != transport.calls.Load() {
		t.Fatal("metadata caused outbound requests")
	}
	t.Log("VIDEO_METADATA rounds=20 API=0 CDN=0 PASS")
	probeCtx, probeCancel := context.WithTimeout(ctx, 90*time.Second)
	probeArgs := []string{"-v", "error", "-show_format", "-show_streams", "-of", "json", path}
	start := time.Now()
	cmd := exec.CommandContext(probeCtx, "ffprobe", probeArgs...)
	probe, err := cmd.Output()
	probeCancel()
	if err != nil {
		t.Fatalf("ffprobe failed: %T", err)
	}
	var media struct {
		Format struct {
			Duration string `json:"duration"`
			BitRate  string `json:"bit_rate"`
		} `json:"format"`
		Streams []struct {
			Type   string `json:"codec_type"`
			Codec  string `json:"codec_name"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
		} `json:"streams"`
	}
	if err = json.Unmarshal(probe, &media); err != nil {
		t.Fatal(err)
	}
	duration, err := strconv.ParseFloat(media.Format.Duration, 64)
	if err != nil || duration <= 0 {
		t.Fatal("positive media duration required")
	}
	report["media"] = media
	report["probe_seconds"] = time.Since(start).Seconds()
	report["probe_api"] = p115.APIRequestStats().Total - api
	report["probe_cdn"] = transport.calls.Load() - calls
	if e = os.WriteFile(filepath.Join(evidence, "ffprobe.json"), probe, 0644); e != nil {
		t.Fatal(e)
	}
	t.Logf("VIDEO_PROBE duration=%.3f bitrate=%s streams=%+v seconds=%.3f", duration, media.Format.BitRate, media.Streams, time.Since(start).Seconds())
	decode := func(name string, offset, seconds float64, realtime bool) {
		t.Helper()
		args := []string{"-hide_banner", "-nostdin", "-v", "error", "-xerror", "-filter_threads", "1", "-filter_complex_threads", "1", "-threads", "2", "-ss", fmt.Sprintf("%.3f", offset)}
		if realtime {
			args = append(args, "-readrate", "1")
		}
		args = append(args, "-i", path, "-t", fmt.Sprintf("%.3f", seconds), "-map", "0:v:0?", "-map", "0:a:0?", "-sn", "-dn", "-threads", "1")
		if packetOnly {
			args = append(args, "-c", "copy")
			name = "packet_" + name
		}
		args = append(args, "-progress", "pipe:1", "-nostats", "-f", "null", "-")
		phase := videoPhase{Name: name, Args: args, Exit: -1}
		a, c, b := p115.APIRequestStats().Total, transport.calls.Load(), transport.bytes.Load()
		d := 90 * time.Second
		if realtime {
			d = time.Duration(seconds*float64(time.Second)) + 90*time.Second
		}
		cctx, ccancel := context.WithTimeout(ctx, d)
		defer ccancel()
		command := exec.CommandContext(cctx, "ffmpeg", args...)
		errfile, e := os.Create(filepath.Join(evidence, name+".stderr.log"))
		if e != nil {
			t.Fatal(e)
		}
		defer errfile.Close()
		command.Stderr = errfile
		stdout, e := command.StdoutPipe()
		if e != nil {
			t.Fatal(e)
		}
		begin := time.Now()
		if e = command.Start(); e != nil {
			t.Fatal(e)
		}
		last := begin
		nextLog := 30.0
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "out_time_us=") {
				n, e := strconv.ParseInt(strings.TrimPrefix(line, "out_time_us="), 10, 64)
				if e == nil && n >= 0 {
					now := time.Now()
					if phase.FirstProgressSeconds == 0 {
						phase.FirstProgressSeconds = now.Sub(begin).Seconds()
					}
					phase.MaxProgressGapSeconds = math.Max(phase.MaxProgressGapSeconds, now.Sub(last).Seconds())
					last = now
					phase.MediaSeconds = float64(n) / 1e6
					if phase.MediaSeconds >= nextLog {
						t.Logf("VIDEO_PROGRESS phase=%s media_s=%.1f wall_s=%.1f CDN=%d bytes=%d", name, phase.MediaSeconds, time.Since(begin).Seconds(), transport.calls.Load()-c, transport.bytes.Load()-b)
						progress, _ := json.Marshal(map[string]any{"phase": name, "media_seconds": phase.MediaSeconds, "wall_seconds": time.Since(begin).Seconds(), "cdn_requests": transport.calls.Load() - c, "cdn_bytes": transport.bytes.Load() - b})
						if err := os.WriteFile(filepath.Join(evidence, "progress.json"), progress, 0644); err != nil {
							t.Error(err)
						}
						nextLog += 30
					}
				}
			}
		}
		e = command.Wait()
		phase.Seconds = time.Since(begin).Seconds()
		if command.ProcessState != nil {
			phase.Exit = command.ProcessState.ExitCode()
		}
		phase.API, phase.CDN, phase.Bytes = int64(p115.APIRequestStats().Total-a), transport.calls.Load()-c, transport.bytes.Load()-b
		_ = errfile.Close()
		errbytes, _ := os.ReadFile(errfile.Name())
		phase.ErrorOutput = string(errbytes)
		phases = append(phases, phase)
		t.Logf("VIDEO_PHASE name=%s media_s=%.3f wall_s=%.3f first_progress_s=%.3f max_progress_gap_s=%.3f api=%d cdn=%d bytes=%d stderr_bytes=%d exit=%d", name, phase.MediaSeconds, phase.Seconds, phase.FirstProgressSeconds, phase.MaxProgressGapSeconds, phase.API, phase.CDN, phase.Bytes, len(errbytes), phase.Exit)
		if e != nil || scanner.Err() != nil || len(errbytes) != 0 || phase.MediaSeconds < seconds-1 {
			t.Fatalf("media decode failed in %s; inspect phase evidence", name)
		}
	}
	// Default Go signal/preemption mode is intentionally retained in this test.
	continuous := math.Min(300, duration)
	decode("continuous", 0, continuous, true)
	segment := math.Min(12, duration/4)
	decode("seek_head", 0, segment, false)
	decode("seek_middle", duration/2, segment, false)
	decode("seek_tail", math.Max(0, duration-segment-1), segment, false)
	// Verify a real mounted range remains byte-identical and entirely local on reuse.
	fd, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer fd.Close()
	sample := make([]byte, 65536)
	offset := selected.Size - int64(len(sample))
	if offset < 0 {
		offset = 0
	}
	n, e := fd.ReadAt(sample, offset)
	if e != nil && e != io.EOF {
		t.Fatal(e)
	}
	api, calls = p115.APIRequestStats().Total, transport.calls.Load()
	for i := 0; i < 20; i++ {
		b := make([]byte, n)
		got, e := fd.ReadAt(b, offset)
		if (e != nil && e != io.EOF) || got != n || string(b) != string(sample[:n]) {
			t.Fatal("cached range mismatch")
		}
	}
	if api != p115.APIRequestStats().Total || calls != transport.calls.Load() {
		t.Fatal("hot reads generated outbound requests")
	}
	t.Log("VIDEO_CACHE reads=20 bytes_each=65536 API=0 CDN=0 MATCH=PASS")
	report["hot_reads"] = 20
	report["hot_api"] = 0
	report["hot_cdn"] = 0
	if transport.failures.Load() != 0 {
		t.Fatal("CDN transient errors occurred; inspect metrics rather than claiming error-free")
	}
	if packetOnly {
		t.Log("VIDEO_PACKET_STREAM_OK continuous=PASS head=PASS middle=PASS tail=PASS cache=PASS decoded_playback=NOT_TESTED")
	} else {
		t.Log("VIDEO_PLAYBACK_OK continuous=PASS head=PASS middle=PASS tail=PASS cache=PASS")
	}
}
