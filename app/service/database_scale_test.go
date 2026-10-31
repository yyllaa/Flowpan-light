package service

import (
	"database/sql"
	"strings"
	"testing"

	"flowpan/app/core"
)

func TestDatabaseHotQueriesUseIndexes(t *testing.T) {
	paths := core.Paths{ConfigDir: t.TempDir()}

	linkDB, err := openLinkTransferDB(paths)
	if err != nil {
		t.Fatal(err)
	}
	assertSQLitePlanUses(t, linkDB, "idx_link_transfer_tasks_status", `
		SELECT id FROM link_transfer_tasks WHERE status IN (?, ?, ?)
	`, linkTransferStatusSuccess, linkTransferStatusFailed, linkTransferStatusSkipped)
	if err := linkDB.Close(); err != nil {
		t.Fatal(err)
	}

	interactionDB, err := openInteractionDB(paths)
	if err != nil {
		t.Fatal(err)
	}
	assertSQLitePlanUses(t, interactionDB, "idx_interaction_tasks_status", `
		SELECT id FROM interaction_tasks WHERE status = ?
	`, interactionStatusRunning)
	if err := interactionDB.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertSQLitePlanUses(t *testing.T, db *sql.DB, index string, query string, args ...any) {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail)
		plan.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), index) {
		t.Fatalf("query plan does not use %s:\n%s", index, plan.String())
	}
}
