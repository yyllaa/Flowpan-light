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
		name              string
		bodies            []string
		code              string
		status            int
		wait              time.Duration
		deferConfirmation bool
		verifyOnly        bool
	}{
		{name: "visible", bodies: []string{found}},
		{name: "delayed", bodies: []string{empty, other, found}, wait: time.Second},
		{name: "later page", bodies: []string{strings.Replace(empty, `"files":[]`, `"files":[],"hasNext":true`, 1), found}},
		{name: "mismatch", bodies: []string{other, other, other, other}, wait: 2 * time.Second, code: "upload_confirmation_pending"},
		{name: "business", bodies: []string{`{"RSP":{"RSP_CODE":"130027","RSP_DESC":"private"}}`}, code: pluginapi.StorageErrorCodeUploadConfirmationPending},
		{name: "rate limit", bodies: []string{"private"}, status: 429, code: pluginapi.StorageErrorCodeUploadConfirmationPending},
		{name: "service unavailable", bodies: []string{"private"}, status: 503, code: pluginapi.StorageErrorCodeUploadConfirmationPending},
		{name: "deferred", code: pluginapi.StorageErrorCodeUploadConfirmationPending, deferConfirmation: true},
		{name: "verify later page", bodies: []string{strings.Replace(empty, `"files":[]`, `"files":[],"hasNext":true`, 1), found}, deferConfirmation: true, verifyOnly: true},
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
				if err != nil || !receipt.SaveCheckpoint || !receipt.VerifyOnly || receipt.Request != nil || receipt.Entry != nil {
					t.Fatal("receipt not persisted before verification", err)
				}
				in := &pluginapi.StorageUpload{Size: 8, Resuming: true, Checkpoint: receipt.Checkpoint, DeferConfirmation: tc.deferConfirmation, VerifyOnly: tc.verifyOnly}
				if tc.verifyOnly {
					in.Hashes = []pluginapi.StorageHash{{Algorithm: "SHA256", Value: strings.Repeat("A", 64)}}
				}
				call := &pluginapi.StorageCall{Account: "fixture", Operation: "upload", Credentials: raw, Params: pluginapi.StorageParams{ParentID: rootID, Name: "test.mp4", Upload: in, RelayReadOnly: tc.verifyOnly}}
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

func TestWopanUploadVerifiesIndependentListingDigest(t *testing.T) {
	const digest = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	for _, tc := range []struct {
		name, remote string
		conflict     bool
	}{
		{name: "provider hash", remote: strings.ToUpper(digest)},
		{name: "missing"},
		{name: "malformed", remote: strings.Repeat("z", 64)},
		{name: "mismatch", remote: strings.Repeat("b", 64), conflict: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &http.Client{Transport: auditErrorTransport(func(r *http.Request) (*http.Response, error) {
				var req struct{ Header struct{ Key string } }
				if json.NewDecoder(r.Body).Decode(&req) != nil || req.Header.Key != "QueryAllFiles" {
					t.Fatalf("unexpected query %s", req.Header.Key)
				}
				body := `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[{"id":"new","fid":"fid","name":"test.mp4","type":1,"size":8,"sha256":"` + tc.remote + `"}]}}}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			raw, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, UID: "uid-a"})
			for _, part := range []int64{0, 1} {
				state := uploadState{ID: "batch", Name: "test.mp4", Parent: "0", Size: 8, Part: part, Total: 1, SHA256: digest}
				receipt, err := saveUploadReceipt(state, "fid")
				if err != nil {
					t.Fatal(err)
				}
				input := &pluginapi.StorageUpload{Size: 8, Checkpoint: receipt.Checkpoint, VerifyOnly: true}
				call := &pluginapi.StorageCall{Account: "fixture", Operation: "upload", Credentials: raw,
					Params: pluginapi.StorageParams{ParentID: rootID, Name: state.Name, Upload: input, RelayReadOnly: true}}
				res, err := execute(t.Context(), call, h)
				if err != nil || res.Failed != tc.conflict {
					t.Fatalf("part=%d response=%+v err=%v", part, res, err)
				}
				step := res.Data["storage"].(pluginapi.StorageUploadStep)
				if tc.conflict {
					if step.Entry != nil || !strings.Contains(res.Message, "SHA256") {
						t.Fatalf("accepted conflict: %+v", res)
					}
					continue
				}
				if step.Entry == nil || step.Reused != (part == 0) {
					t.Fatalf("missing receipt: %+v", step)
				}
				hashes := step.Entry.Hashes
				if tc.remote == strings.ToUpper(digest) {
					if len(hashes) != 1 || hashes[0].Algorithm != "sha256" || hashes[0].Value != digest {
						t.Fatalf("missing verified digest: %+v", hashes)
					}
				} else if len(hashes) != 0 {
					t.Fatalf("reported a digest without remote evidence: %+v", hashes)
				}
			}
		})
	}
}

func TestWopanVerifyOnlyRejectsMissingOrUnsafeReceipts(t *testing.T) {
	creds, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, UID: "uid-a"})
	state := uploadState{ID: "batch", Name: "test.mp4", Parent: "0", Size: 8, Total: 1, SHA256: strings.Repeat("a", 64)}
	for _, tc := range []struct {
		name, phase, fid string
		response         *pluginapi.StorageHTTPResponse
		hashes           []pluginapi.StorageHash
	}{
		{name: "missing"},
		{name: "quick", phase: "quick"},
		{name: "part", phase: "part"},
		{name: "no fid", phase: "verify"},
		{name: "root id", phase: "verify", fid: "0"},
		{name: "conflicting hashes", phase: "verify", fid: "file", hashes: []pluginapi.StorageHash{
			{Algorithm: "sha256", Value: state.SHA256},
			{Algorithm: "SHA256", Value: strings.Repeat("b", 64)},
		}},
		{name: "unexpected response", phase: "verify", fid: "file", response: &pluginapi.StorageHTTPResponse{Status: 200}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &http.Client{Transport: auditErrorTransport(func(r *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected request to %s", r.URL.Path)
				return nil, context.Canceled
			})}
			in := &pluginapi.StorageUpload{Size: state.Size, VerifyOnly: true, Response: tc.response, Hashes: tc.hashes}
			if tc.phase != "" {
				saved := state
				saved.Phase, saved.FID = tc.phase, tc.fid
				in.Checkpoint, _ = json.Marshal(saved)
			}
			call := &pluginapi.StorageCall{Account: "fixture", Operation: "upload", Credentials: creds,
				Params: pluginapi.StorageParams{ParentID: rootID, Name: state.Name, Upload: in}}
			res, err := execute(t.Context(), call, h)
			step, ok := res.Data["storage"].(pluginapi.StorageUploadStep)
			if err != nil || !res.Failed || !ok || step.Entry != nil || step.SaveCheckpoint || step.Request != nil || step.HashAlgorithm != "" {
				t.Fatalf("unsafe receipt accepted: result=%+v err=%v", res, err)
			}
		})
	}
}

func TestWopanLegacyCheckpointKeepsPartBoundary(t *testing.T) {
	const size = int64(17<<20 + 123)
	creds, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, UID: "uid-a"})
	state := uploadState{
		Phase: "part", ID: "legacy", Batch: "20261224", Name: "legacy.mp4", Parent: "0",
		Size: size, Part: 1, Total: 2, SHA256: strings.Repeat("a", 64), Info: "info", Access: wopanfixture.TokenA,
	}
	raw, _ := json.Marshal(state)
	call := &pluginapi.StorageCall{Account: "fixture", Operation: "upload", Credentials: creds, Params: pluginapi.StorageParams{
		ParentID: rootID,
		Name:     state.Name,
		Upload:   &pluginapi.StorageUpload{Size: size, Checkpoint: raw, Response: &pluginapi.StorageHTTPResponse{Status: 200, Body: `{"code":"0000"}`}},
	}}
	res, err := execute(context.Background(), call, &http.Client{})
	if err != nil || res.Failed {
		t.Fatalf("legacy checkpoint rejected: failed=%v message=%q err=%v", res.Failed, res.Message, err)
	}
	step := res.Data["storage"].(pluginapi.StorageUploadStep)
	if step.Request == nil || step.Request.Offset != legacyChunkSize || step.Request.Length != size-legacyChunkSize {
		t.Fatalf("legacy part boundary changed: offset=%d length=%d", step.Request.Offset, step.Request.Length)
	}
	var next uploadState
	if err := json.Unmarshal(step.Checkpoint, &next); err != nil || next.ChunkSize != legacyChunkSize {
		t.Fatalf("legacy chunk size was not persisted: %+v err=%v", next, err)
	}
}

func TestWopanQuickDeclinedChecksTargetBeforeFirstPart(t *testing.T) {
	const declined = `{"meta":{"code":"1009","message":"private"},"result":{"hasFile":0,"fid":""}}`
	page := func(data string) string {
		return `{"RSP":{"RSP_CODE":"0000","DATA":` + data + `}}`
	}
	empty := page(`{"files":[]}`)
	first := page(`{"files":[{"id":"aa","name":"other"}],"hasNext":true}`)
	last := page(`{"files":[{"id":"bb","name":"different"}],"hasNext":false}`)
	found := page(`{"files":[{"id":"cc","name":"TEST.mp4","type":1,"size":9}]}`)
	for _, tc := range []struct {
		name   string
		bodies []string
		plan   bool
		code   string
		status int
		resume bool
	}{
		{name: "empty", bodies: []string{declined, empty, empty}, plan: true},
		{name: "multi page stable", bodies: []string{declined, first, last, first, last}, plan: true},
		{name: "same name second page", bodies: []string{declined, first, found}, code: "1009"},
		{name: "late file", bodies: []string{declined, empty, found}, code: "1009"},
		{name: "same name directory", bodies: []string{declined, page(`{"files":[{"id":"dir","name":"test.mp4","type":0}]}`)}, code: "1009"},
		{name: "removed", bodies: []string{declined, last, empty}, code: "1009"},
		{name: "renamed", bodies: []string{declined, last, page(`{"files":[{"id":"bb","name":"new"}]}`)}, code: "1009"},
		{name: "repeated id", bodies: []string{declined, first, first}, code: "1009"},
		{name: "missing id", bodies: []string{declined, page(`{"files":[{"name":"other"}]}`)}, code: "1009"},
		{name: "empty intermediate page", bodies: []string{declined, page(`{"files":[],"hasNext":true}`)}, code: "1009"},
		{name: "null next", bodies: []string{declined, page(`{"files":[],"hasNext":null}`)}},
		{name: "null list", bodies: []string{declined, page(`{"files":null}`)}},
		{name: "null folder is not proof of absence", bodies: []string{declined, page(`{"files":null,"hasNext":false}`)}},
		{name: "missing list", bodies: []string{declined, page(`{}`)}},
		{name: "listing business error", bodies: []string{declined, `{"RSP":{"RSP_CODE":"130027","RSP_DESC":"private"}}`}, code: "130027"},
		{name: "listing rate limit", bodies: []string{declined, "private"}, status: 429},
		{name: "quick conflicting result", bodies: []string{`{"meta":{"code":"1009"},"result":{"fid":"private"}}`}, code: "1009"},
		{name: "quick invalid response", bodies: []string{"private"}},
		{name: "quick quota", bodies: []string{`{"meta":{"code":"2001"}}`}, code: "2001"},
		{name: "quick unknown error", bodies: []string{`{"meta":{"code":"9999"}}`}, code: "9999"},
		{name: "quick http failure", bodies: []string{declined}, status: 503},
		{name: "quick timeout", bodies: []string{"timeout"}},
		{name: "unknown previous result", resume: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				h := &http.Client{Transport: auditErrorTransport(func(r *http.Request) (*http.Response, error) {
					if calls >= len(tc.bodies) {
						t.Fatalf("unexpected request #%d to %s", calls+1, r.URL.Path)
					}
					if calls == 0 {
						if r.URL.Path != "/openapi/transfer/quickTransfer" {
							t.Fatalf("unexpected first request %s", r.URL.Path)
						}
					} else {
						var req struct{ Header struct{ Key string } }
						if r.URL.Path != "/wohome/dispatcher" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Header.Key != "QueryAllFiles" {
							t.Fatalf("expected a directory check, got %s", r.URL.Path)
						}
					}
					body := tc.bodies[calls]
					calls++
					if body == "timeout" {
						return nil, context.DeadlineExceeded
					}
					status := 200
					if calls == len(tc.bodies) && tc.status != 0 {
						status = tc.status
					}
					return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
				})}
				creds, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, UID: "uid-a"})
				state := uploadState{Phase: "quick", ID: "batch", Batch: "20261224", Name: "test.mp4", Parent: "0", Size: 8, Total: 1, SHA256: strings.Repeat("a", 64)}
				raw, _ := json.Marshal(state)
				in := &pluginapi.StorageUpload{Size: state.Size, Resuming: tc.resume, Checkpoint: raw}
				call := &pluginapi.StorageCall{Account: "fixture", Operation: "upload", Credentials: creds, Params: pluginapi.StorageParams{ParentID: rootID, Name: state.Name, Upload: in}}
				start := time.Now()
				res, err := execute(context.Background(), call, h)
				if err != nil || calls != len(tc.bodies) || strings.Contains(res.Message, "private") {
					t.Fatalf("requests=%d message=%q error=%v", calls, res.Message, err)
				}
				step := res.Data["storage"].(pluginapi.StorageUploadStep)
				if step.Entry != nil || step.SaveCheckpoint || step.Reused || tc.plan == res.Failed || tc.plan != (step.Request != nil) {
					t.Fatalf("unexpected upload decision, failed=%t message=%q", res.Failed, res.Message)
				}
				if tc.plan {
					var next uploadState
					if time.Since(start) != 2800*time.Millisecond || step.Request.Offset != 0 || step.Request.Length != state.Size || json.Unmarshal(step.Checkpoint, &next) != nil || next.Part != 1 || next.Phase != "part" || next.ID != state.ID {
						t.Fatalf("wrong first part or timing: elapsed=%v", time.Since(start))
					}
				}
				if tc.code != "" || tc.status != 0 {
					failure, ok := res.Data["storage_error"].(*pluginapi.StorageError)
					if !ok || failure.Code != tc.code || failure.Status != tc.status {
						t.Fatalf("unexpected failure: %v", failure)
					}
				}
			})
		})
	}
}

func TestWopanFirstPartFailurePreservesDiagnosticsWithoutReplay(t *testing.T) {
	creds, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, UID: "uid-a"})
	state := uploadState{Phase: "part", ID: "batch", Batch: "20261224", Name: "test.mp4", Parent: "0", Size: 8, Part: 1, Total: 1, SHA256: strings.Repeat("a", 64), Info: "info", Access: wopanfixture.TokenA}
	raw, _ := json.Marshal(state)
	for _, tc := range []struct {
		name     string
		response *pluginapi.StorageHTTPResponse
		code     string
		status   int
	}{
		{name: "quota", response: &pluginapi.StorageHTTPResponse{Status: 200, Body: `{"code":"2001","message":"private"}`}, code: "2001"},
		{name: "http error", response: &pluginapi.StorageHTTPResponse{Status: 503, Body: "private"}, status: 503},
		{name: "lost response"},
		{name: "invalid body", response: &pluginapi.StorageHTTPResponse{Status: 200, Body: "private"}},
		{name: "missing fid", response: &pluginapi.StorageHTTPResponse{Status: 200, Body: `{"code":"0000"}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &http.Client{Transport: auditErrorTransport(func(r *http.Request) (*http.Response, error) {
				t.Fatalf("unexpected request to %s", r.URL.Path)
				return nil, context.Canceled
			})}
			in := &pluginapi.StorageUpload{Size: state.Size, Checkpoint: raw, Response: tc.response, Resuming: tc.response == nil}
			call := &pluginapi.StorageCall{Account: "fixture", Operation: "upload", Credentials: creds, Params: pluginapi.StorageParams{ParentID: rootID, Name: state.Name, Upload: in}}
			res, err := execute(context.Background(), call, h)
			if err != nil || !res.Failed || strings.Contains(res.Message, "private") {
				t.Fatalf("failed=%v message=%q error=%v", res.Failed, res.Message, err)
			}
			step := res.Data["storage"].(pluginapi.StorageUploadStep)
			if step.Request != nil || step.SaveCheckpoint || step.Entry != nil {
				t.Fatal("unconfirmed part replayed or accepted")
			}
			if tc.status != 0 || tc.code != "" {
				failure, ok := res.Data["storage_error"].(*pluginapi.StorageError)
				if !ok || failure.Code != tc.code || failure.Status != tc.status {
					t.Fatalf("unexpected failure: %v", failure)
				}
			}
		})
	}
}
