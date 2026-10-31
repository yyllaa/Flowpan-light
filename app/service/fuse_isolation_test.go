package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

type heldUploadWriter struct {
	*fixtureFuseWriter
	started, release chan struct{}
	result           p115.CookieUploadResult
}

func (w *heldUploadWriter) CookieUploadFile(ctx context.Context, o p115.CookieUploadOptions) (p115.CookieUploadResult, error) {
	r, err := w.fixtureFuseWriter.CookieUploadFile(ctx, o)
	w.result = r
	close(w.started)
	select {
	case <-ctx.Done():
		return r, ctx.Err()
	case <-w.release:
		return r, err
	}
}

func TestFuseUploadShortLockAndCommitGuards(t *testing.T) {
	for _, mode := range []string{"rename-parent", "external-conflict", "own-echo", "account-switch"} {
		t.Run(mode, func(t *testing.T) {
			v, base := writeFixture(t)
			w := &heldUploadWriter{fixtureFuseWriter: base, started: make(chan struct{}), release: make(chan struct{})}
			v.writer = w
			file := filepath.Join(t.TempDir(), "music")
			if err := os.WriteFile(file, []byte("music"), 0600); err != nil {
				t.Fatal(err)
			}
			stage, err := v.StageFile(context.Background(), 20, "song.flac")
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- v.CommitFile(context.Background(), stage.ID, file) }()
			<-w.started
			released := false
			defer func() {
				if !released {
					close(w.release)
					<-done
				}
			}()
			progress := make(chan error, 1)
			go func() {
				_, err := v.StageFile(context.Background(), 10, "another.flac")
				if err == nil {
					var batch []p115.LifeEvent
					switch mode {
					case "rename-parent":
						batch = []p115.LifeEvent{{ID: 101, Type: 20, FileID: 20, ParentID: 10, FileName: "renamed"}}
					case "external-conflict":
						batch = []p115.LifeEvent{{ID: 101, Type: 2, FileID: 999, ParentID: 20, FileName: "song.flac", Size: 5, Pickcode: "external", SHA1: "other", FileCategory: 1}}
					case "own-echo":
						r := w.result
						batch = []p115.LifeEvent{{ID: 101, Type: 2, FileID: r.FileID, ParentID: 20, FileName: r.Name, Size: r.Size, Pickcode: r.Pickcode, SHA1: r.SHA1, FileCategory: 1}}
					}
					err = v.Sync(context.Background(), batch)
				}
				progress <- err
			}()
			select {
			case err := <-progress:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("upload held the volume lock")
			}
			if mode == "account-switch" {
				v.credential = "UID=123_A1"
				v.currentCredential = func() string { return "UID=456_A1" }
			}
			close(w.release)
			released = true
			err = <-done
			switch mode {
			case "external-conflict":
				if !errors.Is(err, syscall.EEXIST) {
					t.Fatal(err)
				}
				if e, ok := v.Get(999); !ok || e.Pickcode != "external" {
					t.Fatal(e, ok)
				}
			case "account-switch":
				if err == nil {
					t.Fatal("published after account switch")
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				e, ok := v.Get(stage.ID)
				if !ok || e.ID <= 0 {
					t.Fatal(e, ok)
				}
				if mode == "rename-parent" && e.Path != "/media/renamed/song.flac" {
					t.Fatal(e.Path)
				}
			}
			if base.uploads != 1 {
				t.Fatal("upload replayed", base.uploads)
			}
		})
	}
	t.Log("UPLOAD_LOCK staging_during_upload=PASS events_during_upload=PASS renamed_parent=PASS conflict=EEXIST own_echo=PASS account_switch=blocked upload_attempts=1")
}

func TestFuseHandoffPersistenceFailureBlocksButOtherFollowersReceive(t *testing.T) {
	bad, _ := fixtureFuse(t)
	good, _ := fixtureFuse(t)
	bad.paths.CloudIndexFile = t.TempDir()
	f := &Flowpan{}
	defer f.FollowFuseVolume(bad)()
	defer f.FollowFuseVolume(good)()
	batch := []p115.LifeEvent{{ID: 101, Type: 2, FileID: 31, ParentID: 20, FileName: "new", Size: 1, Pickcode: "pc31", SHA1: "sha31", FileCategory: 1}}
	if err := f.followFuseEvents(context.Background(), batch); err == nil {
		t.Fatal("failed storage acknowledged")
	}
	if _, ok := good.Get(31); !ok {
		t.Fatal("one failed follower prevented delivery to another")
	}
	t.Log("HANDOFF_GUARD persistence_failure=blocks_checkpoint other_follower=received")
}

func TestFuseDeferredApplyRecoveryWithoutRefetch(t *testing.T) {
	v, s := fixtureFuse(t)
	f := &Flowpan{}
	defer f.FollowFuseVolume(v)()
	s.failTree = true
	batch := []p115.LifeEvent{{ID: 101, Type: 2, FileID: 31, ParentID: 20, FileName: "sparse", FileCategory: 1}}
	if err := f.followFuseEvents(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	state, _, err := core.LoadCloudIndexEventState(v.paths, v.Config.PanPath)
	if err != nil || state.LastEventID != 101 {
		t.Fatal(state, err)
	}
	s.failTree = false
	s.entries = append(s.entries, p115.Entry{ID: 31, ParentID: 20, Path: "/media/sub/sparse", Name: "sparse", Size: 1, Pickcode: "pc31"})
	if err := f.followFuseEvents(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := v.Get(31); !ok {
		t.Fatal("durable work not recovered")
	}
	pending, _ := core.ListPendingCloudIndexEvents(v.paths, v.Config.PanPath, 512)
	if len(pending) != 0 {
		t.Fatal(pending)
	}
	t.Log("DEFERRED_APPLY received_checkpoint=101 pending_recovered=1 private_event_fetch=0")
}

func TestFuseOfflineGapSurvivesReceiptAndRestart(t *testing.T) {
	v, s := fixtureFuse(t)
	shared := core.Paths{ConfigDir: t.TempDir()}
	f := &Flowpan{paths: shared, config: core.Config{StrmPanPath: "/events"}}
	if err := core.SaveCloudIndexEventState(shared, core.CloudIndexEventState{RootPath: "/events", LastEventID: 200}); err != nil {
		t.Fatal(err)
	}
	v.source = checkpointFuseSource{s, fuseCloudSource{f: f}}
	s.failTree = true
	if err := v.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer f.FollowFuseVolume(v)()
	if err := f.followFuseEvents(context.Background(), []p115.LifeEvent{{ID: 201, Type: 22, FileID: 999}}); err != nil {
		t.Fatal(err)
	}
	state, _, _ := core.LoadCloudIndexEventState(v.paths, v.Config.PanPath)
	if state.LastEventID != 201 {
		t.Fatal(state)
	}
	restarted := &FuseVolume{Config: v.Config, paths: v.paths, source: v.source, reader: v.reader}
	if err := restarted.Initialize(context.Background()); err != nil || restarted.SnapshotError() == nil {
		t.Fatal("restart forgot offline gap", err)
	}
	s.failTree = false
	s.entries[2].Name = "after-gap.mkv"
	s.entries[2].Path = "/media/sub/after-gap.mkv"
	if err := restarted.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e, ok := restarted.Get(30); !ok || e.Name != "after-gap.mkv" {
		t.Fatal(e, ok)
	}
	if _, err := os.Stat(restarted.reconcileMarker()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("gap marker not cleared", err)
	}
	t.Log("OFFLINE_RESTART receipt=201 gap_marker=retained restart_rebuild=required recovered_metadata=PASS marker_after_recovery=cleared")
}
