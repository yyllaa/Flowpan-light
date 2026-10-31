package emby

import (
	"strconv"
	"testing"
	"time"
)

func TestBackendItemUserCacheUsesAgentAndExpires(t *testing.T) {
	p := NewProxy(t.TempDir(), "", nil)
	p.rememberItemUser("item-1", "user-a", "Player-A")
	if got := p.cachedItemUser("item-1", "Player-A"); got != "user-a" {
		t.Fatalf("same agent cache=%q", got)
	}
	if got := p.cachedItemUser("item-1", "Player-B"); got != "" {
		t.Fatalf("different agent reused user=%q", got)
	}
	p.cacheMu.Lock()
	key := itemUserCacheKey("item-1", "Player-A")
	entry := p.itemUsers[key]
	entry.LastSeen = time.Now().Add(-itemUserCacheTTL - time.Second)
	p.itemUsers[key] = entry
	p.cacheMu.Unlock()
	if got := p.cachedItemUser("item-1", "Player-A"); got != "" {
		t.Fatalf("expired user cache=%q", got)
	}
	p.rememberItemUser("item-1", "user-a", "Player-A")
	p.clearItemUser("item-1", "Player-A")
	if got := p.cachedItemUser("item-1", "Player-A"); got != "" {
		t.Fatalf("cleared user cache=%q", got)
	}
}

func TestBackendItemPathCacheBound(t *testing.T) {
	p := NewProxy(t.TempDir(), "", nil)
	for i := 0; i < itemPathCacheMaxEntries+32; i++ {
		p.rememberItemPath("item", "source-"+strconv.Itoa(i), "/media/file.strm")
	}
	p.cacheMu.Lock()
	got := len(p.itemPaths)
	p.cacheMu.Unlock()
	if got > itemPathCacheMaxEntries {
		t.Fatalf("item path cache size=%d > %d", got, itemPathCacheMaxEntries)
	}
}
