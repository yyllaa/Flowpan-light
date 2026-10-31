//go:build linux

package service

import (
	"context"
	"flowpan/app/vfs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFuseUploadIsolationKernel(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_INTEGRATION") != "1" {
		t.Skip("kernel FUSE opt-in required")
	}
	v, base := writeFixture(t)
	w := &heldUploadWriter{fixtureFuseWriter: base, started: make(chan struct{}), release: make(chan struct{})}
	v.writer = w
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	point := t.TempDir()
	mount, err := vfs.Mount(ctx, point, v, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mount.Unmount(); mount.Wait() }()
	done := make(chan error, 1)
	go func() { done <- os.WriteFile(filepath.Join(point, "sub", "song.flac"), []byte("music"), 0600) }()
	<-w.started
	released := false
	defer func() {
		if !released {
			close(w.release)
			<-done
		}
	}()
	metadata := make(chan error, 1)
	go func() { metadata <- os.Mkdir(filepath.Join(point, "other"), 0755) }()
	select {
	case err := <-metadata:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("kernel mkdir blocked by upload")
	}
	if _, err := os.ReadDir(point); err != nil {
		t.Fatal(err)
	}
	close(w.release)
	released = true
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if e, ok := v.Lookup(20, "song.flac"); !ok || e.ID <= 0 || e.Size != 5 {
		t.Fatal(e, ok)
	}
	if base.uploads != 1 {
		t.Fatal(base.uploads)
	}
	t.Log("KERNEL_UPLOAD_ISOLATION upload_held=YES concurrent_mkdir=PASS readdir=PASS upload_commit=PASS uploads=1")
}
