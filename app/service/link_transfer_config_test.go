package service

import (
	"testing"

	"flowpan/app/core"
)

func newLinkTransferConfigTestFlowpan(t *testing.T) *Flowpan {
	t.Helper()
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	return &Flowpan{paths: paths, config: cfg}
}

func TestSaveLinkTransferConfigPreservesCIDWhenPathUnchanged(t *testing.T) {
	f := newLinkTransferConfigTestFlowpan(t)
	f.config.TransferTargetPath = "/Flowpan/整理目录"
	f.config.TransferTargetCID = "123456"

	got, err := f.SaveLinkTransferConfig(LinkTransferConfigPayload{
		TargetPath:   "/Flowpan/整理目录",
		RemoveRepeat: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.TargetCID != "123456" {
		t.Fatalf("target cid=%q, want preserved cid", got.TargetCID)
	}
	persisted, err := core.LoadConfig(f.paths)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.TransferTargetCID != "123456" {
		t.Fatalf("persisted target cid=%q, want preserved cid", persisted.TransferTargetCID)
	}
}

func TestSaveLinkTransferConfigClearsCIDWhenPathChangesWithoutCID(t *testing.T) {
	f := newLinkTransferConfigTestFlowpan(t)
	f.config.TransferTargetPath = "/Flowpan/整理目录"
	f.config.TransferTargetCID = "123456"

	got, err := f.SaveLinkTransferConfig(LinkTransferConfigPayload{
		TargetPath:   "/Flowpan/新目录",
		RemoveRepeat: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.TargetCID != "" {
		t.Fatalf("target cid=%q, want empty cid for changed path", got.TargetCID)
	}
}

func TestSaveLinkTransferConfigStoresCIDWhenPathChangesWithCID(t *testing.T) {
	f := newLinkTransferConfigTestFlowpan(t)
	f.config.TransferTargetPath = "/Flowpan/整理目录"
	f.config.TransferTargetCID = "123456"

	got, err := f.SaveLinkTransferConfig(LinkTransferConfigPayload{
		TargetPath:   "/Flowpan/新目录",
		TargetCID:    "789000",
		RemoveRepeat: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.TargetCID != "789000" {
		t.Fatalf("target cid=%q, want new cid", got.TargetCID)
	}
}

func TestLinkTransferTargetSelectionUsesConfiguredCID(t *testing.T) {
	f := newLinkTransferConfigTestFlowpan(t)
	f.config.TransferTargetPath = "/Flowpan/整理目录"
	f.config.TransferTargetCID = "123456"

	path, cid := f.linkTransferTargetSelection(LinkTransferInput{})
	if path != "/Flowpan/整理目录" {
		t.Fatalf("target path=%q, want configured path", path)
	}
	if cid != "123456" {
		t.Fatalf("target cid=%q, want configured cid", cid)
	}
}

func TestLinkTransferTargetSelectionDoesNotReuseCIDForChangedPath(t *testing.T) {
	f := newLinkTransferConfigTestFlowpan(t)
	f.config.TransferTargetPath = "/Flowpan/整理目录"
	f.config.TransferTargetCID = "123456"

	path, cid := f.linkTransferTargetSelection(LinkTransferInput{TargetPath: "/Flowpan/新目录"})
	if path != "/Flowpan/新目录" {
		t.Fatalf("target path=%q, want explicit path", path)
	}
	if cid != "" {
		t.Fatalf("target cid=%q, want empty cid for changed path", cid)
	}
}

func TestLinkTransferTargetSelectionAllowsExplicitCID(t *testing.T) {
	f := newLinkTransferConfigTestFlowpan(t)
	f.config.TransferTargetPath = "/Flowpan/整理目录"
	f.config.TransferTargetCID = "123456"

	path, cid := f.linkTransferTargetSelection(LinkTransferInput{
		TargetPath: "/Flowpan/新目录",
		TargetCID:  "789000",
	})
	if path != "/Flowpan/新目录" {
		t.Fatalf("target path=%q, want explicit path", path)
	}
	if cid != "789000" {
		t.Fatalf("target cid=%q, want explicit cid", cid)
	}
}

func TestLinkTransferTargetCID(t *testing.T) {
	if got := linkTransferTargetCID("123456"); got != 123456 {
		t.Fatalf("cid parse got %d", got)
	}
	for _, value := range []string{"", "bad", "0", "-1"} {
		if got := linkTransferTargetCID(value); got != 0 {
			t.Fatalf("cid parse %q got %d, want 0", value, got)
		}
	}
}
