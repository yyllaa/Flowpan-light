package service

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/vfs"
)

type fixtureFuseSource struct {
	entries                                         []p115.Entry
	events                                          []p115.LifeEvent
	scans, lists, resolves, latestCalls, eventCalls int
	failTree                                        bool
}

func (s *fixtureFuseSource) Resolve(_ context.Context, p string) (p115.Entry, error) {
	s.resolves++
	for _, e := range s.entries {
		if e.Path == p {
			return e, nil
		}
	}
	return p115.Entry{}, os.ErrNotExist
}
func (s *fixtureFuseSource) Tree(_ context.Context, root p115.Entry) (dirs, files []p115.Entry, err error) {
	s.scans++
	if s.failTree {
		return nil, nil, errors.New("fixture scan failed")
	}
	for _, e := range s.entries {
		if e.ID == root.ID || !fusePathWithin(root.Path, e.Path) {
			continue
		}
		if e.IsDir {
			dirs = append(dirs, e)
		} else {
			files = append(files, e)
		}
	}
	return
}
func (s *fixtureFuseSource) List(_ context.Context, id int64) ([]p115.Entry, error) {
	s.lists++
	out := []p115.Entry{}
	for _, e := range s.entries {
		if e.ParentID == id && e.ID != id {
			out = append(out, e)
		}
	}
	return out, nil
}
func (s *fixtureFuseSource) Latest(context.Context) (p115.LifeEvent, bool, error) {
	s.latestCalls++
	return p115.LifeEvent{ID: 100, UpdateTime: 100}, true, nil
}
func syncFixtureFuse(v *FuseVolume, ctx context.Context) error {
	return v.Sync(ctx, v.source.(*fixtureFuseSource).events)
}

func fixtureFuse(t *testing.T) (*FuseVolume, *fixtureFuseSource) {
	t.Helper()
	home := t.TempDir()
	source := &fixtureFuseSource{entries: []p115.Entry{
		{ID: 10, Path: "/media", Name: "media", IsDir: true, Pickcode: "root"},
		{ID: 20, ParentID: 10, Path: "/media/sub", Name: "sub", IsDir: true, Pickcode: "sub"},
		{ID: 30, ParentID: 20, Path: "/media/sub/movie.mkv", Name: "movie.mkv", Size: 4, Pickcode: "pc", SHA1: "sha"},
	}}
	reader := vfs.NewReader(http.DefaultClient, func(context.Context, string, bool) (string, error) {
		t.Error("metadata triggered direct-link resolution")
		return "", errors.New("unexpected download")
	}, 65536, 131072)
	v := &FuseVolume{Config: FuseConfig{Enabled: true, PanPath: "/media", PollSeconds: 60}, paths: core.Paths{ConfigDir: home, CloudIndexFile: filepath.Join(home, "fuse.db")}, source: source, reader: reader}
	if err := v.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	return v, source
}

func TestFuseMetadataLocalAndRestartReusesIndex(t *testing.T) {
	v, s := fixtureFuse(t)
	if s.scans != 1 || s.latestCalls != 1 {
		t.Fatal("initial scan", s)
	}
	for i := 0; i < 100; i++ {
		v.Root()
		v.Get(30)
		v.Lookup(20, "movie.mkv")
		v.List(20)
	}
	if s.scans != 1 || s.lists != 0 || s.resolves != 1 || s.eventCalls != 0 {
		t.Fatal("browse made remote requests", s)
	}
	if err := syncFixtureFuse(v, context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.scans != 1 {
		t.Fatal("no-change poll scanned the tree")
	}
	v2 := &FuseVolume{Config: v.Config, paths: v.paths, source: s, reader: v.reader}
	if err := v2.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.scans != 1 || s.latestCalls != 2 {
		t.Fatal("restart re-scanned", s)
	}
	t.Log("100 browse rounds: metadata requests=0, direct requests=0; unchanged poll scans=0; restart scans=0")
}

func TestFuseIncrementalCreateRenameMoveDeleteAndStrmIsolation(t *testing.T) {
	v, s := fixtureFuse(t)
	ctx := context.Background()
	strmPaths := v.paths
	strmPaths.CloudIndexFile = ""
	if err := core.ReplaceCloudIndex(strmPaths, core.CloudIndexRoot{RootPath: "/media", RootID: 999}, []core.CloudIndexEntry{{ID: 999, Path: "/media", IsDir: true}}); err != nil {
		t.Fatal(err)
	}
	s.events = []p115.LifeEvent{
		{ID: 101, Type: 2, FileID: 31, ParentID: 20, FileName: "new.mkv", Pickcode: "new", Size: 8, FileCategory: 1},
		{ID: 102, Type: 24, FileID: 30, ParentID: 20, FileName: "renamed.mkv", FileCategory: 1},
		{ID: 103, Type: 20, FileID: 20, ParentID: 10, FileName: "renamed-dir"},
		{ID: 104, Type: 2, FileID: 90, ParentID: 99999, FileName: "outside.mkv", Pickcode: "outside", Size: 8, FileCategory: 1},
	}
	if err := syncFixtureFuse(v, ctx); err != nil {
		t.Fatal(err)
	}
	if e, ok := v.Get(30); !ok || e.Path != "/media/renamed-dir/renamed.mkv" {
		t.Fatal("rename/move", e, ok)
	}
	if _, ok := v.Lookup(20, "new.mkv"); !ok {
		t.Fatal("missing create")
	}
	if _, ok := v.Get(90); ok {
		t.Fatal("outside event included")
	}
	if s.scans != 1 {
		t.Fatal("complete events should not cause a rescan", s.scans)
	}
	s.events = append(s.events, p115.LifeEvent{ID: 105, Type: 22, FileID: 20})
	if err := syncFixtureFuse(v, ctx); err != nil {
		t.Fatal(err)
	}
	if len(v.List(10)) != 0 {
		t.Fatal("deleted subtree still visible")
	}
	for _, id := range []int64{20, 30, 31} {
		if _, ok := v.Get(id); ok {
			t.Fatal("descendant retained", id)
		}
	}
	root, _, err := core.LoadCloudIndexRoot(strmPaths, "/media")
	if err != nil || root.RootID != 999 {
		t.Fatal("STRM index changed", root, err)
	}
	t.Log("create+rename+directory move+delete: additional scans=0; STRM root_id=999 unchanged")
}

func TestFuseFailedScanRetainsEventAndCoverageReducesRequests(t *testing.T) {
	v, s := fixtureFuse(t)
	ctx := context.Background()
	s.entries = append(s.entries, p115.Entry{ID: 31, ParentID: 20, Path: "/media/sub/a.mkv", Name: "a.mkv", Pickcode: "a", Size: 1}, p115.Entry{ID: 32, ParentID: 20, Path: "/media/sub/b.mkv", Name: "b.mkv", Pickcode: "b", Size: 1})
	// Incomplete events force reconciliation, but the first successful subtree
	// scan covers later events. Failure must never count as coverage.
	s.events = []p115.LifeEvent{{ID: 101, Type: 2, FileID: 31, ParentID: 20, FileName: "a.mkv", FileCategory: 1}, {ID: 102, Type: 2, FileID: 32, ParentID: 20, FileName: "b.mkv", FileCategory: 1}}
	s.failTree = true
	if err := syncFixtureFuse(v, ctx); err == nil {
		t.Fatal("expected scan failure")
	}
	pending, err := core.ListPendingCloudIndexEvents(v.paths, "/media", 512)
	if err != nil || len(pending) != 2 {
		t.Fatal("failed events lost", pending, err)
	}
	if _, ok := v.Get(31); ok {
		t.Fatal("failed scan changed visible index")
	}
	s.failTree = false
	before := s.scans
	if err := syncFixtureFuse(v, ctx); err != nil {
		t.Fatal(err)
	}
	if s.scans-before != 1 {
		t.Fatalf("same-parent rescan count=%d want=1", s.scans-before)
	}
	pending, _ = core.ListPendingCloudIndexEvents(v.paths, "/media", 512)
	if len(pending) != 0 {
		t.Fatal("successful retry not acknowledged")
	}
	if _, ok := v.Get(32); !ok {
		t.Fatal("retry did not add file")
	}
	t.Log("failed scan: pending=2 retained; retry: scans=1 for two incomplete events; pending=0")
}

func TestFuseRescanMovedIDRemovesOldPath(t *testing.T) {
	v, s := fixtureFuse(t)
	// A subtree refresh discovers an ID whose previous location is outside
	// that subtree. It must not leave two index paths for one FUSE inode.
	s.entries[2].ParentID = 10
	s.entries[2].Path = "/media/movie.mkv"
	s.events = []p115.LifeEvent{{ID: 101, Type: 6, FileID: 30, ParentID: 10, FileName: "movie.mkv", FileCategory: 1}}
	if err := syncFixtureFuse(v, context.Background()); err != nil {
		t.Fatal(err)
	}
	entries, err := core.ListCloudIndexEntries(v.paths, "/media")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if e.ID == 30 {
			n++
		}
	}
	if n != 1 {
		t.Fatal("duplicate ID", n)
	}
}

func TestFuseConfigAndAccountChange(t *testing.T) {
	for _, raw := range []string{`{"enabled":true,"pan_path":"/media","mountpoint":"relative"}`, `{"enabled":true,"unknown":true}`, `{"enabled":false} {}`} {
		file := filepath.Join(t.TempDir(), "fuse.json")
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFuseConfig(file); err == nil {
			t.Fatal("accepted invalid config", raw)
		}
	}
	v, _ := fixtureFuse(t)
	v.credential = "one"
	v.currentCredential = func() string { return "two" }
	if err := syncFixtureFuse(v, context.Background()); err == nil || !strings.Contains(err.Error(), "登录信息") {
		t.Fatal(err)
	}
	if _, err := v.Read(context.Background(), 30, make([]byte, 4), 0); err == nil {
		t.Fatal("read allowed with changed account")
	}
}

func TestFuseWholeDriveRootAndBoundary(t *testing.T) {
	v, s := fixtureFuse(t)
	s.entries = append([]p115.Entry{{ID: 0, Path: "/", Name: "/", IsDir: true}}, s.entries...)
	s.entries[1].ParentID = 0
	v.Config.PanPath = "/"
	v.paths.CloudIndexFile = filepath.Join(t.TempDir(), "fuse.db")
	if err := v.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v.Root().ID != 0 || len(v.List(0)) != 1 {
		t.Fatal("whole-drive root", v.Root(), v.List(0))
	}
	if fusePathWithin("/media", "/media2/file") || !fusePathWithin("/", "/media/file") {
		t.Fatal("path boundary")
	}
}

func TestFuseNewFolderAndChildReuseEventsWithoutScan(t *testing.T) {
	v, s := fixtureFuse(t)
	s.events = []p115.LifeEvent{{ID: 101, Type: 17, FileID: 21, ParentID: 10, FileName: "new-dir"}, {ID: 102, Type: 2, FileID: 31, ParentID: 21, FileName: "new.mkv", Pickcode: "pc31", SHA1: "sha31", Size: 4, FileCategory: 1}}
	before := s.scans
	if err := syncFixtureFuse(v, context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.scans != before {
		t.Fatal("new empty folder should not trigger cloud scans")
	}
	if entry, ok := v.Lookup(21, "new.mkv"); !ok || entry.Path != "/media/new-dir/new.mkv" {
		t.Fatal(entry, ok)
	}
	t.Log("new folder + complete child event: additional metadata scans=0")
}

func TestFuseRescanPreservesUnchangedFileObservedMtime(t *testing.T) {
	v, s := fixtureFuse(t)
	e, _ := v.Get(30)
	e.UpdateTime = 1234
	if err := core.ReconcileCloudIndexSubtree(v.paths, v.Config.PanPath, e.Path, []core.CloudIndexEntry{e}); err != nil {
		t.Fatal(err)
	}
	if err := v.reload(nil); err != nil {
		t.Fatal(err)
	}
	if err := v.rescan(context.Background(), v.Root(), map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if err := v.reload(nil); err != nil {
		t.Fatal(err)
	}
	unchanged, _ := v.Get(30)
	if unchanged.UpdateTime != 1234 {
		t.Fatal("unchanged checksum churned mtime", unchanged.UpdateTime)
	}
	s.entries[2].SHA1 = "changed"
	s.entries[2].Size = 5
	if err := v.rescan(context.Background(), v.Root(), map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if err := v.reload(nil); err != nil {
		t.Fatal(err)
	}
	changed, _ := v.Get(30)
	if changed.UpdateTime == 1234 {
		t.Fatal("changed content retained observed mtime")
	}
}
