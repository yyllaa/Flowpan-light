package pluginstorage

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"flowpan/app/accounts"
	"flowpan/app/core"
	"flowpan/app/plugins"
	"flowpan/app/service"
	"flowpan/app/storage"
)

func TestBuiltinGuangyaRetainsAccountAndScanScope(t *testing.T) {
	ctx := t.Context()
	f, err := service.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := plugins.Open(f.Paths().ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err = store.InitExtensions(ctx); err != nil {
		t.Fatal(err)
	}
	legacy := account{ID: "old-account", Name: "旧账号", Enabled: true, Identity: "same-owner", RootID: "guangya:root", Revision: "account-rev",
		Credentials: json.RawMessage(`{"access_token":"fixture-token"}`)}
	if err = store.SaveBuiltinStorageAccounts(ctx, plugins.BuiltinStoragePluginID, map[string]account{legacy.ID: legacy}); err != nil {
		t.Fatal(err)
	}
	want := storage.Source{Provider: "guangya", Account: legacy.ID, Name: legacy.Name, RootID: legacy.RootID,
		ID: core.StorageSourceID("guangya", legacy.ID, legacy.Identity), Revision: legacy.Revision + ":" + strings.Repeat("a", 64)}
	if err = core.SaveStorageSource(f.Paths(), want); err != nil {
		t.Fatal(err)
	}

	h := &Host{Store: store, Client: &http.Client{Transport: storageTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/userres/v1/file/get_file_list" || r.Header.Get("Authorization") == "" {
			t.Fatalf("directory read did not use the native adapter with retained credentials: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"data":{"total":1,"list":[{"fileId":"movie","fileName":"film.mkv","resType":1}]}}`))}, nil
	})}}
	if err = h.Sync(ctx, f); err != nil {
		t.Fatal(err)
	}
	drives := f.StorageCatalog(ctx)
	if len(drives.Errors) != 0 || !slices.Contains(drives.Sources, want) {
		t.Fatalf("lost legacy source or scan revision: %+v", drives)
	}
	files, err := f.StorageFiles(ctx, want.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, count := core.WithAPIRequestCounter(ctx)
	page, err := files.List(ctx, files.Ref(want.RootID), storage.ListOptions{})
	if err != nil || len(page.Items) != 1 || page.Items[0].Name != "film.mkv" || count.Load() != 1 {
		t.Fatalf("native read failed: files=%+v requests=%d err=%v", page, count.Load(), err)
	}
	created, err := f.AccountCenter().Create(ctx, "guangya", accounts.CreateOptions{Name: "新账号"})
	if err != nil || created.ID == "" || created.ID == legacy.ID {
		t.Fatalf("failed to create a separate native account: %+v %v", created, err)
	}
	if err = h.Sync(ctx, f); err != nil {
		t.Fatal(err)
	}
	directory := f.AccountCenter().Directory(ctx)
	for _, p := range directory.Providers {
		if p.ID == "guangya" && p.ManagedStorage && p.PluginID == "" {
			return
		}
	}
	t.Fatal("native account form missing")
}
