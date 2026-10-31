// Package pluginjobs owns the durable plugin queue in plugin_tasks.db.
package pluginjobs

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flowpan/app/core"
	"flowpan/app/pluginapi"
	"fmt"
	"sync"
	"time"
)

type Job struct {
	ID          string             `json:"id"`
	PluginID    string             `json:"plugin_id"`
	ActionID    string             `json:"action_id"`
	Label       string             `json:"label"`
	Version     string             `json:"version"`
	Status      string             `json:"status"`
	Message     string             `json:"message"`
	StartedAt   string             `json:"started_at"`
	FinishedAt  string             `json:"finished_at,omitempty"`
	Attempt     int                `json:"attempt"`
	Cancellable bool               `json:"cancellable"`
	ParentID    string             `json:"parent_id,omitempty"`
	Progress    pluginapi.Progress `json:"progress"`
	Result      *pluginapi.Result  `json:"result,omitempty"`
	Request     pluginapi.Request  `json:"-"`
	Action      pluginapi.Action   `json:"-"`
	Key         string             `json:"-"`
}
type Executor func(context.Context, pluginapi.Request) (pluginapi.Result, error)
type Queue struct {
	db      *sql.DB
	ctx     context.Context
	cancel  context.CancelFunc
	execute Executor
	mu      sync.Mutex
	active  map[string]context.CancelFunc
	plugins map[string]bool
	paused  map[string]bool
	wg      sync.WaitGroup
	wake    chan struct{}
}

func Open(parent context.Context, filename string, execute Executor) (*Queue, error) {
	db, e := core.OpenSQLiteDB(filename, core.SQLiteBusyLongMS)
	if e != nil {
		return nil, e
	}
	_, e = db.Exec(`CREATE TABLE IF NOT EXISTS plugin_job_keys(key TEXT PRIMARY KEY,job_id TEXT NOT NULL); CREATE TABLE IF NOT EXISTS plugin_jobs(id TEXT PRIMARY KEY,plugin_id TEXT NOT NULL,status TEXT NOT NULL,dedupe TEXT UNIQUE,record TEXT NOT NULL,created_at TEXT NOT NULL); CREATE INDEX IF NOT EXISTS idx_plugin_jobs_status ON plugin_jobs(status,created_at);`)
	if e != nil {
		db.Close()
		return nil, e
	}
	ctx, cancel := context.WithCancel(parent)
	q := &Queue{db: db, ctx: ctx, cancel: cancel, execute: execute, active: map[string]context.CancelFunc{}, plugins: map[string]bool{}, paused: map[string]bool{}, wake: make(chan struct{}, 1)}
	if e = q.recover(); e != nil {
		cancel()
		db.Close()
		return nil, e
	}
	q.wg.Add(1)
	go q.loop()
	return q, nil
}
func (q *Queue) Close() { q.cancel(); q.wg.Wait(); q.db.Close() }
func (q *Queue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}
func (q *Queue) Submit(ctx context.Context, r pluginapi.Request, a pluginapi.Action, key string) (Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.paused[r.PluginID] {
		return Job{}, fmt.Errorf("插件正在更新，请稍后再试")
	}
	return q.submit(ctx, r, a, key, "", 1)
}
func (q *Queue) submit(ctx context.Context, r pluginapi.Request, a pluginapi.Action, key, parent string, attempt int) (Job, error) {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return Job{}, e
	}
	id := "plugin_" + hex.EncodeToString(b)
	r.TaskID = id
	j := Job{ID: id, PluginID: r.PluginID, ActionID: r.ActionID, Version: r.Version, Label: a.Label, Cancellable: a.Cancellable, Status: "queued", StartedAt: time.Now().UTC().Format(time.RFC3339Nano), Request: r, Action: a, Key: key, Attempt: attempt, ParentID: parent}
	raw, _ := json.Marshal(struct {
		Job
		Request pluginapi.Request `json:"request"`
		Action  pluginapi.Action  `json:"action"`
		Key     string            `json:"key"`
	}{j, r, a, key})
	var k any
	if key != "" {
		k = key
	}

	tx, e := q.db.BeginTx(ctx, nil)
	if e != nil {
		return Job{}, e
	}
	defer tx.Rollback()
	if key != "" {
		res, e := tx.ExecContext(ctx, `INSERT OR IGNORE INTO plugin_job_keys(key,job_id) VALUES(?,?)`, key, id)
		if e != nil {
			return Job{}, e
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			var previous string
			if e = tx.QueryRowContext(ctx, `SELECT job_id FROM plugin_job_keys WHERE key=?`, key).Scan(&previous); e != nil {
				return Job{}, e
			}
			tx.Rollback()
			j, e := q.Get(ctx, previous)
			if errors.Is(e, sql.ErrNoRows) {
				return Job{ID: previous, Status: "success"}, nil
			}
			return j, e
		}
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO plugin_jobs(id,plugin_id,status,dedupe,record,created_at) VALUES(?,?,?,?,?,?)`, id, r.PluginID, j.Status, k, string(raw), j.StartedAt); e != nil {
		return Job{}, e
	}
	if e = tx.Commit(); e != nil {
		return Job{}, e
	}

	q.signal()
	return j, nil
}
func decode(raw string) (Job, error) {
	var v struct {
		Job
		Request pluginapi.Request `json:"request"`
		Action  pluginapi.Action  `json:"action"`
		Key     string            `json:"key"`
	}
	e := json.Unmarshal([]byte(raw), &v)
	v.Job.Request = v.Request
	v.Job.Action = v.Action
	v.Job.Cancellable = v.Action.Cancellable
	v.Job.Key = v.Key
	return v.Job, e
}
func encode(j Job) string {
	b, _ := json.Marshal(struct {
		Job
		Request pluginapi.Request `json:"request"`
		Action  pluginapi.Action  `json:"action"`
		Key     string            `json:"key"`
	}{j, j.Request, j.Action, j.Key})
	return string(b)
}
func (q *Queue) Get(ctx context.Context, id string) (Job, error) {
	var raw string
	e := q.db.QueryRowContext(ctx, `SELECT record FROM plugin_jobs WHERE id=?`, id).Scan(&raw)
	if e != nil {
		return Job{}, e
	}
	return decode(raw)
}
func (q *Queue) List(ctx context.Context, plugin string, limit, offset int) ([]Job, int, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := ""
	args := []any{}
	if plugin != "" {
		where = " WHERE plugin_id=?"
		args = append(args, plugin)
	}
	var total int
	if e := q.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM plugin_jobs`+where, args...).Scan(&total); e != nil {
		return nil, 0, e
	}
	args = append(args, limit, offset)
	rows, e := q.db.QueryContext(ctx, `SELECT record FROM plugin_jobs`+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, args...)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		var raw string
		if e = rows.Scan(&raw); e != nil {
			return nil, 0, e
		}
		j, e := decode(raw)
		if e != nil {
			return nil, 0, e
		}
		out = append(out, j)
	}
	return out, total, rows.Err()
}
func (q *Queue) save(ctx context.Context, j Job) error {
	_, e := q.db.ExecContext(ctx, `UPDATE plugin_jobs SET status=?,record=? WHERE id=?`, j.Status, encode(j), j.ID)
	return e
}
func (q *Queue) recover() error {
	var jobs []Job
	// Recovery must cover all active jobs, irrespective of history pagination.
	rows, e := q.db.QueryContext(q.ctx, `SELECT record FROM plugin_jobs WHERE status IN ('running','cancelling')`)
	if e != nil {
		return e
	}
	jobs = nil
	for rows.Next() {
		var raw string
		if e = rows.Scan(&raw); e != nil {
			rows.Close()
			return e
		}
		j, e := decode(raw)
		if e != nil {
			rows.Close()
			return e
		}
		jobs = append(jobs, j)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, j := range jobs {
		if j.Status == "cancelling" {
			j.Status = "cancelled"
			j.Message = "任务已取消"
		} else if j.Action.Kind == "probe" && j.Action.Idempotent && j.Attempt < 3 {
			j.Status = "queued"
			j.Attempt++
			j.Message = "服务重启后恢复"
		} else {
			j.Status = "attention"
			j.Message = "服务重启，执行结果待核验"
		}
		if j.Status != "queued" {
			j.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		}
		if e = q.save(q.ctx, j); e != nil {
			return e
		}
	}
	return nil
}
func (q *Queue) loop() {
	defer q.wg.Done()
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-q.ctx.Done():
			return
		case <-q.wake:
		case <-t.C:
		}
		q.dispatch()
	}
}
func (q *Queue) dispatch() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.active) >= 3 {
		return
	}
	rows, e := q.db.QueryContext(q.ctx, `SELECT record FROM plugin_jobs WHERE status='queued' ORDER BY created_at LIMIT 200`)
	if e != nil {
		return
	}
	jobs := []Job{}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			j, e := decode(raw)
			if e == nil {
				jobs = append(jobs, j)
			}
		}
	}
	rows.Close()
	for _, j := range jobs {
		if len(q.active) >= 3 {
			break
		}
		if q.plugins[j.PluginID] || q.paused[j.PluginID] {
			continue
		}
		secs := j.Action.TimeoutSeconds
		if secs <= 0 {
			secs = 120
		}
		if secs > 1800 {
			secs = 1800
		}
		ctx, cancel := context.WithTimeout(q.ctx, time.Duration(secs)*time.Second)
		j.Status = "running"
		if q.save(q.ctx, j) != nil {
			cancel()
			continue
		}
		q.active[j.ID] = cancel
		q.plugins[j.PluginID] = true
		q.wg.Add(1)
		go q.run(ctx, cancel, j)
	}
}
func (q *Queue) run(ctx context.Context, cancel context.CancelFunc, j Job) {
	defer q.wg.Done()
	defer cancel()
	defer func() { q.mu.Lock(); delete(q.active, j.ID); delete(q.plugins, j.PluginID); q.mu.Unlock(); q.signal() }()
	ctx = pluginapi.WithRequest(ctx, j.Request)
	ctx = pluginapi.WithProgress(ctx, func(p pluginapi.Progress) error {
		if p.Total < 0 || p.Done < 0 || len(p.Checkpoint) > 64<<10 {
			return fmt.Errorf("invalid progress")
		}
		if p.Total > 0 {
			p.Percent = 100 * float64(p.Done) / float64(p.Total)
		}
		if p.Percent < 0 {
			p.Percent = 0
		}
		if p.Percent > 100 {
			p.Percent = 100
		}
		q.mu.Lock()
		defer q.mu.Unlock()
		v, e := q.Get(ctx, j.ID)
		if e != nil {
			return e
		}
		v.Progress = p
		return q.save(ctx, v)
	})
	result, err := invoke(ctx, q.execute, j.Request)
	q.mu.Lock()
	defer q.mu.Unlock()
	v, e := q.Get(context.Background(), j.ID)
	if e != nil {
		return
	}
	j.Progress = v.Progress
	// Leave active state on shutdown for the recovery policy, never replay writes.
	if q.ctx.Err() != nil {
		return
	}
	j.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	j.Status = "success"
	j.Message = result.Message
	j.Result = &result
	if err != nil || result.Failed {
		j.Status = "failed"
		if err != nil {
			j.Message = err.Error()
		}
	}
	if v.Status == "cancelling" || errors.Is(err, context.Canceled) {
		j.Status = "cancelled"
		j.Message = "任务已取消"
	}
	if j.Status == "success" {
		j.Progress.Percent = 100
	}
	tx, e := q.db.Begin()
	if e != nil {
		return
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`UPDATE plugin_jobs SET status=?,record=? WHERE id=?`, j.Status, encode(j), j.ID); e != nil {
		return
	}
	// Event-triggered tasks do not recursively emit task-completed events.
	if j.Request.Event == nil {
		if e = core.AppendPluginOutbox(context.Background(), tx, "task.completed", j.ID, j.Request.Scope, map[string]any{"task_id": j.ID, "plugin_id": j.PluginID, "status": j.Status}); e != nil {
			return
		}
	}
	_ = tx.Commit()
}
func invoke(ctx context.Context, f Executor, r pluginapi.Request) (res pluginapi.Result, err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("插件执行异常")
		}
	}()
	return f(ctx, r)
}
func (q *Queue) Cancel(ctx context.Context, id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	j, e := q.Get(ctx, id)
	if e != nil {
		return e
	}
	if j.Status == "queued" {
		j.Status = "cancelled"
		j.Message = "任务已取消"
		j.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		return q.save(ctx, j)
	}
	if j.Status != "running" {
		return fmt.Errorf("任务已经结束")
	}
	if !j.Action.Cancellable {
		return fmt.Errorf("此操作执行后需等待结果")
	}
	j.Status = "cancelling"
	if e = q.save(ctx, j); e == nil {
		if f := q.active[id]; f != nil {
			f()
		}
	}
	return e
}
func (q *Queue) Retry(ctx context.Context, id string) (Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j, e := q.Get(ctx, id)
	if e != nil {
		return Job{}, e
	}
	if j.Status != "failed" && j.Status != "cancelled" && j.Status != "attention" {
		return Job{}, fmt.Errorf("任务不可重试")
	}
	if q.paused[j.PluginID] {
		return Job{}, fmt.Errorf("插件正在更新")
	}
	return q.submit(ctx, j.Request, j.Action, "", id, j.Attempt+1)
}
func (q *Queue) Delete(ctx context.Context, id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, e := q.db.ExecContext(ctx, `DELETE FROM plugin_jobs WHERE id=? AND status NOT IN ('queued','running','cancelling')`, id)
	return e
}
func (q *Queue) Clear(ctx context.Context, plugin string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	_, e := q.db.ExecContext(ctx, `DELETE FROM plugin_jobs WHERE status NOT IN ('queued','running','cancelling') AND (?='' OR plugin_id=?)`, plugin, plugin)
	return e
}

// Pause excludes submissions and dequeues while an atomic lifecycle operation runs.
func (q *Queue) Pause(id string, f func() error) error {
	q.mu.Lock()
	if q.paused[id] || q.plugins[id] {
		q.mu.Unlock()
		return fmt.Errorf("插件正在运行，请等待任务结束")
	}
	q.paused[id] = true
	q.mu.Unlock()
	defer func() { q.mu.Lock(); delete(q.paused, id); q.mu.Unlock(); q.signal() }()
	return f()
}
func (q *Queue) StopPlugin(ctx context.Context, id string, disable func() error) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.paused[id] {
		return fmt.Errorf("插件正在更新")
	}
	if e := disable(); e != nil {
		return e
	}
	rows, e := q.db.QueryContext(ctx, `SELECT record FROM plugin_jobs WHERE plugin_id=? AND status IN ('queued','running')`, id)
	if e != nil {
		return e
	}
	var jobs []Job
	for rows.Next() {
		var raw string
		if e = rows.Scan(&raw); e != nil {
			rows.Close()
			return e
		}
		j, err := decode(raw)
		if err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, j)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, j := range jobs {
		if j.Status == "queued" {
			j.Status = "cancelled"
			j.Message = "插件已停用"
			j.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		} else if j.Action.Cancellable {
			j.Status = "cancelling"
			if cancel := q.active[j.ID]; cancel != nil {
				cancel()
			}
		} else {
			continue
		}
		if e = q.save(ctx, j); e != nil {
			return e
		}
	}
	return nil
}

func (q *Queue) CancelQueued(ctx context.Context, id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	rows, e := q.db.QueryContext(ctx, `SELECT record FROM plugin_jobs WHERE plugin_id=? AND status='queued'`, id)
	if e != nil {
		return e
	}
	jobs := []Job{}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			j, _ := decode(raw)
			jobs = append(jobs, j)
		}
	}
	rows.Close()
	for _, j := range jobs {
		j.Status = "cancelled"
		j.Message = "插件已停用"
		j.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if e = q.save(ctx, j); e != nil {
			return e
		}
	}
	return nil
}

func History(ctx context.Context, filename, plugin string) ([]Job, error) {
	db, e := core.OpenSQLiteDB(filename, core.SQLiteBusyLongMS)
	if e != nil {
		return nil, e
	}
	defer db.Close()
	q := &Queue{db: db}
	jobs, _, e := q.List(ctx, plugin, 80, 0)
	return jobs, e
}
