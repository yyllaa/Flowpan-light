package tests

import (
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/core"
)

func TestCloudIndexReplaceAndLookup(t *testing.T) {
	tempDir := t.TempDir()
	paths, err := core.NewPaths(tempDir)
	if err != nil {
		t.Fatal(err)
	}
	root := core.CloudIndexRoot{
		RootPath:  "/电影",
		RootID:    100,
		LocalPath: filepath.Join(tempDir, "media", "strm"),
	}
	entries := []core.CloudIndexEntry{
		{ID: 100, ParentID: 0, Path: "/电影", Name: "电影", IsDir: true},
		{ID: 101, ParentID: 100, Path: "/电影/合集", Name: "合集", IsDir: true},
		{ID: 102, ParentID: 101, Path: "/电影/合集/A.mkv", Name: "A.mkv", Pickcode: "pickcode102", Size: 123, SHA1: "sha1-102"},
	}
	if err := core.ReplaceCloudIndex(paths, root, entries); err != nil {
		t.Fatal(err)
	}

	loadedRoot, ok, err := core.LoadCloudIndexRoot(paths, "/电影")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("期望能读到云盘索引根记录")
	}
	if loadedRoot.RootID != 100 || loadedRoot.LocalPath != root.LocalPath || loadedRoot.SyncedAt == "" {
		t.Fatalf("索引根记录不正确：%+v", loadedRoot)
	}

	loadedEntries, err := core.ListCloudIndexEntries(paths, "/电影")
	if err != nil {
		t.Fatal(err)
	}
	if len(loadedEntries) != 3 {
		t.Fatalf("期望 3 条索引记录，实际 %d", len(loadedEntries))
	}

	fileEntry, ok, err := core.FindCloudIndexEntryByID(paths, "/电影", 102)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("期望能按 file_id 找到索引记录")
	}
	if fileEntry.Path != "/电影/合集/A.mkv" || fileEntry.Pickcode != "pickcode102" {
		t.Fatalf("按 file_id 查到的记录不正确：%+v", fileEntry)
	}

	if _, err := os.Stat(core.CloudIndexDBPath(paths)); err != nil {
		t.Fatalf("未生成 cloud_index.db：%v", err)
	}
}

func TestCloudIndexReplaceIsScopedPerRoot(t *testing.T) {
	tempDir := t.TempDir()
	paths, err := core.NewPaths(tempDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{RootPath: "/A", RootID: 1}, []core.CloudIndexEntry{
		{ID: 1, ParentID: 0, Path: "/A", Name: "A", IsDir: true},
		{ID: 2, ParentID: 1, Path: "/A/old.mkv", Name: "old.mkv"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{RootPath: "/B", RootID: 10}, []core.CloudIndexEntry{
		{ID: 10, ParentID: 0, Path: "/B", Name: "B", IsDir: true},
		{ID: 11, ParentID: 10, Path: "/B/keep.mkv", Name: "keep.mkv"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{RootPath: "/A", RootID: 1}, []core.CloudIndexEntry{
		{ID: 1, ParentID: 0, Path: "/A", Name: "A", IsDir: true},
		{ID: 3, ParentID: 1, Path: "/A/new.mkv", Name: "new.mkv"},
	}); err != nil {
		t.Fatal(err)
	}

	aEntries, err := core.ListCloudIndexEntries(paths, "/A")
	if err != nil {
		t.Fatal(err)
	}
	if len(aEntries) != 2 {
		t.Fatalf("期望 /A 保留 2 条新索引，实际 %d", len(aEntries))
	}
	if _, ok, err := core.FindCloudIndexEntryByID(paths, "/A", 2); err != nil {
		t.Fatal(err)
	} else if ok {
		t.Fatal("旧的 /A 索引记录应被替换掉")
	}

	if bEntry, ok, err := core.FindCloudIndexEntryByID(paths, "/B", 11); err != nil {
		t.Fatal(err)
	} else if !ok || bEntry.Path != "/B/keep.mkv" {
		t.Fatalf("/B 的索引不应受 /A 替换影响：%+v %v", bEntry, ok)
	}
}

func TestCloudIndexEventQueueRoundTrip(t *testing.T) {
	tempDir := t.TempDir()
	paths, err := core.NewPaths(tempDir)
	if err != nil {
		t.Fatal(err)
	}
	rootPath := "/电影"
	if err := core.AppendCloudIndexEvents(paths, rootPath, []core.CloudIndexEvent{
		{RootPath: rootPath, EventID: 101, EventType: 2, EventName: "upload_file", FileID: 1, ParentID: 0, FileName: "A.mkv", UpdateTime: 100},
		{RootPath: rootPath, EventID: 102, EventType: 22, EventName: "delete_file", FileID: 2, ParentID: 0, FileName: "B.mkv", UpdateTime: 101},
	}); err != nil {
		t.Fatal(err)
	}
	items, err := core.ListPendingCloudIndexEvents(paths, rootPath, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].EventID != 101 || items[1].EventID != 102 {
		t.Fatalf("事件队列顺序不正确：%+v", items)
	}
	if err := core.DeleteCloudIndexEvents(paths, rootPath, []int64{101}); err != nil {
		t.Fatal(err)
	}
	items, err = core.ListPendingCloudIndexEvents(paths, rootPath, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].EventID != 102 {
		t.Fatalf("事件删除后队列不正确：%+v", items)
	}
}
