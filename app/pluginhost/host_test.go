package pluginhost

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"flowpan/app/pluginapi"
)

func sampleAdapter() Adapter {
	return Adapter{
		Definition: pluginapi.Definition{SchemaVersion: 2, APIVersion: "1", ID: "sample", Name: "示例", Version: "1.0.0", Runtime: "builtin", ConfigVersion: 1,
			Fields:  []pluginapi.Field{{Key: "enabled", Label: "启用", Type: "boolean"}, {Key: "accounts", Label: "账号", Type: "account-list", Required: true}, {Key: "path", Label: "目录", Type: "path", ReadOnly: true}},
			Actions: []pluginapi.Action{{ID: "inspect", Label: "检测", Kind: "probe"}, {ID: "repair", Label: "修复", Kind: "run", Danger: true, Confirmation: "确认修复？", RequiresResult: &pluginapi.ResultCondition{Field: "remaining", GreaterThan: 0}}}},
		Read: func(context.Context) (pluginapi.Snapshot, error) {
			return pluginapi.Snapshot{Config: map[string]any{"enabled": true, "accounts": []string{"main"}, "path": "/local"}, Options: map[string][]pluginapi.Option{"accounts": {{Value: "main", Label: "大号"}}}, State: pluginapi.State{Enabled: true}}, nil
		},
		Save: func(context.Context, map[string]any) error { return nil },
		Execute: func(_ context.Context, action string) (pluginapi.Result, error) {
			if action == "inspect" {
				return pluginapi.Result{Data: map[string]any{"remaining": 1}}, nil
			}
			return pluginapi.Result{Data: map[string]any{"remaining": 0}}, nil
		},
	}
}

func TestHostRejectsInvalidConfigWithoutCallingPersistence(t *testing.T) {
	a := sampleAdapter()
	calls := 0
	a.Save = func(context.Context, map[string]any) error { calls++; return nil }
	h, err := New(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, config := range []map[string]any{
		nil, {"enabled": true}, {"enabled": "true", "accounts": []string{"main"}},
		{"enabled": true, "accounts": []string{"main"}, "unknown": true},
		{"enabled": true, "accounts": []string{"main"}, "path": "/other"},
		{"enabled": true, "accounts": []string{}}, {"enabled": true, "accounts": "main"},
		{"enabled": true, "accounts": []string{"pool:missing"}}, {"enabled": true, "accounts": []string{"main", "main"}},
	} {
		if err := h.Save(context.Background(), "sample", config); err == nil {
			t.Fatalf("accepted invalid config: %#v", config)
		}
	}
	if calls != 0 {
		t.Fatalf("invalid requests persisted %d times", calls)
	}
	if err := h.Save(context.Background(), "sample", map[string]any{"enabled": false, "accounts": []any{"main"}}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("valid config calls = %d", calls)
	}
}

func TestHostRepairRequiresConfirmationAndInspection(t *testing.T) {
	h, err := New(sampleAdapter())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := h.Execute(ctx, "sample", "repair", true); err == nil {
		t.Fatal("repair accepted before inspection")
	}
	if _, err := h.Execute(ctx, "sample", "inspect", false); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Execute(ctx, "sample", "repair", false); err == nil {
		t.Fatal("repair accepted without confirmation")
	}
	if _, err := h.Execute(ctx, "sample", "repair", true); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Execute(ctx, "sample", "repair", true); err == nil {
		t.Fatal("repair accepted without remaining work")
	}
	if _, err := h.Execute(ctx, "sample", "unregistered", true); err == nil {
		t.Fatal("unknown action accepted")
	}
}

func TestHostSerializesActionsAndSaveAndReleasesFailedRun(t *testing.T) {
	a := sampleAdapter()
	entered, finish := make(chan struct{}), make(chan struct{})
	var runs atomic.Int32
	a.Execute = func(context.Context, string) (pluginapi.Result, error) {
		if runs.Add(1) == 1 {
			close(entered)
			<-finish
			return pluginapi.Result{}, errors.New("fixture failure")
		}
		return pluginapi.Result{}, nil
	}
	h, err := New(a)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	done := make(chan error, 1)
	go func() { _, err := h.Execute(ctx, "sample", "inspect", false); done <- err }()
	<-entered
	snapshot, err := h.Snapshot(ctx, "sample")
	if err != nil || !snapshot.Running {
		t.Fatalf("running snapshot=%+v err=%v", snapshot, err)
	}
	if _, err := h.Execute(ctx, "sample", "inspect", false); err == nil {
		t.Fatal("concurrent action accepted")
	}
	if err := h.Save(ctx, "sample", map[string]any{"enabled": true, "accounts": []string{"main"}}); err == nil {
		t.Fatal("save accepted during execution")
	}
	close(finish)
	if err := <-done; err == nil {
		t.Fatal("expected adapter error")
	}
	if _, err := h.Execute(ctx, "sample", "inspect", false); err != nil {
		t.Fatalf("failed action left plugin locked: %v", err)
	}
}

func TestHostDefinitionAndRegistrationBoundaries(t *testing.T) {
	a := sampleAdapter()
	if _, err := New(a, a); err == nil {
		t.Fatal("duplicate registration accepted")
	}
	a.Definition.SchemaVersion = 999
	if _, err := New(a); err == nil {
		t.Fatal("incompatible schema accepted")
	}
	a = sampleAdapter()
	a.Definition.Fields[0].Type = "javascript"
	if _, err := New(a); err == nil {
		t.Fatal("unknown field renderer accepted")
	}
	a = sampleAdapter()
	a.Definition.Fields[0].VisibleWhen = &pluginapi.Condition{Field: "not-a-field"}
	if _, err := New(a); err == nil {
		t.Fatal("unknown condition reference accepted")
	}
}

func TestHostPanicDoesNotLeavePluginLocked(t *testing.T) {
	a := sampleAdapter()
	count := 0
	a.Execute = func(context.Context, string) (pluginapi.Result, error) {
		count++
		if count == 1 {
			panic("fixture panic")
		}
		return pluginapi.Result{Message: "recovered"}, nil
	}
	h, err := New(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Execute(context.Background(), "sample", "inspect", false); err == nil {
		t.Fatal("panic not reported")
	}
	result, err := h.Execute(context.Background(), "sample", "inspect", false)
	if err != nil || result.Message != "recovered" {
		t.Fatalf("panic left plugin locked: %+v %v", result, err)
	}
}
