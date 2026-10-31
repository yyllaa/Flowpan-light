package p115

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

func TestCookieDownloadURLFUSEAndPlayerUAIsolation(t *testing.T) {
	const pc = "a1234567890ua001"
	const fuseUA = "Flowpan-FUSE/1.0"
	counts := make(map[string]int)
	client := newDownloadTestClient(t, func(req *http.Request) (*http.Response, error) {
		ua := req.UserAgent()
		counts[ua]++
		raw := fmt.Sprintf("https://cdn.example/%x?t=4102444800", ua)
		return encryptedDownloadResponse(t, req, 200, `{"state":true,"data":{"1":{"url":{"url":"`+raw+`"}}}}`), nil
	})
	uas := []string{fuseUA, "Lavf/59.27.100", "flowpan-fuse/1.0"}
	seen := map[string]bool{}
	for _, ua := range uas {
		clearDownloadTestCache(t, pc, ua)
	}
	for _, ua := range uas {
		a, err := client.CookieDownloadURL(context.Background(), pc, ua)
		if err != nil {
			t.Fatal(err)
		}
		b, err := client.CookieDownloadURL(context.Background(), pc, ua)
		if err != nil || a != b {
			t.Fatal("same-UA reuse", err)
		}
		if seen[a] || counts[ua] != 1 {
			t.Fatal("cross-UA reuse", ua, counts[ua])
		}
		seen[a] = true
	}
	client.InvalidateCookieDownloadURL(pc, fuseUA)
	for _, ua := range uas {
		if _, err := client.CookieDownloadURL(context.Background(), pc, ua); err != nil {
			t.Fatal(err)
		}
	}
	if counts[fuseUA] != 2 || counts[uas[1]] != 1 || counts[uas[2]] != 1 {
		t.Fatal("invalidation crossed UA", counts)
	}
	t.Log("DIRECT_UA FUSE=2 player=1 case_distinct_UA=1 same_UA=cache_hit invalidation=FUSE_only")
}
