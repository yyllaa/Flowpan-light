//go:build linux

package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/core"
	"flowpan/app/service"
)

// Real config POST -> production initialization -> real kernel FUSE. No real
// account or remote test files: both independent baselines are local fixtures.
func TestFuseApplyKernelSaveSwitchDisable(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_INTEGRATION") != "1" {
		t.Skip("real kernel opt-in")
	}
	t.Setenv("FLOWPAN_FUSE_CONFIG", "")
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	appCfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	appCfg.CookieString = "UID=999999_A1; CID=isolated-fixture; SEID=isolated-fixture"
	appCfg.UseOpenAPI = false
	appCfg.StrmPanPath = "/no-shared-feed"
	if err := core.SaveConfig(paths, appCfg); err != nil {
		t.Fatal(err)
	}
	for i, pan := range []string{"/fixture-a", "/fixture-b"} {
		sum := sha256.Sum256([]byte(pan))
		p := core.Paths{ConfigDir: filepath.Join(paths.ConfigDir, "fuse", "account-999999", hex.EncodeToString(sum[:]))}
		p.CloudIndexFile = filepath.Join(p.ConfigDir, "fuse.db")
		if err := os.MkdirAll(p.ConfigDir, 0700); err != nil {
			t.Fatal(err)
		}
		id := int64(100 + i*10)
		entries := []core.CloudIndexEntry{{ID: id, Path: pan, Name: pan[1:], IsDir: true}, {ID: id + 1, ParentID: id, Path: pan + "/movie.mkv", Name: "movie.mkv", Pickcode: "fixture", Size: int64(4 + i)}}
		if err := core.ReplaceCloudIndexSnapshot(p, core.CloudIndexRoot{RootPath: pan, RootID: id, LocalPath: "fuse-baseline-v2"}, entries, core.CloudIndexEventState{RootPath: pan, LastEventID: 1}); err != nil {
			t.Fatal(err)
		}
	}
	s := &server{home: home, paths: paths}
	defer s.stopFuseRuntime()
	cfg, err := service.ValidateFuseConfig(service.FuseConfig{Enabled: true, PanPath: "/fixture-a", Mountpoint: filepath.Join(t.TempDir(), "cloud"), DiskCacheDisabled: true})
	if err != nil {
		t.Fatal(err)
	}
	save := func() int {
		b, _ := json.Marshal(cfg)
		code, _ := fuseTestRequest(t, s, "POST", string(b))
		return code
	}
	if code := save(); code != 200 {
		t.Fatal("enable failed", code, s.fuseError)
	}
	assertFile := func(size int64) {
		st, err := os.Stat(filepath.Join(cfg.Mountpoint, "movie.mkv"))
		if err != nil || st.Size() != size {
			t.Fatal("wrong mounted directory", err)
		}
	}
	assertFile(4)
	first := s.fuseVolume
	if save() != 200 || s.fuseVolume != first {
		t.Fatal("same config remounted")
	}
	open, err := os.Open(filepath.Join(cfg.Mountpoint, "movie.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.PanPath = "/fixture-b"
	code := save()
	open.Close()
	if code != 400 || s.fuseVolume != first {
		t.Fatal("open handle not protected", code)
	}
	assertFile(4)
	if code := save(); code != 200 {
		t.Fatal("switch failed", code, s.fuseError)
	}
	assertFile(5)
	if s.fuseVolume == first {
		t.Fatal("save did not apply new volume")
	}
	cfg.Enabled = false
	if code := save(); code != 200 || s.fuseActive != nil {
		t.Fatal("disable failed", code)
	}
	if entries, err := os.ReadDir(cfg.Mountpoint); err != nil || len(entries) != 0 {
		t.Fatal("mount not released", err)
	}
	t.Log("KERNEL_APPLY enable=PASS same_save=no_remount busy_playback=retained directory_switch=PASS disable=PASS service_restart=0 real_cloud_requests=0")
}
