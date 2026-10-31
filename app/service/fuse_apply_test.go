package service

import (
	"context"
	"errors"
	"syscall"
	"testing"
)

func TestFuseApplyFreezeProtectsUploadsAndMutations(t *testing.T) {
	v, _ := fixtureFuse(t)
	v.Config.Writable = true
	v.writer = &fixtureFuseWriter{}
	v.uploadMu.Lock()
	if _, err := v.PrepareRemount(); err == nil {
		t.Fatal("active upload permitted remount")
	}
	v.uploadMu.Unlock()
	stage, err := v.StageFile(context.Background(), 10, "pending.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.PrepareRemount(); err == nil {
		t.Fatal("pending file permitted remount")
	}
	v.mu.Lock()
	delete(v.pending, stage.ID)
	v.mu.Unlock()
	thaw, err := v.PrepareRemount()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.StageFile(context.Background(), 10, "blocked.bin"); !errors.Is(err, syscall.EBUSY) {
		t.Fatal("new mutation was not frozen", err)
	}
	thaw()
	thaw()
	if _, err := v.StageFile(context.Background(), 10, "allowed.bin"); err != nil {
		t.Fatal("old volume not thawed", err)
	}
	t.Log("APPLY_GUARD upload=blocked pending=retained new_mutations=blocked thaw=PASS")
}
