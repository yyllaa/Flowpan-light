//go:build linux

package pluginstorage

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"flowpan/app/service"
	"flowpan/app/vfs"
	"flowpan/tests/wopanfixture"
)

func TestWopanRealWASMLinuxKernelFuse(t *testing.T) {
	if os.Getenv("FLOWPAN_TEST_WOPAN_FUSE") != "1" {
		t.Skip("opt-in local protocol peer and real kernel mount")
	}
	ctx := context.Background()
	s := wopanfixture.New()
	defer s.Close()
	d, app := wopanTestDriver(t, s)
	a := configureWopan(t, d, s, wopanfixture.TokenA, "refresh-a")
	if _, err := app.StorageSourcesContext(ctx); err != nil {
		t.Fatal(err)
	}
	// Keep the signed CDN URL intact while the local fixture transport routes
	// its bytes to the test TLS server. No external network is used.
	originalTransport := http.DefaultTransport
	http.DefaultTransport = s.Client().Transport
	defer func() { http.DefaultTransport = originalTransport }()
	point := t.TempDir()
	v, err := app.NewSourceFuseVolume(service.FuseConfig{Enabled: true, Writable: true, SourceID: d.source(a).ID, RootID: a.RootID, PanPath: "/", Mountpoint: point, DiskCacheDisabled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer v.CancelReads()
	if err = v.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	mount, err := vfs.Mount(ctx, point, v, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := mount.Unmount(); err != nil {
			t.Error(err)
		}
		mount.Wait()
	}()
	file := filepath.Join(point, "测试影片.mkv")
	renamed := filepath.Join(point, "改名.mkv")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(os.Rename(file, renamed))
	var inodeBefore syscall.Stat_t
	check(syscall.Stat(renamed, &inodeBefore))
	target := filepath.Join(point, "目标")
	check(os.Mkdir(target, 0755))
	moved := filepath.Join(target, "改名.mkv")
	check(os.Rename(renamed, moved))
	var inodeAfter syscall.Stat_t
	check(syscall.Stat(moved, &inodeAfter))
	if inodeBefore.Ino != inodeAfter.Ino {
		t.Fatal("file inode changed on move")
	}
	movedAgain := filepath.Join(target, "再次改名.mkv")
	check(os.Rename(moved, movedAgain))
	check(os.Remove(movedAgain))
	nested := filepath.Join(point, "影视", "01.测试.m4a")
	nestedHandle, err := os.Open(nested)
	check(err)
	defer nestedHandle.Close()
	var nestedBefore syscall.Stat_t
	check(syscall.Stat(nested, &nestedBefore))
	destination := filepath.Join(target, "影视")
	check(os.Rename(filepath.Join(point, "影视"), destination))
	movedChild := filepath.Join(destination, "01.测试.m4a")
	var nestedAfter syscall.Stat_t
	check(syscall.Stat(movedChild, &nestedAfter))
	if nestedBefore.Ino != nestedAfter.Ino {
		t.Fatal("child inode changed on directory move")
	}
	data, err := io.ReadAll(nestedHandle)
	check(err)
	if string(data) != "0123456789abcdef" {
		t.Fatal("open handle lost after directory move", string(data))
	}
	newChild := filepath.Join(destination, "子文件.m4a")
	check(os.Rename(movedChild, newChild))
	check(os.Remove(newChild))
	check(os.Remove(destination))
	check(os.Remove(target))
	check(s.Check())
	t.Log("WOPAN_KERNEL_FUSE_OK wasm=real mount=linux rename=passed move=passed delete=passed mkdir_rmdir=passed directory_move=passed inode=stable open_handle=retained")
}
