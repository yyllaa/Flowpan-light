package emby

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var hopByHopHeaders = map[string]bool{
	"connection":          true,
	"keep-alive":          true,
	"proxy-authenticate":  true,
	"proxy-authorization": true,
	"te":                  true,
	"trailers":            true,
	"transfer-encoding":   true,
	"upgrade":             true,
}

type directURLCacheEntry struct {
	URL       string
	Pickcode  string
	Mode      string
	RefreshAt time.Time
	ExpiresAt time.Time
}

type directURLResolveRun struct {
	done     chan struct{}
	url      string
	pickcode string
	mode     string
	err      error
}

type strmValueCacheEntry struct {
	Value    string
	Pickcode string
	Size     int64
	ModTime  time.Time
	LastUsed time.Time
}

func directURLCacheKey(pickcode string, userAgent string, cacheIdentity ...string) string {
	parts := []string{
		strings.ToLower(strings.TrimSpace(pickcode)),
		normalizeDirectURLUserAgent(userAgent),
	}
	if identity := firstDirectURLCacheIdentity(cacheIdentity); identity != "" {
		parts = append(parts, identity)
	}
	return strings.Join(parts, "\x00")
}

func firstDirectURLCacheIdentity(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return strings.Join(strings.Fields(strings.TrimSpace(values[0])), " ")
}

func embyPlaybackCacheIdentity(r *http.Request) string {
	if r == nil {
		return ""
	}
	deviceID := requestValue(r, "DeviceId", "deviceId", "device_id")
	if deviceID == "" {
		deviceID = strings.TrimSpace(r.Header.Get("X-Emby-Device-Id"))
	}
	playSessionID := requestValue(r, "PlaySessionId", "playSessionId", "play_session_id")
	authorization := r.Header.Get("X-Emby-Authorization")
	if deviceID == "" {
		deviceID = embyAuthorizationParameter(authorization, "DeviceId")
	}
	if playSessionID == "" {
		playSessionID = embyAuthorizationParameter(authorization, "PlaySessionId")
	}
	parts := make([]string, 0, 2)
	if deviceID = normalizePlaybackIdentityPart(deviceID); deviceID != "" {
		parts = append(parts, "device="+deviceID)
	}
	if playSessionID = normalizePlaybackIdentityPart(playSessionID); playSessionID != "" {
		parts = append(parts, "session="+playSessionID)
	}
	return strings.Join(parts, "\x00")
}

func requestValue(r *http.Request, keys ...string) string {
	if r == nil || r.URL == nil {
		return ""
	}
	query := r.URL.Query()
	for _, key := range keys {
		if value := strings.TrimSpace(query.Get(key)); value != "" {
			return value
		}
	}
	return ""
}

func embyAuthorizationParameter(raw string, name string) string {
	raw = strings.TrimSpace(raw)
	name = strings.TrimSpace(name)
	if raw == "" || name == "" {
		return ""
	}
	lowerRaw := strings.ToLower(raw)
	marker := strings.ToLower(name) + "="
	index := strings.Index(lowerRaw, marker)
	if index < 0 {
		return ""
	}
	value := strings.TrimSpace(raw[index+len(marker):])
	if strings.HasPrefix(value, "\"") {
		value = strings.TrimPrefix(value, "\"")
		if end := strings.Index(value, "\""); end >= 0 {
			return value[:end]
		}
		return value
	}
	if end := strings.IndexAny(value, ", "); end >= 0 {
		value = value[:end]
	}
	return strings.TrimSpace(value)
}

func normalizePlaybackIdentityPart(value string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
}

func normalizeDirectURLUserAgent(userAgent string) string {
	userAgent = strings.Join(strings.Fields(strings.TrimSpace(userAgent)), " ")
	if userAgent == "" {
		return "NoUA"
	}
	return userAgent
}

func cacheStatus(cached bool) string {
	if cached {
		return "hit"
	}
	return "miss"
}

func redirectHitLogKey(itemID string, pickcode string, itemPath string) string {
	itemID = strings.TrimSpace(itemID)
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	if pickcode != "" {
		return itemID + "\x00" + pickcode
	}
	itemPath = strings.TrimSpace(itemPath)
	if itemPath == "" {
		return ""
	}
	return itemID + "\x00" + itemPath
}

func (p *Proxy) shouldLogRedirectCacheHit(itemID string, pickcode string, itemPath string) bool {
	key := redirectHitLogKey(itemID, pickcode, itemPath)
	if key == "" {
		return true
	}
	return p.shouldLogOnce("redirect\x00"+key, redirectHitLogWindow)
}

func (p *Proxy) shouldLogSessionForward(requestPath string, userAgent string) bool {
	normalized := strings.ToLower(strings.TrimSpace(requestPath))
	if normalized == "" {
		return true
	}
	if isEmbySessionCapabilityPath(normalized) {
		return false
	}
	key := embySessionLogKey(userAgent)
	if isEmbySessionStoppedPath(normalized) {
		p.clearLogKey(key)
		return false
	}
	if isEmbySessionStartOrProgressPath(normalized) {
		return p.shouldLogActiveSession(key, sessionPlaybackLogTTL)
	}
	return p.shouldLogOnce("session\x00"+normalized+"\x00"+strings.TrimSpace(userAgent), redirectHitLogWindow)
}

func embySessionLogKey(userAgent string) string {
	userAgent = strings.TrimSpace(userAgent)
	if userAgent == "" {
		userAgent = "NoUA"
	}
	return "session-playback\x00" + userAgent
}

func normalizeEmbySessionPath(requestPath string) string {
	requestPath = strings.ToLower(strings.TrimSpace(requestPath))
	return strings.TrimPrefix(requestPath, "/emby")
}

func isEmbySessionStartOrProgressPath(requestPath string) bool {
	requestPath = normalizeEmbySessionPath(requestPath)
	return requestPath == "/sessions/playing" ||
		strings.HasPrefix(requestPath, "/sessions/playing?") ||
		strings.HasPrefix(requestPath, "/sessions/playing/progress")
}

func isEmbySessionStoppedPath(requestPath string) bool {
	requestPath = normalizeEmbySessionPath(requestPath)
	return requestPath == "/sessions/playing/stopped" ||
		strings.HasPrefix(requestPath, "/sessions/playing/stopped?")
}

func isEmbySessionCapabilityPath(requestPath string) bool {
	requestPath = normalizeEmbySessionPath(requestPath)
	return strings.HasPrefix(requestPath, "/sessions/capabilities")
}

func (p *Proxy) shouldLogOnce(key string, window time.Duration) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return true
	}
	now := time.Now()
	p.hitLogMu.Lock()
	defer p.hitLogMu.Unlock()
	if p.hitLogs == nil {
		p.hitLogs = map[string]time.Time{}
	}
	p.pruneHitLogsLocked(now, window)
	if loggedAt, ok := p.hitLogs[key]; ok && now.Sub(loggedAt) < redirectHitLogWindow {
		return false
	}
	p.hitLogs[key] = now
	return true
}

func (p *Proxy) shouldLogActiveSession(key string, ttl time.Duration) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return true
	}
	now := time.Now()
	p.hitLogMu.Lock()
	defer p.hitLogMu.Unlock()
	if p.hitLogs == nil {
		p.hitLogs = map[string]time.Time{}
	}
	p.pruneHitLogsLocked(now, ttl)
	if _, ok := p.hitLogs[key]; ok {
		p.hitLogs[key] = now
		return false
	}
	p.hitLogs[key] = now
	return true
}

func (p *Proxy) pruneHitLogsLocked(now time.Time, window time.Duration) {
	if !p.hitLogSweepAt.IsZero() && now.Sub(p.hitLogSweepAt) < hitLogSweepInterval {
		return
	}
	p.hitLogSweepAt = now
	for itemKey, loggedAt := range p.hitLogs {
		if now.Sub(loggedAt) >= window || strings.HasPrefix(itemKey, "session-playback\x00") && now.Sub(loggedAt) >= sessionPlaybackLogTTL {
			delete(p.hitLogs, itemKey)
		}
	}
}

func (p *Proxy) clearLogKey(key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	p.hitLogMu.Lock()
	defer p.hitLogMu.Unlock()
	delete(p.hitLogs, key)
}

func trimLogValue(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return value[:limit] + "..."
}

func isClientDisconnectError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return true
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "broken pipe") ||
		strings.Contains(text, "context canceled") ||
		strings.Contains(text, "connection reset by peer") ||
		strings.Contains(text, "use of closed network connection") ||
		strings.Contains(text, "forcibly closed")
}

func (p *Proxy) cachedDirectURL(key string) (string, bool) {
	entry, ok := p.cachedDirectURLInfo(key)
	if !ok {
		return "", false
	}
	return entry.URL, true
}

func (p *Proxy) cachedDirectURLInfo(key string) (directURLCacheEntry, bool) {
	p.directMu.Lock()
	defer p.directMu.Unlock()
	return p.cachedDirectURLInfoLocked(key)
}

func (p *Proxy) cachedDirectURLLocked(key string) (string, bool) {
	entry, ok := p.cachedDirectURLInfoLocked(key)
	if !ok {
		return "", false
	}
	return entry.URL, true
}

func (p *Proxy) cachedDirectURLInfoLocked(key string) (directURLCacheEntry, bool) {
	entry, ok := p.directURLs[key]
	if !ok {
		return directURLCacheEntry{}, false
	}
	now := time.Now()
	if !now.Before(entry.ExpiresAt) {
		delete(p.directURLs, key)
		return directURLCacheEntry{}, false
	}
	if !entry.RefreshAt.IsZero() && !now.Before(entry.RefreshAt) {
		return directURLCacheEntry{}, false
	}
	return entry, true
}

func (p *Proxy) staleDirectURL(key string) (string, time.Time, bool) {
	if p == nil || strings.TrimSpace(key) == "" {
		return "", time.Time{}, false
	}
	p.directMu.Lock()
	defer p.directMu.Unlock()
	entry, ok := p.directURLs[key]
	if !ok {
		return "", time.Time{}, false
	}
	now := time.Now()
	if !now.Before(entry.ExpiresAt) {
		delete(p.directURLs, key)
		return "", time.Time{}, false
	}
	if entry.RefreshAt.IsZero() || now.Before(entry.RefreshAt) {
		return "", time.Time{}, false
	}
	return entry.URL, entry.ExpiresAt, true
}

func (p *Proxy) cacheDirectURLLocked(key string, rawURL string) {
	p.cacheDirectURLLockedForDuration(key, rawURL, 0)
}

func (p *Proxy) cacheDirectURLLockedForDuration(key string, rawURL string, ttl time.Duration) {
	p.cacheDirectURLInfoLockedForDuration(key, rawURL, ttl, "", "")
}

func (p *Proxy) cacheDirectURLInfoLockedForDuration(key string, rawURL string, ttl time.Duration, pickcode string, mode string) {
	if rawURL == "" {
		return
	}
	now := time.Now()
	expiresAt := directURLExpiresAt(rawURL)
	if ttl > 0 {
		shortExpiry := now.Add(ttl)
		if expiresAt.IsZero() || shortExpiry.Before(expiresAt) {
			expiresAt = shortExpiry
		}
	}
	if !expiresAt.After(now) {
		return
	}
	refreshAt := directURLRefreshAt(rawURL)
	if ttl > 0 {
		refreshAt = expiresAt
	} else if refreshAt.IsZero() {
		refreshAt = now
	}
	if p.directURLs == nil {
		p.directURLs = map[string]directURLCacheEntry{}
	}
	pruneDirectURLCacheLocked(p.directURLs, now, key)
	p.directURLs[key] = directURLCacheEntry{
		URL:       rawURL,
		Pickcode:  strings.ToLower(strings.TrimSpace(pickcode)),
		Mode:      strings.TrimSpace(mode),
		RefreshAt: refreshAt,
		ExpiresAt: expiresAt,
	}
}

func pruneDirectURLCacheLocked(entries map[string]directURLCacheEntry, now time.Time, keepKey string) {
	for key, entry := range entries {
		if !now.Before(entry.ExpiresAt) {
			delete(entries, key)
		}
	}
	for len(entries) >= directURLCacheMaxEntries {
		oldestKey := ""
		var oldestExpiry time.Time
		for key, entry := range entries {
			if key == keepKey {
				continue
			}
			if oldestKey == "" || entry.ExpiresAt.Before(oldestExpiry) {
				oldestKey = key
				oldestExpiry = entry.ExpiresAt
			}
		}
		if oldestKey == "" {
			return
		}
		delete(entries, oldestKey)
	}
}

func directURLExpiresAt(rawURL string) time.Time {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return time.Now().Add(5 * time.Minute)
	}
	query := parsed.Query()
	if amzDate := query.Get("X-Amz-Date"); amzDate != "" {
		if signedAt, err := time.Parse("20060102T150405Z", amzDate); err == nil {
			if expiresSeconds, err := strconv.ParseInt(query.Get("X-Amz-Expires"), 10, 64); err == nil && expiresSeconds > 0 {
				return signedAt.Add(time.Duration(expiresSeconds) * time.Second)
			}
		}
	}
	expiresText := parsed.Query().Get("t")
	if expiresText == "" {
		return time.Now().Add(5 * time.Minute)
	}
	expiresUnix, err := strconv.ParseInt(expiresText, 10, 64)
	if err != nil {
		return time.Now().Add(5 * time.Minute)
	}
	return time.Unix(expiresUnix, 0)
}

func directURLRefreshAt(rawURL string) time.Time {
	expiresAt := directURLExpiresAt(rawURL)
	if expiresAt.IsZero() {
		return time.Time{}
	}
	return expiresAt.Add(-directURLRefreshSafetyWindow)
}

func directURLRefreshFallbackAllowed(expiresAt time.Time) bool {
	return !expiresAt.IsZero() && time.Until(expiresAt) > directURLFallbackMinRemaining
}

func (p *Proxy) normalizeSTRMRedirectURL(r *http.Request, value string) string {
	value = strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(value, "http://"), strings.HasPrefix(value, "https://"):
		parsed, err := url.Parse(value)
		if err == nil && isLoopbackHost(parsed.Hostname()) {
			if base := p.appBaseURLForRequest(r); base != "" {
				if baseURL, baseErr := url.Parse(base); baseErr == nil && baseURL.Scheme != "" && baseURL.Host != "" {
					parsed.Scheme = baseURL.Scheme
					parsed.Host = baseURL.Host
					return optimize115RedirectURL(parsed.String())
				}
			}
		}
		return optimize115RedirectURL(value)
	case strings.HasPrefix(value, "/") && p.appBaseURL != "":
		if base := p.appBaseURLForRequest(r); base != "" {
			return base + value
		}
		return p.appBaseURL + value
	default:
		return ""
	}
}

func optimize115RedirectURL(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return rawURL
	}
	path := strings.ToLower(parsed.EscapedPath())
	if !strings.Contains(path, "/115/newurl") && !strings.Contains(path, "/115/url") {
		return rawURL
	}
	query := parsed.Query()
	if query.Get("force") == "" {
		query.Set("force", "1")
		parsed.RawQuery = query.Encode()
	}
	return parsed.String()
}

func (p *Proxy) appBaseURLForRequest(r *http.Request) string {
	base := strings.TrimRight(strings.TrimSpace(p.appBaseURL), "/")
	if base == "" {
		return ""
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return base
	}
	host := requestHostname(r)
	if host == "" || isLoopbackHost(host) || !isLoopbackHost(parsed.Hostname()) {
		return base
	}
	if port := parsed.Port(); port != "" {
		parsed.Host = net.JoinHostPort(host, port)
	} else {
		parsed.Host = host
	}
	return strings.TrimRight(parsed.String(), "/")
}

func requestHostname(r *http.Request) string {
	if r == nil {
		return ""
	}
	host := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = strings.TrimSpace(r.Host)
	}
	if left, _, ok := strings.Cut(host, ","); ok {
		host = strings.TrimSpace(left)
	}
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		return strings.Trim(parsedHost, "[]")
	}
	return strings.Trim(host, "[]")
}

func isLoopbackHost(host string) bool {
	host = strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func extractSTRMPickcode(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	pathValue := value
	if parsed, err := url.Parse(value); err == nil && parsed.Path != "" {
		pathValue = parsed.Path
	}
	if !strings.HasPrefix(pathValue, "/d/") {
		return ""
	}
	token := strings.TrimPrefix(pathValue, "/d/")
	if left, _, ok := strings.Cut(token, "/"); ok {
		token = left
	}
	if left, _, ok := strings.Cut(token, "."); ok {
		token = left
	}
	return strings.TrimSpace(token)
}

func newStreamHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DisableCompression:    true,
			MaxIdleConns:          64,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
		},
	}
}

func (p *Proxy) proxyRemoteStream(w http.ResponseWriter, r *http.Request, remoteURL string, userAgent string) error {
	started := time.Now()
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
	resp, err := p.openProxyRemoteStream(r, remoteURL, userAgent)
	if err != nil {
		p.log("[emby][relay] open failed method=%s range=%s elapsed=%s err=%v", r.Method, rangeHeader, time.Since(started).Round(time.Millisecond), err)
		return err
	}
	p.log("[emby][relay] open method=%s status=%d range=%s content_range=%s length=%s elapsed=%s", r.Method, resp.StatusCode, rangeHeader, strings.TrimSpace(resp.Header.Get("Content-Range")), strings.TrimSpace(resp.Header.Get("Content-Length")), time.Since(started).Round(time.Millisecond))
	return p.relayProxyResponse(w, r, resp)
}

func (p *Proxy) openProxyRemoteStream(r *http.Request, remoteURL string, userAgent string) (*http.Response, error) {
	if r == nil {
		return nil, errors.New("proxy request is nil")
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, remoteURL, nil)
	if err != nil {
		return nil, err
	}
	if userAgent = strings.TrimSpace(userAgent); userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if rangeHeader := strings.TrimSpace(r.Header.Get("Range")); rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	if accept := strings.TrimSpace(r.Header.Get("Accept")); accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("Accept-Encoding", "identity")
	client := p.streamHTTP
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(req)
}

func (p *Proxy) relayProxyResponse(w http.ResponseWriter, r *http.Request, resp *http.Response) error {
	if resp == nil {
		return errors.New("proxy response is nil")
	}
	defer func() { _ = resp.Body.Close() }()
	copyResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return nil
	}
	buf := make([]byte, 1024*1024)
	_, err := io.CopyBuffer(w, resp.Body, buf)
	return err
}

func injectRequestToken(req *http.Request, incoming *http.Request, apiKey string) {
	if req == nil || incoming == nil {
		return
	}
	if !hasEmbyTokenHeader(req.Header) {
		if queryToken := tokenFromQuery(incoming.URL); queryToken != "" {
			req.Header.Set("X-Emby-Token", queryToken)
		}
	}
	if !hasEmbyTokenHeader(req.Header) && strings.TrimSpace(apiKey) != "" {
		req.Header.Set("X-Emby-Token", strings.TrimSpace(apiKey))
	}
}

func hasEmbyTokenHeader(headers http.Header) bool {
	for _, key := range []string{"X-Emby-Token", "X-MediaBrowser-Token", "Authorization"} {
		if strings.TrimSpace(headers.Get(key)) != "" {
			return true
		}
	}
	return false
}

func tokenFromQuery(target *url.URL) string {
	if target == nil {
		return ""
	}
	for _, key := range []string{"X-Emby-Token", "X-MediaBrowser-Token", "api_key"} {
		if value := strings.TrimSpace(target.Query().Get(key)); value != "" {
			return value
		}
	}
	return ""
}

func copyForwardHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		if hopByHopHeaders[strings.ToLower(strings.TrimSpace(key))] {
			continue
		}
		if strings.EqualFold(key, "Host") || strings.EqualFold(key, "Content-Length") {
			continue
		}
		dst.Del(key)
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func copyResponseHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		if hopByHopHeaders[strings.ToLower(strings.TrimSpace(key))] {
			continue
		}
		dst.Del(key)
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code": status,
		"msg":  message,
		"data": map[string]any{},
	})
}
