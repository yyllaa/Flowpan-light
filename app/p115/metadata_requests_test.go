package p115

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMetadataEventPagesSharedAcrossClonesAndCursors(t *testing.T) {
	var requests atomic.Int32
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		time.Sleep(40 * time.Millisecond)
		body := `{"state":true,"data":{"count":3,"list":[{"id":12,"type":2,"update_time":100},{"id":11,"type":2,"update_time":90},{"id":10,"type":2,"update_time":80}]}}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
	clones := []*Client{c.WithAPIWaitTime(1), c.WithAPIWaitTime(2)}
	for _, clone := range clones {
		clone.skipThrottle = true
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			events, id, _, err := clones[i%2].LifeEventsSince(context.Background(), 10, 80)
			if err != nil || id != 12 || len(events) != 2 {
				t.Errorf("events=%v id=%d err=%v", events, id, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	events, _, _, err := clones[1].LifeEventsSince(context.Background(), 11, 90)
	if err != nil || len(events) != 1 {
		t.Fatal(events, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("outbound=%d want=1", requests.Load())
	}
	events[0].ID = 999
	check, _, _, _ := clones[0].LifeEventsSince(context.Background(), 11, 90)
	if check[0].ID != 12 {
		t.Fatal("cache slices were aliased")
	}
	// Expiration causes a fresh page, without discarding consumer cursors.
	s := c.metadataRequests()
	s.mu.Lock()
	for _, r := range s.pages {
		r.at = time.Now().Add(-time.Minute)
	}
	s.mu.Unlock()
	_, _, _, _ = clones[0].LifeEventsSince(context.Background(), 11, 90)
	if requests.Load() != 2 {
		t.Fatalf("expired outbound=%d", requests.Load())
	}
	if err := c.LoadCookieString("UID=123_A1; CID=example; SEID=example"); err != nil {
		t.Fatal(err)
	}
	_, _, _, _ = clones[0].LifeEventsSince(context.Background(), 11, 90)
	if requests.Load() != 3 {
		t.Fatal("credential-scoped cache was reused after login change")
	}
	t.Log("20 concurrent consumers + different cursor: outbound=1; expiry=2; changed credential=3")
}

func TestMetadataTreeSingleflightDoesNotKeepStaleSnapshot(t *testing.T) {
	var requests atomic.Int32
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	c.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		time.Sleep(60 * time.Millisecond)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"state":true,"data":{"list":[],"has_next_page":false}}`)), Request: req}, nil
	})
	c.skipThrottle = true
	clone := c.WithAPIWaitTime(1)
	clone.skipThrottle = true
	root := Entry{ID: 10, Path: "/media", IsDir: true, Pickcode: "root"}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			client := c
			if i%2 == 0 {
				client = clone
			}
			_, _, err := client.WebDownloadTree(context.Background(), root)
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if requests.Load() != 2 {
		t.Fatalf("concurrent tree requests=%d want=2 (one dirs page + one files page)", requests.Load())
	}
	_, _, err = c.WebDownloadTree(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 4 {
		t.Fatal("completed tree snapshot was cached")
	}
	t.Log("12 concurrent scans: outbound=2; next scan outbound_total=4 (fresh)")
}

func TestMetadataPageFailureIsNotCached(t *testing.T) {
	c, _ := NewClient()
	c.skipThrottle = true
	var count atomic.Int32
	c.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		count.Add(1)
		return nil, fmt.Errorf("fixture failure")
	})
	for i := 0; i < 2; i++ {
		if _, _, err := c.RecentLifeOperations(context.Background(), 1000, 0); err == nil {
			t.Fatal("expected error")
		}
	}
	if count.Load() != 4 {
		t.Fatalf("expected both endpoint attempts on each call; got=%d", count.Load())
	}
}
