package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/pluginjobs"
)

const (
	pluginTaskHistoryLimit = 80
	pluginTaskQueueTimeout = 5 * time.Minute
)

type pluginTaskRecord struct {
	ID         string `json:"id"`
	PluginID   string `json:"plugin_id"`
	ActionID   string `json:"action_id"`
	Label      string `json:"label,omitempty"`
	Status     string `json:"status"`
	Message    string `json:"message,omitempty"`
	HTTPStatus int    `json:"http_status,omitempty"`
	APICode    int    `json:"api_code,omitempty"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

func (s *server) handlePluginRegistryTasks(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	writeAPIOK(w, map[string]any{
		"tasks":   s.pluginTaskSnapshot(r.URL.Query().Get("plugin_id")),
		"running": s.pluginActionRunningSnapshot(),
	})
}

func (s *server) beginPluginTask(pluginID string, actionID string, label string) (pluginTaskRecord, bool) {
	key := pluginActionKey(pluginID, actionID)
	now := time.Now()
	s.pluginTaskMu.Lock()
	defer s.pluginTaskMu.Unlock()
	if s.pluginActionRunning == nil {
		s.pluginActionRunning = map[string]string{}
	}
	if s.pluginActionRunning[key] != "" {
		return pluginTaskRecord{}, false
	}
	s.pluginTaskSeq++
	task := pluginTaskRecord{
		ID:        strconv.FormatInt(now.UnixNano(), 36) + "-" + strconv.FormatInt(s.pluginTaskSeq, 36),
		PluginID:  strings.TrimSpace(pluginID),
		ActionID:  strings.TrimSpace(actionID),
		Label:     strings.TrimSpace(label),
		Status:    "queued",
		StartedAt: now.Format(time.RFC3339),
	}
	s.pluginActionRunning[key] = task.ID
	s.pluginTasks = append([]pluginTaskRecord{task}, s.pluginTasks...)
	if len(s.pluginTasks) > pluginTaskHistoryLimit {
		s.pluginTasks = s.pluginTasks[:pluginTaskHistoryLimit]
	}
	if err := s.persistPluginTask(task); err != nil {
		s.appendRuntimeLog("[plugin][task] persist create failed plugin=%s action=%s err=%v", task.PluginID, task.ActionID, err)
	}
	return task, true
}

func (s *server) acquirePluginTaskSlot(ctx context.Context, taskID string) bool {
	if s.pluginTaskSem == nil {
		s.pluginTaskSem = make(chan struct{}, 3)
	}
	if err := ctx.Err(); err != nil {
		s.failPluginTask(taskID, "plugin task canceled: "+err.Error())
		return false
	}
	queueCtx, cancel := context.WithTimeout(ctx, pluginTaskQueueTimeout)
	defer cancel()
	select {
	case <-queueCtx.Done():
		s.failPluginTask(taskID, "plugin task queue timeout")
		return false
	default:
	}
	select {
	case s.pluginTaskSem <- struct{}{}:
		s.setPluginTaskRunning(taskID)
		return true
	case <-queueCtx.Done():
		s.failPluginTask(taskID, "插件任务排队超时")
		return false
	}
}

func (s *server) releasePluginTaskSlot() {
	if s.pluginTaskSem == nil {
		return
	}
	select {
	case <-s.pluginTaskSem:
	default:
	}
}

func (s *server) setPluginTaskRunning(taskID string) {
	s.pluginTaskMu.Lock()
	defer s.pluginTaskMu.Unlock()
	for index := range s.pluginTasks {
		if s.pluginTasks[index].ID == taskID {
			s.pluginTasks[index].Status = "running"
			if err := s.persistPluginTask(s.pluginTasks[index]); err != nil {
				s.appendRuntimeLog("[plugin][task] persist running failed id=%s err=%v", taskID, err)
			}
			return
		}
	}
}

func (s *server) finishPluginTask(taskID string, httpStatus int, body []byte) {
	now := time.Now()
	status := "success"
	message := ""
	apiCode := 0
	var response cloudResponse
	if err := json.Unmarshal(body, &response); err == nil {
		apiCode = response.Code
		message = strings.TrimSpace(response.Msg)
		if response.Code != 0 && response.Code != http.StatusOK {
			status = "failed"
		}
	}
	if httpStatus < 200 || httpStatus >= 300 {
		status = "failed"
	}

	s.pluginTaskMu.Lock()
	defer s.pluginTaskMu.Unlock()
	for index := range s.pluginTasks {
		if s.pluginTasks[index].ID != taskID {
			continue
		}
		startedAt, _ := time.Parse(time.RFC3339, s.pluginTasks[index].StartedAt)
		s.pluginTasks[index].Status = status
		s.pluginTasks[index].Message = message
		s.pluginTasks[index].HTTPStatus = httpStatus
		s.pluginTasks[index].APICode = apiCode
		s.pluginTasks[index].FinishedAt = now.Format(time.RFC3339)
		if !startedAt.IsZero() {
			s.pluginTasks[index].DurationMS = now.Sub(startedAt).Milliseconds()
		}
		delete(s.pluginActionRunning, pluginActionKey(s.pluginTasks[index].PluginID, s.pluginTasks[index].ActionID))
		if err := s.persistPluginTask(s.pluginTasks[index]); err != nil {
			s.appendRuntimeLog("[plugin][task] persist finish failed id=%s err=%v", taskID, err)
		}
		return
	}
}

func (s *server) failPluginTask(taskID string, message string) {
	body, _ := json.Marshal(cloudResponse{Code: 400, Msg: strings.TrimSpace(message)})
	s.finishPluginTask(taskID, http.StatusOK, body)
}

func (s *server) pluginTaskSnapshot(pluginID string) []pluginTaskRecord {
	jobs, historyErr := pluginjobs.History(context.Background(), filepath.Join(s.paths.ConfigDir, "plugin_tasks.db"), pluginID)
	if historyErr == nil && len(jobs) > 0 {
		out := []pluginTaskRecord{}
		for _, j := range jobs {
			out = append(out, pluginTaskRecord{ID: j.ID, PluginID: j.PluginID, ActionID: j.ActionID, Label: j.Label, Status: j.Status, Message: j.Message, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt})
		}
		return out
	}

	pluginID = strings.TrimSpace(pluginID)
	persisted, err := s.listPersistedPluginTasks(pluginID, pluginTaskHistoryLimit)
	if err == nil {
		return persisted
	}
	s.appendRuntimeLogThrottled("plugin-task-list", "[plugin][task] list persisted failed err=%v", err)
	s.pluginTaskMu.Lock()
	defer s.pluginTaskMu.Unlock()
	result := make([]pluginTaskRecord, 0, len(s.pluginTasks))
	for _, task := range s.pluginTasks {
		if pluginID != "" && task.PluginID != pluginID {
			continue
		}
		result = append(result, task)
	}
	return result
}

func (s *server) pluginActionRunningSnapshot() map[string]string {
	s.pluginTaskMu.Lock()
	defer s.pluginTaskMu.Unlock()
	result := make(map[string]string, len(s.pluginActionRunning))
	for key, id := range s.pluginActionRunning {
		result[key] = id
	}
	return result
}

func pluginActionKey(pluginID string, actionID string) string {
	return strings.TrimSpace(pluginID) + ":" + strings.TrimSpace(actionID)
}

func (s *server) recoverPluginTasks() {
	if err := s.removeObsoletePluginTasks(); err != nil {
		s.appendRuntimeLog("[plugin][task] cleanup obsolete tasks failed err=%v", err)
	}
	if err := s.recoverPersistedPluginTasks(); err != nil {
		s.appendRuntimeLog("[plugin][task] recover failed err=%v", err)
	}
}

func (s *server) removeObsoletePluginTasks() error {
	return nil
}

func (s *server) openPluginTaskDB() (*sql.DB, error) {
	db, err := core.OpenSQLiteDB(filepath.Join(s.paths.ConfigDir, "plugin_tasks.db"), core.SQLiteBusyNormalMS)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS plugin_tasks (
			id TEXT PRIMARY KEY,
			plugin_id TEXT NOT NULL,
			action_id TEXT NOT NULL,
			label TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			message TEXT NOT NULL DEFAULT '',
			http_status INTEGER NOT NULL DEFAULT 0,
			api_code INTEGER NOT NULL DEFAULT 0,
			started_at TEXT NOT NULL,
			finished_at TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_plugin_tasks_started ON plugin_tasks(started_at);
		CREATE INDEX IF NOT EXISTS idx_plugin_tasks_plugin ON plugin_tasks(plugin_id, started_at);
		CREATE INDEX IF NOT EXISTS idx_plugin_tasks_status ON plugin_tasks(status);
	`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func (s *server) persistPluginTask(task pluginTaskRecord) error {
	db, err := s.openPluginTaskDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	updatedAt := time.Now().Format(time.RFC3339)
	_, err = db.Exec(`
		INSERT INTO plugin_tasks (
			id, plugin_id, action_id, label, status, message, http_status, api_code,
			started_at, finished_at, duration_ms, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			plugin_id = excluded.plugin_id,
			action_id = excluded.action_id,
			label = excluded.label,
			status = excluded.status,
			message = excluded.message,
			http_status = excluded.http_status,
			api_code = excluded.api_code,
			started_at = excluded.started_at,
			finished_at = excluded.finished_at,
			duration_ms = excluded.duration_ms,
			updated_at = excluded.updated_at
	`, task.ID, task.PluginID, task.ActionID, task.Label, task.Status, task.Message, task.HTTPStatus, task.APICode, task.StartedAt, task.FinishedAt, task.DurationMS, updatedAt)
	return err
}

func (s *server) listPersistedPluginTasks(pluginID string, limit int) ([]pluginTaskRecord, error) {
	db, err := s.openPluginTaskDB()
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	if limit <= 0 || limit > 200 {
		limit = pluginTaskHistoryLimit
	}
	query := `
		SELECT id, plugin_id, action_id, label, status, message, http_status, api_code,
		       started_at, finished_at, duration_ms
		FROM plugin_tasks
	`
	args := []any{}
	if strings.TrimSpace(pluginID) != "" {
		query += ` WHERE plugin_id = ?`
		args = append(args, strings.TrimSpace(pluginID))
	}
	query += ` ORDER BY started_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	tasks := []pluginTaskRecord{}
	for rows.Next() {
		var task pluginTaskRecord
		if err := rows.Scan(&task.ID, &task.PluginID, &task.ActionID, &task.Label, &task.Status, &task.Message, &task.HTTPStatus, &task.APICode, &task.StartedAt, &task.FinishedAt, &task.DurationMS); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func (s *server) recoverPersistedPluginTasks() error {
	db, err := s.openPluginTaskDB()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	now := time.Now().Format(time.RFC3339)
	result, err := db.Exec(`
		UPDATE plugin_tasks
		SET status = 'interrupted',
		    message = CASE
		        WHEN TRIM(COALESCE(message, '')) = '' THEN '服务重启中断'
		        ELSE '服务重启中断：' || message
		    END,
		    finished_at = ?,
		    updated_at = ?
		WHERE status IN ('queued', 'running')
	`, now, now)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected > 0 {
		s.appendRuntimeLog("[plugin][task] recovered interrupted tasks=%d", affected)
	}
	if err := prunePersistedPluginTasks(db, 500); err != nil {
		return fmt.Errorf("prune plugin tasks: %w", err)
	}
	return nil
}

func prunePersistedPluginTasks(db *sql.DB, keep int) error {
	if keep <= 0 {
		keep = 500
	}
	_, err := db.Exec(`
		DELETE FROM plugin_tasks
		WHERE id NOT IN (
			SELECT id FROM plugin_tasks ORDER BY started_at DESC LIMIT ?
		)
	`, keep)
	return err
}
