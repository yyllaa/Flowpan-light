package fntv

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const fixturePickcode = "abc12345678901234"

func fixtureProxy(t *testing.T, upstream http.HandlerFunc, resolve func(context.Context, string, string) (string, error), scope func() string) *Proxy {
	t.Helper()
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	p, err := NewProxy(Config{TargetURL: server.URL}, resolve, scope)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func streamFixture(file string) string {
	return fmt.Sprintf(`{"code":0,"data":{"file_stream":{"path":%q,"size":9007199254740993},"direct_link_qualities":[{"url":"http://flowpan.test/d/abc12345678901234.mkv","is_m3u8":true,"resolution":"original"},{"url":"/native/transcode"}],"subtitle":"/native/subtitle","session":"native-session"},"extra":"preserved"}`, file)
}

func ticketURL(t *testing.T, p *Proxy, cookie string) string {
	t.Helper()
	r := httptest.NewRequest("POST", "http://proxy.test:8082/v/api/v1/stream?item_id=fixture", strings.NewReader(`{"item":"fixture"}`))
	r.Header.Set("Cookie", cookie)
	r.Header.Set("User-Agent", "API-Agent")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("metadata status=%d body=%s", w.Code, w.Body)
	}
	var data struct {
		Data struct {
			Qualities []struct {
				URL string `json:"url"`
			} `json:"direct_link_qualities"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.Body.String(), "9007199254740993") || !strings.Contains(w.Body.String(), `"subtitle":"/native/subtitle"`) || !strings.Contains(w.Body.String(), `"url":"/native/transcode"`) {
		t.Fatalf("native fields changed: %s", w.Body)
	}
	return data.Data.Qualities[0].URL
}

func TestNativeStreamLazyResolveAndPlayerUA(t *testing.T) {
	calls := 0
	scope := "account-A"
	p := fixtureProxy(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v/api/v1/stream" || r.Header.Get("Cookie") != "auth=fixture" || r.Header.Get("User-Agent") != "API-Agent" || r.Header.Get("Accept-Encoding") != "identity" {
			t.Errorf("native request changed: %s %v", r.URL, r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"item":"fixture"}` {
			t.Errorf("request body=%s", body)
		}
		w.Header().Set("ETag", "native-etag")
		_, _ = io.WriteString(w, streamFixture("/media/strm/影片.mkv.strm"))
	}, func(_ context.Context, pc, ua string) (string, error) {
		calls++
		if pc != fixturePickcode {
			t.Errorf("pickcode=%s", pc)
		}
		return "https://cdn.test/" + ua, nil
	}, func() string { return scope })
	link := ticketURL(t, p, "auth=fixture")
	if !strings.HasPrefix(link, "http://proxy.test:8082"+playPrefix) || calls != 0 {
		t.Fatalf("not lazy: url=%s calls=%d", link, calls)
	}
	for _, ua := range []string{"Player-A", "Player-B"} {
		r := httptest.NewRequest("GET", link, nil)
		r.Header.Set("User-Agent", ua)
		r.Header.Set("Range", "bytes=100-200")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != 302 || w.Header().Get("Location") != "https://cdn.test/"+ua || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("playback=%d %v", w.Code, w.Header())
		}
	}
	scope = "account-B"
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest("GET", link, nil))
	if w.Code != 410 || calls != 2 {
		t.Fatalf("account switch accepted old ticket: %d calls=%d", w.Code, calls)
	}
	t.Log("native auth forwarded; metadata resolves=0; actual player UA preserved; account switch invalidates ticket")
}

func TestNativeResponsesPassThrough(t *testing.T) {
	for _, tc := range []struct {
		name, file, raw string
		status          int
	}{
		{"local media", "/media/strm/local.mkv", "", 200},
		{"other STRM provider", "", strings.ReplaceAll(streamFixture("/any/root/video.strm"), "http://flowpan.test/d/abc12345678901234.mkv", "https://other.test/video.mkv"), 200},
		{"auth denied", "", `{"code":401,"msg":"login required"}`, 401},
		{"native error", "", `{"code":1001,"data":null}`, 200},
		{"invalid json", "", `not-json`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := tc.raw
			if raw == "" {
				raw = streamFixture(tc.file)
			}
			p := fixtureProxy(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); _, _ = io.WriteString(w, raw) }, func(context.Context, string, string) (string, error) {
				t.Fatal("unexpected cloud resolve")
				return "", nil
			}, func() string { return "scope" })
			w := httptest.NewRecorder()
			p.ServeHTTP(w, httptest.NewRequest("POST", "http://proxy/v/api/v1/stream", nil))
			if w.Code != tc.status || w.Body.String() != raw || len(p.tickets) != 0 {
				t.Fatalf("response changed: %d %s", w.Code, w.Body)
			}
		})
	}
}

func TestGzipAndOpaqueResponses(t *testing.T) {
	for _, tc := range []struct {
		name, route string
		raw         []byte
		gzip        bool
		rewritten   bool
	}{
		{"gzip", "/v/api/v1/stream", []byte(streamFixture("/media/strm/影片.mkv.strm")), true, true},
		{"oversize", "/v/api/v1/stream", bytes.Repeat([]byte("x"), maxResponseBytes+20), false, false},
		{"subtitle", "/v/api/v1/subtitle", []byte("subtitle\x00bytes"), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var wire bytes.Buffer
			if tc.gzip {
				gz := gzip.NewWriter(&wire)
				_, _ = gz.Write(tc.raw)
				_ = gz.Close()
			} else {
				wire.Write(tc.raw)
			}
			p := fixtureProxy(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.gzip {
					w.Header().Set("Content-Encoding", "gzip")
				}
				w.Header().Set("ETag", "opaque")
				_, _ = w.Write(wire.Bytes())
			}, func(context.Context, string, string) (string, error) { return "https://cdn.test", nil }, func() string { return "scope" })
			w := httptest.NewRecorder()
			p.ServeHTTP(w, httptest.NewRequest("GET", "http://proxy"+tc.route, nil))
			if tc.rewritten {
				if !strings.Contains(w.Body.String(), playPrefix) || w.Header().Get("Content-Encoding") != "" || w.Header().Get("ETag") != "" {
					t.Fatal("gzip rewrite failed")
				}
			} else if !bytes.Equal(w.Body.Bytes(), wire.Bytes()) {
				t.Fatal("opaque body changed")
			}
		})
	}
}

func TestTicketExpiryAndResolverFailure(t *testing.T) {
	scope := "scope"
	p := fixtureProxy(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, streamFixture("/media/strm/影片.mkv.strm"))
	}, func(context.Context, string, string) (string, error) {
		return "", fmt.Errorf("secret signed URL must not leak")
	}, func() string { return scope })
	link := ticketURL(t, p, "auth=fixture")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest("GET", link, nil))
	if w.Code != 502 || strings.Contains(w.Body.String(), "secret") {
		t.Fatal("resolver failure leaked")
	}
	for id, tk := range p.tickets {
		tk.expires = time.Now().Add(-time.Second)
		p.tickets[id] = tk
	}
	w = httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest("HEAD", link, nil))
	if w.Code != 410 {
		t.Fatal("expired ticket accepted")
	}
	w = httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest("POST", link, nil))
	if w.Code != 405 {
		t.Fatal("write accepted")
	}
}

func TestExistingSTRMURLFormatsWithoutDirectoryMapping(t *testing.T) {
	for _, source := range []string{
		"http://flowpan/d/" + fixturePickcode + ".mkv?/name.mkv",
		"http://flowpan/api/strm/redirect?pickcode=" + fixturePickcode,
		"http://old-host:8080/d/" + fixturePickcode,
	} {
		if got, err := strmPickcode(source); err != nil || got != fixturePickcode {
			t.Fatalf("URL rejected %s %v", got, err)
		}
	}
	for _, source := range []string{"https://other.test/video.mkv", "http://flowpan/d/short.mkv", "file:///d/" + fixturePickcode, "http://user:secret@host/d/" + fixturePickcode, "http://host/d/abc1234567890123%2F"} {
		if _, err := strmPickcode(source); err == nil {
			t.Fatalf("accepted %s", source)
		}
	}
}

func TestPlayerRedirectPreservesRangeAndUA(t *testing.T) {
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "Native-Player" || r.Header.Get("Range") != "bytes=2-4" {
			t.Errorf("player headers changed: %v", r.Header)
		}
		w.Header().Set("Content-Range", "bytes 2-4/10")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, "234")
	}))
	defer cdn.Close()
	p := fixtureProxy(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, streamFixture("/any/existing/library/影片.mkv.strm"))
	}, func(_ context.Context, pc, ua string) (string, error) {
		if ua != "Native-Player" {
			t.Errorf("resolve UA=%s", ua)
		}
		return cdn.URL + "/video.mkv", nil
	}, func() string { return "account" })
	proxy := httptest.NewServer(p)
	defer proxy.Close()
	link := ticketURL(t, p, "auth=fixture")
	link = strings.Replace(link, "http://proxy.test:8082", proxy.URL, 1)
	req, _ := http.NewRequest("GET", link, nil)
	req.Header.Set("User-Agent", "Native-Player")
	req.Header.Set("Range", "bytes=2-4")
	client := &http.Client{Timeout: time.Second * 5}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 206 || string(b) != "234" || resp.Header.Get("Content-Range") != "bytes 2-4/10" {
		t.Fatalf("range response=%d %s", resp.StatusCode, b)
	}
}
