package p115

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (c *Client) SetAPIWaitTime(seconds float64) {
	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	if seconds <= 0 {
		c.apiWaitTime = time.Second
	} else {
		c.apiWaitTime = time.Duration(seconds * float64(time.Second))
	}
}

func (c *Client) SetLogger(logf func(string, ...any)) {
	c.logf = logf
}

func (c *Client) SetStatsLabel(label string) {
	c.statsLabel = normalizeAPIStatsAccount(label)
}

func (c *Client) WithPlaybackFastPath() *Client {
	if c == nil {
		return nil
	}
	return c.cloneForRequests(0, true)
}

func (c *Client) WithAPIWaitTime(seconds float64) *Client {
	if c == nil {
		return nil
	}
	wait := time.Second
	if seconds > 0 {
		wait = time.Duration(seconds * float64(time.Second))
	}
	return c.cloneForRequests(wait, false)
}

func (c *Client) cloneForRequests(wait time.Duration, skipThrottle bool) *Client {
	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	openListCache := c.ensureOpenListCache()
	openInfoCache := c.ensureOpenInfoCache()
	cookieListCache := c.ensureCookieListCache()
	cookieDirIDCache := c.ensureCookieDirIDCache()
	return &Client{
		httpClient:       c.httpClient,
		metadata:         c.metadataRequests(),
		apiWaitTime:      wait,
		logf:             c.logf,
		statsLabel:       c.statsLabel,
		skipThrottle:     skipThrottle,
		openListCache:    openListCache,
		openInfoCache:    openInfoCache,
		cookieListCache:  cookieListCache,
		cookieDirIDCache: cookieDirIDCache,
	}
}

func (c *Client) log(format string, args ...any) {
	if c != nil && c.logf != nil {
		c.logf(format, args...)
	}
}

func (c *Client) logDirect(source string, status string, pickcode string, userAgent ...string) {
	c.log("[115][direct] %s source=%s pickcode=%s ua=%s", status, source, strings.ToLower(strings.TrimSpace(pickcode)), shortDirectLogValue(firstOptionalString(userAgent), 120))
}

func (c *Client) logDirectResult(source string, pickcode string, started time.Time, err error) {
	elapsed := time.Since(started).Round(time.Millisecond)
	if err != nil {
		c.log("[115][direct] error source=%s pickcode=%s duration=%s err=%v", source, strings.ToLower(strings.TrimSpace(pickcode)), elapsed, err)
		return
	}
	c.log("[115][direct] ok source=%s pickcode=%s duration=%s", source, strings.ToLower(strings.TrimSpace(pickcode)), elapsed)
}

func firstOptionalString(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return strings.TrimSpace(values[0])
}

func shortDirectLogValue(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[:limit]
}

func (c *Client) LoadCookieString(raw string) error {
	raw = NormalizeCookieString(raw)
	if raw == "" {
		return nil
	}
	parsed, err := url.Parse("https://115.com")
	if err != nil {
		return err
	}
	var cookies []*http.Cookie
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if skipCookieName(name) {
			continue
		}
		cookies = append(cookies, &http.Cookie{
			Name:   name,
			Value:  strings.TrimSpace(value),
			Domain: ".115.com",
			Path:   "/",
		})
	}
	c.httpClient.Jar.SetCookies(parsed, cookies)
	c.clearCookieUploadToken()
	c.clearCookieBridgeSessions()
	c.clearCookieListCache()
	c.clearCookieDirIDCache()
	return nil
}

func (c *Client) SaveCookieString() string {
	parsed, err := url.Parse("https://115.com")
	if err != nil {
		return ""
	}
	var parts []string
	for _, cookie := range c.httpClient.Jar.Cookies(parsed) {
		parts = append(parts, cookie.Name+"="+cookie.Value)
	}
	return strings.Join(parts, "; ")
}

func NormalizeCookieString(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "map[") && strings.HasSuffix(raw, "]") {
		return cookieMapTextToString(raw)
	}
	var parts []string
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if skipCookieName(name) {
			continue
		}
		parts = append(parts, name+"="+strings.TrimSpace(value))
	}
	return strings.Join(parts, "; ")
}

func cookieMapTextToString(raw string) string {
	inner := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(raw), "map["), "]")
	values := map[string]string{}
	for _, item := range strings.Fields(inner) {
		name, value, ok := strings.Cut(item, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if skipCookieName(name) {
			continue
		}
		values[name] = strings.TrimSpace(value)
	}
	return cookieMapString(values)
}

func cookieMapAnyString(values map[string]any) string {
	converted := make(map[string]string, len(values))
	for key := range values {
		if skipCookieName(key) {
			continue
		}
		converted[key] = strings.TrimSpace(stringValue(values, key))
	}
	return cookieMapString(converted)
}

func cookieMapString(values map[string]string) string {
	preferred := []string{"UID", "CID", "SEID", "KID"}
	used := map[string]bool{}
	var parts []string
	for _, key := range preferred {
		value := strings.TrimSpace(values[key])
		if value == "" {
			continue
		}
		parts = append(parts, key+"="+value)
		used[key] = true
	}
	var keys []string
	for key, value := range values {
		if used[key] || skipCookieName(key) || strings.TrimSpace(value) == "" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		parts = append(parts, key+"="+strings.TrimSpace(values[key]))
	}
	return strings.Join(parts, "; ")
}

func skipCookieName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "path", "domain", "expires", "max-age", "secure", "httponly", "samesite":
		return true
	default:
		return false
	}
}

func (c *Client) SaveCookiesFile(filename string) error {
	if dir := filepath.Dir(filename); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(filename, []byte(c.SaveCookieString()), 0o644)
}
