package core

import (
	"context"
	"flowpan/app/pluginapi"
	"path/filepath"
	"testing"
)

func TestPluginOutboxSharesCommitAndReplayIdentity(t *testing.T) {
	ctx := context.Background()
	db, e := OpenSQLiteDB(filepath.Join(t.TempDir(), "source.db"), SQLiteBusyLongMS)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if e = EnsurePluginOutbox(db); e != nil {
		t.Fatal(e)
	}
	tx, _ := db.Begin()
	if e = AppendPluginOutbox(ctx, tx, "file.changed", "file:1", pluginapi.Scope{}, map[string]any{"name": "one"}); e != nil {
		t.Fatal(e)
	}
	tx.Rollback()
	events, _ := PendingPluginEvents(ctx, db)
	if len(events) != 0 {
		t.Fatal("rolled-back business transaction emitted event")
	}
	for j := 0; j < 2; j++ {
		tx, _ = db.Begin()
		if e = AppendPluginOutbox(ctx, tx, "file.changed", "file:1", pluginapi.Scope{}, map[string]any{"name": "one"}); e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
	}
	events, e = PendingPluginEvents(ctx, db)
	if e != nil || len(events) != 1 {
		t.Fatal(events, e)
	}
	if e = AckPluginEvent(ctx, db, events[0].ID); e != nil {
		t.Fatal(e)
	}
	events, _ = PendingPluginEvents(ctx, db)
	if len(events) != 0 {
		t.Fatal("ack did not persist")
	}
}
