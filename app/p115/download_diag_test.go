package p115

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestInspectDownloadURLCapturesPlaybackHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Range"); got != "bytes=0-0" {
			t.Fatalf("unexpected range: %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "ExoPlayer" {
			t.Fatalf("unexpected user agent: %q", got)
		}
		w.Header().Set("Content-Type", "video/x-matroska")
		w.Header().Set("Content-Length", "1")
		w.Header().Set("Accept-Ranges", "bytes")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte{'x'})
	}))
	defer server.Close()

	client, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient = server.Client()
	info, err := client.InspectDownloadURL(context.Background(), "ABC123", "openapi", server.URL+"?t=4102444800", "ExoPlayer")
	if err != nil {
		t.Fatal(err)
	}
	if info.Pickcode != "abc123" || info.Source != "openapi" || info.StatusCode != http.StatusPartialContent {
		t.Fatalf("unexpected identity/status: %+v", info)
	}
	if info.ContentType != "video/x-matroska" || info.ContentLength != 1 || info.AcceptRanges != "bytes" {
		t.Fatalf("unexpected headers: %+v", info)
	}
	if info.FinalURL == "" || !info.ExpiresAt.Equal(time.Unix(4102444800, 0)) {
		t.Fatalf("unexpected final/expiry: %+v", info)
	}
}
