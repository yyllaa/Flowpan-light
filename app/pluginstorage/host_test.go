package pluginstorage

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/accounts"
	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"flowpan/app/storage"
)

// Metadata execution is controllable here to exercise late replies and broken
// provider plans. The server integration test executes a real WASM package.
func testDriver(t *testing.T, hosts ...string) (*driver, account) {
	t.Helper()
	ctx := context.Background()
	s, err := plugins.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.InitExtensions(ctx); err != nil {
		t.Fatal(err)
	}
	def := pluginapi.Definition{SchemaVersion: 2, APIVersion: "1", ID: "test-storage", Name: "测试网盘", Version: "1.0.0", Runtime: "wasm", ConfigVersion: 1, HTTPHosts: hosts, Permissions: []string{"storage.provider"}, Storage: &pluginapi.StorageDefinition{ID: "testdrive", Name: "测试网盘", LoginMethods: []string{"token"}, Capabilities: []string{"list", "stat", "read", "upload", "refresh"}, Fields: []pluginapi.Field{{Key: "token", Label: "Token", Type: "secret", Required: true}}}}
	m := plugins.PluginManifest{SchemaVersion: 1, ID: def.ID, Name: def.Name, Version: def.Version, ConfigSchemaVersion: 1, DataSchemaVersion: 1, Runtime: plugins.PluginRuntime{Kind: "wasm", Module: "provider.wasm"}, Package: plugins.PluginPackage{Local: true}, Permissions: def.Permissions, Definition: &def}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("manifest.json")
	_ = json.NewEncoder(w).Encode(m)
	w, _ = z.Create("provider.wasm")
	_, _ = w.Write([]byte{0, 97, 115, 109, 1, 0, 0, 0})
	_ = z.Close()
	if _, err = s.ImportPackage(ctx, b.Bytes(), func(plugins.Installation, string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err = s.SetInstallationEnabled(ctx, def.ID, true); err != nil {
		t.Fatal(err)
	}
	i, err := s.GetInstallation(ctx, def.ID)
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{Store: s, bound: map[string]*driver{}}
	d := &driver{host: h, installation: i, definition: *i.Manifest.Definition.Storage, revision: fingerprint(i)}
	h.bound[i.PluginID] = d
	created, err := d.Create(ctx, accounts.CreateOptions{Name: "A"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := d.load(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.Identity = "uid-A"
	a.RootID = "opaque:root"
	a.Settings = map[string]any{"token": "fixture-secret"}
	a.Credentials = json.RawMessage(`{"token":"fixture-secret"}`)
	a.ExpiresAt = time.Now().Add(time.Minute)
	if err = s.SaveStorageAccounts(ctx, i.PluginID, map[string]account{a.ID: a}, i); err != nil {
		t.Fatal(err)
	}
	return d, a
}
func result(v any) (pluginapi.Result, error) {
	return pluginapi.Result{Data: map[string]any{"storage": v}}, nil
}

func TestStorageProviderCapabilitiesAndSecretIsolation(t *testing.T) {
	d, a := testDriver(t)
	ctx := context.Background()
	var calls atomic.Int32
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		calls.Add(1)
		return result(nil)
	}
	f, err := d.open(ctx, d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	if f.Capabilities().Delete || f.Capabilities().Mkdir || !f.Capabilities().Upload {
		t.Fatal(f.Capabilities())
	}
	if err = f.Delete(ctx, []storage.Ref{f.Ref("opaque:file")}); !errors.Is(err, storage.ErrUnsupported) {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("undeclared capability contacted provider")
	}
	redacted, err := d.Settings(ctx, d.view(a).Ref)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(redacted)
	if bytes.Contains(raw, []byte("fixture-secret")) || !redacted.Secrets["token"] {
		t.Fatalf("redaction %s", raw)
	}
	next, err := d.mergeSettings(a, json.RawMessage(`{"token":""}`))
	if err != nil || next.Settings["token"] != "fixture-secret" {
		t.Fatal("blank secret not retained", err)
	}
	if _, err = d.mergeSettings(a, json.RawMessage(`{"token":null}`)); err == nil {
		t.Fatal("required secret was cleared")
	}
	if _, err = d.mergeSettings(a, json.RawMessage(`{"unknown":"x"}`)); err == nil {
		t.Fatal("unknown setting accepted")
	}
	if _, err = d.mergeSettings(a, json.RawMessage(`{"token":true}`)); err == nil {
		t.Fatal("typed secret accepted boolean")
	}
}

func TestStorageLateAuthCannotReviveAccountOrDisabledPlugin(t *testing.T) {
	for _, change := range []string{"delete", "disable"} {
		t.Run(change, func(t *testing.T) {
			d, a := testDriver(t)
			ctx := context.Background()
			entered, release := make(chan struct{}), make(chan struct{})
			d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
				close(entered)
				<-release
				return result(pluginapi.StorageAuth{State: accounts.Confirmed, Identity: a.Identity, RootID: a.RootID, Credentials: json.RawMessage(`{"token":"late"}`)})
			}
			done := make(chan error, 1)
			go func() { done <- d.Configure(ctx, d.view(a).Ref, json.RawMessage(`{"token":"new"}`)) }()
			<-entered
			if change == "delete" {
				if err := d.Delete(ctx, d.view(a).Ref); err != nil {
					t.Fatal(err)
				}
			} else if err := d.host.Store.SetInstallationEnabled(ctx, d.installation.PluginID, false); err != nil {
				t.Fatal(err)
			}
			close(release)
			if err := <-done; err == nil {
				t.Fatal("late authentication committed")
			}
			records, err := d.records(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if change == "delete" && len(records) != 0 {
				t.Fatal("deleted account revived")
			}
			if change == "disable" && string(records[a.ID].Credentials) != string(a.Credentials) {
				t.Fatal("disabled account credentials overwritten")
			}
		})
	}
}

func TestStorageRefreshBackoffAndIdentity(t *testing.T) {
	d, a := testDriver(t)
	ctx := context.Background()
	now := time.Now()
	var calls atomic.Int32
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		calls.Add(1)
		return pluginapi.Result{}, errors.New("offline")
	}
	var wg sync.WaitGroup
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() { defer wg.Done(); d.host.RefreshDue(ctx, now) }()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("concurrent renewal calls=%d", calls.Load())
	}
	d.host.RefreshDue(ctx, now.Add(4*time.Minute))
	if calls.Load() != 1 {
		t.Fatal("failure backoff lost")
	}
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		calls.Add(1)
		return result(pluginapi.StorageAuth{State: accounts.Confirmed, Identity: "different-user", RootID: a.RootID})
	}
	if issues := d.host.RefreshDue(ctx, now.Add(6*time.Minute)); len(issues) != 1 {
		t.Fatal("cross-identity refresh accepted", issues)
	}
	unchanged, _ := d.load(ctx, a.ID)
	if unchanged.Revision != a.Revision {
		t.Fatal("failed renewal changed account")
	}
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		calls.Add(1)
		return result(pluginapi.StorageAuth{State: accounts.Confirmed, Identity: a.Identity, RootID: a.RootID, ExpiresAt: now.Add(24 * time.Hour), Credentials: json.RawMessage(`{"token":"renewed"}`)})
	}
	if issues := d.host.RefreshDue(ctx, now.Add(12*time.Minute)); len(issues) != 0 {
		t.Fatal(issues)
	}
	next, _ := d.load(ctx, a.ID)
	if next.Revision == a.Revision || string(next.Credentials) != `{"token":"renewed"}` {
		t.Fatal("renewal not persisted")
	}
	before := calls.Load()
	d.host.RefreshDue(ctx, now.Add(13*time.Minute))
	if calls.Load() != before {
		t.Fatal("healthy account contacted cloud")
	}
}

func TestStorageRefreshReportsExpiredLoginOncePerAccountRevision(t *testing.T) {
	d, a := testDriver(t)
	ctx := context.Background()
	now := time.Now()
	var calls int
	expired := &pluginapi.StorageError{Code: "invalid_grant", Status: http.StatusUnauthorized, Message: "login expired"}
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		calls++
		return pluginapi.Result{Failed: true, Data: map[string]any{"storage_error": expired}}, nil
	}
	assertIssues := func(offset time.Duration, count int) {
		t.Helper()
		issues := d.host.RefreshDue(ctx, now.Add(offset))
		if len(issues) != count || len(issues) == 1 && issues[0].Error != expired.Message {
			t.Fatalf("offset %v: issues = %+v, want %d", offset, issues, count)
		}
	}
	assertIssues(0, 1)
	assertIssues(5*time.Minute, 0)
	assertIssues(10*time.Minute, 0)
	if calls != 3 {
		t.Fatalf("refresh retry calls = %d, want 3", calls)
	}

	if err := d.commit(ctx, a, a, pluginapi.StorageAuth{
		State: accounts.Confirmed, Identity: a.Identity, RootID: a.RootID,
		ExpiresAt: now.Add(20 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	assertIssues(20*time.Minute, 1)
	assertIssues(25*time.Minute, 0)
}

func TestStorageUploadRejectsBadPlanAndUnpersistedWrite(t *testing.T) {
	for _, kind := range []string{"bounds", "host", "checkpoint", "null_checkpoint", "persist", "http_error", "large_http_error", "success"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			var writes atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writes.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				if kind == "large_http_error" {
					w.WriteHeader(http.StatusBadGateway)
					_, _ = w.Write(bytes.Repeat([]byte("x"), 65537))
				}
				if kind == "http_error" {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = io.WriteString(w, `{"message":"temporary upstream failure","token":"upload-token-secret"}`)
				}
			}))
			defer srv.Close()
			u, _ := url.Parse(srv.URL)
			d, a := testDriver(t, u.Host)
			d.host.Client = srv.Client()
			path := filepath.Join(t.TempDir(), "data.bin")
			_ = os.WriteFile(path, []byte("data"), 0600)
			n := 0
			d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
				n++
				if n == 2 {
					return result(pluginapi.StorageUploadStep{Entry: &pluginapi.StorageEntry{ID: "done", Name: "data.bin", Size: 4}})
				}
				p := &pluginapi.StorageHTTPRequest{URL: srv.URL, Method: "PUT", Length: 4}
				if kind == "http_error" {
					p.Headers = map[string]string{"Access-Token": "upload-token-secret"}
				}
				cp := json.RawMessage(`{"upload_id":"one"}`)
				if kind == "bounds" {
					p.Length = 5
				}
				if kind == "host" {
					p.URL = "https://undeclared.invalid/data"
				}
				if kind == "checkpoint" {
					cp = nil
				}
				if kind == "null_checkpoint" {
					cp = json.RawMessage(`null`)
				}
				return result(pluginapi.StorageUploadStep{Request: p, Checkpoint: cp})
			}
			f, err := d.open(ctx, d.source(a))
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.Upload(ctx, f.Ref(a.RootID), storage.UploadOptions{LocalPath: path, Name: "data.bin", Size: 4, Persist: func(storage.Checkpoint) error {
				if kind == "persist" {
					return errors.New("disk full")
				}
				return nil
			}})
			if kind == "success" {
				if err != nil || writes.Load() != 1 {
					t.Fatal(err, writes.Load())
				}
			} else if kind == "http_error" || kind == "large_http_error" {
				if err == nil || writes.Load() != 1 {
					t.Fatalf("HTTP error was not returned: err=%v writes=%d", err, writes.Load())
				}
				var part *UploadPartError
				var provider *pluginapi.StorageError
				if !errors.As(err, &part) || !errors.As(err, &provider) || part.Offset != 0 || part.Length != 4 || part.Total != 4 || provider.Validate() != nil {
					t.Fatalf("missing upload diagnostics: %v", err)
				}
				if kind == "large_http_error" {
					if provider.HTTPStatus() != 502 || err.Error() != "网盘上传分片返回 HTTP 502" {
						t.Fatalf("invalid response was displayed or lost its status: %v", err)
					}
					return
				}
				message := []byte(err.Error())
				if provider.HTTPStatus() != 500 || !bytes.Contains(message, []byte("HTTP 500")) || !bytes.Contains(message, []byte("temporary upstream failure")) || bytes.Contains(message, []byte("upload-token-secret")) {
					t.Fatalf("HTTP error details were lost or leaked: %s", message)
				}
			} else if err == nil || writes.Load() != 0 {
				t.Fatalf("invalid plan wrote bytes kind=%s calls=%d err=%v", kind, writes.Load(), err)
			}
		})
	}
}

func TestStorageUploadHTTPErrorIncludesRedactedResponse(t *testing.T) {
	request := &pluginapi.StorageHTTPRequest{
		Headers: map[string]string{
			"Access-Token": "header-token-secret",
			"Cookie":       "cookie-secret",
		},
		Multipart: &pluginapi.StorageMultipart{Fields: []pluginapi.StorageFormField{
			{Name: "accessToken", Value: "form-token-secret"},
			{Name: "fileInfo", Value: "encrypted-file-info-secret"},
		}},
	}
	err := uploadHTTPError(500, []byte("service unavailable; echoed credentials: header-token-secret cookie-secret form-token-secret encrypted-file-info-secret"), request)
	if err == nil {
		t.Fatal("expected HTTP error")
	}
	message := []byte(err.Error())
	if !bytes.Contains(message, []byte("HTTP 500")) || !bytes.Contains(message, []byte("service unavailable")) {
		t.Fatalf("response details missing: %s", message)
	}
	for _, secret := range []string{"header-token-secret", "cookie-secret", "form-token-secret", "encrypted-file-info-secret"} {
		if bytes.Contains(message, []byte(secret)) {
			t.Fatalf("response leaked %q: %s", secret, message)
		}
	}
	if bytes.Count(message, []byte("[已隐藏]")) != 4 {
		t.Fatalf("expected all echoed credentials to be redacted: %s", message)
	}
}
