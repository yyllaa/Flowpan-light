package pluginstorage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"flowpan/app/accounts"
	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"flowpan/app/storage"
)

const externalTestToken = "fixture-external-token-account-A-20261111"

func TestExternalAccountsIndependentAndHostOnly(t *testing.T) {
	d, a := testDriver(t)
	ctx := context.Background()
	settings, err := d.host.ExternalSettings(ctx, d.definition.ID, a.ID)
	if err != nil || settings.Enabled || settings.Token != "" || settings.Scopes == "" {
		t.Fatal("external API must default off", settings, err)
	}
	auth := ExternalSettings{Enabled: true, Token: externalTestToken, Scopes: "read,upload"}
	if _, err = d.host.SaveExternalSettings(ctx, d.definition.ID, a.ID, auth); err != nil {
		t.Fatal(err)
	}
	now, _ := d.load(ctx, a.ID)
	if now.Revision != a.Revision || d.source(now) != d.source(a) {
		t.Fatal("external settings invalidated native source")
	}
	b, err := d.Create(ctx, accounts.CreateOptions{Name: "B"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.host.SaveExternalSettings(ctx, d.definition.ID, b.ID, auth); err == nil {
		t.Fatal("two accounts accepted the same external token")
	}
	if _, err = d.host.SaveExternalSettings(ctx, d.definition.ID, b.ID, ExternalSettings{Token: "native-reserved-token-20261111"}, "native-reserved-token-20261111"); err == nil {
		t.Fatal("native account token was reused")
	}
	var calls atomic.Int32
	d.host.Execute = func(_ context.Context, _ plugins.Installation, req pluginapi.Request) (pluginapi.Result, error) {
		calls.Add(1)
		raw, _ := json.Marshal(req)
		if strings.Contains(string(raw), externalTestToken) || req.Storage.Account != a.ID {
			t.Fatal("external authorization leaked into plugin request", req.Storage.Account)
		}
		return result(pluginapi.StoragePage{Items: []pluginapi.StorageEntry{}})
	}
	for _, input := range []struct{ account, token, scope string }{
		{a.ID, "", "read"}, {a.ID, "wrong", "read"}, {b.ID, externalTestToken, "read"}, {a.ID, externalTestToken, "delete"},
	} {
		if _, err = d.host.AuthorizeExternal(ctx, d.definition.ID, input.account, input.token, input.scope); err == nil {
			t.Fatal("unauthorized caller accepted", input.account, input.scope)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("unauthorized request contacted provider")
	}
	f, err := d.host.AuthorizeExternal(ctx, d.definition.ID, a.ID, externalTestToken, "read")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.List(ctx, f.Ref(a.RootID), storage.ListOptions{}); err != nil || calls.Load() != 1 {
		t.Fatal("authorized list failed", err, calls.Load())
	}
	// A QR/verification request may overlap a host settings save. Its account
	// commit retains the current external key instead of its captured old value.
	if err = d.commit(ctx, a, a, pluginapi.StorageAuth{State: accounts.Confirmed, Identity: a.Identity, RootID: a.RootID}); err != nil {
		t.Fatal(err)
	}
	saved, _ := d.host.ExternalSettings(ctx, d.definition.ID, a.ID)
	if saved != auth {
		t.Fatal("authorization commit overwrote external settings")
	}
}

func TestExternalRevocationStopsPendingAndFutureOperations(t *testing.T) {
	for _, mode := range []string{"token", "scope", "external-disable", "account-disable", "delete", "plugin-disable"} {
		t.Run(mode, func(t *testing.T) {
			d, a := testDriver(t)
			ctx := context.Background()
			cfg := ExternalSettings{Enabled: true, Token: externalTestToken, Scopes: "read,upload"}
			if _, err := d.host.SaveExternalSettings(ctx, d.definition.ID, a.ID, cfg); err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
				calls.Add(1)
				close(entered)
				<-release
				return result(pluginapi.StoragePage{Items: []pluginapi.StorageEntry{}})
			}
			files, err := d.host.AuthorizeExternal(ctx, d.definition.ID, a.ID, externalTestToken, "read")
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { _, err := files.List(ctx, files.Ref(a.RootID), storage.ListOptions{}); done <- err }()
			<-entered
			switch mode {
			case "token", "scope", "external-disable":
				if mode == "token" {
					cfg.Token += "-rotated"
				}
				if mode == "scope" {
					cfg.Scopes = "upload"
				}
				if mode == "external-disable" {
					cfg.Enabled = false
				}
				_, err = d.host.SaveExternalSettings(ctx, d.definition.ID, a.ID, cfg)
			case "account-disable":
				off := false
				_, err = d.Update(ctx, d.view(a).Ref, accounts.Patch{Enabled: &off})
			case "delete":
				err = d.Delete(ctx, d.view(a).Ref)
			case "plugin-disable":
				err = d.host.Store.SetInstallationEnabled(ctx, d.installation.PluginID, false)
			}
			close(release)
			if err != nil {
				t.Fatal(err)
			}
			if err = <-done; err == nil {
				t.Fatal("late reply survived revocation")
			}
			if _, err = files.List(ctx, files.Ref(a.RootID), storage.ListOptions{}); err == nil || calls.Load() != 1 {
				t.Fatal("revoked handle contacted provider", err, calls.Load())
			}
		})
	}
}

func TestExternalSettingsValidation(t *testing.T) {
	d, a := testDriver(t)
	for _, cfg := range []ExternalSettings{
		{Enabled: true}, {Enabled: true, Token: "short", Scopes: "read"},
		{Enabled: true, Token: externalTestToken, Scopes: "invalid"},
		{Token: externalTestToken + "\u2003space"}, {Token: strings.Repeat("x", 513)},
	} {
		if _, err := d.host.SaveExternalSettings(context.Background(), d.definition.ID, a.ID, cfg); err == nil {
			t.Fatal("invalid settings accepted")
		}
	}
	if _, err := d.host.AuthorizeExternal(context.Background(), "absent", a.ID, externalTestToken, "read"); !errors.Is(err, ErrExternalToken) {
		t.Fatal(err)
	}
}
