package service

import (
	"database/sql"
	"encoding/json"
	"flowpan/app/core"
	"path/filepath"
	"strconv"
	"strings"
)

func createInteractionTask(paths core.Paths, task InteractionTask) (InteractionTask, error) {
	db, err := openInteractionDB(paths)
	if err != nil {
		return InteractionTask{}, err
	}
	defer func() { _ = db.Close() }()
	now := linkTransferNow()
	task.CreatedAt = now
	task.UpdatedAt = now
	if task.Status == "" {
		task.Status = interactionStatusQueued
	}
	result, err := db.Exec(`
		INSERT INTO interaction_tasks (
			channel, sender, raw_text, parsed_json, target_path, status, stage, message,
			link_transfer_task_id, result_mode, error_reason, organize_json, strm_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, task.Channel, task.Sender, task.RawText, task.ParsedJSON, task.TargetPath, task.Status, task.Stage, task.Message, task.LinkTransferTaskID, task.ResultMode, task.ErrorReason, task.OrganizeJSON, task.StrmJSON, task.CreatedAt, task.UpdatedAt)
	if err != nil {
		return InteractionTask{}, err
	}
	task.ID, _ = result.LastInsertId()
	return task, nil
}

func updateInteractionTask(paths core.Paths, id int64, status string, stage string, message string, linkTaskID int64, resultMode string, errorReason string, organizeJSON string, strmJSON string) (InteractionTask, error) {
	db, err := openInteractionDB(paths)
	if err != nil {
		return InteractionTask{}, err
	}
	defer func() { _ = db.Close() }()
	_, err = db.Exec(`
		UPDATE interaction_tasks
		SET status = ?, stage = ?, message = ?, link_transfer_task_id = ?,
		    result_mode = COALESCE(NULLIF(?, ''), result_mode),
		    error_reason = COALESCE(NULLIF(?, ''), error_reason),
		    organize_json = COALESCE(NULLIF(?, ''), organize_json),
		    strm_json = COALESCE(NULLIF(?, ''), strm_json),
		    updated_at = ?
		WHERE id = ?
	`, status, stage, message, linkTaskID, resultMode, errorReason, organizeJSON, strmJSON, linkTransferNow(), id)
	if err != nil {
		return InteractionTask{}, err
	}
	return getInteractionTask(db, id)
}

func listInteractionTasks(paths core.Paths, limit int) ([]InteractionTask, error) {
	db, err := openInteractionDB(paths)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := db.Query(`
		SELECT id, channel, sender, raw_text, parsed_json, target_path, status, stage, message,
		       link_transfer_task_id, result_mode, error_reason, organize_json, strm_json, created_at, updated_at
		FROM interaction_tasks
		ORDER BY id DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var tasks []InteractionTask
	for rows.Next() {
		var task InteractionTask
		if err := rows.Scan(&task.ID, &task.Channel, &task.Sender, &task.RawText, &task.ParsedJSON, &task.TargetPath, &task.Status, &task.Stage, &task.Message, &task.LinkTransferTaskID, &task.ResultMode, &task.ErrorReason, &task.OrganizeJSON, &task.StrmJSON, &task.CreatedAt, &task.UpdatedAt); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func getInteractionTask(db *sql.DB, id int64) (InteractionTask, error) {
	var task InteractionTask
	err := db.QueryRow(`
		SELECT id, channel, sender, raw_text, parsed_json, target_path, status, stage, message,
		       link_transfer_task_id, result_mode, error_reason, organize_json, strm_json, created_at, updated_at
		FROM interaction_tasks
		WHERE id = ?
	`, id).Scan(&task.ID, &task.Channel, &task.Sender, &task.RawText, &task.ParsedJSON, &task.TargetPath, &task.Status, &task.Stage, &task.Message, &task.LinkTransferTaskID, &task.ResultMode, &task.ErrorReason, &task.OrganizeJSON, &task.StrmJSON, &task.CreatedAt, &task.UpdatedAt)
	return task, err
}

func openInteractionDB(paths core.Paths) (*sql.DB, error) {
	db, err := core.OpenSQLiteDB(filepath.Join(paths.ConfigDir, "interaction.db"), core.SQLiteBusyNormalMS)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS interaction_tasks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			channel TEXT NOT NULL,
			sender TEXT NOT NULL,
			raw_text TEXT NOT NULL,
			parsed_json TEXT NOT NULL,
			target_path TEXT NOT NULL,
			status TEXT NOT NULL,
			stage TEXT NOT NULL,
			message TEXT NOT NULL,
			link_transfer_task_id INTEGER NOT NULL DEFAULT 0,
			result_mode TEXT NOT NULL DEFAULT '',
			error_reason TEXT NOT NULL DEFAULT '',
			organize_json TEXT NOT NULL DEFAULT '',
			strm_json TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_interaction_tasks_updated ON interaction_tasks(updated_at);
		CREATE INDEX IF NOT EXISTS idx_interaction_tasks_status ON interaction_tasks(status);
		CREATE TABLE IF NOT EXISTS interaction_state (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);
	`); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := core.EnsureSQLiteColumn(db, "interaction_tasks", "result_mode", "TEXT NOT NULL DEFAULT ''"); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := core.EnsureSQLiteColumn(db, "interaction_tasks", "error_reason", "TEXT NOT NULL DEFAULT ''"); err != nil {
		_ = db.Close()
		return nil, err
	}
	var recoverErr error
	interactionRecoverOnce.Do(func() {
		recoverErr = recoverInterruptedInteractionTasks(db)
	})
	if recoverErr != nil {
		_ = db.Close()
		return nil, recoverErr
	}
	return db, nil
}

func recoverInterruptedInteractionTasks(db *sql.DB) error {
	now := linkTransferNow()
	_, err := db.Exec(`
		UPDATE interaction_tasks
		SET status = ?,
		    stage = 'interrupted',
		    message = CASE
		        WHEN TRIM(COALESCE(message, '')) = '' THEN '服务重启中断'
		        ELSE '服务重启中断：' || message
		    END,
		    result_mode = CASE
		        WHEN TRIM(COALESCE(result_mode, '')) = '' THEN 'interrupted'
		        ELSE result_mode
		    END,
		    error_reason = CASE
		        WHEN TRIM(COALESCE(error_reason, '')) = '' THEN '服务重启中断'
		        ELSE error_reason
		    END,
		    updated_at = ?
		WHERE status = ?
	`, interactionStatusInterrupted, now, interactionStatusRunning)
	return err
}

func saveInteractionState(paths core.Paths, key string, value string) error {
	db, err := openInteractionDB(paths)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	_, err = db.Exec(`INSERT INTO interaction_state(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func loadInteractionState(paths core.Paths, key string) string {
	db, err := openInteractionDB(paths)
	if err != nil {
		return ""
	}
	defer func() { _ = db.Close() }()
	var value string
	if err := db.QueryRow(`SELECT value FROM interaction_state WHERE key = ?`, key).Scan(&value); err != nil {
		return ""
	}
	return value
}

func interactionTelegramLastUpdate(paths core.Paths) int64 {
	value, _ := strconv.ParseInt(loadInteractionState(paths, "telegram_last_update_id"), 10, 64)
	return value
}

func getLinkTransferTaskByID(paths core.Paths, id int64) (LinkTransferTask, error) {
	db, err := openLinkTransferDB(paths)
	if err != nil {
		return LinkTransferTask{}, err
	}
	defer func() { _ = db.Close() }()
	return getLinkTransferTask(db, id)
}

func firstLinkTransferTaskID(tasks []LinkTransferTask) int64 {
	for _, task := range tasks {
		if task.ID > 0 {
			return task.ID
		}
	}
	return 0
}

func splitCSV(value string) []string {
	var result []string
	for _, item := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == '\n' || r == ';' || r == '，' }) {
		item = strings.TrimSpace(item)
		if item != "" {
			result = append(result, item)
		}
	}
	return result
}

func csvContains(value string, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return false
	}
	for _, item := range splitCSV(value) {
		if strings.EqualFold(item, want) {
			return true
		}
	}
	return false
}

func recipientListContains(value string, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return false
	}
	for _, item := range strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == '\n' || r == ';' || r == '，' || r == '|'
	}) {
		item = strings.TrimSpace(item)
		if item == "@all" || strings.EqualFold(item, want) {
			return true
		}
	}
	return false
}

func interactionNeedsDeptLookup(allowList string) bool {
	for _, item := range splitCSV(allowList) {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(item)), "dept:") {
			return true
		}
	}
	return false
}

func jsonCompact(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(data)
}
