package audiobook

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"flowpan/app/core"
)

func TestCatalogFiltersAggregatesAndStats(t *testing.T) {
	store := openTestStore(t)
	insertCatalogBook(t, store, "book_one", "Atlas", "A journey", "Ada", "North", 1, []string{"Fiction", "Adventure"})
	insertCatalogBook(t, store, "book_two", "Binary", "", "Ben", "North", 2, []string{"Fiction"})
	insertCatalogBook(t, store, "book_three", "City", "", "Ada", "", 0, nil)
	_, err := store.db.Exec(`
		UPDATE books SET
			published_year = CASE id WHEN 'book_one' THEN 2020 WHEN 'book_two' THEN 2010 ELSE 2030 END,
			track_count = CASE id WHEN 'book_one' THEN 3 WHEN 'book_two' THEN 1 ELSE 2 END,
			duration_ms = CASE id WHEN 'book_one' THEN 300 WHEN 'book_two' THEN 100 ELSE 200 END,
			cover_path = CASE id WHEN 'book_two' THEN '/library/book_two/cover.jpg' ELSE '' END,
			created_at = CASE id WHEN 'book_one' THEN '2026-01-03T00:00:00Z' WHEN 'book_two' THEN '2026-01-01T00:00:00Z' ELSE '2026-01-02T00:00:00Z' END,
			updated_at = CASE id WHEN 'book_one' THEN '2026-01-03T00:00:00Z' WHEN 'book_two' THEN '2026-01-02T00:00:00Z' ELSE '2026-01-01T00:00:00Z' END
	`)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	page, err := store.SearchBooks(ctx, BookListOptions{Query: "journey", Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "book_one" {
		t.Fatalf("search page=%+v err=%v", page, err)
	}
	if page.Items[0].Genres == nil || len(page.Items[0].Genres) != 2 {
		t.Fatalf("genres must be a populated array: %#v", page.Items[0].Genres)
	}
	page, err = store.ListBooks(ctx, BookListOptions{Author: "Ada", Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Next == "" {
		t.Fatalf("author page=%+v err=%v", page, err)
	}
	for _, test := range []struct {
		sortBy string
		desc   bool
		want   string
	}{
		{"media.metadata.title", false, "book_one"},
		{"media.metadata.authorName", true, "book_two"},
		{"media.metadata.authorNameLF", true, "book_two"},
		{"media.metadata.publishedYear", false, "book_two"},
		{"addedAt", false, "book_two"},
		{"birthtimeMs", false, "book_two"},
		{"mtimeMs", false, "book_three"},
		{"media.duration", false, "book_two"},
		{"media.numTracks", false, "book_two"},
		{"sequence", false, "book_three"},
		{"random", false, "book_one"},
	} {
		page, err = store.ListBooks(ctx, BookListOptions{SortBy: test.sortBy, SortDesc: test.desc, Limit: 1})
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != test.want || page.Next != "" {
			t.Fatalf("sort=%q desc=%t page=%+v err=%v", test.sortBy, test.desc, page, err)
		}
	}
	page, err = store.ListBooks(ctx, BookListOptions{SortBy: "media.metadata.authorName", Offset: 1, Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "book_three" || page.Next != "" {
		t.Fatalf("offset page=%+v err=%v", page, err)
	}
	for _, test := range []struct {
		options BookListOptions
		want    int
	}{
		{BookListOptions{Root: "/library"}, 3},
		{BookListOptions{Query: "journey"}, 1},
		{BookListOptions{Author: "Ada"}, 2},
		{BookListOptions{Series: "North"}, 2},
	} {
		count, err := store.CountBooks(ctx, test.options)
		if err != nil || count != test.want {
			t.Fatalf("count options=%+v got=%d err=%v", test.options, count, err)
		}
	}
	authors, err := store.ListAuthors(context.Background(), AuthorListOptions{Limit: 10})
	if err != nil || len(authors.Items) != 2 || authors.Items[0].Name != "Ada" || authors.Items[0].BookCount != 2 {
		t.Fatalf("authors=%+v err=%v", authors, err)
	}
	series, err := store.ListSeries(context.Background(), SeriesListOptions{Limit: 10})
	if err != nil || len(series.Items) != 1 || series.Items[0].Name != "North" || series.Items[0].BookCount != 2 || series.Items[0].CoverBookID != "book_two" {
		t.Fatalf("series=%+v err=%v", series, err)
	}
	stats, err := store.LibraryStats(context.Background())
	if err != nil || stats.BookCount != 3 || stats.AuthorCount != 2 || stats.SeriesCount != 1 || stats.GenreCount != 2 {
		t.Fatalf("stats=%+v err=%v", stats, err)
	}
}

func TestListScanRunsPageFiltersCountsAndOffsets(t *testing.T) {
	store := openTestStore(t)
	rootA := filepath.Join(t.TempDir(), "root-a")
	rootB := filepath.Join(t.TempDir(), "root-b")
	for index, root := range []string{rootA, rootA, rootA, rootA, rootA, rootB, rootB} {
		id := fmt.Sprintf("run_a_%d", index+1)
		if index >= 5 {
			id = fmt.Sprintf("run_b_%d", index-4)
		}
		_, err := store.db.Exec(`
			INSERT INTO scan_runs (id, root_path, status, started_at)
			VALUES (?, ?, 'completed', ?)
		`, id, root, fmt.Sprintf("2026-01-01T00:00:%02dZ", index+1))
		if err != nil {
			t.Fatal(err)
		}
	}

	first, err := store.ListScanRunsPage(context.Background(), rootA, 2, 0)
	if err != nil || first.Total != 5 || first.Page != 1 || first.PageSize != 2 || len(first.Items) != 2 {
		t.Fatalf("first page=%+v err=%v", first, err)
	}
	second, err := store.ListScanRunsPage(context.Background(), rootA, 2, 2)
	if err != nil || second.Total != 5 || second.Page != 2 || second.PageSize != 2 || len(second.Items) != 2 {
		t.Fatalf("second page=%+v err=%v", second, err)
	}
	seen := map[string]bool{}
	for _, run := range first.Items {
		seen[run.ID] = true
	}
	for _, run := range second.Items {
		if seen[run.ID] || run.RootPath != rootA {
			t.Fatalf("second page repeated or unfiltered run: %+v", run)
		}
	}
	legacy, err := store.ListScanRuns(context.Background(), rootA, 1)
	if err != nil || len(legacy) != 1 || legacy[0].ID != first.Items[0].ID {
		t.Fatalf("legacy first page=%+v err=%v", legacy, err)
	}
}

func TestClearScanRunsKeepsRunningAndFiltersRoot(t *testing.T) {
	store := openTestStore(t)
	rootA := filepath.Join(t.TempDir(), "root-a")
	rootB := filepath.Join(t.TempDir(), "root-b")
	rows := []struct {
		id, root, status string
	}{
		{"completed-a", rootA, "completed"},
		{"failed-a", rootA, "failed"},
		{"running-a", rootA, scanStatusRunning},
		{"completed-b", rootB, "completed"},
	}
	for _, row := range rows {
		if _, err := store.db.Exec(`INSERT INTO scan_runs (id, root_path, status, started_at) VALUES (?, ?, ?, ?)`, row.id, row.root, row.status, row.id); err != nil {
			t.Fatal(err)
		}
	}

	deleted, err := store.ClearScanRuns(context.Background(), rootA)
	if err != nil || deleted != 2 {
		t.Fatalf("deleted=%d err=%v", deleted, err)
	}
	page, err := store.ListScanRunsPage(context.Background(), "", 10, 0)
	if err != nil || page.Total != 2 {
		t.Fatalf("remaining page=%+v err=%v", page, err)
	}
	if page.Items[0].ID != "running-a" || page.Items[1].ID != "completed-b" {
		t.Fatalf("remaining runs=%+v", page.Items)
	}
}

func TestRecentProgressUsesIndex(t *testing.T) {
	store := openTestStore(t)
	rows, err := store.db.Query(`
		EXPLAIN QUERY PLAN
		SELECT p.book_id
		FROM progress p
		JOIN books b ON b.id = p.book_id AND b.deleted_at = ''
		WHERE p.user_id = ? AND p.completed = 0 AND p.position_ms > 0
		ORDER BY p.updated_at DESC, p.book_id
		LIMIT ?
	`, "user-a", 10)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	detail := strings.Join(plan, "\n")
	if !strings.Contains(detail, "idx_progress_recent") || !strings.Contains(strings.ToUpper(detail), "SEARCH") {
		t.Fatalf("recent progress query did not use idx_progress_recent:\n%s", detail)
	}
}

func TestOpenMigratesExistingBookTable(t *testing.T) {
	dir := t.TempDir()
	db, err := core.OpenSQLiteDB(filepath.Join(dir, DatabaseName), core.SQLiteBusyLongMS)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE books (
			id TEXT PRIMARY KEY, root_path TEXT NOT NULL, path TEXT NOT NULL, rel_path TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL, sort_key TEXT GENERATED ALWAYS AS (lower(title) || char(0) || id) STORED,
			author TEXT NOT NULL DEFAULT '', narrator TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '',
			cover_path TEXT NOT NULL DEFAULT '', year INTEGER NOT NULL DEFAULT 0, track_count INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0, last_seen_run_id TEXT NOT NULL DEFAULT '', deleted_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL, updated_at TEXT NOT NULL, UNIQUE(root_path, path)
		)
	`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	for _, name := range []string{"subtitle", "series", "series_index", "publisher", "published_year", "language", "isbn", "asin", "genres"} {
		var count int
		if err := store.db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('books') WHERE name = ?", name).Scan(&count); err != nil || count != 1 {
			t.Fatalf("migration column %s count=%d err=%v", name, count, err)
		}
	}
}

func insertCatalogBook(t *testing.T, store *Store, id, title, subtitle, author, series string, seriesIndex float64, genres []string) {
	t.Helper()
	root, err := absolutePath("/library")
	if err != nil {
		t.Fatal(err)
	}
	genresJSON := "[]"
	if len(genres) > 0 {
		genresJSON = `["` + genres[0] + `"`
		for _, genre := range genres[1:] {
			genresJSON += `,"` + genre + `"`
		}
		genresJSON += `]`
	}
	_, err = store.db.Exec(`
		INSERT INTO books (id, root_path, path, rel_path, title, subtitle, author, series, series_index, genres,
			last_seen_run_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'seed', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')
	`, id, root, filepath.Join(root, id), id, title, subtitle, author, series, seriesIndex, genresJSON)
	if err != nil {
		t.Fatal(err)
	}
}
