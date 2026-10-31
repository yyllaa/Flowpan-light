package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBuiltinCatalogRefreshDropsRemovedEmbyHelper(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	source, err := store.EnsureBuiltinSource(ctx)
	if err != nil {
		t.Fatal(err)
	}
	previous := BuiltinIndex()
	previous.Plugins = append(previous.Plugins, PluginManifest{
		SchemaVersion: ManifestSchemaVersion, ID: "emby-helper", Version: "builtin-v1", Name: "Emby 辅助",
		Runtime: PluginRuntime{Kind: RuntimeKindBuiltin},
	})
	if err := store.ReplaceCatalog(ctx, source.ID, previous); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureBuiltinSource(ctx); err != nil {
		t.Fatal(err)
	}
	items, err := store.ListCatalog(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Manifest.ID == "emby-helper" {
			t.Fatal("removed builtin returned after refreshing a saved catalog")
		}
	}
	if len(items) != len(BuiltinIndex().Plugins) {
		t.Fatal("refresh changed the remaining builtin catalog")
	}
	if _, err := store.InstallCatalogPlugin(ctx, source.ID, "emby-helper"); err == nil {
		t.Fatal("removed builtin can still be installed")
	}
}

func TestStoreCatalogAndInstallationPersistence(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	builtinSource, err := store.EnsureBuiltinSource(ctx)
	if err != nil {
		t.Fatalf("EnsureBuiltinSource() error = %v", err)
	}
	catalog, err := store.ListCatalog(ctx, builtinSource.ID)
	if err != nil {
		t.Fatalf("ListCatalog() error = %v", err)
	}
	if len(catalog) != len(BuiltinIndex().Plugins) {
		t.Fatalf("ListCatalog() returned %d built-ins, want %d", len(catalog), len(BuiltinIndex().Plugins))
	}
	if catalog[0].Source.ID != builtinSource.ID || catalog[0].Manifest.ID == "" {
		t.Fatalf("ListCatalog() returned invalid item %#v", catalog[0])
	}

	builtin, err := store.InstallCatalogPlugin(ctx, builtinSource.ID, "115-sign")
	if err != nil {
		t.Fatalf("InstallCatalogPlugin(builtin) error = %v", err)
	}
	if builtin.State != InstallStateInstalled {
		t.Fatalf("built-in state = %q, want %q", builtin.State, InstallStateInstalled)
	}
	if err := store.SetInstallationEnabled(ctx, builtin.PluginID, true); err != nil {
		t.Fatalf("SetInstallationEnabled(builtin) error = %v", err)
	}

	remoteSource, err := store.AddSource(ctx, SourceInput{URL: "https://github.com/acme/market"})
	if err != nil {
		t.Fatalf("AddSource() error = %v", err)
	}
	if !remoteSource.Enabled {
		t.Fatal("AddSource() created a disabled source")
	}
	remoteManifest := testRemoteManifest("")
	if err := store.ReplaceCatalog(ctx, remoteSource.ID, PluginIndex{
		SchemaVersion: ManifestSchemaVersion,
		Name:          "Test marketplace",
		Plugins:       []PluginManifest{remoteManifest},
	}); err != nil {
		t.Fatalf("ReplaceCatalog() error = %v", err)
	}
	registered, err := store.InstallCatalogPlugin(ctx, remoteSource.ID, remoteManifest.ID)
	if err != nil {
		t.Fatalf("InstallCatalogPlugin(remote) error = %v", err)
	}
	if registered.State != InstallStateRegistered {
		t.Fatalf("remote state = %q, want %q", registered.State, InstallStateRegistered)
	}
	if _, err := os.Stat(registered.PackageDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("registered remote package directory stat error = %v, want not exist", err)
	}
	if err := store.SetInstallationEnabled(ctx, registered.PluginID, true); !errors.Is(err, ErrPluginNotReady) {
		t.Fatalf("SetInstallationEnabled(registered) error = %v, want ErrPluginNotReady", err)
	}

	if err := store.SetPluginConfig(ctx, registered.PluginID, "mode", json.RawMessage(`"safe"`)); err != nil {
		t.Fatalf("SetPluginConfig() error = %v", err)
	}
	if err := store.PutPluginState(ctx, registered.PluginID, "last-run", json.RawMessage(`{"ok":true}`), time.Time{}); err != nil {
		t.Fatalf("PutPluginState() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	store, err = Open(dir)
	if err != nil {
		t.Fatalf("Open(reopen) error = %v", err)
	}
	defer func() { _ = store.Close() }()
	persisted, err := store.GetInstallation(ctx, registered.PluginID)
	if err != nil {
		t.Fatalf("GetInstallation(reopen) error = %v", err)
	}
	if persisted.State != InstallStateRegistered || persisted.DataDir != filepath.Join(store.RootDir(), "data", registered.PluginID) {
		t.Fatalf("persisted installation = %#v", persisted)
	}
	config, err := store.PluginConfig(ctx, registered.PluginID)
	if err != nil || string(config["mode"]) != `"safe"` {
		t.Fatalf("PluginConfig(reopen) = %q, %v", config["mode"], err)
	}
	state, err := store.PluginState(ctx, registered.PluginID, time.Time{})
	if err != nil || string(state["last-run"]) != `{"ok":true}` {
		t.Fatalf("PluginState(reopen) = %q, %v", state["last-run"], err)
	}
}

func TestStorePluginStateExpiryAndSecretBoundary(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() { _ = store.Close() }()

	manifest := testRemoteManifest("")
	manifest.Config = append(manifest.Config, PluginConfigField{Key: "api-key", Type: "secret", Label: "API key"})
	source, err := store.AddSource(ctx, SourceInput{URL: "https://github.com/acme/market"})
	if err != nil {
		t.Fatalf("AddSource() error = %v", err)
	}
	if err := store.ReplaceCatalog(ctx, source.ID, PluginIndex{SchemaVersion: ManifestSchemaVersion, Plugins: []PluginManifest{manifest}}); err != nil {
		t.Fatalf("ReplaceCatalog() error = %v", err)
	}
	installation, err := store.InstallCatalogPlugin(ctx, source.ID, manifest.ID)
	if err != nil {
		t.Fatalf("InstallCatalogPlugin() error = %v", err)
	}
	if err := store.SetPluginConfig(ctx, installation.PluginID, "api-key", json.RawMessage(`"not-stored"`)); !errors.Is(err, ErrSecretStoreRequired) {
		t.Fatalf("SetPluginConfig(secret) error = %v, want ErrSecretStoreRequired", err)
	}

	expires := time.Date(2026, 8, 25, 10, 0, 0, 0, time.UTC)
	if err := store.PutPluginState(ctx, installation.PluginID, "temporary", json.RawMessage(`1`), expires); err != nil {
		t.Fatalf("PutPluginState() error = %v", err)
	}
	state, err := store.PluginState(ctx, installation.PluginID, expires.Add(time.Second))
	if err != nil {
		t.Fatalf("PluginState() error = %v", err)
	}
	if _, exists := state["temporary"]; exists {
		t.Fatal("PluginState() retained expired state")
	}
}
