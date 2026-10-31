package audiobook

import (
	"database/sql"
	"path/filepath"
	"testing"

	"flowpan/app/core"
)

func TestAudiobookMigrationsCreateEmptyDatabase(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	assertAudiobookSchemaVersion(t, store.db)
	for _, table := range []string{
		"schema_version", "books", "tracks", "scan_runs", "progress", "bookmarks", "sessions", "tokens",
	} {
		assertSQLiteObject(t, store.db, "table", table)
	}
	for _, index := range []string{
		"idx_books_list", "idx_books_root_list", "idx_books_scan", "idx_books_author_list", "idx_books_series_list",
		"idx_tracks_book_list", "idx_tracks_rename", "idx_tracks_scan", "idx_scan_runs_latest",
		"idx_progress_recent", "idx_progress_user_recent", "idx_progress_continue",
		"idx_bookmarks_book", "idx_bookmarks_user_recent", "idx_sessions_expires",
	} {
		assertSQLiteObject(t, store.db, "index", index)
	}
	for _, column := range []string{
		"subtitle", "series", "series_index", "publisher", "published_year", "language",
		"isbn", "asin", "genres", "tags", "explicit", "abridged",
	} {
		assertSQLiteColumn(t, store.db, "books", column)
	}
	assertSQLiteColumn(t, store.db, "progress", "hide_from_continue_listening")
}

func TestAudiobookMigrationsUpgradeLegacyDatabase(t *testing.T) {
	dir := t.TempDir()
	db, err := core.OpenSQLiteDB(filepath.Join(dir, DatabaseName), core.SQLiteBusyLongMS)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE books (
			id TEXT PRIMARY KEY,
			root_path TEXT NOT NULL,
			path TEXT NOT NULL,
			rel_path TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL,
			sort_key TEXT GENERATED ALWAYS AS (lower(title) || char(0) || id) STORED,
			author TEXT NOT NULL DEFAULT '',
			narrator TEXT NOT NULL DEFAULT '',
			series TEXT NOT NULL DEFAULT '',
			series_index REAL NOT NULL DEFAULT 0,
			publisher TEXT NOT NULL DEFAULT '',
			published_year INTEGER NOT NULL DEFAULT 0,
			language TEXT NOT NULL DEFAULT '',
			isbn TEXT NOT NULL DEFAULT '',
			asin TEXT NOT NULL DEFAULT '',
			genres TEXT NOT NULL DEFAULT '[]',
			description TEXT NOT NULL DEFAULT '',
			cover_path TEXT NOT NULL DEFAULT '',
			year INTEGER NOT NULL DEFAULT 0,
			track_count INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			last_seen_run_id TEXT NOT NULL DEFAULT '',
			deleted_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(root_path, path)
		);
		CREATE TABLE progress (
			user_id TEXT NOT NULL DEFAULT '',
			book_id TEXT NOT NULL,
			track_id TEXT NOT NULL DEFAULT '',
			position_ms INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			completed INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL,
			PRIMARY KEY(user_id, book_id)
		);
		INSERT INTO books (
			id, root_path, path, title, series, created_at, updated_at
		) VALUES (
			'legacy-book', '/library', '/library/legacy-book', 'Legacy Book', 'Legacy Saga #2.5',
			'2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'
		);
		INSERT INTO progress (user_id, book_id, updated_at)
		VALUES ('legacy-user', 'legacy-book', '2026-01-01T00:00:00Z');
	`)
	if err != nil {
		_ = db.Close()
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
	assertAudiobookSchemaVersion(t, store.db)
	for _, column := range []string{"subtitle", "tags", "explicit", "abridged"} {
		assertSQLiteColumn(t, store.db, "books", column)
	}
	assertSQLiteColumn(t, store.db, "progress", "hide_from_continue_listening")
	assertSQLiteObject(t, store.db, "table", "tracks")
	assertSQLiteObject(t, store.db, "index", "idx_books_series_list")
	assertSQLiteObject(t, store.db, "index", "idx_progress_continue")

	var series, tags string
	var seriesIndex float64
	var explicit, abridged int
	if err := store.db.QueryRow(`
		SELECT series, series_index, tags, explicit, abridged
		FROM books WHERE id = 'legacy-book'
	`).Scan(&series, &seriesIndex, &tags, &explicit, &abridged); err != nil {
		t.Fatal(err)
	}
	if series != "Legacy Saga" || seriesIndex != 2.5 || tags != "[]" || explicit != 0 || abridged != 0 {
		t.Fatalf("legacy book after migration: series=%q index=%v tags=%q explicit=%d abridged=%d", series, seriesIndex, tags, explicit, abridged)
	}
	var hidden int
	if err := store.db.QueryRow(`
		SELECT hide_from_continue_listening FROM progress
		WHERE user_id = 'legacy-user' AND book_id = 'legacy-book'
	`).Scan(&hidden); err != nil {
		t.Fatal(err)
	}
	if hidden != 0 {
		t.Fatalf("legacy progress hide_from_continue_listening=%d", hidden)
	}
}

func TestAudiobookMigrationsAreIdempotentAcrossOpen(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.Exec(`
		INSERT INTO books (id, root_path, path, title, series, created_at, updated_at)
		VALUES (
			'versioned-book', '/library', '/library/versioned-book', 'Versioned Book', 'Versioned Saga #4',
			'2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z'
		)
	`)
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	assertAudiobookSchemaVersion(t, store.db)

	var series string
	var seriesIndex float64
	if err := store.db.QueryRow(`
		SELECT series, series_index FROM books WHERE id = 'versioned-book'
	`).Scan(&series, &seriesIndex); err != nil {
		t.Fatal(err)
	}
	if series != "Versioned Saga #4" || seriesIndex != 0 {
		t.Fatalf("one-time series migration repeated: series=%q index=%v", series, seriesIndex)
	}
	var versionRows, subtitleColumns int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&versionRows); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow(`
		SELECT COUNT(*) FROM pragma_table_info('books') WHERE name = 'subtitle'
	`).Scan(&subtitleColumns); err != nil {
		t.Fatal(err)
	}
	if versionRows != 1 || subtitleColumns != 1 {
		t.Fatalf("repeat open created duplicates: version rows=%d subtitle columns=%d", versionRows, subtitleColumns)
	}
}

func assertAudiobookSchemaVersion(t *testing.T, db *sql.DB) {
	t.Helper()
	var version int
	if err := db.QueryRow(`SELECT version FROM schema_version WHERE id = 1`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != len(audiobookMigrations) {
		t.Fatalf("schema version=%d want=%d", version, len(audiobookMigrations))
	}
}

func assertSQLiteObject(t *testing.T, db *sql.DB, kind, name string) {
	t.Helper()
	var count int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM sqlite_master WHERE type = ? AND name = ?
	`, kind, name).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("sqlite %s %s count=%d", kind, name, count)
	}
}

func assertSQLiteColumn(t *testing.T, db *sql.DB, table, name string) {
	t.Helper()
	var count int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?
	`, table, name).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("sqlite column %s.%s count=%d", table, name, count)
	}
}
