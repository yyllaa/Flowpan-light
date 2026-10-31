package server

import (
	"net/http/httptest"
	"testing"
)

func TestBaseURLUsesForwardedProtocol(t *testing.T) {
	req := httptest.NewRequest("GET", "http://127.0.0.1:8088/api/emby/notify", nil)
	req.Header.Set("X-Forwarded-Proto", "https, http")
	req.Header.Set("X-Forwarded-Host", "flowpan.example.com, 127.0.0.1:8088")
	if got := baseURL(req); got != "https://127.0.0.1:8088" {
		t.Fatalf("base URL = %q", got)
	}
}

func TestBaseURLRejectsUnsupportedForwardedProtocol(t *testing.T) {
	req := httptest.NewRequest("GET", "http://flowpan.local/api", nil)
	req.Header.Set("X-Forwarded-Proto", "javascript")
	if got := baseURL(req); got != "http://flowpan.local" {
		t.Fatalf("base URL = %q", got)
	}
}
