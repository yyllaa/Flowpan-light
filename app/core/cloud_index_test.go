package core

import (
	"strings"
	"testing"
)

func TestReplaceCloudIndexUpsertsDuplicatePaths(t *testing.T) {
	paths := Paths{ConfigDir: t.TempDir()}

	err := ReplaceCloudIndex(paths, CloudIndexRoot{
		RootPath:  "/movies",
		RootID:    1,
		LocalPath: t.TempDir(),
	}, []CloudIndexEntry{
		{ID: 10, ParentID: 1, Path: "/movies/A.mkv", Name: "A.mkv", Pickcode: "old", Size: 10},
		{ID: 11, ParentID: 1, Path: "/movies/A.mkv", Name: "A.mkv", Pickcode: "new", Size: 20},
	})
	if err != nil {
		t.Fatal(err)
	}

	entries, err := ListCloudIndexEntries(paths, "/movies")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("duplicate path should keep one index row, got=%d entries=%+v", len(entries), entries)
	}
	if entries[0].ID != 11 || entries[0].Pickcode != "new" || entries[0].Size != 20 {
		t.Fatalf("duplicate path should keep the latest write, got=%+v", entries[0])
	}
}

func TestReplaceCloudIndexSubtreeUpsertsDuplicatePaths(t *testing.T) {
	paths := Paths{ConfigDir: t.TempDir()}
	rootPath := "/movies"
	if err := ReplaceCloudIndex(paths, CloudIndexRoot{RootPath: rootPath, RootID: 1, LocalPath: t.TempDir()}, nil); err != nil {
		t.Fatal(err)
	}

	err := ReplaceCloudIndexSubtree(paths, rootPath, "/movies/collection", []CloudIndexEntry{
		{ID: 20, ParentID: 1, Path: "/movies/collection/A.mkv", Name: "A.mkv", Pickcode: "old", Size: 10},
		{ID: 21, ParentID: 1, Path: "/movies/collection/A.mkv", Name: "A.mkv", Pickcode: "new", Size: 20},
	})
	if err != nil {
		t.Fatal(err)
	}

	entries, err := ListCloudIndexEntries(paths, rootPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("duplicate subtree path should keep one index row, got=%d entries=%+v", len(entries), entries)
	}
	if entries[0].ID != 21 || entries[0].Pickcode != "new" || entries[0].Size != 20 {
		t.Fatalf("duplicate subtree path should keep the latest write, got=%+v", entries[0])
	}
}

func TestFindCloudIndexEntryByPickcode(t *testing.T) {
	paths := Paths{ConfigDir: t.TempDir()}
	want := CloudIndexEntry{
		ID: 31, ParentID: 1, Path: "/shows/Episode.mkv", Name: "Episode.mkv",
		Pickcode: "abc123pickcode", Size: 2048, SHA1: "ABCDEF",
	}
	if err := ReplaceCloudIndex(paths, CloudIndexRoot{RootPath: "/shows", RootID: 1, LocalPath: t.TempDir()}, []CloudIndexEntry{want}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := FindCloudIndexEntryByPickcode(paths, "ABC123PICKCODE")
	if err != nil {
		t.Fatal(err)
	}
	if !ok || got.ID != want.ID || got.Name != want.Name || got.Size != want.Size || got.SHA1 != want.SHA1 {
		t.Fatalf("unexpected cloud index entry: ok=%v entry=%+v", ok, got)
	}
}

func TestCloudIndexPrefixQueryUsesPathRange(t *testing.T) {
	paths := Paths{ConfigDir: t.TempDir()}
	root := "/shows"
	prefix := "/shows/[special]*"
	entries := []CloudIndexEntry{
		{ID: 1, Path: prefix, Name: "[special]*", IsDir: true},
		{ID: 2, Path: prefix + "/Season 1", Name: "Season 1", IsDir: true},
		{ID: 3, Path: prefix + "/Season 1/E01.mkv", Name: "E01.mkv"},
		{ID: 4, Path: "/shows/other/E01.mkv", Name: "E01.mkv"},
	}
	if err := ReplaceCloudIndex(paths, CloudIndexRoot{RootPath: root, RootID: 1, LocalPath: t.TempDir()}, entries); err != nil {
		t.Fatal(err)
	}
	got, err := ListCloudIndexEntriesByPrefix(paths, root, prefix)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].ID != 3 || got[2].ID != 1 {
		t.Fatalf("unexpected prefix result: %+v", got)
	}

	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	start, end := cloudIndexPrefixRange(prefix)
	rows, err := db.Query(`EXPLAIN QUERY PLAN
		SELECT id FROM cloud_index_entries
		WHERE root_path = ? AND (path = ? OR (path >= ? AND path < ?))
		ORDER BY path DESC`, root, prefix, start, end)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail)
		plan.WriteByte('\n')
	}
	if strings.Contains(plan.String(), "SCAN cloud_index_entries") || strings.Contains(plan.String(), "USE TEMP B-TREE") {
		t.Fatalf("prefix query should stay on the primary path index:\n%s", plan.String())
	}
}
