package service

import (
	"context"
	"os"
	"testing"
)

// Uses only pre-optimization APIs so it can run against the preserved baseline.
func TestFuseRemainingRequestProbe(t *testing.T) {
	v, base := writeFixture(t)
	w := &budgetFuseWriter{fixtureFuseWriter: base}
	v.writer = w
	ctx := context.Background()
	dir, err := v.MakeDir(ctx, 10, "destination")
	if err != nil {
		t.Fatal(err)
	}
	if err = v.RenameEntry(ctx, 30, 20, "song.flac"); err != nil {
		t.Fatal(err)
	}
	stage, err := v.StageFile(ctx, dir.ID, "song.flac")
	if err != nil {
		t.Fatal(err)
	}
	if err = v.CopyFile(ctx, 30, stage.ID); err != nil {
		t.Fatal(err)
	}
	want := 1
	if os.Getenv("FLOWPAN_FUSE_EXPECT_LEGACY_REMAINING") == "1" {
		want = 4
	}
	if w.listings != want || w.copies != 1 || w.renames != 1 {
		t.Fatal(w.listings, w.copies, w.renames)
	}
	t.Logf("REMAINING_REQUESTS mkdir_rename_copy directory_lists=%d cloud_copy=1 cloud_rename=1", w.listings)
}
