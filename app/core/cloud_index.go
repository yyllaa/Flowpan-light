package core

import (
	"context"
	"database/sql"
	"errors"
	"flowpan/app/pluginapi"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

type CloudIndexRoot struct {
	RootPath  string
	RootID    int64
	LocalPath string
	SyncedAt  string
}

type CloudIndexEntry struct {
	ID         int64
	ParentID   int64
	Path       string
	Name       string
	IsDir      bool
	Pickcode   string
	Size       int64
	SHA1       string
	UpdateTime int64
}

type CloudIndexEventState struct {
	RootPath      string
	LastEventID   int64
	LastEventTime int64
	UpdatedAt     string
}

type CloudIndexEvent struct {
	RootPath     string
	EventID      int64
	EventType    int
	EventName    string
	FileID       int64
	ParentID     int64
	FileName     string
	Pickcode     string
	SHA1         string
	Size         int64
	UpdateTime   int64
	FileCategory int
	LastError    string
	UpdatedAt    string
}

func CloudIndexDBPath(paths Paths) string {
	if paths.CloudIndexFile != "" {
		return paths.CloudIndexFile
	}
	return filepath.Join(paths.ConfigDir, "cloud_index.db")
}

func ReplaceCloudIndex(paths Paths, root CloudIndexRoot, entries []CloudIndexEntry) error {
	return replaceCloudIndex(paths, root, entries, nil)
}

// ReplaceCloudIndexSnapshot atomically replaces the baseline and acknowledges
// only events covered by the shared checkpoint. Newer accepted events survive.
func ReplaceCloudIndexSnapshot(paths Paths, root CloudIndexRoot, entries []CloudIndexEntry, checkpoint CloudIndexEventState) error {
	return replaceCloudIndex(paths, root, entries, &checkpoint)
}

func replaceCloudIndex(paths Paths, root CloudIndexRoot, entries []CloudIndexEntry, checkpoint *CloudIndexEventState) error {
	root.RootPath = strings.TrimSpace(root.RootPath)
	if root.RootPath == "" {
		return errors.New("cloud index root_path 不能为空")
	}
	root.LocalPath = strings.TrimSpace(root.LocalPath)
	root.SyncedAt = time.Now().UTC().Format(time.RFC3339)

	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(
		`INSERT INTO cloud_index_roots(root_path, root_id, local_path, synced_at)
		 VALUES(?, ?, ?, ?)
		 ON CONFLICT(root_path) DO UPDATE SET
		   root_id = excluded.root_id,
		   local_path = excluded.local_path,
		   synced_at = excluded.synced_at`,
		root.RootPath,
		root.RootID,
		root.LocalPath,
		root.SyncedAt,
	); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM cloud_index_entries WHERE root_path = ?`, root.RootPath); err != nil {
		_ = tx.Rollback()
		return err
	}
	stmt, err := tx.Prepare(
		`INSERT INTO cloud_index_entries
		 (root_path, id, parent_id, path, name, is_dir, pickcode, size, sha1, mtime)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(root_path, path) DO UPDATE SET
		   id = excluded.id,
		   parent_id = excluded.parent_id,
		   name = excluded.name,
		   is_dir = excluded.is_dir,
		   pickcode = excluded.pickcode,
		   size = excluded.size,
		   sha1 = excluded.sha1,
		   mtime = excluded.mtime`,
	)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, entry := range entries {
		entry.Path = strings.TrimSpace(entry.Path)
		if entry.Path == "" {
			_ = tx.Rollback()
			return errors.New("cloud index entry path 不能为空")
		}
		if _, err := stmt.Exec(
			root.RootPath,
			entry.ID,
			entry.ParentID,
			entry.Path,
			entry.Name,
			boolToInt(entry.IsDir),
			entry.Pickcode,
			entry.Size,
			entry.SHA1,
			entry.UpdateTime,
		); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if checkpoint != nil {
		at := time.Now().UTC().Format(time.RFC3339)
		if _, err := tx.Exec(`DELETE FROM cloud_index_events WHERE root_path = ? AND
    ((? > 0 AND event_id <= ?) OR (? = 0 AND update_time > 0 AND update_time <= ?))`, root.RootPath,
			checkpoint.LastEventID, checkpoint.LastEventID, checkpoint.LastEventID, checkpoint.LastEventTime); err != nil {
			_ = tx.Rollback()
			return err
		}
		if _, err := tx.Exec(`INSERT INTO cloud_index_event_state(root_path,last_event_id,last_event_time,updated_at) VALUES(?,?,?,?)
    ON CONFLICT(root_path) DO UPDATE SET last_event_id=MAX(last_event_id,excluded.last_event_id),
    last_event_time=MAX(last_event_time,excluded.last_event_time),updated_at=excluded.updated_at`,
			root.RootPath, checkpoint.LastEventID, checkpoint.LastEventTime, at); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func LoadCloudIndexRoot(paths Paths, rootPath string) (CloudIndexRoot, bool, error) {
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return CloudIndexRoot{}, false, err
	}
	defer func() { _ = db.Close() }()

	var root CloudIndexRoot
	err = db.QueryRow(
		`SELECT root_path, root_id, local_path, synced_at
		 FROM cloud_index_roots WHERE root_path = ?`,
		strings.TrimSpace(rootPath),
	).Scan(&root.RootPath, &root.RootID, &root.LocalPath, &root.SyncedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CloudIndexRoot{}, false, nil
	}
	if err != nil {
		return CloudIndexRoot{}, false, err
	}
	return root, true, nil
}

func ListCloudIndexEntries(paths Paths, rootPath string) ([]CloudIndexEntry, error) {
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	rows, err := db.Query(
		`SELECT id, parent_id, path, name, is_dir, pickcode, size, sha1, mtime
		 FROM cloud_index_entries
		 WHERE root_path = ?
		 ORDER BY is_dir DESC, path ASC`,
		strings.TrimSpace(rootPath),
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var entries []CloudIndexEntry
	for rows.Next() {
		var entry CloudIndexEntry
		var isDir int
		if err := rows.Scan(
			&entry.ID,
			&entry.ParentID,
			&entry.Path,
			&entry.Name,
			&isDir,
			&entry.Pickcode,
			&entry.Size,
			&entry.SHA1,
			&entry.UpdateTime,
		); err != nil {
			return nil, err
		}
		entry.IsDir = isDir == 1
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func FindCloudIndexEntryByID(paths Paths, rootPath string, id int64) (CloudIndexEntry, bool, error) {
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return CloudIndexEntry{}, false, err
	}
	defer func() { _ = db.Close() }()

	var entry CloudIndexEntry
	var isDir int
	err = db.QueryRow(
		`SELECT id, parent_id, path, name, is_dir, pickcode, size, sha1, mtime
		 FROM cloud_index_entries
		 WHERE root_path = ? AND id = ?`,
		strings.TrimSpace(rootPath),
		id,
	).Scan(
		&entry.ID,
		&entry.ParentID,
		&entry.Path,
		&entry.Name,
		&isDir,
		&entry.Pickcode,
		&entry.Size,
		&entry.SHA1,
		&entry.UpdateTime,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return CloudIndexEntry{}, false, nil
	}
	if err != nil {
		return CloudIndexEntry{}, false, err
	}
	entry.IsDir = isDir == 1
	return entry, true, nil
}

func FindCloudIndexEntryByPickcode(paths Paths, pickcode string) (CloudIndexEntry, bool, error) {
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	if pickcode == "" {
		return CloudIndexEntry{}, false, nil
	}
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return CloudIndexEntry{}, false, err
	}
	defer func() { _ = db.Close() }()

	var entry CloudIndexEntry
	var isDir int
	err = db.QueryRow(
		`SELECT id, parent_id, path, name, is_dir, pickcode, size, sha1, mtime
		 FROM cloud_index_entries
		 WHERE pickcode = ? AND is_dir = 0
		 LIMIT 1`,
		pickcode,
	).Scan(
		&entry.ID,
		&entry.ParentID,
		&entry.Path,
		&entry.Name,
		&isDir,
		&entry.Pickcode,
		&entry.Size,
		&entry.SHA1,
		&entry.UpdateTime,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return CloudIndexEntry{}, false, nil
	}
	if err != nil {
		return CloudIndexEntry{}, false, err
	}
	entry.IsDir = isDir == 1
	return entry, true, nil
}

func ListCloudIndexEntriesByPrefix(paths Paths, rootPath string, prefix string) ([]CloudIndexEntry, error) {
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	rootPath = strings.TrimSpace(rootPath)
	prefix = strings.TrimSpace(prefix)
	prefixStart, prefixEnd := cloudIndexPrefixRange(prefix)
	rows, err := db.Query(
		`SELECT id, parent_id, path, name, is_dir, pickcode, size, sha1, mtime
		 FROM cloud_index_entries
		 WHERE root_path = ? AND (path = ? OR (path >= ? AND path < ?))
		 ORDER BY path DESC`,
		rootPath,
		prefix,
		prefixStart,
		prefixEnd,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var entries []CloudIndexEntry
	for rows.Next() {
		var entry CloudIndexEntry
		var isDir int
		if err := rows.Scan(
			&entry.ID,
			&entry.ParentID,
			&entry.Path,
			&entry.Name,
			&isDir,
			&entry.Pickcode,
			&entry.Size,
			&entry.SHA1,
			&entry.UpdateTime,
		); err != nil {
			return nil, err
		}
		entry.IsDir = isDir == 1
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func ReplaceCloudIndexSubtree(paths Paths, rootPath string, prefix string, entries []CloudIndexEntry) error {
	return replaceCloudIndexSubtree(paths, rootPath, prefix, entries, false)
}

// ReconcileCloudIndexSubtree also removes stale paths for IDs moved into the
// subtree. FUSE requires one live inode per cloud ID; STRM keeps its behavior.
func ReconcileCloudIndexSubtree(paths Paths, rootPath string, prefix string, entries []CloudIndexEntry) error {
	return replaceCloudIndexSubtree(paths, rootPath, prefix, entries, true)
}

func replaceCloudIndexSubtree(paths Paths, rootPath string, prefix string, entries []CloudIndexEntry, uniqueIDs bool) error {
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	rootPath = strings.TrimSpace(rootPath)
	prefix = strings.TrimSpace(prefix)
	prefixStart, prefixEnd := cloudIndexPrefixRange(prefix)
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(
		`DELETE FROM cloud_index_entries
		 WHERE root_path = ? AND (path = ? OR (path >= ? AND path < ?))`,
		rootPath,
		prefix,
		prefixStart,
		prefixEnd,
	); err != nil {
		_ = tx.Rollback()
		return err
	}
	stmt, err := tx.Prepare(
		`INSERT INTO cloud_index_entries
		 (root_path, id, parent_id, path, name, is_dir, pickcode, size, sha1, mtime)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(root_path, path) DO UPDATE SET
		   id = excluded.id,
		   parent_id = excluded.parent_id,
		   name = excluded.name,
		   is_dir = excluded.is_dir,
		   pickcode = excluded.pickcode,
		   size = excluded.size,
		   sha1 = excluded.sha1,
		   mtime = excluded.mtime`,
	)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, entry := range entries {
		entry.Path = strings.TrimSpace(entry.Path)
		if entry.Path == "" {
			_ = tx.Rollback()
			return errors.New("cloud index entry path 不能为空")
		}
		if uniqueIDs {
			if _, err := tx.Exec(`DELETE FROM cloud_index_entries WHERE root_path=? AND id=? AND path<>?`, rootPath, entry.ID, entry.Path); err != nil {
				_ = tx.Rollback()
				return err
			}
		}
		if _, err := stmt.Exec(
			rootPath,
			entry.ID,
			entry.ParentID,
			entry.Path,
			entry.Name,
			boolToInt(entry.IsDir),
			entry.Pickcode,
			entry.Size,
			entry.SHA1,
			entry.UpdateTime,
		); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if _, err := tx.Exec(
		`UPDATE cloud_index_roots SET synced_at = ? WHERE root_path = ?`,
		time.Now().UTC().Format(time.RFC3339),
		rootPath,
	); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func LoadCloudIndexEventState(paths Paths, rootPath string) (CloudIndexEventState, bool, error) {
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return CloudIndexEventState{}, false, err
	}
	defer func() { _ = db.Close() }()

	var state CloudIndexEventState
	err = db.QueryRow(
		`SELECT root_path, last_event_id, last_event_time, updated_at
		 FROM cloud_index_event_state WHERE root_path = ?`,
		strings.TrimSpace(rootPath),
	).Scan(&state.RootPath, &state.LastEventID, &state.LastEventTime, &state.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CloudIndexEventState{}, false, nil
	}
	if err != nil {
		return CloudIndexEventState{}, false, err
	}
	return state, true, nil
}

func SaveCloudIndexEventState(paths Paths, state CloudIndexEventState) error {
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	state.RootPath = strings.TrimSpace(state.RootPath)
	state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(
		`INSERT INTO cloud_index_event_state(root_path, last_event_id, last_event_time, updated_at)
		 VALUES(?, ?, ?, ?)
		 ON CONFLICT(root_path) DO UPDATE SET
		   last_event_id = excluded.last_event_id,
		   last_event_time = excluded.last_event_time,
		   updated_at = excluded.updated_at`,
		state.RootPath,
		state.LastEventID,
		state.LastEventTime,
		state.UpdatedAt,
	)
	return err
}

func AppendCloudIndexEvents(paths Paths, rootPath string, events []CloudIndexEvent) error {
	if len(events) == 0 {
		return nil
	}
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(
		`INSERT OR IGNORE INTO cloud_index_events
		 (root_path, event_id, event_type, event_name, file_id, parent_id, file_name, pickcode, sha1, size, update_time, file_category, last_error, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?)`,
	)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer func() { _ = stmt.Close() }()
	normalizedRoot := strings.TrimSpace(rootPath)
	now := time.Now().UTC().Format(time.RFC3339)
	for _, event := range events {
		if _, err := stmt.Exec(
			normalizedRoot,
			event.EventID,
			event.EventType,
			event.EventName,
			event.FileID,
			event.ParentID,
			event.FileName,
			event.Pickcode,
			event.SHA1,
			event.Size,
			event.UpdateTime,
			event.FileCategory,
			now,
		); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	for _, event := range events {
		if err = AppendPluginOutbox(context.Background(), tx, "file.changed", fmt.Sprintf("%s:%d", normalizedRoot, event.EventID), pluginapi.Scope{Accounts: []string{"main"}, Directories: []string{normalizedRoot}}, map[string]any{"event_id": event.EventID, "event_type": event.EventType, "file_id": event.FileID, "parent_id": event.ParentID, "name": event.FileName, "root": normalizedRoot}); err != nil {
			_ = tx.Rollback()
			return err
		}
	}

	return tx.Commit()
}

func ListPendingCloudIndexEvents(paths Paths, rootPath string, limit int) ([]CloudIndexEvent, error) {
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	if limit <= 0 {
		limit = 512
	}
	rows, err := db.Query(
		`SELECT root_path, event_id, event_type, event_name, file_id, parent_id, file_name, pickcode, sha1, size, update_time, file_category, last_error, updated_at
		 FROM cloud_index_events
		 WHERE root_path = ?
		 ORDER BY event_id ASC
		 LIMIT ?`,
		strings.TrimSpace(rootPath),
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var events []CloudIndexEvent
	for rows.Next() {
		var event CloudIndexEvent
		if err := rows.Scan(
			&event.RootPath,
			&event.EventID,
			&event.EventType,
			&event.EventName,
			&event.FileID,
			&event.ParentID,
			&event.FileName,
			&event.Pickcode,
			&event.SHA1,
			&event.Size,
			&event.UpdateTime,
			&event.FileCategory,
			&event.LastError,
			&event.UpdatedAt,
		); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func DeleteCloudIndexEvents(paths Paths, rootPath string, eventIDs []int64) error {
	if len(eventIDs) == 0 {
		return nil
	}
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	query := `DELETE FROM cloud_index_events WHERE root_path = ? AND event_id IN (` + placeholders(len(eventIDs)) + `)`
	args := make([]any, 0, len(eventIDs)+1)
	args = append(args, strings.TrimSpace(rootPath))
	for _, id := range eventIDs {
		args = append(args, id)
	}
	_, err = db.Exec(query, args...)
	return err
}

func UpdateCloudIndexEventError(paths Paths, rootPath string, eventID int64, lastError string) error {
	db, err := openCloudIndexDB(CloudIndexDBPath(paths))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	_, err = db.Exec(
		`UPDATE cloud_index_events SET last_error = ?, updated_at = ? WHERE root_path = ? AND event_id = ?`,
		lastError,
		time.Now().UTC().Format(time.RFC3339),
		strings.TrimSpace(rootPath),
		eventID,
	)
	return err
}

func openCloudIndexDB(filename string) (*sql.DB, error) {
	db, err := OpenSQLiteDB(filename, SQLiteBusyLongMS)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS cloud_index_roots (
			root_path TEXT PRIMARY KEY,
			root_id INTEGER NOT NULL,
			local_path TEXT NOT NULL,
			synced_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS cloud_index_entries (
			root_path TEXT NOT NULL,
			id INTEGER NOT NULL,
			parent_id INTEGER NOT NULL,
			path TEXT NOT NULL,
			name TEXT NOT NULL,
			is_dir INTEGER NOT NULL,
			pickcode TEXT NOT NULL,
			size INTEGER NOT NULL,
			sha1 TEXT NOT NULL,
			PRIMARY KEY(root_path, path)
		);
		CREATE TABLE IF NOT EXISTS cloud_index_event_state (
			root_path TEXT PRIMARY KEY,
			last_event_id INTEGER NOT NULL,
			last_event_time INTEGER NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS cloud_index_events (
			root_path TEXT NOT NULL,
			event_id INTEGER NOT NULL,
			event_type INTEGER NOT NULL,
			event_name TEXT NOT NULL,
			file_id INTEGER NOT NULL,
			parent_id INTEGER NOT NULL,
			file_name TEXT NOT NULL,
			pickcode TEXT NOT NULL,
			sha1 TEXT NOT NULL,
			size INTEGER NOT NULL,
			update_time INTEGER NOT NULL,
			file_category INTEGER NOT NULL,
			last_error TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY(root_path, event_id)
		);
		CREATE INDEX IF NOT EXISTS idx_cloud_index_entries_root_id
		ON cloud_index_entries(root_path, id);
		CREATE INDEX IF NOT EXISTS idx_cloud_index_entries_root_parent
		ON cloud_index_entries(root_path, parent_id, is_dir, name);
		CREATE INDEX IF NOT EXISTS idx_cloud_index_entries_pickcode
		ON cloud_index_entries(pickcode);
		CREATE INDEX IF NOT EXISTS idx_cloud_index_entries_root_listing
		ON cloud_index_entries(root_path, is_dir DESC, path);
		CREATE INDEX IF NOT EXISTS idx_cloud_index_events_root_id
		ON cloud_index_events(root_path, event_id);
	`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := EnsureSQLiteColumn(db, "cloud_index_entries", "mtime", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func cloudIndexPrefixRange(prefix string) (string, string) {
	start := strings.TrimSuffix(prefix, "/") + "/"
	return start, start + "\U0010ffff"
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func placeholders(count int) string {
	if count <= 0 {
		return ""
	}
	values := make([]string, count)
	for index := range values {
		values[index] = "?"
	}
	return strings.Join(values, ",")
}
