package p115

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type downloadRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn downloadRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func TestCookieDownloadURLUsesEncryptedWindowsRoute(t *testing.T) {
	const (
		pickcode  = "a1234567890abcd"
		userAgent = "Lavf/59.27.100"
		directURL = "https://cdn.example/file.mkv?t=4102444800"
	)
	client := newDownloadTestClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Scheme != "https" || request.URL.Path != "/os_windows/2.0/ufile/downurl" {
			t.Fatalf("unexpected request URL: %s", request.URL)
		}
		if got := request.URL.Query().Get("k_ec"); got != ecdhUploadToken(0) {
			t.Fatalf("unexpected k_ec: %q", got)
		}
		if got := request.Header.Get("User-Agent"); got != userAgent {
			t.Fatalf("unexpected User-Agent: %q", got)
		}
		assertWindowsDownloadRequestBody(t, request, pickcode, 123)
		return encryptedDownloadResponse(t, request, http.StatusOK, `{"state":true,"data":{"1":{"url":{"url":"`+directURL+`"}}}}`), nil
	})
	clearDownloadTestCache(t, pickcode, userAgent)

	got, err := client.CookieDownloadURL(context.Background(), pickcode, userAgent)
	if err != nil {
		t.Fatal(err)
	}
	if got != directURL {
		t.Fatalf("direct URL = %q, want %q", got, directURL)
	}
}

func TestCookieDownloadURLFreshBypassesRedirectCache(t *testing.T) {
	const (
		pickcode  = "a1234567890fresh"
		userAgent = "PlayerUA"
	)
	requests := 0
	client := newDownloadTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests++
		directURL := fmt.Sprintf("https://cdn.example/fresh-%d.mkv?t=4102444800", requests)
		return encryptedDownloadResponse(t, request, http.StatusOK, `{"state":true,"data":{"1":{"url":{"url":"`+directURL+`"}}}}`), nil
	})
	clearDownloadTestCache(t, pickcode, userAgent)

	first, err := client.CookieDownloadURL(context.Background(), pickcode, userAgent)
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.CookieDownloadURLFresh(context.Background(), pickcode, userAgent)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 2 || first == second {
		t.Fatalf("fresh redirect should bypass cache: requests=%d first=%q second=%q", requests, first, second)
	}
}

func TestCookieDownloadURLReusesRedirectCache(t *testing.T) {
	const (
		pickcode  = "a1234567890cache"
		userAgent = "PlayerUA"
		directURL = "https://cdn.example/cached.mkv?t=4102444800"
	)
	requests := 0
	client := newDownloadTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests++
		return encryptedDownloadResponse(t, request, http.StatusOK, `{"state":true,"data":{"1":{"url":{"url":"`+directURL+`"}}}}`), nil
	})
	clearDownloadTestCache(t, pickcode, userAgent)

	first, err := client.CookieDownloadURL(context.Background(), pickcode, userAgent)
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.CookieDownloadURL(context.Background(), pickcode, userAgent)
	if err != nil {
		t.Fatal(err)
	}
	if first != directURL || second != directURL {
		t.Fatalf("unexpected direct URLs: first=%q second=%q", first, second)
	}
	if requests != 1 {
		t.Fatalf("cached redirect should avoid duplicate 115 requests, got %d", requests)
	}
}

func TestOpenDownloadURLAcceptsEncryptedResponse(t *testing.T) {
	const (
		pickcode  = "a1234567890open"
		userAgent = "Lavf/59.27.100"
		directURL = "https://cdn.example/open.mkv?t=4102444800"
	)
	client := newDownloadTestClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Scheme != "https" || request.URL.Path != "/open/ufile/downurl" {
			t.Fatalf("unexpected request URL: %s", request.URL)
		}
		if got := request.Header.Get("Authorization"); got != "Bearer open-token" {
			t.Fatalf("unexpected Authorization: %q", got)
		}
		if got := request.Header.Get("User-Agent"); got != userAgent {
			t.Fatalf("unexpected User-Agent: %q", got)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatal(err)
		}
		form, err := url.ParseQuery(string(body))
		if err != nil {
			t.Fatal(err)
		}
		if got := form.Get("pick_code"); got != pickcode {
			t.Fatalf("unexpected pick_code: %q", got)
		}
		return encryptedDownloadResponse(t, request, http.StatusOK, `{"state":true,"data":{"1":{"url":{"url":"`+directURL+`"}}}}`), nil
	})
	clearDownloadTestCache(t, pickcode, userAgent)

	got, err := client.OpenDownloadURL(context.Background(), "open-token", pickcode, userAgent)
	if err != nil {
		t.Fatal(err)
	}
	if got != directURL {
		t.Fatalf("direct URL = %q, want %q", got, directURL)
	}
}

func TestCookieDownloadURLFallsBackToAndroid(t *testing.T) {
	const (
		pickcode  = "a1234567890abce"
		userAgent = "PlayerUA"
		directURL = "https://cdn.example/fallback.mkv?t=4102444800"
	)
	var paths []string
	client := newDownloadTestClient(t, func(request *http.Request) (*http.Response, error) {
		paths = append(paths, request.URL.Path)
		if got := request.Header.Get("User-Agent"); got != userAgent {
			t.Fatalf("unexpected User-Agent: %q", got)
		}
		switch request.URL.Path {
		case "/os_windows/2.0/ufile/downurl":
			return downloadResponse(request, http.StatusServiceUnavailable, "temporarily unavailable"), nil
		case "/android/2.0/ufile/download":
			if request.URL.Scheme != "https" {
				t.Fatalf("Android fallback must use HTTPS: %s", request.URL)
			}
			assertAndroidDownloadRequestBody(t, request, pickcode, 123)
			return encryptedDownloadResponse(t, request, http.StatusOK, `{"state":true,"data":{"1":{"url":{"url":"`+directURL+`"}}}}`), nil
		default:
			t.Fatalf("unexpected request path: %s", request.URL.Path)
			return nil, nil
		}
	})
	clearDownloadTestCache(t, pickcode, userAgent)

	got, err := client.CookieDownloadURL(context.Background(), pickcode, userAgent)
	if err != nil {
		t.Fatal(err)
	}
	if got != directURL {
		t.Fatalf("direct URL = %q, want %q", got, directURL)
	}
	wantPaths := []string{"/os_windows/2.0/ufile/downurl", "/android/2.0/ufile/download"}
	if strings.Join(paths, ",") != strings.Join(wantPaths, ",") {
		t.Fatalf("request paths = %v, want %v", paths, wantPaths)
	}
}

func TestCookieDownloadURLDoesNotFallbackWhenFileIsMissing(t *testing.T) {
	for index, code := range []int64{50015, 4100026} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			pickcode := "a1234567890abc" + string(rune('f'+index))
			const userAgent = "PlayerUA"
			var paths []string
			client := newDownloadTestClient(t, func(request *http.Request) (*http.Response, error) {
				paths = append(paths, request.URL.Path)
				body := `{"state":false,"errno":` + fmt.Sprint(code) + `,"error":"file missing"}`
				return encryptedDownloadResponse(t, request, http.StatusOK, body), nil
			})
			clearDownloadTestCache(t, pickcode, userAgent)

			_, err := client.CookieDownloadURL(context.Background(), pickcode, userAgent)
			if !IsFileNotFoundError(err) {
				t.Fatalf("expected typed missing error, got %v", err)
			}
			if len(paths) != 1 || paths[0] != "/os_windows/2.0/ufile/downurl" {
				t.Fatalf("request paths = %v, expected only Windows route", paths)
			}
		})
	}
}

func TestWarmDownloadConnectionUsesWindowsRoute(t *testing.T) {
	var requestURL *url.URL
	client := newDownloadTestClient(t, func(request *http.Request) (*http.Response, error) {
		requestURL = request.URL
		return downloadResponse(request, http.StatusMethodNotAllowed, ""), nil
	})
	if err := client.WarmDownloadConnection(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if requestURL == nil || requestURL.Scheme != "https" || requestURL.Path != "/os_windows/2.0/ufile/downurl" {
		t.Fatalf("unexpected warm URL: %v", requestURL)
	}
}

func TestIsFileNotFoundErrorUsesAPICodes(t *testing.T) {
	for _, code := range []int64{20018, 31003, 50003, 50015, 70005, 70008, 90008, 430004, 4100026} {
		err := &APIError{Code: code, Message: "missing"}
		if !IsFileNotFoundError(err) {
			t.Fatalf("code %d should be classified as missing", code)
		}
	}
	if IsFileNotFoundError(&APIError{Code: 50028, Message: "file too large"}) {
		t.Fatal("file-too-large error must not be classified as missing")
	}
	if !IsFileNotFoundError(errors.New("文件不存在或已删除。")) {
		t.Fatal("legacy missing text should remain supported")
	}
}

func TestCookieDownloadFallbackStopsWithCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if shouldFallbackCookieDownload(ctx, errors.New("temporary")) {
		t.Fatal("canceled request must not start a fallback")
	}
	if shouldFallbackCookieDownload(context.Background(), context.DeadlineExceeded) {
		t.Fatal("deadline error must not start a fallback")
	}
}

func TestCookieDownloadFallbackSkipsDefinitiveErrors(t *testing.T) {
	for _, code := range []int64{911, 50028, 50038, 590075, 70004, 990001, 40101009, 40101010, 40101017} {
		if shouldFallbackCookieDownload(context.Background(), &APIError{Code: code}) {
			t.Fatalf("API code %d must not start a fallback", code)
		}
	}
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests} {
		if shouldFallbackCookieDownload(context.Background(), &downloadHTTPError{StatusCode: status}) {
			t.Fatalf("HTTP %d must not start a fallback", status)
		}
	}
	if !shouldFallbackCookieDownload(context.Background(), &downloadHTTPError{StatusCode: http.StatusServiceUnavailable}) {
		t.Fatal("HTTP 503 should allow the Android fallback")
	}
}

func TestCookieDownloadURLKeepsPrimaryErrorWhenFallbackDisagrees(t *testing.T) {
	const (
		pickcode  = "a1234567890conflict"
		userAgent = "PlayerUA"
	)
	client := newDownloadTestClient(t, func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/os_windows/2.0/ufile/downurl":
			return downloadResponse(request, http.StatusServiceUnavailable, "temporary"), nil
		case "/android/2.0/ufile/download":
			return encryptedDownloadResponse(t, request, http.StatusOK, `{"state":false,"errno":50015,"error":"file missing"}`), nil
		default:
			t.Fatalf("unexpected request path: %s", request.URL.Path)
			return nil, nil
		}
	})
	clearDownloadTestCache(t, pickcode, userAgent)

	_, err := client.CookieDownloadURL(context.Background(), pickcode, userAgent)
	if err == nil {
		t.Fatal("expected both routes to fail")
	}
	if IsFileNotFoundError(err) {
		t.Fatalf("Android's conflicting 50015 must not override the Windows error: %v", err)
	}
	var httpErr *downloadHTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected wrapped Windows HTTP 503, got %v", err)
	}
}

func TestDownloadURLHeadersPreservesEmptyUserAgent(t *testing.T) {
	headers := downloadURLHeaders("  ")
	value, ok := headers["User-Agent"]
	if !ok || value != "" {
		t.Fatalf("empty User-Agent must be explicit: %#v", headers)
	}
}

func TestNormalizeWindowsDownloadPickcode(t *testing.T) {
	cases := map[string]string{
		"a1234567890abcd":    "a1234567890abcd",
		"fah4ht9":            "a4h4t9",
		"fb3cw7he":           "a90hgqn",
		"fcslgudzefee5xry03": "akq749mc1ccldho5u",
		"fedbfhbgdppbgd3333": "akgsjgok55gokhhhh",
	}
	for input, want := range cases {
		got, err := normalizeWindowsDownloadPickcode(input)
		if err != nil {
			t.Fatalf("normalize %q: %v", input, err)
		}
		if got != want {
			t.Fatalf("normalize %q = %q, want %q", input, got, want)
		}
	}
}

func TestDownloadURLFromDownloadDataSkipsNonURLFields(t *testing.T) {
	data := map[string]any{
		"metadata": map[string]any{"url": "1"},
		"file": map[string]any{
			"url": map[string]any{"url": "https://cdn.example/video.mkv"},
		},
	}
	if got := downloadURLFromDownloadData(data); got != "https://cdn.example/video.mkv" {
		t.Fatalf("unexpected direct URL: %q", got)
	}
}

func newDownloadTestClient(t *testing.T, roundTrip downloadRoundTripFunc) *Client {
	t.Helper()
	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient.Transport = roundTrip
	client.skipThrottle = true
	if err := client.LoadCookieString("UID=123_test; CID=cid; SEID=seid; KID=kid"); err != nil {
		t.Fatal(err)
	}
	return client
}

func assertWindowsDownloadRequestBody(t *testing.T, request *http.Request, pickcode string, userID int64) {
	t.Helper()
	ciphertext, err := io.ReadAll(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := uploadAESDecrypt(ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(plain), "&") {
		t.Fatalf("encrypted form must retain trailing &: %q", plain)
	}
	form, err := url.ParseQuery(strings.TrimSuffix(string(plain), "&"))
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(struct {
		Pickcode string `json:"pickcode"`
		UserID   int64  `json:"user_id"`
	}{Pickcode: pickcode, UserID: userID})
	if got, want := form.Get("data"), rsaEncrypt115(payload); got != want {
		t.Fatal("unexpected RSA request data")
	}
}

func assertAndroidDownloadRequestBody(t *testing.T, request *http.Request, pickcode string, userID int64) {
	t.Helper()
	body, err := io.ReadAll(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(struct {
		Pickcode string `json:"pick_code"`
		UserID   int64  `json:"user_id"`
	}{Pickcode: pickcode, UserID: userID})
	if got, want := form.Get("data"), rsaEncrypt115(payload); got != want {
		t.Fatal("unexpected Android RSA request data")
	}
}

func encryptedDownloadResponse(t *testing.T, request *http.Request, status int, body string) *http.Response {
	t.Helper()
	encrypted, err := uploadAESEncrypt([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return downloadResponse(request, status, string(encrypted))
}

func downloadResponse(request *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    request,
	}
}

func clearDownloadTestCache(t *testing.T, pickcode string, userAgent string) {
	t.Helper()
	suffix := "\x00" + strings.ToLower(strings.TrimSpace(pickcode)) + "\x00" + normalizeRedirectUserAgent(userAgent)
	clear := func() {
		for key := range redirectCache.values {
			if strings.HasSuffix(key, suffix) {
				delete(redirectCache.values, key)
				delete(redirectCache.inflight, key)
			}
		}
	}
	redirectCache.Lock()
	clear()
	redirectCache.Unlock()
	t.Cleanup(func() {
		redirectCache.Lock()
		clear()
		redirectCache.Unlock()
	})
}
