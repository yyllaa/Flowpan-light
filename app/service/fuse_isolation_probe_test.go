package service

import (
	"context"
	"flowpan/app/core"
	"flowpan/app/p115"
	"os"
	"testing"
)

func TestFuseIsolationProbe(t *testing.T) {
	v, s := fixtureFuse(t)
	s.failTree = true
	f := &Flowpan{}
	defer f.FollowFuseVolume(v)()
	batch := []p115.LifeEvent{{ID: 101, Type: 2, FileID: 31, ParentID: 20, FileName: "sparse", FileCategory: 1}}
	_, _, _, err := f.fetchAndFollowEvents(context.Background(), core.CloudIndexEventState{LastEventID: 100}, func(context.Context, int64, int64) ([]p115.LifeEvent, int64, int64, error) {
		return batch, 101, 101, nil
	})
	blocked := err != nil
	legacy := os.Getenv("FLOWPAN_FUSE_EXPECT_LEGACY_ISOLATION") == "1"
	pending, e := core.ListPendingCloudIndexEvents(v.paths, v.Config.PanPath, 512)
	if e != nil || len(pending) != 1 || blocked != legacy {
		t.Fatal(err, e, len(pending), legacy)
	}
	t.Logf("ISOLATION_PROBE shared_feed_blocked=%t durable_pending=1", blocked)
}
