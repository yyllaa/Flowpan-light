package pluginstorage

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flowpan/app/plugins"
	"flowpan/app/service"
	"flowpan/app/storage"
)

func quickUpgradeArchive(t *testing.T, version string) []byte {
	t.Helper()
	if dir := os.Getenv("FLOWPAN_WOPAN_UPGRADE_PACKAGES"); dir != "" {
		archive, err := os.ReadFile(filepath.Join(dir, "storage-wopan-"+version+".zip"))
		if err != nil {
			t.Fatal(err)
		}
		return archive
	}
	manifest, err := os.ReadFile("../../plugins/storage/wopan/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m plugins.PluginManifest
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	m.Version, m.Definition.Version = version, version
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("manifest.json")
	if err := json.NewEncoder(w).Encode(m); err != nil {
		t.Fatal(err)
	}
	w, _ = z.Create(m.Runtime.Module)
	_, _ = w.Write([]byte{0, 97, 115, 109, 1, 0, 0, 0})
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCanRecheckQuickUpgrade(t *testing.T) {
	ctx := t.Context()
	f, err := service.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := plugins.Open(f.Paths().ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.InitExtensions(ctx); err != nil {
		t.Fatal(err)
	}
	h := &Host{Store: s}
	// Drive the real install, snapshot, account storage and provider binding.
	// No provider code or network access is needed to authorize a recheck.
	install := func(version string) *driver {
		t.Helper()
		archive := quickUpgradeArchive(t, version)
		if _, err := s.ImportPackage(ctx, archive, func(plugins.Installation, string) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if err := h.Sync(ctx, f); err != nil {
			t.Fatal(err)
		}
		d := h.bound[quickPluginV1]
		if d == nil || d.installation.Version != version {
			t.Fatalf("missing binding for %s: %+v", version, h.issues)
		}
		return d
	}
	a := account{ID: randomID(), Identity: "fixture", RootID: quickRootV1, Enabled: true, Revision: randomID()}
	old := install("0.2.10")
	if err := old.saveRecords(ctx, map[string]account{a.ID: a}); err != nil {
		t.Fatal(err)
	}
	before := old.source(a)
	current := install("0.2.11")
	after := current.source(a)
	check := func() bool { return h.CanRecheckQuickUpgrade(ctx, before.ID, before.Revision, after.Revision) }
	if !check() {
		t.Fatal("valid upgrade rejected")
	}
	if _, err := current.open(ctx, before); !errors.Is(err, storage.ErrSourceChanged) {
		t.Fatal("ordinary old-scope check changed", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*driver)
	}{
		{"source repository", func(d *driver) { d.installation.SourceID++ }},
		{"config schema", func(d *driver) { d.installation.ConfigSchemaVersion++ }},
		{"data schema", func(d *driver) { d.installation.Manifest.DataSchemaVersion++ }},
		{"other version", func(d *driver) { d.installation.Version = "0.2.12" }},
		{"built-in", func(d *driver) { d.builtin = h.bound[plugins.BuiltinStoragePluginID].builtin }},
		{"different provider", func(d *driver) { d.definition.ID = plugins.BuiltinStorageProviderID }},
	} {
		changed := *current
		tc.change(&changed)
		h.bound[quickPluginV1] = &changed
		if check() {
			t.Errorf("%s change accepted", tc.name)
		}
		h.bound[quickPluginV1] = current
	}
	other := randomID()
	for _, tc := range []struct{ name, id, old, current string }{
		{"source", "other", before.Revision, after.Revision},
		{"same", after.ID, after.Revision, after.Revision},
		{"previous account", after.ID, other + ":" + old.revision, after.Revision},
		{"unknown account", after.ID, other + ":" + old.revision, other + ":" + current.revision},
		{"old fingerprint", after.ID, a.Revision + ":" + strings.Repeat("0", 64), after.Revision},
		{"new fingerprint", after.ID, before.Revision, a.Revision + ":" + strings.Repeat("0", 64)},
	} {
		if h.CanRecheckQuickUpgrade(ctx, tc.id, tc.old, tc.current) {
			t.Errorf("%s change accepted", tc.name)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if h.CanRecheckQuickUpgrade(cancelled, after.ID, before.Revision, after.Revision) {
		t.Fatal("cancelled lookup accepted")
	}
	for _, modify := range []func(*account){
		func(a *account) { a.Enabled = false },
		func(a *account) { a.Identity = "replaced" },
		func(a *account) { a.RootID = "other:root" },
		func(a *account) { a.Revision = randomID() },
	} {
		changed := a
		modify(&changed)
		if err := current.saveRecords(ctx, map[string]account{a.ID: changed}); err != nil {
			t.Fatal(err)
		}
		if check() {
			t.Fatal("changed account accepted")
		}
	}
	if err := current.saveRecords(ctx, map[string]account{a.ID: a}); err != nil || !check() {
		t.Fatal("account restore failed", err)
	}
	if err := s.SetInstallationEnabled(ctx, quickPluginV1, false); err != nil || check() {
		t.Fatal("disabled plugin or stale binding accepted", err)
	}
}
