package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"flowpan/app/pluginapi"
	"flowpan/plugins/storage/wopan/internal/wopanfixture"
)

type auditErrorTransport func(*http.Request) (*http.Response, error)

func (f auditErrorTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWopanRenameConfirmation(t *testing.T) {
	creds, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, Refresh: "refresh-a", UID: "uid-a"})
	for _, tc := range []struct {
		name, code, data, after string
		reads                   int
		success                 bool
	}{
		{"empty", "0000", `""`, `{"id":"a","name":"new","type":1}`, 2, true},
		{"otherID", "0000", `"true"`, `{"id":"b","name":"new","type":1}`, 2, false},
		{"otherType", "0000", `" "`, `{"id":"a","name":"new","type":0}`, 2, false},
		{"unchanged", "0000", `{}`, `{"id":"a","name":"old","type":1}`, 2, false},
		{"rejected", "1009", `"12"`, "", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads, writes := 0, 0
			h := &http.Client{Transport: auditErrorTransport(func(r *http.Request) (*http.Response, error) {
				var req struct{ Header struct{ Key string } }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Fatal(err)
				}
				code, data := "0000", ""
				switch req.Header.Key {
				case "QueryAllFiles":
					reads++
					item := `{"id":"a","name":"old","type":1,"fileVersion":1}`
					if reads > 1 {
						item = tc.after
					}
					data = `{"files":[` + item + `]}`
				case "RenameFileOrDirectory":
					writes++
					code, data = tc.code, tc.data
				default:
					t.Fatalf("unexpected request %q", req.Header.Key)
				}
				body := fmt.Sprintf(`{"RSP":{"RSP_CODE":%q,"DATA":%s}}`, code, data)
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			call := &pluginapi.StorageCall{Account: "fixture", Credentials: creds, Operation: "rename",
				Params: pluginapi.StorageParams{ID: mutationRef("a", "0", false, "0"), Name: "new"}}
			result, err := execute(t.Context(), call, h)
			if err != nil || result.Failed == tc.success || reads != tc.reads || writes != 1 {
				t.Fatalf("reads=%d writes=%d result=%+v err=%v", reads, writes, result, err)
			}
		})
	}
}

func TestWopanRelayVerificationNeverRefreshesOrWrites(t *testing.T) {
	creds, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, Refresh: "fixture-refresh", UID: "uid-a"})
	ref := encodeRef(objectRef{ID: "file", FID: "fid", Parent: "0", Ancestors: []string{"0"}})
	receipt, err := saveUploadReceipt(uploadState{ID: "batch", Name: "test.mp4", Parent: "0", Size: 8, Total: 1, SHA256: strings.Repeat("a", 64)}, "fid")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		operation, key string
	}{
		{"list", "QueryAllFiles"},
		{"stat", "QueryAllFiles"},
		{"stat_many", "QueryAllFiles"},
		{"read", "GetDownloadUrlV2"},
		{"link", "GetDownloadUrlV2"},
		{"upload", "QueryAllFiles"},
		{"mkdir", ""},
		{"refresh", ""},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			calls := 0
			h := &http.Client{Transport: auditErrorTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				var req struct{ Header struct{ Key string } }
				if calls != 1 || tc.key == "" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Header.Key != tc.key {
					t.Fatalf("unexpected relay request %q (call %d)", req.Header.Key, calls)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"RSP":{"RSP_CODE":"1001"}}`)), Request: r}, nil
			})}
			params := pluginapi.StorageParams{RelayReadOnly: true, ID: ref, ParentID: rootID, Name: "test.mp4"}
			if tc.operation == "stat_many" {
				params.IDs = []string{ref, ref}
			}
			if tc.operation == "upload" {
				params.Upload = &pluginapi.StorageUpload{Size: 8, VerifyOnly: true, Checkpoint: receipt.Checkpoint}
			}
			call := &pluginapi.StorageCall{Operation: tc.operation, Account: "fixture", Credentials: creds, Params: params,
				Settings: map[string]any{"access_token": wopanfixture.TokenA, "refresh_token": "settings-refresh"}}
			res, err := execute(t.Context(), call, h)
			if err != nil || !res.Failed || res.Data["storage_credentials"] != nil {
				t.Fatalf("read-only operation changed credentials or succeeded: %+v err=%v", res, err)
			}
			if tc.key != "" {
				failure, ok := res.Data["storage_error"].(*pluginapi.StorageError)
				if calls != 1 || !ok || failure.Status != http.StatusUnauthorized {
					t.Fatalf("expected a single request and authorization error: calls=%d result=%+v", calls, res)
				}
			}
		})
	}
}

func TestAPIAuditWopanStructuredErrors(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		status     int
	}{
		{"auth", "", 401}, {"forbidden", "", 403}, {"rate-limit", "", 429}, {"temporary", "", 503}, {"business", "130027", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			h := &http.Client{Transport: auditErrorTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				body := wopanfixture.TokenA
				if tc.code != "" {
					body = fmt.Sprintf(`{"RSP":{"RSP_CODE":%q,"RSP_DESC":%q}}`, tc.code, body)
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			raw, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, Refresh: "fixture-refresh", UID: "uid-a"})
			result, err := execute(context.Background(), &pluginapi.StorageCall{Account: "fixture", Operation: "list", Credentials: raw, Params: pluginapi.StorageParams{ParentID: rootID, Limit: 100}}, h)
			wire, _ := json.Marshal(result.Data["storage_error"])
			var failure pluginapi.StorageError
			_ = json.Unmarshal(wire, &failure)
			wantStatus := tc.status
			if wantStatus == 200 {
				wantStatus = 0
			}
			t.Logf("wopan fault=%s requests=%d code=%q status=%d structured=%t", tc.name, calls, failure.Code, failure.Status, failure.Validate() == nil)
			if err != nil || !result.Failed || calls != 1 || failure.Validate() != nil || failure.Code != tc.code || failure.Status != wantStatus || failure.Message != result.Message || strings.Contains(string(wire)+result.Message, wopanfixture.TokenA) {
				t.Fatalf("error contract lost: result=%+v wire=%s error=%v", result, wire, err)
			}
		})
	}
}

func TestWopanDirectoryStatMissing(t *testing.T) {
	const (
		gone            = `{"RSP":{"RSP_CODE":"130004","RSP_DESC":"目录不存在"}}`
		empty           = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[],"hasNext":false}}}`
		present         = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[{"id":"show","name":"剧集","type":0,"fid":"0"}],"hasNext":false}}}`
		more            = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[{"id":"other","name":"其他","type":0}],"hasNext":true}}}`
		nullPage        = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":null,"hasNext":false}}}`
		noFiles         = `{"RSP":{"RSP_CODE":"0000","DATA":{"hasNext":false}}}`
		noNext          = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[]}}}`
		short           = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[{"id":"other","name":"其他","type":0}]}}}`
		duplicate       = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[{"id":"other","name":"其他","type":0},{"id":"other","name":"其他","type":0}]}}}`
		badID           = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[{"id":" ","name":"其他","type":0}],"hasNext":false}}}`
		foundNoNext     = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[{"id":"season","name":"Season 1","type":0}]}}}`
		nullWithoutNext = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":null}}}`
		nullMore        = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":null,"hasNext":true}}}`
		emptyMore       = `{"RSP":{"RSP_CODE":"0000","DATA":{"files":[],"hasNext":true}}}`
	)
	raw, _ := json.Marshal(credentials{Access: wopanfixture.TokenA, Refresh: "refresh-a", UID: "uid-a"})
	old := marshalRef(objectRef{ID: "season", Parent: "show", Dir: true, Ancestors: []string{"0", "library", "show"}})
	file := mutationRef("file", "show", false, "0", "library", "show")
	for _, tc := range []struct {
		name, operation, id string
		responses           []string
		code                string
		status              int
	}{
		{"direct", "stat", old, []string{empty}, "", 404},
		{"present without pagination", "stat", old, []string{foundNoNext}, "", 200},
		{"parent", "stat", old, []string{gone, empty}, "130004", 404},
		{"ancestor", "stat", old, []string{gone, gone, empty}, "130004", 404},
		{"parent still present", "stat", old, []string{gone, more, present}, "130004", 0},
		{"root unavailable", "stat", old, []string{gone, gone, gone}, "130004", 0},
		{"direct confirmed null", "stat", old, []string{nullPage, nullPage}, "", 404},
		{"parent confirmed null", "stat", old, []string{gone, nullPage, nullPage}, "130004", 404},
		{"parent confirmed empty", "stat", old, []string{gone, nullPage, empty}, "130004", 404},
		{"parent reappears", "stat", old, []string{gone, nullPage, more, present}, "130004", 0},
		{"missing files", "stat", old, []string{gone, noFiles}, "130004", 0},
		{"missing pagination", "stat", old, []string{gone, noNext}, "130004", 0},
		{"stable short parent", "stat", old, []string{gone, short, short}, "130004", 404},
		{"stable short grandparent", "stat", old, []string{gone, gone, short, short}, "130004", 404},
		{"short page with direct confirmation", "stat", old, []string{short, gone, short}, "130004", 404},
		{"short page with readable child", "stat", old, []string{short, empty}, "directory_unverified", 0},
		{"short page with endpoint error", "stat", old, []string{short, "404"}, "directory_unverified", 0},
		{"short page child unavailable", "stat", old, []string{short, "403"}, "", 403},
		{"short page recheck interrupted", "stat", old, []string{gone, short, "503"}, "", 503},
		{"short page with conflicting parent", "stat", old, []string{gone, short, present}, "130004", 0},
		{"short page grew", "stat", old, []string{gone, short, more}, "130004", 0},
		{"short page recheck unavailable", "stat", old, []string{gone, short, gone}, "130004", 0},
		{"short page recheck empty", "stat", old, []string{gone, short, empty}, "130004", 0},
		{"duplicate unmarked page", "stat", old, []string{gone, duplicate}, "130004", 0},
		{"parent has blank sibling ID", "stat", old, []string{gone, badID}, "130004", 0},
		{"missing object ID", "stat", mutationRef("  ", "0", true, "0"), nil, "directory_unverified", 0},
		{"cyclic saved path", "stat", mutationRef("x", "x", true, "0", "x"), nil, "directory_unverified", 0},
		{"null without pagination", "stat", old, []string{gone, nullWithoutNext}, "130004", 0},
		{"null with next page", "stat", old, []string{gone, nullMore}, "130004", 0},
		{"empty with next page", "stat", old, []string{gone, emptyMore}, "130004", 0},
		{"unconfirmed null", "stat", old, []string{gone, nullPage, noNext}, "130004", 0},
		{"null verification interrupted", "stat", old, []string{gone, nullPage, "503"}, "", 503},
		{"incomplete page", "stat", old, []string{more, nullPage}, "directory_unverified", 0},
		{"unexpected empty page", "stat", old, []string{more, empty}, "directory_unverified", 0},
		{"parent unavailable mid-page", "stat", old, []string{more, gone}, "130004", 0},
		{"incomplete ancestor", "stat", old, []string{gone, more, nullPage}, "130004", 0},
		{"forbidden", "stat", old, []string{gone, "403"}, "", 403},
		{"temporary", "stat", old, []string{gone, "503"}, "", 503},
		{"endpoint missing", "stat", old, []string{"404"}, "", 0},
		{"file", "stat", file, []string{gone}, "130004", 0},
		{"batch", "stat_many", old, []string{gone}, "130004", 0},
		{"list", "list", old, []string{gone}, "130004", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: auditErrorTransport(func(r *http.Request) (*http.Response, error) {
				var req struct{ Header struct{ Key string } }
				if calls >= len(tc.responses) || json.NewDecoder(r.Body).Decode(&req) != nil || req.Header.Key != "QueryAllFiles" {
					t.Fatalf("unexpected request %d, key=%s", calls+1, req.Header.Key)
				}
				body := tc.responses[calls]
				calls++
				status := http.StatusOK
				if body[0] != '{' {
					fmt.Sscan(body, &status)
				}
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})}
			p := pluginapi.StorageParams{ID: tc.id}
			switch tc.operation {
			case "stat_many":
				p = pluginapi.StorageParams{IDs: []string{tc.id}}
			case "list":
				p = pluginapi.StorageParams{ParentID: tc.id}
			}
			res, err := execute(t.Context(), &pluginapi.StorageCall{Account: "fixture", Operation: tc.operation, Credentials: raw, Params: p}, client)
			if tc.status == 200 {
				item, ok := res.Data["storage"].(pluginapi.StorageEntry)
				if err != nil || res.Failed || calls != 1 || !ok || item.ID != old || !item.IsDir {
					t.Fatalf("expected legacy directory, calls=%d err=%v result=%+v", calls, err, res)
				}
				return
			}
			if err != nil || !res.Failed || calls != len(tc.responses) {
				t.Fatalf("calls=%d err=%v result=%+v", calls, err, res)
			}
			failure, ok := res.Data["storage_error"].(*pluginapi.StorageError)
			if !ok {
				if tc.code != "" || tc.status != 0 {
					t.Fatalf("missing structured error: %+v", res)
				}
			} else if failure.Status != tc.status || failure.Code != tc.code {
				t.Fatalf("error=%+v", failure)
			} else if tc.operation == "stat" && tc.id == old && tc.status == 0 && tc.code != "" && !strings.Contains(failure.Message, "待核验") {
				t.Fatalf("ambiguous directory should stay pending: %+v", failure)
			}
		})
	}
}
