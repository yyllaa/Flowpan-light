package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestWeComMenuDefinitionAndEventKeys(t *testing.T) {
	body := jsonCompact(wecomMenuDefinition())
	for _, want := range []string{
		`"name":"运行"`,
		`"key":"flowpan_status"`,
		`"key":"flowpan_incremental"`,
		`"key":"flowpan_full_sync"`,
		`"key":"flowpan_recycle_clean"`,
		`"key":"flowpan_115_checkin"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("menu definition missing %q: %s", want, body)
		}
	}
	cases := map[string]string{
		"flowpan_status":        "状态",
		"flowpan_incremental":   "增量同步",
		"flowpan_full_sync":     "全量同步",
		"flowpan_recycle_clean": interactionRecyclePreviewCommand,
		"unknown":               "",
	}
	for eventKey, want := range cases {
		if got := wecomMenuCommand(eventKey); got != want {
			t.Fatalf("menu command %q = %q, want %q", eventKey, got, want)
		}
	}
}

func TestWeComMenuReadyRequiresCompleteCallbackConfiguration(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{
		InteractionWeComEnabled:        true,
		InteractionWeComCorpID:         "corp",
		InteractionWeComAgentID:        "100",
		InteractionWeComSecret:         "secret",
		InteractionWeComToken:          "token",
		InteractionWeComEncodingAESKey: "aes-key",
		InteractionCallbackBaseURL:     "https://flowpan.example.com",
	}}
	if !flowpan.WeComMenuReady() {
		t.Fatal("complete WeCom configuration should be menu-ready")
	}
	flowpan.config.InteractionCallbackBaseURL = ""
	if flowpan.WeComMenuReady() {
		t.Fatal("missing callback URL should not be menu-ready")
	}
}

func TestSyncWeComMenuPostsDefinition(t *testing.T) {
	const cacheKey = "menu-corp\x00menu-secret"
	wecomTokenCacheMu.Lock()
	wecomTokenCache[cacheKey] = wecomTokenCacheEntry{Token: "menu-token", ExpiresAt: time.Now().Add(time.Hour)}
	wecomTokenCacheMu.Unlock()
	defer func() {
		wecomTokenCacheMu.Lock()
		delete(wecomTokenCache, cacheKey)
		wecomTokenCacheMu.Unlock()
	}()

	oldHTTP := interactionHTTP
	defer func() { interactionHTTP = oldHTTP }()
	var gotMethod, gotPath, gotQuery, gotBody string
	interactionHTTP = &http.Client{Transport: wecomRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
		gotMethod = request.Method
		gotPath = request.URL.Path
		gotQuery = request.URL.Query().Get("agentid")
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		gotBody = string(body)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"errcode":0,"errmsg":"ok"}`)),
		}, nil
	})}

	flowpan := &Flowpan{config: core.Config{
		InteractionWeComEnabled:        true,
		InteractionWeComCorpID:         "menu-corp",
		InteractionWeComAgentID:        "100",
		InteractionWeComSecret:         "menu-secret",
		InteractionWeComToken:          "callback-token",
		InteractionWeComEncodingAESKey: "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
		InteractionCallbackBaseURL:     "https://flowpan.example.com",
	}}
	if err := flowpan.SyncWeComMenu(context.Background()); err != nil {
		t.Fatalf("sync wecom menu: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/cgi-bin/menu/create" {
		t.Fatalf("menu request = %s %s", gotMethod, gotPath)
	}
	if gotQuery != "100" {
		t.Fatalf("menu agentid = %q, want 100", gotQuery)
	}
	if !strings.Contains(gotBody, `"key":"flowpan_status"`) {
		t.Fatalf("menu request missing status key: %s", gotBody)
	}
}

type wecomRoundTripperFunc func(*http.Request) (*http.Response, error)

func (f wecomRoundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestSanitizeWeComHTTPErrorRedactsQueryValues(t *testing.T) {
	err := sanitizeWeComHTTPError(&url.Error{
		Op:  "Get",
		URL: "https://qyapi.weixin.qq.com/cgi-bin/gettoken?corpid=corp-id&corpsecret=secret-value&access_token=token-value",
		Err: context.DeadlineExceeded,
	})
	text := err.Error()
	for _, leaked := range []string{"corp-id", "secret-value", "token-value"} {
		if strings.Contains(text, leaked) {
			t.Fatalf("sanitized error leaked %q: %s", leaked, text)
		}
	}
	if !strings.Contains(text, "/cgi-bin/gettoken") {
		t.Fatalf("sanitized error lost endpoint context: %s", text)
	}
}

func TestSendWeComNotifyUsesHostedNewsThumbnail(t *testing.T) {
	const cacheKey = "corp\x00secret"
	wecomTokenCacheMu.Lock()
	wecomTokenCache[cacheKey] = wecomTokenCacheEntry{Token: "token", ExpiresAt: time.Now().Add(time.Hour)}
	wecomTokenCacheMu.Unlock()
	defer func() {
		wecomTokenCacheMu.Lock()
		delete(wecomTokenCache, cacheKey)
		wecomTokenCacheMu.Unlock()
	}()

	oldHTTP := interactionHTTP
	var requestBodies []string
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xd9})
	}))
	defer imageServer.Close()
	interactionHTTP = &http.Client{Transport: wecomRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/cgi-bin/media/uploadimg":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"errcode":0,"errmsg":"ok","url":"https://wecom.example/cover.jpg"}`)),
			}, nil
		case "/cgi-bin/message/send":
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			requestBodies = append(requestBodies, string(body))
		default:
			t.Fatalf("unexpected WeCom request: %s", request.URL.String())
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"errcode":0,"errmsg":"ok"}`)),
		}, nil
	})}
	defer func() { interactionHTTP = oldHTTP }()

	flowpan := &Flowpan{config: core.Config{
		InteractionWeComCorpID:     "corp",
		InteractionWeComSecret:     "secret",
		InteractionWeComAgentID:    "100",
		InteractionWeComNotifyTo:   "user",
		InteractionWeComEnabled:    true,
		InteractionNotifyEmbyAdded: true,
	}}
	event := InteractionNotifyEvent{
		Type:     "emby_added",
		Title:    "入库完成",
		Status:   "成功",
		Message:  "媒体：测试影片",
		ImageURL: imageServer.URL + "/cover.jpg",
		LinkURL:  "https://flowpan.example/detail",
	}

	if err := flowpan.sendWeComNotifyTo(context.Background(), "user", event); err != nil {
		t.Fatalf("send WeCom notify: %v", err)
	}
	if len(requestBodies) != 1 {
		t.Fatalf("WeCom send requests = %d, want 1", len(requestBodies))
	}
	body := requestBodies[0]
	for _, want := range []string{
		`"msgtype":"news"`,
		`"picurl":"https://wecom.example/cover.jpg"`,
		`"url":"https://flowpan.example/detail"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("request body missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, imageServer.URL) {
		t.Fatalf("request body should not expose the internal image URL: %s", body)
	}
}

func TestSendWeComNotifyFallsBackToMPNewsThumbnail(t *testing.T) {
	const cacheKey = "corp-fallback\x00secret"
	wecomTokenCacheMu.Lock()
	wecomTokenCache[cacheKey] = wecomTokenCacheEntry{Token: "token", ExpiresAt: time.Now().Add(time.Hour)}
	wecomTokenCacheMu.Unlock()
	defer func() {
		wecomTokenCacheMu.Lock()
		delete(wecomTokenCache, cacheKey)
		wecomTokenCacheMu.Unlock()
	}()

	resetNotifyImageCacheForTest()
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xd9})
	}))
	defer imageServer.Close()

	oldHTTP := interactionHTTP
	var requestBodies []string
	interactionHTTP = &http.Client{Transport: wecomRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/cgi-bin/media/uploadimg":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"errcode":400,"errmsg":"upload failed"}`)),
			}, nil
		case "/cgi-bin/media/upload":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"errcode":0,"errmsg":"ok","media_id":"thumb-1"}`)),
			}, nil
		case "/cgi-bin/message/send":
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			requestBodies = append(requestBodies, string(body))
		default:
			t.Fatalf("unexpected WeCom request: %s", request.URL.String())
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"errcode":0,"errmsg":"ok"}`)),
		}, nil
	})}
	defer func() { interactionHTTP = oldHTTP }()

	flowpan := &Flowpan{config: core.Config{
		InteractionWeComCorpID:   "corp-fallback",
		InteractionWeComSecret:   "secret",
		InteractionWeComAgentID:  "100",
		InteractionWeComNotifyTo: "user",
	}}
	event := InteractionNotifyEvent{
		Title:    "入库完成",
		Status:   "成功",
		Message:  "媒体：测试影片",
		ImageURL: imageServer.URL + "/cover.jpg",
		LinkURL:  "https://flowpan.example/detail",
	}

	if err := flowpan.sendWeComNotifyTo(context.Background(), "user", event); err != nil {
		t.Fatalf("send WeCom notify: %v", err)
	}
	if len(requestBodies) != 1 {
		t.Fatalf("WeCom send requests = %d, want 1", len(requestBodies))
	}
	body := requestBodies[0]
	for _, want := range []string{
		`"msgtype":"mpnews"`,
		`"thumb_media_id":"thumb-1"`,
		`"content_source_url":"https://flowpan.example/detail"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("request body missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, imageServer.URL) {
		t.Fatalf("fallback should not expose the internal image URL: %s", body)
	}
}

func TestSendWeComHostedNewsUsesInternalFetchURL(t *testing.T) {
	const cacheKey = "corp-fetch\x00secret"
	wecomTokenCacheMu.Lock()
	wecomTokenCache[cacheKey] = wecomTokenCacheEntry{Token: "token", ExpiresAt: time.Now().Add(time.Hour)}
	wecomTokenCacheMu.Unlock()
	defer func() {
		wecomTokenCacheMu.Lock()
		delete(wecomTokenCache, cacheKey)
		wecomTokenCacheMu.Unlock()
	}()

	resetNotifyImageCacheForTest()
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xd9})
	}))
	defer imageServer.Close()

	oldHTTP := interactionHTTP
	var requestBodies []string
	interactionHTTP = &http.Client{Transport: wecomRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/cgi-bin/media/uploadimg":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"errcode":0,"errmsg":"ok","url":"https://wecom.example/cover.jpg"}`)),
			}, nil
		case "/cgi-bin/message/send":
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			requestBodies = append(requestBodies, string(body))
		default:
			t.Fatalf("unexpected WeCom request: %s", request.URL.String())
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"errcode":0,"errmsg":"ok"}`)),
		}, nil
	})}
	defer func() { interactionHTTP = oldHTTP }()

	event := InteractionNotifyEvent{
		Title:         "入库完成",
		Status:        "成功",
		Message:       "媒体：测试影片",
		ImageURL:      "https://flowpan.example.com/api/dashboard/emby/images/test/Best",
		ImageFetchURL: imageServer.URL + "/cover.jpg",
		LinkURL:       "https://flowpan.example/detail",
	}
	flowpan := &Flowpan{config: core.Config{
		InteractionWeComCorpID:   "corp-fetch",
		InteractionWeComSecret:   "secret",
		InteractionWeComAgentID:  "100",
		InteractionWeComNotifyTo: "user",
	}}
	if err := flowpan.sendWeComNotifyTo(context.Background(), "user", event); err != nil {
		t.Fatalf("send WeCom notify: %v", err)
	}
	if len(requestBodies) != 1 || strings.Contains(requestBodies[0], event.ImageFetchURL) || strings.Contains(requestBodies[0], event.ImageURL) {
		t.Fatalf("internal or public source URL leaked in WeCom card: %v", requestBodies)
	}
}
