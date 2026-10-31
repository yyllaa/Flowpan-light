package p115

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestDownloadLogsMatchActualOutboundRequests(t *testing.T) {
	const pc, ua = "a1234567890logxx", "trim_player"
	requests := 0
	var logs []string
	client := newDownloadTestClient(t, func(r *http.Request) (*http.Response, error) {
		requests++
		if r.UserAgent() != ua {
			t.Fatalf("UA changed: %q", r.UserAgent())
		}
		return encryptedDownloadResponse(t, r, http.StatusOK, `{"state":true,"data":{"1":{"url":{"url":"https://cdn.test/movie?t=4102444800&token=private"}}}}`), nil
	})
	client.SetLogger(func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) })
	clearDownloadTestCache(t, pc, ua)
	for i := 0; i < 2; i++ {
		if _, err := client.CookieDownloadURL(context.Background(), pc, ua); err != nil {
			t.Fatal(err)
		}
	}
	joined := strings.Join(logs, "\n")
	if requests != 1 || strings.Count(joined, "request source=cookie-os_windows") != 1 || !strings.Contains(joined, "request source=cookie-os_windows pickcode="+pc+" ua="+ua) || !strings.Contains(joined, "cache=hit source=redirect-cache pickcode="+pc+" ua="+ua) {
		t.Fatalf("requests=%d logs=%s", requests, joined)
	}
	if strings.Contains(joined, "token=private") {
		t.Fatal("signed URL leaked")
	}
	t.Log("OUTBOUND_LOG_PASS: two resolves; one outbound request; actual player UA; second cache hit")
}
