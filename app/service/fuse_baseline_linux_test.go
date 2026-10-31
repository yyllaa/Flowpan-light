//go:build linux

package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/p115"
	"flowpan/app/vfs"
)

func TestFuseBaselineKernelFullAndIncremental(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_INTEGRATION") != "1" {
		t.Skip("kernel FUSE opt-in required")
	}
	v, s := fixtureFuse(t)
	point := t.TempDir()
	m, err := vfs.Mount(context.Background(), point, v, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Unmount()
	before := s.scans
	s.entries = append(s.entries, p115.Entry{ID: 31, ParentID: 10, Name: "baseline.txt", Path: "/media/baseline.txt", Size: 4, Pickcode: "txt"})
	if err := v.FullSync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(point, "baseline.txt")); err != nil {
		t.Fatal("full did not update existing mount", err)
	}
	if s.scans != before+1 {
		t.Fatal("full scanned more than once")
	}
	events := []p115.LifeEvent{{ID: 101, UpdateTime: 101, Type: 2, FileID: 32, ParentID: 10, FileName: "incremental.mp4", Pickcode: "mp4", SHA1: "sha32", Size: 8, FileCategory: 1}}
	if err := v.Sync(context.Background(), events); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(point, "incremental.mp4")); err != nil {
		t.Fatal("incremental not visible", err)
	}
	if s.scans != before+1 {
		t.Fatal("incremental scanned full tree")
	}
	s.failTree = true
	if err := v.FullSync(context.Background()); err == nil {
		t.Fatal("expected full failure")
	}
	if _, err := os.Stat(filepath.Join(point, "baseline.txt")); err != nil {
		t.Fatal("failed full hid old mounted snapshot", err)
	}
	t.Log("KERNEL_BASELINE same_mount_full=PASS incremental=PASS incremental_scans=0 failed_full_retains_files=PASS")
}
