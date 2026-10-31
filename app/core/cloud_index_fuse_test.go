package core

import (
	"path/filepath"
	"testing"
)

func TestCloudIndexLegacyMtimeMigrationAndIndependentStore(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{ConfigDir: dir}
	db, err := OpenSQLiteDB(CloudIndexDBPath(paths), SQLiteBusyFastMS)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE cloud_index_entries(root_path TEXT NOT NULL,id INTEGER NOT NULL,parent_id INTEGER NOT NULL,path TEXT NOT NULL,name TEXT NOT NULL,is_dir INTEGER NOT NULL,pickcode TEXT NOT NULL,size INTEGER NOT NULL,sha1 TEXT NOT NULL,PRIMARY KEY(root_path,path));INSERT INTO cloud_index_entries VALUES('/media',1,0,'/media/a','a',0,'pc',4,'sha')`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	items, err := ListCloudIndexEntries(paths, "/media")
	if err != nil || len(items) != 1 || items[0].UpdateTime != 0 {
		t.Fatal("legacy migration", items, err)
	}
	fusePaths := paths
	fusePaths.CloudIndexFile = filepath.Join(dir, "fuse.db")
	if err := ReplaceCloudIndex(fusePaths, CloudIndexRoot{RootPath: "/media", RootID: 10}, []CloudIndexEntry{{ID: 10, Path: "/media", IsDir: true, UpdateTime: 12345}}); err != nil {
		t.Fatal(err)
	}
	items, err = ListCloudIndexEntries(fusePaths, "/media")
	if err != nil || len(items) != 1 || items[0].UpdateTime != 12345 {
		t.Fatal("mtime roundtrip", items, err)
	}
	old, _, err := FindCloudIndexEntryByID(paths, "/media", 1)
	if err != nil || old.Path != "/media/a" {
		t.Fatal("STRM index changed", old, err)
	}
}

func TestCloudIndexFUSEReconcileUniqueIDsIsAtomic(t *testing.T) {
	paths := Paths{ConfigDir: t.TempDir()}
	paths.CloudIndexFile = filepath.Join(paths.ConfigDir, "fuse.db")
	entries := []CloudIndexEntry{{ID: 10, Path: "/media", IsDir: true}, {ID: 20, ParentID: 10, Path: "/media/old", Name: "old", IsDir: true}, {ID: 30, ParentID: 20, Path: "/media/old/movie", Name: "movie", Pickcode: "pc", Size: 4}}
	if err := ReplaceCloudIndex(paths, CloudIndexRoot{RootPath: "/media", RootID: 10}, entries); err != nil {
		t.Fatal(err)
	}
	moved := entries[2]
	moved.ParentID = 10
	moved.Path = "/media/movie"
	if err := ReconcileCloudIndexSubtree(paths, "/media", "/media/movie", []CloudIndexEntry{moved}); err != nil {
		t.Fatal(err)
	}
	all, err := ListCloudIndexEntries(paths, "/media")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range all {
		if e.ID == 30 {
			count++
			if e.Path != "/media/movie" {
				t.Fatal("stale path", e)
			}
		}
	}
	if count != 1 {
		t.Fatal("duplicate inode ID", all)
	}
	bad := moved
	bad.Path = ""
	if err := ReconcileCloudIndexSubtree(paths, "/media", "/media/movie", []CloudIndexEntry{bad}); err == nil {
		t.Fatal("invalid update accepted")
	}
	retained, ok, err := FindCloudIndexEntryByID(paths, "/media", 30)
	if err != nil || !ok || retained.Path != moved.Path {
		t.Fatal("failed transaction removed previous state", retained, ok, err)
	}
}
