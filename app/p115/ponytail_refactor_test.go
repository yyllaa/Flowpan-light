package p115

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestPonytailOpenUserInfoParity(t *testing.T) {
	for _, tc := range []struct {
		name, token, body string
		status            int
		transportError    bool
		wantError         bool
	}{
		{"success", " token ", `{"state":true,"data":{"size":123}}`, 200, false, false},
		{"empty-token", " ", "", 200, false, true},
		{"api-error", "token", `{"state":false,"errno":7,"message":"rejected"}`, 200, false, true},
		{"bad-json", "token", `{`, 200, false, true},
		{"http-error", "token", "unavailable", 503, false, true},
		{"transport-error", "token", "", 200, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var results []map[string]any
			var messages []string
			for _, space := range []bool{false, true} {
				calls := 0
				client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.Method != "GET" || r.URL.Path != "/open/user/info" || r.Header.Get("Authorization") != "Bearer token" {
						t.Fatalf("unexpected request: %s %s %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
					}
					if tc.transportError {
						return nil, errors.New("offline fixture")
					}
					return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body)), Request: r}, nil
				})}}
				call := client.OpenUserInfo
				if space {
					call = client.OpenUserSpaceInfo
				}
				data, err := call(context.Background(), tc.token)
				if (err != nil) != tc.wantError {
					t.Fatalf("error=%v, wantError=%v", err, tc.wantError)
				}
				wantCalls := 1
				if strings.TrimSpace(tc.token) == "" {
					wantCalls = 0
				}
				if calls != wantCalls {
					t.Fatalf("calls=%d, want=%d", calls, wantCalls)
				}
				message := ""
				if err != nil {
					message = err.Error()
				}
				results = append(results, data)
				messages = append(messages, message)
			}
			if !reflect.DeepEqual(results[0], results[1]) || messages[0] != messages[1] {
				t.Fatalf("different user-info behavior: results=%v errors=%v", results, messages)
			}
		})
	}
}
