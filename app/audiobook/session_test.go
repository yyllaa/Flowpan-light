package audiobook

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLargeBookTrackLookupAndOffsetStayIndexed(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	const bookID = "book_8000"
	if _, err := store.db.Exec(`
		INSERT INTO books(id, root_path, path, rel_path, title, track_count, last_seen_run_id, created_at, updated_at)
		VALUES(?, '/library', '/library/book-8000', 'book-8000', 'Large Book', 8000, 'seed',
			'2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')
	`, bookID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`
		WITH RECURSIVE numbers(value) AS (
			SELECT 1 UNION ALL SELECT value + 1 FROM numbers WHERE value < 8000
		)
		INSERT INTO tracks(id, book_id, root_path, path, rel_path, filename, title, track_number,
			duration_ms, size, mod_time_ns, fingerprint, last_seen_run_id, created_at, updated_at)
		SELECT printf('track_%04d', value), ?, '/library', printf('/library/book-8000/%04d.mp3', value),
			printf('%04d.mp3', value), printf('%04d.mp3', value), printf('Track %04d', value), value,
			1000, 1, value, printf('fingerprint_%04d', value), 'seed',
			'2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'
		FROM numbers
	`, bookID); err != nil {
		t.Fatal(err)
	}
	track, err := store.TrackAt(ctx, bookID, 8000)
	if err != nil || track.ID != "track_8000" {
		t.Fatalf("track=%+v err=%v", track, err)
	}
	offset, found, err := store.TrackOffset(ctx, bookID, track.ID)
	if err != nil || !found || offset.OffsetMS != 7_999_000 || offset.DurationMS != 1000 || offset.Index != 7999 {
		t.Fatalf("offset=%+v found=%v err=%v", offset, found, err)
	}
	page, err := store.ListTracks(ctx, bookID, TrackListOptions{Offset: 7800, Limit: 200})
	if err != nil || len(page.Items) != 200 || page.Items[0].ID != "track_7801" || page.Items[199].ID != "track_8000" {
		t.Fatalf("offset page first=%+v count=%d err=%v", page.Items[0], len(page.Items), err)
	}
}

func TestSessionLifecycleOwnershipAndPublicRevocation(t *testing.T) {
	store := openTestStore(t)
	book, tracks := seedPlaybackBook(t, store, 1000, 2000)
	ctx := context.Background()
	now := time.Date(2026, 7, 17, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }

	session, err := store.CreateSession(ctx, Session{
		UserID: "user-a", BookID: book.ID, PositionMS: 250, Client: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if session.TrackID != tracks[0].ID {
		t.Fatalf("track=%q", session.TrackID)
	}
	if _, err := store.GetPublicSession(ctx, session.ID); err != nil {
		t.Fatalf("public session unavailable: %v", err)
	}
	if _, err := store.GetSession(ctx, session.ID, "user-b"); !errors.Is(err, ErrSessionForbidden) {
		t.Fatalf("cross-user error=%v", err)
	}
	if _, err := store.GetSession(ctx, session.ID, ""); !errors.Is(err, ErrSessionForbidden) {
		t.Fatalf("missing-user error=%v", err)
	}

	now = now.Add(time.Minute)
	session, err = store.SyncSession(ctx, session.ID, "user-a", SessionSync{
		PositionMS: 1500, DurationMS: 3000, UpdatedAt: now.Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatal(err)
	}
	if session.TrackID != tracks[1].ID || session.PositionMS != 1500 {
		t.Fatalf("synced session=%+v", session)
	}

	now = now.Add(time.Minute)
	closed, err := store.CloseSession(ctx, session.ID, "user-a", &SessionSync{
		PositionMS: 2500, DurationMS: 3000, UpdatedAt: now.Format(time.RFC3339Nano),
	})
	if err != nil || closed.PositionMS != 2500 {
		t.Fatalf("closed=%+v err=%v", closed, err)
	}
	if _, err := store.GetPublicSession(ctx, session.ID); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("closed public session error=%v", err)
	}
	progress, found, err := store.GetProgress(ctx, "user-a", book.ID)
	if err != nil || !found || progress.PositionMS != 2500 || progress.TrackID != tracks[1].ID {
		t.Fatalf("progress=%+v found=%v err=%v", progress, found, err)
	}
}

func TestOfflineSessionCannotRollProgressBack(t *testing.T) {
	store := openTestStore(t)
	book, _ := seedPlaybackBook(t, store, 3000)
	ctx := context.Background()

	_, applied, err := store.UpsertProgress(ctx, Progress{
		UserID: "user-a", BookID: book.ID, PositionMS: 2000, DurationMS: 3000,
		UpdatedAt: "2026-07-17T12:00:10Z",
	})
	if err != nil || !applied {
		t.Fatalf("seed applied=%v err=%v", applied, err)
	}
	result, err := store.SyncOfflineSession(ctx, "user-a", OfflineSession{
		ID: "offline-1", UserID: "user-a", BookID: book.ID,
		PositionMS: 500, DurationMS: 3000, UpdatedAt: "2026-07-17T12:00:05Z",
	})
	if err != nil || !result.Success || result.ProgressSynced {
		t.Fatalf("stale result=%+v err=%v", result, err)
	}
	progress, _, err := store.GetProgress(ctx, "user-a", book.ID)
	if err != nil || progress.PositionMS != 2000 {
		t.Fatalf("stale offline rollback: %+v err=%v", progress, err)
	}

	result, err = store.SyncOfflineSession(ctx, "user-a", OfflineSession{
		ID: "offline-2", UserID: "user-a", BookID: book.ID,
		PositionMS: 2500, DurationMS: 3000, UpdatedAt: "2026-07-17T12:00:15Z",
	})
	if err != nil || !result.ProgressSynced {
		t.Fatalf("new result=%+v err=%v", result, err)
	}
	progress, _, _ = store.GetProgress(ctx, "user-a", book.ID)
	if progress.PositionMS != 2500 {
		t.Fatalf("new offline progress=%+v", progress)
	}
	_, err = store.SyncOfflineSession(ctx, "user-b", OfflineSession{
		ID: "offline-2", UserID: "user-b", BookID: book.ID,
		PositionMS: 2900, DurationMS: 3000, UpdatedAt: "2026-07-17T12:00:20Z",
	})
	if !errors.Is(err, ErrSessionForbidden) {
		t.Fatalf("cross-user offline error=%v", err)
	}
}

func TestOpenTrackFileRejectsEscapedDatabasePath(t *testing.T) {
	store := openTestStore(t)
	book, tracks := seedPlaybackBook(t, store, 1000)
	ctx := context.Background()
	track, file, err := store.OpenTrackAt(ctx, book.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if track.ID != tracks[0].ID {
		t.Fatalf("track=%q", track.ID)
	}
	data := make([]byte, 5)
	if _, err := file.Read(data); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	_ = file.Close()

	escaped := filepath.Join(t.TempDir(), "escaped.m4b")
	if err := os.WriteFile(escaped, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(escaped)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`
		INSERT INTO tracks(id, book_id, root_path, path, rel_path, filename, title, track_number,
			duration_ms, size, mod_time_ns, fingerprint, last_seen_run_id, created_at, updated_at)
		VALUES('track_escape', ?, ?, ?, 'escaped.m4b', 'escaped.m4b', 'Escaped', 2,
			1000, ?, ?, 'escape', 'seed', '2026-07-17T12:00:00Z', '2026-07-17T12:00:00Z')
	`, book.ID, book.RootPath, escaped, info.Size(), info.ModTime().UnixNano()); err != nil {
		t.Fatal(err)
	}
	_, file, err = store.OpenTrackFile(ctx, book.ID, "track_escape")
	if file != nil {
		_ = file.Close()
	}
	if !errors.Is(err, ErrUnsafeMediaPath) {
		t.Fatalf("escaped path error=%v", err)
	}
}
