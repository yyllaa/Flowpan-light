package pluginruntime

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func guest(t *testing.T, name string) []byte {
	t.Helper()
	root, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	out := filepath.Join(t.TempDir(), "plugin.wasm")
	goexe := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		goexe += ".exe"
	}
	cmd := exec.Command(goexe, "build", "-buildvcs=false", "-o", out, "./plugins/examples/"+name)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("build real guest: %v %s", e, b)
	}
	b, e := os.ReadFile(out)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func release(t *testing.T, id, version string, module []byte) (plugins.PluginManifest, []byte) {
	t.Helper()
	d := pluginapi.Definition{SchemaVersion: 2, APIVersion: "1", ID: id, Version: version, Name: "运行测试", Runtime: "wasm", ConfigVersion: 1, Permissions: []string{"data.read", "data.write", "task.progress", "log.write", "events.subscribe"}, Fields: []pluginapi.Field{{Key: "message", Label: "消息", Type: "text"}, {Key: "token", Label: "密钥", Type: "secret"}}, Actions: []pluginapi.Action{{ID: "run", Label: "运行", Kind: "run", Cancellable: true}}}
	m := plugins.PluginManifest{SchemaVersion: 1, ID: id, Version: version, Name: d.Name, ConfigSchemaVersion: 1, DataSchemaVersion: 1, Runtime: plugins.PluginRuntime{Kind: "wasm", Module: "plugin.wasm"}, Permissions: d.Permissions, Definition: &d, Package: plugins.PluginPackage{URL: "https://github.com/acme/examples/releases/download/v1/" + id + ".zip", CommitSHA: strings.Repeat("a", 40)}}
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, _ := w.Create("manifest.json")
	raw, _ := json.Marshal(m)
	_, _ = f.Write(raw)
	f, _ = w.Create("plugin.wasm")
	_, _ = f.Write(module)
	_ = w.Close()
	sum := sha256.Sum256(b.Bytes())
	m.Package.SHA256 = hex.EncodeToString(sum[:])
	return m, b.Bytes()
}
func TestRealWASMPackageInstallUpgradeRollbackAndSecretIsolation(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	st, e := plugins.Open(home)
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	if e = st.InitExtensions(ctx); e != nil {
		t.Fatal(e)
	}
	source, e := st.AddSource(ctx, plugins.SourceInput{URL: "https://github.com/acme/examples"})
	if e != nil {
		t.Fatal(e)
	}
	module := guest(t, "event-ledger")
	runner := &Runner{Store: st}
	var archive []byte
	fetch := plugins.PackageFetcherFunc(func(context.Context, plugins.Source, plugins.PluginManifest) ([]byte, error) { return archive, nil })
	set := func(version string) plugins.PluginManifest {
		m, b := release(t, "test-ledger", version, module)
		archive = b
		if e = st.ReplaceCatalog(ctx, source.ID, plugins.PluginIndex{SchemaVersion: 1, Plugins: []plugins.PluginManifest{m}}); e != nil {
			t.Fatal(e)
		}
		return m
	}
	health := func(i plugins.Installation, _ string) error {
		res, e := runner.Run(ctx, i, pluginapi.Request{}, "health")
		if res.Failed {
			return fmt.Errorf("unhealthy")
		}
		return e
	}
	set("1.0.0")
	i, e := st.Activate(ctx, source.ID, "test-ledger", fetch, health)
	if e != nil {
		t.Fatal(e)
	}
	if e = st.SetInstallationEnabled(ctx, i.PluginID, true); e != nil {
		t.Fatal(e)
	}
	if e = st.SaveValues(ctx, i.PluginID, map[string]any{"message": "v1", "token": "fixture-secret-value"}); e != nil {
		t.Fatal(e)
	}
	cfg, configured, e := st.ConfigValues(ctx, i.PluginID)
	if e != nil || cfg["token"] != "" || !configured["token"] {
		t.Fatal("secret leaked to config", e)
	}
	if e = st.SaveValues(ctx, i.PluginID, map[string]any{"message": "v1", "token": ""}); e != nil {
		t.Fatal(e)
	}
	secret, e := st.Secret(ctx, i.PluginID, "token")
	if e != nil || secret != "fixture-secret-value" {
		t.Fatal("empty secret update lost existing value")
	}
	dbBytes, _ := os.ReadFile(st.DatabasePath())
	if bytes.Contains(dbBytes, []byte("fixture-secret-value")) {
		t.Fatal("plaintext secret in database")
	}
	request := pluginapi.Request{PluginID: i.PluginID, TaskID: "job", Config: cfg, Event: &pluginapi.Event{ID: "event-1"}}
	for j := 0; j < 2; j++ {
		res, e := runner.Run(ctx, i, request, "run")
		if e != nil || res.Failed || res.Data["count"] != float64(1) {
			t.Fatal("event side effects repeated", res, e)
		}
	}
	set("2.0.0")
	i, e = st.Activate(ctx, source.ID, i.PluginID, fetch, func(i plugins.Installation, old string) error {
		if old != "1.0.0" {
			t.Error("old version lost")
		}
		_ = st.PutPluginState(ctx, i.PluginID, "migration", json.RawMessage(`"version2"`), time.Time{})
		return health(i, old)
	})
	if e != nil || !i.Enabled {
		t.Fatal(i, e)
	}
	if e = st.SaveValues(ctx, i.PluginID, map[string]any{"message": "v2", "token": nil}); e != nil {
		t.Fatal(e)
	}
	// A failed release mutates its own state before failing; no mutation may escape.
	set("3.0.0")
	_, e = st.Activate(ctx, source.ID, i.PluginID, fetch, func(i plugins.Installation, _ string) error {
		_ = st.SaveValues(ctx, i.PluginID, map[string]any{"message": "broken"})
		return errors.New("fixture migration failure")
	})
	if e == nil {
		t.Fatal("broken upgrade activated")
	}
	current, _ := st.GetInstallation(ctx, i.PluginID)
	cfg, _, _ = st.ConfigValues(ctx, i.PluginID)
	if current.Version != "2.0.0" || cfg["message"] != "v2" {
		t.Fatal("failed upgrade did not restore private state")
	}
	// Explicit rollback restores v1 config, encrypted secret and private KV together.
	if e = st.Rollback(ctx, i.PluginID, health); e != nil {
		t.Fatal(e)
	}
	current, _ = st.GetInstallation(ctx, i.PluginID)
	cfg, configured, _ = st.ConfigValues(ctx, i.PluginID)
	state, _ := st.PluginState(ctx, i.PluginID, time.Now())
	if current.Version != "1.0.0" || cfg["message"] != "v1" || !configured["token"] || state["migration"] != nil {
		t.Fatal("rollback mixed code/data/config versions")
	}
	t.Log("INSTALL run configure secret-retain dedupe UPGRADE failed-upgrade-restore ROLLBACK code+data+secret PASS")
}
func TestGuestCancellationMemoryAndCapabilityBoundary(t *testing.T) {
	ctx := context.Background()
	st, e := plugins.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	_ = st.InitExtensions(ctx)
	source, _ := st.AddSource(ctx, plugins.SourceInput{URL: "https://github.com/acme/examples"})
	module := guest(t, "event-ledger")
	m, archive := release(t, "limits", "1.0.0", module)
	_ = st.ReplaceCatalog(ctx, source.ID, plugins.PluginIndex{SchemaVersion: 1, Plugins: []plugins.PluginManifest{m}})
	i, e := st.InstallRemoteCatalogPluginWithFetcher(ctx, source.ID, m.ID, plugins.PackageFetcherFunc(func(context.Context, plugins.Source, plugins.PluginManifest) ([]byte, error) { return archive, nil }))
	if e != nil {
		t.Fatal(e)
	}
	runner := &Runner{Store: st}
	r := pluginapi.Request{PluginID: i.PluginID, TaskID: "one", Input: map[string]any{"method": "http.fetch", "params": map[string]any{"url": "https://example.com"}}}
	result, e := runner.Run(ctx, i, r, "run")
	if e != nil || !result.Failed || !strings.Contains(result.Message, "未获准") {
		t.Fatal("undeclared capability executed", result, e)
	}
	// A recoverable probe cannot gain business writes by declaring a capability.
	i.Manifest.Definition.Actions = []pluginapi.Action{{ID: "probe", Label: "inspect", Kind: "probe", Idempotent: true}}
	r.ActionID = "probe"
	r.Input = map[string]any{"method": "kv.set", "params": map[string]any{"key": "probe-write", "value": "changed"}}
	result, e = runner.Run(ctx, i, r, "run")
	if e != nil || !result.Failed || !strings.Contains(result.Message, "只允许读取") {
		t.Fatal("recoverable probe performed a write", result, e)
	}
	r.ActionID = ""
	r.Input = map[string]any{"test": "spin"}
	limited, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	start := time.Now()
	_, e = runner.Run(limited, i, r, "run")
	cancel()
	if e == nil || time.Since(start) > 5*time.Second {
		t.Fatal("infinite guest was not interrupted", e)
	}
	r.Input = map[string]any{"test": "memory"}
	_, e = runner.Run(ctx, i, r, "run")
	if e == nil {
		t.Fatal("guest exceeded 64 MiB limit")
	}
	t.Log("CAPABILITY_DENIED CANCEL_INFINITE_GUEST MEMORY_64MiB PASS")
}
