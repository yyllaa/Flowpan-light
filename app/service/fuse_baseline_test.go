package service

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"flowpan/app/core"
	"flowpan/app/p115"
)

type baselineProbeSource struct {
	*fixtureFuseSource
	empty, invalid, offline bool
}

func (s *baselineProbeSource) Tree(ctx context.Context, root p115.Entry) ([]p115.Entry, []p115.Entry, error) {
	if s.offline {
		return nil, nil, errors.New("network unavailable")
	}
	if s.empty {
		s.scans++
		return nil, nil, nil
	}
	if s.invalid {
		s.scans++
		return nil, []p115.Entry{{ID: 90, ParentID: 999, Path: root.Path + "/bad.txt", Name: "bad.txt", Pickcode: "pc"}}, nil
	}
	return s.fixtureFuseSource.Tree(ctx, root)
}

func TestFuseBaselineLegacyRootOnlyRebuildsOnce(t *testing.T) {
	v, source := fixtureFuse(t)
	ctx := context.Background()
	if err := core.ReplaceCloudIndexSnapshot(v.paths, core.CloudIndexRoot{RootPath: "/media", RootID: 10}, []core.CloudIndexEntry{v.Root()}, core.CloudIndexEventState{RootPath: "/media", LastEventID: 100}); err != nil {
		t.Fatal(err)
	}
	before := source.scans
	v2 := &FuseVolume{Config: v.Config, paths: v.paths, source: source, reader: v.reader}
	if err := v2.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := v2.Get(30); !ok || source.scans != before+1 {
		t.Fatal("legacy root-only snapshot silently reused")
	}
	root, _, _ := core.LoadCloudIndexRoot(v.paths, "/media")
	if root.LocalPath != fuseBaselineVersion || v2.Health()["baseline_ready"] != true {
		t.Fatal("baseline completion missing")
	}
	v3 := &FuseVolume{Config: v.Config, paths: v.paths, source: source, reader: v.reader}
	if err := v3.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		v3.List(10)
		v3.Get(30)
		v3.Health()
	}
	if source.scans != before+1 {
		t.Fatal("unchanged restart or browse scanned cloud")
	}
	t.Log("LEGACY baseline=repaired_once restart_cloud_scans=0 browse_cloud_requests=0")
}

func TestFuseBaselineFullFailurePreservesSnapshotAndRecovers(t *testing.T) {
	v, source := fixtureFuse(t)
	before, _ := core.ListCloudIndexEntries(v.paths, "/media")
	p := &baselineProbeSource{fixtureFuseSource: source, invalid: true}
	v.source = p
	if err := v.FullSync(context.Background()); err == nil {
		t.Fatal("invalid parent committed")
	}
	after, _ := core.ListCloudIndexEntries(v.paths, "/media")
	if !reflect.DeepEqual(before, after) || !v.needsReconcile || v.Health()["baseline_ready"] != false {
		t.Fatal("failed full replaced snapshot or reported ready")
	}
	if _, ok := v.Get(30); !ok {
		t.Fatal("failed full erased mounted files")
	}
	p.invalid = false
	if err := v.FullSync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(v.reconcileMarker()); !os.IsNotExist(err) {
		t.Fatal("recovery marker survived success", err)
	}
	if v.Health()["baseline_ready"] != true {
		t.Fatal("recovery not ready")
	}
	t.Log("FULL invalid_scan=blocked original_snapshot=retained recovery=PASS restart=not_required")
}

func TestFuseBaselineEmptyScanIsVerifiedNotAssumed(t *testing.T) {
	v, source := fixtureFuse(t)
	p := &baselineProbeSource{fixtureFuseSource: source, empty: true}
	v.source = p
	before := source.lists
	if err := v.FullSync(context.Background()); err == nil {
		t.Fatal("false empty accepted")
	}
	if source.lists != before+1 {
		t.Fatal("missing targeted empty verification")
	}
	if _, ok := v.Get(30); !ok {
		t.Fatal("false empty erased original")
	}
	source.entries = source.entries[:1]
	if err := v.FullSync(context.Background()); err != nil {
		t.Fatal("legitimate empty rejected", err)
	}
	if len(v.List(10)) != 0 || v.Health()["baseline_ready"] != true {
		t.Fatal("empty directory not completed")
	}
	before = source.scans
	if err := v.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if source.scans != before {
		t.Fatal("valid empty rescanned on restart")
	}
	t.Log("EMPTY false_empty=preserved genuine_empty=valid restart_cloud_requests=0")
}

func TestFuseBaselineCorruptionRepairAndUploadGuard(t *testing.T) {
	v, source := fixtureFuse(t)
	if err := core.ReplaceCloudIndexSnapshot(v.paths, core.CloudIndexRoot{RootPath: "/media", RootID: 10, LocalPath: fuseBaselineVersion}, nil, core.CloudIndexEventState{RootPath: "/media", LastEventID: 100}); err != nil {
		t.Fatal(err)
	}
	before := source.scans
	if err := v.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if source.scans != before+1 {
		t.Fatal("corrupt completed baseline not repaired")
	}
	v.pending = map[int64]core.CloudIndexEntry{-1: {ID: -1}}
	before = source.scans
	if err := v.FullSync(context.Background()); err == nil || source.scans != before {
		t.Fatal("full raced staged upload")
	}
}

func TestFuseContainerPathIsFixed(t *testing.T) {
	t.Setenv("FLOWPAN_CONTAINER", "1")
	cfg, err := ValidateFuseConfig(FuseConfig{Enabled: true, PanPath: "/音乐", Mountpoint: "/cloud/cloud"})
	if err != nil || cfg.Mountpoint != FuseMountpoint {
		t.Fatal(cfg, err)
	}
	if _, err := ValidateFuseConfig(FuseConfig{PanPath: "/音乐", Mountpoint: "/other"}); err != nil {
		t.Fatal(err)
	}
}

func TestFuseSharedReceiptDispatchPreservesStrmQueue(t *testing.T) {
	v, source := fixtureFuse(t)
	f := &Flowpan{paths: core.Paths{ConfigDir: t.TempDir()}}
	defer f.FollowFuseVolume(v)()
	state := core.CloudIndexEventState{RootPath: "/strm", LastEventID: 100, LastEventTime: 100}
	if err := core.SaveCloudIndexEventState(f.paths, state); err != nil {
		t.Fatal(err)
	}
	before := source.scans
	calls := 0
	fetch := func(context.Context, int64, int64) ([]p115.LifeEvent, int64, int64, error) {
		calls++
		return []p115.LifeEvent{{ID: 101, UpdateTime: 101, Type: 2, FileID: 31, ParentID: 20, FileName: "new.txt", Pickcode: "pc31", SHA1: "sha31", Size: 4, FileCategory: 1}}, 101, 101, nil
	}
	if _, err := f.receiveSharedEventsUsing(context.Background(), "/strm", state, fetch); err != nil {
		t.Fatal(err)
	}
	if e, ok := v.Get(31); !ok || e.Name != "new.txt" {
		t.Fatal("shared event not dispatched", e)
	}
	queue, err := core.ListPendingCloudIndexEvents(f.paths, "/strm", 512)
	if err != nil || len(queue) != 1 || source.scans != before || calls != 1 {
		t.Fatal("queue lost or duplicate scan", queue, err, calls)
	}
	if err := core.DeleteCloudIndexEvents(f.paths, "/strm", []int64{101}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.receiveSharedEventsUsing(context.Background(), "/strm", state, fetch); err != nil {
		t.Fatal(err)
	}
	queue, err = core.ListPendingCloudIndexEvents(f.paths, "/strm", 512)
	if err != nil || len(queue) != 0 {
		t.Fatal("older follower requeued acknowledged STRM event", queue, err)
	}
	t.Log("SHARED_RECEIPT fetch_per_sync=1 FUSE_extra_event_fetch=0 metadata_rescan=0 STRM_receipt=retained duplicate=ignored")
}
