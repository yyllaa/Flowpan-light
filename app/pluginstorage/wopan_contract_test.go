package pluginstorage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"flowpan/app/storage"
)

func TestWopanHostCredentialRotation(t *testing.T) {
	d, a := testDriver(t)
	ctx := context.Background()
	calls := 0
	d.host.Execute = func(_ context.Context, _ plugins.Installation, r pluginapi.Request) (pluginapi.Result, error) {
		calls++
		if calls == 2 && string(r.Storage.Credentials) != `{"token":"rotated"}` {
			t.Errorf("rotated credentials not reused: %s", r.Storage.Credentials)
		}
		v, _ := result(pluginapi.StoragePage{Items: []pluginapi.StorageEntry{}})
		v.Data["storage_credentials"] = map[string]any{"credentials": json.RawMessage(`{"token":"rotated"}`)}
		return v, nil
	}
	f, err := d.open(ctx, d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err = f.List(ctx, f.Ref(a.RootID), storage.ListOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	saved, _ := d.load(ctx, a.ID)
	if string(saved.Credentials) != `{"token":"rotated"}` || saved.Revision != a.Revision {
		t.Fatalf("credential rotation not persisted without invalidating source: %s %s", saved.Credentials, saved.Revision)
	}
}

func TestWopanHostMultipartSlice(t *testing.T) {
	ctx := context.Background()
	received := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mr, err := r.MultipartReader()
		if err != nil {
			t.Errorf("multipart missing: %v", err)
			w.WriteHeader(400)
			return
		}
		fields := map[string]string{}
		var data string
		for {
			p, e := mr.NextPart()
			if e == io.EOF {
				break
			}
			if e != nil {
				t.Error(e)
				return
			}
			b, _ := io.ReadAll(p)
			if p.FormName() == "file" {
				data = string(b)
				if p.FileName() != "测试.m4a" {
					t.Errorf("wrong filename: %s", p.FileName())
				}
			} else {
				fields[p.FormName()] = string(b)
			}
		}
		if fields["partIndex"] != "1" || data != "data" {
			t.Errorf("wrong multipart payload: %v %q", fields, data)
		}
		received = true
		_, _ = w.Write([]byte(`{"code":"0000"}`))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	d, a := testDriver(t, u.Host)
	d.host.Client = srv.Client()
	path := filepath.Join(t.TempDir(), "local.bin")
	_ = os.WriteFile(path, []byte("data"), 0600)
	calls := 0
	d.host.Execute = func(context.Context, plugins.Installation, pluginapi.Request) (pluginapi.Result, error) {
		calls++
		if calls == 2 {
			return result(pluginapi.StorageUploadStep{Entry: &pluginapi.StorageEntry{ID: "uploaded", Name: "测试.m4a", Size: 4}})
		}
		var request pluginapi.StorageHTTPRequest
		raw, _ := json.Marshal(map[string]any{"url": srv.URL, "method": "POST", "length": 4, "multipart": map[string]any{"file_field": "file", "file_name": "测试.m4a", "fields": []map[string]string{{"name": "partIndex", "value": "1"}}}})
		_ = json.Unmarshal(raw, &request)
		return result(pluginapi.StorageUploadStep{Request: &request, Checkpoint: json.RawMessage(`{"part":1}`)})
	}
	f, err := d.open(ctx, d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Upload(ctx, f.Ref(a.RootID), storage.UploadOptions{LocalPath: path, Name: "测试.m4a", Size: 4, Persist: func(storage.Checkpoint) error { return nil }})
	if err != nil || !received {
		t.Fatalf("multipart slice failed: received=%v err=%v", received, err)
	}
}

func TestWopanHostDeclaredCDN(t *testing.T) {
	d, a := testDriver(t, "*.pan.wo.cn")
	f := &files{driver: d, account: a}
	if err := f.allowedURL("https://tjdownload.pan.wo.cn/video?sign=test"); err != nil {
		t.Fatalf("declared CDN rejected: %v", err)
	}
	for _, s := range []string{"https://pan.wo.cn.evil.invalid/video", "https://pan.wo.cn/video", "https://evilpan.wo.cn/video", "https://tjdownload.pan.wo.cn:9443/video", "http://tjdownload.pan.wo.cn/video"} {
		if f.allowedURL(s) == nil {
			t.Errorf("undeclared CDN accepted: %s", s)
		}
	}
}

func TestWopanHostDeclaredBeijingTransferNodes(t *testing.T) {
	d, a := testDriver(t, "bjdownload.pan.wo.cn:32443", "bjupload.pan.wo.cn:32443", "*.pan.wo.cn")
	f := &files{driver: d, account: a}

	for _, raw := range []string{
		"https://bjdownload.pan.wo.cn:32443/file?sign=fixture",
		"https://bjupload.pan.wo.cn:32443/part?sign=fixture",
	} {
		if err := f.allowedURL(raw); err != nil {
			t.Errorf("captured transfer endpoint rejected: %v", err)
		}
	}

	for _, raw := range []string{
		"https://bjdownload.pan.wo.cn:443/file?sign=fixture",
		"https://bjdownload.pan.wo.cn:9443/file?sign=fixture",
		"https://bjdownload.pan.wo.cn.evil.invalid:32443/file?sign=fixture",
		"http://bjdownload.pan.wo.cn:32443/file?sign=fixture",
	} {
		if f.allowedURL(raw) == nil {
			t.Errorf("undeclared transfer endpoint accepted: %s", raw)
		}
	}
}

func TestUndeclaredTransferAddressDiagnosticOmitsURLSecrets(t *testing.T) {
	d, a := testDriver(t, "*.pan.wo.cn")
	f := &files{driver: d, account: a}
	err := f.allowedURLAt("https://unknown.pan.wo.cn:32443/private/file?sign=secret", "取链")
	if err == nil || err.Error() != "网盘传输地址未声明" {
		t.Fatalf("unexpected public error: %v", err)
	}
	var diagnostic interface{ TransferAddressDiagnostic() string }
	if !errors.As(err, &diagnostic) {
		t.Fatal("undeclared address has no diagnostic")
	}
	got := diagnostic.TransferAddressDiagnostic()
	if got != "取链 unknown.pan.wo.cn:32443" || strings.Contains(got, "private") || strings.Contains(got, "secret") {
		t.Fatalf("unsafe diagnostic: %q", got)
	}
}
