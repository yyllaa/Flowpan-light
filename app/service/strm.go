package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func (f *Flowpan) GenerateStrm(ctx context.Context, baseURL string) (StrmGenerateResult, error) {
	cfg := f.Config()
	internalBaseURL, err := resolveStrmInternalBaseURL(cfg.StrmInternalBaseURL, baseURL)
	if err != nil {
		return StrmGenerateResult{}, err
	}
	return f.generateStrm(ctx, cfg, internalBaseURL)
}

func (f *Flowpan) generateStrm(ctx context.Context, cfg core.Config, baseURL string) (StrmGenerateResult, error) {
	if !cfg.StrmEnabled {
		return StrmGenerateResult{}, errors.New("\u8bf7\u5148\u542f\u7528 STRM")
	}
	if strings.TrimSpace(cfg.StrmLocalPath) == "" {
		return StrmGenerateResult{}, errors.New("\u672c\u5730\u8f93\u51fa\u76ee\u5f55\u4e0d\u80fd\u4e3a\u7a7a")
	}
	if strings.TrimSpace(cfg.StrmPanPath) == "" {
		return StrmGenerateResult{}, errors.New("115\u7f51\u76d8\u76ee\u5f55\u4e0d\u80fd\u4e3a\u7a7a")
	}
	exts := strmExtSet(cfg.StrmMediaExts)
	if len(exts) == 0 {
		return StrmGenerateResult{}, errors.New("\u5a92\u4f53\u540e\u7f00\u4e0d\u80fd\u4e3a\u7a7a")
	}
	rootPath := p115.CleanPath(cfg.StrmPanPath)
	eventCheckpoint, saveEventCheckpoint := f.captureStrmEventCheckpoint(ctx, rootPath)
	client := f.client.WithAPIWaitTime(cfg.StrmRequestInterval)
	baseURL = strings.TrimRight(baseURL, "/")
	result := StrmGenerateResult{}
	progress := newStrmProgressReporter(f, "strm", 25, 2*time.Second)
	expected := map[string]bool{}
	dbPath := filepath.Join(f.paths.ConfigDir, "strm.db")
	previous, err := loadStrmManifest(dbPath, cfg.StrmLocalPath)
	if err != nil {
		return result, err
	}
	indexEntries := make([]core.CloudIndexEntry, 0, 256)
	indexEntry := func(entry p115.Entry) {
		indexEntries = append(indexEntries, core.CloudIndexEntry{
			ID:         entry.ID,
			ParentID:   entry.ParentID,
			Path:       entry.Path,
			Name:       entry.Name,
			IsDir:      entry.IsDir,
			Pickcode:   entry.Pickcode,
			Size:       entry.Size,
			SHA1:       entry.SHA1,
			UpdateTime: entry.UpdateTime,
		})
	}
	processEntry := func(entry p115.Entry) bool {
		indexEntry(entry)
		if entry.IsDir {
			return true
		}
		result.Total++
		defer progress.MaybeLog(result.Total, "processed=%d generated=%d reused=%d skipped=%d failed=%d removed=%d path=%s", result.Total, result.Generated, result.Reused, result.Skipped, result.Failed, result.Removed, entry.Path)
		plan, err := f.managedOutputPlan(cfg, entry, exts)
		if err != nil {
			result.Failed++
			result.addDetail("failed", entry, "", err.Error())
			return true
		}
		if plan.Mode == "" {
			result.Skipped++
			result.addDetail("skipped", entry, "", "\u672a\u547d\u4e2d\u5a92\u4f53\u540e\u7f00\u6216\u4e0b\u8f7d\u89c4\u5219")
			return true
		}
		relPath, err := strmRelativePath(cfg.StrmLocalPath, plan.Path)
		if err != nil {
			result.Failed++
			result.addDetail("failed", entry, plan.Path, err.Error())
			return true
		}
		expected[relPath] = true
		if plan.Mode == "download" {
			result.Skipped++
			result.addDetail("skipped", entry, plan.Path, "\u771f\u5b9e\u6587\u4ef6\u4e0b\u8f7d\u4e0d\u5728\u5168\u91cf STRM \u751f\u6210\u9636\u6bb5\u6267\u884c")
			return true
		}
		if entry.Pickcode == "" {
			result.Failed++
			result.addDetail("failed", entry, plan.Path, "\u7f3a\u5c11 pickcode")
			return true
		}
		strmURL := f.strmURL(cfg, baseURL, entry)
		status, err := syncStrmFile(plan.Path, strmURL)
		if err != nil {
			result.Failed++
			result.addDetail("failed", entry, plan.Path, err.Error())
			return true
		}
		switch status {
		case "reused":
			result.Reused++
			result.addDetail("reused", entry, plan.Path, "\u5185\u5bb9\u672a\u53d8\u5316\uff0c\u76f4\u63a5\u590d\u7528")
		case "updated":
			result.Generated++
			result.addDetail("updated", entry, plan.Path, "\u5185\u5bb9\u53d8\u5316\uff0c\u5df2\u66f4\u65b0")
		default:
			result.Generated++
			result.addDetail("generated", entry, plan.Path, "\u5df2\u751f\u6210")
		}
		return true
	}
	root, err := f.resolveTarget(ctx, cfg.StrmPanPath, false)
	if err != nil {
		return result, err
	}
	if root.Path == "" {
		root.Path = f.displayPath(cfg.StrmPanPath, root)
	}
	if root.IsDir {
		indexEntry(root)
		dirs, files, err := client.WebDownloadTree(ctx, root)
		if err != nil {
			return result, err
		}
		progress.Log("扫描完成 directories=%d files=%d root=%s", len(dirs)+1, len(files), root.Path)
		for _, entry := range dirs {
			indexEntry(entry)
		}
		for _, entry := range files {
			processEntry(entry)
		}
	} else {
		processEntry(root)
	}
	if err != nil {
		return result, err
	}
	removed, err := f.cleanMissingStrm(cfg, expected, previous)
	if err != nil {
		return result, err
	}
	result.Removed = removed
	progress.Log("清理完成 removed=%d expected=%d", result.Removed, len(expected))
	if err := saveStrmManifest(dbPath, cfg.StrmLocalPath, strmManifest{
		PanPath: rootPath,
		Files:   sortedManifestFiles(expected),
	}); err != nil {
		return result, err
	}
	if err := core.ReplaceCloudIndex(f.paths, core.CloudIndexRoot{
		RootPath:  rootPath,
		RootID:    root.ID,
		LocalPath: cfg.StrmLocalPath,
	}, indexEntries); err != nil {
		return result, err
	}
	if saveEventCheckpoint {
		if err := core.SaveCloudIndexEventState(f.paths, eventCheckpoint); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (f *Flowpan) captureStrmEventCheckpoint(ctx context.Context, rootPath string) (core.CloudIndexEventState, bool) {
	if f == nil || f.client == nil {
		return core.CloudIndexEventState{RootPath: rootPath}, false
	}
	return captureStrmEventCheckpointWith(ctx, rootPath, f.client.LatestLifeEvent, f.log)
}

func captureStrmEventCheckpointWith(ctx context.Context, rootPath string, latest func(context.Context) (p115.LifeEvent, bool, error), logf func(string, ...any)) (core.CloudIndexEventState, bool) {
	state := core.CloudIndexEventState{RootPath: rootPath}
	event, found, err := latest(ctx)
	if err != nil {
		if logf != nil {
			logf("[strm] event checkpoint skipped: %v", err)
		}
		return state, false
	}
	if found {
		state.LastEventID = event.ID
		state.LastEventTime = event.UpdateTime
	}
	return state, true
}

func (f *Flowpan) DownloadStrmAssets(ctx context.Context) (StrmGenerateResult, error) {
	return f.downloadStrmAssets(ctx, f.Config())
}

func (f *Flowpan) downloadStrmAssets(ctx context.Context, cfg core.Config) (StrmGenerateResult, error) {
	if !cfg.StrmEnabled {
		return StrmGenerateResult{}, errors.New("\u8bf7\u5148\u542f\u7528 STRM")
	}
	if strings.TrimSpace(cfg.StrmLocalPath) == "" {
		return StrmGenerateResult{}, errors.New("\u672c\u5730\u8f93\u51fa\u76ee\u5f55\u4e0d\u80fd\u4e3a\u7a7a")
	}
	if strings.TrimSpace(cfg.StrmPanPath) == "" {
		return StrmGenerateResult{}, errors.New("115\u7f51\u76d8\u76ee\u5f55\u4e0d\u80fd\u4e3a\u7a7a")
	}
	exts := strmExtSet(cfg.StrmMediaExts)
	client := f.client.WithAPIWaitTime(cfg.StrmRequestInterval)

	result := StrmGenerateResult{}
	progress := newStrmProgressReporter(f, "strm-assets", 25, 2*time.Second)
	processEntry := func(entry p115.Entry) bool {
		if entry.IsDir {
			return true
		}
		result.Total++
		defer progress.MaybeLog(result.Total, "processed=%d downloaded=%d reused=%d skipped=%d failed=%d path=%s", result.Total, result.Downloaded, result.DownloadReused, result.Skipped, result.Failed, entry.Path)
		plan, err := f.managedOutputPlan(cfg, entry, exts)
		if err != nil {
			result.Failed++
			result.addDetail("failed", entry, "", err.Error())
			return true
		}
		if plan.Mode == "" {
			result.Skipped++
			result.addDetail("skipped", entry, "", "\u672a\u547d\u4e2d\u5b57\u5e55\u3001\u5143\u6570\u636e\u6216\u56fe\u7247\u4e0b\u8f7d\u89c4\u5219")
			return true
		}
		if plan.Mode == "strm" {
			result.Skipped++
			return true
		}
		if entry.Pickcode == "" {
			result.Failed++
			result.addDetail("failed", entry, plan.Path, "\u7f3a\u5c11 pickcode")
			return true
		}
		status, err := f.syncDownloadedFile(ctx, cfg, entry, plan.Path)
		if err != nil {
			result.Failed++
			result.addDetail("failed", entry, plan.Path, err.Error())
			return true
		}
		if status == "reused" {
			result.DownloadReused++
			result.addDetail("download_reused", entry, plan.Path, "\u5185\u5bb9\u672a\u53d8\u5316\uff0c\u76f4\u63a5\u590d\u7528")
		} else {
			result.Downloaded++
			result.addDetail("downloaded", entry, plan.Path, "\u5df2\u4e0b\u8f7d")
		}
		return true
	}

	root, err := f.resolveTarget(ctx, cfg.StrmPanPath, false)
	if err != nil {
		return result, err
	}
	if root.Path == "" {
		root.Path = f.displayPath(cfg.StrmPanPath, root)
	}
	if root.IsDir {
		dirs, files, err := client.WebDownloadTree(ctx, root)
		if err != nil {
			return result, err
		}
		_ = dirs
		progress.Log("扫描完成 files=%d root=%s", len(files), root.Path)
		// ponytail: keep asset downloads single-threaded to reduce 115 risk.
		for _, entry := range files {
			processEntry(entry)
		}
	} else {
		processEntry(root)
	}
	return result, nil
}

func (f *Flowpan) SyncIncrementalFromEvents(ctx context.Context, baseURL string) (IncrementalSyncResult, error) {
	cfg := f.Config()
	internalBaseURL, err := resolveStrmInternalBaseURL(cfg.StrmInternalBaseURL, baseURL)
	if err != nil {
		return IncrementalSyncResult{}, err
	}
	return f.syncIncrementalFromEvents(ctx, cfg, internalBaseURL)
}

func (f *Flowpan) syncIncrementalFromEvents(ctx context.Context, cfg core.Config, baseURL string) (IncrementalSyncResult, error) {
	return f.applyIncrementalFromEvents(ctx, cfg, baseURL, true)
}
func (f *Flowpan) applyIncrementalFromEvents(ctx context.Context, cfg core.Config, baseURL string, receive bool) (IncrementalSyncResult, error) {
	baseURL = strings.TrimRight(baseURL, "/")
	rootPath := p115.CleanPath(cfg.StrmPanPath)
	progress := newStrmProgressReporter(f, "strm", 20, 2*time.Second)
	if rootPath == "" || rootPath == "/" {
		return IncrementalSyncResult{}, errors.New("\u4e8b\u4ef6\u589e\u91cf\u540c\u6b65\u524d\u5fc5\u987b\u5148\u8bbe\u7f6e\u5177\u4f53\u7684 115 \u7f51\u76d8\u76ee\u5f55\uff0c\u4e0d\u80fd\u76f4\u63a5\u5bf9\u6839\u76ee\u5f55\u6267\u884c")
	}
	rootState, ok, err := core.LoadCloudIndexRoot(f.paths, rootPath)
	if err != nil {
		return IncrementalSyncResult{}, err
	}
	if !ok {
		return IncrementalSyncResult{}, errors.New("\u589e\u91cf\u57fa\u7ebf\u7f3a\u5931\uff0c\u8bf7\u5148\u91cd\u65b0\u6267\u884c\u4e00\u6b21\u5168\u91cf\u540c\u6b65")
	}
	checkpoint, ok, err := core.LoadCloudIndexEventState(f.paths, rootPath)
	if err != nil {
		return IncrementalSyncResult{}, err
	}
	if !ok {
		latest, found, err := f.client.LatestLifeEvent(ctx)
		if err != nil {
			return IncrementalSyncResult{}, err
		}
		if found {
			if err := core.SaveCloudIndexEventState(f.paths, core.CloudIndexEventState{
				RootPath:      rootPath,
				LastEventID:   latest.ID,
				LastEventTime: latest.UpdateTime,
			}); err != nil {
				return IncrementalSyncResult{}, err
			}
		}
		return IncrementalSyncResult{Initialized: true}, nil
	}

	if receive {
		if _, err := f.receiveSharedEvents(ctx, rootPath, checkpoint); err != nil {
			return IncrementalSyncResult{}, err
		}
	}

	pendingEvents, err := core.ListPendingCloudIndexEvents(f.paths, rootPath, 512)
	if err != nil {
		return IncrementalSyncResult{}, err
	}
	mergedEvents := coalescePendingCloudIndexEvents(pendingEvents)
	result := IncrementalSyncResult{
		Events:         len(pendingEvents),
		MergedEvents:   len(mergedEvents),
		directoryCache: make(map[string]incrementalDirectoryCacheEntry),
	}
	if len(mergedEvents) == 0 {
		return result, nil
	}
	if result.MergedEvents > 0 && result.MergedEvents != result.Events {
		progress.Log("增量开始 events=%d merged=%d root=%s", result.Events, result.MergedEvents, rootPath)
	} else {
		progress.Log("增量开始 events=%d root=%s", result.Events, rootPath)
	}
	var completedIDs []int64
	completedSet := map[int64]bool{}
	processedEvents := 0
	appendCompleted := func(ids []int64) {
		for _, id := range ids {
			if completedSet[id] {
				continue
			}
			completedSet[id] = true
			completedIDs = append(completedIDs, id)
		}
	}

	if len(mergedEvents) >= incrementalRootBurstThreshold {
		failedBefore := result.Failed
		changed, err := f.syncIncrementalDirectory(ctx, cfg, rootPath, rootPath, baseURL, &result)
		if err != nil {
			return result, err
		}
		if result.Failed > failedBefore {
			for _, pending := range mergedEvents {
				for _, eventID := range pending.EventIDs {
					_ = core.UpdateCloudIndexEventError(f.paths, rootPath, eventID, "directory sync reported failed item(s)")
				}
			}
			return result, nil
		}
		if changed {
			result.Directories++
		}
		for _, pending := range mergedEvents {
			appendCompleted(pending.EventIDs)
		}
		processedEvents = len(mergedEvents)
		progress.Log("增量进度 processed=%d/%d directories=%d generated=%d reused=%d downloaded=%d download_reused=%d removed=%d failed=%d", processedEvents, result.Events, result.Directories, result.Generated, result.Reused, result.Downloaded, result.DownloadReused, result.Removed, result.Failed)
		if err := core.DeleteCloudIndexEvents(f.paths, rootPath, completedIDs); err != nil {
			return result, err
		}
		return result, nil
	}

	parentBursts := collectIncrementalParentBursts(mergedEvents, incrementalDirBurstThreshold)
	for _, burst := range parentBursts {
		parentEntry, ok, err := core.FindCloudIndexEntryByID(f.paths, rootPath, burst.ParentID)
		if err != nil || !ok || !parentEntry.IsDir {
			continue
		}
		dirs := map[string]bool{p115.CleanPath(parentEntry.Path): true}
		for _, pending := range mergedEvents {
			if pending.Event.ParentID != burst.ParentID {
				continue
			}
			oldEntry, oldOK, findErr := core.FindCloudIndexEntryByID(f.paths, rootPath, pending.Event.FileID)
			if findErr != nil || !oldOK {
				continue
			}
			dirs[p115.CleanPath(path.Dir(oldEntry.Path))] = true
		}
		failedBefore := result.Failed
		changed := false
		dirPaths := make([]string, 0, len(dirs))
		for dirPath := range dirs {
			dirPaths = append(dirPaths, dirPath)
		}
		// Parents sort before descendants so a successful tree scan covers both.
		sort.Strings(dirPaths)
		for _, dirPath := range dirPaths {
			updated, syncErr := f.syncIncrementalDirectory(ctx, cfg, rootPath, dirPath, baseURL, &result)
			if syncErr != nil {
				err = syncErr
				break
			}
			changed = changed || updated
		}
		if err != nil || result.Failed > failedBefore {
			continue
		}
		if changed {
			result.Directories++
		}
		appendCompleted(burst.EventIDs)
		processedEvents += len(burst.EventIDs)
		progress.MaybeLog(processedEvents, "增量进度 processed=%d/%d directories=%d generated=%d reused=%d downloaded=%d download_reused=%d removed=%d failed=%d", processedEvents, result.Events, result.Directories, result.Generated, result.Reused, result.Downloaded, result.DownloadReused, result.Removed, result.Failed)
	}
	syncedDirs := map[string]bool{}
	for _, pending := range mergedEvents {
		if allEventIDsCompleted(pending.EventIDs, completedSet) {
			continue
		}
		event := lifeEventFromCloudIndex(pending.Event)
		if shouldSkipIncrementalEvent(event, syncedDirs) {
			completedIDs = append(completedIDs, pending.EventIDs...)
			continue
		}
		eventFailed := false
		switch {
		case event.Type == 22:
			if removed, changed, err := f.applyDeleteEvent(cfg, rootPath, event, &result); err != nil {
				result.Failed++
				result.Details = append(result.Details, StrmGenerateDetail{Status: "failed", Path: event.FileName, Reason: err.Error()})
				for _, eventID := range pending.EventIDs {
					_ = core.UpdateCloudIndexEventError(f.paths, rootPath, eventID, err.Error())
				}
				eventFailed = true
			} else if changed {
				result.Removed += removed
			}
		case incrementalCreateTypes[event.Type]:
			if synced, changed, err := f.applyCreateEvent(ctx, cfg, rootState.LocalPath, rootPath, event, baseURL, &result); err != nil {
				result.Failed++
				result.Details = append(result.Details, StrmGenerateDetail{Status: "failed", Path: event.FileName, Reason: err.Error()})
				for _, eventID := range pending.EventIDs {
					_ = core.UpdateCloudIndexEventError(f.paths, rootPath, eventID, err.Error())
				}
				eventFailed = true
			} else if changed {
				result.Directories += synced
				markIncrementalEventDirs(event, syncedDirs)
			}
		case incrementalMoveTypes[event.Type] || incrementalRenameTypes[event.Type]:
			if synced, removed, err := f.applyMoveOrRenameEvent(ctx, cfg, rootState.LocalPath, rootPath, event, baseURL, &result); err != nil {
				result.Failed++
				result.Details = append(result.Details, StrmGenerateDetail{Status: "failed", Path: event.FileName, Reason: err.Error()})
				for _, eventID := range pending.EventIDs {
					_ = core.UpdateCloudIndexEventError(f.paths, rootPath, eventID, err.Error())
				}
				eventFailed = true
			} else {
				result.Directories += synced
				result.Removed += removed
				if synced > 0 || removed > 0 {
					markIncrementalEventDirs(event, syncedDirs)
				}
			}
		}
		if eventFailed {
			processedEvents += len(pending.EventIDs)
			progress.MaybeLog(processedEvents, "增量进度 processed=%d/%d directories=%d generated=%d reused=%d downloaded=%d download_reused=%d removed=%d failed=%d path=%s", processedEvents, result.Events, result.Directories, result.Generated, result.Reused, result.Downloaded, result.DownloadReused, result.Removed, result.Failed, event.FileName)
			break
		}
		appendCompleted(pending.EventIDs)
		processedEvents += len(pending.EventIDs)
		progress.MaybeLog(processedEvents, "增量进度 processed=%d/%d directories=%d generated=%d reused=%d downloaded=%d download_reused=%d removed=%d failed=%d path=%s", processedEvents, result.Events, result.Directories, result.Generated, result.Reused, result.Downloaded, result.DownloadReused, result.Removed, result.Failed, event.FileName)
	}
	if err := core.DeleteCloudIndexEvents(f.paths, rootPath, completedIDs); err != nil {
		return result, err
	}
	return result, nil
}

func (f *Flowpan) applyCreateEvent(ctx context.Context, cfg core.Config, localPath string, rootPath string, event p115.LifeEvent, baseURL string, result *IncrementalSyncResult) (int, bool, error) {
	parentEntry, ok, err := core.FindCloudIndexEntryByID(f.paths, rootPath, event.ParentID)
	if err != nil {
		return 0, false, err
	}
	if !ok || !parentEntry.IsDir {
		return 0, false, nil
	}
	entry, ok := entryFromEvent(event, parentEntry, nil)
	if ok {
		var changed bool
		if entry.IsDir {
			changed, err = f.syncIncrementalDirectory(ctx, cfg, rootPath, entry.Path, baseURL, result)
		} else {
			changed, err = f.syncIncrementalEntry(ctx, cfg, rootPath, entry, baseURL, result)
		}
		if err != nil {
			return 0, false, err
		}
		if changed {
			return 1, true, nil
		}
		return 0, false, nil
	}
	changed, err := f.syncIncrementalDirectory(ctx, cfg, rootPath, parentEntry.Path, baseURL, result)
	if err != nil {
		return 0, false, err
	}
	if changed {
		return 1, true, nil
	}
	return 0, false, nil
}

func (f *Flowpan) applyDeleteEvent(cfg core.Config, rootPath string, event p115.LifeEvent, result *IncrementalSyncResult) (int, bool, error) {
	entry, ok, err := core.FindCloudIndexEntryByID(f.paths, rootPath, event.FileID)
	if err != nil {
		return 0, false, err
	}
	if !ok {
		return 0, false, nil
	}
	removed, err := f.removeIndexedPath(cfg, rootPath, entry.Path, result)
	if err != nil {
		return 0, false, err
	}
	return removed, removed > 0, nil
}

func (f *Flowpan) applyMoveOrRenameEvent(ctx context.Context, cfg core.Config, localPath string, rootPath string, event p115.LifeEvent, baseURL string, result *IncrementalSyncResult) (int, int, error) {
	oldEntry, oldOK, err := core.FindCloudIndexEntryByID(f.paths, rootPath, event.FileID)
	if err != nil {
		return 0, 0, err
	}
	parentEntry, parentOK, err := core.FindCloudIndexEntryByID(f.paths, rootPath, event.ParentID)
	if err != nil {
		return 0, 0, err
	}
	removed := 0
	synced := 0
	if oldOK && !oldEntry.IsDir && parentOK && parentEntry.IsDir {
		changed, count, err := f.resyncMovedParents(ctx, cfg, rootPath, path.Dir(oldEntry.Path), parentEntry.Path, baseURL, result)
		if err != nil {
			return 0, 0, err
		}
		if changed {
			synced += count
		}
		return synced, removed, nil
	}
	if !oldOK && parentOK && parentEntry.IsDir {
		newEntry, buildOK := entryFromEvent(event, parentEntry, nil)
		if buildOK {
			var changed bool
			if newEntry.IsDir {
				changed, err = f.syncIncrementalDirectory(ctx, cfg, rootPath, newEntry.Path, baseURL, result)
			} else {
				changed, err = f.syncIncrementalEntry(ctx, cfg, rootPath, newEntry, baseURL, result)
			}
			if err != nil {
				return 0, 0, err
			}
			if changed {
				synced++
			}
			return synced, removed, nil
		}
	}
	if oldOK && oldEntry.IsDir {
		if parentOK && parentEntry.IsDir {
			changed, count, err := f.resyncMovedParents(ctx, cfg, rootPath, path.Dir(oldEntry.Path), parentEntry.Path, baseURL, result)
			if err != nil {
				return synced, removed, err
			}
			if changed {
				synced += count
			}
			return synced, removed, nil
		}
		r, err := f.removeIndexedPath(cfg, rootPath, oldEntry.Path, result)
		if err != nil {
			return synced, removed, err
		}
		removed += r
		if parentOK && parentEntry.IsDir {
			newPath := joinCloudPath(parentEntry.Path, event.FileName)
			changed, err := f.syncIncrementalDirectory(ctx, cfg, rootPath, newPath, baseURL, result)
			if err != nil {
				return synced, removed, err
			}
			if changed {
				synced++
			}
		}
		return synced, removed, nil
	}
	if oldOK {
		changed, err := f.syncIncrementalDirectory(ctx, cfg, rootPath, path.Dir(oldEntry.Path), baseURL, result)
		if err != nil {
			return synced, removed, err
		}
		if changed {
			synced++
		}
	}
	if parentOK && parentEntry.IsDir {
		parentPath := parentEntry.Path
		if !oldOK || path.Dir(oldEntry.Path) != parentPath {
			changed, err := f.syncIncrementalDirectory(ctx, cfg, rootPath, parentPath, baseURL, result)
			if err != nil {
				return synced, removed, err
			}
			if changed {
				synced++
			}
		}
	}
	return synced, removed, nil
}

// resyncMovedParents treats the cloud tree as the source of truth. A move or
// rename removes the old local STRM/sidecars during the source scan and
// recreates only the STRM at the destination during the target scan.
func (f *Flowpan) resyncMovedParents(ctx context.Context, cfg core.Config, rootPath string, sourcePath string, targetPath string, baseURL string, result *IncrementalSyncResult) (bool, int, error) {
	sourcePath = p115.CleanPath(sourcePath)
	targetPath = p115.CleanPath(targetPath)
	paths := []string{sourcePath}
	if targetPath != sourcePath {
		paths = append(paths, targetPath)
	}
	changed := false
	completed := 0
	for _, target := range paths {
		updated, err := f.syncIncrementalDirectory(ctx, cfg, rootPath, target, baseURL, result)
		if err != nil {
			return changed, completed, err
		}
		completed++
		changed = changed || updated
	}
	return changed, completed, nil
}

func (r *IncrementalSyncResult) cachedIncrementalDirectory(targetPath string) (incrementalDirectoryCacheEntry, bool) {
	if cached, ok := r.directoryCache[targetPath]; ok {
		return cached, true
	}
	for scannedPath, cached := range r.directoryCache {
		if cached.recursive && !cached.failed && strings.HasPrefix(targetPath, strings.TrimSuffix(scannedPath, "/")+"/") {
			return cached, true
		}
	}
	return incrementalDirectoryCacheEntry{}, false
}

func (f *Flowpan) syncIncrementalDirectory(ctx context.Context, cfg core.Config, rootPath string, targetPath string, baseURL string, result *IncrementalSyncResult) (bool, error) {
	targetPath = p115.CleanPath(targetPath)
	if result != nil {
		if result.directoryCache == nil {
			result.directoryCache = make(map[string]incrementalDirectoryCacheEntry)
		}
		if cached, ok := result.cachedIncrementalDirectory(targetPath); ok {
			if cached.failed {
				return false, fmt.Errorf("增量目录已扫描但存在失败项：%s", targetPath)
			}
			return false, nil
		}
	}
	target, err := f.resolveTarget(ctx, targetPath, false)
	if err != nil {
		if strings.Contains(err.Error(), "\u672a\u627e\u5230\u76ee\u6807") || strings.Contains(err.Error(), "\u672a\u627e\u5230\u76ee\u5f55") || strings.Contains(strings.ToLower(err.Error()), "not found") {
			removed, removeErr := f.removeIndexedPath(cfg, rootPath, targetPath, result)
			if removeErr != nil {
				return false, removeErr
			}
			if removed > 0 {
				result.Details = append(result.Details, StrmGenerateDetail{Status: "removed", Path: targetPath, Reason: "\u8fdc\u7aef\u76ee\u5f55\u4e0d\u5b58\u5728\uff0c\u5df2\u6e05\u7406\u672c\u5730"})
			}
			if result != nil {
				result.directoryCache[targetPath] = incrementalDirectoryCacheEntry{}
			}
			return removed > 0, nil
		}
		return false, err
	}
	if target.Path == "" {
		target.Path = targetPath
	}
	if !target.IsDir {
		parentPath := path.Dir(target.Path)
		if parentPath == "." {
			parentPath = "/"
		}
		if parentPath == target.Path {
			return false, nil
		}
		return f.syncIncrementalDirectory(ctx, cfg, rootPath, parentPath, baseURL, result)
	}
	failedBefore := 0
	if result != nil {
		failedBefore = result.Failed
	}
	changed, syncErr := f.syncIncrementalTree(ctx, cfg, rootPath, target, baseURL, result)
	if syncErr == nil && result != nil {
		result.directoryCache[targetPath] = incrementalDirectoryCacheEntry{failed: result.Failed > failedBefore, recursive: true}
	}
	return changed, syncErr
}

func (f *Flowpan) syncIncrementalTree(ctx context.Context, cfg core.Config, rootPath string, root p115.Entry, baseURL string, result *IncrementalSyncResult) (bool, error) {
	exts := strmExtSet(cfg.StrmMediaExts)
	oldEntries, err := core.ListCloudIndexEntriesByPrefix(f.paths, rootPath, root.Path)
	if err != nil {
		return false, err
	}
	expected := map[string]bool{}
	newEntries := make([]core.CloudIndexEntry, 0, 128)
	appendEntry := func(entry p115.Entry) {
		newEntries = append(newEntries, core.CloudIndexEntry{
			ID:         entry.ID,
			ParentID:   entry.ParentID,
			Path:       entry.Path,
			Name:       entry.Name,
			IsDir:      entry.IsDir,
			Pickcode:   entry.Pickcode,
			Size:       entry.Size,
			SHA1:       entry.SHA1,
			UpdateTime: entry.UpdateTime,
		})
	}
	appendEntry(root)
	if localDir, err := f.localDirPathForCloudPath(cfg, root.Path); err == nil {
		_ = os.MkdirAll(localDir, 0o755)
	}
	dirs, files, err := f.client.WebDownloadTree(ctx, root)
	if err != nil {
		return false, err
	}
	for _, dir := range dirs {
		appendEntry(dir)
		if localDir, err := f.localDirPathForCloudPath(cfg, dir.Path); err == nil {
			_ = os.MkdirAll(localDir, 0o755)
		}
	}
	changed := false
	for _, entry := range files {
		appendEntry(entry)
		plan, err := f.managedOutputPlan(cfg, entry, exts)
		if err != nil {
			result.Failed++
			result.Details = append(result.Details, StrmGenerateDetail{Status: "failed", Path: entry.Path, Reason: err.Error()})
			continue
		}
		if plan.Mode == "" {
			continue
		}
		relPath, err := strmRelativePath(cfg.StrmLocalPath, plan.Path)
		if err != nil {
			result.Failed++
			result.Details = append(result.Details, StrmGenerateDetail{Status: "failed", Path: entry.Path, OutputPath: plan.Path, Reason: err.Error()})
			continue
		}
		expected[relPath] = true
		if entry.Pickcode == "" {
			continue
		}
		if plan.Mode == "download" {
			status, err := f.syncDownloadedFile(ctx, cfg, entry, plan.Path)
			if err != nil {
				result.Failed++
				result.Details = append(result.Details, StrmGenerateDetail{Status: "failed", Path: entry.Path, OutputPath: plan.Path, Reason: err.Error()})
				continue
			}
			if status == "reused" {
				result.DownloadReused++
			} else {
				result.Downloaded++
				changed = true
			}
			continue
		}
		status, err := syncStrmFile(plan.Path, f.strmURL(cfg, baseURL, entry))
		if err != nil {
			result.Failed++
			result.Details = append(result.Details, StrmGenerateDetail{Status: "failed", Path: entry.Path, OutputPath: plan.Path, Reason: err.Error()})
			continue
		}
		if status == "reused" {
			result.Reused++
		} else {
			result.Generated++
			changed = true
		}
	}
	oldManaged := collectManagedRelPaths(f, cfg, oldEntries, exts)
	oldOutputPaths := managedOutputPathsByCloudPath(f, cfg, oldEntries, exts)
	removedCount, err := f.removeManagedRelPaths(cfg, rootPath, oldManaged, expected)
	if err != nil {
		return false, err
	}
	result.Removed += removedCount
	if removedCount > 0 {
		changed = true
	}
	for _, oldEntry := range oldEntries {
		if oldEntry.IsDir {
			continue
		}
		plan, planErr := f.managedOutputPlan(cfg, p115.Entry{
			ID:       oldEntry.ID,
			ParentID: oldEntry.ParentID,
			Path:     oldEntry.Path,
			Name:     oldEntry.Name,
			IsDir:    oldEntry.IsDir,
			Pickcode: oldEntry.Pickcode,
			Size:     oldEntry.Size,
			SHA1:     oldEntry.SHA1,
		}, exts)
		if planErr != nil || plan.Mode == "" {
			continue
		}
		relPath, relErr := strmRelativePath(cfg.StrmLocalPath, plan.Path)
		if relErr != nil || expected[relPath] {
			continue
		}
		sidecarRemoved, sidecarErr := f.removeSidecarFilesForDeletedOutputInScope(cfg, rootPath, oldEntry, oldOutputPaths[p115.CleanPath(oldEntry.Path)], root.Path)
		if sidecarErr != nil {
			return false, sidecarErr
		}
		if sidecarRemoved > 0 {
			result.Removed += sidecarRemoved
			changed = true
		}
	}
	if err := core.ReplaceCloudIndexSubtree(f.paths, rootPath, root.Path, newEntries); err != nil {
		return false, err
	}
	manifest, err := loadStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath)
	if err != nil {
		return false, err
	}
	manifest.PanPath = rootPath
	manifest.Files = mergeManifestFiles(manifest.Files, oldManaged, expected)
	if err := saveStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath, manifest); err != nil {
		return false, err
	}
	return changed, nil
}

func collectManagedRelPaths(f *Flowpan, cfg core.Config, entries []core.CloudIndexEntry, mediaExts map[string]bool) map[string]bool {
	result := map[string]bool{}
	for _, item := range entries {
		if item.IsDir {
			continue
		}
		plan, err := f.managedOutputPlan(cfg, p115.Entry{
			ID:       item.ID,
			ParentID: item.ParentID,
			Path:     item.Path,
			Name:     item.Name,
			IsDir:    item.IsDir,
			Pickcode: item.Pickcode,
			Size:     item.Size,
			SHA1:     item.SHA1,
		}, mediaExts)
		if err != nil || plan.Mode == "" {
			continue
		}
		relPath, err := strmRelativePath(cfg.StrmLocalPath, plan.Path)
		if err == nil {
			result[relPath] = true
		}
	}
	return result
}

func managedOutputPathsByCloudPath(f *Flowpan, cfg core.Config, entries []core.CloudIndexEntry, mediaExts map[string]bool) map[string]string {
	result := map[string]string{}
	for _, item := range entries {
		if item.IsDir {
			continue
		}
		plan, err := f.managedOutputPlan(cfg, p115.Entry{
			ID: item.ID, ParentID: item.ParentID, Path: item.Path, Name: item.Name,
			Pickcode: item.Pickcode, Size: item.Size, SHA1: item.SHA1,
		}, mediaExts)
		if err == nil && plan.Mode == "strm" {
			result[p115.CleanPath(item.Path)] = plan.Path
		}
	}
	return result
}

func (f *Flowpan) syncIncrementalEntry(ctx context.Context, cfg core.Config, rootPath string, entry p115.Entry, baseURL string, result *IncrementalSyncResult) (bool, error) {
	exts := strmExtSet(cfg.StrmMediaExts)
	plan, err := f.managedOutputPlan(cfg, entry, exts)
	if err != nil {
		return false, err
	}
	oldEntries, err := core.ListCloudIndexEntriesByPrefix(f.paths, rootPath, entry.Path)
	if err != nil {
		return false, err
	}
	oldManaged := collectManagedRelPaths(f, cfg, oldEntries, exts)
	expected := map[string]bool{}
	changed := false
	if entry.IsDir {
		localDir, err := f.localDirPathForCloudPath(cfg, entry.Path)
		if err != nil {
			return false, err
		}
		if _, statErr := os.Stat(localDir); os.IsNotExist(statErr) {
			changed = true
		}
		if err := os.MkdirAll(localDir, 0o755); err != nil {
			return false, err
		}
	} else if plan.Mode != "" {
		relPath, err := strmRelativePath(cfg.StrmLocalPath, plan.Path)
		if err != nil {
			return false, err
		}
		expected[relPath] = true
		if entry.Pickcode != "" {
			if plan.Mode == "download" {
				status, err := f.syncDownloadedFile(ctx, cfg, entry, plan.Path)
				if err != nil {
					return false, err
				}
				if status == "reused" {
					result.DownloadReused++
				} else {
					result.Downloaded++
					changed = true
				}
			} else {
				status, err := syncStrmFile(plan.Path, f.strmURL(cfg, baseURL, entry))
				if err != nil {
					return false, err
				}
				if status == "reused" {
					result.Reused++
				} else {
					result.Generated++
					changed = true
				}
			}
		}
	}
	removedCount, err := f.removeManagedRelPaths(cfg, rootPath, oldManaged, expected)
	if err != nil {
		return false, err
	}
	if removedCount > 0 {
		result.Removed += removedCount
		changed = true
	}
	var subtree []core.CloudIndexEntry
	if entry.Path != "" {
		subtree = []core.CloudIndexEntry{cloudIndexEntryFromP115(entry)}
	}
	if err := core.ReplaceCloudIndexSubtree(f.paths, rootPath, entry.Path, subtree); err != nil {
		return false, err
	}
	manifest, err := loadStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath)
	if err != nil {
		return false, err
	}
	manifest.PanPath = rootPath
	manifest.Files = mergeManifestFiles(manifest.Files, oldManaged, expected)
	if err := saveStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath, manifest); err != nil {
		return false, err
	}
	return changed, nil
}

func (f *Flowpan) moveIncrementalEntry(ctx context.Context, cfg core.Config, rootPath string, oldEntry core.CloudIndexEntry, newEntry p115.Entry, baseURL string, result *IncrementalSyncResult) (bool, int, error) {
	exts := strmExtSet(cfg.StrmMediaExts)
	oldPlan, err := f.managedOutputPlan(cfg, p115.Entry{
		ID:       oldEntry.ID,
		ParentID: oldEntry.ParentID,
		Path:     oldEntry.Path,
		Name:     oldEntry.Name,
		IsDir:    oldEntry.IsDir,
		Pickcode: oldEntry.Pickcode,
		Size:     oldEntry.Size,
		SHA1:     oldEntry.SHA1,
	}, exts)
	if err != nil {
		return false, 0, err
	}
	newPlan, err := f.managedOutputPlan(cfg, newEntry, exts)
	if err != nil {
		return false, 0, err
	}
	changed := false
	removed := 0
	if oldPlan.Mode != "" && newPlan.Mode != "" && oldPlan.Mode == newPlan.Mode {
		moved, err := moveManagedOutput(oldPlan.Path, newPlan.Path)
		if err != nil {
			return false, 0, err
		}
		if moved {
			changed = true
			_ = pruneEmptyParents(cfg.StrmLocalPath, filepath.Dir(oldPlan.Path))
		}
		var status string
		if newPlan.Mode == "download" {
			status, err = f.syncDownloadedFile(ctx, cfg, newEntry, newPlan.Path)
		} else {
			status, err = syncStrmFile(newPlan.Path, f.strmURL(cfg, baseURL, newEntry))
		}
		if err != nil {
			return false, 0, err
		}
		switch {
		case newPlan.Mode == "download" && status == "reused":
			result.DownloadReused++
		case newPlan.Mode == "download":
			result.Downloaded++
			changed = true
		case status == "reused":
			result.Reused++
		default:
			result.Generated++
			changed = true
		}
		if err := core.ReplaceCloudIndexSubtree(f.paths, rootPath, oldEntry.Path, []core.CloudIndexEntry{cloudIndexEntryFromP115(newEntry)}); err != nil {
			return false, 0, err
		}
		manifest, err := loadStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath)
		if err != nil {
			return false, 0, err
		}
		oldManaged := map[string]bool{}
		newManaged := map[string]bool{}
		if oldPlan.Mode != "" {
			if relPath, err := strmRelativePath(cfg.StrmLocalPath, oldPlan.Path); err == nil {
				oldManaged[relPath] = true
			}
		}
		if newPlan.Mode != "" {
			if relPath, err := strmRelativePath(cfg.StrmLocalPath, newPlan.Path); err == nil {
				newManaged[relPath] = true
			}
		}
		manifest.Files = mergeManifestFiles(manifest.Files, oldManaged, newManaged)
		if err := saveStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath, manifest); err != nil {
			return false, 0, err
		}
		return changed, 0, nil
	}
	if updated, err := f.syncIncrementalEntry(ctx, cfg, rootPath, newEntry, baseURL, result); err != nil {
		return false, 0, err
	} else if updated {
		changed = true
	}
	if oldEntry.Path != newEntry.Path {
		r, err := f.removeIndexedPath(cfg, rootPath, oldEntry.Path, result)
		if err != nil {
			return changed, removed, err
		}
		removed += r
		if r > 0 {
			changed = true
		}
	}
	return changed, removed, nil
}

func (f *Flowpan) removeManagedRelPaths(cfg core.Config, rootPath string, oldManaged map[string]bool, expected map[string]bool) (int, error) {
	removed := 0
	for relPath := range oldManaged {
		if expected[relPath] {
			continue
		}
		filename, err := manifestFilePath(cfg.StrmLocalPath, relPath)
		if err != nil {
			return removed, err
		}
		if err := os.Remove(filename); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return removed, err
		}
		removed++
		if err := pruneEmptyParents(cfg.StrmLocalPath, filepath.Dir(filename)); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func moveManagedOutput(oldPath string, newPath string) (bool, error) {
	oldPath = strings.TrimSpace(oldPath)
	newPath = strings.TrimSpace(newPath)
	if oldPath == "" || newPath == "" || oldPath == newPath {
		return false, nil
	}
	if _, err := os.Stat(oldPath); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if _, err := os.Stat(newPath); err == nil {
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
		return false, err
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return false, err
	}
	return true, nil
}

func (f *Flowpan) moveIncrementalDirectory(cfg core.Config, rootPath string, oldEntry core.CloudIndexEntry, newEntry p115.Entry, result *IncrementalSyncResult) (bool, error) {
	oldLocalDir, err := f.localDirPathForCloudPath(cfg, oldEntry.Path)
	if err != nil {
		return false, err
	}
	newLocalDir, err := f.localDirPathForCloudPath(cfg, newEntry.Path)
	if err != nil {
		return false, err
	}
	localMoved, err := moveManagedOutput(oldLocalDir, newLocalDir)
	if err != nil {
		return false, err
	}
	oldEntries, err := core.ListCloudIndexEntriesByPrefix(f.paths, rootPath, oldEntry.Path)
	if err != nil {
		return false, err
	}
	transformed := transformCloudIndexSubtree(oldEntries, oldEntry, newEntry)
	if err := core.ReplaceCloudIndexSubtree(f.paths, rootPath, oldEntry.Path, transformed); err != nil {
		return false, err
	}
	manifest, err := loadStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath)
	if err != nil {
		return false, err
	}
	oldRelPrefix, err := dirRelativePath(cfg.StrmLocalPath, oldLocalDir)
	if err != nil {
		return false, err
	}
	newRelPrefix, err := dirRelativePath(cfg.StrmLocalPath, newLocalDir)
	if err != nil {
		return false, err
	}
	manifest.Files = renameManifestPrefixes(manifest.Files, oldRelPrefix, newRelPrefix)
	if err := saveStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath, manifest); err != nil {
		return false, err
	}
	if localMoved {
		result.Details = append(result.Details, StrmGenerateDetail{
			Status: "updated",
			Path:   oldEntry.Path,
			Reason: "\u76ee\u5f55\u4e8b\u4ef6\u5df2\u76f4\u63a5\u540c\u6b65\u672c\u5730\u8def\u5f84",
		})
	}
	return true, nil
}

func renameManifestPrefixes(files []string, oldPrefix string, newPrefix string) []string {
	renamed := make([]string, 0, len(files))
	seen := map[string]bool{}
	for _, relPath := range files {
		next := relPath
		switch {
		case oldPrefix == "":
		case relPath == oldPrefix:
			next = newPrefix
		case strings.HasPrefix(relPath, oldPrefix+"/"):
			next = newPrefix + strings.TrimPrefix(relPath, oldPrefix)
		}
		if !seen[next] {
			seen[next] = true
			renamed = append(renamed, next)
		}
	}
	sort.Strings(renamed)
	return renamed
}

func (f *Flowpan) removeIndexedPath(cfg core.Config, rootPath string, cloudPath string, result *IncrementalSyncResult) (int, error) {
	exts := strmExtSet(cfg.StrmMediaExts)
	oldEntries, err := core.ListCloudIndexEntriesByPrefix(f.paths, rootPath, cloudPath)
	if err != nil {
		return 0, err
	}
	directoryDelete := false
	deletedLocalDir := ""
	for _, entry := range oldEntries {
		if entry.IsDir && p115.CleanPath(entry.Path) == p115.CleanPath(cloudPath) {
			directoryDelete = true
			deletedLocalDir, err = f.localDirPathForCloudPath(cfg, entry.Path)
			if err != nil {
				return 0, err
			}
			break
		}
	}
	localDirs := map[string]string{}
	for _, entry := range oldEntries {
		var localDir string
		if entry.IsDir {
			localDir, err = f.localDirPathForCloudPath(cfg, entry.Path)
		} else {
			var localPath string
			localPath, err = f.localOutputPath(cfg, p115.Entry{Path: entry.Path, Name: entry.Name})
			localDir = filepath.Dir(localPath)
		}
		if err != nil {
			return 0, err
		}
		key := strmPathKey(localDir)
		localDirs[key] = localDir
	}
	manifest, err := loadStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath)
	if err != nil {
		return 0, err
	}
	oldManaged := collectManagedRelPaths(f, cfg, oldEntries, exts)
	oldOutputPaths := managedOutputPathsByCloudPath(f, cfg, oldEntries, exts)
	removed := 0
	if directoryDelete {
		relPrefix, err := dirRelativePath(cfg.StrmLocalPath, deletedLocalDir)
		if err != nil {
			return 0, err
		}
		for _, relPath := range manifest.Files {
			if relPrefix == "" || relPath == relPrefix || strings.HasPrefix(relPath, relPrefix+"/") {
				oldManaged[relPath] = true
			}
		}
		removedDir, err := removeManagedDirectoryTree(cfg.StrmLocalPath, deletedLocalDir)
		if err != nil {
			return removed, err
		}
		if removedDir {
			removed++
		}
		if err := core.ReplaceCloudIndexSubtree(f.paths, rootPath, cloudPath, nil); err != nil {
			return removed, err
		}
		manifest.PanPath = rootPath
		manifest.Files = mergeManifestFiles(manifest.Files, oldManaged, map[string]bool{})
		if err := saveStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath, manifest); err != nil {
			return removed, err
		}
		if removed > 0 {
			result.Details = append(result.Details, StrmGenerateDetail{Status: "removed", Path: cloudPath, Reason: "已按事件清理本地文件"})
		}
		return removed, nil
	}
	removed, err = f.removeManagedRelPaths(cfg, rootPath, oldManaged, map[string]bool{})
	if err != nil {
		return removed, err
	}
	for _, entry := range oldEntries {
		if entry.IsDir || p115.CleanPath(entry.Path) != p115.CleanPath(cloudPath) {
			continue
		}
		sidecarRemoved, err := f.removeSidecarFilesForDeletedOutputInScope(cfg, rootPath, entry, oldOutputPaths[p115.CleanPath(entry.Path)], "")
		if err != nil {
			return removed, err
		}
		removed += sidecarRemoved
	}
	dirs := make([]string, 0, len(localDirs))
	for _, localDir := range localDirs {
		dirs = append(dirs, localDir)
	}
	sort.Slice(dirs, func(i int, j int) bool {
		return len(dirs[i]) > len(dirs[j])
	})
	for _, localDir := range dirs {
		_, statErr := os.Stat(localDir)
		existed := statErr == nil
		if statErr != nil && !os.IsNotExist(statErr) {
			return removed, statErr
		}
		if err := pruneEmptyParents(cfg.StrmLocalPath, localDir); err != nil {
			return removed, err
		}
		if existed {
			if _, err := os.Stat(localDir); os.IsNotExist(err) {
				removed++
			} else if err != nil {
				return removed, err
			}
		}
	}
	if err := core.ReplaceCloudIndexSubtree(f.paths, rootPath, cloudPath, nil); err != nil {
		return removed, err
	}
	manifest.PanPath = rootPath
	manifest.Files = mergeManifestFiles(manifest.Files, oldManaged, map[string]bool{})
	if err := saveStrmManifest(filepath.Join(f.paths.ConfigDir, "strm.db"), cfg.StrmLocalPath, manifest); err != nil {
		return removed, err
	}
	if removed > 0 {
		result.Details = append(result.Details, StrmGenerateDetail{Status: "removed", Path: cloudPath, Reason: "\u5df2\u6309\u4e8b\u4ef6\u6e05\u7406\u672c\u5730\u6587\u4ef6"})
	}
	return removed, nil
}

func (f *Flowpan) removeSidecarFilesForDeletedMedia(cfg core.Config, rootPath string, entry core.CloudIndexEntry) (int, error) {
	return f.removeSidecarFilesForDeletedMediaInScope(cfg, rootPath, entry, "")
}

func (f *Flowpan) removeSidecarFilesForDeletedMediaInScope(cfg core.Config, rootPath string, entry core.CloudIndexEntry, deleteScope string) (int, error) {
	exts := strmExtSet(cfg.StrmMediaExts)
	for ext := range strmExtSet(core.DefaultStrmExts) {
		exts[ext] = true
	}
	mediaExt := strings.TrimPrefix(strings.ToLower(path.Ext(entry.Path)), ".")
	if !exts[mediaExt] {
		return 0, nil
	}
	plan, err := f.managedOutputPlan(cfg, p115.Entry{
		ID: entry.ID, ParentID: entry.ParentID, Path: entry.Path, Name: entry.Name,
		Pickcode: entry.Pickcode, Size: entry.Size, SHA1: entry.SHA1,
	}, exts)
	if err != nil {
		return 0, err
	}
	return f.removeSidecarFilesForDeletedOutputInScope(cfg, rootPath, entry, plan.Path, deleteScope)
}

func (f *Flowpan) removeSidecarFilesForDeletedOutputInScope(cfg core.Config, rootPath string, entry core.CloudIndexEntry, outputPath string, deleteScope string) (int, error) {
	if strings.TrimSpace(outputPath) == "" {
		return 0, nil
	}
	parentPath := path.Dir(entry.Path)
	stem := strings.TrimSuffix(filepath.Base(outputPath), filepath.Ext(outputPath))
	preserveRelPaths := map[string]bool{}
	if deleteScope == "" || !cloudPathWithin(deleteScope, parentPath) {
		siblings, err := core.ListCloudIndexEntriesByPrefix(f.paths, rootPath, parentPath)
		if err != nil {
			return 0, err
		}
		for _, sibling := range siblings {
			if sibling.IsDir || sibling.ID == entry.ID || path.Dir(sibling.Path) != parentPath {
				continue
			}
			if !sidecarExts[strings.ToLower(path.Ext(sibling.Path))] {
				continue
			}
			localPath, err := f.localOutputPath(cfg, p115.Entry{Path: sibling.Path, Name: sibling.Name})
			if err != nil {
				return 0, err
			}
			if !mediaSidecarMatches(filepath.Base(localPath), stem) {
				continue
			}
			relPath, err := strmRelativePath(cfg.StrmLocalPath, localPath)
			if err != nil {
				return 0, err
			}
			preserveRelPaths[relPath] = true
		}
	}
	localDir := filepath.Dir(outputPath)
	removed, err := removeLocalMediaSidecars(cfg.StrmLocalPath, outputPath, preserveRelPaths)
	if err != nil {
		return removed, err
	}
	if err := pruneEmptyParents(cfg.StrmLocalPath, localDir); err != nil {
		return removed, err
	}
	return removed, nil
}
