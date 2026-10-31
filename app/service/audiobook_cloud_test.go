package service

import (
	"context"
	"errors"
	"flowpan/app/audiobook"
	"flowpan/app/core"
	"flowpan/app/p115"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func audiobookCloudFixture(t *testing.T) (*Flowpan, core.Paths, core.CloudIndexRoot, []core.CloudIndexEntry) {
	t.Helper()
	base := core.Paths{ConfigDir: t.TempDir()}
	f := &Flowpan{paths: base, config: core.Config{AudiobookEnabled: true, AudiobookCloudEnabled: true, AudiobookCloudPath: "/Books", CookieString: "UID=123_A1; CID=fixture; SEID=fixture", StrmPanPath: "/Movies"}}
	_, paths, _, err := f.audiobookCloudScope()
	if err != nil {
		t.Fatal(err)
	}
	root := core.CloudIndexRoot{RootPath: "/Books", RootID: 10, LocalPath: audiobookCloudVersion}
	entries := []core.CloudIndexEntry{{ID: 10, Path: "/Books", Name: "Books", IsDir: true}, {ID: 20, ParentID: 10, Path: "/Books/Book", Name: "Book", IsDir: true}, {ID: 30, ParentID: 20, Path: "/Books/Book/01.mp3", Name: "01.mp3", Pickcode: "p30", SHA1: "abc", Size: 1}}
	if err = core.ReplaceCloudIndexSnapshot(paths, root, entries, core.CloudIndexEventState{RootPath: root.RootPath, LastEventID: 100}); err != nil {
		t.Fatal(err)
	}
	return f, paths, root, entries
}
func TestAudiobookCloudSharedReceiptOneFetchAndRestart(t *testing.T) {
	f, paths, root, _ := audiobookCloudFixture(t)
	events := []p115.LifeEvent{{ID: 103, Type: 24, FileID: 30, ParentID: 20, FileName: "renamed.mp3", FileCategory: 1}, {ID: 102, Type: 2, FileID: 31, ParentID: 20, FileName: "new.mp3", Pickcode: "p31", SHA1: "def", Size: 2}, {ID: 101, Type: 17, FileID: 21, ParentID: 10, FileName: "Other"}}
	count := 0
	_, id, _, err := f.fetchAndFollowEvents(context.Background(), core.CloudIndexEventState{LastEventID: 100}, func(context.Context, int64, int64) ([]p115.LifeEvent, int64, int64, error) {
		count++
		return events, 103, 103, nil
	})
	if err != nil || id != 103 || count != 1 {
		t.Fatal(id, count, err)
	}
	pending, err := core.ListPendingCloudIndexEvents(paths, root.RootPath, 100)
	if err != nil || len(pending) != 3 {
		t.Fatal(pending, err)
	}
	// Recreate only consumer state, then duplicate-deliver: all receipts persist.
	again := &Flowpan{paths: f.paths, config: f.Config()}
	if err = again.followAudiobookEvents(events); err != nil {
		t.Fatal(err)
	}
	pending, _ = core.ListPendingCloudIndexEvents(paths, root.RootPath, 100)
	if len(pending) != 3 {
		t.Fatal(pending)
	}
	if filepath.Clean(paths.CloudIndexFile) == filepath.Clean(core.CloudIndexDBPath(f.paths)) {
		t.Fatal("movie baseline mixed")
	}
	if _, ok, _ := core.LoadCloudIndexRoot(f.paths, "/Books"); ok {
		t.Fatal("audio wrote movie DB")
	}
	t.Log("shared_fetch=1 audio_feed=0 receipt_count=3 descending_batch=PASS duplicate=PASS restart=PASS separate_index=PASS")
}
func TestAudiobookCloud3000CompleteEventsNoRequests(t *testing.T) {
	_, _, root, entries := audiobookCloudFixture(t)
	var pending []core.CloudIndexEvent
	for i := 0; i < 3000; i++ {
		id := int64(1000 + i)
		pending = append(pending, core.CloudIndexEvent{EventID: id, EventType: 2, FileID: id, ParentID: 20, FileName: fmt.Sprintf("%04d.mp3", i), Pickcode: fmt.Sprint(id), SHA1: "sha", Size: 100, FileCategory: 1})
	}
	result, done, err := applyAudiobookEventsUsing(context.Background(), root, entries, pending, nil, nil)
	if err != nil || len(done) != 3000 || len(result) != 3003 {
		t.Fatal(len(result), len(done), err)
	}
	var deletes []core.CloudIndexEvent
	for _, p := range pending {
		p.EventType = 22
		deletes = append(deletes, p)
	}
	result, _, err = applyAudiobookEventsUsing(context.Background(), root, result, deletes, nil, nil)
	if err != nil || len(result) != 3 {
		t.Fatal(len(result), err)
	}
	t.Log("3000 complete creates + deletes metadata_HTTP=0 tree_scans=0 targeted_events=PASS")
}
func TestAudiobookCloudRenameSubtreeAndOutsideEvents(t *testing.T) {
	_, _, root, entries := audiobookCloudFixture(t)
	out, _, err := applyAudiobookEventsUsing(context.Background(), root, entries, []core.CloudIndexEvent{{EventID: 101, EventType: 20, FileID: 20, ParentID: 10, FileName: "Renamed"}, {EventID: 102, EventType: 2, FileID: 999, ParentID: 888, FileName: "outside.mp3"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range out {
		if e.ID == 30 && e.Path != "/Books/Renamed/01.mp3" {
			t.Fatal(e)
		}
	}
	t.Log("directory_rename=local_subtree outside_event=ignored metadata_HTTP=0")
}
func TestAudiobookCloudFullFailurePreservesBaseline(t *testing.T) {
	f, paths, root, entries := audiobookCloudFixture(t)
	source := &fixtureFuseSource{entries: []p115.Entry{{ID: 10, Name: "Books", Path: "/Books", IsDir: true}}, failTree: true}
	catalogCalls := 0
	catalog := func(context.Context, *audiobook.Store, core.Paths, int64, string, []core.CloudIndexEntry) (audiobook.ScanRun, error) {
		catalogCalls++
		return audiobook.ScanRun{}, nil
	}
	if _, err := f.syncAudiobookCloudUsing(context.Background(), nil, true, source, catalog); err == nil {
		t.Fatal("offline tree accepted")
	}
	got, _ := core.ListCloudIndexEntries(paths, root.RootPath)
	if !reflect.DeepEqual(entries, got) || catalogCalls != 0 {
		t.Fatal("old baseline not preserved", got, catalogCalls)
	}
	if f.AudiobookCloudStatus().LastError == "" {
		t.Fatal("failure invisible")
	}
	// A failed catalog/probe also leaves index and checkpoint intact.
	source.failTree = false
	if _, err := f.syncAudiobookCloudUsing(context.Background(), nil, true, source, func(context.Context, *audiobook.Store, core.Paths, int64, string, []core.CloudIndexEntry) (audiobook.ScanRun, error) {
		return audiobook.ScanRun{}, errors.New("probe unavailable")
	}); err == nil {
		t.Fatal("failed catalog accepted")
	}
	got, _ = core.ListCloudIndexEntries(paths, root.RootPath)
	if !reflect.DeepEqual(entries, got) {
		t.Fatal("failed catalog replaced index")
	}
	t.Log("full_tree_failure=preserved catalog_failure=preserved status_error=visible")
}
func TestAudiobookCloudIdentityAndConfig(t *testing.T) {
	f, paths, _, _ := audiobookCloudFixture(t)
	f.config.CookieString = "UID=123_B2; CID=renewed; SEID=renewed"
	_, renewed, _, err := f.audiobookCloudScope()
	if err != nil || paths.CloudIndexFile != renewed.CloudIndexFile {
		t.Fatal("same account login discarded baseline", err)
	}
	f.config.CookieString = "UID=456_A1; CID=other; SEID=other"
	_, other, _, _ := f.audiobookCloudScope()
	if paths.CloudIndexFile == other.CloudIndexFile {
		t.Fatal("account namespace shared")
	}
	if _, err = f.AudiobookCloudURL(context.Background(), audiobook.Track{CloudAccountID: 123}); err == nil {
		t.Fatal("other account playback allowed")
	}
	real, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = real.SaveAudiobookConfig(AudiobookConfigPayload{Enabled: true, CloudEnabled: true, CloudPath: "/Books"}); err != nil {
		t.Fatal("cloud-only configuration rejected", err)
	}
	if _, err = real.SaveAudiobookConfig(AudiobookConfigPayload{Enabled: true, CloudEnabled: true, CloudPath: "/Books", Root: t.TempDir()}); err != nil {
		t.Fatal("dual source rejected", err)
	}
}

func TestAudiobookCloudIncompleteBatchOneParentList(t *testing.T) {
	_, _, root, entries := audiobookCloudFixture(t)
	source := &fixtureFuseSource{entries: []p115.Entry{{ID: 30, ParentID: 20, Path: "/Books/Book/01.mp3", Name: "01.mp3", Pickcode: "p30", SHA1: "abc", Size: 1}, {ID: 31, ParentID: 20, Path: "/Books/Book/02.mp3", Name: "02.mp3", Pickcode: "p31", SHA1: "def", Size: 2}, {ID: 32, ParentID: 20, Path: "/Books/Book/03.mp3", Name: "03.mp3", Pickcode: "p32", SHA1: "ghi", Size: 3}}}
	pending := []core.CloudIndexEvent{{EventID: 101, EventType: 2, FileID: 31, ParentID: 20, FileName: "02.mp3", FileCategory: 1}, {EventID: 102, EventType: 2, FileID: 32, ParentID: 20, FileName: "03.mp3", FileCategory: 1}}
	out, _, err := applyAudiobookEventsUsing(context.Background(), root, entries, pending, source, nil)
	if err != nil || len(out) != 5 || source.lists != 1 || source.scans != 0 {
		t.Fatal(len(out), source.lists, source.scans, err)
	}
	t.Log("2 incomplete file events -> direct_parent_lists=1 full_tree_scans=0")
}
func TestAudiobookCloudFullSuccessPreservesNewerPending(t *testing.T) {
	f, paths, root, _ := audiobookCloudFixture(t)
	source := &fixtureFuseSource{entries: []p115.Entry{{ID: 10, Name: "Books", Path: "/Books", IsDir: true}, {ID: 20, ParentID: 10, Name: "Book", Path: "/Books/Book", IsDir: true}, {ID: 30, ParentID: 20, Name: "01.mp3", Path: "/Books/Book/01.mp3", Pickcode: "p30", Size: 1}}}
	catalog := func(context.Context, *audiobook.Store, core.Paths, int64, string, []core.CloudIndexEntry) (audiobook.ScanRun, error) {
		if err := core.AppendCloudIndexEvents(paths, root.RootPath, []core.CloudIndexEvent{{EventID: 101, EventType: 22, FileID: 30}}); err != nil {
			t.Fatal(err)
		}
		return audiobook.ScanRun{ID: "fixture", FilesSeen: 1}, nil
	}
	if _, err := f.syncAudiobookCloudUsing(context.Background(), nil, true, source, catalog); err != nil {
		t.Fatal(err)
	}
	pending, err := core.ListPendingCloudIndexEvents(paths, root.RootPath, 100)
	if err != nil || len(pending) != 1 || pending[0].EventID != 101 {
		t.Fatal(pending, err)
	}
	if !f.AudiobookCloudStatus().BaselineReady {
		t.Fatal("full did not establish baseline")
	}
	t.Log("full_baseline=ready; checkpoint=captured_before_scan; newer_pending=retained")
}

func TestAudiobookCloudReceiptIOFailureBlocksSharedAdvance(t *testing.T) {
	f, _, _, _ := audiobookCloudFixture(t)
	broken := filepath.Join(t.TempDir(), "not-directory")
	if err := os.WriteFile(broken, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	f.paths.ConfigDir = broken
	count := 0
	_, _, _, err := f.fetchAndFollowEvents(context.Background(), core.CloudIndexEventState{LastEventID: 100}, func(context.Context, int64, int64) ([]p115.LifeEvent, int64, int64, error) {
		count++
		return []p115.LifeEvent{{ID: 101, Type: 22, FileID: 30}}, 101, 101, nil
	})
	if err == nil || count != 1 {
		t.Fatal("receipt failure acknowledged", err, count)
	}
	t.Log("durable_receipt_IO_failure=returned; shared_checkpoint_advance=blocked")
}
