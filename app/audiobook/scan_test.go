package audiobook

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestScanFirstIncrementalAndTrackOrder(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	bookDir := filepath.Join(root, "A Book")
	writeTestFile(t, filepath.Join(bookDir, "CD2", "01.mp3"), "disc two")
	writeTestFile(t, filepath.Join(bookDir, "CD1", "02.flac"), "disc one track two")
	writeTestFile(t, filepath.Join(bookDir, "CD1", "01.m4a"), "disc one track one")
	writeTestFile(t, filepath.Join(bookDir, "00-first.jpg"), "image")
	writeTestFile(t, filepath.Join(bookDir, "cover.PNG"), "cover")
	writeTestFile(t, filepath.Join(bookDir, "ignored.txt"), "ignored")

	run, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != scanStatusCompleted || run.AddedTracks != 3 || run.BooksSeen != 1 {
		t.Fatalf("unexpected first scan: %+v", run)
	}
	books, err := store.ListBooks(context.Background(), BookListOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(books.Items) != 1 || books.Items[0].TrackCount != 3 {
		t.Fatalf("unexpected books: %+v", books.Items)
	}
	if books.Items[0].CoverPath != filepath.Join(bookDir, "cover.PNG") {
		t.Fatalf("cover=%q", books.Items[0].CoverPath)
	}
	bookID := books.Items[0].ID
	tracks, err := store.ListTracks(context.Background(), bookID, TrackListOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"01.m4a", "02.flac", "01.mp3"}
	ids := make(map[string]string, len(want))
	for index, filename := range want {
		if tracks.Items[index].Filename != filename {
			t.Fatalf("track %d=%q want %q", index, tracks.Items[index].Filename, filename)
		}
		ids[tracks.Items[index].Path] = tracks.Items[index].ID
	}

	run, err = store.Scan(context.Background(), root, ScanOptions{SkipProbe: true})
	if err != nil {
		t.Fatal(err)
	}
	if run.UnchangedTracks != 3 || run.AddedTracks != 0 || run.UpdatedTracks != 0 || run.MissingTracks != 0 {
		t.Fatalf("unexpected incremental scan: %+v", run)
	}

	changedPath := filepath.Join(bookDir, "CD1", "02.flac")
	writeTestFile(t, changedPath, "changed content with a different size")
	run, err = store.Scan(context.Background(), root, ScanOptions{SkipProbe: true})
	if err != nil {
		t.Fatal(err)
	}
	if run.UpdatedTracks != 1 || run.UnchangedTracks != 2 {
		t.Fatalf("unexpected changed scan: %+v", run)
	}
	updated, found, err := trackByPathForTest(store, root, changedPath)
	if err != nil || !found {
		t.Fatalf("updated track found=%v err=%v", found, err)
	}
	if updated.ID != ids[changedPath] {
		t.Fatalf("same-path ID changed: %q -> %q", ids[changedPath], updated.ID)
	}
}

func TestScanWithoutMetadataOrdersChaptersNaturally(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	bookDir := filepath.Join(root, "Book")
	for _, name := range []string{"有声书 第10集.mp3", "有声书 第2集.mp3", "有声书 第1集.mp3"} {
		writeTestFile(t, filepath.Join(bookDir, name), name)
	}
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	books, err := store.ListBooks(context.Background(), BookListOptions{Limit: 10})
	if err != nil || len(books.Items) != 1 {
		t.Fatalf("books=%+v err=%v", books.Items, err)
	}
	tracks, err := store.ListTracks(context.Background(), books.Items[0].ID, TrackListOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"有声书 第1集.mp3", "有声书 第2集.mp3", "有声书 第10集.mp3"}
	if len(tracks.Items) != len(want) {
		t.Fatalf("tracks=%+v", tracks.Items)
	}
	for index, filename := range want {
		if tracks.Items[index].Filename != filename || tracks.Items[index].TrackNumber != index+1 {
			t.Fatalf("track %d=%+v want filename=%q number=%d", index, tracks.Items[index], filename, index+1)
		}
	}
}

func TestScanAcceptsAudiobookshelfMetadata(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	bookDir := filepath.Join(root, "Book")
	writeTestFile(t, filepath.Join(bookDir, "01.mp3"), "audio")
	metadata := []byte(`{
  "title": "盗墓笔记8",
  "author": "南派三叔",
  "series": [{"name": "盗墓笔记 #9"}],
  "chapters": [{"id": 0, "start": 0, "end": 30, "title": "第一章"}]
}`)
	if err := os.WriteFile(filepath.Join(bookDir, bookMetadataFilename), metadata, 0o644); err != nil {
		t.Fatal(err)
	}
	run, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != scanStatusCompleted || run.BooksSeen != 1 || run.AddedTracks != 1 {
		t.Fatalf("unexpected Audiobookshelf metadata scan: %+v", run)
	}
	books, err := store.ListBooks(context.Background(), BookListOptions{Limit: 10})
	if err != nil || len(books.Items) != 1 || books.Items[0].Series != "盗墓笔记" || books.Items[0].SeriesIndex != 9 {
		t.Fatalf("books=%+v err=%v", books.Items, err)
	}
}

func TestScanRenameKeepsPersistentIDs(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	oldPath := filepath.Join(root, "Book", "chapter-01.m4b")
	newPath := filepath.Join(root, "Book", "chapter-one.m4b")
	writeTestFile(t, oldPath, "same audiobook bytes")
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	before, found, err := trackByPathForTest(store, root, oldPath)
	if err != nil || !found {
		t.Fatalf("track found=%v err=%v", found, err)
	}
	bookBefore, found, err := store.GetBook(context.Background(), before.BookID)
	if err != nil || !found {
		t.Fatalf("book found=%v err=%v", found, err)
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		t.Fatal(err)
	}

	run, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true})
	if err != nil {
		t.Fatal(err)
	}
	if run.RenamedTracks != 1 || run.AddedTracks != 0 || run.MissingTracks != 0 {
		t.Fatalf("unexpected rename scan: %+v", run)
	}
	after, found, err := trackByPathForTest(store, root, newPath)
	if err != nil || !found {
		t.Fatalf("renamed track found=%v err=%v", found, err)
	}
	if after.ID != before.ID || after.BookID != bookBefore.ID {
		t.Fatalf("persistent IDs changed: track %q/%q book %q/%q", before.ID, after.ID, bookBefore.ID, after.BookID)
	}
}

func TestScanVolumeRenameKeepsMetadataBookAndLegacyChapter(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	bookDir := filepath.Join(root, "Book")
	oldVolume := filepath.Join(bookDir, "Disc 1")
	newVolume := filepath.Join(bookDir, "Part 1")
	oldPath := filepath.Join(oldVolume, "01.mp3")
	newPath := filepath.Join(newVolume, "01.mp3")
	writeTestFile(t, oldPath, "same volume audio bytes")
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	books, err := store.ListBooks(context.Background(), BookListOptions{Limit: 10})
	if err != nil || len(books.Items) != 1 {
		t.Fatalf("books=%+v err=%v", books.Items, err)
	}
	book := books.Items[0]
	tracks, err := store.ListTracks(context.Background(), book.ID, TrackListOptions{Limit: 10})
	if err != nil || len(tracks.Items) != 1 {
		t.Fatalf("tracks=%+v err=%v", tracks.Items, err)
	}
	trackID := tracks.Items[0].ID
	number := 9
	if err := store.UpdateBookChapters(context.Background(), book.ID, []ChapterUpdate{{
		TrackID: trackID, Title: "Legacy Custom Chapter", TrackNumber: &number,
	}}); err != nil {
		t.Fatal(err)
	}
	metadata, found, err := readBookMetadataFile(bookDir)
	if err != nil || !found || len(metadata.Chapters) != 1 {
		t.Fatalf("metadata=%+v found=%v err=%v", metadata, found, err)
	}
	metadata.Chapters[0].TrackID = ""
	if err := writeBookMetadataFileAtomic(bookDir, metadata); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(oldVolume, newVolume); err != nil {
		t.Fatal(err)
	}

	run, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true})
	if err != nil {
		t.Fatal(err)
	}
	if run.BooksSeen != 1 || run.RenamedTracks != 1 || run.AddedTracks != 0 || run.MissingTracks != 0 {
		t.Fatalf("unexpected volume rename scan: %+v", run)
	}
	afterBook, found, err := store.GetBook(context.Background(), book.ID)
	if err != nil || !found || !samePath(afterBook.Path, bookDir) {
		t.Fatalf("book=%+v found=%v err=%v", afterBook, found, err)
	}
	afterTrack, found, err := trackByPathForTest(store, root, newPath)
	if err != nil || !found || afterTrack.ID != trackID || afterTrack.BookID != book.ID ||
		afterTrack.Title != "Legacy Custom Chapter" || afterTrack.TrackNumber != number {
		t.Fatalf("track=%+v found=%v err=%v", afterTrack, found, err)
	}
	metadata, found, err = readBookMetadataFile(bookDir)
	if err != nil || !found || len(metadata.Chapters) != 1 {
		t.Fatalf("migrated metadata=%+v found=%v err=%v", metadata, found, err)
	}
	if metadata.Chapters[0].TrackID != trackID || metadata.Chapters[0].RelPath != "Part 1/01.mp3" {
		t.Fatalf("legacy chapter path was not migrated: %+v", metadata.Chapters[0])
	}
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	afterTrack, found, err = trackByPathForTest(store, root, newPath)
	if err != nil || !found || afterTrack.Title != "Legacy Custom Chapter" || afterTrack.TrackNumber != number {
		t.Fatalf("legacy chapter lost on second scan: %+v found=%v err=%v", afterTrack, found, err)
	}
}

func TestScanAmbiguousFingerprintDoesNotRename(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	first := filepath.Join(root, "Book", "01.mp3")
	second := filepath.Join(root, "Book", "02.mp3")
	third := filepath.Join(root, "Book", "03.mp3")
	writeTestFile(t, first, "duplicate audiobook bytes")
	writeTestFile(t, second, "duplicate audiobook bytes")
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, third, "duplicate audiobook bytes")

	run, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true})
	if err != nil {
		t.Fatal(err)
	}
	if run.RenamedTracks != 0 || run.AddedTracks != 1 || run.MissingTracks != 2 {
		t.Fatalf("ambiguous fingerprint must not rename: %+v", run)
	}
	track, found, err := trackByPathForTest(store, root, third)
	if err != nil || !found {
		t.Fatalf("new track found=%v err=%v", found, err)
	}
	if track.ID == "" {
		t.Fatal("new track has no persistent ID")
	}
}

func TestScanWalkFailureDoesNotMarkMissing(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	first := filepath.Join(root, "Book", "01.mp3")
	second := filepath.Join(root, "Book", "02.aac")
	writeTestFile(t, first, "first")
	writeTestFile(t, second, "second")
	if _, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	originalWalk := store.walkDir
	store.walkDir = func(root string, callback fs.WalkDirFunc) error {
		return originalWalk(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if err := callback(path, entry, walkErr); err != nil {
				return err
			}
			if path == first {
				return errors.New("injected walk failure after one audio file")
			}
			return nil
		})
	}
	run, err := store.Scan(context.Background(), root, ScanOptions{SkipProbe: true})
	if err == nil || run.Status != scanStatusFailed {
		t.Fatalf("expected failed scan, run=%+v err=%v", run, err)
	}
	books, err := store.ListBooks(context.Background(), BookListOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	tracks, err := store.ListTracks(context.Background(), books.Items[0].ID, TrackListOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks.Items) != 2 {
		t.Fatalf("failed walk removed tracks: %+v", tracks.Items)
	}
	latest, found, err := store.LatestScanRun(context.Background(), root)
	if err != nil || !found || latest.Status != scanStatusFailed {
		t.Fatalf("latest run=%+v found=%v err=%v", latest, found, err)
	}

	store.walkDir = originalWalk
	run, err = store.Scan(context.Background(), root, ScanOptions{SkipProbe: true})
	if err != nil {
		t.Fatal(err)
	}
	if run.MissingTracks != 1 {
		t.Fatalf("successful scan should mark one missing track: %+v", run)
	}
}

func TestScanProbesWithBoundedConcurrency(t *testing.T) {
	store := openTestStore(t)
	root := t.TempDir()
	for index := 1; index <= 12; index++ {
		writeTestFile(t, filepath.Join(root, "Book", fmt.Sprintf("%04d.mp3", index)), "audio")
	}
	var active atomic.Int32
	var maximum atomic.Int32
	store.probe = func(context.Context, string, string) (fileMetadata, error) {
		current := active.Add(1)
		for {
			previous := maximum.Load()
			if current <= previous || maximum.CompareAndSwap(previous, current) {
				break
			}
		}
		defer active.Add(-1)
		time.Sleep(20 * time.Millisecond)
		return fileMetadata{}, nil
	}
	var processed atomic.Int32
	var total atomic.Int32
	run, err := store.Scan(context.Background(), root, ScanOptions{
		FFprobePath: "test-ffprobe",
		Progress: func(done, count int, _ string) {
			processed.Store(int32(done))
			total.Store(int32(count))
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if run.AddedTracks != 12 || processed.Load() != 12 || total.Load() != 12 {
		t.Fatalf("run=%+v progress=%d/%d", run, processed.Load(), total.Load())
	}
	if maximum.Load() <= 1 || maximum.Load() > scanWorkerLimit {
		t.Fatalf("maximum concurrent probes = %d", maximum.Load())
	}
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func writeTestFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func trackByPathForTest(store *Store, root, path string) (Track, bool, error) {
	root, err := absolutePath(root)
	if err != nil {
		return Track{}, false, err
	}
	path, err = absolutePath(path)
	if err != nil {
		return Track{}, false, err
	}
	return lookupTrackByPath(context.Background(), store.db, root, path)
}
