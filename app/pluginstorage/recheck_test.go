package pluginstorage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"flowpan/app/accounts"
	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"flowpan/app/storage"
)

func TestStorageRecheckVerifyPersistsExpiryWithoutCredentialChange(t *testing.T) {
	d, a := testDriver(t)
	expiry := time.Now().Add(48 * time.Hour).UTC()
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		return result(pluginapi.StorageAuth{State: accounts.Confirmed, Identity: a.Identity, RootID: a.RootID, ExpiresAt: expiry})
	}
	if _, err := d.Verify(context.Background(), d.view(a).Ref, true); err != nil {
		t.Fatal(err)
	}
	next, err := d.load(context.Background(), a.ID)
	if err != nil || !next.ExpiresAt.Equal(expiry) || string(next.Credentials) != string(a.Credentials) {
		t.Fatalf("expiry-only renewal lost: expiry_saved=%t credentials_retained=%t err=%v", next.ExpiresAt.Equal(expiry), string(next.Credentials) == string(a.Credentials), err)
	}
}

func TestStorageRecheckCredentialRotationRetainsOmittedExpiry(t *testing.T) {
	d, a := testDriver(t)
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		return result(pluginapi.StorageAuth{State: accounts.Confirmed, Identity: a.Identity, RootID: a.RootID, Credentials: json.RawMessage(`{"token":"rotated"}`)})
	}
	if _, err := d.Verify(context.Background(), d.view(a).Ref, true); err != nil {
		t.Fatal(err)
	}
	next, err := d.load(context.Background(), a.ID)
	if err != nil || !next.ExpiresAt.Equal(a.ExpiresAt) || string(next.Credentials) != `{"token":"rotated"}` {
		t.Fatalf("renewal reset an omitted expiry: expiry_retained=%t err=%v", next.ExpiresAt.Equal(a.ExpiresAt), err)
	}
}

func TestStorageRecheckVerifyRejectsLateDeletedAccount(t *testing.T) {
	d, a := testDriver(t)
	entered, release := make(chan struct{}), make(chan struct{})
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		close(entered)
		<-release
		return result(pluginapi.StorageAuth{State: accounts.Confirmed, Identity: a.Identity, RootID: a.RootID})
	}
	done := make(chan error, 1)
	go func() { _, err := d.Verify(context.Background(), d.view(a).Ref, false); done <- err }()
	<-entered
	err := d.Delete(context.Background(), d.view(a).Ref)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Fatal("deleted account reported verified from a late response")
	}
}

func TestStorageRecheckQRCodeDoesNotRequireFutureToken(t *testing.T) {
	d, _ := testDriver(t)
	d.definition.LoginMethods = append(d.definition.LoginMethods, "qrcode")
	a, err := d.Create(context.Background(), accounts.CreateOptions{Name: "new QR account"})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	d.host.Execute = func(_ context.Context, _ plugins.Installation, req pluginapi.Request) (pluginapi.Result, error) {
		calls++
		if req.Storage.Operation != "login.begin" || req.Storage.Params.Method != "qrcode" {
			t.Fatal("wrong login operation")
		}
		return result(pluginapi.StorageAuth{State: accounts.Waiting, QRCode: "fixture-qr"})
	}
	_, qr, err := d.Begin(context.Background(), a.Ref, accounts.LoginOptions{Method: "qrcode", Settings: json.RawMessage(`{"token":""}`)})
	if err != nil || qr != "fixture-qr" || calls != 1 {
		t.Fatalf("QR login blocked before provider authentication: calls=%d err=%v", calls, err)
	}
}

func TestStorageRecheckDeletedAccountStopsLoginPolling(t *testing.T) {
	d, a := testDriver(t)
	calls := 0
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		calls++
		return result(pluginapi.StorageAuth{State: accounts.Waiting, Session: json.RawMessage(`{"id":"pending"}`)})
	}
	attempt, _, err := d.Begin(context.Background(), d.view(a).Ref, accounts.LoginOptions{Method: "token"})
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Delete(context.Background(), d.view(a).Ref); err != nil {
		t.Fatal(err)
	}
	if _, err = attempt.Poll(context.Background()); err == nil || calls != 1 {
		t.Fatalf("stale login still contacted provider: calls=%d err=%v", calls, err)
	}
}

func TestStorageRecheckUploadResumeBoundToLocalFile(t *testing.T) {
	for _, change := range []string{"name", "size", "modified", "unchanged"} {
		t.Run(change, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
			defer srv.Close()
			u, _ := url.Parse(srv.URL)
			d, a := testDriver(t, u.Host)
			d.host.Client = srv.Client()
			local := filepath.Join(t.TempDir(), "upload.bin")
			if err := os.WriteFile(local, []byte("data"), 0600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			d.host.Execute = func(_ context.Context, _ plugins.Installation, req pluginapi.Request) (pluginapi.Result, error) {
				calls++
				if calls == 1 {
					return result(pluginapi.StorageUploadStep{Request: &pluginapi.StorageHTTPRequest{URL: srv.URL, Method: "PUT", Length: 4}, Checkpoint: json.RawMessage(`{"session":"remote-session"}`)})
				}
				return result(pluginapi.StorageUploadStep{Entry: &pluginapi.StorageEntry{ID: "done", Name: req.Storage.Params.Name, Size: req.Storage.Params.Upload.Size}})
			}
			f, err := d.open(context.Background(), d.source(a))
			if err != nil {
				t.Fatal(err)
			}
			var checkpoint storage.Checkpoint
			opts := storage.UploadOptions{LocalPath: local, Name: "upload.bin", Size: 4, Persist: func(cp storage.Checkpoint) error { checkpoint = cp; return nil }}
			if _, err = f.Upload(context.Background(), f.Ref(a.RootID), opts); err == nil || len(checkpoint.Data) == 0 {
				t.Fatal("fixture did not persist interrupted upload", err)
			}
			opts.Resume = &checkpoint
			switch change {
			case "name":
				opts.Name = "different.bin"
			case "size":
				if err = os.WriteFile(local, []byte("new data"), 0600); err != nil {
					t.Fatal(err)
				}
				opts.Size = 8
			case "modified":
				later := time.Now().Add(time.Hour)
				if err = os.Chtimes(local, later, later); err != nil {
					t.Fatal(err)
				}
			}
			_, err = f.Upload(context.Background(), f.Ref(a.RootID), opts)
			if change == "unchanged" {
				if err != nil || calls != 2 {
					t.Fatalf("valid resume rejected: calls=%d err=%v", calls, err)
				}
			} else if err == nil || calls != 1 {
				t.Fatalf("checkpoint reused for changed local file: calls=%d err=%v", calls, err)
			}
		})
	}
}
