package plugins

import (
	"context"
	"time"
)

type Log struct {
	ID      int64  `json:"id"`
	Message string `json:"message"`
	Time    string `json:"time"`
}

func (s *Store) AppendLog(ctx context.Context, id, message string) error {
	if _, e := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS plugin_logs(id INTEGER PRIMARY KEY AUTOINCREMENT,plugin_id TEXT,message TEXT,created_at TEXT)`); e != nil {
		return e
	}
	if _, e := s.db.ExecContext(ctx, `INSERT INTO plugin_logs(plugin_id,message,created_at) VALUES(?,?,?)`, id, message, time.Now().UTC().Format(time.RFC3339)); e != nil {
		return e
	}
	_, e := s.db.ExecContext(ctx, `DELETE FROM plugin_logs WHERE plugin_id=? AND id NOT IN(SELECT id FROM plugin_logs WHERE plugin_id=? ORDER BY id DESC LIMIT 200)`, id, id)
	return e
}
func (s *Store) Logs(ctx context.Context, id string) ([]Log, error) {
	if _, e := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS plugin_logs(id INTEGER PRIMARY KEY AUTOINCREMENT,plugin_id TEXT,message TEXT,created_at TEXT)`); e != nil {
		return nil, e
	}
	rows, e := s.db.QueryContext(ctx, `SELECT id,message,created_at FROM plugin_logs WHERE plugin_id=? ORDER BY id DESC LIMIT 200`, id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Log{}
	for rows.Next() {
		var l Log
		if e = rows.Scan(&l.ID, &l.Message, &l.Time); e != nil {
			return nil, e
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
