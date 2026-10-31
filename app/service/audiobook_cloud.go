package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"flowpan/app/audiobook"
	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/pluginapi"
)

const audiobookCloudVersion = "audiobook-cloud-v1"

type AudiobookCloudStatus struct {
	Enabled       bool               `json:"enabled"`
	Path          string             `json:"path"`
	BaselineReady bool               `json:"baseline_ready"`
	BaselineAt    string             `json:"baseline_at,omitempty"`
	Entries       int                `json:"entries"`
	Pending       int                `json:"pending"`
	Running       bool               `json:"running"`
	Phase         string             `json:"phase,omitempty"`
	LastError     string             `json:"last_error,omitempty"`
	LatestRun     *audiobook.ScanRun `json:"latest_run,omitempty"`
}

func audiobookCloudPaths(base core.Paths, uid int64, root string) (core.Paths, error) {
	if uid <= 0 {
		return base, errors.New("请先登录主号")
	}
	sum := sha256.Sum256([]byte(root))
	base.ConfigDir = filepath.Join(base.ConfigDir, "audiobook-cloud", "account-"+strconv.FormatInt(uid, 10), fmt.Sprintf("%x", sum[:12]))
	base.CloudIndexFile = filepath.Join(base.ConfigDir, "index.db")
	return base, os.MkdirAll(base.ConfigDir, 0700)
}
func (f *Flowpan) audiobookCloudScope() (core.Config, core.Paths, int64, error) {
	cfg := f.Config()
	uid := p115.UserIDFromCookieString(cfg.CookieString)
	if !cfg.AudiobookEnabled || !cfg.AudiobookCloudEnabled || cfg.AudiobookCloudPath == "" {
		return cfg, core.Paths{}, uid, errors.New("网盘有声书入库未启用")
	}
	paths, err := audiobookCloudPaths(f.paths, uid, p115.CleanPath(cfg.AudiobookCloudPath))
	return cfg, paths, uid, err
}
func (f *Flowpan) AudiobookCloudStatus() AudiobookCloudStatus {
	f.audiobookCloudStatusMu.RLock()
	out := f.audiobookCloudState
	f.audiobookCloudStatusMu.RUnlock()
	cfg, paths, _, err := f.audiobookCloudScope()
	out.Enabled = cfg.AudiobookEnabled && cfg.AudiobookCloudEnabled
	out.Path = cfg.AudiobookCloudPath
	if err != nil {
		return out
	}
	root, ok, err := core.LoadCloudIndexRoot(paths, out.Path)
	out.BaselineReady = err == nil && ok && root.LocalPath == audiobookCloudVersion
	out.BaselineAt = root.SyncedAt
	if entries, e := core.ListCloudIndexEntries(paths, out.Path); e == nil {
		out.Entries = len(entries)
	}
	if pending, e := core.ListPendingCloudIndexEvents(paths, out.Path, 100000); e == nil {
		out.Pending = len(pending)
	}
	return out
}
func (f *Flowpan) cloudGuard(uid int64, root string) error {
	cfg := f.Config()
	if !cfg.AudiobookEnabled || !cfg.AudiobookCloudEnabled || cfg.AudiobookCloudPath != root || p115.UserIDFromCookieString(cfg.CookieString) != uid {
		return errors.New("有声书来源或账号已变更，请重试")
	}
	return nil
}

// Called from the existing shared dispatch BEFORE its checkpoint advances.
// Durable receipts survive process restart; no feed, goroutine or polling here.
func (f *Flowpan) followAudiobookEvents(events []p115.LifeEvent) error {
	f.audiobookCloudMu.Lock()
	defer f.audiobookCloudMu.Unlock()
	if cfg := f.Config(); !cfg.AudiobookEnabled || !cfg.AudiobookCloudEnabled {
		return nil
	}
	cfg, paths, _, err := f.audiobookCloudScope()
	if err != nil {
		return err
	}
	root, ok, err := core.LoadCloudIndexRoot(paths, cfg.AudiobookCloudPath)
	if err != nil {
		return err
	}
	if !ok || root.LocalPath != audiobookCloudVersion {
		return nil
	}
	state, ok, err := core.LoadCloudIndexEventState(paths, cfg.AudiobookCloudPath)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	queue := []core.CloudIndexEvent{}
	since := state
	for _, e := range events {
		if (since.LastEventID > 0 && e.ID <= since.LastEventID) || (since.LastEventID == 0 && e.UpdateTime < since.LastEventTime) {
			continue
		}
		queue = append(queue, cloudIndexEventFromLife(cfg.AudiobookCloudPath, e))
		if e.ID > state.LastEventID {
			state.LastEventID = e.ID
		}
		if e.UpdateTime > state.LastEventTime {
			state.LastEventTime = e.UpdateTime
		}
	}
	if err = core.AppendCloudIndexEvents(paths, cfg.AudiobookCloudPath, queue); err != nil {
		return err
	}
	return core.SaveCloudIndexEventState(paths, state)
}

type audiobookCloudSource struct{ fuseCloudSource }

func (s audiobookCloudSource) Latest(ctx context.Context) (p115.LifeEvent, bool, error) {
	return s.client.LatestLifeEvent(ctx)
}

func (f *Flowpan) SyncAudiobookCloud(ctx context.Context, store *audiobook.Store, full bool) (audiobook.ScanRun, error) {
	return f.syncAudiobookCloudUsing(ctx, store, full, audiobookCloudSource{fuseCloudSource{f, f.client.WithAPIWaitTime(f.Config().APIWaitTime)}}, f.catalogAudiobookCloud)
}

func (f *Flowpan) syncAudiobookCloudUsing(ctx context.Context, store *audiobook.Store, full bool, source fuseMetadataSource, catalog func(context.Context, *audiobook.Store, core.Paths, int64, string, []core.CloudIndexEntry) (audiobook.ScanRun, error)) (run audiobook.ScanRun, result error) {
	if !f.audiobookCloudMu.TryLock() {
		return run, errors.New("有声书网盘同步正在运行")
	}
	notifyPath := ""
	defer func() {
		f.audiobookCloudMu.Unlock()
		// Notify only committed incremental changes, never idle polls or replay.
		if result != nil || full || run.AddedTracks+run.UpdatedTracks+run.RenamedTracks+run.MissingTracks+run.MissingBooks == 0 {
			return
		}
		notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		f.Notify(notifyCtx, InteractionNotifyEvent{
			Type: "audiobook", Title: "有声书变动", Status: "完成",
			Message: fmt.Sprintf("目录 %s\n新增 %d，更新 %d，改名 %d，移出 %d，移出书籍 %d", notifyPath, run.AddedTracks, run.UpdatedTracks, run.RenamedTracks, run.MissingTracks, run.MissingBooks),
		})
	}()
	cfg, paths, uid, err := f.audiobookCloudScope()
	if err != nil {
		return run, err
	}
	f.audiobookCloudStatusMu.Lock()
	f.audiobookCloudState = AudiobookCloudStatus{Running: true, Phase: "同步中"}
	f.audiobookCloudStatusMu.Unlock()
	defer func() {
		f.audiobookCloudStatusMu.Lock()
		f.audiobookCloudState.Running = false
		f.audiobookCloudState.Phase = "空闲"
		if result != nil {
			f.audiobookCloudState.LastError = result.Error()
		} else if run.ID != "" {
			f.audiobookCloudState.LatestRun = &run
		}
		f.audiobookCloudStatusMu.Unlock()
	}()
	rootPath := cfg.AudiobookCloudPath
	notifyPath = rootPath
	root, ready, err := core.LoadCloudIndexRoot(paths, rootPath)
	if err != nil {
		return run, err
	}
	entries, err := core.ListCloudIndexEntries(paths, rootPath)
	if err != nil {
		return run, err
	}
	var checkpoint core.CloudIndexEventState
	var completed []int64
	if full {
		// Capture BEFORE discovery: changes during the scan remain eligible for replay.
		checkpoint = core.CloudIndexEventState{RootPath: rootPath, LastEventTime: time.Now().Unix()}
		latest, found, e := source.Latest(ctx)
		if e != nil {
			return run, e
		}
		if found {
			checkpoint.LastEventID = latest.ID
			checkpoint.LastEventTime = latest.UpdateTime
		}
		target, e := source.Resolve(ctx, rootPath)
		if e != nil {
			return run, e
		}
		target.Path = rootPath
		if !target.IsDir {
			return run, errors.New("有声书网盘路径不是目录")
		}
		// Reuse the existing metadata-tree walker, not mount/content/write machinery.
		entries, e = scanCloudMetadataTree(ctx, source, target, nil)
		if e != nil {
			return run, e
		}
		root = core.CloudIndexRoot{RootPath: rootPath, RootID: target.ID, LocalPath: audiobookCloudVersion}
	} else {
		if !ready || root.LocalPath != audiobookCloudVersion {
			return run, errors.New("有声书缺少基线，请先全量同步")
		}
		pending, e := core.ListPendingCloudIndexEvents(paths, rootPath, 100000)
		if e != nil {
			return run, e
		}
		if len(pending) == 0 {
			return run, nil
		}
		original := append([]core.CloudIndexEntry(nil), entries...)
		sort.Slice(original, func(i, j int) bool { return original[i].ID < original[j].ID })
		entries, completed, e = f.applyAudiobookEvents(ctx, root, entries, pending)
		if e != nil {
			for _, item := range pending {
				_ = core.UpdateCloudIndexEventError(paths, rootPath, item.EventID, e.Error())
			}
			return run, e
		}
		if reflect.DeepEqual(original, entries) {
			return run, core.DeleteCloudIndexEvents(paths, rootPath, completed)
		}
	}
	if err = validateFuseBaseline(rootPath, entries); err != nil {
		return run, err
	}
	if err = f.cloudGuard(uid, rootPath); err != nil {
		return run, err
	}
	run, err = catalog(ctx, store, paths, uid, rootPath, entries)
	if err != nil {
		return run, err
	}
	if err = f.cloudGuard(uid, rootPath); err != nil {
		return run, err
	}
	if full {
		err = core.ReplaceCloudIndexSnapshot(paths, root, entries, checkpoint)
	} else {
		err = core.ReplaceCloudIndex(paths, root, entries)
	}
	if err != nil {
		return run, err
	}
	if !full {
		err = core.DeleteCloudIndexEvents(paths, rootPath, completed)
	}
	f.log("[audiobook] cloud sync full=%t files=%d added=%d updated=%d reused=%d missing=%d", full, run.FilesSeen, run.AddedTracks, run.UpdatedTracks, run.UnchangedTracks, run.MissingTracks)
	return run, err
}

func (f *Flowpan) applyAudiobookEvents(ctx context.Context, root core.CloudIndexRoot, entries []core.CloudIndexEntry, pending []core.CloudIndexEvent) ([]core.CloudIndexEntry, []int64, error) {
	return applyAudiobookEventsUsing(ctx, root, entries, pending, fuseCloudSource{f, f.client}, f.client.WebInfoByID)
}
func applyAudiobookEventsUsing(ctx context.Context, root core.CloudIndexRoot, entries []core.CloudIndexEntry, pending []core.CloudIndexEvent, source fuseMetadataSource, infoByID func(context.Context, int64) (p115.Entry, error)) ([]core.CloudIndexEntry, []int64, error) {
	byID := map[int64]core.CloudIndexEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	remove := func(prefix string) {
		for id, e := range byID {
			if fusePathWithin(prefix, e.Path) {
				delete(byID, id)
			}
		}
	}
	refresh := map[int64]bool{}
	var completed []int64
	for _, item := range coalescePendingCloudIndexEvents(pending) {
		e := item.Event
		old, oldOK := byID[e.FileID]
		if e.EventType == 22 {
			if oldOK {
				if old.Path == root.RootPath {
					return nil, nil, errors.New("有声书网盘目录已删除，请检查配置")
				}
				remove(old.Path)
			}
		} else if incrementalCreateTypes[e.EventType] || incrementalMoveTypes[e.EventType] || incrementalRenameTypes[e.EventType] {
			parent, parentOK := byID[e.ParentID]
			if e.FileID <= 0 {
				return nil, nil, errors.New("事件缺少文件标识，保留待处理记录")
			}
			if oldOK && old.Path == root.RootPath {
				return nil, nil, errors.New("有声书根目录已变更，请重新选择并全量同步")
			}
			if !parentOK {
				if oldOK { // Do not guess-delete an ambiguous move. Only confirm its destination.
					info, err := infoByID(ctx, e.FileID)
					if err != nil {
						return nil, nil, err
					}
					if _, inside := byID[info.ParentID]; inside {
						refresh[info.ParentID] = true
					} else {
						if !strings.HasPrefix(info.Path, "/") || fusePathWithin(root.RootPath, info.Path) {
							return nil, nil, errors.New("移动目标尚未确认，事件保留待处理")
						}
						remove(old.Path)
					}
				}
			} else {
				var oldPtr *core.CloudIndexEntry
				if oldOK {
					oldPtr = &old
				}
				entry, ok := entryFromEvent(lifeEventFromCloudIndex(e), parent, oldPtr)
				if !ok || entry.Name == "" || (!entry.IsDir && (entry.Pickcode == "" || entry.SHA1 == "" || e.EventType == 14)) {
					refresh[parent.ID] = true
				} else if entry.IsDir && (!oldOK || !old.IsDir) && e.EventType != 17 {
					refresh[entry.ParentID] = true
				} else if oldOK && old.IsDir {
					var sub []core.CloudIndexEntry
					for _, v := range byID {
						if fusePathWithin(old.Path, v.Path) {
							sub = append(sub, v)
						}
					}
					remove(old.Path)
					for _, v := range transformCloudIndexSubtree(sub, old, entry) {
						byID[v.ID] = v
					}
				} else {
					byID[entry.ID] = cloudIndexEntryFromP115(entry)
				}
			}
		}
		completed = append(completed, item.EventIDs...)
	}
	// Incomplete events share one DIRECT-child query per affected parent, never a
	// full-root fallback. Only genuinely new/copied subfolders need a subtree walk.
	ids := make([]int64, 0, len(refresh))
	for id := range refresh {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		parent, exists := byID[id]
		if !exists {
			continue
		}
		items, err := source.List(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		present := map[int64]bool{}
		for _, e := range items {
			if !validFuseName(e.Name) {
				return nil, nil, errors.New("云盘目录返回无效文件名")
			}
			e.Path = joinCloudPath(parent.Path, e.Name)
			present[e.ID] = true
			old, known := byID[e.ID]
			if e.IsDir && !known {
				sub, err := scanCloudMetadataTree(ctx, source, e, nil)
				if err != nil {
					return nil, nil, err
				}
				for _, v := range sub {
					byID[v.ID] = v
				}
			} else if known && old.IsDir && old.Path != e.Path {
				var sub []core.CloudIndexEntry
				for _, v := range byID {
					if fusePathWithin(old.Path, v.Path) {
						sub = append(sub, v)
					}
				}
				remove(old.Path)
				for _, v := range transformCloudIndexSubtree(sub, old, e) {
					byID[v.ID] = v
				}
			} else {
				byID[e.ID] = cloudIndexEntryFromP115(e)
			}
		}
		for _, e := range byID {
			if e.ParentID == id && e.Path != root.RootPath && !present[e.ID] {
				remove(e.Path)
			}
		}
	}
	out := make([]core.CloudIndexEntry, 0, len(byID))
	for _, e := range byID {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	// Stable ordering makes outside events a no-op with no catalog transaction.
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	return out, completed, nil
}

func (f *Flowpan) catalogAudiobookCloud(ctx context.Context, store *audiobook.Store, paths core.Paths, uid int64, root string, entries []core.CloudIndexEntry) (audiobook.ScanRun, error) {
	catalog := filepath.Join(paths.ConfigDir, "catalog")
	byID := map[int64]core.CloudIndexEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}

	metadataDirs := map[string]struct{}{}
	byPath := map[string]core.CloudIndexEntry{}
	// Translate cloud paths into an inert local namespace solely for the shared
	// book/disc grouping rules. No audio files or STRM pointers are created there.
	virtual := func(p string) string {
		return filepath.Join(catalog, "grouping", filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(p, root), "/")))
	}
	for _, e := range entries {
		if e.IsDir {
			byPath[virtual(e.Path)] = e
		} else if strings.EqualFold(e.Name, "metadata.json") {
			metadataDirs[virtual(path.Dir(e.Path))] = struct{}{}
		}
	}
	books := map[int64]bool{}
	bookForParent := map[int64]int64{}
	var audio []audiobook.CloudAudioEntry
	for _, e := range entries {
		if e.IsDir || !audiobook.IsAudioFile(e.Name) {
			continue
		}
		grouped := audiobook.CloudBookDirectory(virtual(root), virtual(e.Path), metadataDirs)
		p, ok := byPath[grouped]
		if !ok {
			p = byID[e.ParentID]
		}
		books[p.ID] = true
		bookForParent[e.ParentID] = p.ID
		audio = append(audio, audiobook.CloudAudioEntry{AccountID: uid, ID: e.ID, BookID: p.ID, Pickcode: e.Pickcode, Name: e.Name, RelativePath: strings.TrimPrefix(strings.TrimPrefix(e.Path, root), "/"), BookName: p.Name, SHA1: e.SHA1, Size: e.Size, UpdateTime: e.UpdateTime})
	}

	coverByBook := map[int64]core.CloudIndexEntry{}
	for _, e := range entries {
		if e.IsDir || !audiobook.IsImageFile(e.Name) {
			continue
		}
		id := e.ParentID
		if mapped, ok := bookForParent[id]; ok {
			id = mapped
		}
		if !books[id] {
			continue
		}
		old, ok := coverByBook[id]
		cover := strings.EqualFold(strings.TrimSuffix(e.Name, path.Ext(e.Name)), "cover")
		oldCover := strings.EqualFold(strings.TrimSuffix(old.Name, path.Ext(old.Name)), "cover")
		if !ok || (cover && !oldCover) || (cover == oldCover && strings.ToLower(e.Name) < strings.ToLower(old.Name)) {
			coverByBook[id] = e
		}
	}
	images := map[string][]string{}
	sidecars := map[int64]map[string]string{}
	for _, e := range entries {
		bookID := e.ParentID
		if mapped, ok := bookForParent[e.ParentID]; ok {
			bookID = mapped
		}
		if e.IsDir || !books[bookID] {
			continue
		}
		name := strings.ToLower(e.Name)
		image := audiobook.IsImageFile(name)
		if image && coverByBook[bookID].ID != e.ID {
			continue
		}
		if !image && name != "metadata.json" && name != "desc.txt" && name != "reader.txt" && path.Ext(name) != ".opf" && path.Ext(name) != ".nfo" {
			continue
		}
		if e.Size > 8<<20 {
			return audiobook.ScanRun{}, fmt.Errorf("有声书元数据超过 8 MiB: %s", e.Name)
		}
		bookPath := audiobook.CloudBookPath(catalog, bookID)
		stamp := fmt.Sprintf("%d:%d:%s", e.ID, e.Size, e.SHA1)
		if e.SHA1 == "" {
			stamp += fmt.Sprintf(":%d", e.UpdateTime)
		}
		hash := sha256.Sum256([]byte(stamp))
		filename := filepath.Join(bookPath, "media", fmt.Sprintf("%x", hash[:16]), name)
		if _, err := os.Stat(filename); errors.Is(err, os.ErrNotExist) {
			if err = f.cloudGuard(uid, root); err != nil {
				return audiobook.ScanRun{}, err
			}
			url, err := f.RedirectURLFast(ctx, e.Pickcode, audiobook.STRMUserAgent)
			if err != nil {
				return audiobook.ScanRun{}, errors.New("获取有声书元数据失败")
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return audiobook.ScanRun{}, err
			}
			req.Header.Set("User-Agent", audiobook.STRMUserAgent)
			response, err := f.client.ContentHTTPClient().Do(req)
			if err != nil {
				return audiobook.ScanRun{}, errors.New("读取有声书元数据失败")
			}
			data, readErr := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
			response.Body.Close()
			if readErr != nil || response.StatusCode != 200 || int64(len(data)) != e.Size || len(data) > 8<<20 {
				return audiobook.ScanRun{}, errors.New("有声书元数据下载未完成")
			}
			if err = os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
				return audiobook.ScanRun{}, err
			}
			temp, err := os.CreateTemp(filepath.Dir(filename), ".sidecar-*")
			if err != nil {
				return audiobook.ScanRun{}, err
			}
			tmp := temp.Name()
			_, err = temp.Write(data)
			closeErr := temp.Close()
			if err == nil {
				err = closeErr
			}
			if err == nil {
				err = os.Rename(tmp, filename)
			}
			if err != nil {
				os.Remove(tmp)
				return audiobook.ScanRun{}, err
			}
		} else if err != nil {
			return audiobook.ScanRun{}, err
		}
		if image {
			images[bookPath] = append(images[bookPath], filename)
		} else {
			if sidecars[bookID] == nil {
				sidecars[bookID] = map[string]string{}
			}
			sidecars[bookID][name] = filename
		}
	}
	for id := range books {
		bookPath := audiobook.CloudBookPath(catalog, id)
		if err := os.MkdirAll(bookPath, 0755); err != nil {
			return audiobook.ScanRun{}, err
		}
		if err := audiobook.ImportCloudSidecars(bookPath, sidecars[id]); err != nil {
			return audiobook.ScanRun{}, err
		}
	}
	return store.ScanCloud(ctx, catalog, audio, images, audiobook.CloudScanOptions{EventScope: pluginapi.Scope{Accounts: []string{"main"}, Directories: []string{root}}, Resolve: func(ctx context.Context, e audiobook.CloudAudioEntry) (string, error) {
		if err := f.cloudGuard(uid, root); err != nil {
			return "", err
		}
		return f.RedirectURLFast(ctx, e.Pickcode, audiobook.STRMUserAgent)
	}})
}

// URLs are resolved on demand with the SAME isolated UA as ffprobe and bytes.
func (f *Flowpan) AudiobookCloudURL(ctx context.Context, track audiobook.Track) (string, error) {
	cfg := f.Config()
	if !cfg.AudiobookEnabled || p115.UserIDFromCookieString(cfg.CookieString) != track.CloudAccountID || track.CloudAccountID <= 0 {
		return "", errors.New("有声书账号未登录或已切换")
	}
	return f.RedirectURLFast(ctx, track.CloudPickcode, audiobook.STRMUserAgent)
}

// One coordinator for movie and audiobook consumers. The oldest local consumer
// cursor drives one common fetch; dispatch persists every consumer's receipt.
func (f *Flowpan) SyncLibraryEvents(ctx context.Context, baseURL string, store *audiobook.Store) (result IncrementalSyncResult, err error) {
	cfg := f.Config()
	movie := cfg.StrmEnabled && cfg.StrmPanPath != ""
	var state core.CloudIndexEventState
	found := false
	sharedRoot := p115.CleanPath(cfg.StrmPanPath)
	if movie {
		state, found, err = core.LoadCloudIndexEventState(f.paths, sharedRoot)
		if err != nil {
			return result, err
		}
		_, rootFound, e := core.LoadCloudIndexRoot(f.paths, sharedRoot)
		if e != nil {
			return result, e
		}
		movie = found && rootFound
		found = movie
	}
	if cfg.AudiobookEnabled && cfg.AudiobookCloudEnabled {
		_, paths, _, e := f.audiobookCloudScope()
		if e != nil {
			return result, e
		}
		audio, ok, e := core.LoadCloudIndexEventState(paths, cfg.AudiobookCloudPath)
		if e != nil {
			return result, e
		}
		if ok && (!found || (audio.LastEventID > 0 && state.LastEventID > 0 && audio.LastEventID < state.LastEventID) || (audio.LastEventID == 0 && audio.LastEventTime < state.LastEventTime)) {
			state = audio
		}
		found = found || ok
	}
	if !found {
		return result, errors.New("缺少增量基线，请先全量同步")
	}
	if sharedRoot == "" || sharedRoot == "/" {
		sharedRoot = cfg.AudiobookCloudPath
	}
	if _, err = f.receiveSharedEvents(ctx, sharedRoot, state); err != nil {
		return result, err
	}
	var movieErr, audioErr error
	if movie {
		url, e := resolveStrmInternalBaseURL(cfg.StrmInternalBaseURL, baseURL)
		if e != nil {
			movieErr = e
		} else {
			result, movieErr = f.applyIncrementalFromEvents(ctx, cfg, url, false)
		}
	}
	if cfg.AudiobookEnabled && cfg.AudiobookCloudEnabled && store != nil {
		status := f.AudiobookCloudStatus()
		if status.BaselineReady {
			_, audioErr = f.SyncAudiobookCloud(ctx, store, false)
		}
	}
	return result, errors.Join(movieErr, audioErr)
}

func (f *Flowpan) SetAudiobookCloudError(err error) {
	if err == nil {
		return
	}
	f.audiobookCloudStatusMu.Lock()
	f.audiobookCloudState.LastError = err.Error()
	f.audiobookCloudStatusMu.Unlock()
}
