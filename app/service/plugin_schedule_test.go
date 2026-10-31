package service

import (
	"encoding/json"
	"reflect"
	"testing"

	"flowpan/app/core"
)

func TestPluginScheduleOnlyReturnsLoggedPoolAccounts(t *testing.T) {
	accountsJSON, err := json.Marshal([]Sub115PoolAccount{
		{ID: legacySub115PoolAccountID, Name: "小号1", Enabled: true, CookieString: "UID=1; CID=a; SEID=b"},
		{ID: "small-2", Name: "小号2", Enabled: true},
		{ID: "small-3", Name: "小号3", Enabled: false, CookieString: "UID=3; CID=c; SEID=d"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{config: core.Config{
		Sub115PoolAccounts:               string(accountsJSON),
		Plugin115RecycleScheduleAccounts: "main,sub115,pool:small-2,pool:small-3",
		Plugin115SignScheduleAccounts:    "main,sub115,pool:small-2,pool:small-3",
	}}
	cfg := f.GetPluginScheduleConfig()
	want := []string{"main", "sub115"}
	if !reflect.DeepEqual(cfg.Recycle.Accounts, want) {
		t.Fatalf("recycle accounts = %#v, want %#v", cfg.Recycle.Accounts, want)
	}
	if !reflect.DeepEqual(cfg.Sign.Accounts, want) {
		t.Fatalf("sign accounts = %#v, want %#v", cfg.Sign.Accounts, want)
	}
}

func TestPluginScheduleAcceptsLoggedNonLegacyPoolAccount(t *testing.T) {
	accountsJSON, err := json.Marshal([]Sub115PoolAccount{
		{ID: "small-1", Name: "小号1", Enabled: true, CookieString: "UID=1; CID=a; SEID=b"},
		{ID: "small-2", Name: "小号2", Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{config: core.Config{Sub115PoolAccounts: string(accountsJSON)}}
	got := f.normalizeAvailablePlugin115Accounts([]string{"pool:small-1", "pool:small-2"})
	want := []string{"pool:small-1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("accounts = %#v, want %#v", got, want)
	}
}

func TestPluginScheduleSavesFolderCleanConfig(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{paths: paths, config: core.Config{}}
	saved, err := f.SavePluginScheduleConfig(PluginScheduleConfig{
		Recycle: Plugin115RecycleScheduleConfig{Cron: defaultRecycleScheduleCron, Accounts: []string{"main"}},
		Sign:    Plugin115SignScheduleConfig{Cron: defaultSignScheduleCron, Accounts: []string{"main"}},
		Cards:   &PluginCardConfig{FolderClean: true},
		FolderClean: []Plugin115FolderCleanTarget{
			{Account: "main", Path: "/Media/Temp", CID: "123"},
			{Account: "main", Path: "/Media/Temp", CID: "456"},
			{Account: "sub115", Path: "/Receive", ID: 789},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Cards.FolderClean || len(saved.FolderClean) != 2 {
		t.Fatalf("saved folder clean = %+v cards=%+v", saved.FolderClean, saved.Cards)
	}
	if saved.FolderClean[0].CID != "123" || saved.FolderClean[1].ID != 789 {
		t.Fatalf("saved folder clean ids = %+v", saved.FolderClean)
	}
	persisted, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if !persisted.Plugin115FolderCleanEnabled {
		t.Fatal("folder clean enabled flag was not persisted")
	}
	decoded := decodePluginFolderCleanItems(persisted.Plugin115FolderCleanItems)
	if !reflect.DeepEqual(decoded, saved.FolderClean) {
		t.Fatalf("persisted folder clean = %#v, want %#v", decoded, saved.FolderClean)
	}
}

func TestPlugin115FolderCleanTargetID(t *testing.T) {
	if got := plugin115FolderCleanTargetID(Plugin115FolderCleanTarget{ID: 456, CID: "123"}); got != 456 {
		t.Fatalf("ID priority got %d", got)
	}
	if got := plugin115FolderCleanTargetID(Plugin115FolderCleanTarget{CID: "123"}); got != 123 {
		t.Fatalf("CID parse got %d", got)
	}
	for _, target := range []Plugin115FolderCleanTarget{{CID: "bad"}, {CID: "-1"}, {}} {
		if got := plugin115FolderCleanTargetID(target); got != 0 {
			t.Fatalf("invalid target %+v got %d", target, got)
		}
	}
}
