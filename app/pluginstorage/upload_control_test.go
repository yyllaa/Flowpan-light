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
	"sync/atomic"
	"testing"

	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"flowpan/app/storage"
)

func TestStorageUploadControlRequests(t *testing.T) {
	const finalBody = "<CompleteMultipartUpload/>"
	for _, name := range []string{"empty", "xml", "empty_file", "wrong_method", "file_slice", "multipart", "oversized", "disallowed_host", "persist_failed"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			var received atomic.Int32
			var persisted atomic.Bool
			expected := finalBody
			method := http.MethodPost
			file := "data"
			if name == "empty" || name == "empty_file" {
				expected = ""
			}
			if name == "empty_file" {
				method, file = http.MethodPut, ""
			}
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received.Add(1)
				data, err := io.ReadAll(r.Body)
				if err != nil || string(data) != expected || r.ContentLength != int64(len(expected)) ||
					r.Method != method || r.Header.Get("Content-Type") != "application/xml" || !persisted.Load() {
					t.Errorf("control request: method=%s type=%s bytes=%q length=%d persisted=%v err=%v",
						r.Method, r.Header.Get("Content-Type"), data, r.ContentLength, persisted.Load(), err)
				}
				w.Header().Set("X-Upload-Receipt", "fixture")
			}))
			defer srv.Close()
			u, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			d, a := testDriver(t, u.Host)
			d.host.Client = srv.Client()
			path := filepath.Join(t.TempDir(), "data.bin")
			if err := os.WriteFile(path, []byte(file), 0600); err != nil {
				t.Fatal(err)
			}
			body := expected
			plan := &pluginapi.StorageHTTPRequest{
				URL: srv.URL, Method: method, ControlBody: &body,
				Headers: map[string]string{"Content-Type": "application/xml"},
			}
			switch name {
			case "empty_file":
				plan.ControlBody = nil
			case "wrong_method":
				plan.Method = http.MethodPut
			case "file_slice":
				plan.Offset, plan.Length = 1, 1
			case "multipart":
				plan.Multipart = &pluginapi.StorageMultipart{FileField: "file", FileName: "data.bin"}
			case "oversized":
				body = strings.Repeat("a", 512<<10+1)
			case "disallowed_host":
				plan.URL = "https://undeclared.invalid/upload"
			}
			d.host.Execute = func(_ context.Context, _ plugins.Installation, req pluginapi.Request) (pluginapi.Result, error) {
				if receipt := req.Storage.Params.Upload.Response; receipt != nil {
					if receipt.Status != http.StatusOK || receipt.Headers["X-Upload-Receipt"] != "fixture" {
						t.Errorf("unexpected response: %#v", receipt)
					}
					return result(pluginapi.StorageUploadStep{Entry: &pluginapi.StorageEntry{ID: "done", Name: "data.bin", Size: int64(len(file))}})
				}
				return result(pluginapi.StorageUploadStep{Request: plan, Checkpoint: json.RawMessage(`{"upload":"fixture"}`)})
			}
			f, err := d.open(ctx, d.source(a))
			if err != nil {
				t.Fatal(err)
			}
			progress := 0
			_, err = f.Upload(ctx, f.Ref(a.RootID), storage.UploadOptions{
				LocalPath: path, Name: "data.bin", Size: int64(len(file)),
				Persist: func(storage.Checkpoint) error {
					if name == "persist_failed" {
						return errors.New("disk full")
					}
					persisted.Store(true)
					return nil
				},
				Progress: func(int64, int64) { progress++ },
			})
			if name == "empty" || name == "xml" || name == "empty_file" {
				if err != nil || received.Load() != 1 || progress != 1 {
					t.Fatalf("control request count=%d progress=%d err=%v", received.Load(), progress, err)
				}
			} else if err == nil || received.Load() != 0 {
				t.Fatalf("invalid control request count=%d err=%v", received.Load(), err)
			}
		})
	}
}
