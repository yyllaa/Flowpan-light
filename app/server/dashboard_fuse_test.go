package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"flowpan/app/core"
)

func TestDashboardFuseStatusIsLocalAndDoesNotCreateConfiguration(t *testing.T) {
	t.Setenv("FLOWPAN_FUSE_CONFIG", "")
	s := &server{paths: core.Paths{ConfigDir: t.TempDir()}}
	got := s.collectDashboardFuse()
	if got.Enabled || got.Mounted || got.Error != "" || got.Supported != (runtime.GOOS == "linux") {
		t.Fatalf("default status: %+v", got)
	}
	if _, err := os.Stat(s.fuseConfigFile()); !os.IsNotExist(err) {
		t.Fatalf("status created config: %v", err)
	}
	if s.flowpan != nil || s.fuseVolume != nil || s.fuseActive != nil {
		t.Fatal("status initialized cloud service or a mount")
	}
}

func TestDashboardFuseStatusUsesActiveMountAndRetainsApplyError(t *testing.T) {
	t.Setenv("FLOWPAN_FUSE_CONFIG", filepath.Join(t.TempDir(), "fuse.json"))
	s := &server{}
	cfg, err := s.loadFuseSettings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Enabled = true
	cfg.PanPath = "/fixture-saved"
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(s.fuseConfigFile(), data, 0600); err != nil {
		t.Fatal(err)
	}
	active := cfg
	active.PanPath = "/fixture-active"
	active.Writable = true
	s.fuseActive = &active
	s.fuseError = "fixture apply failed; old mount retained"
	got := s.collectDashboardFuse()
	if !got.Mounted || !got.Writable || !got.ApplyRequired || got.PanPath != active.PanPath || got.Mountpoint != active.Mountpoint || got.Error != s.fuseError {
		t.Fatalf("active status: %+v", got)
	}
	s.fuseActive = nil
	got = s.collectDashboardFuse()
	if got.Mounted || !got.Enabled || !got.ApplyRequired || got.PanPath != cfg.PanPath {
		t.Fatalf("unmounted status: %+v", got)
	}
	if s.flowpan != nil {
		t.Fatal("status initialized cloud service")
	}
}

func TestDashboardContainsFuseStatusAndReportsInvalidConfiguration(t *testing.T) {
	t.Setenv("FLOWPAN_FUSE_CONFIG", filepath.Join(t.TempDir(), "fuse.json"))
	s := &server{paths: core.Paths{ConfigDir: t.TempDir(), Root: t.TempDir()}}
	if err := os.WriteFile(s.fuseConfigFile(), []byte(`{"enabled":`), 0600); err != nil {
		t.Fatal(err)
	}
	got := s.collectDashboardData(context.Background(), false, false)
	if got.Fuse.Error == "" || got.Fuse.Mounted {
		t.Fatalf("missing config error: %+v", got.Fuse)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["fuse"]; !ok {
		t.Fatal("dashboard omits fuse status")
	}
	if s.flowpan != nil {
		t.Fatal("dashboard initialized cloud service")
	}
}
