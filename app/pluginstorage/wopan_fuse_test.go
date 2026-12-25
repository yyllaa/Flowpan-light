package pluginstorage

import (
	"context"
	"testing"

	"flowpan/app/service"
	"flowpan/tests/wopanfixture"
)

// Exercise the production FUSE preflight with the real WASM package, then the
// same volume operations used by Linux FUSE, without requiring /dev/fuse.
func TestWopanRealWASMWritableFuse(t *testing.T) {
	ctx := context.Background()
	s := wopanfixture.New()
	defer s.Close()
	d, app := wopanTestDriver(t, s)
	a := configureWopan(t, d, s, wopanfixture.TokenA, "refresh-a")
	if _, err := app.StorageSourcesContext(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := app.NewSourceFuseVolume(service.FuseConfig{Enabled: true, Writable: true, SourceID: d.source(a).ID, RootID: a.RootID, PanPath: "/", Mountpoint: "/mnt/wopan-fixture", DiskCacheDisabled: true})
	if err != nil {
		t.Fatalf("writable FUSE preflight: %v", err)
	}
	defer v.CancelReads()
	if err = v.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	root := v.Root().ID
	file, ok := v.Lookup(root, "测试影片.mkv")
	if !ok {
		t.Fatal("file missing")
	}
	dir, ok := v.Lookup(root, "影视")
	if !ok {
		t.Fatal("directory missing")
	}
	if err = v.RenameEntry(ctx, file.ID, root, "已改名.mkv"); err != nil {
		t.Fatal("rename", err)
	}
	if err = v.RenameEntry(ctx, file.ID, dir.ID, "已改名.mkv"); err != nil {
		t.Fatal("move", err)
	}
	if err = v.RenameEntry(ctx, file.ID, dir.ID, "移动后改名.mkv"); err != nil {
		t.Fatal("rename after move", err)
	}
	if err = v.RemoveEntry(ctx, file.ID, false); err != nil {
		t.Fatal("delete after move", err)
	}
	empty, err := v.MakeDir(ctx, root, "空目录")
	if err != nil {
		t.Fatal("mkdir", err)
	}
	if err = v.RemoveEntry(ctx, empty.ID, true); err != nil {
		t.Fatal("rmdir", err)
	}
	target, err := v.MakeDir(ctx, root, "目标目录")
	if err != nil {
		t.Fatal(err)
	}
	nested, ok := v.Lookup(dir.ID, "01.测试.m4a")
	if !ok {
		t.Fatal("nested file missing")
	}
	oldReference := nested.Pickcode
	if err = v.RenameEntry(ctx, dir.ID, target.ID, "影视"); err != nil {
		t.Fatal("directory move", err)
	}
	moved, ok := v.Get(nested.ID)
	if !ok || moved.ParentID != dir.ID || moved.Path != "/目标目录/影视/01.测试.m4a" || moved.Pickcode == oldReference {
		t.Fatal("nested inode/reference not refreshed", moved)
	}
	if err = v.RenameEntry(ctx, nested.ID, dir.ID, "子文件改名.m4a"); err != nil {
		t.Fatal("nested rename after move", err)
	}
	// Moving back reuses the original opaque path while retaining current inodes.
	if err = v.RenameEntry(ctx, dir.ID, root, "影视"); err != nil {
		t.Fatal("directory move back", err)
	}
	if err = v.RemoveEntry(ctx, nested.ID, false); err != nil {
		t.Fatal("nested delete after move back", err)
	}
	if err = v.RemoveEntry(ctx, dir.ID, true); err != nil {
		t.Fatal("directory delete after move", err)
	}
	if err = v.RemoveEntry(ctx, target.ID, true); err != nil {
		t.Fatal("target rmdir", err)
	}
	if err = v.Sync(ctx); err != nil {
		t.Fatal("sync after mutations", err)
	}
	if len(s.Files["b:0"]) != 2 {
		t.Fatal("other account modified")
	}
	if err = s.Check(); err != nil {
		t.Fatal(err)
	}
	t.Log("WOPAN_WRITABLE_FUSE_OK wasm=real preflight=passed rename=passed move=passed rename_after_move=passed delete=passed mkdir_rmdir=passed directory_move=passed subtree_inodes=stable move_back=passed sync=passed accounts=isolated")
}
