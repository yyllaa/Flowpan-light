package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func TestFuseFollowsOneExistingEventBatchWithoutFetching(t *testing.T) {
	v, source := fixtureFuse(t)
	f := &Flowpan{} // No cloud client: a consumer attempting a fetch would panic.
	detach := f.FollowFuseVolume(v)
	defer detach()
	var requests atomic.Int32
	events := []p115.LifeEvent{
		{ID: 101, Type: 17, FileID: 21, ParentID: 10, FileName: "new-dir"},
		{ID: 102, Type: 2, FileID: 31, ParentID: 21, FileName: "new.mkv", Pickcode: "new", SHA1: "sha31", Size: 8, FileCategory: 1},
		{ID: 103, Type: 24, FileID: 30, ParentID: 20, FileName: "renamed.mkv", FileCategory: 1},
	}
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_ = json.NewEncoder(w).Encode(events)
	}))
	defer feed.Close()
	fetch := func(ctx context.Context, id, at int64) ([]p115.LifeEvent, int64, int64, error) {
		if id != 100 {
			t.Errorf("shared source cursor=%d", id)
		}
		r, err := http.NewRequestWithContext(ctx, "GET", feed.URL, nil)
		if err != nil {
			return nil, id, at, err
		}
		resp, err := feed.Client().Do(r)
		if err != nil {
			return nil, id, at, err
		}
		defer resp.Body.Close()
		var batch []p115.LifeEvent
		err = json.NewDecoder(resp.Body).Decode(&batch)
		return batch, 103, 103, err
	}
	before := source.scans
	batch, id, _, err := f.fetchAndFollowEvents(context.Background(), core.CloudIndexEventState{LastEventID: 100}, fetch)
	if err != nil || id != 103 || len(batch) != 3 {
		t.Fatal(batch, id, err)
	}
	if requests.Load() != 1 || source.scans != before || source.eventCalls != 0 {
		t.Fatal("duplicate request or scan", requests.Load(), source.scans)
	}
	if e, ok := v.Get(31); !ok || e.Path != "/media/new-dir/new.mkv" {
		t.Fatal("new file missing", e)
	}
	if e, _ := v.Get(30); e.Name != "renamed.mkv" {
		t.Fatal("rename missing", e)
	}
	// Passive local processing and duplicate delivery never fetch or reapply.
	if err := v.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := f.followFuseEvents(context.Background(), events); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 || source.scans != before {
		t.Fatal("passive processing fetched")
	}
	detach()
	if err := f.followFuseEvents(context.Background(), []p115.LifeEvent{{ID: 104, Type: 22, FileID: 31}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := v.Get(31); !ok {
		t.Fatal("detached consumer received event")
	}
	t.Log("SHARED_EVENT_FOLLOW fetch_HTTP=1 FUSE_event_HTTP=0 metadata_rescans=0 create=PASS rename=PASS duplicate=PASS detach=PASS")
}

func TestFuseFollowerFailuresRetainLocalWork(t *testing.T) {
	v, source := fixtureFuse(t)
	f := &Flowpan{}
	defer f.FollowFuseVolume(v)()
	source.failTree = true
	events := []p115.LifeEvent{{ID: 101, Type: 2, FileID: 31, ParentID: 20, FileName: "incomplete.mkv", FileCategory: 1}}
	if err := f.followFuseEvents(context.Background(), events); err != nil {
		t.Fatal("durable apply failure blocked the shared feed", err)
	}
	pending, err := core.ListPendingCloudIndexEvents(v.paths, v.Config.PanPath, 512)
	if err != nil || len(pending) != 1 {
		t.Fatal("lost durable event", pending, err)
	}
	source.failTree = false
	source.entries = append(source.entries, p115.Entry{ID: 31, ParentID: 20, Path: "/media/sub/incomplete.mkv", Name: "incomplete.mkv", Pickcode: "p31", Size: 1})
	if err := f.followFuseEvents(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := v.Get(31); !ok {
		t.Fatal("empty common batch did not retry local work")
	}
	_, _, _, err = f.fetchAndFollowEvents(context.Background(), core.CloudIndexEventState{}, func(context.Context, int64, int64) ([]p115.LifeEvent, int64, int64, error) {
		return nil, 0, 0, errors.New("shared source failed")
	})
	if err == nil {
		t.Fatal("fetch failure swallowed")
	}
	t.Log("FOLLOW_RETRY pending_retained=1 empty_common_batch_retry=PASS private_fetch=0")
}

func TestFuseFollowerConcurrentDetach(t *testing.T) {
	v, _ := fixtureFuse(t)
	f := &Flowpan{}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				detach := f.FollowFuseVolume(v)
				_ = f.followFuseEvents(context.Background(), nil)
				detach()
			}
		}()
	}
	wg.Wait()
}

func TestFuseCloudCheckpointUsesOnlyLocalExistingState(t *testing.T) {
	v, source := fixtureFuse(t)
	paths := core.Paths{ConfigDir: t.TempDir()}
	f := &Flowpan{paths: paths, config: core.Config{StrmPanPath: "/project-events"}}
	if err := core.SaveCloudIndexEventState(paths, core.CloudIndexEventState{RootPath: "/project-events", LastEventID: 200, LastEventTime: 200}); err != nil {
		t.Fatal(err)
	}
	cloud := fuseCloudSource{f: f} // nil client proves Latest makes no network call.
	event, found, err := cloud.Latest(context.Background())
	if err != nil || !found || event.ID != 200 {
		t.Fatal(event, found, err)
	}
	// Preserve the local scan fixture while substituting the common checkpoint.
	v.source = checkpointFuseSource{source, cloud}
	source.entries[2].Name = "offline-renamed.mkv"
	source.entries[2].Path = "/media/sub/offline-renamed.mkv"
	if err := core.AppendCloudIndexEvents(v.paths, v.Config.PanPath, []core.CloudIndexEvent{{EventID: 150, EventType: 22, FileID: 30}}); err != nil {
		t.Fatal(err)
	}
	before := source.scans
	if err := v.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if source.scans != before+1 {
		t.Fatal("missed shared events did not rebuild")
	}
	if err := v.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e, ok := v.Get(30); !ok || e.Name != "offline-renamed.mkv" {
		t.Fatal("stale queued event overwrote new snapshot", e, ok)
	}
	t.Log("LOCAL_CHECKPOINT event_HTTP=0 missed_common_progress=rebuild stale_pending=cleared")
}

type checkpointFuseSource struct {
	*fixtureFuseSource
	cloud fuseCloudSource
}

func (s checkpointFuseSource) Latest(ctx context.Context) (p115.LifeEvent, bool, error) {
	return s.cloud.Latest(ctx)
}
