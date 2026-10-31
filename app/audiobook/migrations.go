package audiobook

import (
	"database/sql"
	"fmt"
)

// Append only: each migration's 1-based position is persisted in schema_version.
var audiobookMigrations = []func(*sql.Tx) error{
	migrateAudiobookSchema,
	migrateAudiobookStoredSeries,
	migrateAudiobookSTRMAudio,
	migrateAudiobookCloudAudio,
}

func runAudiobookMigrations(db *sql.DB) error {
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		return fmt.Errorf("enable audiobook foreign keys: %w", err)
	}
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin audiobook schema migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS schema_version (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			version INTEGER NOT NULL CHECK (version >= 0)
		);
		INSERT OR IGNORE INTO schema_version (id, version) VALUES (1, 0);
	`); err != nil {
		return fmt.Errorf("initialize audiobook schema version: %w", err)
	}

	var version int
	if err := tx.QueryRow(`SELECT version FROM schema_version WHERE id = 1`).Scan(&version); err != nil {
		return fmt.Errorf("read audiobook schema version: %w", err)
	}
	if version < 0 || version > len(audiobookMigrations) {
		return fmt.Errorf("unsupported audiobook schema version %d (latest %d)", version, len(audiobookMigrations))
	}

	for version < len(audiobookMigrations) {
		next := version + 1
		if err := audiobookMigrations[version](tx); err != nil {
			return fmt.Errorf("apply audiobook schema migration %d: %w", next, err)
		}
		if _, err := tx.Exec(`UPDATE schema_version SET version = ? WHERE id = 1`, next); err != nil {
			return fmt.Errorf("record audiobook schema migration %d: %w", next, err)
		}
		version = next
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit audiobook schema migration: %w", err)
	}
	return nil
}

func migrateAudiobookSchema(tx *sql.Tx) error {
	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS books (
			id TEXT PRIMARY KEY,
			root_path TEXT NOT NULL,
			path TEXT NOT NULL,
			rel_path TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL,
			subtitle TEXT NOT NULL DEFAULT '',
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
			tags TEXT NOT NULL DEFAULT '[]',
			explicit INTEGER NOT NULL DEFAULT 0,
			abridged INTEGER NOT NULL DEFAULT 0,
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
		CREATE TABLE IF NOT EXISTS tracks (
			id TEXT PRIMARY KEY,
			book_id TEXT NOT NULL,
			root_path TEXT NOT NULL,
			path TEXT NOT NULL,
			rel_path TEXT NOT NULL,
			filename TEXT NOT NULL,
			title TEXT NOT NULL,
			album TEXT NOT NULL DEFAULT '',
			artist TEXT NOT NULL DEFAULT '',
			album_artist TEXT NOT NULL DEFAULT '',
			narrator TEXT NOT NULL DEFAULT '',
			genre TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			year INTEGER NOT NULL DEFAULT 0,
			disc_number INTEGER NOT NULL DEFAULT 0,
			track_number INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			codec TEXT NOT NULL DEFAULT '',
			bit_rate INTEGER NOT NULL DEFAULT 0,
			size INTEGER NOT NULL,
			mod_time_ns INTEGER NOT NULL,
			fingerprint TEXT NOT NULL,
			embedded_cover INTEGER NOT NULL DEFAULT 0,
			last_seen_run_id TEXT NOT NULL DEFAULT '',
			deleted_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(root_path, path),
			FOREIGN KEY(book_id) REFERENCES books(id)
		);
		CREATE TABLE IF NOT EXISTS scan_runs (
			id TEXT PRIMARY KEY,
			root_path TEXT NOT NULL,
			status TEXT NOT NULL,
			files_seen INTEGER NOT NULL DEFAULT 0,
			books_seen INTEGER NOT NULL DEFAULT 0,
			added_tracks INTEGER NOT NULL DEFAULT 0,
			updated_tracks INTEGER NOT NULL DEFAULT 0,
			renamed_tracks INTEGER NOT NULL DEFAULT 0,
			unchanged_tracks INTEGER NOT NULL DEFAULT 0,
			missing_tracks INTEGER NOT NULL DEFAULT 0,
			missing_books INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			started_at TEXT NOT NULL,
			finished_at TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE IF NOT EXISTS progress (
			user_id TEXT NOT NULL DEFAULT '',
			book_id TEXT NOT NULL,
			track_id TEXT NOT NULL DEFAULT '',
			position_ms INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			completed INTEGER NOT NULL DEFAULT 0,
			hide_from_continue_listening INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL,
			PRIMARY KEY(user_id, book_id)
		);
		CREATE TABLE IF NOT EXISTS bookmarks (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL DEFAULT '',
			book_id TEXT NOT NULL,
			track_id TEXT NOT NULL DEFAULT '',
			position_ms INTEGER NOT NULL DEFAULT 0,
			note TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL DEFAULT '',
			book_id TEXT NOT NULL DEFAULT '',
			track_id TEXT NOT NULL DEFAULT '',
			position_ms INTEGER NOT NULL DEFAULT 0,
			client TEXT NOT NULL DEFAULT '',
			expires_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS tokens (
			id TEXT PRIMARY KEY,
			token_hash TEXT NOT NULL UNIQUE,
			user_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL DEFAULT '',
			expires_at TEXT NOT NULL DEFAULT '',
			revoked_at TEXT NOT NULL DEFAULT '',
			last_used_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL
		);
	`); err != nil {
		return err
	}

	bookColumnMigrations := []struct{ name, definition string }{
		{"subtitle", "TEXT NOT NULL DEFAULT ''"},
		{"series", "TEXT NOT NULL DEFAULT ''"},
		{"series_index", "REAL NOT NULL DEFAULT 0"},
		{"publisher", "TEXT NOT NULL DEFAULT ''"},
		{"published_year", "INTEGER NOT NULL DEFAULT 0"},
		{"language", "TEXT NOT NULL DEFAULT ''"},
		{"isbn", "TEXT NOT NULL DEFAULT ''"},
		{"asin", "TEXT NOT NULL DEFAULT ''"},
		{"genres", "TEXT NOT NULL DEFAULT '[]'"},
		{"tags", "TEXT NOT NULL DEFAULT '[]'"},
		{"explicit", "INTEGER NOT NULL DEFAULT 0"},
		{"abridged", "INTEGER NOT NULL DEFAULT 0"},
	}
	for _, column := range bookColumnMigrations {
		if err := addAudiobookColumn(tx, "books", column.name, column.definition); err != nil {
			return err
		}
	}
	if err := addAudiobookColumn(tx, "progress", "hide_from_continue_listening", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}

	_, err := tx.Exec(`
		CREATE INDEX IF NOT EXISTS idx_books_list
			ON books(sort_key) WHERE deleted_at = '';
		CREATE INDEX IF NOT EXISTS idx_books_root_list
			ON books(root_path, sort_key) WHERE deleted_at = '';
		CREATE INDEX IF NOT EXISTS idx_books_scan
			ON books(root_path, last_seen_run_id) WHERE deleted_at = '';
		CREATE INDEX IF NOT EXISTS idx_books_author_list
			ON books(author, sort_key) WHERE deleted_at = '' AND author <> '';
		CREATE INDEX IF NOT EXISTS idx_books_series_list
			ON books(series, series_index, sort_key) WHERE deleted_at = '' AND series <> '';
		CREATE INDEX IF NOT EXISTS idx_tracks_book_list
			ON tracks(book_id, disc_number, track_number, filename COLLATE NOCASE, id)
			WHERE deleted_at = '';
		CREATE INDEX IF NOT EXISTS idx_tracks_rename
			ON tracks(root_path, size, fingerprint) WHERE deleted_at = '';
		CREATE INDEX IF NOT EXISTS idx_tracks_scan
			ON tracks(root_path, last_seen_run_id) WHERE deleted_at = '';
		CREATE INDEX IF NOT EXISTS idx_scan_runs_latest
			ON scan_runs(root_path, started_at DESC, id DESC);
		CREATE INDEX IF NOT EXISTS idx_progress_recent
			ON progress(user_id, completed, updated_at DESC, book_id);
		CREATE INDEX IF NOT EXISTS idx_progress_user_recent
			ON progress(user_id, updated_at DESC, book_id);
		CREATE INDEX IF NOT EXISTS idx_progress_continue
			ON progress(user_id, completed, hide_from_continue_listening, updated_at DESC, book_id);
		CREATE INDEX IF NOT EXISTS idx_bookmarks_book
			ON bookmarks(user_id, book_id, position_ms, id);
		CREATE INDEX IF NOT EXISTS idx_bookmarks_user_recent
			ON bookmarks(user_id, updated_at DESC, id);
		CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);
	`)
	return err
}

func addAudiobookColumn(tx *sql.Tx, table, name, definition string) error {
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, name).Scan(&count); err != nil {
		return fmt.Errorf("inspect audiobook column %s.%s: %w", table, name, err)
	}
	if count != 0 {
		return nil
	}
	if _, err := tx.Exec("ALTER TABLE " + table + " ADD COLUMN " + name + " " + definition); err != nil {
		return fmt.Errorf("add audiobook column %s.%s: %w", table, name, err)
	}
	return nil
}

func migrateAudiobookStoredSeries(tx *sql.Tx) error {
	rows, err := tx.Query(`
		SELECT id, series, series_index FROM books
		WHERE deleted_at = '' AND series GLOB '* #[0-9]*'
	`)
	if err != nil {
		return err
	}
	type update struct {
		id, series string
		index      float64
	}
	updates := make([]update, 0)
	for rows.Next() {
		var current update
		if err := rows.Scan(&current.id, &current.series, &current.index); err != nil {
			_ = rows.Close()
			return err
		}
		series, index := normalizeAudiobookSeries(current.series, current.index)
		if series != current.series || index != current.index {
			updates = append(updates, update{id: current.id, series: series, index: index})
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range updates {
		if _, err := tx.Exec(`UPDATE books SET series = ?, series_index = ? WHERE id = ?`, item.series, item.index, item.id); err != nil {
			return err
		}
	}
	return nil
}

func migrateAudiobookSTRMAudio(tx *sql.Tx) error {
	_, err := tx.Exec(`ALTER TABLE tracks ADD COLUMN media_mime TEXT NOT NULL DEFAULT ''; ALTER TABLE tracks ADD COLUMN source_size INTEGER NOT NULL DEFAULT 0;`)
	return err
}

func migrateAudiobookCloudAudio(tx *sql.Tx) error {
	for _, q := range []string{`ALTER TABLE tracks ADD COLUMN cloud_account_id INTEGER NOT NULL DEFAULT 0`, `ALTER TABLE tracks ADD COLUMN cloud_file_id INTEGER NOT NULL DEFAULT 0`, `ALTER TABLE tracks ADD COLUMN cloud_pickcode TEXT NOT NULL DEFAULT ''`} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return nil
}
