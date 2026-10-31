package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"flowpan/app/pluginapi"
	"fmt"
	"time"
)

const pluginOutboxSchema = `CREATE TABLE IF NOT EXISTS plugin_outbox(id TEXT PRIMARY KEY,event_json TEXT NOT NULL,delivered INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL); CREATE INDEX IF NOT EXISTS idx_plugin_outbox_delivery ON plugin_outbox(delivered,created_at);`

func EnsurePluginOutbox(db *sql.DB) error { _, e := db.Exec(pluginOutboxSchema); return e }

// AppendPluginOutbox joins the caller's business transaction, never a second DB.
func AppendPluginOutbox(ctx context.Context, tx *sql.Tx, kind, key string, scope pluginapi.Scope, data any) error {
	if _, e := tx.ExecContext(ctx, pluginOutboxSchema); e != nil {
		return e
	}
	raw, e := json.Marshal(data)
	if e != nil {
		return e
	}
	hash := sha256.Sum256([]byte(kind + ":" + key))
	ev := pluginapi.Event{ID: hex.EncodeToString(hash[:]), Type: kind, SchemaVersion: 1, Scope: scope, OccurredAt: time.Now().UTC().Format(time.RFC3339Nano), Data: raw}
	b, e := json.Marshal(ev)
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, `INSERT OR IGNORE INTO plugin_outbox(id,event_json,created_at) VALUES(?,?,?)`, ev.ID, string(b), ev.OccurredAt)
	return e
}
func PendingPluginEvents(ctx context.Context, db *sql.DB) ([]pluginapi.Event, error) {
	if e := EnsurePluginOutbox(db); e != nil {
		return nil, e
	}
	rows, e := db.QueryContext(ctx, `SELECT event_json FROM plugin_outbox WHERE delivered=0 ORDER BY created_at LIMIT 100`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	events := []pluginapi.Event{}
	for rows.Next() {
		var b string
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		var ev pluginapi.Event
		if e = json.Unmarshal([]byte(b), &ev); e != nil {
			return nil, e
		}
		events = append(events, ev)
	}
	return events, rows.Err()
}
func AckPluginEvent(ctx context.Context, db *sql.DB, id string) error {
	_, e := db.ExecContext(ctx, `UPDATE plugin_outbox SET delivered=1 WHERE id=?`, id)
	return e
}
func RelayPluginEvents(ctx context.Context, filename string, send func(pluginapi.Event) error) error {
	db, e := OpenSQLiteDB(filename, SQLiteBusyLongMS)
	if e != nil {
		return e
	}
	defer db.Close()
	events, e := PendingPluginEvents(ctx, db)
	if e != nil {
		return e
	}
	for _, ev := range events {
		if e = send(ev); e != nil {
			return fmt.Errorf("relay %s: %w", ev.ID, e)
		}
		if e = AckPluginEvent(ctx, db, ev.ID); e != nil {
			return e
		}
	}
	_, e = db.ExecContext(ctx, `DELETE FROM plugin_outbox WHERE delivered=1 AND created_at < ?`, time.Now().Add(-7*24*time.Hour).UTC().Format(time.RFC3339Nano))
	return e
}
