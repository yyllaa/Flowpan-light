package server

import (
	"context"
	"flowpan/app/pluginapi"
	"flowpan/app/pluginhost"
	"flowpan/app/plugins"
	"sync/atomic"
	"testing"
)

func TestPluginEventReplayDisableAndScope(t *testing.T) {
	s, e := newServer(t.TempDir(), "")
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	st, e := s.pluginMarketStore()
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	d := pluginapi.Definition{SchemaVersion: 2, APIVersion: "1", ID: "event-fixture", Version: "1.0.0", Name: "Event fixture", Runtime: "builtin", ConfigVersion: 1, Permissions: []string{"events.subscribe"}, Actions: []pluginapi.Action{{ID: "run", Label: "run", Kind: "probe", Idempotent: true}}, Subscriptions: []pluginapi.Subscription{{Type: "file.changed", Action: "run"}}}
	builtin, _ := st.EnsureBuiltinSource(ctx)
	m := plugins.PluginManifest{SchemaVersion: 1, ID: d.ID, Name: d.Name, Version: d.Version, Runtime: plugins.PluginRuntime{Kind: "builtin"}, Permissions: d.Permissions, Definition: &d}
	if e = st.ReplaceCatalog(ctx, builtin.ID, plugins.PluginIndex{SchemaVersion: 1, Plugins: []plugins.PluginManifest{m}}); e != nil {
		t.Fatal(e)
	}
	if _, e = st.InstallCatalogPlugin(ctx, builtin.ID, d.ID); e != nil {
		t.Fatal(e)
	}
	_ = st.SetInstallationEnabled(ctx, d.ID, true)
	_ = st.SaveGrants(ctx, d.ID, pluginapi.Scope{Accounts: []string{"main"}, Directories: []string{"/allowed"}})
	var executed int32
	s.pluginHost, e = pluginhost.New(pluginhost.Adapter{Definition: d, Read: func(context.Context) (pluginapi.Snapshot, error) {
		return pluginapi.Snapshot{Config: map[string]any{}, State: pluginapi.State{Enabled: true}}, nil
	}, Execute: func(ctx context.Context, _ string) (pluginapi.Result, error) {
		r, ok := pluginapi.CurrentRequest(ctx)
		if !ok || r.Event == nil || r.Event.ID != "stable" {
			t.Error("event context lost")
		}
		atomic.AddInt32(&executed, 1)
		return pluginapi.Result{Message: "event processed"}, nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	ev := pluginapi.Event{ID: "stable", Type: "file.changed", SchemaVersion: 1, Scope: pluginapi.Scope{Accounts: []string{"main"}, Directories: []string{"/allowed/book"}}}
	for j := 0; j < 3; j++ {
		if e = s.deliverPluginEvent(ev); e != nil {
			t.Fatal(e)
		}
	}
	q, _ := s.pluginQueue()
	jobs, total, e := q.List(ctx, d.ID, 50, 0)
	if e != nil || total != 1 {
		t.Fatal(jobs, total, e)
	}
	waitPluginCompletion(t, s, jobs[0].ID)
	if executed != 1 {
		t.Fatal("event replay repeated side effect")
	}
	_ = q.Clear(ctx, d.ID)
	if e = s.deliverPluginEvent(ev); e != nil {
		t.Fatal(e)
	}
	_, total, _ = q.List(ctx, d.ID, 50, 0)
	if total != 0 {
		t.Fatal("clearing history lost delivery dedupe")
	}
	ev.ID = "outside"
	ev.Scope.Directories = []string{"/outside"}
	_ = s.deliverPluginEvent(ev)
	_, total, _ = q.List(ctx, d.ID, 50, 0)
	if total != 0 {
		t.Fatal("unauthorized scope delivered")
	}
	_ = st.SetInstallationEnabled(ctx, d.ID, false)
	ev.ID = "disabled"
	ev.Scope.Directories = []string{"/allowed"}
	_ = s.deliverPluginEvent(ev)
	_, total, _ = q.List(ctx, d.ID, 50, 0)
	if total != 0 {
		t.Fatal("disabled plugin received new trigger")
	}
	t.Log("EVENT replay=1 history-clear-replay=0 outside-scope=0 disabled=0 PASS")
}
