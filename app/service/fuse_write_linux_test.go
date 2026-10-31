//go:build linux

package service

import (
	"bytes"
	"context"
	"flowpan/app/vfs"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestFuseWritableKernel(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_INTEGRATION") != "1" {
		t.Skip("kernel FUSE opt-in required")
	}
	v, w := writeFixture(t)
	data := bytes.Repeat([]byte("kernel-fixture"), 10000)
	cdn := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		http.ServeContent(rw, r, "data", time.Time{}, bytes.NewReader(data))
	}))
	defer cdn.Close()
	v.reader = vfs.NewReader(cdn.Client(), func(context.Context, string, bool) (string, error) { return cdn.URL, nil }, 65536, 1048576)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	point := t.TempDir()
	m, e := vfs.Mount(ctx, point, v, false)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { m.Unmount(); m.Wait() }()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	dir := filepath.Join(point, "new")
	check(os.Mkdir(dir, 0755))
	f := filepath.Join(point, "upload.bin")
	check(os.WriteFile(f, data, 0644))
	got, e := os.ReadFile(f)
	check(e)
	if !bytes.Equal(got, data) {
		t.Fatal("read mismatch")
	}
	renamed := filepath.Join(point, "renamed.bin")
	check(os.Rename(f, renamed))
	copied := filepath.Join(dir, "renamed.bin")
	src, e := os.Open(renamed)
	check(e)
	dst, e := os.Create(copied)
	check(e)
	n, e := io.Copy(dst, src)
	check(e)
	check(dst.Close())
	src.Close()
	if n != int64(len(data)) {
		t.Fatal(n)
	}
	if w.copies != 1 || w.uploads != 1 {
		t.Fatal("not server-side copy", w.copies, w.uploads)
	}
	check(os.Remove(renamed))
	moved := filepath.Join(point, "renamed.bin")
	check(os.Rename(copied, moved))
	check(os.Remove(moved))
	check(os.Remove(dir))
	t.Log("WRITABLE_KERNEL_OK upload=1 copy_posts=1 rename=1 move=1 delete=PASS")
}

func TestFuseBulkDeltaKernel(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_INTEGRATION") != "1" {
		t.Skip("kernel FUSE opt-in required")
	}
	n := 30
	if raw := os.Getenv("FLOWPAN_FUSE_BULK_FILES"); raw != "" {
		var err error
		n, err = strconv.Atoi(raw)
		if err != nil || n < 1 {
			t.Fatal("invalid file count", raw)
		}
	}
	v, base := writeFixture(t)
	w := &budgetFuseWriter{fixtureFuseWriter: base}
	v.writer = w
	point := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m, err := vfs.Mount(ctx, point, v, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { m.Unmount(); m.Wait() }()
	for i := 0; i < n; i++ {
		name := filepath.Join(point, fmt.Sprintf("song-%04d.flac", i))
		if err := os.WriteFile(name, []byte("music-fixture"), 0644); err != nil {
			t.Fatal(i, err)
		}
		if st, err := os.Stat(name); err != nil || st.Size() != 13 {
			t.Fatal("uploaded file stat", st, err)
		}
	}
	for i := 0; i < n; i++ {
		if err := os.Remove(filepath.Join(point, fmt.Sprintf("song-%04d.flac", i))); err != nil {
			t.Fatal(i, err)
		}
	}
	if w.uploads != n || w.deletes != n || w.listings != 0 || w.skims != 0 || w.s.scans != 1 {
		t.Fatal("bulk kernel request budget", w.uploads, w.deletes, w.listings, w.skims, w.s.scans)
	}
	if len(v.List(10)) != 1 {
		t.Fatal("unrelated subtree changed")
	}
	t.Logf("KERNEL_BULK_DELTA files=%d upload_calls=%d delete_calls=%d directory_lists=0 targeted_lookups=0 additional_tree_scans=0 unrelated=preserved", n, w.uploads, w.deletes)
}
