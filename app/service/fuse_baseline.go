package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"runtime"

	"flowpan/app/core"
	"flowpan/app/p115"
)

const FuseMountpoint = "/mnt/cloud"

// Stored with entries and checkpoint in the same existing SQL transaction.
// LocalPath is unused by the independent FUSE index; STRM keeps its own value.
const fuseBaselineVersion = "fuse-baseline-v2"

func FuseContainerRuntime() bool {
	if os.Getenv("FLOWPAN_CONTAINER") == "1" {
		return true
	}
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

// Validate before replacing the last good snapshot, not after committing it.
func validateFuseBaseline(rootPath string, entries []core.CloudIndexEntry) error {
	byID := make(map[int64]core.CloudIndexEntry, len(entries))
	paths := make(map[string]bool, len(entries))
	rootFound := false
	for _, e := range entries {
		if e.ID < 0 || !fusePathWithin(rootPath, e.Path) || paths[e.Path] {
			return fmt.Errorf("invalid FUSE baseline path or id=%d", e.ID)
		}
		if _, exists := byID[e.ID]; exists {
			return fmt.Errorf("duplicate FUSE baseline id=%d", e.ID)
		}
		if e.Path == rootPath {
			if !e.IsDir {
				return errors.New("FUSE baseline root is not a directory")
			}
			rootFound = true
		} else if !validFuseName(e.Name) || path.Base(e.Path) != e.Name || (!e.IsDir && (e.ID == 0 || e.Pickcode == "" || e.Size < 0)) {
			return fmt.Errorf("invalid FUSE baseline entry id=%d", e.ID)
		}
		byID[e.ID], paths[e.Path] = e, true
	}
	if !rootFound {
		return errors.New("FUSE baseline root missing")
	}
	for _, e := range entries {
		if e.Path == rootPath {
			continue
		}
		parent, ok := byID[e.ParentID]
		if !ok || !parent.IsDir || path.Dir(e.Path) != parent.Path {
			return fmt.Errorf("invalid FUSE baseline parent id=%d", e.ID)
		}
	}
	return nil
}

func (v *FuseVolume) InitializeFull(ctx context.Context) error {
	if err := v.FullSync(ctx); err != nil {
		return err
	}
	return v.restoreUploads()
}

// Explicit full sync only. No timers or browse-triggered cloud requests.
func (v *FuseVolume) FullSync(ctx context.Context) (result error) {
	if !v.uploadMu.TryLock() {
		return errors.New("FUSE 上传正在运行，请稍后全量同步")
	}
	defer v.uploadMu.Unlock()
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	if err := v.checkAccount(); err != nil {
		return err
	}
	v.mu.RLock()
	busy := len(v.pending) != 0 || len(v.activeStages) != 0
	v.mu.RUnlock()
	if busy {
		return errors.New("FUSE 存在待提交文件，请完成上传后全量同步")
	}
	if err := os.WriteFile(v.reconcileMarker(), []byte("1\n"), 0600); err != nil {
		return err
	}
	v.needsReconcile = true
	defer func() {
		if result != nil {
			v.snapshotErr = result
		}
	}()
	if err := v.initialize(ctx, false); err != nil {
		return err
	}
	return v.applyFusePending(ctx)
}

// A user-triggered sync enters the SAME receipt/dispatch pipeline as STRM.
// It does not generate STRM files and adds no private ticker or event endpoint.
func (f *Flowpan) SyncFuseIncremental(ctx context.Context, v *FuseVolume) error {
	if err := v.checkAccount(); err != nil {
		return err
	}
	state, ok, err := core.LoadCloudIndexEventState(v.paths, v.Config.PanPath)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("FUSE 缺少基线，请先全量同步")
	}
	sharedRoot := p115.CleanPath(f.Config().StrmPanPath)
	if sharedRoot == "" || sharedRoot == "/" {
		sharedRoot = v.Config.PanPath
	}
	shared, found, err := core.LoadCloudIndexEventState(f.paths, sharedRoot)
	if err != nil {
		return err
	}
	// Never skip an offline follower's older cursor. Dispatch is idempotent.
	if found && ((shared.LastEventID > 0 && (state.LastEventID == 0 || shared.LastEventID < state.LastEventID)) ||
		(shared.LastEventID == 0 && shared.LastEventTime < state.LastEventTime)) {
		state = shared
	}
	if _, err := f.receiveSharedEvents(ctx, sharedRoot, state); err != nil {
		return err
	}
	return v.Sync(ctx)
}

// Preserve receipts for the existing STRM consumer before handing off to FUSE.
// A failed follower never advances the source checkpoint.
func (f *Flowpan) receiveSharedEvents(ctx context.Context, root string, state core.CloudIndexEventState) ([]p115.LifeEvent, error) {
	return f.receiveSharedEventsUsing(ctx, root, state, f.client.LifeEventsSince)
}

func (f *Flowpan) receiveSharedEventsUsing(ctx context.Context, root string, state core.CloudIndexEventState,
	fetch func(context.Context, int64, int64) ([]p115.LifeEvent, int64, int64, error),
) ([]p115.LifeEvent, error) {
	f.sharedEventsMu.Lock()
	defer f.sharedEventsMu.Unlock()
	current, _, err := core.LoadCloudIndexEventState(f.paths, root)
	if err != nil {
		return nil, err
	}
	events, id, at, err := f.fetchAndFollowEvents(ctx, state, func(ctx context.Context, id, at int64) ([]p115.LifeEvent, int64, int64, error) {
		events, nextID, nextTime, err := fetch(ctx, id, at)
		if err != nil {
			return nil, id, at, err
		}
		queue := make([]core.CloudIndexEvent, 0, len(events))
		for _, e := range events {
			if (current.LastEventID > 0 && e.ID <= current.LastEventID) || (current.LastEventID == 0 && current.LastEventTime > 0 && e.UpdateTime < current.LastEventTime) {
				continue
			}
			queue = append(queue, cloudIndexEventFromLife(root, e))
		}
		if err := core.AppendCloudIndexEvents(f.paths, root, queue); err != nil {
			return nil, id, at, err
		}
		return events, nextID, nextTime, nil
	})
	if err != nil {
		return nil, err
	}
	if id < current.LastEventID {
		id = current.LastEventID
	}
	if at < current.LastEventTime {
		at = current.LastEventTime
	}
	if err := core.SaveCloudIndexEventState(f.paths, core.CloudIndexEventState{RootPath: root, LastEventID: id, LastEventTime: at}); err != nil {
		return nil, err
	}
	return events, nil
}
