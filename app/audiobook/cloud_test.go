package audiobook

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCloudCatalogStableIdentityReuseAndFailure(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	root := t.TempDir()
	resolves, probes := 0, 0
	opts := CloudScanOptions{FFprobePath: "fixture", Resolve: func(context.Context, CloudAudioEntry) (string, error) {
		resolves++
		return "https://fixture.invalid/bytes", nil
	}, probe: func(context.Context, string, string) (fileMetadata, error) {
		probes++
		return fileMetadata{DurationMS: 120000, Codec: "mp3", MediaMIME: "audio/mpeg"}, nil
	}}
	e := CloudAudioEntry{AccountID: 123, ID: 30, BookID: 20, Pickcode: "p30", Name: "01.mp3", RelativePath: "Book/01.mp3", BookName: "Book", Size: 100, SHA1: "abc", UpdateTime: 1}
	scan := func() (ScanRun, error) { return s.ScanCloud(ctx, root, []CloudAudioEntry{e}, nil, opts) }
	run, err := scan()
	if err != nil || run.AddedTracks != 1 {
		t.Fatal(run, err)
	}
	books, _ := s.ListBooks(ctx, BookListOptions{})
	book := books.Items[0]
	tracks, _ := s.AllTracks(ctx, book.ID)
	track := tracks[0]
	if _, _, err = s.UpsertProgress(ctx, Progress{UserID: "listener", BookID: book.ID, TrackID: track.ID, PositionMS: 2000, DurationMS: 120000}); err != nil {
		t.Fatal(err)
	}
	if _, f, err := s.OpenTrackFile(ctx, book.ID, track.ID); err != nil || f != nil {
		t.Fatal("cloud track attempted disk audio open", f, err)
	}
	for i := 0; i < 3; i++ {
		e.UpdateTime++
		if _, err = scan(); err != nil {
			t.Fatal(err)
		}
	}
	e.Name = "renamed.mp3"
	e.RelativePath = "Renamed/renamed.mp3"
	e.BookName = "Renamed"
	if _, err = scan(); err != nil {
		t.Fatal(err)
	}
	renamedBook, _, _ := s.GetBook(ctx, book.ID)
	if renamedBook.Title != "Renamed" {
		t.Fatal("folder fallback title stale", renamedBook.Title)
	}
	updated, _ := s.AllTracks(ctx, book.ID)
	if updated[0].ID != track.ID || updated[0].Filename != e.Name {
		t.Fatal(updated)
	}
	progress, ok, err := s.GetProgress(ctx, "listener", book.ID)
	if err != nil || !ok || progress.PositionMS != 2000 {
		t.Fatal(progress, err)
	}
	// Change a real content version; failed probe must not replace catalog.
	e.SHA1 = "def"
	opts.probe = func(context.Context, string, string) (fileMetadata, error) {
		return fileMetadata{}, errors.New("offline")
	}
	if _, err = scan(); err == nil {
		t.Fatal("failed probe accepted")
	}
	preserved, _ := s.AllTracks(ctx, book.ID)
	if preserved[0].Fingerprint != updated[0].Fingerprint {
		t.Fatal("failed scan overwrote catalog")
	}
	if resolves != 2 || probes != 1 {
		t.Fatal(resolves, probes)
	}
	var strm int
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if IsSTRM(path) {
			strm++
		}
		return err
	})
	if strm != 0 {
		t.Fatal("generated STRM", strm)
	}
	t.Log("FIRST probe=1; repeat/touch/rename probe=0; stable_track=PASS progress=2000; failed_change=preserved; STRM_files=0")
}
func TestCloudSidecarPriorityAndUpdates(t *testing.T) {
	dir := t.TempDir()
	meta := filepath.Join(dir, "source.json")
	desc := filepath.Join(dir, "desc.txt")
	reader := filepath.Join(dir, "reader.txt")
	writeTestFile(t, meta, `{"title":"云端标题","authors":["作者甲","作者乙"],"narrators":["朗读甲"],"publishedYear":"2026","description":"JSON简介","cover_path":"/secret","chapters":[{"track_id":"bogus"}]}`)
	writeTestFile(t, desc, "TXT简介")
	writeTestFile(t, reader, "TXT朗读")
	if err := ImportCloudSidecars(dir, map[string]string{"metadata.json": meta, "desc.txt": desc, "reader.txt": reader}); err != nil {
		t.Fatal(err)
	}
	m, local, err := readBookMetadataFile(dir)
	if err != nil || local || m.Title == nil || *m.Title != "云端标题" || *m.Author != "作者甲 / 作者乙" || *m.Narrator != "朗读甲" || *m.PublishedYear != 2026 || *m.Description != "JSON简介" || m.CoverPath != nil || len(m.Chapters) > 0 {
		t.Fatal(m, local, err)
	}
	if _, err = os.Stat(filepath.Join(dir, "metadata.json")); !os.IsNotExist(err) {
		t.Fatal("import created user override")
	}
	writeTestFile(t, meta, `{"title":"变更标题"}`)
	if err = ImportCloudSidecars(dir, map[string]string{"metadata.json": meta}); err != nil {
		t.Fatal(err)
	}
	m, _, _ = readBookMetadataFile(dir)
	if *m.Title != "变更标题" {
		t.Fatal(m)
	}
	writeTestFile(t, filepath.Join(dir, "metadata.json"), `{"title":"用户编辑"}`)
	m, local, _ = readBookMetadataFile(dir)
	if !local || *m.Title != "用户编辑" {
		t.Fatal(m)
	}
	t.Log("ABS JSON/TXT metadata=PASS; JSON_priority=PASS; imported_refresh=PASS user_edits=retained")
}
func TestCloudFormatsAndLocalCoexist(t *testing.T) {
	s := openTestStore(t)
	local := t.TempDir()
	writeTestFile(t, filepath.Join(local, "Local", "01.mp3"), "fixture")
	if _, err := s.Scan(context.Background(), local, ScanOptions{SkipProbe: true}); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{"mp3", "m4a", "m4b", "aac", "flac", "ogg", "opus", "wav", "aiff", "wma", "mka", "caf"} {
		if !IsAudioFile("track." + ext) {
			t.Fatal(ext)
		}
	}
	if IsAudioFile("01.strm") {
		t.Fatal("cloud STRM recursive source accepted")
	}
	if _, err := s.ScanCloud(context.Background(), t.TempDir(), nil, nil, CloudScanOptions{}); err != nil {
		t.Fatal(err)
	}
	books, _ := s.ListBooks(context.Background(), BookListOptions{})
	if len(books.Items) != 1 {
		t.Fatal("cloud scan touched local books", books)
	}
}
