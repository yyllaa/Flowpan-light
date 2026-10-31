package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"flowpan/app/pluginapi"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"flowpan/app/core"
)

type OrganizeLogEntry struct {
	ID                    int64  `json:"id"`
	Provider              string `json:"provider"`
	FileID                int64  `json:"file_id"`
	ProviderFileID        string `json:"provider_file_id,omitempty"`
	Name                  string `json:"name"`
	ParentID              int64  `json:"parent_id"`
	ProviderParentID      string `json:"provider_parent_id,omitempty"`
	Path                  string `json:"path"`
	SHA1                  string `json:"sha1"`
	Size                  int64  `json:"size"`
	Status                string `json:"status"`
	Type                  string `json:"type"`
	Category              string `json:"category"`
	TargetPath            string `json:"target_path"`
	NewName               string `json:"new_name"`
	NewDirName            string `json:"new_dir_name"`
	NewSeasonName         string `json:"new_season_name"`
	SeasonNum             int    `json:"season_num"`
	EpisodeNum            int    `json:"episode_num"`
	TMDBID                string `json:"tmdb_id"`
	VideoInfo             string `json:"video_info"`
	TMDBInfo              string `json:"tmdb_info"`
	Message               string `json:"message"`
	RecognitionActionable bool   `json:"recognition_actionable,omitempty"`
	CreatedAt             string `json:"created_at"`
	UpdatedAt             string `json:"updated_at"`
}

type organizeLogWriter struct {
	db  *sql.DB
	err error
}

func newOrganizeLogWriter(paths core.Paths) (*organizeLogWriter, error) {
	db, err := openOrganizeDB(paths)
	if err != nil {
		return nil, err
	}
	return &organizeLogWriter{db: db}, nil
}

func (w *organizeLogWriter) Save(entry OrganizeLogEntry) error {
	if w == nil {
		return nil
	}
	if w.db == nil {
		w.rememberError(sql.ErrConnDone)
		return sql.ErrConnDone
	}
	err := insertOrganizeLog(w.db, entry)
	w.rememberError(err)
	return err
}

func (w *organizeLogWriter) Err() error {
	if w == nil {
		return nil
	}
	return w.err
}

func (w *organizeLogWriter) rememberError(err error) {
	if w != nil && err != nil && w.err == nil {
		w.err = err
	}
}

func (w *organizeLogWriter) Close() error {
	if w == nil {
		return nil
	}
	if w.db == nil {
		return nil
	}
	err := w.db.Close()
	w.db = nil
	return err
}

func saveOrganizeLog(paths core.Paths, entry OrganizeLogEntry) error {
	db, err := openOrganizeDB(paths)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	return insertOrganizeLog(db, entry)
}

func insertOrganizeLog(db interface {
	Exec(query string, args ...any) (sql.Result, error)
}, entry OrganizeLogEntry) error {
	if root, ok := db.(*sql.DB); ok {
		tx, e := root.Begin()
		if e != nil {
			return e
		}
		defer tx.Rollback()
		if e = insertOrganizeLog(tx, entry); e != nil {
			return e
		}
		return tx.Commit()
	}
	now := organizeNow()
	entry.Provider = normalizeOrganizeLogProvider(entry.Provider)
	entry.ProviderFileID = strings.TrimSpace(entry.ProviderFileID)
	entry.Name = strings.TrimSpace(entry.Name)
	entry.ProviderParentID = strings.TrimSpace(entry.ProviderParentID)
	entry.Path = strings.TrimSpace(entry.Path)
	entry.SHA1 = strings.TrimSpace(entry.SHA1)
	entry.Status = strings.TrimSpace(entry.Status)
	entry.Type = strings.TrimSpace(entry.Type)
	entry.Category = strings.TrimSpace(entry.Category)
	entry.TargetPath = strings.TrimSpace(entry.TargetPath)
	entry.NewName = strings.TrimSpace(entry.NewName)
	entry.NewDirName = strings.TrimSpace(entry.NewDirName)
	entry.NewSeasonName = strings.TrimSpace(entry.NewSeasonName)
	entry.TMDBID = strings.TrimSpace(entry.TMDBID)
	entry.Message = strings.TrimSpace(entry.Message)
	entry.CreatedAt = now
	entry.UpdatedAt = now
	result, err := db.Exec(`
		INSERT INTO organize_logs (
			provider, file_id, provider_file_id, name, parent_id, provider_parent_id, path, sha1, size, status, type, category,
			target_path, new_name, new_dir_name, new_season_name, season_num,
			episode_num, tmdb_id, video_info, tmdb_info, message, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, entry.Provider, entry.FileID, entry.ProviderFileID, entry.Name, entry.ParentID, entry.ProviderParentID, entry.Path, entry.SHA1, entry.Size, entry.Status, entry.Type, entry.Category, entry.TargetPath, entry.NewName, entry.NewDirName, entry.NewSeasonName, entry.SeasonNum, entry.EpisodeNum, entry.TMDBID, entry.VideoInfo, entry.TMDBInfo, entry.Message, entry.CreatedAt, entry.UpdatedAt)
	if err != nil {
		return err
	}
	entry.ID, _ = result.LastInsertId()
	if tx, ok := db.(*sql.Tx); ok {
		return core.AppendPluginOutbox(context.Background(), tx, "organize.completed", fmt.Sprint(entry.ID), pluginapi.Scope{Accounts: []string{"main"}, Directories: []string{entry.Path}}, map[string]any{"log_id": entry.ID, "name": entry.Name, "status": entry.Status, "target_path": entry.TargetPath})
	}
	return nil
}

func listOrganizeLogsByProvider(paths core.Paths, provider string, limit int) ([]OrganizeLogEntry, error) {
	db, err := openOrganizeDB(paths)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	provider = strings.TrimSpace(provider)
	if provider != "" {
		rows, err := db.Query(`
			SELECT id, provider, file_id, provider_file_id, name, parent_id, provider_parent_id, path, sha1, size, status, type, category,
			       target_path, new_name, new_dir_name, new_season_name, season_num,
			       episode_num, tmdb_id, video_info, tmdb_info, message, created_at, updated_at
			FROM organize_logs
			WHERE provider = ?
			ORDER BY id DESC
			LIMIT ?
		`, normalizeOrganizeLogProvider(provider), limit)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		return scanOrganizeLogRows(rows)
	}
	rows, err := db.Query(`
		SELECT id, provider, file_id, provider_file_id, name, parent_id, provider_parent_id, path, sha1, size, status, type, category,
		       target_path, new_name, new_dir_name, new_season_name, season_num,
		       episode_num, tmdb_id, video_info, tmdb_info, message, created_at, updated_at
		FROM organize_logs
		ORDER BY id DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanOrganizeLogRows(rows)
}

func scanOrganizeLogRows(rows *sql.Rows) ([]OrganizeLogEntry, error) {
	var result []OrganizeLogEntry
	for rows.Next() {
		var entry OrganizeLogEntry
		if err := rows.Scan(&entry.ID, &entry.Provider, &entry.FileID, &entry.ProviderFileID, &entry.Name, &entry.ParentID, &entry.ProviderParentID, &entry.Path, &entry.SHA1, &entry.Size, &entry.Status, &entry.Type, &entry.Category, &entry.TargetPath, &entry.NewName, &entry.NewDirName, &entry.NewSeasonName, &entry.SeasonNum, &entry.EpisodeNum, &entry.TMDBID, &entry.VideoInfo, &entry.TMDBInfo, &entry.Message, &entry.CreatedAt, &entry.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}

func deleteOrganizeLog(paths core.Paths, id int64) error {
	db, err := openOrganizeDB(paths)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	_, err = db.Exec(`DELETE FROM organize_logs WHERE id = ?`, id)
	return err
}

func getOrganizeLogByID(paths core.Paths, id int64) (OrganizeLogEntry, bool, error) {
	if id <= 0 {
		return OrganizeLogEntry{}, false, nil
	}
	db, err := openOrganizeDB(paths)
	if err != nil {
		return OrganizeLogEntry{}, false, err
	}
	defer func() { _ = db.Close() }()
	var entry OrganizeLogEntry
	err = db.QueryRow(`
		SELECT id, provider, file_id, provider_file_id, name, parent_id, provider_parent_id, path, sha1, size, status, type, category,
		       target_path, new_name, new_dir_name, new_season_name, season_num,
		       episode_num, tmdb_id, video_info, tmdb_info, message, created_at, updated_at
		FROM organize_logs
		WHERE id = ?
		LIMIT 1
	`, id).Scan(&entry.ID, &entry.Provider, &entry.FileID, &entry.ProviderFileID, &entry.Name, &entry.ParentID, &entry.ProviderParentID, &entry.Path, &entry.SHA1, &entry.Size, &entry.Status, &entry.Type, &entry.Category, &entry.TargetPath, &entry.NewName, &entry.NewDirName, &entry.NewSeasonName, &entry.SeasonNum, &entry.EpisodeNum, &entry.TMDBID, &entry.VideoInfo, &entry.TMDBInfo, &entry.Message, &entry.CreatedAt, &entry.UpdatedAt)
	if err == sql.ErrNoRows {
		return OrganizeLogEntry{}, false, nil
	}
	if err != nil {
		return OrganizeLogEntry{}, false, err
	}
	return entry, true, nil
}

func updateOrganizeLogResolution(paths core.Paths, id int64, status string, targetPath string, message string) error {
	db, err := openOrganizeDB(paths)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	result, err := db.Exec(`
		UPDATE organize_logs
		SET status = ?, target_path = ?, message = ?, updated_at = ?
		WHERE id = ?
	`, strings.TrimSpace(status), strings.TrimSpace(targetPath), strings.TrimSpace(message), organizeNow(), id)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func pendingOrganizeProviderFileIDs(paths core.Paths, provider string) (map[string]struct{}, error) {
	db, err := openOrganizeDB(paths)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`
		SELECT provider_file_id, file_id
		FROM organize_logs
		WHERE provider = ? AND (status = 'recognition_pending' OR (
            status = 'failed' AND message LIKE ?
            AND NOT EXISTS (
                SELECT 1 FROM organize_logs newer
                WHERE newer.provider = organize_logs.provider
                  AND newer.file_id = organize_logs.file_id
                  AND newer.id > organize_logs.id
            )
        ))
	`, normalizeOrganizeLogProvider(provider), organizeRecognitionExhaustedPrefix+"%")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := map[string]struct{}{}
	for rows.Next() {
		var providerFileID string
		var fileID int64
		if err := rows.Scan(&providerFileID, &fileID); err != nil {
			return nil, err
		}
		providerFileID = strings.TrimSpace(providerFileID)
		if providerFileID == "" && fileID > 0 {
			providerFileID = strconv.FormatInt(fileID, 10)
		}
		if providerFileID != "" {
			result[providerFileID] = struct{}{}
		}
	}
	return result, rows.Err()
}

func getOrganizeLogByFileID(paths core.Paths, fileID int64) (OrganizeLogEntry, bool, error) {
	return getOrganizeLogByProviderAndFileID(paths, "115", fileID)
}

func getOrganizeLogByProviderAndFileID(paths core.Paths, provider string, fileID int64) (OrganizeLogEntry, bool, error) {
	if fileID <= 0 {
		return OrganizeLogEntry{}, false, nil
	}
	db, err := openOrganizeDB(paths)
	if err != nil {
		return OrganizeLogEntry{}, false, err
	}
	defer func() { _ = db.Close() }()
	var entry OrganizeLogEntry
	err = db.QueryRow(`
		SELECT id, provider, file_id, provider_file_id, name, parent_id, provider_parent_id, path, sha1, size, status, type, category,
		       target_path, new_name, new_dir_name, new_season_name, season_num,
		       episode_num, tmdb_id, video_info, tmdb_info, message, created_at, updated_at
		FROM organize_logs
		WHERE provider = ? AND file_id = ?
		ORDER BY id DESC
		LIMIT 1
	`, normalizeOrganizeLogProvider(provider), fileID).Scan(&entry.ID, &entry.Provider, &entry.FileID, &entry.ProviderFileID, &entry.Name, &entry.ParentID, &entry.ProviderParentID, &entry.Path, &entry.SHA1, &entry.Size, &entry.Status, &entry.Type, &entry.Category, &entry.TargetPath, &entry.NewName, &entry.NewDirName, &entry.NewSeasonName, &entry.SeasonNum, &entry.EpisodeNum, &entry.TMDBID, &entry.VideoInfo, &entry.TMDBInfo, &entry.Message, &entry.CreatedAt, &entry.UpdatedAt)
	if err == sql.ErrNoRows {
		return OrganizeLogEntry{}, false, nil
	}
	if err != nil {
		return OrganizeLogEntry{}, false, err
	}
	return entry, true, nil
}

func getOrganizeAICache(paths core.Paths, key string) (organizeAIResult, bool, error) {
	key = strings.TrimSpace(key)
	if key == "" || strings.TrimSpace(paths.ConfigDir) == "" {
		return organizeAIResult{}, false, nil
	}
	db, err := openOrganizeAICacheDB(paths)
	if err != nil {
		if isSQLiteBusy(err) {
			return organizeAIResult{}, false, nil
		}
		return organizeAIResult{}, false, err
	}
	defer func() { _ = db.Close() }()
	var raw string
	err = db.QueryRow(`
		SELECT result
		FROM organize_ai_cache
		WHERE key = ?
		LIMIT 1
	`, key).Scan(&raw)
	if err == sql.ErrNoRows {
		return organizeAIResult{}, false, nil
	}
	if err != nil {
		if isSQLiteBusy(err) {
			return organizeAIResult{}, false, nil
		}
		return organizeAIResult{}, false, err
	}
	var result organizeAIResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return organizeAIResult{}, false, err
	}
	return result, true, nil
}

func saveOrganizeAICache(paths core.Paths, key string, input string, model string, result organizeAIResult) error {
	key = strings.TrimSpace(key)
	if key == "" || strings.TrimSpace(paths.ConfigDir) == "" {
		return nil
	}
	db, err := openOrganizeAICacheDB(paths)
	if err != nil {
		if isSQLiteBusy(err) {
			return nil
		}
		return err
	}
	defer func() { _ = db.Close() }()
	now := organizeNow()
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = db.Exec(`
		INSERT INTO organize_ai_cache (key, input, model, result, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			input = excluded.input,
			model = excluded.model,
			result = excluded.result,
			updated_at = excluded.updated_at
	`, key, strings.TrimSpace(input), strings.TrimSpace(model), string(raw), now, now)
	if isSQLiteBusy(err) {
		return nil
	}
	return err
}

func openOrganizeAICacheDB(paths core.Paths) (*sql.DB, error) {
	db, err := core.OpenSQLiteDB(filepath.Join(paths.ConfigDir, "organize.db"), 250)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS organize_ai_cache (
			key TEXT PRIMARY KEY,
			input TEXT NOT NULL,
			model TEXT NOT NULL,
			result TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_organize_ai_cache_updated ON organize_ai_cache(updated_at);
	`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func isSQLiteBusy(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked") ||
		strings.Contains(msg, "database is busy") ||
		strings.Contains(msg, "locked")
}

func openOrganizeDB(paths core.Paths) (*sql.DB, error) {
	db, err := core.OpenSQLiteDB(filepath.Join(paths.ConfigDir, "organize.db"), core.SQLiteBusyLongMS)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS organize_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			provider TEXT NOT NULL DEFAULT '115',
			file_id INTEGER NOT NULL,
			provider_file_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL,
			parent_id INTEGER NOT NULL,
			provider_parent_id TEXT NOT NULL DEFAULT '',
			path TEXT NOT NULL,
			sha1 TEXT NOT NULL,
			size INTEGER NOT NULL,
			status TEXT NOT NULL,
			type TEXT NOT NULL,
			category TEXT NOT NULL,
			target_path TEXT NOT NULL,
			new_name TEXT NOT NULL,
			new_dir_name TEXT NOT NULL,
			new_season_name TEXT NOT NULL,
			season_num INTEGER NOT NULL,
			episode_num INTEGER NOT NULL,
			tmdb_id TEXT NOT NULL,
			video_info TEXT NOT NULL,
			tmdb_info TEXT NOT NULL,
			message TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_organize_logs_file_id ON organize_logs(file_id);
		CREATE INDEX IF NOT EXISTS idx_organize_logs_status ON organize_logs(status);
		CREATE INDEX IF NOT EXISTS idx_organize_logs_updated ON organize_logs(updated_at);

		CREATE TABLE IF NOT EXISTS organize_ai_cache (
			key TEXT PRIMARY KEY,
			input TEXT NOT NULL,
			model TEXT NOT NULL,
			result TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_organize_ai_cache_updated ON organize_ai_cache(updated_at);
	`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := core.EnsureSQLiteColumn(db, "organize_logs", "provider", "TEXT NOT NULL DEFAULT '115'"); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := core.EnsureSQLiteColumn(db, "organize_logs", "provider_file_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := core.EnsureSQLiteColumn(db, "organize_logs", "provider_parent_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_organize_logs_provider ON organize_logs(provider);`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_organize_logs_provider_file_id ON organize_logs(provider, file_id);`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_organize_logs_provider_status ON organize_logs(provider, status);`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func organizeNow() string {
	return time.Now().Format(time.DateTime)
}

func normalizeOrganizeLogProvider(provider string) string {
	return "115"
}

// Finalize the existing failure record after moving its resource directory.
func (w *organizeLogWriter) UpdateFailure(fileID int64, targetPath, message string) {
	if w == nil || w.db == nil {
		return
	}
	_, err := w.db.Exec(`UPDATE organize_logs SET target_path = CASE WHEN ? = '' THEN target_path ELSE ? END, message = message || ?, updated_at = ?
 WHERE id = (SELECT MAX(id) FROM organize_logs WHERE provider = '115' AND file_id = ?)
 AND status = 'failed'`, targetPath, targetPath, message, organizeNow(), fileID)
	w.rememberError(err)
}
