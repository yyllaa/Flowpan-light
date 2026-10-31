package p115

import (
	"context"
	"testing"
)

func TestFUSEInvalidatedInflightURLCannotRepopulateCache(t *testing.T) {
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.LoadCookieString("UID=fuse-test;CID=test;SEID=test"); err != nil {
		t.Fatal(err)
	}
	scope := c.cookieRedirectCacheScope()
	pc := "fuse-invalidate"
	ua := "Flowpan-FUSE/1.0"
	_, old, _, owner := beginRedirectRequest(scope, pc, ua)
	if !owner {
		t.Fatal("expected owner")
	}
	c.InvalidateCookieDownloadURL(pc, ua)
	_, newer, _, owner := beginRedirectRequest(scope, pc, ua)
	if !owner || newer == old {
		t.Fatal("old resolver was reused")
	}
	finishRedirectRequest(scope, pc, ua, old, "https://example.invalid/old?t=9999999999", nil)
	_, active, cached, owner := beginRedirectRequest(scope, pc, ua)
	if cached || owner || active != newer {
		t.Fatal("stale completion overwrote new resolver")
	}
	finishRedirectRequest(scope, pc, ua, newer, "https://example.invalid/new?t=9999999999", nil)
	got, _, cached, _ := beginRedirectRequest(scope, pc, ua)
	if !cached || got != "https://example.invalid/new?t=9999999999" {
		t.Fatal(got, cached)
	}
	if _, err := c.waitRedirectRequest(context.Background(), "fixture", pc, old); err != nil {
		t.Fatal(err)
	}
	c.InvalidateCookieDownloadURL(pc, ua)
}
