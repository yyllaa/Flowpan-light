package emby

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowpan/app/service"
)

func shortProxyURL(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host + parsed.Path
}

const (
	proxyPlaybackResourceIdleTTL           = 2 * time.Minute
	proxyRangeFetchTimeout                 = 2 * time.Minute
	proxyRangeShareLimit             int64 = 8 * 1024 * 1024
	proxyRangeChunkSize              int64 = 4 * 1024 * 1024
	proxyRangeChunkMaxAttempts             = 4
	proxyRangeChunkRetryDelay              = 2 * time.Second
	proxyRangeCacheMaxBytes          int64 = 64 * 1024 * 1024
	proxyRangeCacheTTL                     = 20 * time.Second
	proxyResourceUpstreamConcurrency       = 2
	proxyPlaybackResourceRefreshLead       = 45 * time.Second
)

type proxyPlaybackResource struct {
	ready               chan struct{}
	resolving           bool
	url                 string
	pickcode            string
	mode                string
	err                 error
	active              int
	refreshAt           time.Time
	expiresAt           time.Time
	idleUntil           time.Time
	retire              *time.Timer
	flowpan             *service.Flowpan
	userAgent           string
	sourcePickcode      string
	cacheKey            string
	sub115PoolAccountID string
	sub115PoolRuleMode  bool
}

type proxyPlaybackLease struct {
	proxy *Proxy
	key   string
	once  sync.Once
}

func (l *proxyPlaybackLease) Release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		if l.proxy != nil {
			l.proxy.releaseProxyPlaybackResource(l.key)
		}
	})
}

type proxyRangeResult struct {
	status    int
	header    http.Header
	body      []byte
	shareable bool
	err       error
}

type proxyRangeRun struct {
	done   chan struct{}
	result proxyRangeResult
}

type proxyRangeCacheEntry struct {
	result    proxyRangeResult
	storedAt  time.Time
	expiresAt time.Time
}

type proxyChunkRange struct {
	start  int64
	end    int64
	hasEnd bool
	raw    string
}

type proxyContentRange struct {
	start    int64
	end      int64
	total    int64
	hasTotal bool
}

func proxyPlaybackResourceKey(flowpan *service.Flowpan, pickcode string, sub115PoolAccountID string, sub115PoolRuleMode bool) string {
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	if pickcode == "" {
		return ""
	}
	return playbackDirectURLCacheScope(flowpan, sub115PoolAccountID, sub115PoolRuleMode) + "\x00" + pickcode
}

func (p *Proxy) acquireProxyPlaybackResource(ctx context.Context, flowpan *service.Flowpan, pickcode string, userAgent string, sub115PoolAccountID string, sub115PoolRuleMode bool) (string, bool, string, string, string, *proxyPlaybackLease, error) {
	if p == nil {
		return "", false, "", "", "", nil, fmt.Errorf("proxy is nil")
	}
	resourceKey := proxyPlaybackResourceKey(flowpan, pickcode, sub115PoolAccountID, sub115PoolRuleMode)
	if resourceKey == "" {
		return "", false, "", "", "", nil, fmt.Errorf("proxy playback resource key is empty")
	}

	for {
		p.proxyResourceMu.Lock()
		if p.proxyResources == nil {
			p.proxyResources = map[string]*proxyPlaybackResource{}
		}
		resource := p.proxyResources[resourceKey]
		if resource == nil {
			resource = &proxyPlaybackResource{
				ready:               make(chan struct{}),
				resolving:           true,
				flowpan:             flowpan,
				userAgent:           userAgent,
				sourcePickcode:      pickcode,
				pickcode:            pickcode,
				cacheKey:            playbackDirectURLCacheScope(flowpan, sub115PoolAccountID, sub115PoolRuleMode) + ":" + pickcode,
				sub115PoolAccountID: sub115PoolAccountID,
				sub115PoolRuleMode:  sub115PoolRuleMode,
			}
			p.proxyResources[resourceKey] = resource
			p.proxyResourceMu.Unlock()

			rawURL, cached, resolvedPickcode, mode, err := p.resolvePickcodeRedirectURL(ctx, flowpan, pickcode, userAgent, sub115PoolAccountID, sub115PoolRuleMode)
			if err == nil && strings.TrimSpace(rawURL) == "" {
				err = fmt.Errorf("proxy playback url is empty")
			}
			p.proxyResourceMu.Lock()
			resourceExpiresAt := time.Time{}
			if current := p.proxyResources[resourceKey]; current == resource {
				resource.resolving = false
				resource.url = rawURL
				resource.pickcode = resolvedPickcode
				resource.mode = mode
				resource.err = err
				resource.refreshAt = directURLRefreshAt(rawURL)
				resource.expiresAt = directURLExpiresAt(rawURL)
				resourceExpiresAt = resource.expiresAt
				if err == nil {
					resource.active = 1
				} else {
					delete(p.proxyResources, resourceKey)
				}
				ready := resource.ready
				resource.ready = nil
				if ready != nil {
					close(ready)
				}
			}
			p.proxyResourceMu.Unlock()
			if err != nil {
				return "", false, "", mode, resourceKey, nil, err
			}
			p.log("[emby][relay] resource=resolved resource_hash=%s url_hash=%s cache=%s expires=%s", shortProxyHash(resourceKey), shortProxyHash(rawURL), cacheStatus(cached), formatProxyResourceExpiry(resourceExpiresAt))
			return rawURL, cached, resolvedPickcode, mode, resourceKey, &proxyPlaybackLease{proxy: p, key: resourceKey}, nil
		}

		if resource.resolving {
			ready := resource.ready
			p.proxyResourceMu.Unlock()
			if ready == nil {
				continue
			}
			waitCtx, cancel := proxyPlaybackResourceWaitContext(ctx, flowpan, sub115PoolAccountID)
			select {
			case <-ready:
				cancel()
				if resource.err != nil {
					return "", false, "", resource.mode, resourceKey, nil, resource.err
				}
				continue
			case <-waitCtx.Done():
				err := waitCtx.Err()
				cancel()
				return "", false, "", "", resourceKey, nil, err
			}
		}

		if resource.err != nil {
			err := resource.err
			if resource.retire != nil {
				resource.retire.Stop()
			}
			delete(p.proxyResources, resourceKey)
			p.proxyResourceMu.Unlock()
			return "", false, "", resource.mode, resourceKey, nil, err
		}
		if strings.TrimSpace(resource.url) == "" {
			if resource.retire != nil {
				resource.retire.Stop()
			}
			delete(p.proxyResources, resourceKey)
			p.proxyResourceMu.Unlock()
			continue
		}

		now := time.Now()
		expired := !resource.expiresAt.IsZero() && !now.Before(resource.expiresAt)
		refreshDue := !resource.refreshAt.IsZero() && !now.Before(resource.refreshAt)
		if resource.active == 0 && (expired || refreshDue) {
			if resource.retire != nil {
				resource.retire.Stop()
			}
			delete(p.proxyResources, resourceKey)
			p.proxyResourceMu.Unlock()
			continue
		}
		if resource.retire != nil {
			resource.retire.Stop()
			resource.retire = nil
		}
		resource.idleUntil = time.Time{}
		resource.active++
		active := resource.active
		rawURL := resource.url
		resolvedPickcode := resource.pickcode
		mode := resource.mode
		p.proxyResourceMu.Unlock()
		if active > 1 {
			p.log("[emby][relay] resource=reused resource_hash=%s url_hash=%s active=%d expired=%t", shortProxyHash(resourceKey), shortProxyHash(rawURL), active, expired)
		}
		return rawURL, true, resolvedPickcode, mode, resourceKey, &proxyPlaybackLease{proxy: p, key: resourceKey}, nil
	}
}

func proxyPlaybackResourceWaitContext(ctx context.Context, flowpan *service.Flowpan, sub115PoolAccountID string) (context.Context, context.CancelFunc) {
	timeout := directURLResolveTimeout
	if sub115PoolAccountID != "" || (flowpan != nil && flowpan.Config().Sub115Enabled) {
		timeout = sub115ResolveTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, timeout)
}

func (p *Proxy) releaseProxyPlaybackResource(resourceKey string) {
	if p == nil || resourceKey == "" {
		return
	}
	p.proxyResourceMu.Lock()
	defer p.proxyResourceMu.Unlock()
	resource := p.proxyResources[resourceKey]
	if resource == nil {
		return
	}
	if resource.active > 0 {
		resource.active--
	}
	if resource.active == 0 && !resource.resolving {
		now := time.Now()
		retireAt := now.Add(proxyPlaybackResourceIdleTTL)
		if !resource.refreshAt.IsZero() && resource.refreshAt.Before(retireAt) {
			retireAt = resource.refreshAt
		}
		if !resource.expiresAt.IsZero() && resource.expiresAt.Before(retireAt) {
			retireAt = resource.expiresAt
		}
		if !retireAt.After(now) {
			if resource.retire != nil {
				resource.retire.Stop()
			}
			delete(p.proxyResources, resourceKey)
			return
		}
		resource.idleUntil = retireAt
		if resource.retire != nil {
			resource.retire.Stop()
		}
		delay := time.Until(retireAt)
		resource.retire = time.AfterFunc(delay, func() {
			p.retireProxyPlaybackResource(resourceKey, resource)
		})
	}
}

func (p *Proxy) retireProxyPlaybackResource(resourceKey string, expected *proxyPlaybackResource) {
	if p == nil || resourceKey == "" || expected == nil {
		return
	}
	p.proxyResourceMu.Lock()
	defer p.proxyResourceMu.Unlock()
	resource := p.proxyResources[resourceKey]
	if resource != expected || resource.active != 0 || resource.resolving {
		return
	}
	now := time.Now()
	if now.Before(resource.idleUntil) {
		resource.retire = time.AfterFunc(time.Until(resource.idleUntil), func() {
			p.retireProxyPlaybackResource(resourceKey, resource)
		})
		return
	}
	resource.retire = nil
	delete(p.proxyResources, resourceKey)
	p.proxyUpstreamMu.Lock()
	delete(p.proxyUpstreamSlots, resourceKey)
	p.proxyUpstreamMu.Unlock()
}

// refreshProxyPlaybackResource rotates an active signed URL without changing
// its account, mode, or User-Agent scope. Refreshes are singleflight per
// resource so concurrent Range requests do not all hit the downstream API.
func (p *Proxy) refreshProxyPlaybackResource(ctx context.Context, resourceKey string, force bool) (string, bool, error) {
	if p == nil || strings.TrimSpace(resourceKey) == "" {
		return "", false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		p.proxyResourceMu.Lock()
		resource := p.proxyResources[resourceKey]
		if resource == nil || strings.TrimSpace(resource.url) == "" {
			p.proxyResourceMu.Unlock()
			return "", false, nil
		}
		now := time.Now()
		due := force || proxyPlaybackResourceRefreshDue(resource.expiresAt, now)
		if !due {
			url := resource.url
			p.proxyResourceMu.Unlock()
			return url, false, nil
		}
		if resource.resolving {
			ready := resource.ready
			p.proxyResourceMu.Unlock()
			if ready == nil {
				continue
			}
			select {
			case <-ready:
				continue
			case <-ctx.Done():
				return "", false, ctx.Err()
			}
		}
		resource.resolving = true
		resource.ready = make(chan struct{})
		ready := resource.ready
		oldURL := resource.url
		oldExpired := !resource.expiresAt.IsZero() && !now.Before(resource.expiresAt)
		flowpan := resource.flowpan
		userAgent := resource.userAgent
		pickcode := resource.sourcePickcode
		cacheKey := resource.cacheKey
		sub115PoolAccountID := resource.sub115PoolAccountID
		sub115PoolRuleMode := resource.sub115PoolRuleMode
		p.proxyResourceMu.Unlock()

		if force {
			p.invalidatePlaybackResourceURL(cacheKey, userAgent)
		}
		var rawURL, resolvedPickcode, mode string
		var err error
		rawURL, _, resolvedPickcode, mode, err = p.resolvePickcodeRedirectURL(ctx, flowpan, pickcode, userAgent, sub115PoolAccountID, sub115PoolRuleMode)
		if err == nil && strings.TrimSpace(rawURL) == "" {
			err = fmt.Errorf("refreshed proxy playback url is empty")
		}
		p.proxyResourceMu.Lock()
		current := p.proxyResources[resourceKey]
		if current == resource {
			resource.resolving = false
			if err != nil && !force && !oldExpired {
				// Keep the still-valid URL usable after a failed early refresh.
				resource.err = nil
			} else {
				resource.err = err
			}
			if err == nil {
				resource.url = rawURL
				resource.pickcode = resolvedPickcode
				resource.mode = mode
				resource.refreshAt = directURLRefreshAt(rawURL)
				resource.expiresAt = directURLExpiresAt(rawURL)
			}
			close(ready)
		}
		p.proxyResourceMu.Unlock()
		if err == nil {
			p.log("[emby][relay] resource=refreshed resource_hash=%s old_url_hash=%s url_hash=%s reason=%s expires=%s", shortProxyHash(resourceKey), shortProxyHash(oldURL), shortProxyHash(rawURL), proxyResourceRefreshReason(force, oldExpired), formatProxyResourceExpiry(directURLExpiresAt(rawURL)))
			return rawURL, true, nil
		}
		p.log("[emby][relay] resource=refresh-failed resource_hash=%s reason=%s expired=%t err=%v", shortProxyHash(resourceKey), proxyResourceRefreshReason(force, oldExpired), oldExpired, err)
		if oldExpired || force {
			return "", false, err
		}
		return oldURL, false, nil
	}
}

func (p *Proxy) invalidatePlaybackResourceURL(cacheKey string, userAgent string) {
	cacheKey = strings.TrimSpace(cacheKey)
	if p == nil || cacheKey == "" {
		return
	}
	key := directURLCacheKey(cacheKey, userAgent)
	p.directMu.Lock()
	delete(p.directURLs, key)
	p.directMu.Unlock()
}

func proxyResourceRefreshReason(force bool, expired bool) string {
	if force {
		return "upstream-auth-status"
	}
	if expired {
		return "expired"
	}
	return "refresh-window"
}

func proxyPlaybackResourceRefreshDue(expiresAt, now time.Time) bool {
	if expiresAt.IsZero() {
		return false
	}
	return !now.Before(expiresAt) || !expiresAt.After(now.Add(proxyPlaybackResourceRefreshLead))
}

func (p *Proxy) proxyRemoteStreamForResource(w http.ResponseWriter, r *http.Request, remoteURL string, userAgent string, resourceKey string) error {
	return p.proxyRemoteStreamForResourceAttempt(w, r, remoteURL, userAgent, resourceKey, true)
}

func (p *Proxy) proxyRemoteStreamForResourceAttempt(w http.ResponseWriter, r *http.Request, remoteURL string, userAgent string, resourceKey string, allowRefreshRetry bool) error {
	if p == nil {
		return fmt.Errorf("proxy is nil")
	}
	if r == nil {
		return fmt.Errorf("proxy request is nil")
	}
	if refreshedURL, refreshed, err := p.refreshProxyPlaybackResource(r.Context(), resourceKey, false); err != nil {
		return err
	} else if refreshed && strings.TrimSpace(refreshedURL) != "" {
		remoteURL = refreshedURL
	}
	if r.Method != http.MethodGet || strings.TrimSpace(resourceKey) == "" {
		return p.proxyRemoteStream(w, r, remoteURL, userAgent)
	}
	normalizedRange, requestedLength, ok := shareableProxyRange(r.Header.Get("Range"))
	if !ok {
		return p.proxyRemoteStreamWithResourceSlot(w, r, remoteURL, userAgent, resourceKey)
	}

	cacheKey := resourceKey + "\x00" + normalizedRange
	result, cached, run, owner := p.proxyRangeState(cacheKey)
	if cached {
		p.log("[emby][relay] range cache=hit range=%s bytes=%d", normalizedRange, len(result.body))
		return writeProxyRangeResult(w, result)
	}
	if !owner {
		select {
		case <-run.done:
			result = run.result
			if result.err != nil {
				return result.err
			}
			if result.shareable {
				p.log("[emby][relay] range inflight=reused range=%s bytes=%d", normalizedRange, len(result.body))
				return writeProxyRangeResult(w, result)
			}
			return p.proxyRemoteStreamWithResourceSlot(w, r, remoteURL, userAgent, resourceKey)
		case <-r.Context().Done():
			return r.Context().Err()
		}
	}

	started := time.Now()
	releaseSlot, err := p.acquireProxyUpstreamSlot(r.Context(), resourceKey, normalizedRange)
	if err != nil {
		p.finishProxyRangeRun(cacheKey, run, proxyRangeResult{err: err}, false)
		return err
	}
	defer releaseSlot()
	upstreamCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), proxyRangeFetchTimeout)
	defer cancel()
	upstreamRequest := r.Clone(upstreamCtx)
	resp, err := p.openProxyRemoteStream(upstreamRequest, remoteURL, userAgent)
	if err != nil {
		p.finishProxyRangeRun(cacheKey, run, proxyRangeResult{err: err}, false)
		p.log("[emby][relay] shared range open failed range=%s elapsed=%s err=%v", normalizedRange, time.Since(started).Round(time.Millisecond), err)
		return err
	}
	if !shareableProxyResponse(resp, requestedLength) {
		p.finishProxyRangeRun(cacheKey, run, proxyRangeResult{shareable: false}, false)
		p.log("[emby][relay] open method=%s status=%d range=%s content_range=%s content_type=%s length=%s accept_ranges=%s final_url=%s elapsed=%s", r.Method, resp.StatusCode, normalizedRange, strings.TrimSpace(resp.Header.Get("Content-Range")), strings.TrimSpace(resp.Header.Get("Content-Type")), strings.TrimSpace(resp.Header.Get("Content-Length")), strings.TrimSpace(resp.Header.Get("Accept-Ranges")), shortProxyURL(remoteURL), time.Since(started).Round(time.Millisecond))
		if allowRefreshRetry && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
			_ = resp.Body.Close()
			if refreshedURL, refreshed, refreshErr := p.refreshProxyPlaybackResource(r.Context(), resourceKey, true); refreshErr != nil {
				return refreshErr
			} else if refreshed && strings.TrimSpace(refreshedURL) != "" {
				p.log("[emby][relay] range retry range=%s reason=upstream-auth-status", normalizedRange)
				return p.proxyRemoteStreamForResourceAttempt(w, r, refreshedURL, userAgent, resourceKey, false)
			}
		}
		return p.relayProxyResponse(w, r, resp)
	}

	result, clientErr := captureAndRelayProxyRange(w, resp)
	if result.err != nil {
		p.finishProxyRangeRun(cacheKey, run, result, false)
		return result.err
	}
	p.finishProxyRangeRun(cacheKey, run, result, true)
	p.log("[emby][relay] range cache=store range=%s bytes=%d elapsed=%s", normalizedRange, len(result.body), time.Since(started).Round(time.Millisecond))
	return clientErr
}

func (p *Proxy) proxyRemoteStreamWithResourceSlot(w http.ResponseWriter, r *http.Request, remoteURL string, userAgent string, resourceKey string) error {
	if requested, ok := chunkableProxyRange(r.Header.Get("Range")); ok {
		return p.proxyRemoteStreamChunkedRange(w, r, remoteURL, userAgent, resourceKey, requested)
	}
	releaseSlot, err := p.acquireProxyUpstreamSlot(r.Context(), resourceKey, strings.TrimSpace(r.Header.Get("Range")))
	if err != nil {
		return err
	}
	defer releaseSlot()
	return p.proxyRemoteStream(w, r, remoteURL, userAgent)
}

func (p *Proxy) proxyRemoteStreamChunkedRange(w http.ResponseWriter, r *http.Request, remoteURL string, userAgent string, resourceKey string, requested proxyChunkRange) error {
	started := time.Now()
	currentStart := requested.start
	responseEnd := requested.end
	totalSize := int64(-1)
	headerWritten := false
	var relayed int64
	var chunks int

	for {
		if requested.hasEnd && currentStart > requested.end {
			break
		}
		if totalSize >= 0 && currentStart >= totalSize {
			break
		}
		currentEnd := alignedProxyChunkEnd(currentStart, requested, totalSize)
		if currentEnd < currentStart {
			break
		}
		chunkRange := "bytes=" + strconv.FormatInt(currentStart, 10) + "-" + strconv.FormatInt(currentEnd, 10)

		var copied int64
		var actualRange proxyContentRange
		for attempt := 1; ; attempt++ {
			result, _, err := p.fetchProxyRangeResult(r.Context(), r, remoteURL, userAgent, resourceKey, chunkRange)
			if err != nil {
				if retryProxyChunkAttempt(r.Context(), attempt, 0, err) {
					p.log("[emby][relay] chunk retry range=%s attempt=%d/%d err=%v", chunkRange, attempt+1, proxyRangeChunkMaxAttempts, err)
					if waitProxyChunkRetry(r.Context()) != nil {
						return r.Context().Err()
					}
					continue
				}
				p.log("[emby][relay] chunk open failed range=%s elapsed=%s err=%v", chunkRange, time.Since(started).Round(time.Millisecond), err)
				return err
			}
			if result.status != http.StatusPartialContent {
				status := result.status
				if (status == http.StatusUnauthorized || status == http.StatusForbidden) && attempt == 1 {
					if refreshedURL, refreshed, refreshErr := p.refreshProxyPlaybackResource(r.Context(), resourceKey, true); refreshErr != nil {
						p.log("[emby][relay] chunk refresh failed range=%s status=%d err=%v", chunkRange, status, refreshErr)
						return refreshErr
					} else if refreshed && strings.TrimSpace(refreshedURL) != "" {
						remoteURL = refreshedURL
						p.log("[emby][relay] chunk retry range=%s reason=upstream-auth-status", chunkRange)
						continue
					}
				}
				if retryProxyChunkAttempt(r.Context(), attempt, status, nil) {
					p.log("[emby][relay] chunk retry range=%s attempt=%d/%d status=%d", chunkRange, attempt+1, proxyRangeChunkMaxAttempts, status)
					if waitProxyChunkRetry(r.Context()) != nil {
						return r.Context().Err()
					}
					continue
				}
				if headerWritten {
					return fmt.Errorf("chunked proxy upstream returned status %d after response started", status)
				}
				return writeProxyRangeResult(w, result)
			}
			parsedRange, ok := parseProxyContentRange(result.header.Get("Content-Range"))
			if !ok || parsedRange.start != currentStart || parsedRange.end < currentStart {
				contentRange := result.header.Get("Content-Range")
				if headerWritten {
					return fmt.Errorf("invalid chunked proxy content range: %q", contentRange)
				}
				return p.proxyRemoteStream(w, r, remoteURL, userAgent)
			}
			actualRange = parsedRange
			if actualRange.hasTotal {
				totalSize = actualRange.total
			}
			if !headerWritten {
				if requested.hasEnd {
					responseEnd = requested.end
					if totalSize >= 0 && responseEnd >= totalSize {
						responseEnd = totalSize - 1
					}
				} else {
					if totalSize < 0 {
						return p.proxyRemoteStream(w, r, remoteURL, userAgent)
					}
					responseEnd = totalSize - 1
				}
				if responseEnd < requested.start {
					w.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(maxInt64(totalSize, 0), 10))
					w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
					return nil
				}
				copyChunkedProxyResponseHeaders(w.Header(), result.header)
				w.Header().Set("Accept-Ranges", "bytes")
				if totalSize >= 0 {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", requested.start, responseEnd, totalSize))
				} else {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/*", requested.start, responseEnd))
				}
				w.Header().Set("Content-Length", strconv.FormatInt(responseEnd-requested.start+1, 10))
				w.WriteHeader(http.StatusPartialContent)
				headerWritten = true
			}

			copyCount, copyErr := copyProxyChunkBody(w, bytes.NewReader(result.body))
			if copyErr != nil {
				return copyErr
			}
			copied = copyCount
			break
		}
		relayed += copied
		chunks++
		if copied <= 0 {
			return fmt.Errorf("chunked proxy upstream returned empty body for range %s", chunkRange)
		}
		currentStart = actualRange.end + 1
		if currentStart > responseEnd {
			break
		}
	}
	if headerWritten {
		p.log("[emby][relay] chunked range complete range=%s chunks=%d bytes=%d elapsed=%s", requested.raw, chunks, relayed, time.Since(started).Round(time.Millisecond))
	}
	return nil
}

func (p *Proxy) fetchProxyRangeResult(ctx context.Context, baseRequest *http.Request, remoteURL string, userAgent string, resourceKey string, rangeHeader string) (proxyRangeResult, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if baseRequest == nil {
		return proxyRangeResult{}, false, fmt.Errorf("proxy range request is nil")
	}
	normalizedRange, requestedLength, ok := shareableProxyRange(rangeHeader)
	if !ok {
		return proxyRangeResult{}, false, fmt.Errorf("range is not shareable: %s", strings.TrimSpace(rangeHeader))
	}
	cacheKey := resourceKey + "\x00" + normalizedRange
	result, cached, run, owner := p.proxyRangeState(cacheKey)
	if cached {
		return result, true, nil
	}
	if !owner {
		select {
		case <-run.done:
			result = run.result
			if result.err != nil {
				return result, false, result.err
			}
			if result.shareable {
				return result, true, nil
			}
			return result, false, nil
		case <-ctx.Done():
			return proxyRangeResult{}, false, ctx.Err()
		}
	}

	releaseSlot, err := p.acquireProxyUpstreamSlot(ctx, resourceKey, normalizedRange)
	if err != nil {
		p.finishProxyRangeRun(cacheKey, run, proxyRangeResult{err: err}, false)
		return proxyRangeResult{}, false, err
	}
	defer releaseSlot()

	upstreamCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), proxyRangeFetchTimeout)
	defer cancel()
	upstreamRequest := baseRequest.Clone(upstreamCtx)
	upstreamRequest.Header.Set("Range", normalizedRange)
	resp, err := p.openProxyRemoteStream(upstreamRequest, remoteURL, userAgent)
	if err != nil {
		result := proxyRangeResult{err: err}
		p.finishProxyRangeRun(cacheKey, run, result, false)
		return result, false, err
	}
	result, err = captureProxyRange(resp)
	if err != nil {
		p.finishProxyRangeRun(cacheKey, run, result, false)
		return result, false, err
	}
	if !shareableProxyResponse(&http.Response{
		StatusCode:    result.status,
		Header:        result.header,
		ContentLength: int64(len(result.body)),
	}, requestedLength) {
		result.shareable = false
		p.finishProxyRangeRun(cacheKey, run, result, false)
		return result, false, nil
	}
	p.finishProxyRangeRun(cacheKey, run, result, true)
	return result, false, nil
}

func (p *Proxy) acquireProxyUpstreamSlot(ctx context.Context, resourceKey string, rangeHeader string) (func(), error) {
	if p == nil || strings.TrimSpace(resourceKey) == "" {
		return func() {}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	slot := p.proxyUpstreamSlot(resourceKey)
	started := time.Now()
	select {
	case slot <- struct{}{}:
		waited := time.Since(started)
		inUse := len(slot)
		if waited > 100*time.Millisecond || inUse >= proxyResourceUpstreamConcurrency {
			p.log("[emby][relay] upstream slot acquired resource_hash=%s range=%s in_use=%d limit=%d wait=%s", shortProxyHash(resourceKey), rangeHeader, inUse, proxyResourceUpstreamConcurrency, waited.Round(time.Millisecond))
		}
		return func() { <-slot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *Proxy) proxyUpstreamSlot(resourceKey string) chan struct{} {
	p.proxyUpstreamMu.Lock()
	defer p.proxyUpstreamMu.Unlock()
	if p.proxyUpstreamSlots == nil {
		p.proxyUpstreamSlots = map[string]chan struct{}{}
	}
	slot := p.proxyUpstreamSlots[resourceKey]
	if slot == nil {
		slot = make(chan struct{}, proxyResourceUpstreamConcurrency)
		p.proxyUpstreamSlots[resourceKey] = slot
	}
	return slot
}

func shortProxyHash(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "-"
	}
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:12]
}

func formatProxyResourceExpiry(value time.Time) string {
	if value.IsZero() {
		return "-"
	}
	return value.UTC().Format(time.RFC3339)
}

func captureAndRelayProxyRange(w http.ResponseWriter, resp *http.Response) (proxyRangeResult, error) {
	if resp == nil {
		err := fmt.Errorf("proxy range response is nil")
		return proxyRangeResult{err: err}, err
	}
	defer func() { _ = resp.Body.Close() }()
	result := proxyRangeResult{
		status:    resp.StatusCode,
		header:    resp.Header.Clone(),
		shareable: true,
	}
	copyResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)

	var captured bytes.Buffer
	buf := make([]byte, 256*1024)
	reader := io.LimitReader(resp.Body, proxyRangeShareLimit+1)
	var clientErr error
	for {
		n, readErr := reader.Read(buf)
		if n > 0 {
			_, _ = captured.Write(buf[:n])
			if clientErr == nil {
				written, writeErr := w.Write(buf[:n])
				if writeErr != nil {
					clientErr = writeErr
				} else if written != n {
					clientErr = io.ErrShortWrite
				} else if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			result.err = readErr
			return result, readErr
		}
	}
	if int64(captured.Len()) > proxyRangeShareLimit {
		err := fmt.Errorf("shared proxy range exceeded memory limit")
		result.err = err
		return result, err
	}
	result.body = captured.Bytes()
	return result, clientErr
}

func captureProxyRange(resp *http.Response) (proxyRangeResult, error) {
	if resp == nil {
		err := fmt.Errorf("proxy range response is nil")
		return proxyRangeResult{err: err}, err
	}
	defer func() { _ = resp.Body.Close() }()
	result := proxyRangeResult{
		status:    resp.StatusCode,
		header:    resp.Header.Clone(),
		shareable: true,
	}
	reader := io.LimitReader(resp.Body, proxyRangeShareLimit+1)
	body, err := io.ReadAll(reader)
	if err != nil {
		result.err = err
		return result, err
	}
	if int64(len(body)) > proxyRangeShareLimit {
		err := fmt.Errorf("shared proxy range exceeded memory limit")
		result.err = err
		return result, err
	}
	result.body = body
	return result, nil
}

func copyProxyChunkBody(w http.ResponseWriter, body io.Reader) (int64, error) {
	if body == nil {
		return 0, nil
	}
	buf := make([]byte, 1024*1024)
	var total int64
	for {
		n, readErr := body.Read(buf)
		if n > 0 {
			written, writeErr := w.Write(buf[:n])
			total += int64(written)
			if writeErr != nil {
				return total, writeErr
			}
			if written != n {
				return total, io.ErrShortWrite
			}
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

func retryProxyChunkAttempt(ctx context.Context, attempt int, status int, err error) bool {
	if attempt >= proxyRangeChunkMaxAttempts {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if err != nil {
		return true
	}
	switch status {
	case http.StatusForbidden, http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return status >= 500
	}
}

func waitProxyChunkRetry(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(proxyRangeChunkRetryDelay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func copyChunkedProxyResponseHeaders(dst http.Header, src http.Header) {
	for key, values := range src {
		if hopByHopHeaders[strings.ToLower(strings.TrimSpace(key))] {
			continue
		}
		if strings.EqualFold(key, "Content-Length") || strings.EqualFold(key, "Content-Range") {
			continue
		}
		dst.Del(key)
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func shareableProxyRange(raw string) (string, int64, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) < len("bytes=") || !strings.EqualFold(raw[:len("bytes=")], "bytes=") {
		return "", 0, false
	}
	value := strings.TrimSpace(raw[len("bytes="):])
	if strings.Contains(value, ",") {
		return "", 0, false
	}
	startText, endText, ok := strings.Cut(value, "-")
	if !ok || strings.TrimSpace(startText) == "" || strings.TrimSpace(endText) == "" {
		return "", 0, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startText), 10, 64)
	if err != nil || start < 0 {
		return "", 0, false
	}
	end, err := strconv.ParseInt(strings.TrimSpace(endText), 10, 64)
	if err != nil || end < start {
		return "", 0, false
	}
	length := end - start + 1
	if length <= 0 || length > proxyRangeShareLimit {
		return "", 0, false
	}
	return "bytes=" + strconv.FormatInt(start, 10) + "-" + strconv.FormatInt(end, 10), length, true
}

func chunkableProxyRange(raw string) (proxyChunkRange, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) < len("bytes=") || !strings.EqualFold(raw[:len("bytes=")], "bytes=") {
		return proxyChunkRange{}, false
	}
	value := strings.TrimSpace(raw[len("bytes="):])
	if value == "" || strings.Contains(value, ",") {
		return proxyChunkRange{}, false
	}
	startText, endText, ok := strings.Cut(value, "-")
	if !ok || strings.TrimSpace(startText) == "" {
		return proxyChunkRange{}, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startText), 10, 64)
	if err != nil || start < 0 {
		return proxyChunkRange{}, false
	}
	result := proxyChunkRange{
		start: start,
		raw:   "bytes=" + strconv.FormatInt(start, 10) + "-",
	}
	endText = strings.TrimSpace(endText)
	if endText == "" {
		return result, true
	}
	end, err := strconv.ParseInt(endText, 10, 64)
	if err != nil || end < start {
		return proxyChunkRange{}, false
	}
	result.end = end
	result.hasEnd = true
	result.raw = "bytes=" + strconv.FormatInt(start, 10) + "-" + strconv.FormatInt(end, 10)
	return result, true
}

func alignedProxyChunkEnd(currentStart int64, requested proxyChunkRange, totalSize int64) int64 {
	if currentStart < 0 {
		return -1
	}
	currentEnd := ((currentStart/proxyRangeChunkSize)+1)*proxyRangeChunkSize - 1
	if requested.hasEnd && currentEnd > requested.end {
		currentEnd = requested.end
	}
	if totalSize >= 0 && currentEnd >= totalSize {
		currentEnd = totalSize - 1
	}
	return currentEnd
}

func parseProxyContentRange(raw string) (proxyContentRange, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) < len("bytes ") || !strings.EqualFold(raw[:len("bytes ")], "bytes ") {
		return proxyContentRange{}, false
	}
	value := strings.TrimSpace(raw[len("bytes "):])
	rangeText, totalText, ok := strings.Cut(value, "/")
	if !ok {
		return proxyContentRange{}, false
	}
	startText, endText, ok := strings.Cut(strings.TrimSpace(rangeText), "-")
	if !ok {
		return proxyContentRange{}, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startText), 10, 64)
	if err != nil || start < 0 {
		return proxyContentRange{}, false
	}
	end, err := strconv.ParseInt(strings.TrimSpace(endText), 10, 64)
	if err != nil || end < start {
		return proxyContentRange{}, false
	}
	result := proxyContentRange{start: start, end: end, total: -1}
	totalText = strings.TrimSpace(totalText)
	if totalText == "*" {
		return result, true
	}
	total, err := strconv.ParseInt(totalText, 10, 64)
	if err != nil || total <= end {
		return proxyContentRange{}, false
	}
	result.total = total
	result.hasTotal = true
	return result, true
}

func maxInt64(a int64, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func shareableProxyResponse(resp *http.Response, requestedLength int64) bool {
	if resp == nil || resp.StatusCode != http.StatusPartialContent {
		return false
	}
	return resp.ContentLength >= 0 && resp.ContentLength <= requestedLength && resp.ContentLength <= proxyRangeShareLimit
}

func writeProxyRangeResult(w http.ResponseWriter, result proxyRangeResult) error {
	if result.err != nil {
		return result.err
	}
	copyResponseHeaders(w.Header(), result.header)
	status := result.status
	if status == 0 {
		status = http.StatusPartialContent
	}
	w.WriteHeader(status)
	_, err := w.Write(result.body)
	return err
}

func (p *Proxy) proxyRangeState(cacheKey string) (proxyRangeResult, bool, *proxyRangeRun, bool) {
	p.proxyRangeMu.Lock()
	defer p.proxyRangeMu.Unlock()
	p.pruneProxyRangeCacheLocked(time.Now())
	if entry, ok := p.proxyRangeCache[cacheKey]; ok {
		return entry.result, true, nil, false
	}
	if run := p.proxyRangeRuns[cacheKey]; run != nil {
		return proxyRangeResult{}, false, run, false
	}
	if p.proxyRangeRuns == nil {
		p.proxyRangeRuns = map[string]*proxyRangeRun{}
	}
	run := &proxyRangeRun{done: make(chan struct{})}
	p.proxyRangeRuns[cacheKey] = run
	return proxyRangeResult{}, false, run, true
}

func (p *Proxy) finishProxyRangeRun(cacheKey string, run *proxyRangeRun, result proxyRangeResult, cache bool) {
	if run == nil {
		return
	}
	p.proxyRangeMu.Lock()
	run.result = result
	if current := p.proxyRangeRuns[cacheKey]; current == run {
		delete(p.proxyRangeRuns, cacheKey)
	}
	if cache && result.shareable && result.err == nil {
		p.cacheProxyRangeLocked(cacheKey, result, time.Now())
	}
	p.proxyRangeMu.Unlock()
	close(run.done)
}

func (p *Proxy) cacheProxyRangeLocked(cacheKey string, result proxyRangeResult, now time.Time) {
	if p.proxyRangeCache == nil {
		p.proxyRangeCache = map[string]proxyRangeCacheEntry{}
	}
	if previous, ok := p.proxyRangeCache[cacheKey]; ok {
		p.proxyRangeBytes -= int64(len(previous.result.body))
		delete(p.proxyRangeCache, cacheKey)
	}
	size := int64(len(result.body))
	if size <= 0 || size > proxyRangeCacheMaxBytes {
		return
	}
	p.pruneProxyRangeCacheLocked(now)
	for p.proxyRangeBytes+size > proxyRangeCacheMaxBytes && len(p.proxyRangeCache) > 0 {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range p.proxyRangeCache {
			if oldestKey == "" || entry.storedAt.Before(oldest) {
				oldestKey = key
				oldest = entry.storedAt
			}
		}
		if oldestKey == "" {
			break
		}
		entry := p.proxyRangeCache[oldestKey]
		p.proxyRangeBytes -= int64(len(entry.result.body))
		delete(p.proxyRangeCache, oldestKey)
	}
	p.proxyRangeCache[cacheKey] = proxyRangeCacheEntry{
		result:    result,
		storedAt:  now,
		expiresAt: now.Add(proxyRangeCacheTTL),
	}
	p.proxyRangeBytes += size
}

func (p *Proxy) pruneProxyRangeCacheLocked(now time.Time) {
	for key, entry := range p.proxyRangeCache {
		if now.Before(entry.expiresAt) {
			continue
		}
		p.proxyRangeBytes -= int64(len(entry.result.body))
		delete(p.proxyRangeCache, key)
	}
	if p.proxyRangeBytes < 0 {
		p.proxyRangeBytes = 0
	}
}
