package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func TestSub115RangeSize(t *testing.T) {
	tests := []struct {
		input string
		size  int64
		ok    bool
	}{
		{"0-0", 1, true},
		{"0-9", 10, true},
		{"10-19", 10, true},
		{"10-9", 0, false},
		{"-9", 0, false},
		{"10-", 0, false},
		{"bad", 0, false},
	}
	for _, tt := range tests {
		size, ok := sub115RangeSize(tt.input)
		if size != tt.size || ok != tt.ok {
			t.Fatalf("sub115RangeSize(%q)=(%d,%t), want (%d,%t)", tt.input, size, ok, tt.size, tt.ok)
		}
	}
}

func TestIsSub115MissingFileErrorUsesAPIErrorCode(t *testing.T) {
	if !isSub115MissingFileError(&p115.APIError{Code: 4100026, Message: "missing"}) {
		t.Fatal("expected 4100026 to be treated as missing")
	}
	if !isSub115MissingFileError(&p115.APIError{Code: 50003, Message: "提取码不存在"}) {
		t.Fatal("expected 50003 to be treated as missing")
	}
	if isSub115MissingFileError(&p115.APIError{Code: 50028, Message: "file too large"}) {
		t.Fatal("file-too-large error must not be treated as missing")
	}
}

func TestSub115RangeClientKeepsUsedConnections(t *testing.T) {
	transport, ok := sub115RangeHTTPClient.Transport.(*http.Transport)
	if !ok {
		t.Fatal("expected sub115 range client to use http.Transport")
	}
	if transport.IdleConnTimeout != 3*time.Minute {
		t.Fatalf("unexpected sub115 range idle timeout: %s", transport.IdleConnTimeout)
	}
}

func TestRequireSub115LoginRequiresUID(t *testing.T) {
	client, err := p115.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if err := requireSub115Login(client); err == nil {
		t.Fatal("expected missing sub115 login error")
	}
}

func TestSub115SourceInfoCacheRoundTrip(t *testing.T) {
	pickcode := "cachepickcode123"
	entry := p115.Entry{ID: 1, Name: "demo.mkv", Pickcode: pickcode, Size: 123}
	saveSub115SourceInfo(pickcode, entry)
	got, ok := cachedSub115SourceInfo(pickcode)
	if !ok {
		t.Fatal("expected source info cache hit")
	}
	if got.ID != entry.ID || got.Name != entry.Name || got.Pickcode != entry.Pickcode {
		t.Fatalf("unexpected cached entry: %+v", got)
	}
}

func TestSub115SourceInfoCacheExpires(t *testing.T) {
	pickcode := "cacheexpire123"
	sub115SourceInfoCache.Lock()
	sub115SourceInfoCache.items[pickcode] = sub115SourceInfoCacheEntry{
		entry:     p115.Entry{ID: 2, Name: "old.mkv", Pickcode: pickcode},
		expiresAt: time.Now().Add(-time.Second),
	}
	sub115SourceInfoCache.Unlock()
	if _, ok := cachedSub115SourceInfo(pickcode); ok {
		t.Fatal("expected expired cache miss")
	}
}

func TestSub115PoolPlaybackContextIgnoresParentCancel(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	cancelParent()
	ctx, cancel := sub115PoolPlaybackContext(parent)
	defer cancel()

	select {
	case <-ctx.Done():
		t.Fatalf("pool playback context should not inherit immediate parent cancel: %v", ctx.Err())
	case <-time.After(10 * time.Millisecond):
	}
}

func TestSub115TransientErrorIncludesLZ4Response(t *testing.T) {
	if !isSub115TransientError(errors.New("LZ4 响应尾部长度错误")) {
		t.Fatal("expected LZ4 response decode error to be retried")
	}
}

func TestCachedSub115EntryUsesPersistentCacheWithoutRemoteLookup(t *testing.T) {
	flowpan := &Flowpan{}
	want := core.Sub115PlaybackCacheEntry{
		SubPickcode: "sub-pickcode",
		SubFileID:   42,
		SourceName:  "episode.mkv",
		SourceSize:  1024,
		SourceSHA1:  "ABCDEF",
	}
	entry, err := flowpan.cachedSub115Entry(context.Background(), nil, want, p115.Entry{})
	if err != nil {
		t.Fatalf("cachedSub115Entry() error = %v", err)
	}
	if entry.ID != want.SubFileID || entry.Pickcode != want.SubPickcode || entry.Name != want.SourceName || entry.Size != want.SourceSize || entry.SHA1 != want.SourceSHA1 {
		t.Fatalf("cachedSub115Entry() = %+v", entry)
	}
}

func TestSub115IndexedSourceInfoUsesOrganizeMetadata(t *testing.T) {
	pickcode := "d1zqlj587izefxy9z"
	fileID := p115.FileIDFromPickcode(pickcode)
	flowpan := &Flowpan{paths: core.Paths{ConfigDir: t.TempDir()}}
	if err := saveOrganizeLog(flowpan.paths, OrganizeLogEntry{
		Provider: "115", FileID: fileID, Name: "old.mkv", NewName: "Episode.mkv",
		SHA1: "0123456789ABCDEF0123456789ABCDEF01234567", Size: 4096, Status: "moved",
	}); err != nil {
		t.Fatal(err)
	}
	entry, source, ok := flowpan.sub115IndexedSourceInfo(pickcode)
	if !ok || source != "organize" {
		t.Fatalf("expected organize metadata hit, source=%q ok=%v", source, ok)
	}
	if entry.ID != fileID || entry.Name != "Episode.mkv" || entry.Size != 4096 || entry.Pickcode != pickcode {
		t.Fatalf("unexpected indexed source entry: %+v", entry)
	}
}
