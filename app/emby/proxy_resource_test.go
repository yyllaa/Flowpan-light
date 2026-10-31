package emby

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/service"
)

func TestProxyPlaybackResourceRefreshDueUsesShortExpiryLead(t *testing.T) {
	now := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)
	if proxyPlaybackResourceRefreshDue(now.Add(2*time.Minute), now) {
		t.Fatal("a resource with more than the refresh lead should not refresh")
	}
	if !proxyPlaybackResourceRefreshDue(now.Add(45*time.Second), now) {
		t.Fatal("a resource at the refresh lead should refresh")
	}
	if !proxyPlaybackResourceRefreshDue(now.Add(-time.Second), now) {
		t.Fatal("an expired resource should refresh")
	}
	if proxyPlaybackResourceRefreshDue(time.Time{}, now) {
		t.Fatal("a resource without a known expiry should not refresh on every range")
	}
}

type proxyTestByteReader byte

func (r proxyTestByteReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(r)
	}
	return len(p), nil
}

func TestProxyPlaybackResourcePinsURLAcrossSixPlayersAndIdleGap(t *testing.T) {
	proxy := &Proxy{directURLs: map[string]directURLCacheEntry{}}
	flowpan := &service.Flowpan{}
	scope := playbackDirectURLCacheScope(flowpan, "", false)
	cacheKey := directURLCacheKey(scope+":abc123", proxyPlaybackUserAgent)
	rawURL := "https://cdn.example/video.mkv?t=4102444800"
	proxy.directMu.Lock()
	proxy.cacheDirectURLLocked(cacheKey, rawURL)
	proxy.directMu.Unlock()

	firstURL, _, _, _, resourceKey, firstLease, err := proxy.acquireProxyPlaybackResource(nil, flowpan, "abc123", proxyPlaybackUserAgent, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if firstURL != rawURL {
		t.Fatalf("unexpected first resource url: %q", firstURL)
	}

	proxy.directMu.Lock()
	delete(proxy.directURLs, cacheKey)
	proxy.directMu.Unlock()

	leases := []*proxyPlaybackLease{firstLease}
	for player := 2; player <= 6; player++ {
		playerURL, cached, _, _, playerKey, lease, acquireErr := proxy.acquireProxyPlaybackResource(nil, flowpan, "abc123", proxyPlaybackUserAgent, "", false)
		if acquireErr != nil {
			t.Fatalf("player %d acquire failed: %v", player, acquireErr)
		}
		if playerKey != resourceKey || playerURL != firstURL || !cached {
			t.Fatalf("player %d did not reuse resource: key=%q url=%q cached=%v", player, playerKey, playerURL, cached)
		}
		leases = append(leases, lease)
	}

	for _, lease := range leases {
		lease.Release()
	}
	proxy.proxyResourceMu.Lock()
	resource := proxy.proxyResources[resourceKey]
	proxy.proxyResourceMu.Unlock()
	if resource == nil {
		t.Fatal("resource should remain pinned across short request gaps")
	}

	idleURL, cached, _, _, idleKey, idleLease, err := proxy.acquireProxyPlaybackResource(nil, flowpan, "abc123", proxyPlaybackUserAgent, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if idleKey != resourceKey || idleURL != firstURL || !cached {
		t.Fatalf("idle resource was not reused: key=%q url=%q cached=%v", idleKey, idleURL, cached)
	}
	idleLease.Release()

	proxy.proxyResourceMu.Lock()
	resource = proxy.proxyResources[resourceKey]
	if resource != nil {
		if resource.retire != nil {
			resource.retire.Stop()
		}
		resource.idleUntil = time.Now().Add(-time.Second)
	}
	proxy.proxyResourceMu.Unlock()
	proxy.retireProxyPlaybackResource(resourceKey, resource)
	proxy.proxyResourceMu.Lock()
	_, retained := proxy.proxyResources[resourceKey]
	proxy.proxyResourceMu.Unlock()
	if retained {
		t.Fatal("idle resource should be retired after its grace period")
	}
}

func TestProxyRemoteStreamForResourceChunksLargeRange(t *testing.T) {
	totalSize := proxyRangeShareLimit + 2048
	requestEnd := proxyRangeShareLimit + 1023
	var upstreamRanges []string
	var upstreamMu sync.Mutex
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
		upstreamMu.Lock()
		upstreamRanges = append(upstreamRanges, rangeHeader)
		upstreamMu.Unlock()
		requested, ok := chunkableProxyRange(rangeHeader)
		if !ok || !requested.hasEnd {
			http.Error(w, "range required", http.StatusBadRequest)
			return
		}
		end := requested.end
		if end >= totalSize {
			end = totalSize - 1
		}
		length := end - requested.start + 1
		if length <= 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", totalSize))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", requested.start, end, totalSize))
		w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.CopyN(w, proxyTestByteReader('x'), length)
	}))
	defer upstream.Close()

	proxy := &Proxy{
		streamHTTP:         upstream.Client(),
		proxyRangeRuns:     map[string]*proxyRangeRun{},
		proxyRangeCache:    map[string]proxyRangeCacheEntry{},
		proxyUpstreamSlots: map[string]chan struct{}{},
	}
	flowpan := &service.Flowpan{}
	resourceKey := proxyPlaybackResourceKey(flowpan, "abc123", "", false)
	req := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mkv", nil)
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", requestEnd))
	rec := httptest.NewRecorder()

	if err := proxy.proxyRemoteStreamForResource(rec, req, upstream.URL+"/video.mkv?t=4102444800", proxyPlaybackUserAgent, resourceKey); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("status=%d", rec.Code)
	}
	if got, want := rec.Header().Get("Content-Range"), fmt.Sprintf("bytes 0-%d/%d", requestEnd, totalSize); got != want {
		t.Fatalf("Content-Range=%q want %q", got, want)
	}
	if got, want := rec.Header().Get("Content-Length"), strconv.FormatInt(requestEnd+1, 10); got != want {
		t.Fatalf("Content-Length=%q want %q", got, want)
	}
	if got, want := int64(rec.Body.Len()), requestEnd+1; got != want {
		t.Fatalf("body length=%d want %d", got, want)
	}
	upstreamMu.Lock()
	defer upstreamMu.Unlock()
	wantRanges := []string{
		fmt.Sprintf("bytes=0-%d", proxyRangeChunkSize-1),
		fmt.Sprintf("bytes=%d-%d", proxyRangeChunkSize, proxyRangeChunkSize*2-1),
		fmt.Sprintf("bytes=%d-%d", proxyRangeChunkSize*2, requestEnd),
	}
	if strings.Join(upstreamRanges, ",") != strings.Join(wantRanges, ",") {
		t.Fatalf("upstream ranges=%v want %v", upstreamRanges, wantRanges)
	}
}

func TestProxyRemoteStreamForResourceReusesAlignedLargeRangeChunks(t *testing.T) {
	requestEnd := proxyRangeChunkSize*2 + 1024
	totalSize := requestEnd + 4096
	var upstreamRanges []string
	var upstreamMu sync.Mutex
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
		upstreamMu.Lock()
		upstreamRanges = append(upstreamRanges, rangeHeader)
		upstreamMu.Unlock()
		requested, ok := chunkableProxyRange(rangeHeader)
		if !ok || !requested.hasEnd {
			http.Error(w, "range required", http.StatusBadRequest)
			return
		}
		end := requested.end
		if end >= totalSize {
			end = totalSize - 1
		}
		length := end - requested.start + 1
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", requested.start, end, totalSize))
		w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.CopyN(w, proxyTestByteReader('z'), length)
	}))
	defer upstream.Close()

	proxy := &Proxy{
		streamHTTP:         upstream.Client(),
		proxyRangeRuns:     map[string]*proxyRangeRun{},
		proxyRangeCache:    map[string]proxyRangeCacheEntry{},
		proxyUpstreamSlots: map[string]chan struct{}{},
	}
	resourceKey := proxyPlaybackResourceKey(&service.Flowpan{}, "abc123", "", false)
	makeRequest := func(rangeHeader string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mkv", nil)
		req.Header.Set("Range", rangeHeader)
		rec := httptest.NewRecorder()
		if err := proxy.proxyRemoteStreamForResource(rec, req, upstream.URL+"/video.mkv?t=4102444800", proxyPlaybackUserAgent, resourceKey); err != nil {
			t.Fatalf("range %s failed: %v", rangeHeader, err)
		}
		return rec
	}

	first := makeRequest(fmt.Sprintf("bytes=0-%d", requestEnd))
	second := makeRequest(fmt.Sprintf("bytes=1024-%d", requestEnd))
	if first.Code != http.StatusPartialContent || second.Code != http.StatusPartialContent {
		t.Fatalf("unexpected status: first=%d second=%d", first.Code, second.Code)
	}
	if int64(first.Body.Len()) != requestEnd+1 {
		t.Fatalf("first body length=%d want=%d", first.Body.Len(), requestEnd+1)
	}
	if int64(second.Body.Len()) != requestEnd-1024+1 {
		t.Fatalf("second body length=%d want=%d", second.Body.Len(), requestEnd-1024+1)
	}

	upstreamMu.Lock()
	defer upstreamMu.Unlock()
	wantRanges := []string{
		fmt.Sprintf("bytes=0-%d", proxyRangeChunkSize-1),
		fmt.Sprintf("bytes=%d-%d", proxyRangeChunkSize, proxyRangeChunkSize*2-1),
		fmt.Sprintf("bytes=%d-%d", proxyRangeChunkSize*2, requestEnd),
		fmt.Sprintf("bytes=1024-%d", proxyRangeChunkSize-1),
	}
	if strings.Join(upstreamRanges, ",") != strings.Join(wantRanges, ",") {
		t.Fatalf("upstream ranges=%v want %v", upstreamRanges, wantRanges)
	}
}

func TestProxyRemoteStreamForResourceSharesSmallRange(t *testing.T) {
	var upstreamRequests atomic.Int32
	seen := make(chan struct{})
	release := make(chan struct{})
	var seenOnce sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamRequests.Add(1)
		seenOnce.Do(func() { close(seen) })
		if got := r.Header.Get("Range"); got != "bytes=0-3" {
			t.Errorf("unexpected upstream range: %q", got)
		}
		w.Header().Set("Content-Range", "bytes 0-3/8")
		w.Header().Set("Content-Length", "4")
		w.WriteHeader(http.StatusPartialContent)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-release
		_, _ = w.Write([]byte("abcd"))
	}))
	defer upstream.Close()

	proxy := &Proxy{
		streamHTTP:      upstream.Client(),
		proxyRangeRuns:  map[string]*proxyRangeRun{},
		proxyRangeCache: map[string]proxyRangeCacheEntry{},
	}
	resourceKey := proxyPlaybackResourceKey(&service.Flowpan{}, "abc123", "", false)

	makeRequest := func(ctx context.Context) (*httptest.ResponseRecorder, error) {
		req := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mkv", nil).WithContext(ctx)
		req.Header.Set("Range", "bytes=0-3")
		rec := httptest.NewRecorder()
		return rec, proxy.proxyRemoteStreamForResource(rec, req, upstream.URL+"/video.mkv", proxyPlaybackUserAgent, resourceKey)
	}

	firstDone := make(chan struct{})
	var firstRec *httptest.ResponseRecorder
	var firstErr error
	firstCtx, cancelFirst := context.WithCancel(context.Background())
	defer cancelFirst()
	go func() {
		firstRec, firstErr = makeRequest(firstCtx)
		close(firstDone)
	}()
	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream request did not start")
	}

	secondDone := make(chan struct{})
	var secondRec *httptest.ResponseRecorder
	var secondErr error
	go func() {
		secondRec, secondErr = makeRequest(context.Background())
		close(secondDone)
	}()

	cancelFirst()
	close(release)
	select {
	case <-firstDone:
	case <-time.After(5 * time.Second):
		t.Fatal("first proxy request did not finish")
	}
	select {
	case <-secondDone:
	case <-time.After(5 * time.Second):
		t.Fatal("second proxy request did not finish")
	}
	if firstErr != nil || secondErr != nil {
		t.Fatalf("shared proxy requests failed: first=%v second=%v", firstErr, secondErr)
	}
	if got := upstreamRequests.Load(); got != 1 {
		t.Fatalf("expected one upstream request, got %d", got)
	}
	if firstRec.Code != http.StatusPartialContent || secondRec.Code != http.StatusPartialContent {
		t.Fatalf("unexpected response status: first=%d second=%d", firstRec.Code, secondRec.Code)
	}
	if firstRec.Body.String() != "abcd" || secondRec.Body.String() != "abcd" {
		t.Fatalf("unexpected shared response bodies: first=%q second=%q", firstRec.Body.String(), secondRec.Body.String())
	}

	thirdRec, err := makeRequest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := upstreamRequests.Load(); got != 1 {
		t.Fatalf("cached range should not open upstream again, got %d requests", got)
	}
	if thirdRec.Body.String() != "abcd" {
		t.Fatalf("unexpected cached response body: %q", thirdRec.Body.String())
	}
}

func TestProxyPlaybackResourceUsesOneURLForSixDifferentRanges(t *testing.T) {
	var upstreamRequests atomic.Int32
	var seenMu sync.Mutex
	seenURLs := map[string]int{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamRequests.Add(1)
		seenMu.Lock()
		seenURLs[r.URL.String()]++
		seenMu.Unlock()
		rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
		if rangeHeader == "" {
			http.Error(w, "range required", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Range", rangeHeader+"/24")
		w.Header().Set("Content-Length", "4")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("data"))
	}))
	defer upstream.Close()

	proxy := &Proxy{
		streamHTTP:      upstream.Client(),
		directURLs:      map[string]directURLCacheEntry{},
		proxyResources:  map[string]*proxyPlaybackResource{},
		proxyRangeRuns:  map[string]*proxyRangeRun{},
		proxyRangeCache: map[string]proxyRangeCacheEntry{},
	}
	flowpan := &service.Flowpan{}
	scope := playbackDirectURLCacheScope(flowpan, "", false)
	cacheKey := directURLCacheKey(scope+":abc123", proxyPlaybackUserAgent)
	rawURL := upstream.URL + "/video.mkv?t=4102444800"
	proxy.directMu.Lock()
	proxy.cacheDirectURLLocked(cacheKey, rawURL)
	proxy.directMu.Unlock()

	type player struct {
		url   string
		key   string
		lease *proxyPlaybackLease
	}
	players := make([]player, 0, 6)
	for index := 0; index < 6; index++ {
		playerURL, _, _, _, resourceKey, lease, err := proxy.acquireProxyPlaybackResource(context.Background(), flowpan, "abc123", proxyPlaybackUserAgent, "", false)
		if err != nil {
			t.Fatalf("player %d acquire failed: %v", index+1, err)
		}
		if playerURL != rawURL {
			t.Fatalf("player %d received another direct url: %q", index+1, playerURL)
		}
		players = append(players, player{url: playerURL, key: resourceKey, lease: lease})
		if index == 0 {
			proxy.directMu.Lock()
			delete(proxy.directURLs, cacheKey)
			proxy.directMu.Unlock()
		}
	}

	errCh := make(chan error, len(players))
	var wg sync.WaitGroup
	for index, current := range players {
		wg.Add(1)
		go func(index int, current player) {
			defer wg.Done()
			defer current.lease.Release()
			start := index * 4
			req := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mkv", nil)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+3))
			rec := httptest.NewRecorder()
			if err := proxy.proxyRemoteStreamForResource(rec, req, current.url, proxyPlaybackUserAgent, current.key); err != nil {
				errCh <- fmt.Errorf("player %d stream failed: %w", index+1, err)
				return
			}
			if rec.Code != http.StatusPartialContent || rec.Body.String() != "data" {
				errCh <- fmt.Errorf("player %d unexpected response: status=%d body=%q", index+1, rec.Code, rec.Body.String())
			}
		}(index, current)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
	if got := upstreamRequests.Load(); got != 6 {
		t.Fatalf("six different ranges should open six streams on one url, got %d", got)
	}
	seenMu.Lock()
	defer seenMu.Unlock()
	if len(seenURLs) != 1 || seenURLs["/video.mkv?t=4102444800"] != 6 {
		t.Fatalf("players did not share one upstream url: %#v", seenURLs)
	}
}

func TestProxyRemoteStreamForResourceLimitsConcurrentUpstreamRanges(t *testing.T) {
	var upstreamRequests atomic.Int32
	var active atomic.Int32
	var maxActive atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamRequests.Add(1)
		current := active.Add(1)
		defer active.Add(-1)
		for {
			previous := maxActive.Load()
			if current <= previous || maxActive.CompareAndSwap(previous, current) {
				break
			}
		}
		rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
		if rangeHeader == "" {
			http.Error(w, "range required", http.StatusBadRequest)
			return
		}
		time.Sleep(150 * time.Millisecond)
		w.Header().Set("Content-Range", rangeHeader+"/24")
		w.Header().Set("Content-Length", "4")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("data"))
	}))
	defer upstream.Close()

	proxy := &Proxy{
		streamHTTP:         upstream.Client(),
		proxyRangeRuns:     map[string]*proxyRangeRun{},
		proxyRangeCache:    map[string]proxyRangeCacheEntry{},
		proxyUpstreamSlots: map[string]chan struct{}{},
	}
	resourceKey := proxyPlaybackResourceKey(&service.Flowpan{}, "abc123", "", false)

	errCh := make(chan error, 6)
	var wg sync.WaitGroup
	for index := 0; index < 6; index++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			start := index * 4
			req := httptest.NewRequest(http.MethodGet, "/Videos/7/stream.mkv", nil)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+3))
			rec := httptest.NewRecorder()
			if err := proxy.proxyRemoteStreamForResource(rec, req, upstream.URL+"/video.mkv?t=4102444800", proxyPlaybackUserAgent, resourceKey); err != nil {
				errCh <- fmt.Errorf("player %d stream failed: %w", index+1, err)
				return
			}
			if rec.Code != http.StatusPartialContent || rec.Body.String() != "data" {
				errCh <- fmt.Errorf("player %d unexpected response: status=%d body=%q", index+1, rec.Code, rec.Body.String())
			}
		}(index)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
	if got := upstreamRequests.Load(); got != 6 {
		t.Fatalf("expected six upstream range requests on one url, got %d", got)
	}
	if got := maxActive.Load(); got > proxyResourceUpstreamConcurrency {
		t.Fatalf("upstream concurrency exceeded limit: got %d limit %d", got, proxyResourceUpstreamConcurrency)
	}
}
