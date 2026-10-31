package audiobook

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestSidecarMetadataWinsOnRescan(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	bookDir := filepath.Join(root, "Book")
	audioPath := filepath.Join(bookDir, "01.m4b")
	writeTestFile(t, audioPath, "initial audio")
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	books, err := store.ListBooks(context.Background(), BookListOptions{Limit: 10})
	if err != nil || len(books.Items) != 1 {
		t.Fatalf("books=%+v err=%v", books.Items, err)
	}
	book := books.Items[0]
	tags := []string{"手工", "fiction"}
	title := "人工书名"
	author := "人工作者"
	year := 2024
	explicit := true
	abridged := true
	updated, found, err := store.UpdateBookMetadata(context.Background(), book.ID, BookMetadataPatch{
		Title: &title, Author: &author, Tags: &tags, Year: &year, Explicit: &explicit, Abridged: &abridged,
	})
	if err != nil || !found {
		t.Fatalf("updated=%+v found=%v err=%v", updated, found, err)
	}
	if updated.Title != title || updated.Author != author || !updated.Explicit || !updated.Abridged {
		t.Fatalf("unexpected updated book: %+v", updated)
	}

	// Change the sidecar after the DB update so the next scan must read it.
	metadataPath := filepath.Join(bookDir, bookMetadataFilename)
	raw, err := os.ReadFile(metadataPath)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	document["title"] = "侧车书名"
	raw, err = json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metadataPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	store.probe = func(context.Context, string, string) (fileMetadata, error) {
		return fileMetadata{Album: "内嵌书名", Artist: "内嵌作者", Year: 2020}, nil
	}
	writeTestFile(t, audioPath, "changed audio with a different size")
	if _, err := store.Scan(context.Background(), root, ScanOptions{FFprobePath: "test-ffprobe"}); err != nil {
		t.Fatal(err)
	}
	rescanned, found, err := store.GetBook(context.Background(), book.ID)
	if err != nil || !found {
		t.Fatalf("rescanned=%+v found=%v err=%v", rescanned, found, err)
	}
	if rescanned.Title != "侧车书名" || rescanned.Author != author || rescanned.Year != year ||
		!rescanned.Explicit || !rescanned.Abridged || len(rescanned.Tags) != 2 {
		t.Fatalf("sidecar values were not preserved: %+v", rescanned)
	}
}

func TestReadBookMetadataAcceptsSeriesArray(t *testing.T) {
	root := t.TempDir()
	bookDir := filepath.Join(root, "Book")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"title":"盗墓笔记","series":[{"name":"盗墓笔记 #9"}],"chapters":[]}`)
	if err := os.WriteFile(filepath.Join(bookDir, bookMetadataFilename), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	metadata, found, err := readBookMetadataFile(bookDir)
	if err != nil || !found || metadata.Series == nil || *metadata.Series != "盗墓笔记" || metadata.SeriesIndex == nil || *metadata.SeriesIndex != 9 {
		t.Fatalf("metadata=%+v found=%v err=%v", metadata, found, err)
	}
}

func TestApplyBookMetadataPatchResetsSeriesIndex(t *testing.T) {
	book := Book{Title: "测试书籍", Series: "旧系列", SeriesIndex: 7}
	series := "新系列 #3"
	if err := applyBookMetadataPatch(&book, BookMetadataPatch{Series: &series}); err != nil {
		t.Fatal(err)
	}
	if book.Series != "新系列" || book.SeriesIndex != 3 {
		t.Fatalf("book=%+v", book)
	}

	empty := ""
	index := 9.0
	if err := applyBookMetadataPatch(&book, BookMetadataPatch{Series: &empty, SeriesIndex: &index}); err != nil {
		t.Fatal(err)
	}
	if book.Series != "" || book.SeriesIndex != 0 {
		t.Fatalf("cleared book=%+v", book)
	}
}

func TestApplyBookMetadataPatchPreservesFractionalSeriesIndex(t *testing.T) {
	book := Book{Title: "测试书籍", Series: "系列", SeriesIndex: 2.5}
	title := "更新标题"
	if err := applyBookMetadataPatch(&book, BookMetadataPatch{Title: &title}); err != nil {
		t.Fatalf("apply metadata patch: %v", err)
	}
	if book.SeriesIndex != 2.5 {
		t.Fatalf("fractional series index was changed: %v", book.SeriesIndex)
	}
}

func TestNormalizeChapterMetadataSkipsAudiobookshelfTimeline(t *testing.T) {
	root := t.TempDir()
	chapters := []chapterMetadata{
		{Title: stringPointerForTest("第一章")},
		{RelPath: "01.mp3", Title: stringPointerForTest("音频章节")},
	}
	normalized, err := normalizeChapterMetadata(root, chapters)
	if err != nil {
		t.Fatal(err)
	}
	if len(normalized) != 1 || normalized[0].RelPath != "01.mp3" {
		t.Fatalf("normalized=%+v", normalized)
	}
}

func stringPointerForTest(value string) *string {
	return &value
}

func TestSidecarMetadataWriteIsAtomic(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	bookDir := filepath.Join(root, "Book")
	writeTestFile(t, filepath.Join(bookDir, "01.mp3"), "audio")
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	books, err := store.ListBooks(context.Background(), BookListOptions{Limit: 10})
	if err != nil || len(books.Items) != 1 {
		t.Fatalf("books=%+v err=%v", books.Items, err)
	}
	first := "first"
	if _, _, err := store.UpdateBookMetadata(context.Background(), books.Items[0].ID, BookMetadataPatch{Title: &first}); err != nil {
		t.Fatal(err)
	}
	second := "second"
	if _, _, err := store.UpdateBookMetadata(context.Background(), books.Items[0].ID, BookMetadataPatch{Title: &second}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(bookDir, bookMetadataFilename))
	if err != nil {
		t.Fatal(err)
	}
	var metadata bookMetadataFile
	if err := json.Unmarshal(raw, &metadata); err != nil || metadata.Title == nil || *metadata.Title != second {
		t.Fatalf("metadata=%+v err=%v", metadata, err)
	}
	temporary, err := filepath.Glob(filepath.Join(bookDir, ".metadata-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(temporary) != 0 {
		t.Fatalf("temporary sidecar files left behind: %v", temporary)
	}

	notDirectory := filepath.Join(root, "not-a-directory")
	writeTestFile(t, notDirectory, "not a directory")
	err = writeBookMetadataFileAtomic(notDirectory, bookMetadataFile{})
	if err == nil || !strings.Contains(err.Error(), "not writable") || !strings.Contains(err.Error(), notDirectory) {
		t.Fatalf("unwritable sidecar error=%v", err)
	}
}

func TestUpdateBookChaptersUsesStableRelativePaths(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	bookDir := filepath.Join(root, "Book")
	firstPath := filepath.Join(bookDir, "Disc 1", "01.mp3")
	secondPath := filepath.Join(bookDir, "Disc 1", "02.mp3")
	writeTestFile(t, firstPath, "first")
	writeTestFile(t, secondPath, "second")
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	books, err := store.ListBooks(context.Background(), BookListOptions{Limit: 10})
	if err != nil || len(books.Items) != 1 {
		t.Fatalf("books=%+v err=%v", books.Items, err)
	}
	tracks, err := store.ListTracks(context.Background(), books.Items[0].ID, TrackListOptions{Limit: 10})
	if err != nil || len(tracks.Items) != 2 {
		t.Fatalf("tracks=%+v err=%v", tracks.Items, err)
	}
	firstID, secondID := tracks.Items[0].ID, tracks.Items[1].ID
	secondNumber, firstNumber := 1, 2
	if err := store.UpdateBookChapters(context.Background(), books.Items[0].ID, []ChapterUpdate{
		{TrackID: secondID, Title: "第二章", TrackNumber: &secondNumber},
		{TrackID: firstID, Title: "第一章", TrackNumber: &firstNumber},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateBookChapters(context.Background(), books.Items[0].ID, []ChapterUpdate{
		{TrackID: secondID, Title: "第二章修订"},
	}); err != nil {
		t.Fatal(err)
	}
	tracks, err = store.ListTracks(context.Background(), books.Items[0].ID, TrackListOptions{Limit: 10})
	if err != nil || len(tracks.Items) != 2 || tracks.Items[0].Title != "第二章修订" || tracks.Items[0].TrackNumber != secondNumber || tracks.Items[1].Title != "第一章" {
		t.Fatalf("chapter index not updated: %+v err=%v", tracks, err)
	}
	var metadata struct {
		Chapters []struct {
			RelPath     string `json:"rel_path"`
			Title       string `json:"title"`
			TrackNumber int    `json:"track_number"`
		} `json:"chapters"`
	}
	raw, err := os.ReadFile(filepath.Join(bookDir, bookMetadataFilename))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata.Chapters) != 2 || metadata.Chapters[0].RelPath != "Disc 1/02.mp3" ||
		metadata.Chapters[1].RelPath != "Disc 1/01.mp3" || strings.Contains(metadata.Chapters[0].RelPath, "Book") {
		t.Fatalf("unstable chapter sidecar: %+v", metadata.Chapters)
	}
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	tracks, err = store.ListTracks(context.Background(), books.Items[0].ID, TrackListOptions{Limit: 10})
	if err != nil || tracks.Items[0].Title != "第二章修订" || tracks.Items[0].TrackNumber != secondNumber || tracks.Items[1].Title != "第一章" {
		t.Fatalf("chapter values lost on rescan: %+v err=%v", tracks, err)
	}
}

func TestRenamedChapterMigratesSidecarByTrackID(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	bookDir := filepath.Join(root, "Book")
	oldPath := filepath.Join(bookDir, "01.mp3")
	newPath := filepath.Join(bookDir, "chapter-one.mp3")
	writeTestFile(t, oldPath, "same audio bytes")
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	books, err := store.ListBooks(context.Background(), BookListOptions{Limit: 10})
	if err != nil || len(books.Items) != 1 {
		t.Fatalf("books=%+v err=%v", books.Items, err)
	}
	tracks, err := store.ListTracks(context.Background(), books.Items[0].ID, TrackListOptions{Limit: 10})
	if err != nil || len(tracks.Items) != 1 {
		t.Fatalf("tracks=%+v err=%v", tracks.Items, err)
	}
	trackID := tracks.Items[0].ID
	number := 7
	if err := store.UpdateBookChapters(context.Background(), books.Items[0].ID, []ChapterUpdate{{
		TrackID: trackID, Title: "Custom Chapter", TrackNumber: &number,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	renamed, found, err := trackByPathForTest(store, root, newPath)
	if err != nil || !found || renamed.ID != trackID || renamed.Title != "Custom Chapter" || renamed.TrackNumber != number {
		t.Fatalf("renamed=%+v found=%v err=%v", renamed, found, err)
	}
	metadata, found, err := readBookMetadataFile(bookDir)
	if err != nil || !found || len(metadata.Chapters) != 1 {
		t.Fatalf("metadata=%+v found=%v err=%v", metadata, found, err)
	}
	chapter := metadata.Chapters[0]
	if chapter.TrackID != trackID || chapter.RelPath != "chapter-one.mp3" {
		t.Fatalf("sidecar chapter was not migrated: %+v", chapter)
	}
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	renamed, found, err = trackByPathForTest(store, root, newPath)
	if err != nil || !found || renamed.Title != "Custom Chapter" || renamed.TrackNumber != number {
		t.Fatalf("migrated chapter lost on second scan: %+v found=%v err=%v", renamed, found, err)
	}
}

func TestUpdateBookChaptersOnlyTouchesRequestedTracks(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	bookDir := filepath.Join(root, "Book")
	for _, name := range []string{"01.mp3", "02.mp3", "03.mp3"} {
		writeTestFile(t, filepath.Join(bookDir, name), name)
	}
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	books, err := store.ListBooks(context.Background(), BookListOptions{Limit: 10})
	if err != nil || len(books.Items) != 1 {
		t.Fatalf("books=%+v err=%v", books.Items, err)
	}
	page, err := store.ListTracks(context.Background(), books.Items[0].ID, TrackListOptions{Limit: 10})
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("tracks=%+v err=%v", page.Items, err)
	}
	before := page.Items
	target := before[1]
	updatedAt := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	store.now = func() time.Time { return updatedAt }
	number := 42
	if err := store.UpdateBookChapters(context.Background(), books.Items[0].ID, []ChapterUpdate{{
		TrackID: target.ID, Title: "Only This Chapter", TrackNumber: &number,
	}}); err != nil {
		t.Fatal(err)
	}
	for index, previous := range before {
		track, found, err := store.GetTrack(context.Background(), previous.ID)
		if err != nil || !found {
			t.Fatalf("track %d found=%v err=%v", index, found, err)
		}
		if previous.ID == target.ID {
			if track.Title != "Only This Chapter" || track.TrackNumber != number || track.UpdatedAt != updatedAt.Format(time.RFC3339Nano) {
				t.Fatalf("requested track not updated: %+v", track)
			}
			continue
		}
		if track.Title != previous.Title || track.TrackNumber != previous.TrackNumber || track.UpdatedAt != previous.UpdatedAt {
			t.Fatalf("unrequested track changed: before=%+v after=%+v", previous, track)
		}
	}
	metadata, found, err := readBookMetadataFile(bookDir)
	if err != nil || !found || len(metadata.Chapters) != 1 || metadata.Chapters[0].TrackID != target.ID {
		t.Fatalf("single-track sidecar=%+v found=%v err=%v", metadata.Chapters, found, err)
	}
}

func TestOpenMigratesBookMetadataSidecarColumns(t *testing.T) {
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
	for _, name := range []string{"tags", "explicit", "abridged"} {
		var count int
		if err := store.db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('books') WHERE name = ?", name).Scan(&count); err != nil || count != 1 {
			t.Fatalf("migration column %s count=%d err=%v", name, count, err)
		}
	}
	root, err := absolutePath(filepath.Join(dir, "library"))
	if err != nil {
		t.Fatal(err)
	}
	bookPath := filepath.Join(root, "book")
	_, err = store.db.Exec(`
		INSERT INTO books (id, root_path, path, rel_path, title, created_at, updated_at)
		VALUES ('old-book', ?, ?, 'book', 'Old book', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')
	`, root, bookPath)
	if err != nil {
		t.Fatal(err)
	}
	book, found, err := store.GetBook(context.Background(), "old-book")
	if err != nil || !found || len(book.Tags) != 0 || book.Explicit || book.Abridged {
		t.Fatalf("old book after migration=%+v found=%v err=%v", book, found, err)
	}
}
