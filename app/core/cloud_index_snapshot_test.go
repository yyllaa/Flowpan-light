package core

import (
	"path/filepath"
	"testing"
)

func TestCloudIndexSnapshotAtomicReceiptAndPending(t *testing.T) {
	p := Paths{ConfigDir: t.TempDir()}
	p.CloudIndexFile = filepath.Join(p.ConfigDir, "fixture.db")
	root := CloudIndexRoot{RootPath: "/media", RootID: 10}
	old := []CloudIndexEntry{{ID: 10, Path: "/media", IsDir: true}}
	if err := ReplaceCloudIndex(p, root, old); err != nil {
		t.Fatal(err)
	}
	if err := SaveCloudIndexEventState(p, CloudIndexEventState{RootPath: "/media", LastEventID: 201}); err != nil {
		t.Fatal(err)
	}
	if err := AppendCloudIndexEvents(p, "/media", []CloudIndexEvent{{EventID: 150}, {EventID: 201}}); err != nil {
		t.Fatal(err)
	}
	db, err := openCloudIndexDB(CloudIndexDBPath(p))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER fixture_abort BEFORE UPDATE ON cloud_index_event_state BEGIN SELECT RAISE(FAIL,'fixture checkpoint failure'); END`); err != nil {
		t.Fatal(err)
	}
	next := append(append([]CloudIndexEntry(nil), old...), CloudIndexEntry{ID: 20, ParentID: 10, Path: "/media/new", Name: "new"})
	checkpoint := CloudIndexEventState{RootPath: "/media", LastEventID: 200}
	if err := ReplaceCloudIndexSnapshot(p, root, next, checkpoint); err == nil {
		t.Fatal("injected checkpoint failure ignored")
	}
	entries, _ := ListCloudIndexEntries(p, "/media")
	pending, _ := ListPendingCloudIndexEvents(p, "/media", 512)
	if len(entries) != 1 || len(pending) != 2 {
		t.Fatal("partial snapshot committed", entries, pending)
	}
	if _, err := db.Exec(`DROP TRIGGER fixture_abort`); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceCloudIndexSnapshot(p, root, next, checkpoint); err != nil {
		t.Fatal(err)
	}
	state, _, _ := LoadCloudIndexEventState(p, "/media")
	pending, _ = ListPendingCloudIndexEvents(p, "/media", 512)
	if state.LastEventID != 201 || len(pending) != 1 || pending[0].EventID != 201 {
		t.Fatal(state, pending)
	}
	if err := ReplaceCloudIndexSnapshot(p, root, next, CloudIndexEventState{RootPath: "/media"}); err != nil {
		t.Fatal(err)
	}
	pending, _ = ListPendingCloudIndexEvents(p, "/media", 512)
	if len(pending) != 1 {
		t.Fatal("unknown baseline cleared pending", pending)
	}
	t.Log("SNAPSHOT_TRANSACTION injected_failure=all_rolled_back covered_event=cleared newer_event=retained receipt=201 unknown_checkpoint=preserved")
}
