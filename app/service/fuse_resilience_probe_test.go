package service

import (
	"context"
	"os"
	"testing"

	"flowpan/app/core"
)

// This probe uses the pre-existing API so it also runs on the saved baseline.
func TestFuseResilienceProbe(t *testing.T) {
	f, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.config.CookieString = "UID=12345_A1; CID=fixture-old; SEID=fixture-old"
	cfg := FuseConfig{Enabled: true, PanPath: "/media", Mountpoint: t.TempDir()}
	a, err := f.NewFuseVolume(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.config.CookieString = "UID=12345_A2; CID=fixture-new; SEID=fixture-new"
	b, err := f.NewFuseVolume(cfg)
	if err != nil {
		t.Fatal(err)
	}
	same := a.paths.CloudIndexFile == b.paths.CloudIndexFile && a.checkAccount() == nil
	v, s := fixtureFuse(t)
	if err := core.SaveCloudIndexEventState(v.paths, core.CloudIndexEventState{RootPath: v.Config.PanPath, LastEventID: 50}); err != nil {
		t.Fatal(err)
	}
	s.failTree = true
	offline := v.Initialize(context.Background()) == nil
	_, preserved := v.Get(30)
	expected := os.Getenv("FLOWPAN_FUSE_EXPECT_LEGACY_RESILIENCE") != "1"
	if same != expected || offline != expected || !preserved {
		t.Fatalf("same=%t offline=%t preserved=%t expected=%t", same, offline, preserved, expected)
	}
	t.Logf("RESILIENCE_PROBE same_UID_cookie_refresh=%t offline_existing_snapshot=%t snapshot_preserved=%t", same, offline, preserved)
}
