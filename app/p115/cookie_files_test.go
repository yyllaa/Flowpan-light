package p115

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func boolPtr(value bool) *bool {
	return &value
}

func TestWebStoragePagePreservesCookieModificationTime(t *testing.T) {
	page := normalizeWebStoragePage(map[string]any{"count": 2, "data": []any{
		map[string]any{"fid": "123", "cid": "9", "n": "file.txt", "te": "1793170256", "tu": "1793179999"},
		map[string]any{"cid": "124", "pid": "9", "n": "folder", "te": "1793169929"},
	}}, 0, 50)
	if len(page.Items) != 2 || page.Items[0].UpdateTime != 1793170256 || page.Items[1].UpdateTime != 1793169929 {
		t.Fatalf("Cookie modification timestamps lost: %+v", page.Items)
	}
	entry := normalizeRawEntry(map[string]any{"fid": "125", "cid": "9", "n": "open.txt", "user_utime": "1793170257"})
	if entry.UpdateTime != 1793170257 {
		t.Fatalf("named update timestamp lost: %+v", entry)
	}
}

func intPtr(value int) *int {
	return &value
}

func TestWebSearchUsesCookieEndpointAndFilters(t *testing.T) {
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "webapi.115.com" || request.URL.Path != "/files/search" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			query := request.URL.Query()
			if got := query.Get("search_value"); got != "盗墓笔记" {
				t.Fatalf("search_value=%q", got)
			}
			if got := query.Get("suffix"); got != "mkv" {
				t.Fatalf("suffix=%q", got)
			}
			if got := query.Get("type"); got != "4" {
				t.Fatalf("type=%q", got)
			}
			if got := query.Get("show_dir"); got != "0" {
				t.Fatalf("show_dir=%q", got)
			}
			return jsonResponse(request, `{"state":true,"count":1,"data":[{"fid":"101","cid":"9","n":"盗墓笔记.mkv","sha":"abc","s":"123"}]}`), nil
		})},
	}
	page, err := client.WebSearch(context.Background(), WebSearchOptions{
		Keyword: "盗墓笔记",
		Suffix:  "mkv",
		Type:    4,
		ShowDir: boolPtr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != 101 || page.Items[0].Name != "盗墓笔记.mkv" {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestWebListPageWithOptionsUsesCookieFilters(t *testing.T) {
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "webapi.115.com" || request.URL.Path != "/files" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			query := request.URL.Query()
			checkQuery(t, query, "cid", "88")
			checkQuery(t, query, "o", "user_utime")
			checkQuery(t, query, "asc", "0")
			checkQuery(t, query, "fc_mix", "1")
			checkQuery(t, query, "custom_order", "2")
			checkQuery(t, query, "limit", "20")
			checkQuery(t, query, "offset", "40")
			return jsonResponse(request, `{"state":true,"count":1,"data":{"list":[{"cid":"99","pid":"88","n":"子目录"}]}}`), nil
		})},
	}
	page, err := client.WebListPageWithOptions(context.Background(), WebListOptions{
		CID:    88,
		Limit:  20,
		Offset: 40,
		Order:  "user_utime",
		Asc:    boolPtr(false),
		FCMix:  boolPtr(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Items) != 1 || !page.Items[0].IsDir || page.Items[0].ID != 99 {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestWebCopyAndStarUseP115ClientParameters(t *testing.T) {
	var paths []string
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			paths = append(paths, request.URL.Path)
			values := parseForm(t, request)
			switch request.URL.Path {
			case "/files/copy":
				checkQuery(t, values, "fid[0]", "101")
				checkQuery(t, values, "fid[1]", "102")
				checkQuery(t, values, "pid", "88")
			case "/files/star":
				checkQuery(t, values, "file_id", "101,102")
				checkQuery(t, values, "star", "1")
			default:
				t.Fatalf("unexpected path: %s", request.URL.Path)
			}
			return jsonResponse(request, `{"state":true}`), nil
		})},
	}
	if _, err := client.WebCopy(context.Background(), []int64{101, 102}, 88); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebStarSet(context.Background(), []int64{101, 102}, true); err != nil {
		t.Fatal(err)
	}
	wantPaths := []string{"/files/copy", "/files/star"}
	if strings.Join(paths, ",") != strings.Join(wantPaths, ",") {
		t.Fatalf("paths=%v want=%v", paths, wantPaths)
	}
}

func TestWebShareManagementUsesWebAPI(t *testing.T) {
	var paths []string
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			paths = append(paths, request.URL.Path)
			switch request.URL.Path {
			case "/share/send":
				values := parseForm(t, request)
				checkQuery(t, values, "file_ids", "101,102")
				checkQuery(t, values, "ignore_warn", "1")
				checkQuery(t, values, "is_asc", "1")
				checkQuery(t, values, "order", "file_name")
			case "/share/shareinfo":
				checkQuery(t, request.URL.Query(), "share_code", "abc")
			case "/share/updateshare":
				values := parseForm(t, request)
				checkQuery(t, values, "share_code", "abc")
				checkQuery(t, values, "share_duration", "-1")
				checkQuery(t, values, "action", "cancel")
			case "/share/activeshare":
				checkQuery(t, parseForm(t, request), "share_code", "abc")
			default:
				t.Fatalf("unexpected path: %s", request.URL.Path)
			}
			return jsonResponse(request, `{"state":true}`), nil
		})},
	}
	if _, err := client.WebShareSend(context.Background(), WebShareSendOptions{FileIDs: []int64{101, 102}}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebShareInfo(context.Background(), "abc"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebShareUpdate(context.Background(), WebShareUpdateOptions{ShareCode: "abc", ShareDuration: intPtr(-1), Action: "cancel"}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebShareActive(context.Background(), "abc"); err != nil {
		t.Fatal(err)
	}
	wantPaths := []string{"/share/send", "/share/shareinfo", "/share/updateshare", "/share/activeshare"}
	if strings.Join(paths, ",") != strings.Join(wantPaths, ",") {
		t.Fatalf("paths=%v want=%v", paths, wantPaths)
	}
}

func TestWebVideoAndMusicEndpoints(t *testing.T) {
	var paths []string
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			paths = append(paths, request.URL.Path)
			switch request.URL.Path {
			case "/files/video":
				checkQuery(t, request.URL.Query(), "pickcode", "pc")
			case "/files/is_transcoded":
				checkQuery(t, parseForm(t, request), "pick_code", "pc")
			case "/movies/subtitle":
				checkQuery(t, request.URL.Query(), "pickcode", "pc")
			case "/movies/user_subtitle":
				values := parseForm(t, request)
				checkQuery(t, values, "pick_code", "pc")
				checkQuery(t, values, "sid", "s1")
				checkQuery(t, values, "action", "set")
			case "/movies/batch_push":
				checkQuery(t, parseForm(t, request), "file_ids", "101")
			case "/files/music_list":
				checkQuery(t, request.URL.Query(), "topic_id", "2")
				checkQuery(t, request.URL.Query(), "limit", "1150")
			case "/files/music_topic_fond":
				values := parseForm(t, request)
				checkQuery(t, values, "topic_id", "2")
				checkQuery(t, values, "fond", "1")
			default:
				t.Fatalf("unexpected path: %s", request.URL.Path)
			}
			return jsonResponse(request, `{"state":true}`), nil
		})},
	}
	if _, err := client.WebVideoInfo(context.Background(), "pc"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebVideoTranscoded(context.Background(), "pc"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebVideoSubtitle(context.Background(), "pc"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebVideoUserSubtitle(context.Background(), map[string]any{"pick_code": "pc", "sid": "s1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebVideoBatchPush(context.Background(), []int64{101}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebMusicList(context.Background(), map[string]any{"topic_id": 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebMusicTopicFond(context.Background(), 2, true); err != nil {
		t.Fatal(err)
	}
	wantPaths := []string{"/files/video", "/files/is_transcoded", "/movies/subtitle", "/movies/user_subtitle", "/movies/batch_push", "/files/music_list", "/files/music_topic_fond"}
	if strings.Join(paths, ",") != strings.Join(wantPaths, ",") {
		t.Fatalf("paths=%v want=%v", paths, wantPaths)
	}
}

func TestWebVideoHistoryEndpoints(t *testing.T) {
	type seenRequest struct {
		method string
		values url.Values
	}
	var seen []seenRequest
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "webapi.115.com" || request.URL.Path != "/files/history" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			values := request.URL.Query()
			if request.Method == http.MethodPost {
				values = parseForm(t, request)
			}
			seen = append(seen, seenRequest{method: request.Method, values: values})
			return jsonResponse(request, `{"state":true}`), nil
		})},
	}
	if _, err := client.WebVideoHistory(context.Background(), " pc-1 "); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WebVideoSaveHistory(context.Background(), map[string]any{
		"pick_code": " pc-1 ",
		"time":      12,
		"watch_end": 1,
	}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 {
		t.Fatalf("requests=%d, want 2", len(seen))
	}
	if seen[0].method != http.MethodGet ||
		seen[0].values.Get("pick_code") != "pc-1" ||
		seen[0].values.Get("category") != "1" ||
		seen[0].values.Get("fetch") != "one" {
		t.Fatalf("unexpected history GET: %+v", seen[0])
	}
	if seen[1].method != http.MethodPost ||
		seen[1].values.Get("pick_code") != "pc-1" ||
		seen[1].values.Get("category") != "1" ||
		seen[1].values.Get("op") != "update" ||
		seen[1].values.Get("time") != "12" ||
		seen[1].values.Get("watch_end") != "1" {
		t.Fatalf("unexpected history POST: %+v", seen[1])
	}
}

func parseForm(t *testing.T, request *http.Request) url.Values {
	t.Helper()
	body, err := io.ReadAll(request.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	values, err := url.ParseQuery(string(body))
	if err != nil {
		t.Fatalf("parse request body: %v", err)
	}
	return values
}

func checkQuery(t *testing.T, values url.Values, key string, want string) {
	t.Helper()
	if got := values.Get(key); got != want {
		t.Fatalf("%s=%q want %q (all=%s)", key, got, want, values.Encode())
	}
}

func jsonResponse(request *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    request,
	}
}
