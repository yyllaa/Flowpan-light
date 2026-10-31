package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestFetchNotifyImageCachesFailures(t *testing.T) {
	resetNotifyImageCacheForTest()
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		http.Error(w, "missing", http.StatusNotFound)
	}))
	defer server.Close()

	if _, err := fetchNotifyImage(context.Background(), server.URL+"/cover.jpg"); err == nil {
		t.Fatal("expected first image fetch to fail")
	}
	if _, err := fetchNotifyImage(context.Background(), server.URL+"/cover.jpg"); err == nil {
		t.Fatal("expected cached image fetch to fail")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("image failure cache calls=%d want=1", got)
	}
}

func TestFetchNotifyImageCachesSuccessCopies(t *testing.T) {
	resetNotifyImageCacheForTest()
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{1, 2, 3})
	}))
	defer server.Close()

	first, err := fetchNotifyImage(context.Background(), server.URL+"/cover.jpg")
	if err != nil {
		t.Fatalf("first image fetch failed: %v", err)
	}
	first[0] = 9
	second, err := fetchNotifyImage(context.Background(), server.URL+"/cover.jpg")
	if err != nil {
		t.Fatalf("second image fetch failed: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("image success cache calls=%d want=1", got)
	}
	if second[0] != 1 {
		t.Fatalf("cached image was mutated: %v", second)
	}
}

func resetNotifyImageCacheForTest() {
	notifyImageCacheMu.Lock()
	defer notifyImageCacheMu.Unlock()
	notifyImageCache = map[string]notifyImageCacheEntry{}
}
