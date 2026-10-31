package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestDashboardRefreshesEmbyOnlyWhenRequested(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard", nil)
	if dashboardRefreshesEmby(req) {
		t.Fatal("dashboard should not force-refresh emby by default")
	}
	req = httptest.NewRequest(http.MethodGet, "/api/dashboard?refresh_emby=1", nil)
	if !dashboardRefreshesEmby(req) {
		t.Fatal("refresh_emby=1 should force-refresh emby")
	}
}

func TestCachedDashboardEmbyReturnsCachedValueBeforeTTL(t *testing.T) {
	s := &server{
		dashboardEmbyCache: dashboardEmbyStats{
			Enabled:  true,
			Ready:    true,
			UserName: "cached",
			RecentlyAdded: []dashboardEmbyItem{
				{ID: "a1", Name: "added"},
			},
		},
		dashboardEmbyCachedAt: time.Now().Add(-time.Minute),
	}
	got := s.cachedDashboardEmby(context.Background(), false)
	if got.UserName != "cached" || len(got.RecentlyAdded) != 1 {
		t.Fatalf("expected cached dashboard emby, got %+v", got)
	}
}

func TestDashboardEmbyErrorCacheUsesShortTTL(t *testing.T) {
	cachedAt := time.Now().Add(-time.Minute)
	if !dashboardEmbyCacheFresh(dashboardEmbyStats{Ready: true}, cachedAt) {
		t.Fatal("healthy Emby cache should still be fresh")
	}
	if dashboardEmbyCacheFresh(dashboardEmbyStats{Error: "temporary failure"}, cachedAt) {
		t.Fatal("failed Emby cache should expire quickly")
	}
}

func TestCachedDashboardEmbySurvivesCanceledRequestContext(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/Users":
			_, _ = w.Write([]byte(`[{"Id":"u1","Name":"Owner","Policy":{"IsDisabled":false}}]`))
		case "/Sessions", "/Users/u1/Items/Latest":
			_, _ = w.Write([]byte(`[]`))
		case "/Users/u1/Items", "/Items/Counts", "/Users/u1/Views", "/System/ActivityLog/Entries":
			_, _ = w.Write([]byte(`{"Items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(paths, core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmRequestInterval: 1.5,
		EmbyEnabled:         true,
		EmbyTargetURL:       upstream.URL,
		EmbyAPIKey:          "test-key",
	}); err != nil {
		t.Fatal(err)
	}

	parent, cancel := context.WithCancel(context.Background())
	cancel()
	stats := (&server{paths: paths}).cachedDashboardEmby(parent, true)
	if !stats.Ready || stats.Error != "" || stats.UserID != "u1" {
		t.Fatalf("canceled request poisoned Emby refresh: %+v", stats)
	}
}

func TestFetchDashboardEmbyUsesRecentEndpoints(t *testing.T) {
	var usersCalled, sessionsCalled, watchedCalled, latestCalled, countsCalled, viewsCalled, collectionsCalled, activityCalled bool
	recentDate := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "test-key" {
			t.Fatalf("missing emby token for %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/Users":
			usersCalled = true
			_, _ = w.Write([]byte(`[{"Id":"u1","Name":"Owner","Policy":{"IsDisabled":false}}]`))
		case "/Users/u1/Items/Latest":
			latestCalled = true
			if r.URL.Query().Get("Limit") != "16" {
				t.Fatalf("unexpected latest limit: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`[{"Id":"a1","Name":"Movie","Type":"Movie","ProductionYear":2026,"DateCreated":"` + recentDate + `","ImageTags":{"Primary":"tag-a1"}}]`))
		case "/Sessions":
			sessionsCalled = true
			_, _ = w.Write([]byte(`[{"NowPlayingItem":{"Id":"n1","Name":"Playing","Type":"Movie","ProductionYear":2025,"RunTimeTicks":1000,"ImageTags":{"Primary":"tag-n1"}},"PlayState":{"PositionTicks":250,"IsPaused":false}}]`))
		case "/Items":
			watchedCalled = true
			if r.URL.Query().Get("Ids") != "w1" {
				t.Fatalf("unexpected watched item query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"Items":[{"Id":"w1","Name":"Watched","Type":"Movie","ProductionYear":2024,"ImageTags":{"Primary":"tag-w1"}}]}`))
		case "/Items/Counts":
			countsCalled = true
			if r.URL.Query().Get("UserId") != "u1" {
				t.Fatalf("unexpected counts query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"MovieCount":50,"SeriesCount":2,"BoxSetCount":3,"SongCount":4,"AlbumCount":5,"MusicVideoCount":6}`))
		case "/Users/u1/Views":
			viewsCalled = true
			_, _ = w.Write([]byte(`{"Items":[{"Id":"v1","Type":"CollectionFolder"},{"Id":"v2","Type":"CollectionFolder"}],"TotalRecordCount":2}`))
		case "/Users/u1/Items":
			if r.URL.Query().Get("IncludeItemTypes") != "BoxSet" {
				t.Fatalf("unexpected user items query: %s", r.URL.RawQuery)
			}
			collectionsCalled = true
			_, _ = w.Write([]byte(`{"Items":[{"Id":"c1","Type":"BoxSet"}],"TotalRecordCount":9}`))
		case "/System/ActivityLog/Entries":
			activityCalled = true
			if r.URL.Query().Get("Limit") != "100" {
				t.Fatalf("unexpected activity query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"Items":[{"Type":"playback.start","ItemId":"w1","Date":"` + recentDate + `"},{"Type":"playback.stop","ItemId":"w1","Date":"` + recentDate + `"}],"TotalRecordCount":2}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	stats := (&server{}).fetchDashboardEmby(context.Background(), core.Config{
		EmbyEnabled:   true,
		EmbyTargetURL: upstream.URL,
		EmbyAPIKey:    "test-key",
	}, true)
	if stats.Error != "" {
		t.Fatalf("unexpected emby error: %s", stats.Error)
	}
	if !stats.Ready || stats.UserID != "u1" || stats.UserName != "Owner" {
		t.Fatalf("unexpected emby identity: %+v", stats)
	}
	if !usersCalled || !sessionsCalled || !watchedCalled || !latestCalled || !countsCalled || !viewsCalled || !collectionsCalled || !activityCalled {
		t.Fatalf("expected emby dashboard endpoints to be called: users=%v sessions=%v watched=%v latest=%v counts=%v views=%v collections=%v activity=%v", usersCalled, sessionsCalled, watchedCalled, latestCalled, countsCalled, viewsCalled, collectionsCalled, activityCalled)
	}
	if len(stats.NowPlaying) != 1 || stats.NowPlaying[0].Name != "Playing" || stats.NowPlaying[0].Progress != 25 {
		t.Fatalf("unexpected now playing items: %+v", stats.NowPlaying)
	}
	if len(stats.RecentWatched) != 1 || stats.RecentWatched[0].Name != "Watched" {
		t.Fatalf("unexpected watched items: %+v", stats.RecentWatched)
	}
	if len(stats.RecentlyAdded) != 1 || stats.RecentlyAdded[0].Name != "Movie" || stats.RecentlyAdded[0].Year != 2026 {
		t.Fatalf("unexpected added items: %+v", stats.RecentlyAdded)
	}
	if stats.RecentlyAdded[0].ImageURL == "" || strings.Contains(stats.RecentlyAdded[0].ImageURL, "test-key") {
		t.Fatalf("unexpected image url: %q", stats.RecentlyAdded[0].ImageURL)
	}
	if stats.Summary.Movies != 50 ||
		stats.Summary.Series != 2 ||
		stats.Summary.Collections != 9 ||
		stats.Summary.Music != 15 ||
		stats.Summary.Libraries != 2 ||
		stats.Summary.Plays30Days != 1 {
		t.Fatalf("unexpected emby summary: %+v", stats.Summary)
	}
}

func TestFetchDashboardEmbyWatchedKeepsLatestEpisodePerSeriesWithin72Hours(t *testing.T) {
	recentDate := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)
	olderDate := time.Now().UTC().Add(-73 * time.Hour).Format(time.RFC3339Nano)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/System/ActivityLog/Entries":
			if r.URL.Query().Get("Limit") != "100" {
				t.Fatalf("unexpected watched activity query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"Items":[` +
				`{"Type":"playback.stop","ItemId":"e2","Date":"` + recentDate + `"},` +
				`{"Type":"playback.start","ItemId":"e1","Date":"` + recentDate + `"},` +
				`{"Type":"playback.start","ItemId":"m1","Date":"` + recentDate + `"},` +
				`{"Type":"playback.start","ItemId":"old","Date":"` + olderDate + `"}]}`))
		case "/Items":
			if r.URL.Query().Get("Ids") != "e2,e1,m1" {
				t.Fatalf("unexpected watched item query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"Items":[` +
				`{"Id":"e1","Name":"Episode 1","Type":"Episode","SeriesId":"series-1"},` +
				`{"Id":"e2","Name":"Episode 2","Type":"Episode","SeriesId":"series-1"},` +
				`{"Id":"m1","Name":"Movie","Type":"Movie"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	target, err := normalizeDashboardEmbyURL(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	items, err := fetchDashboardEmbyWatched(context.Background(), upstream.Client(), target, "test-key", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "e2" || items[1].ID != "m1" {
		t.Fatalf("watched items should keep one episode per series within 72 hours: %+v", items)
	}
}

func TestFetchDashboardEmbyAddedKeepsLatestItemsBeyondSevenDays(t *testing.T) {
	recentDate := time.Now().UTC().Add(-6 * 24 * time.Hour).Format(time.RFC3339Nano)
	olderDate := time.Now().UTC().Add(-8 * 24 * time.Hour).Format(time.RFC3339Nano)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Users/u1/Items/Latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[` +
			`{"Id":"new","Name":"New","Type":"Movie","DateCreated":"` + recentDate + `"},` +
			`{"Id":"old","Name":"Old","Type":"Movie","DateCreated":"` + olderDate + `"}]`))
	}))
	defer upstream.Close()

	target, err := normalizeDashboardEmbyURL(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	items, err := fetchDashboardEmbyAdded(context.Background(), upstream.Client(), target, "test-key", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "new" || items[1].ID != "old" {
		t.Fatalf("recently added should keep Emby's latest items regardless of age: %+v", items)
	}
}

func TestFetchDashboardEmbyWatchedFallsBackToOlderHistory(t *testing.T) {
	olderDate := time.Now().UTC().Add(-10 * 24 * time.Hour).Format(time.RFC3339Nano)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/System/ActivityLog/Entries":
			_, _ = w.Write([]byte(`{"Items":[{"Type":"playback.start","ItemId":"old","Date":"` + olderDate + `"}]}`))
		case "/Users/u1/Items":
			query := r.URL.Query()
			if query.Get("Filters") != "IsPlayed" || query.Get("SortBy") != "DatePlayed" || query.Get("SortOrder") != "Descending" {
				t.Fatalf("unexpected watched history query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"Items":[{"Id":"old","Name":"Older Movie","Type":"Movie","UserData":{"LastPlayedDate":"` + olderDate + `"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	target, err := normalizeDashboardEmbyURL(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	items, err := fetchDashboardEmbyWatched(context.Background(), upstream.Client(), target, "test-key", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "old" || items[0].PlayedAt != olderDate {
		t.Fatalf("watched history fallback should keep the latest older item: %+v", items)
	}
}

func TestCachedDashboardEmbySummaryReusesCache(t *testing.T) {
	calls := map[string]int{}
	var callsMu sync.Mutex
	callCount := func(path string) int {
		callsMu.Lock()
		defer callsMu.Unlock()
		return calls[path]
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "test-key" {
			t.Fatalf("missing emby token for %s", r.URL.Path)
		}
		callsMu.Lock()
		calls[r.URL.Path]++
		callsMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/Items/Counts":
			_, _ = w.Write([]byte(`{"MovieCount":5,"SeriesCount":2,"BoxSetCount":1,"SongCount":3}`))
		case "/Users/u1/Views":
			_, _ = w.Write([]byte(`{"TotalRecordCount":4}`))
		case "/System/ActivityLog/Entries":
			_, _ = w.Write([]byte(`{"Items":[{"Type":"playback.start"}],"TotalRecordCount":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	target, err := normalizeDashboardEmbyURL(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{}

	summary, err := s.cachedDashboardEmbySummary(context.Background(), false, upstream.Client(), target, "test-key", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if summary.Movies != 5 || summary.Series != 2 || summary.Collections != 1 || summary.Music != 3 || summary.Libraries != 4 || summary.Plays30Days != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	cached, err := s.cachedDashboardEmbySummary(context.Background(), false, upstream.Client(), target, "test-key", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if cached != summary {
		t.Fatalf("unexpected cached summary: %+v", cached)
	}
	if callCount("/Items/Counts") != 1 || callCount("/Users/u1/Views") != 1 || callCount("/System/ActivityLog/Entries") != 1 {
		t.Fatalf("summary endpoints should be cached, calls=%v", calls)
	}

	if _, err := s.cachedDashboardEmbySummary(context.Background(), true, upstream.Client(), target, "test-key", "u1"); err != nil {
		t.Fatal(err)
	}
	if callCount("/Items/Counts") != 2 || callCount("/Users/u1/Views") != 2 || callCount("/System/ActivityLog/Entries") != 2 {
		t.Fatalf("force refresh should bypass summary cache, calls=%v", calls)
	}
}

func TestDashboardEmbyImageUpstreamURL(t *testing.T) {
	target, err := normalizeDashboardEmbyURL("http://emby.local/base")
	if err != nil {
		t.Fatal(err)
	}
	query := url.Values{}
	query.Set("tag", "abc")
	query.Set("index", "0")
	query.Set("maxHeight", "420")
	query.Set("quality", "90")
	got := dashboardEmbyImageUpstreamURL(target, "item 1", "Primary", query)
	if got != "http://emby.local/base/Items/item%201/Images/Primary/0?maxHeight=420&quality=90&tag=abc" {
		t.Fatalf("unexpected upstream image url: %s", got)
	}
}

func TestHandleDashboardEmbyImageProxiesWithToken(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Items/a1/Images/Primary" {
			t.Fatalf("unexpected image path: %s", r.URL.Path)
		}
		if r.Header.Get("X-Emby-Token") != "test-key" {
			t.Fatalf("missing emby token")
		}
		if r.URL.Query().Get("tag") != "tag-a1" || r.URL.Query().Get("quality") != "90" {
			t.Fatalf("unexpected image query: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("poster"))
	}))
	defer upstream.Close()

	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(paths, core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmRequestInterval: 1.5,
		EmbyEnabled:         true,
		EmbyTargetURL:       upstream.URL,
		EmbyAPIKey:          "test-key",
	}); err != nil {
		t.Fatal(err)
	}
	s := &server{paths: paths}
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard/emby/images/a1/Primary?tag=tag-a1&quality=90", nil)
	rec := httptest.NewRecorder()

	s.handleDashboardEmbyImage(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected image proxy success, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatalf("unexpected content type: %s", got)
	}
	if rec.Body.String() != "poster" {
		t.Fatalf("unexpected image body: %s", rec.Body.String())
	}
}

func TestHandleDashboardEmbyBestImageUsesSeriesPosterForEpisode(t *testing.T) {
	var itemCalled, imageCalled bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "test-key" {
			t.Fatalf("missing emby token for %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/Items":
			itemCalled = true
			if r.URL.Query().Get("Ids") != "e1" {
				t.Fatalf("unexpected item query: %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Items":[{"Id":"e1","Name":"第 1 集","Type":"Episode","SeriesId":"s1","SeriesName":"测试剧","SeriesPrimaryImageTag":"series-tag"}]}`))
		case "/Items/s1/Images/Primary":
			imageCalled = true
			if r.URL.Query().Get("tag") != "series-tag" {
				t.Fatalf("unexpected image query: %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("series-poster"))
		default:
			t.Fatalf("unexpected upstream path: %s", r.URL.Path)
		}
	}))
	defer upstream.Close()

	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(paths, core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmRequestInterval: 1.5,
		EmbyEnabled:         true,
		EmbyTargetURL:       upstream.URL,
		EmbyAPIKey:          "test-key",
	}); err != nil {
		t.Fatal(err)
	}
	s := &server{paths: paths}
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard/emby/images/e1/Best?token=notify-secret", nil)
	rec := httptest.NewRecorder()

	s.handleDashboardEmbyImage(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected best image success, got %d: %s", rec.Code, rec.Body.String())
	}
	if !itemCalled || !imageCalled {
		t.Fatalf("expected item and image calls, item=%v image=%v", itemCalled, imageCalled)
	}
	if rec.Body.String() != "series-poster" {
		t.Fatalf("unexpected image body: %s", rec.Body.String())
	}
}
