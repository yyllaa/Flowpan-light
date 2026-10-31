package core

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

type Sub115PlaybackCacheEntry struct {
	SubUserID      int64
	ReceivePath    string
	SourcePickcode string
	SourceSHA1     string
	SourceSize     int64
	SourceName     string
	SubPickcode    string
	SubFileID      int64
	CreatedAt      int64
	UpdatedAt      int64
}

func GetSub115PlaybackCache(paths Paths, subUserID int64, receivePath string, sourcePickcode string) (Sub115PlaybackCacheEntry, bool, error) {
	db, err := openConfigDB(paths)
	if err != nil {
		return Sub115PlaybackCacheEntry{}, false, err
	}
	defer func() { _ = db.Close() }()
	if err := ensureSub115PlaybackCacheTable(db); err != nil {
		return Sub115PlaybackCacheEntry{}, false, err
	}
	var entry Sub115PlaybackCacheEntry
	err = db.QueryRow(
		`SELECT sub_user_id, receive_path, source_pickcode, source_sha1, source_size, source_name,
		        sub_pickcode, sub_file_id, created_at, updated_at
		   FROM sub115_playback_cache
		  WHERE sub_user_id = ? AND receive_path = ? AND source_pickcode = ?`,
		subUserID,
		cleanCacheText(receivePath),
		strings.ToLower(strings.TrimSpace(sourcePickcode)),
	).Scan(
		&entry.SubUserID,
		&entry.ReceivePath,
		&entry.SourcePickcode,
		&entry.SourceSHA1,
		&entry.SourceSize,
		&entry.SourceName,
		&entry.SubPickcode,
		&entry.SubFileID,
		&entry.CreatedAt,
		&entry.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Sub115PlaybackCacheEntry{}, false, nil
		}
		return Sub115PlaybackCacheEntry{}, false, err
	}
	return entry, true, nil
}

func SaveSub115PlaybackCache(paths Paths, entry Sub115PlaybackCacheEntry) error {
	entry.SubUserID = max(entry.SubUserID, int64(0))
	entry.ReceivePath = cleanCacheText(entry.ReceivePath)
	entry.SourcePickcode = strings.ToLower(strings.TrimSpace(entry.SourcePickcode))
	entry.SourceSHA1 = strings.ToUpper(strings.TrimSpace(entry.SourceSHA1))
	entry.SourceName = strings.TrimSpace(entry.SourceName)
	entry.SubPickcode = strings.ToLower(strings.TrimSpace(entry.SubPickcode))
	if entry.SubUserID == 0 || entry.ReceivePath == "" || entry.SourcePickcode == "" || entry.SubPickcode == "" {
		return nil
	}
	now := time.Now().Unix()
	if entry.CreatedAt <= 0 {
		entry.CreatedAt = now
	}
	entry.UpdatedAt = now

	db, err := openConfigDB(paths)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := ensureSub115PlaybackCacheTable(db); err != nil {
		return err
	}
	_, err = db.Exec(
		`INSERT INTO sub115_playback_cache
		 (sub_user_id, receive_path, source_pickcode, source_sha1, source_size, source_name,
		  sub_pickcode, sub_file_id, created_at, updated_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(sub_user_id, receive_path, source_pickcode) DO UPDATE SET
		   source_sha1 = excluded.source_sha1,
		   source_size = excluded.source_size,
		   source_name = excluded.source_name,
		   sub_pickcode = excluded.sub_pickcode,
		   sub_file_id = excluded.sub_file_id,
		   updated_at = excluded.updated_at`,
		entry.SubUserID,
		entry.ReceivePath,
		entry.SourcePickcode,
		entry.SourceSHA1,
		entry.SourceSize,
		entry.SourceName,
		entry.SubPickcode,
		entry.SubFileID,
		entry.CreatedAt,
		entry.UpdatedAt,
	)
	return err
}

func DeleteSub115PlaybackCache(paths Paths, subUserID int64, receivePath string, sourcePickcode string) error {
	db, err := openConfigDB(paths)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if err := ensureSub115PlaybackCacheTable(db); err != nil {
		return err
	}
	_, err = db.Exec(
		`DELETE FROM sub115_playback_cache
		  WHERE sub_user_id = ? AND receive_path = ? AND source_pickcode = ?`,
		subUserID,
		cleanCacheText(receivePath),
		strings.ToLower(strings.TrimSpace(sourcePickcode)),
	)
	return err
}

func ensureSub115PlaybackCacheTable(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS sub115_playback_cache (
			sub_user_id INTEGER NOT NULL,
			receive_path TEXT NOT NULL,
			source_pickcode TEXT NOT NULL,
			source_sha1 TEXT NOT NULL,
			source_size INTEGER NOT NULL,
			source_name TEXT NOT NULL,
			sub_pickcode TEXT NOT NULL,
			sub_file_id INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (sub_user_id, receive_path, source_pickcode)
		);
		CREATE INDEX IF NOT EXISTS idx_sub115_playback_cache_updated_at
			ON sub115_playback_cache(updated_at);
	`)
	return err
}

func cleanCacheText(value string) string {
	return strings.TrimSpace(value)
}
