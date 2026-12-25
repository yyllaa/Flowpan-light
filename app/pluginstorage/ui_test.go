package pluginstorage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"flowpan/app/accounts"
	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"flowpan/app/storage"
)

func TestStorageFormsDefaultsConditionsReadonlyAndDynamicOptions(t *testing.T) {
	d, a := testDriver(t)
	d.definition.Fields = append(d.definition.Fields,
		pluginapi.Field{Key: "advanced", Label: "高级", Type: "boolean", Default: false},
		pluginapi.Field{Key: "version", Label: "版本", Type: "select", Default: "v2", OptionsSource: "versions", VisibleWhen: &pluginapi.Condition{Field: "advanced", Equals: true}},
		pluginapi.Field{Key: "region", Label: "区域", Type: "text", ReadOnly: true, Default: "cn"},
		pluginapi.Field{Key: "parallel", Label: "并发", Type: "number", Default: 0})
	d.definition.TaskFields = map[string][]pluginapi.Field{"upload": {
		{Key: "quality", Label: "质量", Type: "select", OptionsSource: "qualities", Required: true, Default: "original"},
		{Key: "count", Label: "次数", Type: "number", Default: 0},
	}}
	calls := 0
	d.host.Execute = func(ctx context.Context, i plugins.Installation, r pluginapi.Request) (pluginapi.Result, error) {
		calls++
		if r.Storage.Operation != "ui.options" {
			t.Fatalf("unexpected call: %s", r.Storage.Operation)
		}
		if r.Storage.Account != a.ID || r.Storage.Settings["token"] != "fixture-secret" {
			t.Fatal("account isolation lost")
		}
		if r.Storage.Params.Field == "version" {
			if r.Storage.Context != "account" || r.Storage.Settings["advanced"] != true {
				t.Fatal(r.Storage)
			}
			return result([]pluginapi.Option{{Value: "v2", Label: "第二版"}})
		}
		if r.Storage.Context != "upload" || r.Storage.TaskSettings["count"] != float64(0) && r.Storage.TaskSettings["count"] != 0 {
			t.Fatal(r.Storage)
		}
		return result([]pluginapi.Option{{Value: "original", Label: "原始"}})
	}
	ctx := context.Background()
	ref := accounts.Ref{Provider: d.definition.ID, ID: a.ID}
	v, err := d.Form(ctx, ref, accounts.FormRequest{Scope: "account"})
	if err != nil || v.Values["advanced"] != false || v.Values["parallel"] != 0 || v.Values["region"] != "cn" {
		t.Fatal(v, err)
	}
	if _, ok := v.Values["token"]; ok || calls != 0 {
		t.Fatal("form discovery leaked secrets or called remote")
	}
	_, err = d.Form(ctx, ref, accounts.FormRequest{Scope: "account", Values: map[string]any{"region": "other"}})
	if err == nil {
		t.Fatal("readonly field accepted")
	}
	_, err = d.Form(ctx, ref, accounts.FormRequest{Scope: "account", Field: "version"})
	if err == nil || calls != 0 {
		t.Fatal("hidden field discovery was invoked")
	}
	v, err = d.Form(ctx, ref, accounts.FormRequest{Scope: "account", Field: "version", Values: map[string]any{"advanced": true}})
	if err != nil || len(v.Options) != 1 || calls != 1 {
		t.Fatal(v, err, calls)
	}
	v, err = d.Form(ctx, ref, accounts.FormRequest{Scope: "upload", Validate: true})
	if err != nil || v.Values["quality"] != "original" || calls != 2 {
		t.Fatal(v, err, calls)
	}
	_, err = d.Form(ctx, ref, accounts.FormRequest{Scope: "upload", Validate: true, Values: map[string]any{"quality": "removed"}})
	if err == nil {
		t.Fatal("unavailable dynamic selection accepted")
	}
	_, err = d.Form(ctx, ref, accounts.FormRequest{Scope: "upload", Values: map[string]any{"unknown": true}})
	if err == nil {
		t.Fatal("unknown task value accepted")
	}
	_, err = d.Form(ctx, ref, accounts.FormRequest{Scope: "unknown"})
	if err == nil {
		t.Fatal("unknown context accepted")
	}
}

func TestStorageTaskSessionPinsOptionsWithoutRepeatedDiscovery(t *testing.T) {
	d, a := testDriver(t)
	d.definition.TaskFields = map[string][]pluginapi.Field{"upload": {{Key: "version", Label: "版本", Type: "select", Required: true, OptionsSource: "versions", Default: "v1"}}}
	var seen []string
	d.host.Execute = func(ctx context.Context, i plugins.Installation, r pluginapi.Request) (pluginapi.Result, error) {
		if r.Storage.Operation == "ui.options" {
			t.Fatal("file operation repeated dynamic discovery")
		}
		if r.Storage.Context != "upload" {
			t.Fatal(r.Storage.Context)
		}
		seen = append(seen, r.Storage.TaskSettings["version"].(string))
		return result(pluginapi.StorageEntry{ID: r.Storage.Params.ID, Name: "file"})
	}
	source := d.source(a)
	values := map[string]any{"version": "v1"}
	ctx := storage.WithTaskOptions(context.Background(), source.ID, "upload", values)
	values["version"] = "v2"
	files, err := d.open(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = files.Stat(context.Background(), files.Ref("file")); err != nil {
		t.Fatal(err)
	}
	other, err := d.open(storage.WithTaskOptions(context.Background(), source.ID, "upload", map[string]any{"version": "v2"}), source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = other.Stat(ctx, other.Ref("file")); err != nil {
		t.Fatal(err)
	}
	if strings.Join(seen, ",") != "v1,v2" || files.LinkVariant() == other.LinkVariant() || files.Source() != other.Source() {
		t.Fatal(seen, "cache variant/source binding incorrect")
	}
	// An unrelated source's values cannot enter this account's session.
	clean, err := d.open(storage.WithTaskOptions(ctx, "src_other", "upload", map[string]any{"version": "v2"}), source)
	if err != nil || clean.LinkVariant() != "" {
		t.Fatal(err)
	}
}

func TestStorageDynamicOptionsLateReplyAndFailure(t *testing.T) {
	d, a := testDriver(t)
	d.definition.Fields = append(d.definition.Fields, pluginapi.Field{Key: "version", Type: "select", Label: "版本", OptionsSource: "versions"})
	d.host.Execute = func(ctx context.Context, i plugins.Installation, r pluginapi.Request) (pluginapi.Result, error) {
		return pluginapi.Result{}, errors.New("option endpoint failed")
	}
	_, err := d.Form(context.Background(), accounts.Ref{ID: a.ID}, accounts.FormRequest{Scope: "account", Field: "version"})
	if err == nil {
		t.Fatal("failed options were hidden")
	}
	d.host.Execute = func(ctx context.Context, i plugins.Installation, r pluginapi.Request) (pluginapi.Result, error) {
		records, e := d.records(ctx)
		if e != nil {
			t.Fatal(e)
		}
		next := records[a.ID]
		next.Revision = "changed"
		records[a.ID] = next
		if e = d.host.Store.SaveStorageAccounts(ctx, d.installation.PluginID, records, d.installation); e != nil {
			t.Fatal(e)
		}
		return result([]pluginapi.Option{{Value: "old", Label: "旧版本"}})
	}
	_, err = d.Form(context.Background(), accounts.Ref{ID: a.ID}, accounts.FormRequest{Scope: "account", Field: "version"})
	if !errors.Is(err, storage.ErrSourceChanged) {
		t.Fatal("late reply accepted", err)
	}
}

func TestStorageHiddenRequiredAndReadonlyAuthValues(t *testing.T) {
	fields := []pluginapi.Field{{Key: "enabled", Label: "开关", Type: "boolean", Default: false}, {Key: "extra", Label: "额外参数", Type: "text", Required: true, VisibleWhen: &pluginapi.Condition{Field: "enabled", Equals: true}}}
	values, err := normalizeFields(fields, nil, nil, true)
	if err != nil || values["enabled"] != false {
		t.Fatal(values, err)
	}
	if _, err = normalizeFields(fields, nil, map[string]any{"enabled": true}, true); err == nil {
		t.Fatal("visible required value ignored")
	}
	d, a := testDriver(t)
	d.definition.Fields = append(d.definition.Fields, pluginapi.Field{Key: "remote_version", Label: "服务版本", Type: "text", ReadOnly: true})
	auth := pluginapi.StorageAuth{State: accounts.Confirmed, Identity: a.Identity, RootID: a.RootID, Credentials: json.RawMessage(`{"token":"new"}`), Values: map[string]any{"remote_version": "2026"}}
	err = d.commit(context.Background(), a, a, auth)
	next, e := d.load(context.Background(), a.ID)
	if err != nil || e != nil || next.Settings["remote_version"] != "2026" {
		t.Fatal(next, err, e)
	}
}
