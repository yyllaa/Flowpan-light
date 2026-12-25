package pluginstorage

import (
	"context"
	"errors"
	"testing"

	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
)

func TestPluginAdaptiveStorageErrorSurvivesHost(t *testing.T) {
	d, account := testDriver(t)
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		return pluginapi.Result{Failed: true, Message: "Provider failed", Data: map[string]any{"storage_error": map[string]any{"code": "ACCOUNT_EXPIRED", "status": 401, "message": "Login again"}}}, nil
	}
	err := d.invoke(context.Background(), account, "stat", pluginapi.StorageParams{}, nil, nil)
	var failure *pluginapi.StorageError
	if !errors.As(err, &failure) || failure.Code != "ACCOUNT_EXPIRED" || failure.Status != 401 {
		t.Fatal("provider diagnostics flattened", err)
	}
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		return pluginapi.Result{Failed: true, Message: "Legacy failure", Data: map[string]any{"storage_error": map[string]any{"code": "bad\nvalue", "status": 999, "message": "bad"}}}, nil
	}
	err = d.invoke(context.Background(), account, "stat", pluginapi.StorageParams{}, nil, nil)
	if err == nil || err.Error() != "Legacy failure" || errors.As(err, &failure) {
		t.Fatal("invalid structured response bypassed validation", err)
	}
}
