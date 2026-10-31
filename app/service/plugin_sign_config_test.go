package service

import (
	"testing"

	"flowpan/app/core"
)

func TestPluginSignConfigPreservesOtherPluginsAndLegacyRoundTrip(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{paths: paths, config: core.Config{Plugin115RecycleEnabled: true, Plugin115RecycleScheduleDays: 17, PluginWallpaperSource: "bing", Plugin115FolderCleanItems: "fixture-folder-data", Plugin115RecycleMainPassword: "fixture-secret"}}
	input := PluginSignConfig{Enabled: true, Scheduled: true, Cron: "0 15 9 * * *", Accounts: []string{"main"}}
	if err := f.SavePluginSignConfig(input); err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Plugin115RecycleEnabled || cfg.Plugin115RecycleScheduleDays != 17 || cfg.PluginWallpaperSource != "bing" || cfg.Plugin115FolderCleanItems != "fixture-folder-data" || cfg.Plugin115RecycleMainPassword != "fixture-secret" {
		t.Fatal("sign save changed another plugin")
	}
	legacy := f.GetPluginScheduleConfig()
	if !legacy.Sign.Enabled || legacy.Sign.Cron != input.Cron || !legacy.Cards.Sign {
		t.Fatalf("legacy config diverged: %+v", legacy.Sign)
	}
	reopened := &Flowpan{paths: paths, config: cfg}
	if got := reopened.PluginSignConfig(); !got.Enabled || !got.Scheduled || got.Cron != input.Cron || len(got.Accounts) != 1 || got.Accounts[0] != "main" {
		t.Fatalf("restart config = %+v", got)
	}
	for _, invalid := range []PluginSignConfig{
		{Cron: "0 99 8 * * *", Accounts: []string{"main"}},
		{Cron: input.Cron, Accounts: []string{"pool:gone"}},
		{Cron: input.Cron},
	} {
		if err := f.SavePluginSignConfig(invalid); err == nil {
			t.Fatalf("invalid config accepted: %+v", invalid)
		}
	}
	if f.PluginSignConfig().Cron != input.Cron {
		t.Fatal("failed validation changed config")
	}
}
