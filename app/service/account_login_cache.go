package service

import (
	"strings"
	"sync"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

const (
	accountLoginInfoCacheTTL       = 10 * time.Minute
	accountLoginInfoFallbackTTL    = 2 * time.Minute
	accountLoginInfoStaleTTL       = 6 * time.Hour
	accountLoginInfoCacheKeySuffix = ":login-info"
)

type accountLoginInfoCacheEntry struct {
	info      CloudLoginInfo
	expiresAt time.Time
}

var accountLoginInfoCache = struct {
	sync.Mutex
	items map[string]accountLoginInfoCacheEntry
}{items: map[string]accountLoginInfoCacheEntry{}}

var accountLoginInfoGroup inflightGroup[CloudLoginInfo]

func cachedAccountLoginInfo(key string) (CloudLoginInfo, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return CloudLoginInfo{}, false
	}
	accountLoginInfoCache.Lock()
	defer accountLoginInfoCache.Unlock()
	entry, ok := accountLoginInfoCache.items[key]
	if !ok {
		return CloudLoginInfo{}, false
	}
	if !time.Now().Before(entry.expiresAt) {
		return CloudLoginInfo{}, false
	}
	return entry.info, true
}

func staleAccountLoginInfo(key string) (CloudLoginInfo, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return CloudLoginInfo{}, false
	}
	accountLoginInfoCache.Lock()
	defer accountLoginInfoCache.Unlock()
	entry, ok := accountLoginInfoCache.items[key]
	if !ok {
		return CloudLoginInfo{}, false
	}
	if time.Now().After(entry.expiresAt.Add(accountLoginInfoStaleTTL)) {
		delete(accountLoginInfoCache.items, key)
		return CloudLoginInfo{}, false
	}
	return entry.info, true
}

func accountLoginInfoFallback(key string, fallback CloudLoginInfo) (CloudLoginInfo, bool) {
	if cached, ok := staleAccountLoginInfo(key); ok && (cached.Verified || cached.UserID != 0 || strings.TrimSpace(cached.UserName) != "") {
		if strings.TrimSpace(fallback.Error) != "" {
			cached.Error = fallback.Error
		}
		saveAccountLoginInfo(key, cached)
		return cached, true
	}
	if fallback.UserID != 0 || strings.TrimSpace(fallback.UserName) != "" {
		saveAccountLoginInfo(key, fallback)
		return fallback, true
	}
	return CloudLoginInfo{}, false
}

func saveAccountLoginInfo(key string, info CloudLoginInfo) {
	key = strings.TrimSpace(key)
	if key == "" || (!info.Configured && info.UserID == 0 && strings.TrimSpace(info.UserName) == "" && strings.TrimSpace(info.Error) == "") {
		return
	}
	ttl := accountLoginInfoCacheTTL
	if !info.Verified {
		ttl = accountLoginInfoFallbackTTL
	}
	accountLoginInfoCache.Lock()
	accountLoginInfoCache.items[key] = accountLoginInfoCacheEntry{
		info:      info,
		expiresAt: time.Now().Add(ttl),
	}
	accountLoginInfoCache.Unlock()
}

func accountLoginInfoKey(scope string, credential string) string {
	return playbackCredentialCacheScope(strings.TrimSpace(scope)+accountLoginInfoCacheKeySuffix, credential)
}

func main115LoginInfoCacheKey(cfg core.Config) string {
	if openAPIEnabled(cfg) && strings.TrimSpace(cfg.OpenAccessToken) != "" {
		return accountLoginInfoKey("main115:openapi", cfg.OpenAccessToken)
	}
	return accountLoginInfoKey("main115:cookie", cfg.CookieString)
}

func sub115LoginInfoCacheKey(cfg core.Config) string {
	return accountLoginInfoKey("sub115:default:"+p115.CleanPath(cfg.Sub115ReceivePath), cfg.Sub115CookieString)
}

func sub115PoolLoginInfoCacheKey(account Sub115PoolAccount) string {
	return accountLoginInfoKey("sub115:pool:"+account.ID+":"+p115.CleanPath(account.ReceivePath), account.CookieString)
}
