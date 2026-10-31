package server

import (
	"encoding/json"
	"os"
	"testing"

	"flowpan/app/core"
)

func TestFuseTierCacheSettingsLimitsAndLegacy(t *testing.T) {
	t.Setenv("FLOWPAN_FUSE_CONFIG", "")
	s := &server{paths: core.Paths{ConfigDir: t.TempDir()}}
	code, cfg := fuseTestRequest(t, s, "POST", `{"enabled":false,"pan_path":"/media","mountpoint":"/mnt/cloud","cache_bytes":67108864}`)
	if code != 200 || cfg.CacheBytes != 64<<20 || cfg.DiskCacheBytes != 8<<30 {
		t.Fatal("legacy cache settings", code, cfg)
	}
	for _, n := range []int64{-1, 1, 1 << 40} {
		cfg.DiskCacheBytes = n
		b, _ := json.Marshal(cfg)
		if code, _ := fuseTestRequest(t, s, "POST", string(b)); code != 400 {
			t.Fatal("invalid disk budget", n, code)
		}
	}
	cfg.DiskCacheBytes = 2 << 30
	cfg.DiskCacheDisabled = true
	b, _ := json.Marshal(cfg)
	code, got := fuseTestRequest(t, s, "POST", string(b))
	if code != 200 || got != cfg {
		t.Fatal("disk optout roundtrip", code, got)
	}
	files, err := os.ReadDir(s.paths.ConfigDir)
	if err != nil || len(files) != 1 || files[0].Name() != "fuse.json" {
		t.Fatal("settings touched cache/cloud", err, files)
	}
	t.Log("CACHE_CONFIG legacy_64MiB=retained default_disk=8GiB invalid_limits=rejected disk_optout=roundtrip settings_cloud_requests=0")
}
