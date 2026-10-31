package p115

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestWebMoveSplitsLargeBatches(t *testing.T) {
	var batches []url.Values
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "webapi.115.com" || request.URL.Path != "/files/move" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			values, err := url.ParseQuery(string(body))
			if err != nil {
				t.Fatalf("parse request body: %v", err)
			}
			batches = append(batches, values)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"state":true}`)), Request: request}, nil
		})},
	}
	ids := make([]int64, 205)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	if _, err := client.WebMove(context.Background(), ids, 900); err != nil {
		t.Fatal(err)
	}
	if len(batches) != 3 {
		t.Fatalf("batches=%d, want 3", len(batches))
	}
	wantSizes := []int{100, 100, 5}
	for index, values := range batches {
		if got := values.Get("pid"); got != "900" {
			t.Fatalf("batch %d pid=%q, want 900", index, got)
		}
		count := 0
		for key := range values {
			if strings.HasPrefix(key, "fid[") || key == "fid" {
				count++
			}
		}
		if count != wantSizes[index] {
			t.Fatalf("batch %d ids=%d, want %d; body=%s", index, count, wantSizes[index], values.Encode())
		}
	}
}

func TestWebDeleteUsesIndexedIDs(t *testing.T) {
	var values url.Values
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "webapi.115.com" || request.URL.Path != "/rb/delete" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			values, err = url.ParseQuery(string(body))
			if err != nil {
				t.Fatalf("parse request body: %v", err)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.WebDelete(context.Background(), []int64{101, 102, 101, 103}); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"fid[0]": "101",
		"fid[1]": "102",
		"fid[2]": "103",
	}
	for key, expected := range want {
		if got := values.Get(key); got != expected {
			t.Fatalf("%s=%q, want %q; body=%s", key, got, expected, values.Encode())
		}
	}
	if got := values.Get("fid"); got != "" {
		t.Fatalf("unexpected comma-separated fid=%q; body=%s", got, values.Encode())
	}
}

func TestAppDeleteUsesIPadEndpoint(t *testing.T) {
	var values url.Values
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.LoadCookieString("UID=123456; CID=cid; SEID=seid"); err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "proapi.115.com" || request.URL.Path != "/115ipad/rb/delete" {
			t.Fatalf("unexpected request URL: %s", request.URL)
		}
		if got := request.Header.Get("User-Agent"); !strings.HasPrefix(got, "UPad/") {
			t.Fatalf("unexpected User-Agent: %q", got)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		values, err = url.ParseQuery(string(body))
		if err != nil {
			t.Fatalf("parse request body: %v", err)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
			Request:    request,
		}, nil
	})

	if _, err := client.AppDelete(context.Background(), "ipad", []int64{101, 102, 101, 103}); err != nil {
		t.Fatal(err)
	}
	if got := values.Get("file_ids"); got != "101,102,103" {
		t.Fatalf("file_ids=%q; body=%s", got, values.Encode())
	}
	if got := values.Get("user_id"); got != "123456" {
		t.Fatalf("user_id=%q; body=%s", got, values.Encode())
	}
}

func TestAppDeleteRetriesIPadIOSAfterLoginExpired(t *testing.T) {
	var requests []string
	var values url.Values
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.LoadCookieString("UID=123456; CID=cid; SEID=seid"); err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.Path)
		if request.URL.Host != "proapi.115.com" {
			t.Fatalf("unexpected request URL: %s", request.URL)
		}
		if got := request.Header.Get("User-Agent"); !strings.HasPrefix(got, "UPad/") {
			t.Fatalf("unexpected User-Agent: %q", got)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		values, err = url.ParseQuery(string(body))
		if err != nil {
			t.Fatalf("parse request body: %v", err)
		}
		switch request.URL.Path {
		case "/115ipad/rb/delete":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":false,"code":990001,"msg":"登录超时，请重新登录"}`)),
				Request:    request,
			}, nil
		case "/ios/rb/delete":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
				Request:    request,
			}, nil
		default:
			t.Fatalf("unexpected request URL: %s", request.URL)
		}
		return nil, nil
	})

	if _, err := client.AppDelete(context.Background(), "ipad", []int64{101, 102, 101, 103}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(requests, "\n") != "/115ipad/rb/delete\n/ios/rb/delete" {
		t.Fatalf("unexpected requests: %v", requests)
	}
	if got := values.Get("file_ids"); got != "101,102,103" {
		t.Fatalf("file_ids=%q; body=%s", got, values.Encode())
	}
	if got := values.Get("user_id"); got != "123456" {
		t.Fatalf("user_id=%q; body=%s", got, values.Encode())
	}
}

func TestAppMkdirUsesIPadEndpoint(t *testing.T) {
	var values url.Values
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.LoadCookieString("UID=123456; CID=cid; SEID=seid"); err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "proapi.115.com" || request.URL.Path != "/115ipad/folder/update" {
			t.Fatalf("unexpected request URL: %s", request.URL)
		}
		if got := request.Header.Get("User-Agent"); !strings.HasPrefix(got, "UPad/") {
			t.Fatalf("unexpected User-Agent: %q", got)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		values, err = url.ParseQuery(string(body))
		if err != nil {
			t.Fatalf("parse request body: %v", err)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"cid":"789"}}`)),
			Request:    request,
		}, nil
	})

	entry, err := client.AppMkdir(context.Background(), "ipad", 456, "新目录")
	if err != nil {
		t.Fatal(err)
	}
	if entry.ID != 789 || !entry.IsDir || entry.ParentID != 456 || entry.Name != "新目录" {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	want := map[string]string{
		"aid":     "1",
		"pid":     "456",
		"user_id": "123456",
		"name":    "新目录",
	}
	for key, expected := range want {
		if got := values.Get(key); got != expected {
			t.Fatalf("%s=%q, want %q; body=%s", key, got, expected, values.Encode())
		}
	}
}

func TestAppRenameRetriesIPadIOSAfterLoginExpired(t *testing.T) {
	var requests []string
	var values url.Values
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.LoadCookieString("UID=123456; CID=cid; SEID=seid"); err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.Path)
		if request.URL.Host != "proapi.115.com" {
			t.Fatalf("unexpected request URL: %s", request.URL)
		}
		if got := request.Header.Get("User-Agent"); !strings.HasPrefix(got, "UPad/") {
			t.Fatalf("unexpected User-Agent: %q", got)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		values, err = url.ParseQuery(string(body))
		if err != nil {
			t.Fatalf("parse request body: %v", err)
		}
		switch request.URL.Path {
		case "/115ipad/files/batch_rename":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":false,"code":990001,"msg":"登录超时，请重新登录"}`)),
				Request:    request,
			}, nil
		case "/ios/files/batch_rename":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
				Request:    request,
			}, nil
		default:
			t.Fatalf("unexpected request URL: %s", request.URL)
		}
		return nil, nil
	})

	if _, err := client.AppRename(context.Background(), "ipad", 321, "新名字.mkv"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(requests, "\n") != "/115ipad/files/batch_rename\n/ios/files/batch_rename" {
		t.Fatalf("unexpected requests: %v", requests)
	}
	if got := values.Get("files_new_name[321]"); got != "新名字.mkv" {
		t.Fatalf("rename value=%q; body=%s", got, values.Encode())
	}
}

func TestWebBatchRenameSplitsLargeBatches(t *testing.T) {
	var sizes []int
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "webapi.115.com" || request.URL.Path != "/files/batch_rename" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			values, err := url.ParseQuery(string(body))
			if err != nil {
				t.Fatalf("parse request body: %v", err)
			}
			sizes = append(sizes, len(values))
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"state":true}`)), Request: request}, nil
		})},
	}
	names := make(map[int64]string, 205)
	for i := 1; i <= 205; i++ {
		names[int64(i)] = "name-" + strconv.Itoa(i)
	}
	if _, err := client.WebBatchRename(context.Background(), names); err != nil {
		t.Fatal(err)
	}
	want := []int{100, 100, 5}
	if len(sizes) != len(want) {
		t.Fatalf("batches=%d, want %d (%v)", len(sizes), len(want), sizes)
	}
	for i := range want {
		if sizes[i] != want[i] {
			t.Fatalf("batch %d size=%d, want %d", i, sizes[i], want[i])
		}
	}
}

func TestOpenOfflineTorrentUsesOfficialEndpoint(t *testing.T) {
	var values url.Values
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodPost || request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/offline/torrent" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			if got := request.Header.Get("Authorization"); got != "Bearer token-1" {
				t.Fatalf("Authorization=%q, want Bearer token-1", got)
			}
			if got := request.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
				t.Fatalf("Content-Type=%q, want form", got)
			}
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			values, err = url.ParseQuery(string(body))
			if err != nil {
				t.Fatalf("parse request body: %v", err)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"info_hash":"hash-1"}}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.OpenOfflineTorrent(context.Background(), " token-1 ", OpenOfflineTorrentOptions{
		TorrentSHA1: " sha1-1 ",
		Pickcode:    " pick-1 ",
	}); err != nil {
		t.Fatal(err)
	}
	if got := values.Get("torrent_sha1"); got != "sha1-1" {
		t.Fatalf("torrent_sha1=%q, want sha1-1; body=%s", got, values.Encode())
	}
	if got := values.Get("pick_code"); got != "pick-1" {
		t.Fatalf("pick_code=%q, want pick-1; body=%s", got, values.Encode())
	}
}

func TestOpenOfflineAddBTUsesOfficialEndpoint(t *testing.T) {
	var values url.Values
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodPost || request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/offline/add_task_bt" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			if got := request.Header.Get("Authorization"); got != "Bearer token-1" {
				t.Fatalf("Authorization=%q, want Bearer token-1", got)
			}
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			values, err = url.ParseQuery(string(body))
			if err != nil {
				t.Fatalf("parse request body: %v", err)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":[]}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.OpenOfflineAddBT(context.Background(), "token-1", OpenOfflineAddBTOptions{
		InfoHash:    " info-hash-1 ",
		Wanted:      "0",
		SavePath:    " A/B ",
		TorrentSHA1: " sha1-1 ",
		Pickcode:    " pick-1 ",
		ParentID:    900,
	}); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"info_hash":    "info-hash-1",
		"wanted":       "0",
		"save_path":    "A/B",
		"torrent_sha1": "sha1-1",
		"pick_code":    "pick-1",
		"wp_path_id":   "900",
	}
	for key, expected := range want {
		if got := values.Get(key); got != expected {
			t.Fatalf("%s=%q, want %q; body=%s", key, got, expected, values.Encode())
		}
	}
}

func TestWebOfflineTorrentUsesP115WebEndpoint(t *testing.T) {
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodGet || request.URL.Host != "clouddownload.115.com" || request.URL.Path != "/web/" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			query := request.URL.Query()
			if got := query.Get("ac"); got != "torrent" {
				t.Fatalf("ac=%q, want torrent", got)
			}
			if got := query.Get("sha1"); got != "sha1-1" {
				t.Fatalf("sha1=%q, want sha1-1", got)
			}
			if got := query.Get("app_ver"); got != cookieOfflineAppVer {
				t.Fatalf("app_ver=%q, want %s", got, cookieOfflineAppVer)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"info_hash":"hash-1"}}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.WebOfflineTorrent(context.Background(), " sha1-1 "); err != nil {
		t.Fatal(err)
	}
}

func TestWebOfflineAddBTUsesP115EncryptedSSPEndpoint(t *testing.T) {
	var form url.Values
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodPost || request.URL.Host != "clouddownload.115.com" || request.URL.Path != "/lixianssp/" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			if got := request.Header.Get("User-Agent"); got != cookieOfflineUserAgent() {
				t.Fatalf("User-Agent=%q, want %q", got, cookieOfflineUserAgent())
			}
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			form, err = url.ParseQuery(string(body))
			if err != nil {
				t.Fatalf("parse request body: %v", err)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"ok":true}}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.WebOfflineAddBT(context.Background(), WebOfflineAddBTOptions{
		InfoHash: " info-hash-1 ",
		Wanted:   " 0,2 ",
		SavePath: " Movies ",
		ParentID: 900,
	}); err != nil {
		t.Fatal(err)
	}
	encrypted := form.Get("data")
	if encrypted == "" {
		t.Fatalf("missing encrypted data form: %s", form.Encode())
	}
	want := map[string]string{
		"ac":         "add_task_bt",
		"app_ver":    cookieOfflineAppVer,
		"info_hash":  "info-hash-1",
		"wanted":     "0,2",
		"savepath":   "Movies",
		"wp_path_id": "900",
	}
	expectedBody, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if expected := rsaEncrypt115(expectedBody); encrypted != expected {
		t.Fatalf("encrypted data mismatch\n got: %s\nwant: %s", encrypted, expected)
	}
}
