package emby

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeEmbyProgressiveMediaSources(t *testing.T) {
	payload := map[string]any{
		"MediaSources": []any{
			map[string]any{"Container": "mkv", "Protocol": "hls"},
			map[string]any{"Container": "m3u8", "Protocol": "hls"},
		},
	}
	if !normalizeEmbyProgressiveMediaSources(payload) {
		t.Fatal("expected progressive media source to be normalized")
	}
	sources := payload["MediaSources"].([]any)
	if got := sources[0].(map[string]any)["Protocol"]; got != "http" {
		t.Fatalf("mkv protocol=%v, want http", got)
	}
	if got := sources[1].(map[string]any)["Protocol"]; got != "hls" {
		t.Fatalf("m3u8 protocol=%v, want hls", got)
	}
}

func TestIsEmbyItemMetadataRequest(t *testing.T) {
	for _, requestPath := range []string{
		"/Users/u1/Items/7",
		"/Users/u1/Items/7/PlaybackInfo",
		"/Items/7",
		"/Items/7/PlaybackInfo",
		"/Items?Ids=7",
	} {
		req := httptest.NewRequest(http.MethodGet, requestPath, nil)
		if !isEmbyItemMetadataRequest(req) {
			t.Fatalf("expected metadata path: %s", requestPath)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mkv", nil)
	if isEmbyItemMetadataRequest(req) {
		t.Fatal("stream path should not be treated as metadata")
	}
}
