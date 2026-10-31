package p115

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Shared by request clones: STRM and FUSE consume the same operation pages,
// but retain independent durable cursors and acknowledgements.
type metadataRequests struct {
	revision int64
	mu       sync.Mutex
	pages    map[string]*lifePageRequest
	trees    map[string]*treeRequest
}
type lifePageRequest struct {
	done   chan struct{}
	events []LifeEvent
	count  int
	err    error
	at     time.Time
}
type treeRequest struct {
	done        chan struct{}
	dirs, files []Entry
	err         error
}

func (c *Client) metadataRequests() *metadataRequests {
	c.metadataInitMu.Lock()
	defer c.metadataInitMu.Unlock()
	if c.metadata == nil {
		c.metadata = &metadataRequests{pages: map[string]*lifePageRequest{}, trees: map[string]*treeRequest{}}
	}
	return c.metadata
}

func (c *Client) lifeBehaviorDetailPage(ctx context.Context, limit, offset int) ([]LifeEvent, int, error) {
	s := c.metadataRequests()
	key := fmt.Sprintf("%s:%d:%d", c.metadataScope(), limit, offset)
	s.mu.Lock()
	if r := s.pages[key]; r != nil && (r.at.IsZero() || time.Since(r.at) < 15*time.Second) {
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-r.done:
			return append([]LifeEvent(nil), r.events...), r.count, r.err
		}
	}
	// A bounded short-lived page cache, not an event queue. Never evict inflight work.
	for k, r := range s.pages {
		if !r.at.IsZero() && (time.Since(r.at) >= 15*time.Second || len(s.pages) >= 64) {
			delete(s.pages, k)
		}
	}
	r := &lifePageRequest{done: make(chan struct{})}
	s.pages[key] = r
	s.mu.Unlock()
	r.events, r.count, r.err = c.loadLifeBehaviorDetailPage(ctx, limit, offset)
	s.mu.Lock()
	for _, event := range r.events {
		if event.ID > s.revision {
			s.revision = event.ID
		}
	}
	r.at = time.Now()
	if r.err != nil {
		delete(s.pages, key)
	}
	close(r.done)
	s.mu.Unlock()
	return append([]LifeEvent(nil), r.events...), r.count, r.err
}

// WebDownloadTree keeps the existing scan, coalescing concurrent identical
// scans only. No completed tree cache: an event-triggered scan must be fresh.
func (c *Client) WebDownloadTree(ctx context.Context, root Entry) ([]Entry, []Entry, error) {
	s := c.metadataRequests()
	scope := c.metadataScope()
	s.mu.Lock()
	key := fmt.Sprintf("%s:%d:%s:%d", scope, root.ID, root.Path, s.revision)
	if r := s.trees[key]; r != nil {
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-r.done:
			return append([]Entry(nil), r.dirs...), append([]Entry(nil), r.files...), r.err
		}
	}
	r := &treeRequest{done: make(chan struct{})}
	s.trees[key] = r
	s.mu.Unlock()
	r.dirs, r.files, r.err = c.webDownloadTree(ctx, root)
	s.mu.Lock()
	delete(s.trees, key)
	close(r.done)
	s.mu.Unlock()
	return append([]Entry(nil), r.dirs...), append([]Entry(nil), r.files...), r.err
}

// RefreshWebList reuses the existing paginated list after invalidating only
// the changed directory. Normal FUSE lookups never call this method.
func (c *Client) RefreshWebList(ctx context.Context, cid int64) ([]Entry, error) {
	c.clearCookieListCacheCID(cid)
	return c.WebListAll(ctx, cid)
}

// ContentHTTPClient shares the transport, not the API cookie jar. Download
// requests use exactly the same UA as direct-link resolution.
func (c *Client) ContentHTTPClient() *http.Client {
	return &http.Client{Transport: c.httpClient.Transport, Timeout: 45 * time.Second}
}

func (c *Client) metadataScope() string {
	if c.httpClient == nil || c.httpClient.Jar == nil {
		return "anonymous"
	}
	return c.cookieRedirectCacheScope()
}
