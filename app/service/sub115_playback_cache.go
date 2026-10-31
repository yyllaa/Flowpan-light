package service

import (
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sub115RedirectURLTTL                = 15 * time.Second
	sub115RangeSHA1TTL                  = 30 * time.Minute
	main115RedirectURLTTL               = 5 * time.Minute
	main115RedirectRefreshSafetyWindow  = 5 * time.Minute
	main115RedirectFallbackMinRemaining = 30 * time.Second
)

type sub115PlaybackRedirectCacheEntry struct {
	redirect  PlaybackRedirect
	expiresAt time.Time
}

var sub115PlaybackRedirectCache = struct {
	sync.Mutex
	items map[string]sub115PlaybackRedirectCacheEntry
}{items: map[string]sub115PlaybackRedirectCacheEntry{}}

var sub115RedirectGroup inflightGroup[PlaybackRedirect]

type playbackRedirectCacheEntry struct {
	redirect  PlaybackRedirect
	refreshAt time.Time
	expiresAt time.Time
}

var playbackRedirectCache = struct {
	sync.Mutex
	items map[string]playbackRedirectCacheEntry
}{items: map[string]playbackRedirectCacheEntry{}}

var playbackRedirectGroup inflightGroup[PlaybackRedirect]

func playbackRedirectCacheKey(scope string, pickcode string, userAgent string, cacheIdentity ...string) string {
	parts := []string{
		strings.TrimSpace(scope),
		strings.ToLower(strings.TrimSpace(pickcode)),
		normalizeSub115UserAgent(userAgent),
	}
	if identity := firstPlaybackCacheIdentity(cacheIdentity); identity != "" {
		parts = append(parts, identity)
	}
	return strings.Join(parts, "\x00")
}

func firstPlaybackCacheIdentity(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return normalizePlaybackCacheIdentity(values[0])
}

func normalizePlaybackCacheIdentity(identity string) string {
	identity = strings.Join(strings.Fields(strings.TrimSpace(identity)), " ")
	return identity
}

func cachedPlaybackRedirect(cacheKey string) (PlaybackRedirect, bool) {
	if strings.TrimSpace(cacheKey) == "" {
		return PlaybackRedirect{}, false
	}
	playbackRedirectCache.Lock()
	defer playbackRedirectCache.Unlock()
	entry, ok := playbackRedirectCache.items[cacheKey]
	if !ok {
		return PlaybackRedirect{}, false
	}
	now := time.Now()
	if !now.Before(entry.expiresAt) {
		delete(playbackRedirectCache.items, cacheKey)
		return PlaybackRedirect{}, false
	}
	if !entry.refreshAt.IsZero() && !now.Before(entry.refreshAt) {
		return PlaybackRedirect{}, false
	}
	return entry.redirect, true
}

func stalePlaybackRedirect(cacheKey string) (PlaybackRedirect, time.Time, bool) {
	if strings.TrimSpace(cacheKey) == "" {
		return PlaybackRedirect{}, time.Time{}, false
	}
	playbackRedirectCache.Lock()
	defer playbackRedirectCache.Unlock()
	entry, ok := playbackRedirectCache.items[cacheKey]
	if !ok {
		return PlaybackRedirect{}, time.Time{}, false
	}
	now := time.Now()
	if !now.Before(entry.expiresAt) {
		delete(playbackRedirectCache.items, cacheKey)
		return PlaybackRedirect{}, time.Time{}, false
	}
	if entry.refreshAt.IsZero() || now.Before(entry.refreshAt) {
		return PlaybackRedirect{}, time.Time{}, false
	}
	return entry.redirect, entry.expiresAt, true
}

func deletePlaybackRedirect(cacheKey string) {
	cacheKey = strings.TrimSpace(cacheKey)
	if cacheKey == "" {
		return
	}
	playbackRedirectCache.Lock()
	delete(playbackRedirectCache.items, cacheKey)
	playbackRedirectCache.Unlock()
}

func clearPlaybackRedirectByScopePrefix(scopePrefixes ...string) {
	if len(scopePrefixes) == 0 {
		return
	}
	normalized := make([]string, 0, len(scopePrefixes))
	for _, prefix := range scopePrefixes {
		prefix = strings.TrimSpace(prefix)
		if prefix != "" {
			normalized = append(normalized, prefix)
		}
	}
	if len(normalized) == 0 {
		return
	}
	playbackRedirectCache.Lock()
	defer playbackRedirectCache.Unlock()
	for key := range playbackRedirectCache.items {
		for _, prefix := range normalized {
			if strings.HasPrefix(key, prefix) {
				delete(playbackRedirectCache.items, key)
				break
			}
		}
	}
}

func savePlaybackRedirect(cacheKey string, redirect PlaybackRedirect) {
	if strings.TrimSpace(cacheKey) == "" || strings.TrimSpace(redirect.URL) == "" {
		return
	}
	now := time.Now()
	expiresAt := playbackRedirectExpiresAt(redirect.URL)
	if !expiresAt.After(now) {
		return
	}
	refreshAt := expiresAt.Add(-main115RedirectRefreshSafetyWindow)
	if refreshAt.IsZero() || !refreshAt.After(now) {
		refreshAt = now.Add(main115RedirectURLTTL / 2)
	}
	playbackRedirectCache.Lock()
	playbackRedirectCache.items[cacheKey] = playbackRedirectCacheEntry{redirect: redirect, refreshAt: refreshAt, expiresAt: expiresAt}
	playbackRedirectCache.Unlock()
}

func playbackRedirectFallbackAllowed(expiresAt time.Time) bool {
	return !expiresAt.IsZero() && time.Until(expiresAt) > main115RedirectFallbackMinRemaining
}

func playbackRedirectExpiresAt(rawURL string) time.Time {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return time.Now().Add(main115RedirectURLTTL)
	}
	query := parsed.Query()
	if value := strings.TrimSpace(query.Get("t")); value != "" {
		if expiresUnix, err := strconv.ParseInt(value, 10, 64); err == nil && expiresUnix > 0 {
			return time.Unix(expiresUnix, 0)
		}
	}
	return time.Now().Add(main115RedirectURLTTL)
}

func sub115RedirectCacheKey(subUserID int64, receivePath string, pickcode string, userAgent string, cacheIdentity ...string) string {
	parts := []string{
		strconv.FormatInt(subUserID, 10),
		strings.TrimSpace(receivePath),
		strings.ToLower(strings.TrimSpace(pickcode)),
		normalizeSub115UserAgent(userAgent),
	}
	if identity := firstPlaybackCacheIdentity(cacheIdentity); identity != "" {
		parts = append(parts, identity)
	}
	return strings.Join(parts, "\x00")
}

func normalizeSub115UserAgent(userAgent string) string {
	userAgent = strings.ToLower(strings.TrimSpace(userAgent))
	if userAgent == "" {
		return "-"
	}
	return strings.Join(strings.Fields(userAgent), " ")
}

func cachedSub115PlaybackRedirect(cacheKey string) (PlaybackRedirect, bool) {
	if strings.TrimSpace(cacheKey) == "" {
		return PlaybackRedirect{}, false
	}
	sub115PlaybackRedirectCache.Lock()
	defer sub115PlaybackRedirectCache.Unlock()
	cached, ok := sub115PlaybackRedirectCache.items[cacheKey]
	if !ok {
		return PlaybackRedirect{}, false
	}
	if time.Now().After(cached.expiresAt) {
		delete(sub115PlaybackRedirectCache.items, cacheKey)
		return PlaybackRedirect{}, false
	}
	return cached.redirect, true
}

func saveSub115PlaybackRedirect(cacheKey string, redirect PlaybackRedirect) {
	if strings.TrimSpace(cacheKey) == "" || strings.TrimSpace(redirect.URL) == "" {
		return
	}
	sub115PlaybackRedirectCache.Lock()
	sub115PlaybackRedirectCache.items[cacheKey] = sub115PlaybackRedirectCacheEntry{
		redirect:  redirect,
		expiresAt: time.Now().Add(sub115RedirectURLTTL),
	}
	sub115PlaybackRedirectCache.Unlock()
}

func deleteSub115PlaybackRedirect(cacheKey string) {
	if strings.TrimSpace(cacheKey) == "" {
		return
	}
	sub115PlaybackRedirectCache.Lock()
	delete(sub115PlaybackRedirectCache.items, cacheKey)
	sub115PlaybackRedirectCache.Unlock()
}

type sub115RangeSHA1CacheEntry struct {
	value     string
	expiresAt time.Time
}

var sub115RangeSHA1Cache = struct {
	sync.Mutex
	items map[string]sub115RangeSHA1CacheEntry
}{items: map[string]sub115RangeSHA1CacheEntry{}}

var sub115RangeGroup inflightGroup[string]

func sub115RangeSHA1CacheKey(pickcode string, signCheck string) string {
	return strings.Join([]string{
		strings.ToLower(strings.TrimSpace(pickcode)),
		strings.TrimSpace(signCheck),
	}, "\x00")
}

func cachedSub115RangeSHA1(cacheKey string) (string, bool) {
	if strings.TrimSpace(cacheKey) == "" {
		return "", false
	}
	sub115RangeSHA1Cache.Lock()
	defer sub115RangeSHA1Cache.Unlock()
	cached, ok := sub115RangeSHA1Cache.items[cacheKey]
	if !ok {
		return "", false
	}
	if time.Now().After(cached.expiresAt) {
		delete(sub115RangeSHA1Cache.items, cacheKey)
		return "", false
	}
	return cached.value, true
}

func saveSub115RangeSHA1(cacheKey string, value string) {
	if strings.TrimSpace(cacheKey) == "" || strings.TrimSpace(value) == "" {
		return
	}
	sub115RangeSHA1Cache.Lock()
	sub115RangeSHA1Cache.items[cacheKey] = sub115RangeSHA1CacheEntry{
		value:     value,
		expiresAt: time.Now().Add(sub115RangeSHA1TTL),
	}
	sub115RangeSHA1Cache.Unlock()
}
