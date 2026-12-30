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
