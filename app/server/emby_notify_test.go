package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestParseEmbyNotifyPlayback(t *testing.T) {
	event, raw, err := parseEmbyNotify([]byte(`{
		"Event": "playback.start",
		"Item": {"Name": "第 1 集", "SeriesName": "测试剧"},
		"User": {"Name": "alice"},
		"Session": {"Client": "Infuse"}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if raw != "playback.start" || event.Type != "emby_playback" {
		t.Fatalf("unexpected event: raw=%s event=%+v", raw, event)
	}
	if event.Status != "开始" {
		t.Fatalf("want playback start status, got %+v", event)
	}
	if event.Message == "" || event.Key == "" {
		t.Fatalf("expected message and key, got %+v", event)
	}
}

func TestParseEmbyNotifyPlaybackStates(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		status string
	}{
		{name: "pause", body: `{"Event":"playback.pause","ItemName":"电影","UserName":"alice"}`, status: "暂停"},
		{name: "resume", body: `{"Event":"PlaybackUnpause","ItemName":"电影","UserName":"alice"}`, status: "恢复"},
		{name: "stop", body: `{"NotificationType":"PlaybackStopped","ItemName":"电影","UserName":"alice"}`, status: "停止"},
	}
	keys := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			event, _, err := parseEmbyNotify([]byte(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if event.Type != "emby_playback" || event.Status != tc.status {
				t.Fatalf("want playback %s got %+v", tc.status, event)
			}
			if keys[event.Key] {
				t.Fatalf("playback state should be part of dedup key: %+v", event)
			}
			keys[event.Key] = true
		})
	}
}

func TestParseEmbyNotifySkipsPlaybackProgress(t *testing.T) {
	if _, _, err := parseEmbyNotify([]byte(`{"Event":"playback.progress","ItemName":"电影"}`)); !errors.Is(err, errEmbyNotifyIgnored) {
		t.Fatal("playback progress should be ignored to avoid noisy notifications")
	}
}

func TestParseEmbyNotifySystemTest(t *testing.T) {
	event, raw, err := parseEmbyNotify([]byte(`{
		"Title":"Test Notification",
		"Description":"Test Notification Description",
		"Event":"system.notificationtest"
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if raw != "system.notificationtest" {
		t.Fatalf("raw=%q", raw)
	}
	if event.Type != "emby_test" || event.Status != "测试" || event.Title != "Emby 通知测试" {
		t.Fatalf("unexpected event: %#v", event)
	}
	if !strings.Contains(event.Message, "Test Notification Description") {
		t.Fatalf("missing description: %s", event.Message)
	}
}

func TestParseEmbyNotifyLibraryEvents(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "added", body: `{"NotificationType":"ItemAdded","ItemName":"新电影"}`, want: "emby_added"},
		{name: "deleted", body: `{"NotificationType":"ItemDeleted","ItemName":"旧电影"}`, want: "emby_deleted"},
		{name: "login", body: `{"Event":"UserLogin","UserName":"alice","DeviceName":"Chrome"}`, want: "emby_login"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			event, _, err := parseEmbyNotify([]byte(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if event.Type != tc.want {
				t.Fatalf("want %s got %+v", tc.want, event)
			}
		})
	}
}

func TestParseEmbyNotifyBuildsRichEvent(t *testing.T) {
	event, _, err := parseEmbyNotify([]byte(`{
		"NotificationType":"ItemAdded",
		"Item":{"Id":"abc 1","Name":"火遮眼","Overview":"剧情简介"}
	}`), "http://127.0.0.1:8099", "notify-secret")
	if err != nil {
		t.Fatal(err)
	}
	if event.Title != "火遮眼" || event.Status != "入库成功" {
		t.Fatalf("unexpected title: %+v", event)
	}
	if event.ImageURL == "" || event.Message == "" {
		t.Fatalf("expected rich event fields: %+v", event)
	}
	if !strings.Contains(event.ImageURL, "/Best?") || !strings.Contains(event.ImageURL, "token=notify-secret") {
		t.Fatalf("unexpected image URL: %s", event.ImageURL)
	}
}

func TestParseEmbyNotifyUsesSeparatePublicAndFetchImageURLs(t *testing.T) {
	event, _, err := parseEmbyNotifyWithImageBases([]byte(`{
		"NotificationType":"ItemAdded",
		"Item":{"Id":"abc 1","Name":"火遮眼"}
	}`), "https://flowpan.example.com", "http://192.168.9.16:8088", "notify-secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(event.ImageURL, "https://flowpan.example.com/api/dashboard/emby/images/") {
		t.Fatalf("public image URL = %q", event.ImageURL)
	}
	if !strings.HasPrefix(event.ImageFetchURL, "http://192.168.9.16:8088/api/dashboard/emby/images/") {
		t.Fatalf("fetch image URL = %q", event.ImageFetchURL)
	}
	if !strings.Contains(event.ImageURL, "token=notify-secret") || !strings.Contains(event.ImageFetchURL, "token=notify-secret") {
		t.Fatalf("expected notify token in image URLs: %+v", event)
	}
}

func TestEmbyNotifyRemoteImagePrefersTMDBBackdrop(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Items/item-1/RemoteImages" {
			t.Fatalf("unexpected request path: %s", r.URL.Path)
		}
		if r.Header.Get("X-Emby-Token") != "emby-key" {
			t.Fatalf("missing Emby API key: %q", r.Header.Get("X-Emby-Token"))
		}
		_, _ = w.Write([]byte(`{"Images":[
			{"ProviderName":"TheMovieDb","Type":"Primary","Url":"https://image.tmdb.org/primary.jpg"},
			{"ProviderName":"TheMovieDb","Type":"Backdrop","Url":"https://image.tmdb.org/backdrop.jpg"}
		]}`))
	}))
	defer upstream.Close()

	event := embyNotifyWithRemoteImage(context.Background(), core.Config{
		EmbyEnabled:   true,
		EmbyTargetURL: upstream.URL,
		EmbyAPIKey:    "emby-key",
	}, embyNotifyEvent{ItemID: "item-1", ImageURL: "https://flowpan.example/image", ImageFetchURL: "http://127.0.0.1/image"})
	if event.ImageURL != "https://image.tmdb.org/backdrop.jpg" {
		t.Fatalf("image URL = %q", event.ImageURL)
	}
	if event.ImageFetchURL != "http://127.0.0.1/image" {
		t.Fatalf("fetch image URL changed: %q", event.ImageFetchURL)
	}
}

func TestEmbyNotifyRemoteImageFallsBackWhenUnavailable(t *testing.T) {
	event := embyNotifyWithRemoteImage(context.Background(), core.Config{
		EmbyEnabled:   true,
		EmbyTargetURL: "http://127.0.0.1:1",
		EmbyAPIKey:    "emby-key",
	}, embyNotifyEvent{ItemID: "item-1", ImageURL: "https://flowpan.example/image"})
	if event.ImageURL != "https://flowpan.example/image" {
		t.Fatalf("image URL = %q", event.ImageURL)
	}
}

func TestEmbyNotifyInteractionKeepsFlowpanLinkWhenImageIsRemote(t *testing.T) {
	event := embyNotifyInteraction(embyNotifyEvent{
		Type:          "emby_added",
		Title:         "入库成功",
		Status:        "成功",
		Message:       "测试媒体",
		ImageURL:      "https://image.tmdb.org/backdrop.jpg",
		ImageFetchURL: "http://127.0.0.1/image",
	}, "https://flowpan.example/api/dashboard/emby/images/item-1/Best")
	if event.ImageURL != "https://image.tmdb.org/backdrop.jpg" {
		t.Fatalf("image URL = %q", event.ImageURL)
	}
	if event.ImageFetchURL != "http://127.0.0.1/image" {
		t.Fatalf("fetch image URL = %q", event.ImageFetchURL)
	}
	if event.LinkURL != "https://flowpan.example/api/dashboard/emby/images/item-1/Best" {
		t.Fatalf("link URL = %q", event.LinkURL)
	}
}

func TestParseEmbyNotifyEpisodeBatchFields(t *testing.T) {
	event, _, err := parseEmbyNotify([]byte(`{
		"NotificationType":"ItemAdded",
		"Item":{"Id":"e1","Name":"第 1 集","Type":"Episode","SeriesName":"测试剧","ParentIndexNumber":1,"IndexNumber":3}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if event.ItemID != "e1" || event.ItemType != "Episode" || event.Series != "测试剧" || event.Season != 1 || event.Episode != 3 {
		t.Fatalf("unexpected episode fields: %+v", event)
	}
	if key := embyNotifyBatchKey(event); key == "" {
		t.Fatalf("expected episode library event to be batchable: %+v", event)
	}
}

func TestEmbyNotifyBatchEventCollapsesSeasonEpisodes(t *testing.T) {
	batch := &embyNotifyBatch{
		Type:          "emby_added",
		Status:        "入库成功",
		Series:        "测试剧",
		Season:        1,
		ImageURL:      "http://image",
		ImageFetchURL: "http://fetch-image",
		Items: []embyNotifyEvent{
			{Type: "emby_added", Title: "测试剧 - 第 1 集", Status: "入库成功", ItemType: "Episode", Series: "测试剧", Season: 1, Episode: 1},
			{Type: "emby_added", Title: "测试剧 - 第 2 集", Status: "入库成功", ItemType: "Episode", Series: "测试剧", Season: 1, Episode: 2},
		},
	}
	event := embyNotifyBatchEvent(batch)
	if event.Title != "测试剧 S01" || event.Type != "emby_added" || event.Status != "入库成功" {
		t.Fatalf("unexpected batch event: %+v", event)
	}
	if !strings.Contains(event.Message, "集数：2 集") || !strings.Contains(event.Message, "明细：S01E01-S01E02") {
		t.Fatalf("unexpected batch message: %s", event.Message)
	}
	if event.ImageURL != "http://image" {
		t.Fatalf("unexpected image url: %s", event.ImageURL)
	}
	if event.ImageFetchURL != "http://fetch-image" {
		t.Fatalf("unexpected fetch image url: %s", event.ImageFetchURL)
	}
}

func TestEmbyNotifyBatchEpisodeRanges(t *testing.T) {
	items := make([]embyNotifyEvent, 0, 40)
	for i := 1; i <= 40; i++ {
		items = append(items, embyNotifyEvent{ItemType: "Episode", Season: 1, Episode: i})
	}
	if got := embyNotifyBatchDetail(items); got != "S01E01-S01E40" {
		t.Fatalf("unexpected full range: %s", got)
	}
	items = nil
	for i := 2; i <= 40; i++ {
		if i == 35 {
			continue
		}
		items = append(items, embyNotifyEvent{ItemType: "Episode", Season: 1, Episode: i})
	}
	if got := embyNotifyBatchDetail(items); got != "S01E02-S01E34、S01E36-S01E40" {
		t.Fatalf("unexpected gap range: %s", got)
	}
}

func TestEmbyNotifyBatchDelayUsesQuietWindow(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.Local)
	batch := &embyNotifyBatch{StartedAt: now.Add(-10 * time.Second)}
	if got := embyNotifyBatchDelay(batch, now); got != embyNotifyBatchQuietWindow {
		t.Fatalf("delay = %s, want quiet window %s", got, embyNotifyBatchQuietWindow)
	}
}

func TestEmbyNotifyBatchDelayHonorsMaxWait(t *testing.T) {
	startedAt := time.Date(2026, 8, 16, 10, 0, 0, 0, time.Local)
	now := startedAt.Add(29 * time.Minute)
	batch := &embyNotifyBatch{StartedAt: startedAt}
	if got := embyNotifyBatchDelay(batch, now); got != time.Minute {
		t.Fatalf("delay = %s, want remaining max wait 1m", got)
	}
	now = startedAt.Add(31 * time.Minute)
	if got := embyNotifyBatchDelay(batch, now); got > 0 {
		t.Fatalf("delay after max wait = %s, want non-positive", got)
	}
}

func TestEmbyNotifyTokenOK(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/emby/notify?token=abc", nil)
	if !embyNotifyTokenOK(req, "abc") {
		t.Fatal("query token should pass")
	}
	if embyNotifyTokenOK(req, "def") {
		t.Fatal("wrong token should fail")
	}
	req = httptest.NewRequest("POST", "/api/emby/notify", nil)
	req.Header.Set("Authorization", "Bearer secret")
	if !embyNotifyTokenOK(req, "secret") {
		t.Fatal("bearer token should pass")
	}
	if embyNotifyTokenOK(req, "") {
		t.Fatal("empty configured token should fail closed")
	}
}
