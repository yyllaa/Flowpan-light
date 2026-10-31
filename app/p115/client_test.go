package p115

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const testRedirectCacheScope = "test"

func cachedRedirectURL(pickcode string, userAgent string) (string, bool) {
	redirectCache.Lock()
	defer redirectCache.Unlock()
	return cachedRedirectURLLocked(redirectCacheKey(testRedirectCacheScope, pickcode, userAgent))
}

func cacheRedirectURL(pickcode string, userAgent string, rawURL string) {
	redirectCache.Lock()
	defer redirectCache.Unlock()
	cacheRedirectURLLocked(redirectCacheKey(testRedirectCacheScope, pickcode, userAgent), rawURL)
}

func TestDecode115CharRefs(t *testing.T) {
	const encoded = "prefix[\x02128074]middle[\x0265]suffix"
	if got, want := decode115CharRefs(encoded), "prefix\U0001f44amiddleAsuffix"; got != want {
		t.Fatalf("decode115CharRefs()=%q, want %q", got, want)
	}
	for _, malformed := range []string{"plain", "[\x02]", "[\x02bad]", "[\x021114112]", "tail[\x02128"} {
		if got := decode115CharRefs(malformed); got != malformed {
			t.Fatalf("decode115CharRefs(%q)=%q", malformed, got)
		}
	}
	entry := normalizeRawEntry(map[string]any{
		"fid":  "1",
		"cid":  "0",
		"n":    "[\x02128074]video.mkv",
		"sha":  "abc",
		"path": "/[\x02128074]video.mkv",
	})
	if entry.Name != "\U0001f44avideo.mkv" || entry.Path != "/\U0001f44avideo.mkv" {
		t.Fatalf("encoded entry was not normalized: %#v", entry)
	}
	event := normalizeLifeEvent(map[string]any{"file_name": "[\x0265].mkv"})
	if event.FileName != "A.mkv" {
		t.Fatalf("encoded event name was not normalized: %#v", event)
	}
}

func TestNormalizeRawEntryMatchesP115FieldRules(t *testing.T) {
	dir := normalizeRawEntry(map[string]any{
		"cid": "123",
		"pid": "0",
		"n":   "目录",
	})
	if !dir.IsDir || dir.ID != 123 || dir.ParentID != 0 || dir.Name != "目录" {
		t.Fatalf("n/cid 目录解析错误：%+v", dir)
	}

	file := normalizeRawEntry(map[string]any{
		"fid":       "456",
		"cid":       "123",
		"n":         "电影.mkv",
		"sha":       "abc",
		"s":         "1024",
		"play_long": "3729",
	})
	if file.PlayLong != 3729 {
		t.Fatalf("play_long was not normalized: %+v", file)
	}
	if file.IsDir || file.ID != 456 || file.ParentID != 123 || file.Name != "电影.mkv" || file.SHA1 != "abc" || file.Size != 1024 {
		t.Fatalf("n/fid 文件解析错误：%+v", file)
	}

	fnDir := normalizeRawEntry(map[string]any{
		"fid": "789",
		"pid": "123",
		"fn":  "子目录",
		"fc":  "0",
	})
	if !fnDir.IsDir || fnDir.ID != 789 || fnDir.ParentID != 123 || fnDir.Name != "子目录" {
		t.Fatalf("fn/fc 目录解析错误：%+v", fnDir)
	}
}

func TestOpenQRCodeBaseURLMethodsUseProvidedBaseURL(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/2.0/prompt.php", "/api/2.0/slogin.php":
			_, _ = w.Write([]byte(`{"state":1,"data":{}}`))
		case "/open/deviceCodeToToken":
			_, _ = w.Write([]byte(`{"state":1,"data":{"access_token":"access","refresh_token":"refresh"}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.LoginQRCodeScanWithBaseURL(context.Background(), "uid", server.URL); err != nil {
		t.Fatal(err)
	}
	if err := client.LoginQRCodeScanConfirmWithBaseURL(context.Background(), "uid", "uid", server.URL); err != nil {
		t.Fatal(err)
	}
	token, err := client.LoginQRCodeAccessTokenOpenWithBaseURL(context.Background(), "uid", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if token.AccessToken != "access" || token.RefreshToken != "refresh" {
		t.Fatalf("unexpected token: %+v", token)
	}
	want := []string{"/api/2.0/prompt.php", "/api/2.0/slogin.php", "/open/deviceCodeToToken"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("paths=%v want=%v", paths, want)
	}
}

func TestOpenQRCodeTokenUsesOfficialPKCESHA256(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/open/authDeviceCode" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if got := r.Form.Get("client_id"); got != "1001" {
			t.Fatalf("client_id=%q", got)
		}
		if got := r.Form.Get("code_challenge_method"); got != "sha256" {
			t.Fatalf("code_challenge_method=%q", got)
		}
		if got, want := r.Form.Get("code_challenge"), openCodeChallenge(defaultCodeVerifier); got != want || strings.ContainsAny(got, "+/=") {
			t.Fatalf("code_challenge=%q want url-safe %q", got, want)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":1,"data":{"uid":"uid","time":1,"sign":"sign","qrcode":"qr"}}`))
	}))
	defer server.Close()

	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	token, err := client.OpenQRCodeTokenWithBaseURL(context.Background(), 1001, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if token.UID != "uid" || token.Sign != "sign" || token.QRCode != "qr" {
		t.Fatalf("unexpected token: %+v", token)
	}
}

func TestOpenQRCodeTokenDefaultUsesPassportAPIEndpoint(t *testing.T) {
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "passportapi.115.com" || request.URL.Path != "/open/authDeviceCode" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":1,"data":{"uid":"uid","time":1,"sign":"sign","qrcode":"qr"}}`)),
				Request:    request,
			}, nil
		})},
	}
	if _, err := client.OpenQRCodeToken(context.Background(), 1001); err != nil {
		t.Fatal(err)
	}
}

func TestCompleteOpenLoginUsesPassportAPIEndpoint(t *testing.T) {
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "passportapi.115.com" || request.URL.Path != "/open/deviceCodeToToken" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			body, _ := io.ReadAll(request.Body)
			form, err := url.ParseQuery(string(body))
			if err != nil {
				t.Fatal(err)
			}
			if got := form.Get("uid"); got != "uid" {
				t.Fatalf("uid=%q", got)
			}
			if got := form.Get("code_verifier"); got != defaultCodeVerifier {
				t.Fatalf("code_verifier=%q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":1,"data":{"access_token":"access","refresh_token":"refresh"}}`)),
				Request:    request,
			}, nil
		})},
	}
	token, err := client.CompleteOpenLogin(context.Background(), 1001, "uid")
	if err != nil {
		t.Fatal(err)
	}
	if token.AppID != 1001 || token.AccessToken != "access" || token.RefreshToken != "refresh" {
		t.Fatalf("unexpected token: %+v", token)
	}
}

func TestRefreshOpenTokenUsesPassportAPIEndpoint(t *testing.T) {
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "passportapi.115.com" || request.URL.Path != "/open/refreshToken" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			body, _ := io.ReadAll(request.Body)
			form, err := url.ParseQuery(string(body))
			if err != nil {
				t.Fatal(err)
			}
			if got := form.Get("refresh_token"); got != "refresh-token" {
				t.Fatalf("refresh_token=%q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":1,"data":{"access_token":"access","refresh_token":"refresh-next"}}`)),
				Request:    request,
			}, nil
		})},
	}
	token, err := client.RefreshOpenToken(context.Background(), 1001, "refresh-token")
	if err != nil {
		t.Fatal(err)
	}
	if token.AppID != 1001 || token.AccessToken != "access" || token.RefreshToken != "refresh-next" {
		t.Fatalf("unexpected token: %+v", token)
	}
}

func TestSupportsQRCodeLoginDeviceAcceptsKnownDevicesAndAliases(t *testing.T) {
	for _, device := range []string{"alipaymini", "android", "harmony", "ios", "ipad", "web", "wechatmini", "115android", "115ios", "115ipad", "qandroid", "qios", "qipad", "tv", "apple_tv"} {
		if !SupportsQRCodeLoginDevice(device) {
			t.Fatalf("expected %s to support QR login", device)
		}
	}
	for _, device := range []string{"unknown", "os_windows", "os_mac", "os_linux", "win", "mac", "linux", "desktop"} {
		if SupportsQRCodeLoginDevice(device) {
			t.Fatalf("%s should not support QR login", device)
		}
	}
}

func TestDownloadURLFromPayload(t *testing.T) {
	payload := map[string]any{
		"state": true,
		"data": []any{
			map[string]any{"file_url": "https://cdn.example/video.mkv"},
		},
	}
	if got := downloadURLFromPayload(payload); got != "https://cdn.example/video.mkv" {
		t.Fatalf("下载地址解析错误：%s", got)
	}
}

func TestIsOpenAccessTokenErrorUsesAPIErrorCode(t *testing.T) {
	if !IsOpenAccessTokenError(&APIError{Code: 40140126, Message: "token expired"}) {
		t.Fatal("expected 40140126 to be treated as open access token error")
	}
	err := checkResponse(map[string]any{
		"state": false,
		"errno": 40140125,
		"error": "access_token invalid",
	})
	if !IsOpenAccessTokenError(err) {
		t.Fatalf("expected errno response to be treated as open access token error: %v", err)
	}
	if IsOpenAccessTokenError(&APIError{Code: 40140120, Message: "refresh token error"}) {
		t.Fatal("refresh token errors should not be treated as access token errors")
	}
}

func TestIsOpenRefreshTokenErrorUsesAPIErrorCode(t *testing.T) {
	if !IsOpenRefreshTokenError(&APIError{Code: 40140116, Message: "refresh_token invalid"}) {
		t.Fatal("expected 40140116 to be treated as open refresh token error")
	}
	err := checkResponse(map[string]any{
		"state": false,
		"errno": 40140119,
		"error": "refresh_token expired",
	})
	if !IsOpenRefreshTokenError(err) {
		t.Fatalf("expected errno response to be treated as open refresh token error: %v", err)
	}
	if !IsOpenRefreshTokenError(&APIError{Code: 40140137, Message: "refresh_token 已失效，请停止重试并重新授权"}) {
		t.Fatal("expected 40140137 to be treated as open refresh token error")
	}
	if IsOpenRefreshTokenError(&APIError{Code: 40140117, Message: "refresh too frequent"}) {
		t.Fatal("refresh frequency errors should not require reauthorization")
	}
	if IsOpenRefreshTokenError(&APIError{Code: 40140125, Message: "access_token expired"}) {
		t.Fatal("access token errors should not be treated as refresh token errors")
	}
}

func TestRSAEncryptMatchesP115StrmHelper(t *testing.T) {
	data := []byte(`{"pick_code":"d1zh5gu22hvvexy9z"}`)
	want := "hM48oT0fCOAR5/4KU/uw2NE6GdCy/Cch2QpoaSXUKb6epHsEw1kKlvRLqREx6eSvP8FvOiHZL5Czx3dudsvZPDcXcC+pkjEDMoiRjdzEPJK+sT4y6A3Rxjr5fd1EXmFVABKpCVjJgd7z0Q0/cD68ovti9yVObHZhxo/+QmhcC5U="
	if got := rsaEncrypt115(data); got != want {
		t.Fatalf("RSA 加密结果不一致：%s", got)
	}
}

func TestRedirectCacheKeysByUserAgent(t *testing.T) {
	pickcode := "abc123def456ghi78"
	rawURL := "https://cdn.example/file.mkv?t=4102444800"
	cacheRedirectURL(pickcode, "UA-A", rawURL)
	if got, ok := cachedRedirectURL(pickcode, "UA-A"); !ok || got != rawURL {
		t.Fatalf("缓存读取失败：%s %v", got, ok)
	}
	if _, ok := cachedRedirectURL(pickcode, "UA-B"); ok {
		t.Fatal("不同 UA 不应命中同一条 302 缓存")
	}
}

func TestRedirectCacheKeysByCredentialScope(t *testing.T) {
	pickcode := "scopeabc123def456"
	userAgent := "UA-SCOPE"
	firstURL := "https://cdn.example/first.mkv?t=4102444800"
	secondURL := "https://cdn.example/second.mkv?t=4102444800"
	redirectCache.Lock()
	cacheRedirectURLLocked(redirectCacheKey("cookie:account-a", pickcode, userAgent), firstURL)
	cacheRedirectURLLocked(redirectCacheKey("cookie:account-b", pickcode, userAgent), secondURL)
	redirectCache.Unlock()
	t.Cleanup(func() {
		redirectCache.Lock()
		delete(redirectCache.values, redirectCacheKey("cookie:account-a", pickcode, userAgent))
		delete(redirectCache.values, redirectCacheKey("cookie:account-b", pickcode, userAgent))
		redirectCache.Unlock()
	})

	redirectCache.Lock()
	first, firstOK := cachedRedirectURLLocked(redirectCacheKey("cookie:account-a", pickcode, userAgent))
	second, secondOK := cachedRedirectURLLocked(redirectCacheKey("cookie:account-b", pickcode, userAgent))
	redirectCache.Unlock()
	if !firstOK || first != firstURL || !secondOK || second != secondURL {
		t.Fatalf("credential scopes did not isolate cached URLs: first=%q/%v second=%q/%v", first, firstOK, second, secondOK)
	}
}

func TestRedirectCacheSkipsExpiredURL(t *testing.T) {
	pickcode := "expiredabc123"
	rawURL := "https://cdn.example/file.mkv?t=" + fmt.Sprint(time.Now().Add(time.Minute).Unix())
	cacheRedirectURL(pickcode, "UA-A", rawURL)
	if _, ok := cachedRedirectURL(pickcode, "UA-A"); ok {
		t.Fatal("near-expired direct URL should not be cached")
	}
}

func TestRedirectCachePrunesExpiredEntriesAndLimitsSize(t *testing.T) {
	redirectCache.Lock()
	originalValues := redirectCache.values
	originalInflight := redirectCache.inflight
	redirectCache.values = map[string]redirectCacheEntry{
		"expired": {URL: "https://cdn.example/expired", ExpiresAt: time.Now().Add(-time.Minute)},
	}
	redirectCache.inflight = map[string]*redirectInflightEntry{}
	redirectCache.Unlock()
	t.Cleanup(func() {
		redirectCache.Lock()
		redirectCache.values = originalValues
		redirectCache.inflight = originalInflight
		redirectCache.Unlock()
	})

	expires := time.Now().Add(24 * time.Hour).Unix()
	for index := 0; index < redirectCacheMaxEntries+10; index++ {
		pickcode := fmt.Sprintf("pickcode-%d", index)
		rawURL := fmt.Sprintf("https://cdn.example/%d?t=%d", index, expires)
		cacheRedirectURL(pickcode, "UA", rawURL)
	}
	redirectCache.Lock()
	defer redirectCache.Unlock()
	if _, exists := redirectCache.values["expired"]; exists {
		t.Fatal("expired redirect cache entry was not pruned")
	}
	if len(redirectCache.values) != redirectCacheMaxEntries {
		t.Fatalf("redirect cache size=%d, want %d", len(redirectCache.values), redirectCacheMaxEntries)
	}
}

func TestDirectLoggerMarksRealRequest(t *testing.T) {
	client := &Client{}
	var got string
	client.SetLogger(func(format string, args ...any) {
		got = fmt.Sprintf(format, args...)
	})
	client.logDirect("cookie", "request", "ABC123")
	if got != "[115][direct] request source=cookie pickcode=abc123 ua=" {
		t.Fatalf("unexpected direct log: %s", got)
	}
}

func TestDirectLoggerMarksResult(t *testing.T) {
	client := &Client{}
	var got string
	client.SetLogger(func(format string, args ...any) {
		got = fmt.Sprintf(format, args...)
	})
	client.logDirectResult("cookie", "ABC123", time.Now().Add(-time.Second), nil)
	if !strings.Contains(got, "[115][direct] ok source=cookie pickcode=abc123 duration=") {
		t.Fatalf("unexpected direct result log: %s", got)
	}
}

func TestNormalizeCookieStringFiltersAttributes(t *testing.T) {
	raw := "UID=123_1; Path=/; CID=cid; Domain=.115.com; SEID=seid; HttpOnly; KID=kid"
	got := NormalizeCookieString(raw)
	want := "UID=123_1; CID=cid; SEID=seid; KID=kid"
	if got != want {
		t.Fatalf("unexpected normalized cookie: %s", got)
	}
}

func TestWithPlaybackFastPathDisablesThrottle(t *testing.T) {
	client := &Client{
		httpClient:   &http.Client{},
		lastRequest:  time.Now(),
		apiWaitTime:  5 * time.Second,
		statsLabel:   "115大号",
		skipThrottle: false,
	}
	fast := client.WithPlaybackFastPath()
	if fast == client {
		t.Fatal("expected cloned client")
	}
	if fast.httpClient != client.httpClient {
		t.Fatal("expected http client to be reused")
	}
	if !fast.lastRequest.IsZero() {
		t.Fatal("expected playback fast path to clear lastRequest")
	}
	if fast.apiWaitTime != 0 {
		t.Fatalf("expected zero wait time, got %s", fast.apiWaitTime)
	}
	if !fast.skipThrottle {
		t.Fatal("expected playback fast path to skip throttle")
	}
	if client.skipThrottle {
		t.Fatal("original client should remain unchanged")
	}
}

func TestWithAPIWaitTimeKeepsOriginalClientUnchanged(t *testing.T) {
	client := &Client{
		httpClient:  &http.Client{},
		apiWaitTime: 5 * time.Second,
		statsLabel:  "main",
	}
	cloned := client.WithAPIWaitTime(0.25)
	if cloned == client || cloned.httpClient != client.httpClient {
		t.Fatal("expected an independent client sharing the HTTP transport")
	}
	if cloned.apiWaitTime != 250*time.Millisecond {
		t.Fatalf("unexpected cloned wait time: %s", cloned.apiWaitTime)
	}
	if client.apiWaitTime != 5*time.Second {
		t.Fatalf("original wait time changed: %s", client.apiWaitTime)
	}
}

func TestAcquireRequestSlotSerializesNonWebAPIRequests(t *testing.T) {
	client := &Client{apiWaitTime: time.Millisecond}
	parsed, err := url.Parse("https://proapi.115.com/open/folder/get_info")
	if err != nil {
		t.Fatal(err)
	}
	releaseFirst, err := client.acquireRequestSlot(context.Background(), parsed)
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan func(), 1)
	go func() {
		release, acquireErr := client.acquireRequestSlot(context.Background(), parsed)
		if acquireErr == nil {
			acquired <- release
		}
	}()
	select {
	case release := <-acquired:
		release()
		t.Fatal("second request bypassed the client throttle")
	case <-time.After(20 * time.Millisecond):
	}
	releaseFirst()
	select {
	case release := <-acquired:
		release()
	case <-time.After(time.Second):
		t.Fatal("second request did not acquire the client throttle")
	}
}

func TestNewClientsShareTransportButKeepSeparateCookieJars(t *testing.T) {
	first, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if first.httpClient.Transport != second.httpClient.Transport {
		t.Fatal("expected 115 clients to share the connection pool")
	}
	if first.httpClient.Jar == second.httpClient.Jar {
		t.Fatal("115 account cookie jars must remain isolated")
	}
}

func TestPlaybackTransportKeepsIdleConnections(t *testing.T) {
	transport := newHTTPTransport()
	if transport.IdleConnTimeout < 10*time.Minute {
		t.Fatalf("playback connection idle timeout is too short: %s", transport.IdleConnTimeout)
	}
}

func TestShouldRetryDNSWithFallbackForContainerResolverTimeout(t *testing.T) {
	err := &net.DNSError{
		Err:       "read udp 172.17.0.6:48168->8.8.8.8:53: i/o timeout",
		Name:      "passportapi.115.com",
		Server:    "8.8.8.8:53",
		IsTimeout: true,
	}
	if !shouldRetryDNSWithFallback(err) {
		t.Fatal("expected Docker resolver timeout to use fallback DNS")
	}
	if shouldRetryDNSWithFallback(errors.New("connect: connection refused")) {
		t.Fatal("non-DNS connection errors should not use fallback DNS")
	}
}

func TestPreferIPv4Addrs(t *testing.T) {
	addrs := preferIPv4Addrs([]net.IPAddr{
		{IP: net.ParseIP("240e::1")},
		{IP: net.ParseIP("1.2.3.4")},
	})
	if len(addrs) != 2 || addrs[0].IP.String() != "1.2.3.4" {
		t.Fatalf("expected IPv4 address first, got %+v", addrs)
	}
}

func TestWarmHTTPConnectionUsesHead(t *testing.T) {
	var method string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	client := &Client{httpClient: server.Client()}
	if err := client.warmHTTPConnection(context.Background(), server.URL+"/download"); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodHead {
		t.Fatalf("expected HEAD warm request, got %s", method)
	}
}

func TestCookieTextFromMapValue(t *testing.T) {
	got := cookieTextFromValue(map[string]any{
		"UID":  "123_1",
		"CID":  "cid",
		"SEID": "seid",
		"KID":  "kid",
	})
	want := "UID=123_1; CID=cid; SEID=seid; KID=kid"
	if got != want {
		t.Fatalf("unexpected cookie text: %s", got)
	}
}

func TestUploadInfoCacheRoundTrip(t *testing.T) {
	key := "upload-info-test"
	saveUploadInfoCache(key, UploadInfo{UserID: 123, UserKey: "user-key"})
	got, ok := cachedUploadInfo(key)
	if !ok {
		t.Fatal("expected upload info cache hit")
	}
	if got.UserID != 123 || got.UserKey != "user-key" {
		t.Fatalf("unexpected upload info cache: %+v", got)
	}
}

func TestRedirectInflightSharesResult(t *testing.T) {
	pickcode := "inflightabc123"
	userAgent := "UA-INFLIGHT"
	rawURL := "https://cdn.example/file.mkv?t=4102444800"

	_, inflight, cached, owner := beginRedirectRequest(testRedirectCacheScope, pickcode, userAgent)
	if cached || !owner || inflight == nil {
		t.Fatalf("unexpected owner state: cached=%v owner=%v inflight=%v", cached, owner, inflight != nil)
	}

	done := make(chan struct{})
	var got string
	var err error
	go func() {
		got, err = (&Client{}).waitRedirectRequest(context.Background(), "cookie", pickcode, inflight)
		close(done)
	}()

	finishRedirectRequest(testRedirectCacheScope, pickcode, userAgent, inflight, rawURL, nil)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("waiter did not finish")
	}
	if err != nil || got != rawURL {
		t.Fatalf("shared result mismatch: got=%q err=%v", got, err)
	}
	if cachedURL, ok := cachedRedirectURL(pickcode, userAgent); !ok || cachedURL != rawURL {
		t.Fatalf("cache result mismatch: got=%q ok=%v", cachedURL, ok)
	}
}

func TestPickcodeToIDMatchesKnownValues(t *testing.T) {
	cases := map[string]int64{
		"fcsp4r234yw7xxruop": 3459336261016225400,
		"d1zqlj587izefxy9z":  3459345209119213280,
		"csh94qnu7w60jdboh":  3459345717133313095,
		"d1zqizr1oozr1xy9z":  3459347385585501662,
	}
	for pickcode, want := range cases {
		if got := FileIDFromPickcode(pickcode); got != want {
			t.Fatalf("pickcode %s 解码错误：got=%d want=%d", pickcode, got, want)
		}
	}
}

func TestLifeEventsSinceUsesEventIDBeforeTimestamp(t *testing.T) {
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			offset := request.URL.Query().Get("offset")
			body := `{"state":true,"data":{"count":3,"list":[{"id":12,"type":17,"update_time":100},{"id":11,"type":17,"update_time":50}]}}`
			if offset == "2" {
				body = `{"state":true,"data":{"count":3,"list":[{"id":10,"type":17,"update_time":40}]}}`
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    request,
			}, nil
		})},
	}
	client.skipThrottle = true

	events, lastID, _, err := client.LifeEventsSince(context.Background(), 10, 80)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].ID != 12 || events[1].ID != 11 {
		t.Fatalf("delayed events were lost: events=%+v", events)
	}
	if lastID != 12 {
		t.Fatalf("lastID=%d want=12", lastID)
	}
}

func TestLoginInfoSpaceUsageSupportsNestedSpaceInfo(t *testing.T) {
	resp := map[string]any{
		"state": true,
		"data": map[string]any{
			"space_info": map[string]any{
				"all_use":   map[string]any{"size_format": "27.25GB"},
				"all_total": map[string]any{"size_format": "2.01TB"},
			},
		},
	}
	used, total := loginInfoSpaceUsage(resp)
	if used != "27.25GB" || total != "2.01TB" {
		t.Fatalf("空间解析错误：used=%q total=%q", used, total)
	}
}

func TestLoginInfoSpaceUsageSupportsOfficialRTSpaceInfo(t *testing.T) {
	resp := map[string]any{
		"state": true,
		"data": map[string]any{
			"rt_space_info": map[string]any{
				"all_use":   map[string]any{"size_format": "27.25GB"},
				"all_total": map[string]any{"size_format": "2.01TB"},
			},
		},
	}
	used, total := loginInfoSpaceUsage(resp)
	if used != "27.25GB" || total != "2.01TB" {
		t.Fatalf("rt_space_info space parse mismatch: used=%q total=%q", used, total)
	}
}

func TestLoginInfoSpaceUsageSupportsTopLevelSpaceInfo(t *testing.T) {
	resp := map[string]any{
		"state": true,
		"space_info": map[string]any{
			"all_use":   map[string]any{"size": "95.52TB"},
			"all_total": map[string]any{"size": "100.08TB"},
		},
	}
	used, total := loginInfoSpaceUsage(resp)
	if used != "95.52TB" || total != "100.08TB" {
		t.Fatalf("顶层空间解析错误：used=%q total=%q", used, total)
	}
}

func TestLoginInfoSpaceUsageSupportsListData(t *testing.T) {
	resp := map[string]any{
		"state": true,
		"data": []any{
			map[string]any{
				"space_info": map[string]any{
					"all_use":   map[string]any{"size_format": "619.75TB"},
					"all_total": map[string]any{"size_format": "12.22TB"},
				},
			},
		},
	}
	used, total := loginInfoSpaceUsage(resp)
	if used != "619.75TB" || total != "12.22TB" {
		t.Fatalf("列表空间解析错误：used=%q total=%q", used, total)
	}
}

func TestBindDownloadTreePathsBuildsPaths(t *testing.T) {
	root := Entry{ID: 100, Name: "CMS", Path: "/CMS", IsDir: true}
	dirs := []Entry{
		{ID: 101, ParentID: 100, Name: "Season 1", IsDir: true},
		{ID: 102, ParentID: 101, Name: "Extras", IsDir: true},
	}
	files := []Entry{
		{ID: 201, ParentID: 100, Name: "movie.mkv", Pickcode: "a123"},
		{ID: 202, ParentID: 102, Name: "clip.mp4", Pickcode: "b123"},
	}
	if err := bindDownloadTreePaths(root, dirs, files); err != nil {
		t.Fatal(err)
	}
	if dirs[0].Path != "/CMS/Season 1" || dirs[1].Path != "/CMS/Season 1/Extras" {
		t.Fatalf("目录路径绑定错误：%+v", dirs)
	}
	if files[0].Path != "/CMS/movie.mkv" || files[1].Path != "/CMS/Season 1/Extras/clip.mp4" {
		t.Fatalf("文件路径绑定错误：%+v", files)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestWebInfoByIDPreservesRequestedIDWhenResponseOmitsCID(t *testing.T) {
	const requestedID int64 = 123456789
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "webapi.115.com" || request.URL.Path != "/category/get" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			if got := request.URL.Query().Get("cid"); got != "123456789" {
				t.Fatalf("unexpected cid: %q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"n":"目录","pc":"pickcode"}}`)),
				Request:    request,
			}, nil
		})},
	}

	entry, err := client.WebInfoByID(context.Background(), requestedID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.ID != requestedID || !entry.IsDir || entry.Name != "目录" || entry.Pickcode != "pickcode" {
		t.Fatalf("unexpected entry: %+v", entry)
	}
}

func TestWebInfoByIDKeepsResponseID(t *testing.T) {
	const requestedID int64 = 123456789
	const responseID int64 = 987654321
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"cid":"987654321","n":"directory"}}`)),
				Request:    request,
			}, nil
		})},
	}

	entry, err := client.WebInfoByID(context.Background(), requestedID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.ID != responseID {
		t.Fatalf("entry.ID = %d, want response ID %d", entry.ID, responseID)
	}
}

func TestOpenInfoPreservesRequestedIDWhenResponseOmitsID(t *testing.T) {
	const requestedID int64 = 123456789
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/folder/get_info" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			if got := request.URL.Query().Get("file_id"); got != "123456789" {
				t.Fatalf("unexpected file_id: %q", got)
			}
			if got := request.Header.Get("Authorization"); got != "Bearer token" {
				t.Fatalf("unexpected authorization header: %q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"n":"directory","pc":"pickcode"}}`)),
				Request:    request,
			}, nil
		})},
	}

	entry, err := client.OpenInfo(context.Background(), "token", "", requestedID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.ID != requestedID || !entry.IsDir || entry.Name != "directory" || entry.Pickcode != "pickcode" {
		t.Fatalf("unexpected entry: %+v", entry)
	}
}

func TestOpenInfoKeepsResponseID(t *testing.T) {
	const requestedID int64 = 123456789
	const responseID int64 = 987654321
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"cid":"987654321","n":"directory"}}`)),
				Request:    request,
			}, nil
		})},
	}

	entry, err := client.OpenInfo(context.Background(), "token", "", requestedID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.ID != responseID {
		t.Fatalf("entry.ID = %d, want response ID %d", entry.ID, responseID)
	}
}

func TestOpenInfoCachesRepeatedPathLoads(t *testing.T) {
	requests := 0
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			requests++
			if request.URL.Host != "proapi.115.com" || request.URL.Path != "/open/folder/get_info" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			if got := request.URL.Query().Get("path"); got != "/Flowpan" {
				t.Fatalf("path=%q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"cid":"321","n":"Flowpan"}}`)),
				Request:    request,
			}, nil
		})},
	}

	if entry, err := client.OpenInfo(context.Background(), "token", "/Flowpan", 0); err != nil || entry.ID != 321 {
		t.Fatalf("first OpenInfo entry=%+v err=%v", entry, err)
	}
	if entry, err := client.OpenInfo(context.Background(), "token", "/Flowpan", 0); err != nil || entry.ID != 321 {
		t.Fatalf("second OpenInfo entry=%+v err=%v", entry, err)
	}
	if requests != 1 {
		t.Fatalf("requests=%d, want 1", requests)
	}
}

func TestAppDirIDAndListAllUseIPadEndpoint(t *testing.T) {
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.LoadCookieString("UID=123456; CID=cid; SEID=seid"); err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	var paths []string
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		paths = append(paths, request.URL.Path)
		if request.URL.Host != "proapi.115.com" {
			t.Fatalf("unexpected host: %s", request.URL)
		}
		if got := request.Header.Get("User-Agent"); !strings.HasPrefix(got, "UPad/") {
			t.Fatalf("unexpected User-Agent: %q", got)
		}
		switch request.URL.Path {
		case "/115ipad/files/getid":
			if got := request.URL.Query().Get("path"); got != "/Flowpan" {
				t.Fatalf("path query=%q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"id":"321"}`)),
				Request:    request,
			}, nil
		case "/115ipad/files":
			if got := request.URL.Query().Get("cid"); got != "321" {
				t.Fatalf("cid query=%q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"count":1,"data":[{"fid":"11","pid":"321","fn":"child.mkv","fc":"1","pc":"pick","sha1":"abc","fs":"9"}]}`)),
				Request:    request,
			}, nil
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
		return nil, nil
	})

	id, err := client.AppDirID(context.Background(), "ipad", "/Flowpan")
	if err != nil {
		t.Fatal(err)
	}
	if id != 321 {
		t.Fatalf("id=%d", id)
	}
	items, err := client.AppListAll(context.Background(), "ipad", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != 11 || items[0].ParentID != 321 || items[0].Name != "child.mkv" || items[0].IsDir {
		t.Fatalf("unexpected items: %+v", items)
	}
	if strings.Join(paths, "\n") != "/115ipad/files/getid\n/115ipad/files" {
		t.Fatalf("unexpected paths: %v", paths)
	}
}

func TestAppDirIDRetriesIPadIOSAfterLoginExpired(t *testing.T) {
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.LoadCookieString("UID=123456; CID=cid; SEID=seid"); err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	var paths []string
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		paths = append(paths, request.URL.Path)
		if request.URL.Host != "proapi.115.com" {
			t.Fatalf("unexpected host: %s", request.URL)
		}
		if got := request.Header.Get("User-Agent"); !strings.HasPrefix(got, "UPad/") {
			t.Fatalf("unexpected User-Agent: %q", got)
		}
		switch request.URL.Path {
		case "/115ipad/files/getid":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":false,"code":990001,"msg":"登录超时，请重新登录"}`)),
				Request:    request,
			}, nil
		case "/ios/files/getid":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"id":"654"}`)),
				Request:    request,
			}, nil
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
		return nil, nil
	})

	id, err := client.AppDirID(context.Background(), "ipad", "/Flowpan")
	if err != nil {
		t.Fatal(err)
	}
	if id != 654 {
		t.Fatalf("id=%d", id)
	}
	if strings.Join(paths, "\n") != "/115ipad/files/getid\n/ios/files/getid" {
		t.Fatalf("unexpected paths: %v", paths)
	}
}

func TestAppListAllRetriesIPadIOSAfterLoginExpired(t *testing.T) {
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := client.LoadCookieString("UID=123456; CID=cid; SEID=seid"); err != nil {
		t.Fatal(err)
	}
	client.skipThrottle = true
	var paths []string
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		paths = append(paths, request.URL.Path)
		if request.URL.Host != "proapi.115.com" {
			t.Fatalf("unexpected host: %s", request.URL)
		}
		if got := request.Header.Get("User-Agent"); !strings.HasPrefix(got, "UPad/") {
			t.Fatalf("unexpected User-Agent: %q", got)
		}
		switch request.URL.Path {
		case "/115ipad/files":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":false,"code":990001,"msg":"登录超时，请重新登录"}`)),
				Request:    request,
			}, nil
		case "/ios/files":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"count":1,"data":[{"fid":"12","pid":"654","fn":"child.mkv","fc":"1","pc":"pick","sha1":"abc","fs":"9"}]}`)),
				Request:    request,
			}, nil
		default:
			t.Fatalf("unexpected path: %s", request.URL.Path)
		}
		return nil, nil
	})

	items, err := client.AppListAll(context.Background(), "ipad", 654)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != 12 || items[0].ParentID != 654 || items[0].Name != "child.mkv" || items[0].IsDir {
		t.Fatalf("unexpected items: %+v", items)
	}
	if strings.Join(paths, "\n") != "/115ipad/files\n/ios/files" {
		t.Fatalf("unexpected paths: %v", paths)
	}
}

func TestOpenInfoRejectsEmptySuccessfulResponse(t *testing.T) {
	client := &Client{
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{}}`)),
				Request:    request,
			}, nil
		})},
	}

	entry, err := client.OpenInfo(context.Background(), "token", "", 123456789)
	if err == nil {
		t.Fatalf("expected missing target error, got entry %+v", entry)
	}
}

func TestNormalizeInfoEnvelopeSupportsOpenInfoShape(t *testing.T) {
	entry, err := normalizeInfoEnvelope(map[string]any{
		"data": map[string]any{
			"file_name": "directory",
			"pick_code": "fcsp4r234yw7xxruop",
			"sha1":      "",
			"paths": []any{
				map[string]any{"file_id": "42"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if entry.ID != 3459336261016225400 || entry.ParentID != 42 || !entry.IsDir || entry.Name != "directory" {
		t.Fatalf("unexpected directory entry: %+v", entry)
	}
}

func TestNormalizeInfoEnvelopeSupportsFileSHA1(t *testing.T) {
	entry, err := normalizeInfoEnvelope(map[string]any{
		"data": map[string]any{
			"file_id":   "123",
			"file_name": "video.mkv",
			"file_sha1": "ABC123",
			"size":      "254.34MB",
			"size_byte": "266690620",
			"paths": []any{
				map[string]any{"file_id": "42"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if entry.ID != 123 || entry.ParentID != 42 || entry.IsDir || entry.SHA1 != "ABC123" || entry.Size != 266690620 {
		t.Fatalf("unexpected file entry: %+v", entry)
	}
}

func TestWebDownloadPagesPreferWebAPIEndpoints(t *testing.T) {
	tests := []struct {
		name     string
		wantPath string
		request  func(*Client) error
	}{
		{
			name:     "files",
			wantPath: "/files/downfiles",
			request: func(client *Client) error {
				_, _, err := client.webDownloadFilesPage(context.Background(), "root-pickcode", 1, 5000)
				return err
			},
		},
		{
			name:     "folders",
			wantPath: "/files/downfolders",
			request: func(client *Client) error {
				_, _, err := client.webDownloadFoldersPage(context.Background(), "root-pickcode", 1, 5000)
				return err
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var paths []string
			client := &Client{
				skipThrottle: true,
				httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
					paths = append(paths, request.URL.Path)
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"list":[],"has_next_page":false}}`)),
						Request:    request,
					}, nil
				})},
			}

			if err := test.request(client); err != nil {
				t.Fatal(err)
			}
			if len(paths) != 1 || paths[0] != test.wantPath {
				t.Fatalf("request paths = %v, want only %s", paths, test.wantPath)
			}
		})
	}
}

func TestWebDownloadFilesPageReadsFileName(t *testing.T) {
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":true,"data":{"list":[{"pid":"100","fn":"movie.zh.srt","pc":"fcsp4r234yw7xxruop","sha1":"abc","fs":"9"}],"has_next_page":false}}`)),
				Request:    request,
			}, nil
		})},
	}

	items, hasNext, err := client.webDownloadFilesPage(context.Background(), "root-pickcode", 1, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if hasNext {
		t.Fatal("不应存在下一页")
	}
	if len(items) != 1 || items[0].Name != "movie.zh.srt" || items[0].ParentID != 100 || items[0].Pickcode != "fcsp4r234yw7xxruop" {
		t.Fatalf("downfiles 文件名解析错误：%+v", items)
	}
}

func TestWebDownloadPageErrorIncludesEndpointAndQuery(t *testing.T) {
	const pickcode = "bin5eyt01i6xi8407"
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":false,"msg":"参数错误。"}`)),
				Request:    request,
			}, nil
		})},
	}

	_, err := client.webDownloadPage(context.Background(), webDownloadFilesURL, pickcode, 2, 5000)
	if err == nil {
		t.Fatal("expected endpoint context error")
	}
	text := err.Error()
	for _, want := range []string{
		"endpoint=webapi.115.com/files/downfiles",
		"page=2",
		"per_page=5000",
		"pickcode=",
		"8407",
		"参数错误。",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("error %q missing %q", text, want)
		}
	}
	if strings.Contains(text, pickcode) {
		t.Fatalf("pickcode was not masked: %s", text)
	}
}

func TestWebFileSkimErrorIncludesEndpointAndIDSummary(t *testing.T) {
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"state":false,"msg":"参数错误。"}`)),
				Request:    request,
			}, nil
		})},
	}

	_, err := client.WebFileSkim(context.Background(), []int64{11, 12, 13})
	if err == nil {
		t.Fatal("expected endpoint context error")
	}
	text := err.Error()
	for _, want := range []string{
		"endpoint=webapi.115.com/files/file",
		"form=file_id=count:3,first:11,last:13",
		"参数错误。",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("error %q missing %q", text, want)
		}
	}
}

func TestWebFileSkimSplitsLargeIDList(t *testing.T) {
	var batchSizes []int
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != "webapi.115.com" || request.URL.Path != "/files/file" {
				t.Fatalf("unexpected request URL: %s", request.URL)
			}
			if err := request.ParseForm(); err != nil {
				t.Fatal(err)
			}
			ids := strings.Split(request.Form.Get("file_id"), ",")
			batchSizes = append(batchSizes, len(ids))
			if len(ids) > webFileSkimBatchSize {
				t.Fatalf("batch too large: %d", len(ids))
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(webFileSkimResponse(ids))),
				Request:    request,
			}, nil
		})},
	}

	ids := make([]int64, 2501)
	for index := range ids {
		ids[index] = int64(index + 1)
	}
	entries, err := client.WebFileSkim(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(ids) {
		t.Fatalf("entries=%d want=%d", len(entries), len(ids))
	}
	if got := fmt.Sprint(batchSizes); got != "[1000 1000 501]" {
		t.Fatalf("batch sizes=%s", got)
	}
}

func TestWebFileSkimRetriesParameterErrorWithSmallerBatches(t *testing.T) {
	var batchSizes []int
	client := &Client{
		skipThrottle: true,
		httpClient: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if err := request.ParseForm(); err != nil {
				t.Fatal(err)
			}
			ids := strings.Split(request.Form.Get("file_id"), ",")
			batchSizes = append(batchSizes, len(ids))
			body := webFileSkimResponse(ids)
			if len(ids) > 500 {
				body = `{"state":false,"msg":"参数错误。"}`
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    request,
			}, nil
		})},
	}

	ids := make([]int64, 1000)
	for index := range ids {
		ids[index] = int64(index + 1)
	}
	entries, err := client.WebFileSkim(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(ids) {
		t.Fatalf("entries=%d want=%d", len(entries), len(ids))
	}
	if got := fmt.Sprint(batchSizes); got != "[1000 500 500]" {
		t.Fatalf("batch sizes=%s", got)
	}
}

func webFileSkimResponse(ids []string) string {
	var builder strings.Builder
	builder.WriteString(`{"state":true,"data":[`)
	for index, id := range ids {
		if index > 0 {
			builder.WriteByte(',')
		}
		fmt.Fprintf(&builder, `{"fid":"%s","fn":"file-%s.mkv","sha1":"sha%s"}`, id, id, id)
	}
	builder.WriteString(`]}`)
	return builder.String()
}
