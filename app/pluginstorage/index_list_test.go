package pluginstorage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"flowpan/app/storage"
)

func TestIndexListUsesConcurrentReadOnlyInvocations(t *testing.T) {
	d, account := testDriver(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	files, err := d.open(ctx, d.source(account))
	if err != nil {
		t.Fatal(err)
	}
	if concurrency := files.IndexListConcurrency(); concurrency != 1 {
		t.Fatalf("legacy provider index concurrency = %d, want 1", concurrency)
	}
	d.host.Execute = func(_ context.Context, _ plugins.Installation, req pluginapi.Request) (pluginapi.Result, error) {
		if req.Storage.Params.IndexListReadOnly {
			return pluginapi.Result{}, fmt.Errorf("legacy provider received read-only flag")
		}
		return result(pluginapi.StoragePage{})
	}
	if _, err := files.ListForIndex(ctx, files.Ref("legacy"), storage.ListOptions{}); err != nil {
		t.Fatal(err)
	}

	d.definition.IndexListConcurrency = 4
	if concurrency := files.IndexListConcurrency(); concurrency != 4 {
		t.Fatalf("opted-in provider index concurrency = %d, want 4", concurrency)
	}
	started := make(chan string, 2)
	release := make(chan struct{})
	d.host.Execute = func(ctx context.Context, _ plugins.Installation, req pluginapi.Request) (pluginapi.Result, error) {
		if !req.Storage.Params.IndexListReadOnly || req.Storage.Operation != "list" {
			return pluginapi.Result{}, fmt.Errorf("expected a read-only index List")
		}
		parent := req.Storage.Params.ParentID
		started <- parent
		select {
		case <-ctx.Done():
			return pluginapi.Result{}, ctx.Err()
		case <-release:
			return result(pluginapi.StoragePage{Items: []pluginapi.StorageEntry{{ID: parent + ":child"}}})
		}
	}
	pages := make(chan error, 2)
	for _, parent := range []string{"first", "second"} {
		go func() {
			page, err := files.ListForIndex(ctx, files.Ref(parent), storage.ListOptions{})
			if err == nil && (len(page.Items) != 1 || page.Items[0].Ref != files.Ref(parent+":child")) {
				err = fmt.Errorf("listing %s returned %v", parent, page.Items)
			}
			pages <- err
		}()
	}
	parents := make(map[string]bool)
	for range 2 {
		select {
		case parent := <-started:
			parents[parent] = true
		case <-ctx.Done():
			t.Fatal("index listings did not execute concurrently")
		}
	}
	close(release)
	if !parents["first"] || !parents["second"] {
		t.Fatalf("unexpected parents: %v", parents)
	}
	for range 2 {
		if err := <-pages; err != nil {
			t.Fatal(err)
		}
	}
}

func TestIndexListRecoversOnlyTypedExpiryWithExistingSerializedCall(t *testing.T) {
	d, account := testDriver(t)
	d.definition.IndexListConcurrency = 4
	ctx := context.Background()
	files, err := d.open(ctx, d.source(account))
	if err != nil {
		t.Fatal(err)
	}
	makeFailure := func(code string) pluginapi.Result {
		failure := pluginapi.StorageError{Code: code, Status: 401, Message: code}
		return pluginapi.Result{Failed: true, Data: map[string]any{"storage_error": failure}}
	}
	var gates int
	ctx = core.WithAPIRequestStartGate(ctx, func(context.Context) error {
		gates++
		return nil
	})
	var calls []bool
	d.host.Execute = func(ctx context.Context, _ plugins.Installation, req pluginapi.Request) (pluginapi.Result, error) {
		if err := core.WaitAPIRequestStart(ctx); err != nil {
			return pluginapi.Result{}, err
		}
		readOnly := req.Storage.Params.IndexListReadOnly
		calls = append(calls, readOnly)
		if readOnly {
			return makeFailure(pluginapi.StorageErrorCodeTokenExpired), nil
		}
		response, _ := result(pluginapi.StoragePage{})
		response.Data["storage_credentials"] = pluginapi.StorageCredentials{Credentials: json.RawMessage(`{"token":"replacement"}`)}
		return response, nil
	}
	if _, err := files.ListForIndex(ctx, files.Ref("root"), storage.ListOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || !calls[0] || calls[1] || gates != 2 {
		t.Fatalf("expiry recovery read-only flags = %v, request starts = %d", calls, gates)
	}
	saved, err := d.load(ctx, account.ID)
	if err != nil || string(saved.Credentials) != `{"token":"replacement"}` {
		t.Fatal("serialized recovery did not save credentials", err)
	}

	nonExpiryCalls := 0
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		nonExpiryCalls++
		return makeFailure("access_denied"), nil
	}
	_, err = files.ListForIndex(ctx, files.Ref("root"), storage.ListOptions{})
	var failure *pluginapi.StorageError
	if !errors.As(err, &failure) || failure.Code != "access_denied" || nonExpiryCalls != 1 {
		t.Fatalf("unexpected access-denied result %v after %d calls", err, nonExpiryCalls)
	}

	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		response, _ := result(pluginapi.StoragePage{})
		response.Data["storage_credentials"] = pluginapi.StorageCredentials{Credentials: json.RawMessage(`{"token":"unexpected"}`)}
		return response, nil
	}
	if _, err := files.ListForIndex(ctx, files.Ref("root"), storage.ListOptions{}); err == nil {
		t.Fatal("read-only list accepted an unexpected credential update")
	}
	current, err := d.load(ctx, account.ID)
	if err != nil || string(current.Credentials) != string(saved.Credentials) {
		t.Fatal("read-only list changed saved credentials", err)
	}
}
