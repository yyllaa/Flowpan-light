package emby

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/service"
)

func TestProxyKeepsWarmedSTRMPathWhenPlaybackPathBecomesURL(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}

	strmRoot := filepath.Join(t.TempDir(), "strm")
	strmFile := filepath.Join(strmRoot, "Movie.strm")
	if err := os.MkdirAll(filepath.Dir(strmFile), 0o755); err != nil {
		t.Fatal(err)
	}
	wantLocation := "http://127.0.0.1:8080/d/abc123.mp4?/Movie.mp4"
	if err := os.WriteFile(strmFile, []byte(wantLocation+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	upstreamRequests := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamRequests++
		switch r.URL.Path {
		case "/Users/u1/Items/7":
			fallthrough
		case "/Users/u1/Items/7/PlaybackInfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Path":         "/media/Movie.strm",
				"MediaSources": []map[string]any{{"Id": "mediasource_7", "Path": "/media/Movie.strm"}},
			})
		case "/Items/7":
			_ = json.NewEncoder(w).Encode(map[string]any{"Path": "http://127.0.0.1:8088/d/abc123.mp4?/Movie.mp4"})
		default:
			t.Fatalf("unexpected upstream path: %s", r.URL.String())
		}
	}))
	defer upstream.Close()

	cfg := core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmLocalPath:       strmRoot,
		EmbyEnabled:         true,
		EmbyTargetURL:       upstream.URL,
		EmbyPlaybackMode:    core.EmbyModeRedirect,
		StrmRequestInterval: 1.5,
	}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}

	handler := NewProxy(home, "http://127.0.0.1:8080", nil)
	warmReq := httptest.NewRequest(http.MethodGet, "/Users/u1/Items/7/PlaybackInfo", nil)
	warmReq.Host = "127.0.0.1:8081"
	handler.ServeHTTP(httptest.NewRecorder(), warmReq)
	requestsAfterWarm := upstreamRequests

	playReq := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mp4?MediaSourceId=mediasource_7", nil)
	playReq.Host = "127.0.0.1:8081"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, playReq)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != wantLocation {
		t.Fatalf("unexpected redirect location: %s", got)
	}
	if upstreamRequests != requestsAfterWarm {
		t.Fatalf("playback should use cached item path, upstream requests %d -> %d", requestsAfterWarm, upstreamRequests)
	}
}

func TestProxyNormalizesLoopbackRedirectHostToRequestHost(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}

	strmRoot := filepath.Join(t.TempDir(), "strm")
	strmFile := filepath.Join(strmRoot, "Movie.strm")
	if err := os.MkdirAll(filepath.Dir(strmFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(strmFile, []byte("http://127.0.0.1:8080/d/abc123.mp4?/Movie.mp4\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Items" {
			t.Fatalf("unexpected upstream path: %s", r.URL.String())
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{"Path": "/media/Movie.strm"},
			},
		})
	}))
	defer upstream.Close()

	cfg := core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmLocalPath:       strmRoot,
		EmbyEnabled:         true,
		EmbyTargetURL:       upstream.URL,
		EmbyPlaybackMode:    core.EmbyModeRedirect,
		StrmRequestInterval: 1.5,
	}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}

	handler := NewProxy(home, "http://127.0.0.1:8080", nil)
	req := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mp4", nil)
	req.Host = "192.168.9.16:8080"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "http://192.168.9.16:8080/d/abc123.mp4?/Movie.mp4" {
		t.Fatalf("unexpected redirect location: %s", got)
	}
}

func TestProxyLooksUpPlaybackItemByIdsWhenUserIDMissing(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}

	strmRoot := filepath.Join(t.TempDir(), "strm")
	strmFile := filepath.Join(strmRoot, "Movie.strm")
	if err := os.MkdirAll(filepath.Dir(strmFile), 0o755); err != nil {
		t.Fatal(err)
	}
	wantLocation := "http://127.0.0.1:8080/d/abc123.mp4?/Movie.mp4"
	if err := os.WriteFile(strmFile, []byte(wantLocation+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Items" {
			t.Fatalf("unexpected upstream path: %s", r.URL.String())
		}
		if got := r.URL.Query().Get("Ids"); got != "17087" {
			t.Fatalf("expected Ids=17087, got %q", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Items": []map[string]any{
				{"Path": "/media/Movie.strm"},
			},
		})
	}))
	defer upstream.Close()

	cfg := core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmLocalPath:       strmRoot,
		EmbyEnabled:         true,
		EmbyTargetURL:       upstream.URL,
		EmbyPlaybackMode:    core.EmbyModeRedirect,
		StrmRequestInterval: 1.5,
	}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}

	handler := NewProxy(home, "http://127.0.0.1:8080", nil)
	req := httptest.NewRequest(http.MethodGet, "/Videos/17087/stream.mkv", nil)
	req.Host = "127.0.0.1:8081"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != wantLocation {
		t.Fatalf("unexpected redirect location: %s", got)
	}
}

func TestOptimize115RedirectURLAddsForce(t *testing.T) {
	got := optimize115RedirectURL("https://webapi.115.com/115/newurl?pickcode=abc123")
	want := "https://webapi.115.com/115/newurl?force=1&pickcode=abc123"
	if got != want {
		t.Fatalf("unexpected optimized url: %s", got)
	}
}

func TestOptimize115RedirectURLKeepsExistingForce(t *testing.T) {
	got := optimize115RedirectURL("https://webapi.115.com/115/url?force=0&pickcode=abc123")
	want := "https://webapi.115.com/115/url?force=0&pickcode=abc123"
	if got != want {
		t.Fatalf("unexpected optimized url: %s", got)
	}
}

func TestDirectURLCacheKeysByUserAgent(t *testing.T) {
	proxy := &Proxy{}
	key := directURLCacheKey("ABC123", "UA-A")
	rawURL := "https://cdn.example/file.mkv?t=4102444800"
	proxy.directMu.Lock()
	proxy.cacheDirectURLLocked(key, rawURL)
	proxy.directMu.Unlock()
	if got, ok := proxy.cachedDirectURL(key); !ok || got != rawURL {
		t.Fatalf("缓存读取失败：%s %v", got, ok)
	}
	if got, ok := proxy.cachedDirectURL(directURLCacheKey("ABC123", "UA-B")); ok {
		t.Fatalf("Emby 直链缓存应按 pickcode 复用：%s %v", got, ok)
	}
}

func TestDirectURLCacheRefreshesBeforeExpiry(t *testing.T) {
	proxy := &Proxy{directURLs: map[string]directURLCacheEntry{}}
	refreshKey := directURLCacheKey("refreshabc123", "UA")
	refreshURL := fmt.Sprintf("https://cdn.example/refresh.mkv?t=%d", time.Now().Add(4*time.Minute).Unix())
	proxy.directMu.Lock()
	proxy.cacheDirectURLLocked(refreshKey, refreshURL)
	proxy.directMu.Unlock()
	if cached, ok := proxy.cachedDirectURL(refreshKey); ok {
		t.Fatalf("URL inside refresh safety window must not be a fresh cache hit: %q", cached)
	}
	staleURL, staleExpiresAt, stale := proxy.staleDirectURL(refreshKey)
	if !stale || staleURL != refreshURL {
		t.Fatalf("expected stale URL for refresh: url=%q stale=%v", staleURL, stale)
	}
	if !directURLRefreshFallbackAllowed(staleExpiresAt) {
		t.Fatal("URL with several minutes remaining should be eligible only as a last-resort fallback")
	}

	expiringKey := directURLCacheKey("expiringabc123", "UA")
	expiringURL := fmt.Sprintf("https://cdn.example/expiring.mkv?t=%d", time.Now().Add(20*time.Second).Unix())
	proxy.directMu.Lock()
	proxy.cacheDirectURLLocked(expiringKey, expiringURL)
	proxy.directMu.Unlock()
	_, expiringAt, stale := proxy.staleDirectURL(expiringKey)
	if !stale || directURLRefreshFallbackAllowed(expiringAt) {
		t.Fatalf("URL about to expire must not be used as fallback: expires=%s stale=%v", formatProxyResourceExpiry(expiringAt), stale)
	}
}

func TestPlaybackDirectResolveInflightSharesResult(t *testing.T) {
	proxy := &Proxy{directRuns: map[string]*directURLResolveRun{}}
	key := directURLCacheKey("inflightabc123", "UA")
	first, owner := proxy.beginPlaybackDirectResolve(key)
	if !owner || first == nil {
		t.Fatalf("first direct resolve should own the run: owner=%v run=%v", owner, first != nil)
	}
	second, secondOwner := proxy.beginPlaybackDirectResolve(key)
	if secondOwner || second != first {
		t.Fatalf("same cache key should share the in-flight resolve: owner=%v same=%v", secondOwner, second == first)
	}
	rawURL := "https://cdn.example/inflight.mkv?t=4102444800"
	proxy.finishPlaybackDirectResolve(key, first, rawURL, "inflightabc123", "main115", nil)
	select {
	case <-second.done:
	case <-time.After(time.Second):
		t.Fatal("shared direct resolve did not wake the waiter")
	}
	if second.err != nil || second.url != rawURL {
		t.Fatalf("shared direct resolve result mismatch: url=%q err=%v", second.url, second.err)
	}
}

func TestSTRMRedirectUsesRequestUserAgent(t *testing.T) {
	proxy := &Proxy{}
	flowpan := &service.Flowpan{}
	scope := playbackDirectURLCacheScope(flowpan, "", false)
	playerURL := "https://cdn.example/player.mkv?t=4102444800"
	proxyURL := "https://cdn.example/proxy.mkv?t=4102444800"
	proxy.directMu.Lock()
	proxy.cacheDirectURLLocked(directURLCacheKey(scope+":abc123", "PlayerUA"), playerURL)
	proxy.cacheDirectURLLocked(directURLCacheKey(scope+":abc123", proxyPlaybackUserAgent), proxyURL)
	proxy.directMu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mkv", nil)
	req.Header.Set("User-Agent", "PlayerUA")
	got, cached, _, _, err := proxy.resolveSTRMRedirectURL(req, flowpan, "http://127.0.0.1:8080/d/abc123.mkv", req.UserAgent(), "", false)

	if err != nil || !cached || got != playerURL {
		t.Fatalf("302 redirect should use request user-agent cache, got=%q cached=%v err=%v", got, cached, err)
	}
}

func TestEmbyPlaybackCacheIdentityReadsDeviceAndSession(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mp4?DeviceId=device-a&PlaySessionId=session-a", nil)
	request.Header.Set("User-Agent", "PlayerUA")
	if got := embyPlaybackCacheIdentity(request); got != "device=device-a\x00session=session-a" {
		t.Fatalf("unexpected playback cache identity: %q", got)
	}

	request = httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mp4", nil)
	request.Header.Set("X-Emby-Authorization", `MediaBrowser Client="Emby", DeviceId="device-b", Version="1.0"`)
	if got := embyPlaybackCacheIdentity(request); got != "device=device-b" {
		t.Fatalf("expected device identity from authorization header, got %q", got)
	}
}

func TestExtractRequestUserIDReadsAuthorizationHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/Items/120793/Download", nil)
	req.Header.Set("X-Emby-Authorization", `MediaBrowser Client="Filmly", UserId="user-123", DeviceId="device-a"`)
	if got := extractRequestUserID(req); got != "user-123" {
		t.Fatalf("user id=%q, want user-123", got)
	}
}

func TestRememberSessionPlaybackUserRestoresBodyAndCachesItemUser(t *testing.T) {
	proxy := NewProxy("", "", nil)
	body := `{"ItemId":"120793","UserId":"user-123","PlaySessionId":"session-1"}`
	req := httptest.NewRequest(http.MethodPost, "/emby/Sessions/Playing", strings.NewReader(body))
	proxy.rememberSessionPlaybackUser(req)
	if got := proxy.cachedItemUser("120793"); got != "user-123" {
		t.Fatalf("cached user=%q, want user-123", got)
	}
	restored, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != body {
		t.Fatalf("restored body=%q, want %q", restored, body)
	}
}

func TestDirectURLCacheKeySeparatesPlaybackDevices(t *testing.T) {
	left := directURLCacheKey("ABC123", "PlayerUA", "device=device-a")
	right := directURLCacheKey("ABC123", "PlayerUA", "device=device-b")
	if left == right {
		t.Fatalf("different playback devices must not share a direct URL cache key: %q", left)
	}
}

func TestSub115RedirectModeUsesPlayerUserAgent(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	cfg.EmbyPlaybackMode = core.EmbyModeRedirect
	cfg.StrmMediaExts = core.DefaultStrmExts
	accounts, err := json.Marshal([]service.Sub115PoolAccount{{
		ID: "sub-a", Name: "小号A", Enabled: true, Device: core.DefaultDevice,
		CookieString: "UID=1001; CID=test", ReceivePath: "/Flowpan",
	}})
	if err != nil {
		t.Fatal(err)
	}
	rules, err := json.Marshal([]service.Sub115PoolRule{{
		EmbyUserID: "emby-user", AccountID: "sub-a", Enabled: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Sub115PoolAccounts = string(accounts)
	cfg.Sub115PoolRules = string(rules)
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	flowpan, err := service.New(home)
	if err != nil {
		t.Fatal(err)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("sub115 redirect mode must not relay through Flowpan")
	}))
	defer upstream.Close()

	proxy := &Proxy{appBaseURL: "http://127.0.0.1:8088", streamHTTP: upstream.Client()}
	proxy.rememberItemPath("31094", "mediasource_31094", "http://127.0.0.1:8088/d/abc123.mp4?/movie.mp4")
	cacheScope := playbackDirectURLCacheScope(flowpan, "sub-a", true)
	proxy.directMu.Lock()
	redirectURL := upstream.URL + "/video.mp4?t=4102444800"
	proxy.cacheDirectURLLocked(directURLCacheKey(cacheScope+":abc123", "PlayerUA"), redirectURL)
	proxy.directMu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/Videos/31094/stream.mp4?MediaSourceId=mediasource_31094&UserId=emby-user", nil)
	req.Header.Set("User-Agent", "PlayerUA")
	req.Header.Set("Range", "bytes=0-3")
	rec := httptest.NewRecorder()

	handled, err := proxy.tryHandlePlayback(rec, req, flowpan, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !handled {
		t.Fatal("sub115 playback should be handled")
	}
	if rec.Code != http.StatusFound {
		t.Fatalf("expected sub115 redirect, got %d location=%q body=%q", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != redirectURL {
		t.Fatalf("unexpected sub115 location: %q", got)
	}
}

func TestCachePlaybackRedirectURLUsesPoolSourcePickcode(t *testing.T) {
	proxy := &Proxy{}
	flowpan := &service.Flowpan{}
	rawURL := "https://cdn.example/video.mp4?t=4102444800"

	got := proxy.cachePlaybackRedirectURL(flowpan, "ABC123", proxyPlaybackUserAgent, "sub-a", true, service.PlaybackRedirect{
		URL:            rawURL,
		Mode:           sub115ModeName,
		Pickcode:       "sub-pick",
		SourcePickcode: "abc123",
	})

	if got != rawURL {
		t.Fatalf("unexpected cached url: %q", got)
	}
	cacheScope := playbackDirectURLCacheScope(flowpan, "sub-a", true)
	if cached, ok := proxy.cachedDirectURL(directURLCacheKey(cacheScope+":abc123", proxyPlaybackUserAgent)); !ok || cached != rawURL {
		t.Fatalf("expected warm cache hit for source pickcode, got %q ok=%v", cached, ok)
	}
	if _, ok := proxy.cachedDirectURL(directURLCacheKey(cacheScope+":sub-pick", proxyPlaybackUserAgent)); ok {
		t.Fatal("warm cache must not key by sub account pickcode")
	}
}

func TestItemPathCacheKeysByMediaSource(t *testing.T) {
	proxy := &Proxy{}
	proxy.rememberItemPath("7", "ms1", "/media/A.strm")
	proxy.rememberItemPath("7", "ms2", "/media/B.strm")

	if got := proxy.cachedItemPath("7", "ms1"); got != "/media/A.strm" {
		t.Fatalf("unexpected ms1 path: %q", got)
	}
	if got := proxy.cachedItemPath("7", "ms2"); got != "/media/B.strm" {
		t.Fatalf("unexpected ms2 path: %q", got)
	}
}

func TestItemPathCacheDoesNotFallbackAcrossMediaSource(t *testing.T) {
	proxy := &Proxy{}
	proxy.rememberItemPath("7", "", "/media/default.strm")

	if got := proxy.cachedItemPath("7", "ms2"); got != "" {
		t.Fatalf("specific media source should not use generic path: %q", got)
	}
}

func TestDirectItemPathResolvesFinalURLWithoutSTRMFallback(t *testing.T) {
	proxy := &Proxy{appBaseURL: "http://127.0.0.1:8080"}
	flowpan := &service.Flowpan{}
	scope := playbackDirectURLCacheScope(flowpan, "", false)
	proxy.rememberItemPath("278", "", "/media/Spider-Noir.S01E01.strm")
	proxy.rememberItemPath("278", "mediasource_278", "http://127.0.0.1:8088/d/akqnxxy4jbkqzh4ag.mkv?/Spider-Noir.mkv")
	proxy.directMu.Lock()
	proxy.cacheDirectURLLocked(directURLCacheKey(scope+":akqnxxy4jbkqzh4ag", "EmbyServer"), "https://cdn.example/player.mkv?t=4102444800")
	proxy.directMu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/Videos/278/stream.mkv?MediaSourceId=mediasource_278", nil)
	req.Host = "192.168.9.16:8080"
	req.Header.Set("User-Agent", "EmbyServer")
	rec := httptest.NewRecorder()

	handled, err := proxy.tryHandlePlayback(rec, req, flowpan, core.Config{EmbyPlaybackMode: core.EmbyModeRedirect}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !handled {
		t.Fatal("direct media source path should be handled")
	}
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302, got %d", rec.Code)
	}

	got := rec.Header().Get("Location")
	if got != "https://cdn.example/player.mkv?t=4102444800" {
		t.Fatalf("direct media source should resolve with current request ua without strm fallback: %q", got)
	}
}

func TestUserPlaybackPolicyCanDisableFlowpanPlayback(t *testing.T) {
	proxy := &Proxy{}
	proxy.rememberItemPath("278", "mediasource_278", "http://127.0.0.1:8088/d/akqnxxy4jbkqzh4ag.mkv?/Spider-Noir.mkv")
	cfg := core.Config{
		EmbyPlaybackMode: core.EmbyModeRedirect,
		EmbyUserPlaybackRules: []core.EmbyUserPlaybackRule{
			{UserID: "blocked-user", Mode: core.EmbyModeDisabled},
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/Videos/278/stream.mkv?MediaSourceId=mediasource_278&UserId=blocked-user", nil)
	rec := httptest.NewRecorder()

	handled, err := proxy.tryHandlePlayback(rec, req, &service.Flowpan{}, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !handled {
		t.Fatal("disabled user playback should be handled")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d body=%q", rec.Code, rec.Body.String())
	}
}

func TestExtractPlaybackItemIDOnlyMatchesPlaybackStreams(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/Videos/7/stream.mp4", "7"},
		{"/emby/Videos/7/stream.mkv", "7"},
		{"/Videos/7/master.m3u8", "7"},
		{"/Videos/7/hls1/main/0.ts", "7"},
		{"/Items/7/Download", "7"},
		{"/Users/u1/Items/7/PlaybackInfo", ""},
		{"/Items/7/PlaybackInfo", ""},
		{"/Users/u1/Items/7", ""},
		{"/Items/7/Images/Primary", ""},
		{"/Videos/7/subtitles.m3u8", ""},
		{"/Videos/7/live_subtitles.m3u8", ""},
		{"/Videos/7/ms1/Subtitles/0/Stream.srt", ""},
		{"/Videos/7/ms1/Subtitles/0/0/Stream.vtt", ""},
		{"/Videos/7/ms1/Attachments/0/Stream", ""},
		{"/Shows/7/Episodes", ""},
		{"/Shows/7/Seasons", ""},
		{"/Users/u1/Items", ""},
	}
	for _, tc := range cases {
		if got := extractPlaybackItemID(tc.path); got != tc.want {
			t.Fatalf("extractPlaybackItemID(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestTryHandlePlaybackSilentlyPassesNonPlaybackRequests(t *testing.T) {
	paths := []string{
		"/",
		"/web/index.html",
		"/web/modules/app.js",
		"/emby/System/Info",
		"/emby/usersettings/user-1",
		"/Users/user-1/Items/7/PlaybackInfo",
		"/Videos/7/subtitles.m3u8",
	}
	for _, requestPath := range paths {
		t.Run(requestPath, func(t *testing.T) {
			logged := false
			proxy := &Proxy{logf: func(string, ...any) { logged = true }}
			req := httptest.NewRequest(http.MethodGet, requestPath, nil)
			handled, err := proxy.tryHandlePlayback(httptest.NewRecorder(), req, nil, core.Config{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if handled {
				t.Fatal("non-playback request should pass through to Emby")
			}
			if logged {
				t.Fatal("non-playback request should not write a skip log")
			}
		})
	}
}

func TestPlaybackInfoWarmPath(t *testing.T) {
	if !isPlaybackInfoWarmPath("/Users/u1/Items/7/PlaybackInfo") {
		t.Fatal("expected PlaybackInfo request to wait for warm")
	}
	if isPlaybackInfoWarmPath("/Users/u1/Items/7") {
		t.Fatal("normal item lookup should warm asynchronously")
	}
}

func TestEmbySessionPlaybackPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/Sessions/Playing", true},
		{"/Sessions/Playing/Progress", true},
		{"/Sessions/Playing/Stopped", true},
		{"/emby/Sessions/Playing/Progress", true},
		{"/Sessions/Capabilities/Full", true},
		{"/Sessions", false},
		{"/Videos/7/stream.mp4", false},
		{"/Users/u1/Items/7/PlaybackInfo", false},
	}
	for _, tc := range cases {
		if got := isEmbySessionPlaybackPath(tc.path); got != tc.want {
			t.Fatalf("isEmbySessionPlaybackPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestRedirectCacheHitLogThrottle(t *testing.T) {
	proxy := &Proxy{}
	if !proxy.shouldLogRedirectCacheHit("188", "abc123", "/media/Movie.strm") {
		t.Fatal("first cache hit should be logged")
	}
	if proxy.shouldLogRedirectCacheHit("188", "abc123", "/media/Movie.strm") {
		t.Fatal("duplicate cache hit should be suppressed")
	}
	if !proxy.shouldLogRedirectCacheHit("188", "def456", "/media/Movie.strm") {
		t.Fatal("different pickcode should be logged")
	}

	key := "redirect\x00" + redirectHitLogKey("188", "abc123", "/media/Movie.strm")
	proxy.hitLogMu.Lock()
	proxy.hitLogs[key] = time.Now().Add(-redirectHitLogWindow)
	proxy.hitLogMu.Unlock()
	if !proxy.shouldLogRedirectCacheHit("188", "abc123", "/media/Movie.strm") {
		t.Fatal("cache hit should be logged again after throttle window")
	}
}

func TestSessionForwardLogsOncePerPlaybackSession(t *testing.T) {
	proxy := &Proxy{}
	ua := "SenPlayer/6.1.3"
	if !proxy.shouldLogSessionForward("/emby/Sessions/Playing/Progress", ua) {
		t.Fatal("first playback progress should be logged")
	}
	if proxy.shouldLogSessionForward("/emby/Sessions/Playing/Progress", ua) {
		t.Fatal("duplicate playback progress should be suppressed")
	}
	if proxy.shouldLogSessionForward("/Sessions/Playing", ua) {
		t.Fatal("playing start in same session should be suppressed after first progress")
	}
	if proxy.shouldLogSessionForward("/Sessions/Playing/Stopped", ua) {
		t.Fatal("stopped heartbeat should not be logged")
	}
	if !proxy.shouldLogSessionForward("/Sessions/Playing", ua) {
		t.Fatal("new playback after stopped should be logged")
	}
	if proxy.shouldLogSessionForward("/Sessions/Capabilities/Full", ua) {
		t.Fatal("capability heartbeat should not be logged")
	}
}

func TestProxyRemoteStreamUsesProxyUserAgent(t *testing.T) {
	var gotUA string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.UserAgent()
		w.WriteHeader(http.StatusPartialContent)
	}))
	defer upstream.Close()

	proxy := &Proxy{streamHTTP: upstream.Client()}
	req := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mp4", nil)
	req.Header.Set("User-Agent", "PlayerUA")
	rec := httptest.NewRecorder()

	if err := proxy.proxyRemoteStream(rec, req, upstream.URL, proxyPlaybackUserAgent); err != nil {
		t.Fatal(err)
	}
	if gotUA != proxyPlaybackUserAgent {
		t.Fatalf("unexpected upstream user-agent: %s", gotUA)
	}
}

func TestSTRMValueCacheInvalidatesWhenFileChanges(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "Movie.strm")
	if err := os.WriteFile(filename, []byte("http://127.0.0.1:8080/d/abc123.mp4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	proxy := &Proxy{}
	value, pickcode, err := proxy.readSTRMValue(filename)
	if err != nil {
		t.Fatal(err)
	}
	if value == "" || pickcode != "abc123" {
		t.Fatalf("unexpected first strm cache value=%q pickcode=%q", value, pickcode)
	}
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(filename, []byte("http://127.0.0.1:8080/d/def456.mkv\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	value, pickcode, err = proxy.readSTRMValue(filename)
	if err != nil {
		t.Fatal(err)
	}
	if value == "" || pickcode != "def456" {
		t.Fatalf("unexpected updated strm cache value=%q pickcode=%q", value, pickcode)
	}
}

func TestRuntimeFlowpanCacheHitSkipsReload(t *testing.T) {
	cached := &service.Flowpan{}
	proxy := &Proxy{runtime: cached, runtimeAt: time.Now()}
	got, err := proxy.flowpan()
	if err != nil {
		t.Fatal(err)
	}
	if got != cached {
		t.Fatal("expected cached Flowpan runtime")
	}
}

func TestDirectURLResolveContextIgnoresParentCancel(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	ctx, cancel := directURLResolveContext(parent, nil, "")
	defer cancel()

	cancelParent()
	select {
	case <-ctx.Done():
		t.Fatalf("direct url resolve context should not be canceled by request cancel: %v", ctx.Err())
	default:
	}
}

func TestPlaybackLookupContextIgnoresParentCancel(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	ctx, cancel := playbackLookupContext(parent)
	defer cancel()

	cancelParent()
	select {
	case <-ctx.Done():
		t.Fatalf("playback lookup context should not be canceled by request cancel: %v", ctx.Err())
	default:
	}
}

func TestClientDisconnectErrorClassification(t *testing.T) {
	if !isClientDisconnectError(context.Canceled) {
		t.Fatal("expected context canceled to be treated as client disconnect")
	}
	if !isClientDisconnectError(errors.New("write tcp 127.0.0.1:8085->127.0.0.1:59150: write: broken pipe")) {
		t.Fatal("expected broken pipe to be treated as client disconnect")
	}
	if isClientDisconnectError(errors.New("upstream returned 500")) {
		t.Fatal("ordinary upstream errors should still be reported")
	}
}
