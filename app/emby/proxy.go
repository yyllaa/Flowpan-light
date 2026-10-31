package emby

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"flowpan/app/core"
	"flowpan/app/service"
)

var (
	detailItemUserPattern  = regexp.MustCompile(`(?i)^/(?:emby/)?Users/([^/]+)/Items/([^/]+)(?:/PlaybackInfo)?$`)
	itemDownloadPattern    = regexp.MustCompile(`(?i)^/(?:emby/)?Items/([^/]+)/Download(?:$|[/?])`)
	videoSidecarPattern    = regexp.MustCompile(`(?i)^/(?:emby/)?Videos/[^/]+/(?:live_)?subtitles\.m3u8(?:$|[/?])|^/(?:emby/)?Videos/[^/]+/[^/]+/(?:Subtitles|Attachments)(?:/|$)`)
	videoStreamPattern     = regexp.MustCompile(`(?i)^/(?:emby/)?Videos/([^/]+)/`)
	userIDFromPathPattern  = regexp.MustCompile(`(?i)^/(?:emby/)?Users/([^/]+)(?:/|$)`)
	sessionPlaybackPattern = regexp.MustCompile(`(?i)^/(?:emby/)?Sessions/(?:Playing(?:/[^/?]+)?|Capabilities(?:/Full)?)(?:$|[/?])`)
)

const proxyPlaybackUserAgent = "Mozilla/5.0"
const sub115ModeName = "sub115"

const (
	directURLResolveTimeout       = 15 * time.Second
	sub115ResolveTimeout          = 45 * time.Second
	sub115WarmWindow              = 30 * time.Second
	flowpanRuntimeTTL             = 30 * time.Second
	redirectHitLogWindow          = 30 * time.Second
	sessionPlaybackLogTTL         = 6 * time.Hour
	itemUserCacheTTL              = 10 * time.Minute
	itemUserCacheMaxEntries       = 4096
	itemPathCacheTTL              = 30 * time.Minute
	itemPathCacheMaxEntries       = 4096
	strmValueCacheMaxEntries      = 4096
	hitLogSweepInterval           = time.Second
	directURLRefreshSafetyWindow  = 5 * time.Minute
	directURLFallbackMinRemaining = 30 * time.Second
	directURLCacheMaxEntries      = 4096
)

type Proxy struct {
	home               string
	appBaseURL         string
	logf               func(string, ...any)
	runtimeMu          sync.Mutex
	runtime            *service.Flowpan
	runtimeAt          time.Time
	cacheMu            sync.Mutex
	itemUsers          map[string]itemUserCacheEntry
	itemPaths          map[string]itemPathCacheEntry
	sub115Warm         map[string]time.Time
	directMu           sync.Mutex
	directURLs         map[string]directURLCacheEntry
	directRunMu        sync.Mutex
	directRuns         map[string]*directURLResolveRun
	proxyResourceMu    sync.Mutex
	proxyResources     map[string]*proxyPlaybackResource
	proxyRangeMu       sync.Mutex
	proxyRangeRuns     map[string]*proxyRangeRun
	proxyRangeCache    map[string]proxyRangeCacheEntry
	proxyRangeBytes    int64
	proxyUpstreamMu    sync.Mutex
	proxyUpstreamSlots map[string]chan struct{}
	strmMu             sync.Mutex
	strmValues         map[string]strmValueCacheEntry
	hitLogMu           sync.Mutex
	hitLogs            map[string]time.Time
	hitLogSweepAt      time.Time
	streamHTTP         *http.Client
}

type itemPayload struct {
	Path         string            `json:"Path"`
	MediaSources []itemMediaSource `json:"MediaSources"`
}

type itemListPayload struct {
	Items []itemPayload `json:"Items"`
}

type itemMediaSource struct {
	ID            string `json:"Id"`
	MediaSourceID string `json:"MediaSourceId"`
	Path          string `json:"Path"`
}

type itemLookupRequest struct {
	Path  string
	Query string
	List  bool
}

type embySessionPlaybackPayload struct {
	UserID         string `json:"UserId"`
	ItemID         string `json:"ItemId"`
	NowPlayingItem struct {
		ID string `json:"Id"`
	} `json:"NowPlayingItem"`
}

func NewProxy(home string, appBaseURL string, logf func(string, ...any)) *Proxy {
	return &Proxy{
		home:               home,
		appBaseURL:         strings.TrimRight(strings.TrimSpace(appBaseURL), "/"),
		logf:               logf,
		itemUsers:          map[string]itemUserCacheEntry{},
		itemPaths:          map[string]itemPathCacheEntry{},
		sub115Warm:         map[string]time.Time{},
		directURLs:         map[string]directURLCacheEntry{},
		directRuns:         map[string]*directURLResolveRun{},
		proxyResources:     map[string]*proxyPlaybackResource{},
		proxyRangeRuns:     map[string]*proxyRangeRun{},
		proxyRangeCache:    map[string]proxyRangeCacheEntry{},
		proxyUpstreamSlots: map[string]chan struct{}{},
		strmValues:         map[string]strmValueCacheEntry{},
		hitLogs:            map[string]time.Time{},
		streamHTTP:         newStreamHTTPClient(),
	}
}

func (p *Proxy) ResetRuntime() {
	if p == nil {
		return
	}
	p.runtimeMu.Lock()
	p.runtime = nil
	p.runtimeAt = time.Time{}
	p.runtimeMu.Unlock()
}

func (p *Proxy) log(format string, args ...any) {
	if p != nil && p.logf != nil {
		p.logf(format, args...)
	}
}

func (p *Proxy) flowpan() (*service.Flowpan, error) {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	if p.runtime != nil && time.Since(p.runtimeAt) < flowpanRuntimeTTL {
		return p.runtime, nil
	}
	flowpan, err := service.New(p.home)
	if err != nil {
		return nil, err
	}
	flowpan.SetLogger(p.log)
	p.runtime = flowpan
	p.runtimeAt = time.Now()
	return flowpan, nil
}

func itemUserCacheKey(itemID string, userAgent ...string) string {
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return ""
	}
	ua := normalizeDirectURLUserAgent(firstString(userAgent...))
	if ua == "NoUA" {
		return itemID
	}
	return itemID + "\x00" + ua
}

type itemUserCacheEntry struct {
	UserID   string
	LastSeen time.Time
}

type itemPathCacheEntry struct {
	Path     string
	LastSeen time.Time
}

func firstString(values ...string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func (p *Proxy) rememberItemUser(itemID string, userID string, userAgent ...string) {
	itemID = strings.TrimSpace(itemID)
	userID = strings.TrimSpace(userID)
	key := itemUserCacheKey(itemID, userAgent...)
	if key == "" || userID == "" {
		return
	}
	now := time.Now()
	p.cacheMu.Lock()
	if p.itemUsers == nil {
		p.itemUsers = map[string]itemUserCacheEntry{}
	}
	pruneItemUserCacheLocked(p.itemUsers, now, key)
	p.itemUsers[key] = itemUserCacheEntry{UserID: userID, LastSeen: now}
	p.cacheMu.Unlock()
}

func (p *Proxy) cachedItemUser(itemID string, userAgent ...string) string {
	key := itemUserCacheKey(itemID, userAgent...)
	if key == "" {
		return ""
	}
	now := time.Now()
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	entry, ok := p.itemUsers[key]
	if !ok || now.Sub(entry.LastSeen) >= itemUserCacheTTL {
		delete(p.itemUsers, key)
		return ""
	}
	entry.LastSeen = now
	p.itemUsers[key] = entry
	return entry.UserID
}

func (p *Proxy) clearItemUser(itemID string, userAgent ...string) {
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return
	}
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	if len(userAgent) > 0 && strings.TrimSpace(firstString(userAgent...)) != "" {
		delete(p.itemUsers, itemUserCacheKey(itemID, userAgent...))
		return
	}
	for key := range p.itemUsers {
		if key == itemID || strings.HasPrefix(key, itemID+"\x00") {
			delete(p.itemUsers, key)
		}
	}
}

func pruneItemUserCacheLocked(entries map[string]itemUserCacheEntry, now time.Time, keepKey string) {
	for key, entry := range entries {
		if now.Sub(entry.LastSeen) >= itemUserCacheTTL {
			delete(entries, key)
		}
	}
	for len(entries) >= itemUserCacheMaxEntries {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range entries {
			if key != keepKey && (oldestKey == "" || entry.LastSeen.Before(oldest)) {
				oldestKey, oldest = key, entry.LastSeen
			}
		}
		if oldestKey == "" {
			return
		}
		delete(entries, oldestKey)
	}
}

func itemPathCacheKey(itemID string, mediaSourceID string) string {
	itemID = strings.TrimSpace(itemID)
	mediaSourceID = strings.TrimSpace(mediaSourceID)
	if mediaSourceID == "" {
		return itemID
	}
	return itemID + "\x00" + mediaSourceID
}

func (p *Proxy) rememberItemPath(itemID string, mediaSourceID string, itemPath string) {
	key := itemPathCacheKey(itemID, mediaSourceID)
	itemPath = strings.TrimSpace(itemPath)
	if key == "" || itemPath == "" {
		return
	}
	p.cacheMu.Lock()
	if p.itemPaths == nil {
		p.itemPaths = map[string]itemPathCacheEntry{}
	}
	now := time.Now()
	pruneItemPathCacheLocked(p.itemPaths, now, key)
	if previous := p.itemPaths[key].Path; isSTRMPath(previous) && !isSTRMPath(itemPath) {
		p.cacheMu.Unlock()
		return
	}
	p.itemPaths[key] = itemPathCacheEntry{Path: itemPath, LastSeen: now}
	p.cacheMu.Unlock()
}

func (p *Proxy) cachedItemPath(itemID string, mediaSourceID string) string {
	key := itemPathCacheKey(itemID, mediaSourceID)
	if key == "" {
		return ""
	}
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	entry, ok := p.itemPaths[key]
	if !ok || time.Since(entry.LastSeen) >= itemPathCacheTTL {
		delete(p.itemPaths, key)
		return ""
	}
	entry.LastSeen = time.Now()
	p.itemPaths[key] = entry
	return entry.Path
}

func pruneItemPathCacheLocked(entries map[string]itemPathCacheEntry, now time.Time, keepKey string) {
	for key, entry := range entries {
		if now.Sub(entry.LastSeen) >= itemPathCacheTTL {
			delete(entries, key)
		}
	}
	for len(entries) >= itemPathCacheMaxEntries {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range entries {
			if key != keepKey && (oldestKey == "" || entry.LastSeen.Before(oldest)) {
				oldestKey, oldest = key, entry.LastSeen
			}
		}
		if oldestKey == "" {
			return
		}
		delete(entries, oldestKey)
	}
}

func (p *Proxy) shouldWarmSub115(pickcode string) bool {
	pickcode = strings.TrimSpace(strings.ToLower(pickcode))
	if pickcode == "" {
		return false
	}
	now := time.Now()
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	if p.sub115Warm == nil {
		p.sub115Warm = map[string]time.Time{}
	}
	for cached, last := range p.sub115Warm {
		if now.Sub(last) >= sub115WarmWindow {
			delete(p.sub115Warm, cached)
		}
	}
	if len(p.sub115Warm) >= itemPathCacheMaxEntries {
		oldestKey := ""
		var oldest time.Time
		for cached, last := range p.sub115Warm {
			if oldestKey == "" || last.Before(oldest) {
				oldestKey, oldest = cached, last
			}
		}
		if oldestKey != "" {
			delete(p.sub115Warm, oldestKey)
		}
	}
	if last, ok := p.sub115Warm[pickcode]; ok && now.Sub(last) < sub115WarmWindow {
		return false
	}
	p.sub115Warm[pickcode] = now
	return true
}

func (p *Proxy) cachedPlaybackItemPath(cfg core.Config, itemID string, mediaSourceID string) string {
	if itemPath := p.cachedItemPath(itemID, mediaSourceID); itemPath != "" {
		return itemPath
	}
	return ""
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if itemID, userID := extractDetailItemUser(r.URL.Path); itemID != "" && userID != "" {
		p.rememberItemUser(itemID, userID, r.UserAgent())
	}
	flowpan, err := p.flowpan()
	if err != nil {
		p.log("[emby] init failed: %v", err)
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg := flowpan.Config()
	if !cfg.EmbyEnabled {
		p.log("[emby] request rejected: proxy disabled")
		writeJSONError(w, http.StatusServiceUnavailable, "Emby proxy disabled")
		return
	}
	target, err := url.Parse(strings.TrimSpace(cfg.EmbyTargetURL))
	if err != nil || target.Scheme == "" || target.Host == "" {
		p.log("[emby] request rejected: invalid upstream url")
		writeJSONError(w, http.StatusServiceUnavailable, "Emby 目标地址无效")
		return
	}
	if isEmbySessionPlaybackPath(r.URL.Path) {
		p.rememberSessionPlaybackUser(r)
		if p.shouldLogSessionForward(r.URL.Path, r.UserAgent()) {
			p.log("[emby][session] forward method=%s path=%s ua=%s", r.Method, r.URL.Path, trimLogValue(r.UserAgent(), 80))
		}
		p.proxyUpstream(w, r, target, cfg.EmbyAPIKey)
		return
	}
	if isPlaybackInfoWarmPath(r.URL.Path) {
		p.tryWarmItemPath(r, flowpan, cfg, target)
	}
	if handled, err := p.tryProxyItemMetadata(w, r, flowpan, target, cfg.EmbyAPIKey); handled {
		if err != nil {
			p.log("[emby] metadata proxy failed path=%s err=%v", r.URL.Path, err)
			writeJSONError(w, http.StatusBadGateway, err.Error())
		}
		return
	}
	if handled, err := p.tryHandlePlayback(w, r, flowpan, cfg, target); handled {
		if err != nil {
			p.log("[emby] playback failed path=%s err=%v", r.URL.Path, err)
			writeJSONError(w, http.StatusBadGateway, err.Error())
		}
		return
	}
	p.proxyUpstream(w, r, target, cfg.EmbyAPIKey)
}

func (p *Proxy) rememberSessionPlaybackUser(r *http.Request) {
	if p == nil || r == nil || r.Body == nil || r.Method != http.MethodPost {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		return
	}
	// Restore the body so the upstream Emby server receives the exact payload.
	r.Body = io.NopCloser(bytes.NewReader(body))
	var payload embySessionPlaybackPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return
	}
	itemID := strings.TrimSpace(payload.ItemID)
	if itemID == "" {
		itemID = strings.TrimSpace(payload.NowPlayingItem.ID)
	}
	userID := strings.TrimSpace(payload.UserID)
	if itemID == "" {
		return
	}
	if isEmbySessionStoppedPath(r.URL.Path) {
		p.clearItemUser(itemID, r.UserAgent())
		return
	}
	if userID == "" {
		return
	}
	p.rememberItemUser(itemID, userID, r.UserAgent())
	p.log("[emby][session] playback user cached item=%s userId=%s", itemID, userID)
}

func (p *Proxy) tryHandlePlayback(w http.ResponseWriter, r *http.Request, flowpan *service.Flowpan, cfg core.Config, target *url.URL) (bool, error) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false, nil
	}
	itemID := extractPlaybackItemID(r.URL.Path)
	if itemID == "" {
		return false, nil
	}
	logUA := trimLogValue(r.UserAgent(), 80)
	playbackCacheIdentity := embyPlaybackCacheIdentity(r)
	playbackIdentityHash := shortProxyHash(playbackCacheIdentity)
	embyUserID := extractRequestUserID(r)
	if embyUserID == "" {
		embyUserID = p.cachedItemUser(itemID, r.UserAgent())
	}
	ctx, cancel := playbackLookupContext(r.Context())
	defer cancel()
	mediaSourceID := extractMediaSourceID(r.URL)
	itemPath := p.cachedPlaybackItemPath(cfg, itemID, mediaSourceID)
	if itemPath == "" {
		item, err := p.lookupItem(ctx, r, target, cfg.EmbyAPIKey, itemID)
		if err != nil {
			p.log("[emby] skip item=%s mediaSourceId=%s reason=lookup-failed err=%v", itemID, mediaSourceID, err)
			return false, nil
		}
		itemPath = extractItemPath(item, mediaSourceID)
		if embyUserID == "" {
			embyUserID = extractRequestUserID(r)
			if embyUserID == "" {
				embyUserID = p.cachedItemUser(itemID, r.UserAgent())
			}
		}
	}
	playbackValue := itemPath
	pickcode := extractSTRMPickcode(playbackValue)
	sourceIsSTRM := isSTRMPath(itemPath)
	if sourceIsSTRM {
		strmPath := resolveConfiguredSTRMPath(cfg, itemPath)
		if strmPath == "" {
			p.log("[emby] skip item=%s mediaSourceId=%s reason=strm-path-miss path=%s localRoot=%s", itemID, mediaSourceID, itemPath, cfg.StrmLocalPath)
			return false, nil
		}
		strmValue, strmPickcode, err := p.readSTRMValue(strmPath)
		if err != nil || strmValue == "" {
			p.log("[emby] skip item=%s mediaSourceId=%s reason=strm-empty file=%s err=%v", itemID, mediaSourceID, strmPath, err)
			return false, nil
		}
		playbackValue = strmValue
		pickcode = strmPickcode
	}
	if pickcode == "" {
		p.log("[emby] skip item=%s mediaSourceId=%s reason=not-strm path=%s", itemID, mediaSourceID, itemPath)
		return false, nil
	}
	sub115PoolAccountID := ""
	sub115PoolRuleMode := false
	sub115PoolRuleMode = flowpan.Sub115PoolRulesConfigured()
	if account, ok := flowpan.Sub115PoolAccountForEmbyUser(embyUserID); ok {
		sub115PoolAccountID = account.ID
		if p.shouldLogOnce("sub115-pool\x00"+embyUserID+"\x00account\x00"+account.ID, redirectHitLogWindow) {
			p.log("[emby][sub115-pool] item=%s userId=%s account=%s", itemID, embyUserID, account.ID)
		}
	} else if rule, ok := flowpan.Sub115PoolRuleForEmbyUser(embyUserID); ok {
		p.log("[emby][sub115-pool] item=%s userId=%s route=blocked account=%s reason=account-unavailable", itemID, embyUserID, rule.AccountID)
		writeJSONError(w, http.StatusForbidden, "Emby 用户绑定的小号不可用，请检查小号登录状态")
		return true, nil
	} else if sub115PoolRuleMode {
		if p.shouldLogOnce("sub115-pool\x00"+embyUserID+"\x00main115\x00no-matching-rule", redirectHitLogWindow) {
			p.log("[emby][sub115-pool] item=%s userId=%s route=main115 reason=no-matching-rule", itemID, embyUserID)
		}
	} else {
		if p.shouldLogOnce("sub115-pool\x00"+embyUserID+"\x00main115\x00pool-disabled", redirectHitLogWindow) {
			p.log("[emby][sub115-pool] item=%s userId=%s route=main115 reason=pool-disabled", itemID, embyUserID)
		}
	}
	playbackDeliveryMode, playbackPolicySource := core.ResolveEmbyPlaybackMode(cfg, embyUserID)
	if playbackDeliveryMode == core.EmbyModeDisabled {
		p.log("[emby][policy] item=%s mediaSourceId=%s userId=%s policy_source=%s playback_policy=%s", itemID, mediaSourceID, embyUserID, playbackPolicySource, playbackDeliveryMode)
		writeJSONError(w, http.StatusForbidden, "Emby user is blocked from Flowpan playback")
		return true, nil
	}
	if playbackDeliveryMode != core.EmbyModeProxy {
		redirectURL, cached, playbackPickcode, playbackMode, err := p.resolveSTRMRedirectURL(r, flowpan, playbackValue, r.UserAgent(), sub115PoolAccountID, sub115PoolRuleMode)
		if err != nil {
			return true, err
		}
		if redirectURL == "" {
			return true, fmt.Errorf("STRM 播放地址为空")
		}
		if cached {
			if p.shouldLogRedirectCacheHit(itemID, playbackPickcode, itemPath) {
				p.log("[emby][redirect] item=%s mediaSourceId=%s cache=hit mode=%s pickcode=%s source=%s ua=%s playback_key=%s policy_source=%s", itemID, mediaSourceID, playbackMode, playbackPickcode, itemPath, logUA, playbackIdentityHash, playbackPolicySource)
			}
		} else {
			p.log("[emby][redirect] item=%s mediaSourceId=%s cache=miss mode=%s source_pickcode=%s pickcode=%s source=%s url_hash=%s refresh_at=%s expires=%s ua=%s playback_key=%s policy_source=%s", itemID, mediaSourceID, playbackMode, pickcode, playbackPickcode, itemPath, shortProxyHash(redirectURL), formatProxyResourceExpiry(directURLRefreshAt(redirectURL)), formatProxyResourceExpiry(directURLExpiresAt(redirectURL)), logUA, playbackIdentityHash, playbackPolicySource)
		}
		if playbackMode == sub115ModeName {
			p.log("[emby][redirect] item=%s mediaSourceId=%s cache=%s mode=%s source_pickcode=%s pickcode=%s ua=%s playback_key=%s reason=sub115-client-ua", itemID, mediaSourceID, cacheStatus(cached), playbackMode, pickcode, playbackPickcode, logUA, playbackIdentityHash)
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "User-Agent")
		http.Redirect(w, r, redirectURL, http.StatusFound)
		return true, nil
	}
	downloadURL, cached, playbackPickcode, playbackMode, resourceKey, lease, err := p.acquireProxyPlaybackResource(r.Context(), flowpan, pickcode, proxyPlaybackUserAgent, sub115PoolAccountID, sub115PoolRuleMode)
	if err != nil {
		return true, err
	}
	if lease != nil {
		defer lease.Release()
	}
	p.log("[emby][proxy] item=%s mediaSourceId=%s cache=%s mode=%s source_pickcode=%s pickcode=%s policy_source=%s", itemID, mediaSourceID, cacheStatus(cached), playbackMode, pickcode, playbackPickcode, playbackPolicySource)
	if err := p.proxyRemoteStreamForResource(w, r, downloadURL, proxyPlaybackUserAgent, resourceKey); err != nil {
		if isClientDisconnectError(err) {
			return true, nil
		}
		return true, err
	}
	return true, nil
}

func (p *Proxy) proxyUpstream(w http.ResponseWriter, r *http.Request, target *url.URL, apiKey string) {
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorHandler = func(rw http.ResponseWriter, _ *http.Request, err error) {
		writeJSONError(rw, http.StatusBadGateway, err.Error())
	}
	originalDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		originalDirector(req)
		req.Host = target.Host
		injectRequestToken(req, r, apiKey)
	}
	proxy.ServeHTTP(w, r)
}

func (p *Proxy) lookupItem(ctx context.Context, incoming *http.Request, target *url.URL, apiKey string, itemID string) (itemPayload, error) {
	userID := extractRequestUserID(incoming)
	if userID == "" {
		userID = p.cachedItemUser(itemID, incoming.UserAgent())
	}
	if userID != "" {
		p.log("[emby] lookup item=%s userId=%s", itemID, userID)
	} else {
		p.log("[emby] lookup item=%s userId=<empty>", itemID)
	}
	query := url.Values{}
	query.Set("Fields", "Path,MediaSources")
	lookups := []itemLookupRequest{}
	if userID != "" {
		lookups = append(lookups, itemLookupRequest{
			Path:  "/Users/" + url.PathEscape(userID) + "/Items/" + url.PathEscape(itemID),
			Query: query.Encode(),
		})
	}
	listQuery := url.Values{}
	listQuery.Set("Fields", "Path,MediaSources")
	listQuery.Set("Ids", itemID)
	if userID != "" {
		listQuery.Set("UserId", userID)
	}
	lookups = append(lookups, itemLookupRequest{
		Path:  "/Items",
		Query: listQuery.Encode(),
		List:  true,
	})
	for _, lookup := range lookups {
		var item itemPayload
		endpoint := joinTargetURL(target, lookup.Path, lookup.Query)
		p.log("[emby] lookup item=%s endpoint=%s", itemID, endpoint)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return itemPayload{}, err
		}
		copyForwardHeaders(req.Header, incoming.Header)
		req.Header.Del("Accept-Encoding")
		req.Header.Set("Accept-Encoding", "identity")
		injectRequestToken(req, incoming, apiKey)
		resp, err := p.streamHTTP.Do(req)
		if err != nil {
			continue
		}
		func() {
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				err = fmt.Errorf("上游 Emby 查询失败: %d", resp.StatusCode)
				return
			}
			if lookup.List {
				var list itemListPayload
				if decodeErr := json.NewDecoder(resp.Body).Decode(&list); decodeErr != nil {
					err = decodeErr
					return
				}
				if len(list.Items) == 0 {
					err = fmt.Errorf("upstream Emby returned no item")
					return
				}
				item = list.Items[0]
			} else {
				if decodeErr := json.NewDecoder(resp.Body).Decode(&item); decodeErr != nil {
					err = decodeErr
					return
				}
			}
			err = nil
		}()
		if err == nil {
			mediaSourceID := extractMediaSourceID(incoming.URL)
			itemPath := extractItemPath(item, mediaSourceID)
			if itemPath != "" {
				p.rememberItemPath(itemID, mediaSourceID, itemPath)
			}
			if genericPath := strings.TrimSpace(item.Path); genericPath != "" {
				p.rememberItemPath(itemID, "", genericPath)
			}
			for _, source := range item.MediaSources {
				sourcePath := strings.TrimSpace(source.Path)
				if sourcePath == "" {
					continue
				}
				if sourceID := strings.TrimSpace(source.ID); sourceID != "" {
					p.rememberItemPath(itemID, sourceID, sourcePath)
				}
				if sourceID := strings.TrimSpace(source.MediaSourceID); sourceID != "" {
					p.rememberItemPath(itemID, sourceID, sourcePath)
				}
			}
			return item, nil
		}
	}
	return itemPayload{}, fmt.Errorf("未获取到 Emby 条目")
}

func (p *Proxy) tryWarmItemPath(r *http.Request, flowpan *service.Flowpan, cfg core.Config, target *url.URL) {
	itemID, userID := extractDetailItemUser(r.URL.Path)
	if itemID == "" || userID == "" {
		return
	}
	mediaSourceID := extractMediaSourceID(r.URL)
	waitReady := isPlaybackInfoWarmPath(r.URL.Path)
	if cachedPath := p.cachedItemPath(itemID, mediaSourceID); isSTRMPath(cachedPath) {
		p.tryWarmSub115PlaybackEntry(flowpan, cfg, itemID, mediaSourceID, cachedPath, userID, waitReady)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	item, err := p.lookupItem(ctx, r, target, cfg.EmbyAPIKey, itemID)
	if err != nil {
		return
	}
	itemPath := extractItemPath(item, extractMediaSourceID(r.URL))
	if itemPath == "" {
		return
	}
	p.rememberItemPath(itemID, mediaSourceID, itemPath)
	p.log("[emby] warm item=%s userId=%s path=%s", itemID, userID, itemPath)
	p.tryWarmSub115PlaybackEntry(flowpan, cfg, itemID, mediaSourceID, itemPath, userID, waitReady)
}

func (p *Proxy) tryWarmSub115PlaybackEntry(flowpan *service.Flowpan, cfg core.Config, itemID string, mediaSourceID string, itemPath string, embyUserID string, waitReady bool) {
	if flowpan == nil || !isSTRMPath(itemPath) {
		return
	}
	strmPath := resolveConfiguredSTRMPath(cfg, itemPath)
	if strmPath == "" {
		return
	}
	_, pickcode, err := p.readSTRMValue(strmPath)
	if err != nil || pickcode == "" {
		return
	}
	warmCtx := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), sub115ResolveTimeout+20*time.Second)
	}
	logPool := func(accountID string, sourcePickcode string, err error) {
		if err != nil {
			p.log("[emby][warm] sub115 pool ready failed item=%s mediaSourceId=%s account=%s source_pickcode=%s err=%v", itemID, mediaSourceID, accountID, sourcePickcode, err)
		} else {
			p.log("[emby][warm] sub115 pool ready item=%s mediaSourceId=%s account=%s source_pickcode=%s", itemID, mediaSourceID, accountID, sourcePickcode)
		}
	}
	logLegacy := func(sourcePickcode string, err error) {
		if err != nil {
			p.log("[emby][warm] sub115 ready failed item=%s mediaSourceId=%s source_pickcode=%s err=%v", itemID, mediaSourceID, sourcePickcode, err)
		} else {
			p.log("[emby][warm] sub115 ready item=%s mediaSourceId=%s source_pickcode=%s", itemID, mediaSourceID, sourcePickcode)
		}
	}
	if account, ok := flowpan.Sub115PoolAccountForEmbyUser(embyUserID); ok {
		if waitReady {
			ctx, cancel := warmCtx()
			defer cancel()
			_, err := flowpan.ResolveSub115PoolPlaybackEntry(ctx, pickcode, account)
			logPool(account.ID, pickcode, err)
			return
		}
		if !p.shouldWarmSub115("pool:" + account.ID + ":" + pickcode) {
			return
		}
		go func(sourcePickcode string, poolAccount service.Sub115PoolAccount) {
			ctx, cancel := warmCtx()
			defer cancel()
			_, err := flowpan.ResolveSub115PoolPlaybackEntry(ctx, sourcePickcode, poolAccount)
			logPool(poolAccount.ID, sourcePickcode, err)
		}(pickcode, account)
		return
	}
	if flowpan.Sub115PoolRulesConfigured() || !cfg.Sub115Enabled {
		return
	}
	if waitReady {
		ctx, cancel := warmCtx()
		defer cancel()
		_, err := flowpan.ResolveSub115PlaybackEntry(ctx, pickcode)
		logLegacy(pickcode, err)
		return
	}
	if !p.shouldWarmSub115("legacy:" + pickcode) {
		return
	}
	go func(sourcePickcode string) {
		ctx, cancel := warmCtx()
		defer cancel()
		_, err := flowpan.ResolveSub115PlaybackEntry(ctx, sourcePickcode)
		logLegacy(sourcePickcode, err)
	}(pickcode)
}

func extractDetailItemUser(requestPath string) (string, string) {
	match := detailItemUserPattern.FindStringSubmatch(strings.TrimSpace(requestPath))
	if len(match) != 3 {
		return "", ""
	}
	itemID := strings.TrimSpace(match[2])
	if strings.EqualFold(itemID, "Resume") || strings.EqualFold(itemID, "Counts") || strings.EqualFold(itemID, "Latest") {
		return "", ""
	}
	return itemID, strings.TrimSpace(match[1])
}

func isPlaybackInfoWarmPath(requestPath string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(requestPath)), "/playbackinfo")
}

func joinTargetURL(target *url.URL, requestPath string, query string) string {
	clone := *target
	basePath := strings.TrimRight(clone.Path, "/")
	if requestPath == "" {
		requestPath = "/"
	}
	if !strings.HasPrefix(requestPath, "/") {
		requestPath = "/" + requestPath
	}
	clone.Path = basePath + requestPath
	clone.RawPath = clone.Path
	clone.RawQuery = query
	return clone.String()
}

func extractPlaybackItemID(requestPath string) string {
	requestPath = strings.TrimSpace(requestPath)
	if requestPath == "" {
		return ""
	}
	if match := itemDownloadPattern.FindStringSubmatch(requestPath); len(match) == 2 {
		return strings.TrimSpace(match[1])
	}
	if videoSidecarPattern.MatchString(requestPath) {
		return ""
	}
	if match := videoStreamPattern.FindStringSubmatch(requestPath); len(match) == 2 {
		return strings.TrimSpace(match[1])
	}
	return ""
}

func isEmbySessionPlaybackPath(requestPath string) bool {
	return sessionPlaybackPattern.MatchString(strings.TrimSpace(requestPath))
}

func extractMediaSourceID(target *url.URL) string {
	if target == nil {
		return ""
	}
	for _, key := range []string{"MediaSourceId", "mediaSourceId", "media_source_id"} {
		if value := strings.TrimSpace(target.Query().Get(key)); value != "" {
			return value
		}
	}
	return ""
}

func extractUserID(target *url.URL) string {
	if target == nil {
		return ""
	}
	for _, key := range []string{"UserId", "userId", "user_id"} {
		if value := strings.TrimSpace(target.Query().Get(key)); value != "" {
			return value
		}
	}
	if match := userIDFromPathPattern.FindStringSubmatch(strings.TrimSpace(target.Path)); len(match) == 2 {
		return strings.TrimSpace(match[1])
	}
	return ""
}

func extractRequestUserID(r *http.Request) string {
	if r == nil {
		return ""
	}
	if userID := extractUserID(r.URL); userID != "" {
		return userID
	}
	return strings.TrimSpace(embyAuthorizationParameter(r.Header.Get("X-Emby-Authorization"), "UserId"))
}

func extractItemPath(payload itemPayload, mediaSourceID string) string {
	mediaSourceID = strings.TrimSpace(mediaSourceID)
	if mediaSourceID != "" {
		for _, source := range payload.MediaSources {
			if strings.TrimSpace(source.ID) == mediaSourceID || strings.TrimSpace(source.MediaSourceID) == mediaSourceID {
				if candidate := strings.TrimSpace(source.Path); candidate != "" {
					return candidate
				}
			}
		}
	}
	if candidate := strings.TrimSpace(payload.Path); candidate != "" {
		return candidate
	}
	for _, source := range payload.MediaSources {
		if candidate := strings.TrimSpace(source.Path); candidate != "" {
			return candidate
		}
	}
	return ""
}

func isSTRMPath(filename string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(filename)), ".strm")
}

func resolveSTRMPath(localRoot string, itemPath string) string {
	localRoot = strings.TrimSpace(localRoot)
	itemPath = strings.TrimSpace(itemPath)
	if itemPath == "" {
		return ""
	}
	candidates := []string{filepath.Clean(itemPath)}
	normalized := filepath.ToSlash(itemPath)
	if localRoot != "" {
		parts := make([]string, 0, 8)
		for _, segment := range strings.Split(normalized, "/") {
			segment = strings.TrimSpace(segment)
			if segment != "" {
				parts = append(parts, segment)
			}
		}
		if len(parts) > 0 {
			relativeParts := parts
			if strings.HasPrefix(normalized, "/") && len(parts) > 1 {
				relativeParts = parts[1:]
			}
			if len(relativeParts) > 0 {
				candidates = append(candidates, filepath.Join(append([]string{localRoot}, relativeParts...)...))
			}
		}
	}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		candidate = filepath.Clean(candidate)
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func resolveConfiguredSTRMPath(cfg core.Config, itemPath string) string {
	return resolveSTRMPath(cfg.StrmLocalPath, itemPath)
}

func readSTRMValue(filename string) (string, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return "", err
	}
	content := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return line, nil
	}
	return "", nil
}

func (p *Proxy) readSTRMValue(filename string) (string, string, error) {
	info, err := os.Stat(filename)
	if err != nil {
		return "", "", err
	}
	if info.IsDir() {
		return "", "", fmt.Errorf("strm path is directory")
	}
	p.strmMu.Lock()
	if entry, ok := p.strmValues[filename]; ok && entry.Size == info.Size() && entry.ModTime.Equal(info.ModTime()) {
		entry.LastUsed = time.Now()
		p.strmValues[filename] = entry
		p.strmMu.Unlock()
		return entry.Value, entry.Pickcode, nil
	}
	p.strmMu.Unlock()

	value, err := readSTRMValue(filename)
	if err != nil {
		return "", "", err
	}
	entry := strmValueCacheEntry{
		Value:    value,
		Pickcode: extractSTRMPickcode(value),
		Size:     info.Size(),
		ModTime:  info.ModTime(),
		LastUsed: time.Now(),
	}
	p.strmMu.Lock()
	if p.strmValues == nil {
		p.strmValues = map[string]strmValueCacheEntry{}
	}
	if len(p.strmValues) >= strmValueCacheMaxEntries {
		oldestKey := ""
		var oldest time.Time
		for key, cached := range p.strmValues {
			if key != filename && (oldestKey == "" || cached.LastUsed.Before(oldest)) {
				oldestKey, oldest = key, cached.LastUsed
			}
		}
		if oldestKey != "" {
			delete(p.strmValues, oldestKey)
		}
	}
	p.strmValues[filename] = entry
	p.strmMu.Unlock()
	return entry.Value, entry.Pickcode, nil
}

func (p *Proxy) resolveSTRMRedirectURL(r *http.Request, flowpan *service.Flowpan, value string, userAgent string, sub115PoolAccountID string, sub115PoolRuleMode bool) (string, bool, string, string, error) {
	if pickcode := extractSTRMPickcode(value); pickcode != "" && flowpan != nil {
		if strings.TrimSpace(userAgent) == "" && r != nil {
			userAgent = r.UserAgent()
		}
		redirectURL, cached, playbackPickcode, playbackMode, err := p.resolvePickcodeRedirectURL(r.Context(), flowpan, pickcode, userAgent, sub115PoolAccountID, sub115PoolRuleMode, embyPlaybackCacheIdentity(r))
		if err == nil && strings.TrimSpace(redirectURL) != "" {
			return strings.TrimSpace(redirectURL), cached, playbackPickcode, playbackMode, nil
		}
		if err == nil {
			err = fmt.Errorf("直链解析结果为空")
		}
		if sub115PoolAccountID != "" || (!sub115PoolRuleMode && flowpan.Config().Sub115Enabled) {
			p.log("[emby][redirect] sub115 failed source_pickcode=%s fallback=disabled err=%v", pickcode, err)
			return "", false, "", sub115ModeName, err
		}
		p.log("[emby] redirect resolve failed pickcode=%s err=%v", pickcode, err)
		if isBadPickcodeError(err) {
			return p.normalizeSTRMRedirectURL(r, value), false, pickcode, "main115", nil
		}
		return "", false, pickcode, "main115", err
	}
	return p.normalizeSTRMRedirectURL(r, value), false, extractSTRMPickcode(value), "main115", nil
}

func (p *Proxy) resolvePickcodeRedirectURL(ctx context.Context, flowpan *service.Flowpan, pickcode string, userAgent string, sub115PoolAccountID string, sub115PoolRuleMode bool, cacheIdentity ...string) (string, bool, string, string, error) {
	playbackMode := "main115"
	cachePickcode := playbackDirectURLCacheScope(flowpan, sub115PoolAccountID, sub115PoolRuleMode) + ":" + pickcode
	if sub115PoolAccountID != "" || (!sub115PoolRuleMode && flowpan != nil && flowpan.Config().Sub115Enabled) {
		playbackMode = sub115ModeName
	}
	key := directURLCacheKey(cachePickcode, userAgent, cacheIdentity...)
	if cachedEntry, ok := p.cachedDirectURLInfo(key); ok {
		cachedPickcode := strings.TrimSpace(cachedEntry.Pickcode)
		if cachedPickcode == "" {
			cachedPickcode = pickcode
		}
		cachedMode := strings.TrimSpace(cachedEntry.Mode)
		if cachedMode == "" {
			cachedMode = playbackMode
		}
		return cachedEntry.URL, true, cachedPickcode, cachedMode, nil
	}
	staleURL, staleExpiresAt, hasStaleURL := p.staleDirectURL(key)
	run, owner := p.beginPlaybackDirectResolve(key)
	if !owner {
		waitCtx, waitCancel := directURLResolveContext(ctx, flowpan, sub115PoolAccountID)
		defer waitCancel()
		select {
		case <-run.done:
			if run.err != nil {
				return "", false, "", playbackMode, run.err
			}
			runPickcode := strings.TrimSpace(run.pickcode)
			if runPickcode == "" {
				runPickcode = pickcode
			}
			runMode := strings.TrimSpace(run.mode)
			if runMode == "" {
				runMode = playbackMode
			}
			return run.url, true, runPickcode, runMode, nil
		case <-waitCtx.Done():
			return "", false, "", playbackMode, waitCtx.Err()
		}
	}

	resolveCtx, cancel := directURLResolveContext(ctx, flowpan, sub115PoolAccountID)
	defer cancel()
	var playback service.PlaybackRedirect
	var err error
	if sub115PoolAccountID != "" {
		playback, err = flowpan.PlaybackRedirectURLForSub115Account(resolveCtx, pickcode, userAgent, sub115PoolAccountID, cacheIdentity...)
	} else if sub115PoolRuleMode {
		rawURL, directErr := flowpan.RedirectURLFast(resolveCtx, pickcode, userAgent)
		if directErr != nil {
			err = directErr
		} else {
			playback = service.PlaybackRedirect{URL: rawURL, Mode: "main115", Pickcode: pickcode, SourcePickcode: pickcode}
		}
	} else {
		playback, err = flowpan.PlaybackRedirectURL(resolveCtx, pickcode, userAgent, cacheIdentity...)
	}
	if err != nil {
		if hasStaleURL && directURLRefreshFallbackAllowed(staleExpiresAt) {
			p.log("[emby][redirect] refresh=failed fallback=stale pickcode=%s url_hash=%s expires=%s err=%v", pickcode, shortProxyHash(staleURL), formatProxyResourceExpiry(staleExpiresAt), err)
			p.finishPlaybackDirectResolve(key, run, staleURL, pickcode, playbackMode, nil)
			return staleURL, true, pickcode, playbackMode, nil
		}
		p.finishPlaybackDirectResolve(key, run, "", "", playbackMode, err)
		return "", false, "", playbackMode, err
	}
	playbackMode = playback.Mode
	if playback.Pickcode != "" {
		pickcode = playback.Pickcode
	}
	rawURL := p.cachePlaybackRedirectURL(flowpan, cachePickcode, userAgent, "", true, playback, cacheIdentity...)
	p.finishPlaybackDirectResolve(key, run, rawURL, pickcode, playbackMode, nil)
	return rawURL, false, pickcode, playbackMode, nil
}

func (p *Proxy) beginPlaybackDirectResolve(key string) (*directURLResolveRun, bool) {
	if p == nil {
		return &directURLResolveRun{done: make(chan struct{})}, true
	}
	p.directRunMu.Lock()
	defer p.directRunMu.Unlock()
	if p.directRuns == nil {
		p.directRuns = map[string]*directURLResolveRun{}
	}
	if run := p.directRuns[key]; run != nil {
		return run, false
	}
	run := &directURLResolveRun{done: make(chan struct{})}
	p.directRuns[key] = run
	return run, true
}

func (p *Proxy) finishPlaybackDirectResolve(key string, run *directURLResolveRun, rawURL string, pickcode string, mode string, err error) {
	if run == nil {
		return
	}
	run.url = rawURL
	run.pickcode = pickcode
	run.mode = mode
	run.err = err
	if p != nil {
		p.directRunMu.Lock()
		if current := p.directRuns[key]; current == run {
			delete(p.directRuns, key)
		}
		p.directRunMu.Unlock()
	}
	close(run.done)
}

func (p *Proxy) cachePlaybackRedirectURL(flowpan *service.Flowpan, cachePickcode string, userAgent string, sub115PoolAccountID string, sub115PoolRuleMode bool, playback service.PlaybackRedirect, cacheIdentity ...string) string {
	rawURL := optimize115RedirectURL(strings.TrimSpace(playback.URL))
	if rawURL == "" {
		return ""
	}
	if !strings.Contains(cachePickcode, ":") {
		cachePickcode = playbackDirectURLCacheScope(flowpan, sub115PoolAccountID, sub115PoolRuleMode) + ":" + strings.ToLower(strings.TrimSpace(cachePickcode))
	}
	key := directURLCacheKey(cachePickcode, userAgent, cacheIdentity...)
	p.directMu.Lock()
	p.cacheDirectURLInfoLockedForDuration(key, rawURL, 0, playback.Pickcode, playback.Mode)
	p.directMu.Unlock()
	return rawURL
}

func playbackDirectURLCacheScope(flowpan *service.Flowpan, sub115PoolAccountID string, sub115PoolRuleMode bool) string {
	if flowpan == nil {
		return "main115:unknown"
	}
	return flowpan.PlaybackDirectURLCacheScope(sub115PoolAccountID, sub115PoolRuleMode)
}

func isBadPickcodeError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Bad pickcode")
}

func directURLResolveContext(ctx context.Context, flowpan *service.Flowpan, sub115PoolAccountID string) (context.Context, context.CancelFunc) {
	timeout := directURLResolveTimeout
	if sub115PoolAccountID != "" || (flowpan != nil && flowpan.Config().Sub115Enabled) {
		timeout = sub115ResolveTimeout
	}
	if ctx == nil {
		return context.WithTimeout(context.Background(), timeout)
	}
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

func playbackLookupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		return context.WithTimeout(context.Background(), 15*time.Second)
	}
	return context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
}
