//go:build linux

package vfs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestFuseMountpointNeverDeletesExistingContent(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, "cloud")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareMountpoint(file); err == nil {
		t.Fatal("file accepted")
	}
	if b, _ := os.ReadFile(file); string(b) != "original" {
		t.Fatal("file changed")
	}
	if err := prepareMountpoint(home); err == nil {
		t.Fatal("nonempty directory accepted")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	if err := prepareMountpoint(link); err == nil {
		t.Fatal("symlink accepted")
	}
	if err := prepareMountpoint(filepath.Join(t.TempDir(), "new", "cloud")); err != nil {
		t.Fatal(err)
	}
	t.Log("MOUNTPOINT regular_file=retained directory_content=retained symlink=rejected missing=created")
}

func TestFuseDisconnectedMountHelper(t *testing.T) {
	point := os.Getenv("FLOWPAN_DISCONNECTED_FIXTURE")
	if point == "" {
		t.Skip("subprocess helper")
	}
	m, err := Mount(context.Background(), point, &cacheMountBackend{r: NewReader(nil, nil, 65536, 131072)}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Unmount()
	fmt.Println("FIXTURE_READY")
	select {}
}

func TestFuseMountpointKernelDisconnectedRecovery(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_INTEGRATION") != "1" {
		t.Skip("real kernel opt-in")
	}
	point := filepath.Join(t.TempDir(), "cloud")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFuseDisconnectedMountHelper$", "-test.timeout=30s")
	child.Env = append(os.Environ(), "FLOWPAN_DISCONNECTED_FIXTURE="+point)
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill(); _ = syscall.Unmount(point, 0) }()
	scanner := bufio.NewScanner(out)
	ready := false
	for scanner.Scan() {
		if scanner.Text() == "FIXTURE_READY" {
			ready = true
			break
		}
	}
	if !ready {
		t.Fatal("helper mount failed")
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	if _, err := os.Lstat(point); !errors.Is(err, syscall.ENOTCONN) {
		t.Fatal("not a disconnected mount", err)
	}
	legacyError := os.MkdirAll(point, 0755)
	if !errors.Is(legacyError, os.ErrExist) {
		t.Fatal("legacy mkdir failure not reproduced", legacyError)
	}
	t.Logf("LEGACY_STALE error=%v", legacyError)
	if err := prepareMountpoint(point); err != nil {
		t.Fatal("disconnected mount not recovered", err)
	}
	m, err := Mount(context.Background(), point, &cacheMountBackend{r: NewReader(nil, nil, 65536, 131072)}, false)
	if err != nil {
		t.Fatal("remount failed", err)
	}
	if err := m.Unmount(); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	t.Log("KERNEL_STALE killed_owner=ENOTCONN exact_unmount=PASS remount=PASS deleted_files=0")
}

func TestFuseMountpointOnlyRecoversExactDisconnectedOwnMount(t *testing.T) {
	table := "30 20 0:32 / /mnt/cloud rw - fuse.flowpan Flowpan-FUSE rw\n"
	calls := 0
	unmount := func(p string) error {
		calls++
		if p != "/mnt/cloud" {
			t.Fatal("wrong unmount", p)
		}
		return nil
	}
	for _, tc := range []struct {
		point, table string
		err          error
	}{
		{"/mnt/cloud", table, syscall.EEXIST},
		{"/mnt/cloud", table, syscall.EIO},
		{"/mnt", table, syscall.ENOTCONN},
		{"/mnt/cloud", "", syscall.ENOTCONN},
		{"/mnt/cloud", table + table, syscall.ENOTCONN},
		{"/mnt/cloud", "30 20 0:32 / /mnt/cloud rw - fuse.rclone other rw\n", syscall.ENOTCONN},
	} {
		if err := recoverDisconnectedMount(tc.point, tc.err, tc.table, unmount); err == nil {
			t.Fatal("unverified mount recovered", tc)
		}
	}
	if calls != 0 {
		t.Fatal("unverified target was unmounted")
	}
	if err := recoverDisconnectedMount("/mnt/cloud", syscall.ENOTCONN, table, unmount); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	if err := recoverDisconnectedMount("/mnt/cloud", syscall.ENOTCONN, table, func(string) error { return syscall.EBUSY }); !errors.Is(err, syscall.EBUSY) {
		t.Fatal("busy error lost", err)
	}
	if mounted, own := flowpanMountAt("30 20 0:32 / /my\\040disk/cloud rw - fuse.flowpan Flowpan-FUSE rw", "/my disk/cloud"); !mounted || !own {
		t.Fatal("escaped path not parsed")
	}
	t.Log("STALE_MOUNT exact_own_ENOTCONN=unmounted active_foreign_parent_stacked=untouched no_force=true")
}
