package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"flowpan/app/pluginapi"
	"flowpan/plugins/storage/wopan/internal/wopanfixture"
)

func TestWopanUploadReceiptConfirmation(t *testing.T) {
	const found = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[{"id":"new","fid":"fid","name":"test.mp4","type":1,"size":8}]}}}`
	const empty = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[]}}}`
	const other = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[
		{"id":"old","fid":"other","name":"test.mp4","type":1,"size":8},
		{"id":"new","fid":"fid","name":"test.mp4","type":1,"size":9},
		{"id":"new","fid":"fid","name":"wrong.mp4","type":1,"size":8},
		{"id":"new","fid":"fid","name":"test.mp4","type":0,"size":8},
		{"id":"","fid":"fid","name":"test.mp4","type":1,"size":8}
	]}}}`
	for _, tc := range []struct {
		name   string
		bodies []string
		code   string
		status int
		wait   time.Duration
	}{
		{name: "visible", bodies: []string{found}},
		{name: "delayed", bodies: []string{empty, other, found}, wait: 2 * time.Second},
		{name: "later page", bodies: []string{strings.Replace(empty, `"files":[]`, `"files":[],"hasNext":true`, 1), found}},
		{name: "mismatch", bodies: []string{other, other, other, other}, wait: 5 * time.Second, code: "upload_confirmation_pending"},
		{name: "business", bodies: []string{`{"RSP":{"RSP_CODE":"130027","RSP_DESC":"private"}}`}, code: "130027"},
		{name: "rate limit", bodies: []string{"private"}, status: 429},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				h := &http.Client{Transport: auditErrorTransport(func(r *http.Request) (*http.Response, error) {
					var req struct{ Header struct{ Key string } }
					if r.URL.Path != "/wohome/dispatcher" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Header.Key != "QueryAllFiles" || calls >= len(tc.bodies) {
						t.Fatalf("unexpected call %s #%d", r.URL.Path, calls+1)
					}
					body := tc.bodies[calls]
					calls++
					status := tc.status
					if status == 0 {
						status = 200
					}
					return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
				})}
				raw, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, UID: "uid-a"})
				receipt, err := saveUploadReceipt(uploadState{ID: "batch", Name: "test.mp4", Parent: "0", Size: 8, Total: 1, SHA256: strings.Repeat("a", 64)}, "fid")
				if err != nil || !receipt.SaveCheckpoint || receipt.Request != nil || receipt.Entry != nil {
					t.Fatal("receipt not persisted before verification", err)
				}
				in := &pluginapi.StorageUpload{Size: 8, Resuming: true, Checkpoint: receipt.Checkpoint}
				call := &pluginapi.StorageCall{Account: "fixture", Operation: "upload", Credentials: raw, Params: pluginapi.StorageParams{ParentID: rootID, Name: "test.mp4", Upload: in}}
				start := time.Now()
				res, err := execute(context.Background(), call, h)
				if err != nil || calls != len(tc.bodies) || time.Since(start) != tc.wait {
					t.Fatalf("queries=%d elapsed=%v err=%v", calls, time.Since(start), err)
				}
				step := res.Data["storage"].(pluginapi.StorageUploadStep)
				if step.Request != nil || step.SaveCheckpoint {
					t.Fatal("verification planned another write")
				}
				if tc.code != "" || tc.status != 0 {
					failure, ok := res.Data["storage_error"].(*pluginapi.StorageError)
					if !ok || !res.Failed || step.Entry != nil || failure.Code != tc.code || failure.Status != tc.status || res.Message != uploadPendingMessage {
						t.Fatalf("unverified receipt or incorrect diagnostics: %+v", res)
					}
				} else if res.Failed || step.Entry == nil || !step.Reused || step.Entry.ParentID != rootID || step.Entry.Size != 8 {
					t.Fatal("receipt did not confirm", res.Message)
				}
			})
		})
	}
}
