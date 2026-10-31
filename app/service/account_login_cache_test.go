package service

import (
	"errors"
	"testing"
	"time"
)

func TestAccountLoginInfoFallbackUsesStaleVerifiedInfo(t *testing.T) {
	key := "test-login-info"
	accountLoginInfoCache.Lock()
	accountLoginInfoCache.items = map[string]accountLoginInfoCacheEntry{
		key: {
			info: CloudLoginInfo{
				UserID:     115,
				UserName:   "cached",
				Configured: true,
				Verified:   true,
			},
			expiresAt: time.Now().Add(-time.Minute),
		},
	}
	accountLoginInfoCache.Unlock()
	defer func() {
		accountLoginInfoCache.Lock()
		accountLoginInfoCache.items = map[string]accountLoginInfoCacheEntry{}
		accountLoginInfoCache.Unlock()
	}()

	got, ok := accountLoginInfoFallback(key, CloudLoginInfo{Configured: true, Error: errors.New("temporary").Error()})
	if !ok {
		t.Fatal("expected stale cache fallback")
	}
	if got.UserID != 115 || got.UserName != "cached" || !got.Verified || got.Error != "temporary" {
		t.Fatalf("unexpected fallback: %+v", got)
	}
}
