package audiobook

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProgressRejectsStaleUpdate(t *testing.T) {
	store := openTestStore(t)
	book, tracks := seedPlaybackBook(t, store, 1000, 2000)
	ctx := context.Background()

	newer := Progress{
		UserID: "user-a", BookID: book.ID, PositionMS: 1500, DurationMS: 3000,
		UpdatedAt: "2026-07-17T12:00:02Z",
	}
	stored, applied, err := store.UpsertProgress(ctx, newer)
	if err != nil || !applied {
		t.Fatalf("newer progress applied=%v err=%v", applied, err)
	}
	if stored.TrackID != tracks[1].ID {
		t.Fatalf("track=%q want %q", stored.TrackID, tracks[1].ID)
	}

	stale := newer
	stale.PositionMS = 500
	stale.UpdatedAt = "2026-07-17T12:00:01Z"
	stored, applied, err = store.UpsertProgress(ctx, stale)
	if err != nil || applied {
		t.Fatalf("stale progress applied=%v err=%v", applied, err)
	}
	if stored.PositionMS != 1500 || stored.TrackID != tracks[1].ID {
		t.Fatalf("stale update replaced progress: %+v", stored)
	}

	automatic := newer
	automatic.PositionMS = 2500
	automatic.UpdatedAt = ""
	store.now = func() time.Time { return time.Date(2026, 7, 17, 12, 0, 1, 0, time.UTC) }
	stored, applied, err = store.UpsertProgress(ctx, automatic)
	if err != nil || !applied || stored.PositionMS != 2500 || stored.UpdatedAt != "2026-07-17T12:00:02.000000001Z" {
		t.Fatalf("automatic progress=%+v applied=%v err=%v", stored, applied, err)
	}
}

func TestTrackIDAtPositionPreservesTrackBoundaries(t *testing.T) {
	store := openTestStore(t)
	book, tracks := seedPlaybackBook(t, store, 0, 1000, 0, 2000)
	ctx := context.Background()
	boundaries, err := store.TrackBoundaries(ctx, book.ID)
	if err != nil || len(boundaries) != len(tracks) {
		t.Fatalf("boundaries=%+v err=%v", boundaries, err)
	}
	wantEnds := []int64{0, 1000, 1000, 3000}
	for index, boundary := range boundaries {
		if boundary.ID != tracks[index].ID || boundary.EndMS != wantEnds[index] {
			t.Fatalf("boundary %d=%+v wantID=%q wantEnd=%d", index, boundary, tracks[index].ID, wantEnds[index])
		}
	}

	for _, test := range []struct {
		position int64
		want     string
	}{
		{position: 0, want: tracks[1].ID},
		{position: 999, want: tracks[1].ID},
		{position: 1000, want: tracks[3].ID},
		{position: 2999, want: tracks[3].ID},
		{position: 3000, want: tracks[3].ID},
	} {
		got, err := trackIDAtPosition(ctx, store.db, book.ID, test.position)
		if err != nil || got != test.want {
			t.Fatalf("position=%d track=%q want=%q err=%v", test.position, got, test.want, err)
		}
	}
}

func TestTrackIDAtPositionFallsBackForZeroDurationTracks(t *testing.T) {
	store := openTestStore(t)
	book, tracks := seedPlaybackBook(t, store, 0, 0)
	ctx := context.Background()

	first, err := trackIDAtPosition(ctx, store.db, book.ID, 0)
	if err != nil || first != tracks[0].ID {
		t.Fatalf("zero position track=%q want=%q err=%v", first, tracks[0].ID, err)
	}
	last, err := trackIDAtPosition(ctx, store.db, book.ID, 1)
	if err != nil || last != tracks[1].ID {
		t.Fatalf("past-end track=%q want=%q err=%v", last, tracks[1].ID, err)
	}
}

func TestHiddenProgressKeepsResumePointAndLeavesRecentList(t *testing.T) {
	store := openTestStore(t)
	book, _ := seedPlaybackBook(t, store, 1000, 2000)
	ctx := context.Background()
	progress := Progress{
		UserID: "user-a", BookID: book.ID, PositionMS: 1500, DurationMS: 3000,
		HideFromContinueListening: true, UpdatedAt: "2026-07-17T12:00:02Z",
	}
	stored, applied, err := store.UpsertProgress(ctx, progress)
	if err != nil || !applied || !stored.HideFromContinueListening || stored.PositionMS != 1500 {
		t.Fatalf("hidden progress=%+v applied=%v err=%v", stored, applied, err)
	}
	recent, err := store.ListRecentProgress(ctx, "user-a", 10)
	if err != nil || len(recent) != 0 {
		t.Fatalf("hidden recent=%+v err=%v", recent, err)
	}
	loaded, found, err := store.GetProgress(ctx, "user-a", book.ID)
	if err != nil || !found || !loaded.HideFromContinueListening || loaded.PositionMS != 1500 {
		t.Fatalf("loaded=%+v found=%v err=%v", loaded, found, err)
	}
}

func TestBookmarkCRUDIsUserScoped(t *testing.T) {
	store := openTestStore(t)
	book, _ := seedPlaybackBook(t, store, 3000)
	ctx := context.Background()
	fixed := time.Date(2026, 7, 17, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return fixed }

	first, err := store.CreateBookmark(ctx, "user-a", book.ID, 1250, "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CreateBookmark(ctx, "user-b", book.ID, 1250, "other user")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID {
		t.Fatal("bookmark IDs were reused across users")
	}

	fixed = fixed.Add(time.Second)
	updated, found, err := store.UpdateBookmark(ctx, "user-a", book.ID, 1250, "updated")
	if err != nil || !found || updated.Note != "updated" {
		t.Fatalf("updated=%+v found=%v err=%v", updated, found, err)
	}
	other, found, err := store.GetBookmark(ctx, "user-b", book.ID, 1250)
	if err != nil || !found || other.Note != "other user" {
		t.Fatalf("other=%+v found=%v err=%v", other, found, err)
	}
	deleted, err := store.DeleteBookmark(ctx, "user-a", book.ID, 1250)
	if err != nil || !deleted {
		t.Fatalf("deleted=%v err=%v", deleted, err)
	}
	items, err := store.ListBookmarks(ctx, "user-a", book.ID)
	if err != nil || len(items) != 0 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
}

func TestUserStateListsAreBounded(t *testing.T) {
	store := openTestStore(t)
	book, _ := seedPlaybackBook(t, store, int64(MaxPageSize+1))
	ctx := context.Background()
	base := time.Date(2026, 7, 17, 12, 0, 0, 0, time.UTC)

	for index := 0; index <= MaxPageSize; index++ {
		updatedAt := base.Add(time.Duration(index) * time.Second).Format(time.RFC3339Nano)
		if _, err := store.db.Exec(`
			INSERT INTO progress(user_id, book_id, position_ms, duration_ms, updated_at)
			VALUES('user-a', ?, ?, ?, ?)
		`, fmt.Sprintf("book_%03d", index), index, MaxPageSize+1, updatedAt); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.Exec(`
			INSERT INTO bookmarks(id, user_id, book_id, position_ms, note, created_at, updated_at)
			VALUES(?, 'user-a', ?, ?, '', ?, ?)
		`, fmt.Sprintf("bookmark_%03d", index), book.ID, index, updatedAt, updatedAt); err != nil {
			t.Fatal(err)
		}
	}

	progress, err := store.ListProgress(ctx, "user-a")
	if err != nil || len(progress) != MaxPageSize {
		t.Fatalf("progress count=%d err=%v", len(progress), err)
	}
	bookmarks, err := store.ListUserBookmarks(ctx, "user-a", MaxPageSize+100)
	if err != nil || len(bookmarks) != MaxPageSize {
		t.Fatalf("user bookmarks count=%d err=%v", len(bookmarks), err)
	}
	if bookmarks[0].PositionMS != MaxPageSize {
		t.Fatalf("first bookmark position=%d want %d", bookmarks[0].PositionMS, MaxPageSize)
	}
	bookBookmarks, err := store.ListBookmarks(ctx, "user-a", book.ID)
	if err != nil || len(bookBookmarks) != MaxPageSize {
		t.Fatalf("book bookmarks count=%d err=%v", len(bookBookmarks), err)
	}
}

func seedPlaybackBook(t *testing.T, store *Store, durations ...int64) (Book, []Track) {
	t.Helper()
	root := t.TempDir()
	bookDir := filepath.Join(root, "Book")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := "2026-07-17T12:00:00Z"
	book := Book{
		ID: "book_test", RootPath: root, Path: bookDir, RelPath: "Book", Title: "Test Book",
		TrackCount: len(durations), CreatedAt: now, UpdatedAt: now,
	}
	for _, duration := range durations {
		book.DurationMS += duration
	}
	if _, err := store.db.Exec(`
		INSERT INTO books(id, root_path, path, rel_path, title, track_count, duration_ms, last_seen_run_id, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, 'seed', ?, ?)
	`, book.ID, book.RootPath, book.Path, book.RelPath, book.Title, book.TrackCount, book.DurationMS, now, now); err != nil {
		t.Fatal(err)
	}
	tracks := make([]Track, 0, len(durations))
	for index, duration := range durations {
		filename := fmt.Sprintf("%02d.m4b", index+1)
		path := filepath.Join(bookDir, filename)
		contents := []byte(fmt.Sprintf("track-%d-contents", index+1))
		if err := os.WriteFile(path, contents, 0o644); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		track := Track{
			ID: fmt.Sprintf("track_%d", index+1), BookID: book.ID, RootPath: root,
			Path: path, RelPath: filepath.Join("Book", filename), Filename: filename,
			Title: fmt.Sprintf("Track %d", index+1), TrackNumber: index + 1,
			DurationMS: duration, Codec: "aac", Size: info.Size(), ModTimeNS: info.ModTime().UnixNano(),
			Fingerprint: fmt.Sprintf("fingerprint-%d", index+1), CreatedAt: now, UpdatedAt: now,
		}
		if _, err := store.db.Exec(`
			INSERT INTO tracks(id, book_id, root_path, path, rel_path, filename, title, track_number,
				duration_ms, codec, size, mod_time_ns, fingerprint, last_seen_run_id, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'seed', ?, ?)
		`, track.ID, track.BookID, track.RootPath, track.Path, track.RelPath, track.Filename, track.Title,
			track.TrackNumber, track.DurationMS, track.Codec, track.Size, track.ModTimeNS, track.Fingerprint, now, now); err != nil {
			t.Fatal(err)
		}
		tracks = append(tracks, track)
	}
	return book, tracks
}
