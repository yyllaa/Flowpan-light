package audiobook

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestListRecentProgressWithBooksIsBoundedAndOrdered(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	root := t.TempDir()
	base := time.Date(2026, 7, 18, 12, 0, 0, 0, time.UTC)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for index := 0; index < MaxPageSize+4; index++ {
		id := fmt.Sprintf("book_%03d", index)
		updatedAt := base.Add(time.Duration(index) * time.Second).Format(time.RFC3339Nano)
		deletedAt := ""
		completed := false
		position := int64(index + 1)
		switch index {
		case MaxPageSize + 3:
			deletedAt = updatedAt
		case MaxPageSize + 2:
			completed = true
		case MaxPageSize + 1:
			position = 0
		}
		genres := "[]"
		if index == MaxPageSize {
			genres = `["History"]`
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO books(id, root_path, path, rel_path, title, author, genres, duration_ms, deleted_at, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, 'Author', ?, 10000, ?, ?, ?)
		`, id, root, filepath.Join(root, id), id, "Title "+id, genres, deletedAt, updatedAt, updatedAt); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO progress(user_id, book_id, position_ms, duration_ms, completed, updated_at)
			VALUES('user-a', ?, ?, 10000, ?, ?)
		`, id, position, completed, updatedAt); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	items, err := store.ListRecentProgressWithBooks(ctx, "user-a", MaxPageSize+100)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != MaxPageSize {
		t.Fatalf("item count=%d want %d", len(items), MaxPageSize)
	}
	if items[0].Progress.BookID != "book_200" || items[0].Book.ID != "book_200" || items[len(items)-1].Book.ID != "book_001" {
		t.Fatalf("unexpected order: first=%+v last=%+v", items[0], items[len(items)-1])
	}
	if items[0].Book.Title != "Title book_200" || len(items[0].Book.Genres) != 1 || items[0].Book.Genres[0] != "History" {
		t.Fatalf("joined book=%+v", items[0].Book)
	}

	limited, err := store.ListRecentProgressWithBooks(ctx, "user-a", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 2 || limited[0].Book.ID != "book_200" || limited[1].Book.ID != "book_199" {
		t.Fatalf("limited items=%+v", limited)
	}
	firstPage, err := store.ListRecentProgressWithBooksPage(ctx, "user-a", RecentProgressListOptions{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	secondPage, err := store.ListRecentProgressWithBooksPage(ctx, "user-a", RecentProgressListOptions{Limit: 2, Offset: 2})
	if err != nil {
		t.Fatal(err)
	}
	if firstPage.Total != 201 || secondPage.Total != 201 || len(secondPage.Items) != 2 {
		t.Fatalf("page totals: first=%+v second=%+v", firstPage, secondPage)
	}
	if firstPage.Items[0].Book.ID == secondPage.Items[0].Book.ID || secondPage.Items[0].Book.ID != "book_198" {
		t.Fatalf("second page did not advance: first=%+v second=%+v", firstPage.Items, secondPage.Items)
	}

	filtered, err := store.ListRecentProgressWithBooksPage(ctx, "user-a", RecentProgressListOptions{Query: "TITLE BOOK_200", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].Book.ID != "book_200" {
		t.Fatalf("filtered page=%+v", filtered)
	}
	missing, err := store.ListRecentProgressWithBooksPage(ctx, "user-a", RecentProgressListOptions{Query: "no such audiobook", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if missing.Total != 0 || missing.Items == nil || len(missing.Items) != 0 {
		t.Fatalf("missing page=%+v", missing)
	}

	rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+recentProgressWithBooksQuery, "user-a", 10, 0)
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
	if !strings.Contains(detail, "idx_progress_continue") {
		t.Fatalf("joined recent progress query did not use idx_progress_continue:\n%s", detail)
	}
}

func TestTrackOffsetsUsesBookOrder(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	root := t.TempDir()
	now := "2026-07-18T12:00:00Z"
	if _, err := store.db.ExecContext(ctx, `
		INSERT INTO books(id, root_path, path, title, created_at, updated_at)
		VALUES('book-offsets', ?, ?, 'Offsets', ?, ?)
	`, root, filepath.Join(root, "Offsets"), now, now); err != nil {
		t.Fatal(err)
	}
	for _, track := range []struct {
		id, filename string
		disc, number int
		duration     int64
	}{
		{id: "track-2", filename: "02.m4b", number: 2, duration: 3000},
		{id: "track-1", filename: "01.m4b", number: 1, duration: 2000},
		{id: "track-3", filename: "03.m4b", number: 3, duration: 4000},
	} {
		if _, err := store.db.ExecContext(ctx, `
			INSERT INTO tracks(id, book_id, root_path, path, rel_path, filename, title, disc_number,
				track_number, duration_ms, size, mod_time_ns, fingerprint, created_at, updated_at)
			VALUES(?, 'book-offsets', ?, ?, ?, ?, ?, ?, ?, ?, 1, 1, ?, ?, ?)
		`, track.id, root, filepath.Join(root, track.filename), track.filename, track.filename,
			track.filename, track.disc, track.number, track.duration, track.id, now, now); err != nil {
			t.Fatal(err)
		}
	}
	offsets, err := store.TrackOffsets(ctx, []string{"book-offsets", "book-offsets"})
	if err != nil {
		t.Fatal(err)
	}
	got := offsets["book-offsets"]
	if got["track-1"].OffsetMS != 0 || got["track-2"].OffsetMS != 2000 || got["track-3"].OffsetMS != 5000 {
		t.Fatalf("unexpected offsets: %+v", got)
	}
	if got["track-2"].DurationMS != 3000 {
		t.Fatalf("unexpected duration: %+v", got["track-2"])
	}
	if got["track-3"].Index != 2 {
		t.Fatalf("unexpected index: %+v", got["track-3"])
	}
}
