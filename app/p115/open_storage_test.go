package p115

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestOpenCopyUsesOpenAPICopyEndpoint(t *testing.T) {
	client := openStorageMutationTestClient(t, "/open/ufile/copy", func(values url.Values) {
		if got := values.Get("file_id"); got != "123,456" {
			t.Fatalf("file_id=%q", got)
		}
		if got := values.Get("pid"); got != "789" {
			t.Fatalf("pid=%q", got)
		}
	})
	if _, err := client.OpenCopy(context.Background(), "open-token", []int64{123, 456, 123}, 789); err != nil {
		t.Fatal(err)
	}
}

func TestOpenMoveUsesOpenAPIMoveEndpoint(t *testing.T) {
	client := openStorageMutationTestClient(t, "/open/ufile/move", func(values url.Values) {
		if got := values.Get("file_ids"); got != "123,456" {
			t.Fatalf("file_ids=%q", got)
		}
		if got := values.Get("to_cid"); got != "789" {
			t.Fatalf("to_cid=%q", got)
		}
	})
	if _, err := client.OpenMove(context.Background(), "open-token", []int64{123, 456, 123}, 789); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRenameUsesOpenAPIUpdateEndpoint(t *testing.T) {
	client := openStorageMutationTestClient(t, "/open/ufile/update", func(values url.Values) {
		if got := values.Get("file_id"); got != "123" {
			t.Fatalf("file_id=%q", got)
		}
		if got := values.Get("file_name"); got != "new.mkv" {
			t.Fatalf("file_name=%q", got)
		}
	})
	if _, err := client.OpenRename(context.Background(), "open-token", 123, "new.mkv"); err != nil {
		t.Fatal(err)
	}
}

func TestOpenStarSetUsesOpenAPIUpdateEndpointPerFile(t *testing.T) {
	var requests []url.Values
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodPost {
				t.Fatalf("method=%s", request.Method)
			}
			if request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/ufile/update" {
				t.Fatalf("url=%s", request.URL.String())
			}
			if got := request.Header.Get("Authorization"); got != "Bearer open-token" {
				t.Fatalf("authorization=%q", got)
			}
			body, _ := io.ReadAll(request.Body)
			values, err := url.ParseQuery(string(body))
			if err != nil {
				t.Fatalf("form=%s err=%v", body, err)
			}
			requests = append(requests, values)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.OpenStarSet(context.Background(), "open-token", []int64{123, 456, 123}, true); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 {
		t.Fatalf("requests=%d, want 2", len(requests))
	}
	for index, wantID := range []string{"123", "456"} {
		if got := requests[index].Get("file_id"); got != wantID {
			t.Fatalf("request %d file_id=%q, want %q", index, got, wantID)
		}
		if got := requests[index].Get("star"); got != "1" {
			t.Fatalf("request %d star=%q, want 1", index, got)
		}
	}
}

func TestOpenDeleteUsesOpenAPIDeleteEndpoint(t *testing.T) {
	client := openStorageMutationTestClient(t, "/open/ufile/delete", func(values url.Values) {
		if got := values.Get("file_ids"); got != "123,456" {
			t.Fatalf("file_ids=%q", got)
		}
	})
	if _, err := client.OpenDelete(context.Background(), "open-token", []int64{123, 456, 123}); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeOpenStoragePageReadsNestedList(t *testing.T) {
	page := normalizeOpenStoragePage(map[string]any{
		"state": true,
		"data": map[string]any{
			"count": float64(2),
			"list": []any{
				map[string]any{"fid": "11", "cid": "1", "n": "a.mkv", "s": "1024"},
				map[string]any{"cid": "22", "pid": "1", "n": "Season 1"},
			},
		},
	}, 10, 20)
	if page.Offset != 10 || page.Limit != 20 || page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("unexpected page: %+v", page)
	}
	if page.Items[0].ID != 11 || page.Items[0].IsDir || page.Items[0].Size != 1024 {
		t.Fatalf("unexpected file item: %+v", page.Items[0])
	}
	if page.Items[1].ID != 22 || !page.Items[1].IsDir {
		t.Fatalf("unexpected dir item: %+v", page.Items[1])
	}
}

func TestOpenListAllUsesOfficialOpenFilesPagination(t *testing.T) {
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodGet {
				t.Fatalf("method=%s", request.Method)
			}
			if request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/ufile/files" {
				t.Fatalf("url=%s", request.URL.String())
			}
			if got := request.Header.Get("Authorization"); got != "Bearer open-token" {
				t.Fatalf("authorization=%q", got)
			}
			query := request.URL.Query()
			for _, key := range []string{"aid", "count_folders", "cur", "fc_mix", "record_open_time"} {
				if query.Has(key) {
					t.Fatalf("unexpected query %s=%q", key, query.Get(key))
				}
			}
			if got := query.Get("cid"); got != "321" {
				t.Fatalf("cid=%q", got)
			}
			if got := query.Get("limit"); got != "150" {
				t.Fatalf("limit=%q", got)
			}
			if got := query.Get("offset"); got != "0" {
				t.Fatalf("offset=%q", got)
			}
			if got := query.Get("show_dir"); got != "1" {
				t.Fatalf("show_dir=%q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"count":1,"data":[{"fid":"11","pid":"321","n":"a.mkv","pc":"pick"}]}`)),
				Request:    request,
			}, nil
		})},
	}
	items, err := client.OpenListAll(context.Background(), "open-token", 321)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != 11 || items[0].Name != "a.mkv" {
		t.Fatalf("unexpected items: %+v", items)
	}
}

func TestOpenListAllCachesRepeatedDirectoryLoads(t *testing.T) {
	requests := 0
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			requests++
			if request.URL.Path != "/open/ufile/files" {
				t.Fatalf("url=%s", request.URL.String())
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"count":1,"data":[{"fid":"11","pid":"321","n":"a.mkv"}]}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.OpenListAll(context.Background(), "open-token", 321); err != nil {
		t.Fatal(err)
	}
	if _, err := client.OpenListAll(context.Background(), "open-token", 321); err != nil {
		t.Fatal(err)
	}
	if requests != 1 {
		t.Fatalf("requests=%d, want 1", requests)
	}
}

func TestOpenStorageMutationClearsOpenListCache(t *testing.T) {
	requests := 0
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			switch request.URL.Path {
			case "/open/ufile/files":
				requests++
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"state":true,"count":1,"data":[{"fid":"11","pid":"321","n":"a.mkv"}]}`)),
					Request:    request,
				}, nil
			case "/open/ufile/move":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
					Request:    request,
				}, nil
			default:
				t.Fatalf("url=%s", request.URL.String())
				return nil, nil
			}
		})},
	}
	if _, err := client.OpenListAll(context.Background(), "open-token", 321); err != nil {
		t.Fatal(err)
	}
	if _, err := client.OpenMove(context.Background(), "open-token", []int64{11}, 456); err != nil {
		t.Fatal(err)
	}
	if _, err := client.OpenListAll(context.Background(), "open-token", 321); err != nil {
		t.Fatal(err)
	}
	if requests != 2 {
		t.Fatalf("requests=%d, want 2", requests)
	}
}

func TestOpenStorageMutationClearsOpenInfoCache(t *testing.T) {
	infoRequests := 0
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			switch request.URL.Path {
			case "/open/folder/get_info":
				infoRequests++
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"cid":"321","n":"Flowpan"}}`)),
					Request:    request,
				}, nil
			case "/open/ufile/update":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
					Request:    request,
				}, nil
			default:
				t.Fatalf("url=%s", request.URL.String())
				return nil, nil
			}
		})},
	}
	if _, err := client.OpenInfo(context.Background(), "open-token", "/Flowpan", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := client.OpenRename(context.Background(), "open-token", 321, "Flowpan2"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.OpenInfo(context.Background(), "open-token", "/Flowpan", 0); err != nil {
		t.Fatal(err)
	}
	if infoRequests != 2 {
		t.Fatalf("infoRequests=%d, want 2", infoRequests)
	}
}

func TestCookieWebListAllCachesRepeatedDirectoryLoads(t *testing.T) {
	requests := 0
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.LoadCookieString("UID=12345; CID=test-cid; SEID=test-seid"); err != nil {
		t.Fatal(err)
	}
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests++
		if request.URL.Host != "webapi.115.com" || request.URL.Path != "/files" {
			t.Fatalf("url=%s", request.URL.String())
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"state":true,"count":1,"data":[{"fid":"11","pid":"321","n":"a.mkv"}]}`)),
			Request:    request,
		}, nil
	})
	if _, err := client.WebListAll(context.Background(), 321); err != nil {
		t.Fatal(err)
	}
	clone := client.WithAPIWaitTime(0)
	if _, err := clone.WebListAll(context.Background(), 321); err != nil {
		t.Fatal(err)
	}
	if requests != 1 {
		t.Fatalf("requests=%d, want 1", requests)
	}
}

func TestCookieStorageMutationClearsWebListCache(t *testing.T) {
	requests := 0
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.LoadCookieString("UID=12345; CID=test-cid; SEID=test-seid"); err != nil {
		t.Fatal(err)
	}
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/files":
			requests++
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"count":1,"data":[{"fid":"11","pid":"321","n":"a.mkv"}]}`)),
				Request:    request,
			}, nil
		case "/files/move":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
				Request:    request,
			}, nil
		default:
			t.Fatalf("url=%s", request.URL.String())
			return nil, nil
		}
	})
	if _, err := client.WebListAll(context.Background(), 321); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebMove(context.Background(), []int64{11}, 456); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebListAll(context.Background(), 321); err != nil {
		t.Fatal(err)
	}
	if requests != 2 {
		t.Fatalf("requests=%d, want 2", requests)
	}
}

func TestCookieWebDirIDCachesRepeatedPathLoads(t *testing.T) {
	requests := 0
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	if err := client.LoadCookieString("UID=12345; CID=test-cid; SEID=test-seid"); err != nil {
		t.Fatal(err)
	}
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests++
		if request.URL.Host != "webapi.115.com" || request.URL.Path != "/files/getid" {
			t.Fatalf("url=%s", request.URL.String())
		}
		if got := request.URL.Query().Get("path"); got != "/Flowpan" {
			t.Fatalf("path=%q", got)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"state":true,"id":"321"}`)),
			Request:    request,
		}, nil
	})
	if id, err := client.WebDirID(context.Background(), "/Flowpan"); err != nil || id != 321 {
		t.Fatalf("first WebDirID id=%d err=%v", id, err)
	}
	clone := client.WithAPIWaitTime(0)
	if id, err := clone.WebDirID(context.Background(), "/Flowpan"); err != nil || id != 321 {
		t.Fatalf("second WebDirID id=%d err=%v", id, err)
	}
	if requests != 1 {
		t.Fatalf("requests=%d, want 1", requests)
	}
}

func TestCookieStorageMutationClearsWebDirIDCache(t *testing.T) {
	getIDRequests := 0
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	if err := client.LoadCookieString("UID=12345; CID=test-cid; SEID=test-seid"); err != nil {
		t.Fatal(err)
	}
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/files/getid":
			getIDRequests++
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"id":"321"}`)),
				Request:    request,
			}, nil
		case "/files/move":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
				Request:    request,
			}, nil
		default:
			t.Fatalf("url=%s", request.URL.String())
			return nil, nil
		}
	})
	if _, err := client.WebDirID(context.Background(), "/Flowpan"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebMove(context.Background(), []int64{11}, 456); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebDirID(context.Background(), "/Flowpan"); err != nil {
		t.Fatal(err)
	}
	if getIDRequests != 2 {
		t.Fatalf("getIDRequests=%d, want 2", getIDRequests)
	}
}

func TestOpenListPageWithOptionsUsesOfficialFilters(t *testing.T) {
	asc := true
	stdir := true
	star := true
	cur := true
	showDir := false
	customOrder := 1
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodGet {
				t.Fatalf("method=%s", request.Method)
			}
			if request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/ufile/files" {
				t.Fatalf("url=%s", request.URL.String())
			}
			query := request.URL.Query()
			checks := map[string]string{
				"cid":          "321",
				"limit":        "50",
				"offset":       "5",
				"type":         "4",
				"suffix":       "mkv",
				"asc":          "1",
				"o":            "file_name",
				"custom_order": "1",
				"stdir":        "1",
				"star":         "1",
				"cur":          "1",
				"show_dir":     "0",
			}
			for key, want := range checks {
				if got := query.Get(key); got != want {
					t.Fatalf("%s=%q, want %q", key, got, want)
				}
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"count":1,"data":[{"fid":"11","cid":"321","n":"a.mkv","ism":"1"}]}`)),
				Request:    request,
			}, nil
		})},
	}
	page, err := client.OpenListPageWithOptions(context.Background(), "open-token", OpenListOptions{
		CID:         321,
		Offset:      5,
		Limit:       50,
		Type:        4,
		Suffix:      "mkv",
		Asc:         &asc,
		Order:       "file_name",
		CustomOrder: &customOrder,
		StdIR:       &stdir,
		Star:        &star,
		Cur:         &cur,
		ShowDir:     &showDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || !page.Items[0].Star {
		t.Fatalf("unexpected starred item: %+v", page.Items)
	}
}

func TestOpenSearchUsesOfficialWindowLimit(t *testing.T) {
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodGet {
				t.Fatalf("method=%s", request.Method)
			}
			if request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/ufile/search" {
				t.Fatalf("url=%s", request.URL.String())
			}
			query := request.URL.Query()
			for _, key := range []string{"aid", "show_dir"} {
				if query.Has(key) {
					t.Fatalf("unexpected query %s=%q", key, query.Get(key))
				}
			}
			if got := query.Get("cid"); got != "321" {
				t.Fatalf("cid=%q", got)
			}
			if got := query.Get("search_value"); got != "movie" {
				t.Fatalf("search_value=%q", got)
			}
			if got := query.Get("offset"); got != "9900" {
				t.Fatalf("offset=%q", got)
			}
			if got := query.Get("limit"); got != "100" {
				t.Fatalf("limit=%q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"count":0,"data":[]}`)),
				Request:    request,
			}, nil
		})},
	}
	page, err := client.OpenSearch(context.Background(), "open-token", 321, "movie", 9900, 500)
	if err != nil {
		t.Fatal(err)
	}
	if page.Offset != 9900 || page.Limit != 100 {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestOpenSearchWithOptionsAllowsFileLabelOnly(t *testing.T) {
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodGet {
				t.Fatalf("method=%s", request.Method)
			}
			if request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/ufile/search" {
				t.Fatalf("url=%s", request.URL.String())
			}
			query := request.URL.Query()
			checks := map[string]string{
				"cid":        "321",
				"limit":      "20",
				"offset":     "0",
				"file_label": "9",
				"gte_day":    "2026-08-01",
				"lte_day":    "2026-08-14",
				"fc":         "2",
				"type":       "4",
				"suffix":     "mp4",
			}
			for key, want := range checks {
				if got := query.Get(key); got != want {
					t.Fatalf("%s=%q, want %q", key, got, want)
				}
			}
			if query.Has("search_value") {
				t.Fatalf("unexpected search_value=%q", query.Get("search_value"))
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"count":0,"data":[]}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.OpenSearchWithOptions(context.Background(), "open-token", OpenSearchOptions{
		CID:       321,
		FileLabel: "9",
		GteDay:    "2026-08-01",
		LteDay:    "2026-08-14",
		FC:        2,
		Type:      4,
		Suffix:    "mp4",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenUserSpaceInfoUsesOpenAPIEndpoint(t *testing.T) {
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodGet {
				t.Fatalf("method=%s", request.Method)
			}
			if request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/user/info" {
				t.Fatalf("url=%s", request.URL.String())
			}
			if got := request.Header.Get("Authorization"); got != "Bearer open-token" {
				t.Fatalf("authorization=%q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"rt_space_info":{"all_use":{"size_format":"1GB"},"all_total":{"size_format":"2TB"}}}}`)),
				Request:    request,
			}, nil
		})},
	}

	resp, err := client.OpenUserSpaceInfo(context.Background(), "open-token")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := resp["data"]; !ok {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func openStorageMutationTestClient(t *testing.T, wantPath string, checkForm func(url.Values)) *Client {
	t.Helper()
	return &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.Method != http.MethodPost {
				t.Fatalf("method=%s", request.Method)
			}
			if request.URL.Host != "proapi.115.com" || request.URL.Path != wantPath {
				t.Fatalf("url=%s", request.URL.String())
			}
			if got := request.Header.Get("Authorization"); got != "Bearer open-token" {
				t.Fatalf("authorization=%q", got)
			}
			body, _ := io.ReadAll(request.Body)
			values, err := url.ParseQuery(string(body))
			if err != nil {
				t.Fatalf("form=%s err=%v", body, err)
			}
			checkForm(values)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true}`)),
				Request:    request,
			}, nil
		})},
	}
}
