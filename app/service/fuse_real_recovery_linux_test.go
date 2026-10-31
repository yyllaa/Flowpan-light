//go:build linux

package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/vfs"
)

// All cloud calls delegate to the real SDK. Only failure delivery is injected.
type liveTraceWriter struct {
	fuseWriter
	t                *testing.T
	mode             string
	calls            atomic.Int32
	resumed          atomic.Int32
	lists            atomic.Int32
	skims            atomic.Int32
	infos            atomic.Int32
	firstResumeBytes int64
	lastSession      p115.CookieUploadState
}

func (w *liveTraceWriter) RefreshWebList(ctx context.Context, id int64) ([]p115.Entry, error) {
	w.lists.Add(1)
	return w.fuseWriter.RefreshWebList(ctx, id)
}
func (w *liveTraceWriter) WebFileSkim(ctx context.Context, ids []int64) (map[int64]p115.Entry, error) {
	w.skims.Add(1)
	return w.fuseWriter.WebFileSkim(ctx, ids)
}
func (w *liveTraceWriter) WebInfoByPickcode(ctx context.Context, pc string) (p115.Entry, error) {
	w.infos.Add(1)
	return w.fuseWriter.WebInfoByPickcode(ctx, pc)
}

func (w *liveTraceWriter) CookieUploadFile(ctx context.Context, o p115.CookieUploadOptions) (p115.CookieUploadResult, error) {
	w.calls.Add(1)
	resuming := o.UploadID != ""
	if resuming {
		w.resumed.Add(1)
		if o.UploadID != w.lastSession.UploadID {
			return p115.CookieUploadResult{}, errors.New("test: upload session changed")
		}
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if w.mode == "partial" || resuming {
		o.PartSize = 100 * 1024
	}
	sink := o.State
	firstState := true
	o.State = func(s p115.CookieUploadState) {
		if resuming && firstState {
			w.firstResumeBytes = s.Uploaded
			firstState = false
		}
		w.lastSession = s
		if sink != nil {
			sink(s)
		}
		if w.mode == "partial" && !resuming && s.Uploaded >= 100*1024 && s.Uploaded < s.Size {
			cancel()
		}
	}
	r, err := w.fuseWriter.CookieUploadFile(callCtx, o)
	if err == nil && w.mode == "" {
		keys := []string{}
		for key := range r.Response {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		inner := []string{}
		if d, ok := r.Response["data"].(map[string]any); ok {
			for key := range d {
				inner = append(inner, key)
			}
		}
		sort.Strings(inner)
		w.t.Logf("REAL_CALLBACK_SHAPE root_keys=%v data_keys=%v final_id_present=%t final_pickcode_length=%d", keys, inner, r.FileID > 0, len(r.Pickcode))
	}
	if err != nil {
		// Never log signed URLs, callback payloads, or upload session values.
		msg := regexp.MustCompile(`https?://[^\s"<>]+`).ReplaceAllString(err.Error(), "[URL]")
		w.t.Logf("REAL_SDK_ERROR %s", msg)
	}
	if err == nil && w.mode == "lost" {
		return p115.CookieUploadResult{}, errors.New("test: completion result deliberately lost after real SDK success")
	}
	return r, err
}

func liveRecoveryClient(t *testing.T) (context.Context, *Flowpan, p115.Entry, []p115.Entry) {
	t.Helper()
	if os.Getenv("FLOWPAN_FUSE_REAL") != "1" {
		t.Skip("real account opt-in required")
	}
	b, err := os.ReadFile(os.Getenv("FLOWPAN_FUSE_SECRET"))
	if err != nil {
		t.Fatal("runtime secret unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	t.Cleanup(cancel)
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	cfg.CookieString, cfg.CookieFilePath, cfg.APIWaitTime = string(b), "", 1
	if err = core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	f, err := New(paths.ConfigDir)
	if err != nil {
		t.Fatal("isolated client init failed")
	}
	if _, err = f.client.LoginInfo(ctx); err != nil {
		t.Fatal("real account auth failed")
	}
	roots, err := f.client.RefreshWebList(ctx, 0)
	if err != nil {
		t.Fatal("root listing failed")
	}
	var test p115.Entry
	for _, e := range roots {
		if e.IsDir && e.Name == "test" && e.ParentID == 0 {
			if test.ID != 0 {
				t.Fatal("ambiguous test directory")
			}
			test = e
		}
	}
	if test.ID <= 0 {
		t.Fatal("existing /test required")
	}
	before, err := f.client.RefreshWebList(ctx, test.ID)
	if err != nil {
		t.Fatal("test listing failed")
	}
	return ctx, f, test, before
}

func TestFuseRealAccountRecovery(t *testing.T) {
	ctx, f, test, before := liveRecoveryClient(t)
	cfg := FuseConfig{Enabled: true, Writable: true, PanPath: "/test", Mountpoint: t.TempDir(), ChunkBytes: 65536, CacheBytes: 1048576}
	v, err := f.NewFuseVolume(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = v.Initialize(ctx); err != nil {
		t.Fatal("metadata init failed")
	}
	m, err := vfs.Mount(ctx, cfg.Mountpoint, v, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.Unmount(); m.Wait() }()
	runName := "flowpan-fuse-recovery-" + time.Now().UTC().Format("20060102T150405") + fmt.Sprintf("-%d", os.Getpid())
	run := filepath.Join(cfg.Mountpoint, runName)
	if err = os.Mkdir(run, 0755); err != nil {
		t.Fatal("run mkdir failed")
	}
	runEntry, ok := v.Lookup(test.ID, runName)
	if !ok || runEntry.ID <= 0 {
		t.Fatal("run identity missing")
	}
	t.Logf("REAL_RECOVERY_SCOPE /test/%s id=%d initial_fingerprint=%s", runName, runEntry.ID, realTestFingerprint(before))
	defer func() {
		if e := os.Remove(run); e != nil && !os.IsNotExist(e) {
			t.Log("RECOVERY_CLEANUP_PENDING run_id=", runEntry.ID)
		}
	}()
	for _, mode := range []string{"partial", "lost"} {
		data := make([]byte, 310217)
		if _, err = rand.Read(data); err != nil {
			t.Fatal(err)
		}
		name := mode + ".bin"
		file := filepath.Join(run, name)
		w := &liveTraceWriter{fuseWriter: v.writer, t: t, mode: mode}
		v.writer = w
		err = os.WriteFile(file, data, 0600)
		if err == nil {
			t.Fatal("expected injected write failure", mode)
		}
		items, e := v.UploadSummaries()
		if e != nil || len(items) != 1 {
			t.Fatal("retained journal missing", mode, e)
		}
		id := items[0].ID
		rec, _, e := v.loadUpload(id)
		if e != nil {
			t.Fatal("journal read failed")
		}
		if rec.Session.Pickcode == "" {
			t.Fatal("real session missing")
		}
		if mode == "partial" && (rec.Session.UploadID == "" || rec.Session.Uploaded != 102400) {
			t.Fatal("partial receipt incorrect", rec.Session.Uploaded)
		}
		if mode == "lost" && rec.Session.Uploaded != int64(len(data)) {
			t.Fatal("completion receipt incorrect")
		}
		if err = m.Unmount(); err != nil {
			t.Fatal(err)
		}
		m.Wait()
		base := w.fuseWriter
		next, e := f.NewFuseVolume(cfg)
		if e != nil {
			t.Fatal(e)
		}
		w.fuseWriter = next.writer
		next.writer = w
		a := p115.APIRequestStats().Total
		if err = next.Initialize(ctx); err != nil {
			t.Fatal("restart init failed")
		}
		if w.calls.Load() != 1 {
			t.Fatal("automatic upload on restart")
		}
		mountAPIs := p115.APIRequestStats().Total - a
		v = next
		m, err = vfs.Mount(ctx, cfg.Mountpoint, v, false)
		if err != nil {
			t.Fatal(err)
		}
		w.mode = "resume"
		if err = v.ResumeUpload(ctx, id); err != nil {
			t.Fatalf("explicit recovery failed mode=%s: %v", mode, err)
		}
		got, e := os.ReadFile(file)
		if e != nil || !bytes.Equal(got, data) {
			t.Fatal("recovered content mismatch", mode, e)
		}
		sum := sha256.Sum256(got)
		remote, e := f.client.RefreshWebList(ctx, runEntry.ID)
		if e != nil {
			t.Fatal("cloud verify failed")
		}
		matches := 0
		for _, x := range remote {
			if x.Name == name {
				matches++
				if x.Size != int64(len(data)) || !strings.EqualFold(x.SHA1, rec.SHA1) {
					t.Fatal("remote identity mismatch")
				}
			}
		}
		if matches != 1 {
			t.Fatal("duplicate or absent remote file", mode, matches)
		}
		if mode == "partial" && (w.calls.Load() != 2 || w.resumed.Load() != 1 || w.firstResumeBytes != 102400) {
			t.Fatal("part session was not reused", w.calls.Load(), w.resumed.Load(), w.firstResumeBytes)
		}
		if mode == "lost" && w.calls.Load() != 1 {
			t.Fatal("completed content uploaded again")
		}
		items, e = v.UploadSummaries()
		if e != nil || len(items) != 0 {
			t.Fatal("committed journal remains")
		}
		t.Logf("REAL_RECOVERY mode=%s bytes=%d sha256=%x restart_API=%d restart_uploads=0 SDK_calls=%d same_session_resumes=%d first_resumed_bytes=%d remote_copies=1 journal_cleanup=PASS", mode, len(got), sum, mountAPIs, w.calls.Load(), w.resumed.Load(), w.firstResumeBytes)
		if err = os.Remove(file); err != nil {
			t.Fatal("recovered file cleanup failed")
		}
		v.writer = base
	}
	if err = os.Remove(run); err != nil {
		t.Fatal("run cleanup failed")
	}
	after, err := f.client.RefreshWebList(ctx, test.ID)
	if err != nil || realTestFingerprint(before) != realTestFingerprint(after) {
		t.Fatal("test fingerprint not restored")
	}
	t.Logf("REAL_RECOVERY_OK partial_resume=PASS lost_completion_no_reupload=PASS cloud_cleanup=PASS fingerprint=%s", realTestFingerprint(after))
}
