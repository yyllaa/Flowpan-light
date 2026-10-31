package service

import (
	"database/sql"
	"path/filepath"
	"strings"
	"time"

	"flowpan/app/core"
)

const (
	linkTransferStatusRunning = "running"
	linkTransferStatusSuccess = "success"
	linkTransferStatusFailed  = "failed"
	linkTransferStatusSkipped = "skipped"
)

type LinkTransferTask struct {
	ID         int64  `json:"id"`
	Type       string `json:"type"`
	RawLink    string `json:"raw_link"`
	DedupeKey  string `json:"dedupe_key"`
	TargetPath string `json:"target_path"`
	Status     string `json:"status"`
	Message    string `json:"message"`
	ShareName  string `json:"share_name"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type LinkTransferTaskPage struct {
	Tasks []LinkTransferTask `json:"tasks"`
	Total int                `json:"total"`
	Page  int                `json:"page"`
	Limit int                `json:"limit"`
}

func createLinkTransferTask(paths core.Paths, task LinkTransferTask) (LinkTransferTask, error) {
	db, err := openLinkTransferDB(paths)
	if err != nil {
		return LinkTransferTask{}, err
	}
	defer func() { _ = db.Close() }()
	now := linkTransferNow()
	task.Type = strings.TrimSpace(task.Type)
	task.RawLink = strings.TrimSpace(task.RawLink)
	task.DedupeKey = strings.TrimSpace(task.DedupeKey)
	task.TargetPath = strings.TrimSpace(task.TargetPath)
	task.Status = strings.TrimSpace(task.Status)
	task.Message = strings.TrimSpace(task.Message)
	task.ShareName = strings.TrimSpace(task.ShareName)
	if task.Status == "" {
		task.Status = linkTransferStatusRunning
	}
	task.CreatedAt = now
	task.UpdatedAt = now
	result, err := db.Exec(`
		INSERT INTO link_transfer_tasks (
			type, raw_link, dedupe_key, target_path, status, message, share_name, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, task.Type, task.RawLink, task.DedupeKey, task.TargetPath, task.Status, task.Message, task.ShareName, task.CreatedAt, task.UpdatedAt)
	if err != nil {
		return LinkTransferTask{}, err
	}
	task.ID, _ = result.LastInsertId()
	return task, nil
}

func updateLinkTransferTask(paths core.Paths, id int64, status string, message string, shareName string) (LinkTransferTask, error) {
	db, err := openLinkTransferDB(paths)
	if err != nil {
		return LinkTransferTask{}, err
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`
		UPDATE link_transfer_tasks
		SET status = ?, message = ?, share_name = ?, updated_at = ?
		WHERE id = ?
	`, strings.TrimSpace(status), strings.TrimSpace(message), strings.TrimSpace(shareName), linkTransferNow(), id); err != nil {
		return LinkTransferTask{}, err
	}
	return getLinkTransferTask(db, id)
}

func listLinkTransferTasks(paths core.Paths, page int, limit int) (LinkTransferTaskPage, error) {
	db, err := openLinkTransferDB(paths)
	if err != nil {
		return LinkTransferTaskPage{}, err
	}
	defer func() { _ = db.Close() }()
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if page <= 0 {
		page = 1
	}
	var total int
	if err := db.QueryRow(`SELECT COUNT(*) FROM link_transfer_tasks`).Scan(&total); err != nil {
		return LinkTransferTaskPage{}, err
	}
	if total > 0 {
		maxPage := (total + limit - 1) / limit
		if page > maxPage {
			page = maxPage
		}
	}
	offset := (page - 1) * limit
	rows, err := db.Query(`
		SELECT id, type, raw_link, dedupe_key, target_path, status, message, share_name, created_at, updated_at
		FROM link_transfer_tasks
		ORDER BY id DESC
		LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return LinkTransferTaskPage{}, err
	}
	defer func() { _ = rows.Close() }()
	tasks := []LinkTransferTask{}
	for rows.Next() {
		var task LinkTransferTask
		if err := rows.Scan(&task.ID, &task.Type, &task.RawLink, &task.DedupeKey, &task.TargetPath, &task.Status, &task.Message, &task.ShareName, &task.CreatedAt, &task.UpdatedAt); err != nil {
			return LinkTransferTaskPage{}, err
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return LinkTransferTaskPage{}, err
	}
	return LinkTransferTaskPage{Tasks: tasks, Total: total, Page: page, Limit: limit}, nil
}

func deleteLinkTransferTask(paths core.Paths, id int64) error {
	db, err := openLinkTransferDB(paths)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	_, err = db.Exec(`DELETE FROM link_transfer_tasks WHERE id = ?`, id)
	return err
}

func clearCompletedLinkTransferTasks(paths core.Paths) (int64, error) {
	db, err := openLinkTransferDB(paths)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	result, err := db.Exec(`
		DELETE FROM link_transfer_tasks
		WHERE status IN (?, ?, ?)
	`, linkTransferStatusSuccess, linkTransferStatusFailed, linkTransferStatusSkipped)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func linkTransferSuccessExists(paths core.Paths, dedupeKey string, legacyDedupeKey string, targetPath string) (bool, error) {
	db, err := openLinkTransferDB(paths)
	if err != nil {
		return false, err
	}
	defer func() { _ = db.Close() }()
	var count int
	dedupeKey = strings.TrimSpace(dedupeKey)
	legacyDedupeKey = strings.TrimSpace(legacyDedupeKey)
	targetPath = strings.TrimSpace(targetPath)
	if legacyDedupeKey != "" && legacyDedupeKey != dedupeKey {
		err = db.QueryRow(`
			SELECT COUNT(*)
			FROM link_transfer_tasks
			WHERE status = ? AND (
				dedupe_key = ?
				OR (dedupe_key = ? AND target_path = ?)
			)
		`, linkTransferStatusSuccess, dedupeKey, legacyDedupeKey, targetPath).Scan(&count)
		return count > 0, err
	}
	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM link_transfer_tasks
		WHERE dedupe_key = ? AND status = ?
	`, dedupeKey, linkTransferStatusSuccess).Scan(&count)
	return count > 0, err
}

func getLinkTransferTask(db *sql.DB, id int64) (LinkTransferTask, error) {
	var task LinkTransferTask
	err := db.QueryRow(`
		SELECT id, type, raw_link, dedupe_key, target_path, status, message, share_name, created_at, updated_at
		FROM link_transfer_tasks
		WHERE id = ?
	`, id).Scan(&task.ID, &task.Type, &task.RawLink, &task.DedupeKey, &task.TargetPath, &task.Status, &task.Message, &task.ShareName, &task.CreatedAt, &task.UpdatedAt)
	return task, err
}

func openLinkTransferDB(paths core.Paths) (*sql.DB, error) {
	db, err := core.OpenSQLiteDB(filepath.Join(paths.ConfigDir, "link_transfer.db"), core.SQLiteBusyNormalMS)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS link_transfer_tasks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			type TEXT NOT NULL,
			raw_link TEXT NOT NULL,
			dedupe_key TEXT NOT NULL,
			target_path TEXT NOT NULL,
			status TEXT NOT NULL,
			message TEXT NOT NULL,
			share_name TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_link_transfer_tasks_dedupe
		ON link_transfer_tasks(dedupe_key, status);
		CREATE INDEX IF NOT EXISTS idx_link_transfer_tasks_dedupe_target
		ON link_transfer_tasks(dedupe_key, target_path, status);
		CREATE INDEX IF NOT EXISTS idx_link_transfer_tasks_updated
		ON link_transfer_tasks(updated_at);
		CREATE INDEX IF NOT EXISTS idx_link_transfer_tasks_status
		ON link_transfer_tasks(status);
	`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func linkTransferNow() string {
	return time.Now().Format(time.DateTime)
}
