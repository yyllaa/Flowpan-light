package core

import "testing"

func TestSub115PlaybackCacheRoundTrip(t *testing.T) {
	paths, err := NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	entry := Sub115PlaybackCacheEntry{
		SubUserID:      123,
		ReceivePath:    "/FlowpanSub115",
		SourcePickcode: "ABC123",
		SourceSHA1:     "abcdef",
		SourceSize:     456,
		SourceName:     "电影.mkv",
		SubPickcode:    "SUB123",
		SubFileID:      789,
	}
	if err := SaveSub115PlaybackCache(paths, entry); err != nil {
		t.Fatal(err)
	}
	got, ok, err := GetSub115PlaybackCache(paths, 123, "/FlowpanSub115", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("缓存未命中")
	}
	if got.SourcePickcode != "abc123" || got.SourceSHA1 != "ABCDEF" || got.SubPickcode != "sub123" || got.SubFileID != 789 {
		t.Fatalf("缓存读回不一致：%+v", got)
	}
	if got.CreatedAt == 0 || got.UpdatedAt == 0 {
		t.Fatalf("时间戳未写入：%+v", got)
	}
}

func TestDeleteSub115PlaybackCache(t *testing.T) {
	paths, err := NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	entry := Sub115PlaybackCacheEntry{
		SubUserID:      1,
		ReceivePath:    "/A",
		SourcePickcode: "source",
		SourceSHA1:     "sha",
		SourceSize:     1,
		SourceName:     "a.mkv",
		SubPickcode:    "sub",
	}
	if err := SaveSub115PlaybackCache(paths, entry); err != nil {
		t.Fatal(err)
	}
	if err := DeleteSub115PlaybackCache(paths, 1, "/A", "source"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := GetSub115PlaybackCache(paths, 1, "/A", "source"); err != nil || ok {
		t.Fatalf("删除后仍命中 ok=%v err=%v", ok, err)
	}
}
