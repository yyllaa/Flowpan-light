package p115

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type redirectCacheEntry struct {
	URL       string
	RefreshAt time.Time
	ExpiresAt time.Time
}

type redirectInflightEntry struct {
	done chan struct{}
	url  string
	err  error
}

const redirectCacheMaxEntries = 4096
const redirectCacheRefreshSafetyWindow = 5 * time.Minute

var redirectCache = struct {
	sync.Mutex
	values   map[string]redirectCacheEntry
	inflight map[string]*redirectInflightEntry
}{values: map[string]redirectCacheEntry{}, inflight: map[string]*redirectInflightEntry{}}

func beginRedirectRequest(scope string, pickcode string, userAgent string) (string, *redirectInflightEntry, bool, bool) {
	return beginRedirectRequestWithOptions(scope, pickcode, userAgent, false)
}

func beginRedirectRequestWithOptions(scope string, pickcode string, userAgent string, forceRefresh bool) (string, *redirectInflightEntry, bool, bool) {
	key := redirectCacheKey(scope, pickcode, userAgent)
	redirectCache.Lock()
	defer redirectCache.Unlock()
	pruneRedirectCacheLocked(time.Now())
	if !forceRefresh {
		if rawURL, ok := cachedRedirectURLLocked(key); ok {
			return rawURL, nil, true, false
		}
	}
	if inflight := redirectCache.inflight[key]; inflight != nil {
		return "", inflight, false, false
	}
	inflight := &redirectInflightEntry{done: make(chan struct{})}
	redirectCache.inflight[key] = inflight
	return "", inflight, false, true
}

func (c *Client) waitRedirectRequest(ctx context.Context, source string, pickcode string, inflight *redirectInflightEntry) (string, error) {
	if inflight == nil {
		return "", nil
	}
	c.logDirect(source, "wait", pickcode)
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-inflight.done:
		if inflight.err != nil {
			return "", inflight.err
		}
		c.logDirect(source, "cache=shared", pickcode)
		return inflight.url, nil
	}
}

func finishRedirectRequest(scope string, pickcode string, userAgent string, inflight *redirectInflightEntry, rawURL string, err error) {
	if inflight == nil {
		return
	}
	key := redirectCacheKey(scope, pickcode, userAgent)
	redirectCache.Lock()
	current := redirectCache.inflight[key] == inflight
	if current && err == nil && rawURL != "" {
		cacheRedirectURLLocked(key, rawURL)
	}
	inflight.url = rawURL
	inflight.err = err
	if current {
		delete(redirectCache.inflight, key)
	}
	close(inflight.done)
	redirectCache.Unlock()
}

func cachedRedirectURLLocked(key string) (string, bool) {
	entry, ok := redirectCache.values[key]
	if !ok {
		return "", false
	}
	if !time.Now().Before(entry.RefreshAt) {
		delete(redirectCache.values, key)
		return "", false
	}
	return entry.URL, true
}

func cacheRedirectURLLocked(key string, rawURL string) {
	expiresAt, ok := redirectURLExpiresAt(rawURL)
	if !ok {
		return
	}
	now := time.Now()
	if !expiresAt.After(now) {
		return
	}
	refreshAt := expiresAt.Add(-redirectCacheRefreshSafetyWindow)
	if !refreshAt.After(now) {
		return
	}
	pruneRedirectCacheLocked(now)
	for len(redirectCache.values) >= redirectCacheMaxEntries {
		oldestKey := ""
		var oldestExpiry time.Time
		for cachedKey, cached := range redirectCache.values {
			if oldestKey == "" || cached.ExpiresAt.Before(oldestExpiry) {
				oldestKey = cachedKey
				oldestExpiry = cached.ExpiresAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(redirectCache.values, oldestKey)
	}
	redirectCache.values[key] = redirectCacheEntry{URL: rawURL, RefreshAt: refreshAt, ExpiresAt: expiresAt}
}

func pruneRedirectCacheLocked(now time.Time) {
	for key, entry := range redirectCache.values {
		if !now.Before(entry.RefreshAt) {
			delete(redirectCache.values, key)
		}
	}
}

func redirectCacheKey(scope string, pickcode string, userAgent string) string {
	scope = strings.TrimSpace(scope)
	if scope == "" {
		scope = "unknown"
	}
	return scope + "\x00" + strings.ToLower(strings.TrimSpace(pickcode)) + "\x00" + normalizeRedirectUserAgent(userAgent)
}

func normalizeRedirectUserAgent(userAgent string) string {
	userAgent = strings.Join(strings.Fields(strings.TrimSpace(userAgent)), " ")
	if userAgent == "" {
		return "NoUA"
	}
	return userAgent
}

func (c *Client) cookieRedirectCacheScope() string {
	if c == nil {
		return "cookie:nil"
	}
	return redirectCredentialCacheScope("cookie", c.SaveCookieString())
}

func openRedirectCacheScope(token string) string {
	return redirectCredentialCacheScope("openapi", token)
}

func redirectCredentialCacheScope(source string, credential string) string {
	source = strings.TrimSpace(source)
	if source == "" {
		source = "unknown"
	}
	credential = strings.TrimSpace(credential)
	if credential == "" {
		return source + ":anonymous"
	}
	sum := sha256.Sum256([]byte(credential))
	return source + ":" + hex.EncodeToString(sum[:])
}

func redirectURLExpiresAt(rawURL string) (time.Time, bool) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return time.Time{}, false
	}
	expiresText := parsed.Query().Get("t")
	if expiresText == "" {
		return time.Time{}, false
	}
	expiresUnix, err := strconv.ParseInt(expiresText, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(expiresUnix, 0), true
}

// InvalidateCookieDownloadURL drops one consumer UA's signed link and detaches
// older in-flight resolution so it cannot reinsert a stale URL after a change.
func (c *Client) InvalidateCookieDownloadURL(pickcode, userAgent string) {
	key := redirectCacheKey(c.cookieRedirectCacheScope(), pickcode, userAgent)
	redirectCache.Lock()
	defer redirectCache.Unlock()
	delete(redirectCache.values, key)
	delete(redirectCache.inflight, key)
}
