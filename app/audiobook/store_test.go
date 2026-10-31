package audiobook

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestOpenCreatesDatabaseTables(t *testing.T) {
	store := openTestStore(t)
	rows, err := store.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	tables := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables[name] = true
	}
	for _, name := range []string{"books", "tracks", "scan_runs", "progress", "bookmarks", "sessions", "tokens"} {
		if !tables[name] {
			t.Fatalf("table %s was not created", name)
		}
	}
}

func TestListBooksUsesKeysetIndexAt100K(t *testing.T) {
	store := openTestStore(t)
	_, err := store.db.Exec(`
		WITH RECURSIVE numbers(value) AS (
			SELECT 1
			UNION ALL
			SELECT value + 1 FROM numbers WHERE value < 100000
		)
		INSERT INTO books (id, root_path, path, rel_path, title, last_seen_run_id, created_at, updated_at)
		SELECT printf('book_%06d', value), '/library', printf('/library/book-%06d', value),
		       printf('book-%06d', value), printf('Book %06d', value), 'seed',
		       '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'
		FROM numbers
	`)
	if err != nil {
		t.Fatal(err)
	}
	planRows, err := store.db.Query(`EXPLAIN QUERY PLAN SELECT `+bookColumns+` FROM books
		WHERE deleted_at = '' AND sort_key > ?
		ORDER BY sort_key LIMIT ?`, bookSortKey("Book 050000", "book_050000"), 51)
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for planRows.Next() {
		var id, parent, unused int
		var detail string
		if err := planRows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := planRows.Close(); err != nil {
		t.Fatal(err)
	}
	detail := strings.Join(plan, "\n")
	if !strings.Contains(detail, "idx_books_list") || !strings.Contains(strings.ToUpper(detail), "SEARCH") {
		t.Fatalf("keyset query did not seek through idx_books_list:\n%s", detail)
	}
	cursor, err := encodeCursor(bookCursor{Title: "Book 050000", ID: "book_050000"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.ListBooks(context.Background(), BookListOptions{After: cursor, Limit: MaxPageSize + 500})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != MaxPageSize || page.Next == "" {
		t.Fatalf("page size=%d next=%q", len(page.Items), page.Next)
	}
	if got := page.Items[0].Title; got != fmt.Sprintf("Book %06d", 50001) {
		t.Fatalf("first title=%q", got)
	}
}

func TestListTracksUsesKeysetIndexAt100K(t *testing.T) {
	store := openTestStore(t)
	const bookID = "book_tracks"
	_, err := store.db.Exec(`
		INSERT INTO books (id, root_path, path, rel_path, title, last_seen_run_id, created_at, updated_at)
		VALUES (?, '/library', '/library/book-tracks', 'book-tracks', 'Tracks', 'seed',
			'2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')
	`, bookID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.Exec(`
		WITH RECURSIVE numbers(value) AS (
			SELECT 1
			UNION ALL
			SELECT value + 1 FROM numbers WHERE value < 100000
		)
		INSERT INTO tracks (
			id, book_id, root_path, path, rel_path, filename, title, size, mod_time_ns,
			fingerprint, last_seen_run_id, created_at, updated_at
		)
		SELECT printf('track_%06d', value), ?, '/library', printf('/library/book-tracks/%06d.mp3', value),
		       printf('%06d.mp3', value), printf('%06d.mp3', value), printf('Track %06d', value),
		       value, value, printf('fingerprint_%06d', value), 'seed',
		       '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'
		FROM numbers
	`, bookID)
	if err != nil {
		t.Fatal(err)
	}
	planRows, err := store.db.Query(`EXPLAIN QUERY PLAN SELECT `+trackColumns+` FROM tracks
		WHERE book_id = ? AND deleted_at = ''
		  AND (disc_number, track_number, filename COLLATE NOCASE, id) > (?, ?, ? COLLATE NOCASE, ?)
		ORDER BY disc_number, track_number, filename COLLATE NOCASE, id LIMIT ?`,
		bookID, 0, 0, "050000.mp3", "track_050000", 51)
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for planRows.Next() {
		var id, parent, unused int
		var detail string
		if err := planRows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := planRows.Close(); err != nil {
		t.Fatal(err)
	}
	detail := strings.Join(plan, "\n")
	if !strings.Contains(detail, "idx_tracks_book_list") || !strings.Contains(strings.ToUpper(detail), "SEARCH") {
		t.Fatalf("keyset query did not seek through idx_tracks_book_list:\n%s", detail)
	}
	cursor, err := encodeCursor(trackCursor{Filename: "050000.mp3", ID: "track_050000"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.ListTracks(context.Background(), bookID, TrackListOptions{After: cursor, Limit: MaxPageSize + 500})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != MaxPageSize || page.Next == "" {
		t.Fatalf("page size=%d next=%q", len(page.Items), page.Next)
	}
	if got := page.Items[0].Filename; got != "050001.mp3" {
		t.Fatalf("first filename=%q", got)
	}
}
