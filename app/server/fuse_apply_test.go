package server

import (
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"flowpan/app/core"
	"flowpan/app/service"
)

func TestFuseApplyTransactionRecoveryAndBusy(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux mount lifecycle")
	}
	t.Setenv("FLOWPAN_FUSE_CONFIG", "")
	s := &server{paths: core.Paths{ConfigDir: t.TempDir()}}
	old := service.FuseConfig{Enabled: true, PanPath: "/old", Mountpoint: "/mnt/cloud", ChunkBytes: 65536, CacheBytes: 131072}
	b, _ := json.Marshal(old)
	if err := saveFuseSettings(s.fuseConfigFile(), b); err != nil {
		t.Fatal(err)
	}
	s.fuseActive = &old
	next := old
	next.PanPath = "/next"
	stops, starts := 0, 0
	s.fuseStop = func() error { stops++; return errors.New("busy fixture") }
	start := func(service.FuseConfig) error { starts++; return nil }
	if err := s.applyFuseConfig(next, start); err == nil || stops != 1 || starts != 0 {
		t.Fatal("busy mount changed", err, stops, starts)
	}
	if got, _ := os.ReadFile(s.fuseConfigFile()); string(got) != string(b) {
		t.Fatal("busy request changed config")
	}
	s.fuseStop = func() error { stops++; s.fuseActive = nil; return nil }
	start = func(cfg service.FuseConfig) error {
		starts++
		if cfg == next {
			return errors.New("new mount fixture failure")
		}
		s.fuseActive = &cfg
		s.fuseStop = func() error { return nil }
		return nil
	}
	if err := s.applyFuseConfig(next, start); err == nil || !strings.Contains(err.Error(), "旧挂载已恢复") {
		t.Fatal("missing rollback", err)
	}
	if *s.fuseActive != old || starts != 2 {
		t.Fatal("old mount not restored", starts)
	}
	if got, _ := os.ReadFile(s.fuseConfigFile()); string(got) != string(b) {
		t.Fatal("failed apply changed saved config")
	}
	if err := s.applyFuseConfig(old, start); err != nil || starts != 2 {
		t.Fatal("identical save restarted mount", err)
	}
	t.Log("APPLY_TRANSACTION busy=old_live config_rollback=exact old_mount_recovery=PASS identical_save=no_remount")
}

func TestFuseApplyFailedInitialEnableRestoresAbsentConfig(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux mount lifecycle")
	}
	t.Setenv("FLOWPAN_FUSE_CONFIG", "")
	s := &server{paths: core.Paths{ConfigDir: t.TempDir()}}
	err := s.applyFuseConfig(service.FuseConfig{Enabled: true}, func(service.FuseConfig) error { return errors.New("fixture") })
	if err == nil {
		t.Fatal("failed enable was successful")
	}
	if _, err := os.Stat(s.fuseConfigFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed enable left config", err)
	}
}
