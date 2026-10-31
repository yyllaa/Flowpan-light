package core

import (
	"path/filepath"
	"testing"
)

func TestOpenSQLiteDBLargeDatasetPragmas(t *testing.T) {
	db, err := OpenSQLiteDB(filepath.Join(t.TempDir(), "large.db"), SQLiteBusyNormalMS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for pragma, want := range map[string]int64{
		"cache_size":         -16384,
		"mmap_size":          134217728,
		"wal_autocheckpoint": 1000,
		"journal_size_limit": 67108864,
	} {
		var got int64
		if err := db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("PRAGMA %s = %d, want %d", pragma, got, want)
		}
	}
}
