package pluginstorage

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"flowpan/app/storage"
)

func TestStorageOfflineOperationsUseDeclaredCapability(t *testing.T) {
	d, a := testDriver(t)
	d.definition.Capabilities = append(d.definition.Capabilities, "offline")
	f, err := d.open(context.Background(), d.source(a))
	if err != nil {
		t.Fatal(err)
	}

	var calls []pluginapi.Request
	d.host.Execute = func(_ context.Context, _ plugins.Installation, request pluginapi.Request) (pluginapi.Result, error) {
		calls = append(calls, request)
		if request.Storage.Operation == "offline.resolve" {
			return result(pluginapi.StorageOfflineInfo{ResType: "BT", Name: "sample", Count: 1, Files: []pluginapi.StorageOfflineFile{{Index: 2, Name: "sample.mkv", Size: 42}}})
		}
		return result(pluginapi.StorageOfflineReceipt{TaskID: "offline-task", Done: request.Storage.Operation == "offline.status", Name: "sample"})
	}

	input := pluginapi.StorageOfflineRequest{URL: "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567", FileIndexes: []int{2}}
	info, _, err := f.Offline(context.Background(), "resolve", a.RootID, input)
	if err != nil || info.Name != "sample" || len(info.Files) != 1 || info.Files[0].Index != 2 {
		t.Fatalf("resolve info=%+v err=%v", info, err)
	}
	_, receipt, err := f.Offline(context.Background(), "save", a.RootID, input)
	if err != nil || receipt.TaskID != "offline-task" {
		t.Fatalf("save receipt=%+v err=%v", receipt, err)
	}
	input.TaskID = receipt.TaskID
	_, receipt, err = f.Offline(context.Background(), "status", a.RootID, input)
	if err != nil || !receipt.Done {
		t.Fatalf("status receipt=%+v err=%v", receipt, err)
	}
	if len(calls) != 3 {
		t.Fatalf("provider calls=%d, want 3", len(calls))
	}
	for i, operation := range []string{"offline.resolve", "offline.save", "offline.status"} {
		call := calls[i].Storage
		if call.Operation != operation || call.Params.ParentID != a.RootID || call.Params.Offline == nil {
			t.Fatalf("call %d = %+v", i, call)
		}
		if operation != "offline.status" && call.Params.Offline.URL != input.URL {
			t.Fatalf("call %d lost offline URL: %+v", i, call.Params.Offline)
		}
	}
	if got := calls[0].Storage.Params.Offline.FileIndexes; len(got) != 1 || got[0] != 2 {
		t.Fatalf("file indexes = %v", got)
	}
	encoded, err := json.Marshal(calls[0].Storage.Params)
	if err != nil || !json.Valid(encoded) {
		t.Fatalf("offline params JSON invalid: %s, %v", encoded, err)
	}
}

func TestStorageOfflineRejectsUndeclaredCapabilityAndInvalidOperation(t *testing.T) {
	d, a := testDriver(t)
	f, err := d.open(context.Background(), d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	var calls int
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		calls++
		return result(pluginapi.StorageOfflineInfo{})
	}
	if _, _, err = f.Offline(context.Background(), "resolve", a.RootID, pluginapi.StorageOfflineRequest{URL: "magnet:?xt=urn:btih:hash"}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("undeclared offline capability error = %v", err)
	}
	d.definition.Capabilities = append(d.definition.Capabilities, "offline")
	if _, _, err = f.Offline(context.Background(), "delete", a.RootID, pluginapi.StorageOfflineRequest{}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatalf("invalid offline operation error = %v", err)
	}
	if calls != 0 {
		t.Fatalf("unexpected provider calls = %d", calls)
	}
}

func TestStorageOfflineOperationsPersistRotatedCredentialsWithoutChangingSource(t *testing.T) {
	for _, operation := range []string{"quota", "resolve", "save", "status"} {
		t.Run(operation, func(t *testing.T) {
			d, a := testDriver(t)
			d.definition.Capabilities = append(d.definition.Capabilities, "offline")
			ctx := context.Background()
			source := d.source(a)
			f, err := d.open(ctx, source)
			if err != nil {
				t.Fatal(err)
			}
			expiry := time.Now().Add(time.Hour)
			calls := 0
			d.host.Execute = func(_ context.Context, _ plugins.Installation, request pluginapi.Request) (pluginapi.Result, error) {
				calls++
				if request.Storage.Operation != "offline."+operation {
					t.Fatalf("operation = %q", request.Storage.Operation)
				}
				wantCredentials := string(a.Credentials)
				if calls == 2 {
					wantCredentials = `{"token":"rotated"}`
				}
				if string(request.Storage.Credentials) != wantCredentials {
					t.Fatalf("call %d did not use current credentials", calls)
				}
				var value any = pluginapi.StorageOfflineReceipt{TaskID: "fixture-task"}
				if operation == "quota" {
					value = pluginapi.StorageOfflineQuota{RemainingTimes: 7}
				} else if operation == "resolve" {
					value = pluginapi.StorageOfflineInfo{Name: "fixture.mkv", Count: 1}
				}
				response, _ := result(value)
				if calls == 1 {
					response.Data["storage_credentials"] = pluginapi.StorageCredentials{Credentials: json.RawMessage(`{"token":"rotated"}`), ExpiresAt: expiry}
				}
				return response, nil
			}
			for range 2 {
				if operation == "quota" {
					_, err = f.OfflineQuota(ctx)
				} else {
					_, _, err = f.Offline(ctx, operation, a.RootID, pluginapi.StorageOfflineRequest{URL: "magnet:?xt=urn:btih:fixture", TaskID: "fixture-task"})
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			saved, err := d.load(ctx, a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if calls != 2 || string(saved.Credentials) != `{"token":"rotated"}` || !saved.ExpiresAt.Equal(expiry) {
				t.Fatalf("credential rotation not persisted: calls=%d expiry_saved=%t", calls, saved.ExpiresAt.Equal(expiry))
			}
			if saved.Revision != a.Revision || d.source(saved) != source {
				t.Fatal("credential rotation invalidated source")
			}
		})
	}
}

func TestStorageOfflineReceiptsSurvivePostSubmissionErrors(t *testing.T) {
	for _, operation := range []string{"save", "status"} {
		for _, changed := range []bool{false, true} {
			name := operation + "/provider_error"
			if changed {
				name = operation + "/source_changed"
			}
			t.Run(name, func(t *testing.T) {
				d, a := testDriver(t)
				d.definition.Capabilities = append(d.definition.Capabilities, "offline")
				ctx := context.Background()
				f, err := d.open(ctx, d.source(a))
				if err != nil {
					t.Fatal(err)
				}
				d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
					response, _ := result(pluginapi.StorageOfflineReceipt{TaskID: "created-task", Message: "cloud task failed"})
					if changed {
						updated := a
						updated.Revision += "-changed"
						if err := d.host.Store.SaveStorageAccounts(ctx, d.installation.PluginID, map[string]account{a.ID: updated}, d.installation); err != nil {
							t.Fatal(err)
						}
					} else {
						response.Failed = true
						response.Message = "cloud task failed"
					}
					return response, nil
				}
				_, receipt, err := f.Offline(ctx, operation, a.RootID, pluginapi.StorageOfflineRequest{URL: "magnet:?xt=urn:btih:fixture"})
				if err == nil || receipt.TaskID != "created-task" || receipt.Done {
					t.Fatalf("receipt=%+v err=%v", receipt, err)
				}
				if changed && !errors.Is(err, storage.ErrSourceChanged) {
					t.Fatalf("source error = %v", err)
				}
			})
		}
	}
}
