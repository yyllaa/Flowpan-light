package service

import (
	"testing"

	"flowpan/app/core"
)

func TestSaveEmbyConfigKeepsSavedSecretsWhenPayloadBlank(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			EmbyTargetURL:    "http://emby.example",
			EmbyAPIKey:       "saved-api-key",
			EmbyNotifyToken:  "saved-webhook-token",
			EmbyPlaybackMode: core.EmbyModeProxy,
			EmbyPort:         8090,
		},
	}

	if err := f.SaveEmbyConfig(EmbyConfigPayload{PlaybackMode: core.EmbyModeRedirect}); err != nil {
		t.Fatal(err)
	}
	if f.config.EmbyTargetURL != "http://emby.example" ||
		f.config.EmbyAPIKey != "saved-api-key" ||
		f.config.EmbyNotifyToken != "saved-webhook-token" {
		t.Fatalf("saved emby config was cleared: %#v", f.config)
	}
}

func TestSaveEmbyConfigPersistsUserPlaybackRules(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{paths: paths}
	payload := EmbyConfigPayload{
		PlaybackMode: core.EmbyModeProxy,
		UserPlaybackRules: []core.EmbyUserPlaybackRule{
			{UserID: " user-a ", UserName: " Alice ", Mode: core.EmbyModeDisabled},
			{UserID: "user-b", Mode: core.EmbyModeRedirect},
		},
	}
	if err := f.SaveEmbyConfig(payload); err != nil {
		t.Fatal(err)
	}
	got := f.EmbyConfig()
	if got.PlaybackMode != core.EmbyModeProxy || len(got.UserPlaybackRules) != 2 {
		t.Fatalf("unexpected saved emby config: %#v", got)
	}
	if got.UserPlaybackRules[0].UserID != "user-a" || got.UserPlaybackRules[0].UserName != "Alice" || got.UserPlaybackRules[0].Mode != core.EmbyModeDisabled {
		t.Fatalf("unexpected normalized rule: %#v", got.UserPlaybackRules[0])
	}
	persisted, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if len(persisted.EmbyUserPlaybackRules) != 2 || persisted.EmbyUserPlaybackRules[0].Mode != core.EmbyModeDisabled {
		t.Fatalf("user playback rules were not persisted: %#v", persisted.EmbyUserPlaybackRules)
	}
}
