package pluginapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPluginAdaptiveInteractionMenuManifest(t *testing.T) {
	const declaration = `{"schema_version":2,"api_version":"1","id":"menu-fixture","name":"菜单插件","version":"1.0.0","config_version":1,"runtime":"wasm","permissions":["interaction.receive","interaction.read"],"actions":[{"id":"run","label":"运行","kind":"run"}],"interaction":{"commands":[{"name":"music","description":"查询音乐","action":"run"}],"menus":[{"id":"music","label":"音乐查询","command":"music","channels":["wecom","telegram"]}]}}`
	var d Definition
	decoder := json.NewDecoder(strings.NewReader(declaration))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&d); err != nil {
		t.Fatal("MENU_MANIFEST_REJECTED", err)
	}
	if err := d.Validate(); err != nil {
		t.Fatal("MENU_MANIFEST_REJECTED", err)
	}
	t.Log("MENU_MANIFEST_OK")
}

func TestPluginAdaptiveInteractionMenuValidation(t *testing.T) {
	base := Definition{SchemaVersion: 2, APIVersion: "1", ID: "menus", Name: "菜单", Version: "1.0.0", ConfigVersion: 1, Runtime: "wasm",
		Permissions: []string{"interaction.receive", "interaction.read"}, Actions: []Action{{ID: "run", Label: "运行", Kind: "run"}},
		Interaction: &InteractionDefinition{Commands: []InteractionCommand{{Name: "work", Description: "开始", Action: "run"}}, Menus: []InteractionMenu{{ID: "start", Label: "开始", Command: "work"}}}}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Definition){
		func(d *Definition) { d.Interaction.Menus[0].Command = "missing" },
		func(d *Definition) { d.Interaction.Menus[0].ID = "bad-id" },
		func(d *Definition) { d.Interaction.Menus[0].Label = "" },
		func(d *Definition) { d.Interaction.Menus[0].Label = strings.Repeat("长", 21) },
		func(d *Definition) { d.Interaction.Menus[0].Label = "a\nb" },
		func(d *Definition) { d.Interaction.Menus[0].Channels = []string{"unknown"} },
		func(d *Definition) { d.Interaction.Menus[0].Channels = []string{"wecom", "wecom"} },
		func(d *Definition) { d.Interaction.Menus[0].Arguments = strings.Repeat("x", 513) },
		func(d *Definition) { d.Interaction.Menus = append(d.Interaction.Menus, d.Interaction.Menus[0]) },
		func(d *Definition) {
			d.Interaction.Commands[0].Name = "pm_reserved"
			d.Interaction.Menus[0].Command = "pm_reserved"
		},
	} {
		b, _ := json.Marshal(base)
		var d Definition
		_ = json.Unmarshal(b, &d)
		change(&d)
		if err := d.Validate(); err == nil {
			t.Fatal("invalid menu accepted", string(b))
		}
	}
	legacy := base
	legacy.Interaction.Menus = nil
	if err := legacy.Validate(); err != nil {
		t.Fatal("legacy command changed", err)
	}
	if CurrentHostContract("fixture").Features["interaction.menus"] != 1 {
		t.Fatal("menu capability not advertised")
	}
}
