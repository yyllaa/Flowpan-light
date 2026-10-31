package service

import (
	"flowpan/app/core"
	"testing"
)

func TestFNTVConfigPersistenceAndValidation(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{paths: paths, config: core.Config{StrmLocalPath: "/media/strm", EmbyEnabled: true, EmbyPort: 8081}}
	payload := FNTVConfigPayload{Enabled: true, TargetURL: " http://nas.test:5666/ "}
	if err = f.SaveFNTVConfig(payload); err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.FNTVEnabled || cfg.FNTVTargetURL != "http://nas.test:5666" || cfg.FNTVPort != 8082 || cfg.StrmLocalPath != "/media/strm" {
		t.Fatalf("bad persisted configuration: %+v", f.FNTVConfig())
	}
	before := f.FNTVConfig()
	for _, bad := range []FNTVConfigPayload{
		{Enabled: true, TargetURL: "file:///tmp"},
		{Enabled: true, TargetURL: "http://u:p@nas.test"},
		{Enabled: true, TargetURL: "http://nas.test/v/"},
		{Enabled: true, TargetURL: "http://nas.test", Port: 65536},
		{Enabled: true, TargetURL: "http://nas.test", Port: 8081},
	} {
		if err = f.SaveFNTVConfig(bad); err == nil {
			t.Fatalf("bad config accepted: %+v", bad)
		}
		if f.FNTVConfig() != before {
			t.Fatal("failed validation changed configuration")
		}
	}
}
