package service

import (
	"context"
	"testing"
	"time"
)

func TestSub115RedirectCacheRoundTrip(t *testing.T) {
	key := sub115RedirectCacheKey(1001, "/Flowpan", "ABC123", "Lavf/59.27.100")
	want := PlaybackRedirect{
		URL:            "https://example.com/demo.mkv",
		Mode:           sub115Mode,
		Pickcode:       "subpick",
		SourcePickcode: "abc123",
	}
	saveSub115PlaybackRedirect(key, want)
	got, ok := cachedSub115PlaybackRedirect(key)
	if !ok {
		t.Fatal("expected redirect cache hit")
	}
	if got.URL != want.URL || got.Mode != want.Mode || got.Pickcode != want.Pickcode || got.SourcePickcode != want.SourcePickcode {
		t.Fatalf("unexpected redirect cache: %+v", got)
	}
}

func TestSub115RedirectCacheExpires(t *testing.T) {
	key := "expired-redirect"
	sub115PlaybackRedirectCache.Lock()
	sub115PlaybackRedirectCache.items[key] = sub115PlaybackRedirectCacheEntry{
		redirect:  PlaybackRedirect{URL: "https://expired"},
		expiresAt: time.Now().Add(-time.Second),
	}
	sub115PlaybackRedirectCache.Unlock()
	if _, ok := cachedSub115PlaybackRedirect(key); ok {
		t.Fatal("expected expired redirect cache miss")
	}
}

func TestSub115RedirectCacheKeyNormalizesUserAgent(t *testing.T) {
	left := sub115RedirectCacheKey(7, "/Flowpan", "ABC123", "  Lavf/59.27.100  ")
	right := sub115RedirectCacheKey(7, "/Flowpan", "abc123", "lavf/59.27.100")
	if left != right {
		t.Fatalf("expected normalized cache keys to match: %q != %q", left, right)
	}
}

func TestPlaybackRedirectCacheKeySeparatesPlaybackIdentity(t *testing.T) {
	left := playbackRedirectCacheKey("main115:cookie:test", "ABC123", "PlayerUA", "device=device-a")
	right := playbackRedirectCacheKey("main115:cookie:test", "ABC123", "PlayerUA", "device=device-b")
	if left == right {
		t.Fatalf("different playback identities must not share a redirect cache key: %q", left)
	}
}

func TestPlaybackRedirectCacheRoundTrip(t *testing.T) {
	key := playbackRedirectCacheKey("main115:cookie:test", "ABC123", "Player UA")
	want := PlaybackRedirect{
		URL:            "https://example.com/movie.mkv?t=4102444800",
		Mode:           "main115",
		Pickcode:       "abc123",
		SourcePickcode: "abc123",
	}
	savePlaybackRedirect(key, want)
	got, ok := cachedPlaybackRedirect(key)
	if !ok {
		t.Fatal("expected playback redirect cache hit")
	}
	if got.URL != want.URL || got.Mode != want.Mode || got.Pickcode != want.Pickcode {
		t.Fatalf("unexpected redirect cache: %+v", got)
	}
}

func TestPlaybackRedirectCacheRefreshWindowReturnsStaleOnly(t *testing.T) {
	key := "refresh-window"
	want := PlaybackRedirect{URL: "https://example.com/movie.mkv?t=4102444800", Mode: "main115", Pickcode: "abc123"}
	playbackRedirectCache.Lock()
	playbackRedirectCache.items[key] = playbackRedirectCacheEntry{
		redirect:  want,
		refreshAt: time.Now().Add(-time.Second),
		expiresAt: time.Now().Add(time.Hour),
	}
	playbackRedirectCache.Unlock()
	if _, ok := cachedPlaybackRedirect(key); ok {
		t.Fatal("refresh-window entry must miss normal cache")
	}
	stale, expiresAt, ok := stalePlaybackRedirect(key)
	if !ok || stale.URL != want.URL || !playbackRedirectFallbackAllowed(expiresAt) {
		t.Fatalf("expected usable stale redirect, stale=%+v expires=%v ok=%v", stale, expiresAt, ok)
	}
}

func TestPlaybackRedirectGroupSharesResult(t *testing.T) {
	key := "shared-main115"
	start := make(chan struct{})
	release := make(chan struct{})
	done := make(chan PlaybackRedirect, 1)
	go func() {
		got, _ := playbackRedirectGroup.do(context.Background(), key, func() (PlaybackRedirect, error) {
			close(start)
			<-release
			return PlaybackRedirect{URL: "https://example.com/movie.mkv?t=4102444800", Mode: "main115"}, nil
		})
		done <- got
	}()
	<-start
	secondDone := make(chan struct {
		redirect PlaybackRedirect
		err      error
	}, 1)
	secondResolvedOwnRun := make(chan struct{}, 1)
	go func() {
		got, err := playbackRedirectGroup.do(context.Background(), key, func() (PlaybackRedirect, error) {
			secondResolvedOwnRun <- struct{}{}
			return PlaybackRedirect{}, nil
		})
		secondDone <- struct {
			redirect PlaybackRedirect
			err      error
		}{redirect: got, err: err}
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)
	second := <-secondDone
	if second.err != nil || second.redirect.URL == "" {
		t.Fatalf("shared redirect failed: got=%+v err=%v", second.redirect, second.err)
	}
	if first := <-done; first.URL != second.redirect.URL {
		t.Fatalf("shared result mismatch: first=%+v second=%+v", first, second.redirect)
	}
	select {
	case <-secondResolvedOwnRun:
		t.Fatal("second caller should share the first resolve")
	default:
	}
}

func TestSub115RangeSHA1CacheRoundTrip(t *testing.T) {
	key := sub115RangeSHA1CacheKey("abc123", "bytes=0-1023")
	saveSub115RangeSHA1(key, "deadbeef")
	got, ok := cachedSub115RangeSHA1(key)
	if !ok {
		t.Fatal("expected range sha1 cache hit")
	}
	if got != "deadbeef" {
		t.Fatalf("unexpected range sha1 cache: %s", got)
	}
}

func TestSub115RangeSHA1CacheExpires(t *testing.T) {
	key := "expired-range"
	sub115RangeSHA1Cache.Lock()
	sub115RangeSHA1Cache.items[key] = sub115RangeSHA1CacheEntry{
		value:     "old",
		expiresAt: time.Now().Add(-time.Second),
	}
	sub115RangeSHA1Cache.Unlock()
	if _, ok := cachedSub115RangeSHA1(key); ok {
		t.Fatal("expected expired range sha1 cache miss")
	}
}
