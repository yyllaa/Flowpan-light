package service

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"flowpan/app/core"
)

func TestFNTVResolveLogsCacheHitWithoutCloud(t *testing.T) {
	var logs []string
	f := &Flowpan{config: core.Config{}, logf: func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }}
	pc, ua := "abc12345678901234", "trim_player"
	key := playbackRedirectCacheKey(f.PlaybackDirectURLCacheScope("", false), pc, ua, "fntv")
	savePlaybackRedirect(key, PlaybackRedirect{URL: "https://cdn.test/movie?t=4102444800&token=private", Mode: "main115", Pickcode: pc})
	t.Cleanup(func() { deletePlaybackRedirect(key) })
	got, err := f.PlaybackRedirectURL(context.Background(), pc, ua, "fntv")
	if err != nil || got.URL == "" {
		t.Fatalf("cached resolve failed: %v", err)
	}
	joined := strings.Join(logs, "\n")
	for _, want := range []string{"[fntv][resolve] success", "cache=hit layer=playback", "mode=main115", "ua=\"trim_player\"", "duration="} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s: %s", want, joined)
		}
	}
	if strings.Contains(joined, "token=") {
		t.Fatal("signed URL leaked")
	}
	t.Log("FNTV_CACHE_LOG_PASS: actual playback-cache hit; no client/network needed; UA and duration; URL excluded")
}

func TestFNTVResolveLogsSharedAndFailure(t *testing.T) {
	var logs []string
	f := &Flowpan{config: core.Config{}, logf: func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }}
	pc, ua := "abc1234567890logs", "trim_player"
	key := playbackRedirectCacheKey(f.PlaybackDirectURLCacheScope("", false), pc, ua, "fntv")
	call := &inflightCall[PlaybackRedirect]{done: make(chan struct{}), value: PlaybackRedirect{URL: "https://cdn.test/shared", Mode: "main115"}}
	close(call.done)
	playbackRedirectGroup.mu.Lock()
	if playbackRedirectGroup.calls == nil {
		playbackRedirectGroup.calls = map[string]*inflightCall[PlaybackRedirect]{}
	}
	playbackRedirectGroup.calls[key] = call
	playbackRedirectGroup.mu.Unlock()
	t.Cleanup(func() {
		playbackRedirectGroup.mu.Lock()
		delete(playbackRedirectGroup.calls, key)
		playbackRedirectGroup.mu.Unlock()
	})
	if _, err := f.PlaybackRedirectURL(context.Background(), pc, ua, "fntv"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.PlaybackRedirectURL(context.Background(), "invalid", ua, "fntv"); err == nil {
		t.Fatal("expected invalid pickcode failure")
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "cache=shared layer=playback") || !strings.Contains(joined, "[fntv][resolve] failed pickcode=invalid cache=miss") {
		t.Fatalf("wrong cache evidence: %s", joined)
	}
	t.Log("FNTV_SHARED_LOG_PASS: in-flight reuse distinguished from cache hit; invalid-pickcode miss/failure; no network")
}
