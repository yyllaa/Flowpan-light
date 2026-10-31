package plugins

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type sourceRoundTrip func(*http.Request) (*http.Response, error)

func (f sourceRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSourceConditionalRefreshAndDisabledSource(t *testing.T) {
	st, source, m, _ := remoteStoreFixture(t)
	defer st.Close()
	ctx := context.Background()
	calls := 0
	client := &http.Client{Transport: sourceRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "raw.githubusercontent.com" {
			t.Fatalf("unexpected source %s", r.URL.Host)
		}
		if calls == 1 {
			b, _ := json.Marshal(PluginIndex{SchemaVersion: 1, Plugins: []PluginManifest{m}})
			return &http.Response{StatusCode: 200, Header: http.Header{"Etag": {`"fixture-v1"`}, "Last-Modified": {"Thu, 29 Oct 2026 10:00:00 GMT"}}, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
		}
		if r.Header.Get("If-None-Match") != `"fixture-v1"` || r.Header.Get("If-Modified-Since") == "" {
			t.Error("conditional source headers lost")
		}
		return &http.Response{StatusCode: 304, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	if e := st.RefreshSource(ctx, source.ID, client); e != nil {
		t.Fatal(e)
	}
	_ = st.RecordSourceSyncError(ctx, source.ID, context.DeadlineExceeded)
	if e := st.RefreshSource(ctx, source.ID, client); e != nil {
		t.Fatal(e)
	}
	current, _ := st.GetSource(ctx, source.ID)
	if current.LastError != "" || current.LastSyncedAt == "" || calls != 2 {
		t.Fatal("304 status not refreshed", current, calls)
	}
	_ = st.SetSourceEnabled(ctx, source.ID, false)
	if e := st.RefreshSource(ctx, source.ID, client); e == nil || calls != 2 {
		t.Fatal("disabled source fetched")
	}
	t.Log("SOURCE 200+ETag -> 304+status-refresh; disabled outbound=0 PASS")
}

func TestInterruptedLifecycleRestoresOnlyItsPlugin(t *testing.T) {
	st, source, m, archive := remoteStoreFixture(t)
	ctx := context.Background()
	home := filepath.Dir(st.RootDir())
	if e := st.InitExtensions(ctx); e != nil {
		t.Fatal(e)
	}
	_, e := st.InstallRemoteCatalogPluginWithFetcher(ctx, source.ID, m.ID, PackageFetcherFunc(func(context.Context, Source, PluginManifest) ([]byte, error) { return archive, nil }))
	if e != nil {
		t.Fatal(e)
	}
	builtin, e := st.EnsureBuiltinSource(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = st.InstallCatalogPlugin(ctx, builtin.ID, "115-sign"); e != nil {
		t.Fatal(e)
	}
	if e = st.PutPluginState(ctx, m.ID, "value", json.RawMessage(`"before"`), time.Time{}); e != nil {
		t.Fatal(e)
	}
	snap, e := st.backup(ctx, m.ID)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(snap)
	if _, e = st.db.Exec(`INSERT INTO plugin_lifecycle VALUES(?,?)`, m.ID, string(raw)); e != nil {
		t.Fatal(e)
	}
	_ = st.PutPluginState(ctx, m.ID, "value", json.RawMessage(`"interrupted"`), time.Time{})
	_ = st.PutPluginState(ctx, "115-sign", "unrelated", json.RawMessage(`"newer"`), time.Time{})
	if e = st.Close(); e != nil {
		t.Fatal(e)
	}
	st, e = Open(home)
	if e != nil {
		t.Fatal(e)
	}
	if e = st.InitExtensions(ctx); e != nil {
		t.Fatal(e)
	}
	state, _ := st.PluginState(ctx, m.ID, time.Now())
	other, _ := st.PluginState(ctx, "115-sign", time.Now())
	if string(state["value"]) != `"before"` || string(other["unrelated"]) != `"newer"` {
		t.Fatal("recovery changed another plugin", state, other)
	}
	var pending int
	_ = st.db.QueryRow(`SELECT count(*) FROM plugin_lifecycle`).Scan(&pending)
	if pending != 0 {
		t.Fatal("recovered journal retained")
	}
	_ = st.Close()
	t.Log("LIFECYCLE interrupted private mutation restored; unrelated plugin newer data preserved PASS")
}
