//go:build liveopen

package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLiveOpenStarAndFilters(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	flowpan, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	if !flowpan.OpenAPIEnabled() {
		t.Fatal("OpenAPI is not enabled in local config")
	}

	stamp := time.Now().Format("20060102-150405")
	parentName := "Flowpan-open-live-" + stamp
	childName := "codex-star-" + stamp

	parent, err := flowpan.MP115OpenEnsureDirUnder(ctx, 0, parentName)
	if err != nil {
		t.Fatalf("create parent dir: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = flowpan.MP115OpenDelete(cleanupCtx, []int64{parent.CID})
	})

	child, err := flowpan.MP115OpenEnsureDirUnder(ctx, parent.CID, childName)
	if err != nil {
		t.Fatalf("create child dir: %v", err)
	}

	starred := true
	if _, err := flowpan.MP115OpenStarSet(ctx, []int64{child.CID}, starred); err != nil {
		t.Fatalf("star child dir: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_, _ = flowpan.MP115OpenStarSet(cleanupCtx, []int64{child.CID}, false)
	})

	page, err := flowpan.MP115OpenListPageItems(ctx, MP115OpenListOptions{
		CID:     parent.CID,
		Limit:   20,
		Star:    &starred,
		ShowDir: &starred,
		Storage: "live-open",
	})
	if err != nil {
		t.Fatalf("list starred child: %v", err)
	}
	var found bool
	for _, item := range page.Items {
		if item.FileID == child.CID && item.Name == childName {
			if !item.Star {
				t.Fatalf("listed item is not marked starred: %+v", item)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("starred child not found in star-filtered list: parent=%d child=%d items=%+v", parent.CID, child.CID, page.Items)
	}

	search, err := flowpan.MP115OpenSearchItems(ctx, MP115OpenSearchOptions{
		SearchValue: childName,
		CID:         parent.CID,
		Limit:       20,
		Storage:     "live-open",
	})
	if err != nil {
		t.Fatalf("search child by search_value alias: %v", err)
	}
	for _, item := range search.Items {
		if item.FileID == child.CID || strings.EqualFold(item.Name, childName) {
			t.Logf("live open star ok parent=%d child=%d search_total=%d", parent.CID, child.CID, search.Total)
			return
		}
	}
	t.Fatalf("created child not found by search_value alias: %s", fmt.Sprintf("%+v", search.Items))
}
