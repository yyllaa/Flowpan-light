package service

import (
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/core"
)

func TestLocalOrphanPreviewAndDeleteKeepsUnknownFiles(t *testing.T) {
	dir := t.TempDir()
	paths, err := core.NewPaths(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	localRoot := filepath.Join(dir, "media")
	rootPath := "/media"
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{
		RootPath: rootPath, RootID: 1, LocalPath: localRoot,
	}, []core.CloudIndexEntry{
		{ID: 1, Path: rootPath, Name: "media", IsDir: true},
		{ID: 2, ParentID: 1, Path: "/media/keep.mkv", Name: "keep.mkv", Size: 20, Pickcode: "keep"},
	}); err != nil {
		t.Fatal(err)
	}
	knownDir := filepath.Join(localRoot, "media")
	orphanDir := filepath.Join(knownDir, "Old")
	if err := os.MkdirAll(orphanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for filename, content := range map[string]string{
		filepath.Join(knownDir, "keep.strm"):       "keep",
		filepath.Join(knownDir, "lost.strm"):       "lost",
		filepath.Join(knownDir, "lost.nfo"):        "metadata",
		filepath.Join(knownDir, "lost-poster.jpg"): "poster",
		filepath.Join(orphanDir, "old.strm"):       "old",
		filepath.Join(orphanDir, "old.nfo"):        "metadata",
		filepath.Join(orphanDir, "notes.txt"):      "do not delete",
	} {
		if err := os.WriteFile(filename, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flowpan := &Flowpan{paths: paths, config: core.Config{
		StrmLocalPath: localRoot, StrmPanPath: rootPath, StrmMediaExts: "mkv",
	}}

	preview, err := flowpan.ScanLocalOrphans()
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.OrphanFiles) != 1 || preview.OrphanFiles[0].Path != "media/lost.strm" {
		t.Fatalf("unexpected orphan files: %+v", preview.OrphanFiles)
	}
	if len(preview.OrphanDirs) != 1 || preview.OrphanDirs[0].Path != "media/Old" {
		t.Fatalf("unexpected orphan dirs: %+v", preview.OrphanDirs)
	}
	if len(preview.OrphanFiles[0].Metadata) != 2 || len(preview.OrphanDirs[0].Metadata) != 1 {
		t.Fatalf("unexpected metadata grouping: files=%+v dirs=%+v", preview.OrphanFiles[0].Metadata, preview.OrphanDirs[0].Metadata)
	}

	deleted, err := flowpan.DeleteLocalOrphans([]string{"file:media/lost.strm", "dir:media/Old"})
	if err != nil {
		t.Fatal(err)
	}
	if deleted.DeletedFiles != 2 || deleted.DeletedMetadata != 3 || len(deleted.Failed) != 0 {
		t.Fatalf("unexpected delete result: %+v", deleted)
	}
	for _, filename := range []string{
		filepath.Join(knownDir, "lost.strm"),
		filepath.Join(knownDir, "lost.nfo"),
		filepath.Join(knownDir, "lost-poster.jpg"),
		filepath.Join(orphanDir, "old.strm"),
		filepath.Join(orphanDir, "old.nfo"),
	} {
		if _, err := os.Stat(filename); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be deleted, stat err=%v", filename, err)
		}
	}
	if _, err := os.Stat(filepath.Join(orphanDir, "notes.txt")); err != nil {
		t.Fatalf("expected unknown file to remain, stat err=%v", err)
	}
	if _, err := os.Stat(orphanDir); err != nil {
		t.Fatalf("expected non-empty orphan folder to remain, stat err=%v", err)
	}
}
