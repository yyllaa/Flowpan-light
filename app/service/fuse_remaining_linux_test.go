//go:build linux

package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/vfs"
)

func TestFuseRemainingRecoveryKernel(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_INTEGRATION") != "1" {
		t.Skip("kernel FUSE opt-in required")
	}
	v, base := writeFixture(t)
	w := &resumeFuseWriter{fixtureFuseWriter: base, fail: true}
	v.writer = w
	point := t.TempDir()
	m, err := vfs.Mount(context.Background(), point, v, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(point, "resume.flac"), []byte("music-fixture"), 0600); err == nil {
		t.Fatal("expected upload error")
	}
	items, err := v.UploadSummaries()
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	if err = m.Unmount(); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	next := restartFuseForRecovery(t, v)
	if w.calls != 1 {
		t.Fatal("automatic retry")
	}
	w.fail = false
	if err = next.ResumeUpload(context.Background(), items[0].ID); err != nil {
		t.Fatal(err)
	}
	point2 := t.TempDir()
	m2, err := vfs.Mount(context.Background(), point2, next, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m2.Unmount(); m2.Wait() }()
	st, err := os.Stat(filepath.Join(point2, "resume.flac"))
	if err != nil || st.Size() != 13 {
		t.Fatal(st, err)
	}
	if w.calls != 2 || w.resumed != 1 || base.uploads != 1 {
		t.Fatal(w.calls, w.resumed, base.uploads)
	}
	t.Log("KERNEL_PERSISTENT_RECOVERY write_error=retained remount_automatic_upload=0 manual_same_session=PASS visible_size=13 successful_uploads=1")
}
