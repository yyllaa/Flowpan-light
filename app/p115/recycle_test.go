package p115

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestNormalizeRecycleListOpenShape(t *testing.T) {
	got := normalizeRecycleList(map[string]any{
		"state": true,
		"data": map[string]any{
			"count":   2,
			"offset":  0,
			"limit":   32,
			"rb_pass": "1",
			"list": []any{
				map[string]any{"id": "11", "file_name": "a.mkv", "size": "1024", "dtime": "1710000000"},
				map[string]any{"tid": "12", "name": "dir", "is_dir": "1"},
			},
		},
	}, 0, 32)
	if got.Count != 2 || got.Limit != 32 || got.RbPass != "1" || len(got.Items) != 2 {
		t.Fatalf("unexpected result: %#v", got)
	}
	if got.Items[0].ID != "11" || got.Items[0].Name != "a.mkv" || got.Items[0].Size != 1024 || got.Items[0].DeleteTime != 1710000000 {
		t.Fatalf("unexpected first item: %#v", got.Items[0])
	}
	if !got.Items[1].IsDir {
		t.Fatalf("expected dir item: %#v", got.Items[1])
	}
}

func TestNormalizeRecycleListOpenKeyedDataShape(t *testing.T) {
	got := normalizeRecycleList(map[string]any{
		"state": true,
		"data": map[string]any{
			"count":   "2",
			"offset":  0,
			"limit":   30,
			"rb_pass": "1",
			"3074054555277845747": map[string]any{
				"file_name": "movie.mkv",
				"type":      "1",
				"file_size": "2048",
				"dtime":     "1710000000",
				"pick_code": "abc123",
			},
			"3074054555277845748": map[string]any{
				"id":        "3074054555277845748",
				"file_name": "folder",
				"type":      "2",
				"dtime":     "1710000001",
			},
		},
	}, 0, 30)
	if got.Count != 2 || got.Limit != 30 || got.RbPass != "1" || len(got.Items) != 2 {
		t.Fatalf("unexpected result: %#v", got)
	}
	byID := map[string]RecycleItem{}
	for _, item := range got.Items {
		byID[item.ID] = item
	}
	if item := byID["3074054555277845747"]; item.Name != "movie.mkv" || item.Size != 2048 || item.DeleteTime != 1710000000 || item.IsDir {
		t.Fatalf("unexpected file item: %+v", item)
	}
	if item := byID["3074054555277845748"]; item.Name != "folder" || !item.IsDir {
		t.Fatalf("unexpected dir item: %+v", item)
	}
}

func TestOpenRecycleListClampsLimitToOfficialMaximum(t *testing.T) {
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodGet || request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/rb/list" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
		}
		if got := request.URL.Query().Get("limit"); got != "200" {
			t.Fatalf("limit=%q", got)
		}
		if got := request.Header.Get("Authorization"); got != "Bearer token" {
			t.Fatalf("authorization=%q", got)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"offset":0,"limit":200,"count":"0","rb_pass":0}}`)),
			Request:    request,
		}, nil
	})

	if _, err := client.OpenRecycleList(context.Background(), "token", 0, 1150); err != nil {
		t.Fatal(err)
	}
}

func TestJoinRecycleIDsDedupes(t *testing.T) {
	got := joinRecycleIDs([]string{" 1 ", "", "2", "1"})
	if got != "1,2" {
		t.Fatalf("joinRecycleIDs()=%q", got)
	}
}

func TestNormalizeRecyclePassword(t *testing.T) {
	cases := map[string]string{
		"":       "000000",
		"1":      "000001",
		"123456": "123456",
	}
	for input, want := range cases {
		if got := normalizeRecyclePassword(input); got != want {
			t.Fatalf("normalizeRecyclePassword(%q)=%q, want %q", input, got, want)
		}
	}
}

func TestAppRecycleCleanUsesDeviceSpecificEndpoint(t *testing.T) {
	tests := []struct {
		device string
		path   string
		ua     string
	}{
		{device: "ios", path: "/ios/rb/secret_del", ua: "UPhone/"},
		{device: "ipad", path: "/115ipad/rb/secret_del", ua: "UPad/"},
	}
	for _, tt := range tests {
		t.Run(tt.device, func(t *testing.T) {
			client, err := NewClient()
			if err != nil {
				t.Fatal(err)
			}
			if err := client.LoadCookieString("UID=123456; CID=cid; SEID=seid"); err != nil {
				t.Fatal(err)
			}
			client.skipThrottle = true
			client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				if request.Method != http.MethodPost || request.URL.Path != tt.path {
					t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
				}
				if got := request.Header.Get("User-Agent"); !strings.HasPrefix(got, tt.ua) {
					t.Fatalf("unexpected User-Agent: %q", got)
				}
				body, err := io.ReadAll(request.Body)
				if err != nil {
					t.Fatal(err)
				}
				values, err := url.ParseQuery(string(body))
				if err != nil {
					t.Fatal(err)
				}
				if values.Get("tid") != "11,12" || values.Get("password") != "000001" || values.Get("user_id") != "123456" {
					t.Fatalf("unexpected form: %v", values)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
					Request:    request,
				}, nil
			})

			if err := client.AppRecycleClean(context.Background(), tt.device, []string{"11", "12"}, "1"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWebRecycleClean2UsesRIDArray(t *testing.T) {
	var form url.Values
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodPost || request.URL.Path != "/rb/clean" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.Path)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		form, err = url.ParseQuery(string(body))
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
			Request:    request,
		}, nil
	})}}

	if err := client.WebRecycleClean2(context.Background(), []string{" 11 ", "12", "11"}, "1"); err != nil {
		t.Fatal(err)
	}
	if form.Get("rid[0]") != "11" || form.Get("rid[1]") != "12" || form.Get("rid[2]") != "" {
		t.Fatalf("unexpected rid form: %s", form.Encode())
	}
	if form.Get("password") != "000001" {
		t.Fatalf("unexpected password: %s", form.Get("password"))
	}
}

func TestWebRecycleRevertUsesRIDArray(t *testing.T) {
	var form url.Values
	client := &Client{httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodPost || request.URL.Host != "webapi.115.com" || request.URL.Path != "/rb/revert" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		form, err = url.ParseQuery(string(body))
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
			Request:    request,
		}, nil
	})}}

	if err := client.WebRecycleRevert(context.Background(), []string{" 11 ", "12", "11"}); err != nil {
		t.Fatal(err)
	}
	if form.Get("rid[0]") != "11" || form.Get("rid[1]") != "12" || form.Get("rid[2]") != "" {
		t.Fatalf("unexpected rid form: %s", form.Encode())
	}
}

func TestOpenRecycleRevertUsesOfficialEndpoint(t *testing.T) {
	var form url.Values
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodPost || request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/rb/revert" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			if got := request.Header.Get("Authorization"); got != "Bearer token-1" {
				t.Fatalf("Authorization=%q, want Bearer token-1", got)
			}
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatal(err)
			}
			form, err = url.ParseQuery(string(body))
			if err != nil {
				t.Fatal(err)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":[]}`)),
				Request:    request,
			}, nil
		})},
	}
	if err := client.OpenRecycleRevert(context.Background(), " token-1 ", []string{" 11 ", "12", "11"}); err != nil {
		t.Fatal(err)
	}
	if got := form.Get("tid"); got != "11,12" {
		t.Fatalf("tid=%q, want 11,12; form=%s", got, form.Encode())
	}
}
