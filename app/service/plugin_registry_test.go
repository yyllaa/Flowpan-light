package service

import (
	"encoding/json"
	"strings"
	"testing"

	"flowpan/app/core"
)

func TestPluginRegistryReflectsEnabledScheduledAndNeedsConfig(t *testing.T) {
	f := &Flowpan{config: core.Config{
		CookieString:                     "UID=123; CID=abc",
		Plugin115RecycleEnabled:          true,
		Plugin115RecycleScheduleEnabled:  true,
		Plugin115RecycleScheduleTime:     "0 30 3 * * *",
		Plugin115RecycleScheduleDays:     7,
		Plugin115RecycleScheduleAccounts: "main",
		Plugin115SignEnabled:             true,
		Plugin115SignScheduleEnabled:     true,
		Plugin115SignScheduleTime:        "0 0 8 * * *",
		Plugin115SignScheduleAccounts:    "main",
	}}

	registry := f.PluginRegistry()
	if registry.Version == "" || registry.GeneratedAt == "" {
		t.Fatalf("registry metadata missing: %+v", registry)
	}
	if registry.Contract.ID != pluginRegistryContractID || len(registry.Contract.Capabilities) == 0 {
		t.Fatalf("registry contract missing: %+v", registry.Contract)
	}
	if registry.Summary.Total != 7 {
		t.Fatalf("expected 7 registered plugins, got %d", registry.Summary.Total)
	}
	wantIDs := []string{"115-recycle", "115-sign", "login-wallpaper", "115-folder-clean", "strm-url", "local-orphan", "re0"}
	gotIDs := make(map[string]struct{}, len(registry.Plugins))
	for _, plugin := range registry.Plugins {
		gotIDs[plugin.ID] = struct{}{}
	}
	for _, id := range wantIDs {
		if _, ok := gotIDs[id]; !ok {
			t.Fatalf("expected registry plugin %q, got %+v", id, registry.Plugins)
		}
	}
	if len(gotIDs) != len(wantIDs) {
		t.Fatalf("unexpected plugin ids: %+v", gotIDs)
	}
	if registry.Summary.Scheduled != 2 {
		t.Fatalf("scheduled = %d, want 2", registry.Summary.Scheduled)
	}

	recycle := pluginByID(registry.Plugins, "115-recycle")
	if recycle == nil || !recycle.Enabled || recycle.Schedule == nil || !recycle.Schedule.Enabled {
		t.Fatalf("unexpected recycle plugin: %+v", recycle)
	}
	if recycle.Runtime.Version == "" || recycle.Runtime.DataDir == "" || len(recycle.Runtime.Lifecycle) == 0 {
		t.Fatalf("runtime metadata missing: %+v", recycle.Runtime)
	}
	if len(recycle.Actions) < 2 || recycle.Actions[1].Endpoint != "/api/plugins/115/recycle/clean" {
		t.Fatalf("unexpected recycle actions: %+v", recycle.Actions)
	}

}

func TestPluginRegistryRequiresSelected115AccountCredentials(t *testing.T) {
	withoutLogin := &Flowpan{config: core.Config{
		Plugin115SignEnabled:          true,
		Plugin115SignScheduleAccounts: "main",
	}}
	sign := pluginByID(withoutLogin.PluginRegistry().Plugins, "115-sign")
	if sign == nil || sign.Status.State != "needs_config" {
		t.Fatalf("sign status without login = %+v, want needs_config", sign)
	}

	withLogin := &Flowpan{config: core.Config{
		CookieString:                  "UID=123; CID=abc",
		Plugin115SignEnabled:          true,
		Plugin115SignScheduleAccounts: "main",
	}}
	sign = pluginByID(withLogin.PluginRegistry().Plugins, "115-sign")
	if sign == nil || sign.Status.State != "ready" {
		t.Fatalf("sign status with login = %+v, want ready", sign)
	}
}

func TestPluginRegistryDoesNotExposeSecrets(t *testing.T) {
	f := &Flowpan{config: core.Config{
		InteractionWeComCorpID: "corp-secret",
		InteractionWeComSecret: "wecom-secret",
	}}
	data, err := json.Marshal(f.PluginRegistry())
	if err != nil {
		t.Fatal(err)
	}
	raw := string(data)
	for _, secret := range []string{"corp-secret", "wecom-secret"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("registry leaked secret %q in %s", secret, raw)
		}
	}
}

func TestPluginRegistryHealthPassesBuiltins(t *testing.T) {
	f := &Flowpan{config: core.Config{
		CookieString:                     "UID=123; CID=abc",
		Plugin115RecycleEnabled:          true,
		Plugin115RecycleScheduleAccounts: "main",
		Plugin115SignEnabled:             true,
		Plugin115SignScheduleAccounts:    "main",
		Plugin115FolderCleanEnabled:      true,
		Plugin115FolderCleanItems:        `[{"account":"main","path":"/Media","cid":"123"}]`,
		InteractionWeComCorpID:           "corp-secret",
		InteractionWeComSecret:           "wecom-secret",
		PluginWallpaperEnabled:           true,
		EmbyEnabled:                      true,
		EmbyTargetURL:                    "http://emby.example",
		EmbyAPIKey:                       "emby-secret",
	}}

	health := f.PluginRegistryHealth()
	if !health.OK || health.Summary.Failed != 0 {
		t.Fatalf("registry health failed: %+v", health)
	}
	if health.Summary.Passed == 0 {
		t.Fatalf("expected passing health checks: %+v", health)
	}
}

func TestPluginRegistryHealthRejectsBrokenContract(t *testing.T) {
	f := &Flowpan{}
	registry := f.PluginRegistry()
	registry.Plugins = append(registry.Plugins, registry.Plugins[0])
	registry.Plugins[0].Runtime = PluginRuntimeMeta{}
	registry.Plugins[0].Hooks = append(registry.Plugins[0].Hooks, "unknown-hook")
	registry.Plugins[0].Events = append(registry.Plugins[0].Events, PluginEvent{
		ID:      "Bad_Event",
		Label:   "Bad",
		Trigger: "unknown",
		Level:   "critical",
	})
	registry.Plugins[0].Actions = append(registry.Plugins[0].Actions, PluginAction{
		ID:               "Broken_Action",
		Label:            "Broken",
		Kind:             "custom",
		Method:           "PATCH",
		Endpoint:         "plugins/broken",
		RegistryRunnable: true,
		Danger:           true,
	})

	health := ValidatePluginRegistry(registry)
	if health.OK || health.Summary.Failed == 0 {
		t.Fatalf("expected registry health failure: %+v", health)
	}
}

func pluginByID(plugins []PluginDescriptor, id string) *PluginDescriptor {
	for index := range plugins {
		if plugins[index].ID == id {
			return &plugins[index]
		}
	}
	return nil
}
