package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestProbeNetworkTargetUsesFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	result := probeNetworkTarget(context.Background(), networkProbeTarget{
		Key:             "baidu",
		Name:            "百度",
		Target:          "://bad-target",
		FallbackTargets: []string{server.URL},
	})
	if !result.Reachable {
		t.Fatalf("expected fallback to be reachable: %+v", result)
	}
	if result.Target != server.URL {
		t.Fatalf("Target = %q, want fallback %q", result.Target, server.URL)
	}
	if result.StatusCode != http.StatusNoContent {
		t.Fatalf("StatusCode = %d, want %d", result.StatusCode, http.StatusNoContent)
	}
	if !strings.Contains(result.Message, "兜底") {
		t.Fatalf("Message = %q, want fallback hint", result.Message)
	}
}

func TestProbeNetworkTargetFallsBackFromHeadToGet(t *testing.T) {
	var mu sync.Mutex
	methods := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	result := probeNetworkTarget(context.Background(), networkProbeTarget{
		Key:    "wechat",
		Name:   "微信",
		Target: server.URL,
		Method: http.MethodHead,
	})
	if !result.Reachable {
		t.Fatalf("expected fallback to be reachable: %+v", result)
	}
	if result.StatusCode != http.StatusNoContent {
		t.Fatalf("StatusCode = %d, want %d", result.StatusCode, http.StatusNoContent)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(methods) != 2 || methods[0] != http.MethodHead || methods[1] != http.MethodGet {
		t.Fatalf("methods = %#v, want [HEAD GET]", methods)
	}
}
