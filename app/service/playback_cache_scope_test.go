package service

import (
	"testing"

	"flowpan/app/core"
)

func TestPlaybackDirectURLCacheScopeSeparatesCredentialsAndSources(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{CookieString: "UID=1001; CID=first"}}
	cookieScope := flowpan.PlaybackDirectURLCacheScope("", false)

	flowpan.config.CookieString = "UID=1001; CID=second"
	if next := flowpan.PlaybackDirectURLCacheScope("", false); next == cookieScope {
		t.Fatal("changing the main cookie must invalidate the direct URL cache scope")
	}

	flowpan.config.UseOpenAPI = true
	flowpan.config.OpenAppID = 1001
	flowpan.config.OpenAccessToken = "open-token"
	if openScope := flowpan.PlaybackDirectURLCacheScope("", false); openScope == cookieScope {
		t.Fatal("cookie and OpenAPI direct URL caches must not share a scope")
	}
}
