package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/vfs"
)

// FUSE has its own configuration and index, and shares only neutral scan,
// change interpretation, SQL persistence and direct-link primitives.
type FuseConfig struct {
	Enabled            bool   `json:"enabled"`
	PanPath            string `json:"pan_path"`
	Mountpoint         string `json:"mountpoint"`
	PollSeconds        int    `json:"poll_seconds,omitempty"` // Legacy input only; no independent polling.
	ChunkBytes         int64  `json:"chunk_bytes"`
	CacheBytes         int64  `json:"cache_bytes"`
	DiskCacheBytes     int64  `json:"disk_cache_bytes"`
	DiskCacheDisabled  bool   `json:"disk_cache_disabled"`
	MediaCacheDisabled bool   `json:"media_cache_disabled"`
	AllowOther         bool   `json:"allow_other"`
	Writable           bool   `json:"writable"`
}

func LoadFuseConfig(filename string) (FuseConfig, error) {
	file, err := os.Open(filename)
	if err != nil {
		return FuseConfig{}, err
	}
	defer file.Close()
	var cfg FuseConfig
	d := json.NewDecoder(io.LimitReader(file, 65537))
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil {
		return cfg, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return cfg, errors.New("FUSE 配置包含额外内容")
	}
	return normalizeFuseConfig(cfg)
}

// ValidateFuseConfig also validates disabled configurations saved by the UI.
// POSIX mountpoints may be prepared on Windows for a Linux deployment.
func ValidateFuseConfig(cfg FuseConfig) (FuseConfig, error) {
	enabled := cfg.Enabled
	cfg.Enabled = true
	cfg, err := normalizeFuseConfig(cfg)
	cfg.Enabled = enabled
	return cfg, err
}

func normalizeFuseConfig(cfg FuseConfig) (FuseConfig, error) {
	if cfg.Mountpoint != "" && !filepath.IsAbs(cfg.Mountpoint) && !path.IsAbs(cfg.Mountpoint) {
		return cfg, errors.New("FUSE 需要绝对挂载路径")
	}
	if FuseContainerRuntime() {
		cfg.Mountpoint = FuseMountpoint
	}
	if !cfg.Enabled {
		return cfg, nil
	}
	if !strings.HasPrefix(cfg.PanPath, "/") || cfg.Mountpoint == "" || (!filepath.IsAbs(cfg.Mountpoint) && !path.IsAbs(cfg.Mountpoint)) {
		return cfg, errors.New("FUSE 需要绝对网盘路径和绝对挂载路径")
	}
	cfg.PanPath = p115.CleanPath(cfg.PanPath)
	cfg.PollSeconds = 0
	if cfg.ChunkBytes == 0 {
		cfg.ChunkBytes = 1 << 20
	}
	if cfg.CacheBytes == 0 {
		cfg.CacheBytes = vfs.MemoryCacheLimit
	}
	if cfg.DiskCacheBytes == 0 {
		cfg.DiskCacheBytes = vfs.DefaultDiskCacheBytes
	}
	if cfg.ChunkBytes < 64<<10 || cfg.ChunkBytes > 8<<20 || cfg.CacheBytes < cfg.ChunkBytes || cfg.CacheBytes > 1<<30 {
		return cfg, errors.New("FUSE 缓存参数超出范围")
	}
	if cfg.DiskCacheBytes < cfg.ChunkBytes+48 || cfg.DiskCacheBytes > 64<<30 {
		return cfg, errors.New("FUSE 硬盘缓存参数超出范围")
	}
	return cfg, nil
}

type fuseMetadataSource interface {
	Resolve(context.Context, string) (p115.Entry, error)
	Tree(context.Context, p115.Entry) ([]p115.Entry, []p115.Entry, error)
	List(context.Context, int64) ([]p115.Entry, error)
	Latest(context.Context) (p115.LifeEvent, bool, error)
}

type fuseCloudSource struct {
	f      *Flowpan
	client *p115.Client
}

func (s fuseCloudSource) Resolve(ctx context.Context, p string) (p115.Entry, error) {
	return s.f.resolveTarget(ctx, p, false)
}
func (s fuseCloudSource) Tree(ctx context.Context, e p115.Entry) ([]p115.Entry, []p115.Entry, error) {
	return s.client.WebDownloadTree(ctx, e)
}
func (s fuseCloudSource) List(ctx context.Context, id int64) ([]p115.Entry, error) {
	return s.client.RefreshWebList(ctx, id)
}
func (s fuseCloudSource) Latest(ctx context.Context) (p115.LifeEvent, bool, error) {
	state, found, err := core.LoadCloudIndexEventState(s.f.paths, p115.CleanPath(s.f.Config().StrmPanPath))
	return p115.LifeEvent{ID: state.LastEventID, UpdateTime: state.LastEventTime}, found, err
}

type FuseVolume struct {
	writer              fuseWriter
	pending             map[int64]core.CloudIndexEntry
	aliases             map[int64]int64
	published           map[int64]core.CloudIndexEntry
	stageID             int64
	Config              FuseConfig
	paths               core.Paths
	source              fuseMetadataSource
	reader              *vfs.Reader
	syncMu              sync.Mutex
	uploadMu            sync.Mutex
	fullReloads         uint64
	deltaEntries        uint64
	uploads             map[int64]string
	activeStages        map[int64]bool
	uploadJournalErrors uint64
	mu                  sync.RWMutex
	root                core.CloudIndexEntry
	entries             map[int64]core.CloudIndexEntry
	children            map[int64]map[string]core.CloudIndexEntry
	credential          string
	currentCredential   func() string
	invalidateURL       func(string)
	remounting          bool
	needsReconcile      bool
	snapshotErr         error
	onSnapshotFallback  func(error)
}

func (f *Flowpan) NewFuseVolume(cfg FuseConfig) (*FuseVolume, error) {
	cfg, err := normalizeFuseConfig(cfg)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, errors.New("FUSE 未启用")
	}
	if !f.main115CookieAvailable() {
		return nil, errors.New("FUSE 需要配置 115 Cookie")
	}
	credential := p115.NormalizeCookieString(f.Config().CookieString)
	paths, err := fuseSnapshotPaths(f.paths, credential, cfg.PanPath)
	if err != nil {
		return nil, err
	}
	client := f.client.WithAPIWaitTime(f.Config().APIWaitTime)
	v := &FuseVolume{Config: cfg, paths: paths, credential: credential, currentCredential: func() string { return p115.NormalizeCookieString(f.Config().CookieString) }}
	v.reader = vfs.NewReader(client.ContentHTTPClient(), func(ctx context.Context, pc string, fresh bool) (string, error) {
		if err := v.checkAccount(); err != nil {
			return "", err
		}
		if fresh {
			return client.CookieDownloadURLFresh(ctx, pc, vfs.UserAgent)
		}
		return client.CookieDownloadURL(ctx, pc, vfs.UserAgent)
	}, cfg.ChunkBytes, cfg.CacheBytes, v.checkAccount)
	v.reader.SetMediaCacheEnabled(!cfg.MediaCacheDisabled)
	if !cfg.DiskCacheDisabled {
		// This is the downloader's UA, not an Emby/STRM player's UA. Signed URLs
		// remain isolated by credential + pickcode + exact UA in the existing SDK.
		cacheRoot := filepath.Join(f.paths.ConfigDir, "fuse", "content-cache")
		scope := fmt.Sprintf("account-%d\x00%s", p115.UserIDFromCookieString(credential), vfs.UserAgent)
		if err := v.reader.UseDiskCache(cacheRoot, scope, cfg.DiskCacheBytes); err != nil {
			f.log("[FUSE] disk content cache unavailable; memory reads retained: %v", err)
		}
	}
	v.source = fuseRetrySource{fuseCloudSource{f, client}, v.checkAccount}
	v.writer = fuseRetryWriter{client, v.checkAccount}
	v.onSnapshotFallback = func(err error) { f.log("[FUSE] offline snapshot retained: %v", err) }
	v.invalidateURL = func(pc string) { client.InvalidateCookieDownloadURL(pc, vfs.UserAgent) }
	return v, nil
}

func (v *FuseVolume) checkAccount() error {
	if v.currentCredential != nil && (p115.UserIDFromCookieString(v.credential) <= 0 || p115.UserIDFromCookieString(v.currentCredential()) != p115.UserIDFromCookieString(v.credential)) {
		return errors.New("115 登录信息已变更，请重新启动 FUSE 挂载")
	}
	return nil
}

func (v *FuseVolume) Initialize(ctx context.Context) error {
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	if err := v.initialize(ctx, true); err != nil {
		return err
	}
	return v.restoreUploads()
}

func (v *FuseVolume) initialize(ctx context.Context, allowFallback bool) error {
	if _, err := os.Stat(v.reconcileMarker()); err == nil {
		v.needsReconcile = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := v.checkAccount(); err != nil {
		return err
	}
	savedRoot, ok, err := core.LoadCloudIndexRoot(v.paths, v.Config.PanPath)
	if err != nil {
		return err
	}
	if ok && savedRoot.LocalPath == fuseBaselineVersion {
		entries, loadErr := core.ListCloudIndexEntries(v.paths, v.Config.PanPath)
		if loadErr != nil {
			return loadErr
		}
		if validateFuseBaseline(v.Config.PanPath, entries) != nil {
			v.needsReconcile = true
		}
	}
	state, checkpoint, err := core.LoadCloudIndexEventState(v.paths, v.Config.PanPath)
	if err != nil {
		return err
	}
	// Read the project's LOCAL checkpoint, never a separate latest-event API.
	event, found, err := v.source.Latest(ctx)
	if err != nil {
		return v.snapshotFallback(ctx, err, ok, allowFallback)
	}
	// If this consumer was offline while the common feed advanced, rebuild
	// metadata instead of fetching a private history or serving a stale index.
	missed := found && (event.ID > state.LastEventID || (event.ID == 0 && event.UpdateTime > state.LastEventTime))
	if !ok || !checkpoint || missed || v.needsReconcile || savedRoot.LocalPath != fuseBaselineVersion {
		scanStarted := time.Now().Unix()
		root, err := v.source.Resolve(ctx, v.Config.PanPath)
		if err != nil {
			return v.snapshotFallback(ctx, err, ok, allowFallback)
		}
		if !root.IsDir {
			return errors.New("FUSE 挂载目标必须是目录")
		}
		root.Path = v.Config.PanPath
		entries, err := v.scan(ctx, root)
		if err != nil {
			return v.snapshotFallback(ctx, err, ok, allowFallback)
		}
		if err := v.checkAccount(); err != nil {
			return err
		}
		if err := validateFuseBaseline(v.Config.PanPath, entries); err != nil {
			return v.snapshotFallback(ctx, err, ok, allowFallback)
		}
		checkpoint := core.CloudIndexEventState{RootPath: v.Config.PanPath, LastEventTime: scanStarted}
		if found {
			checkpoint.LastEventID = event.ID
			checkpoint.LastEventTime = event.UpdateTime
		}
		if err := core.ReplaceCloudIndexSnapshot(v.paths, core.CloudIndexRoot{RootPath: v.Config.PanPath, RootID: root.ID, LocalPath: fuseBaselineVersion}, entries, checkpoint); err != nil {
			return err
		}
	}
	if err := v.reload(nil); err != nil {
		// A corrupt local index must not be reported as a healthy mount.
		return err
	}
	if err := os.Remove(v.reconcileMarker()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	v.needsReconcile, v.snapshotErr = false, nil
	return nil
}

func (v *FuseVolume) scan(ctx context.Context, root p115.Entry) ([]core.CloudIndexEntry, error) {
	return scanCloudMetadataTree(ctx, v.source, root, v.Get)
}

func scanCloudMetadataTree(ctx context.Context, source fuseMetadataSource, root p115.Entry, previous func(int64) (core.CloudIndexEntry, bool)) ([]core.CloudIndexEntry, error) {
	entries := []core.CloudIndexEntry{cloudIndexEntryFromP115(root)}
	if root.ID == 0 {
		items, err := source.List(ctx, 0)
		if err != nil {
			return nil, err
		}
		for _, e := range items {
			e.Path = joinCloudPath(root.Path, e.Name)
			if e.IsDir {
				sub, err := scanCloudMetadataTree(ctx, source, e, previous)
				if err != nil {
					return nil, err
				}
				entries = append(entries, sub...)
			} else {
				entries = append(entries, cloudIndexEntryFromP115(e))
			}
		}
	} else {
		dirs, files, err := source.Tree(ctx, root)
		if err != nil {
			return nil, err
		}
		if len(dirs) == 0 && len(files) == 0 {
			items, err := source.List(ctx, root.ID)
			if err != nil {
				return nil, err
			}
			if len(items) != 0 {
				return nil, errors.New("FUSE 快扫结果与目录列表不一致，原快照已保留")
			}
		}
		for _, e := range dirs {
			entries = append(entries, cloudIndexEntryFromP115(e))
		}
		for _, e := range files {
			entries = append(entries, cloudIndexEntryFromP115(e))
		}
	}
	for i := range entries {
		e := entries[i]
		if e.UpdateTime <= 0 {
			var old core.CloudIndexEntry
			var ok bool
			if previous != nil {
				old, ok = previous(e.ID)
			}
			if ok && e.SHA1 != "" && old.SHA1 == e.SHA1 && old.Size == e.Size && old.UpdateTime > 0 {
				entries[i].UpdateTime = old.UpdateTime
			} else {
				entries[i].UpdateTime = time.Now().Unix()
			}
		}
		if e.Path != root.Path && (!fusePathWithin(root.Path, e.Path) || !validFuseName(e.Name) || path.Base(e.Path) != e.Name) {
			return nil, fmt.Errorf("invalid scan entry id=%d", e.ID)
		}
	}
	return entries, nil
}

func validFuseName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\x00")
}

func (v *FuseVolume) reload(touched map[int64]bool) error {
	v.fullReloads++
	entries, err := core.ListCloudIndexEntries(v.paths, v.Config.PanPath)
	if err != nil {
		return err
	}
	byID := make(map[int64]core.CloudIndexEntry, len(entries))
	children := map[int64]map[string]core.CloudIndexEntry{}
	var root core.CloudIndexEntry
	foundRoot := false
	for _, e := range entries {
		if !fusePathWithin(v.Config.PanPath, e.Path) {
			return errors.New("FUSE 索引路径越界")
		}
		if e.Path == v.Config.PanPath {
			root = e
			foundRoot = true
		} else {
			if !validFuseName(e.Name) {
				return errors.New("FUSE 索引文件名无效")
			}
			if children[e.ParentID] == nil {
				children[e.ParentID] = map[string]core.CloudIndexEntry{}
			}
			children[e.ParentID][e.Name] = e
		}
		if old, exists := byID[e.ID]; exists && old.Path != e.Path {
			return errors.New("FUSE 索引文件 ID 重复")
		}
		byID[e.ID] = e
	}
	for id, e := range byID {
		if id == root.ID {
			continue
		}
		parent, ok := byID[e.ParentID]
		if !ok || !parent.IsDir || path.Dir(e.Path) != parent.Path {
			return fmt.Errorf("invalid FUSE parent for id=%d", id)
		}
	}
	if !foundRoot {
		return errors.New("FUSE 索引缺少根目录")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for id, old := range v.entries {
		newEntry, ok := byID[id]
		if !ok || old.Size != newEntry.Size || old.SHA1 != newEntry.SHA1 || old.Pickcode != newEntry.Pickcode || touched[id] || (old.SHA1 == "" && old.UpdateTime != newEntry.UpdateTime) {
			v.reader.Invalidate(id)
			if v.invalidateURL != nil {
				v.invalidateURL(old.Pickcode)
				if newEntry.Pickcode != old.Pickcode {
					v.invalidateURL(newEntry.Pickcode)
				}
			}
		}
	}
	v.root = root
	v.entries = byID
	v.children = children
	return nil
}

func (v *FuseVolume) Root() core.CloudIndexEntry {
	if v.accountChanged() {
		return core.CloudIndexEntry{}
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.root
}
func (v *FuseVolume) Get(id int64) (core.CloudIndexEntry, bool) {
	if v.accountChanged() {
		return core.CloudIndexEntry{}, false
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	if actual, ok := v.aliases[id]; ok {
		id = actual
	}
	if e, ok := v.pending[id]; ok {
		return e, true
	}
	e, ok := v.entries[id]
	return e, ok
}
func (v *FuseVolume) Lookup(id int64, name string) (core.CloudIndexEntry, bool) {
	if v.accountChanged() {
		return core.CloudIndexEntry{}, false
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	if actual, ok := v.aliases[id]; ok {
		id = actual
	}
	for _, e := range v.pending {
		if e.ParentID == id && e.Name == name {
			return e, true
		}
	}
	e, ok := v.children[id][name]
	return e, ok
}
func (v *FuseVolume) List(id int64) []core.CloudIndexEntry {
	if v.accountChanged() {
		return nil
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	if actual, ok := v.aliases[id]; ok {
		id = actual
	}
	out := make([]core.CloudIndexEntry, 0, len(v.children[id]))
	for _, e := range v.pending {
		if e.ParentID == id {
			out = append(out, e)
		}
	}
	for _, e := range v.children[id] {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
func (v *FuseVolume) Read(ctx context.Context, id int64, dest []byte, offset int64) (int, error) {
	if err := v.checkAccount(); err != nil {
		return 0, err
	}
	e, ok := v.Get(id)
	if !ok {
		return 0, os.ErrNotExist
	}
	if e.ID < 0 {
		return 0, syscall.EBUSY
	}
	if e.IsDir {
		return 0, errors.New("cannot read directory")
	}
	return v.reader.Read(ctx, e, dest, offset)
}

// Sync consumes the batch already fetched by the existing event incremental
// pipeline. An empty batch only retries local pending work; it never polls.
func (v *FuseVolume) Sync(ctx context.Context, batches ...[]p115.LifeEvent) (result error) {
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	if err := v.checkAccount(); err != nil {
		return err
	}
	// Only failures after durable acceptance may be isolated from the feed.
	if err := v.acceptFuseEvents(batches...); err != nil {
		return err
	}
	defer func() {
		if result != nil {
			result = &fuseApplyError{result}
		}
	}()
	if v.needsReconcile {
		if err := v.initialize(ctx, false); err != nil {
			return err
		}
		// Atomic reconciliation retained events newer than its baseline.
	}
	return v.applyFusePending(ctx)
}

// Caller holds syncMu. A failed append/checkpoint is never acknowledged.
func (v *FuseVolume) acceptFuseEvents(batches ...[]p115.LifeEvent) error {
	state, ok, err := core.LoadCloudIndexEventState(v.paths, v.Config.PanPath)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("FUSE 缺少同步检查点")
	}
	events := []p115.LifeEvent{}
	for _, batch := range batches {
		events = append(events, batch...)
	}
	queue := make([]core.CloudIndexEvent, 0, len(events))
	lastID, lastTime := state.LastEventID, state.LastEventTime
	for _, e := range events {
		if (state.LastEventID > 0 && e.ID <= state.LastEventID) || (state.LastEventID == 0 && state.LastEventTime > 0 && e.UpdateTime < state.LastEventTime) {
			continue
		}
		queue = append(queue, cloudIndexEventFromLife(v.Config.PanPath, e))
		if e.ID > lastID {
			lastID = e.ID
		}
		if e.UpdateTime > lastTime {
			lastTime = e.UpdateTime
		}
	}
	if len(queue) > 0 {
		if err := core.AppendCloudIndexEvents(v.paths, v.Config.PanPath, queue); err != nil {
			return err
		}
		state.LastEventID = lastID
		state.LastEventTime = lastTime
		if err := core.SaveCloudIndexEventState(v.paths, state); err != nil {
			return err
		}
	}
	return nil
}

func (v *FuseVolume) applyFusePending(ctx context.Context) error {
	pending, err := core.ListPendingCloudIndexEvents(v.paths, v.Config.PanPath, 512)
	if err != nil {
		return err
	}
	merged := coalescePendingCloudIndexEvents(pending)
	details, err := v.eventFileDetails(ctx, merged)
	if err != nil {
		return err // Durable pending events remain for the next shared batch.
	}
	completed := []int64{}
	scanned := map[string]bool{}
	touched := map[int64]bool{}
	// Same event coalescing and metadata inference as STRM, separate effects.
	var applyErr error
	for _, item := range merged {
		if err := v.apply(ctx, item.Event, scanned, details); err != nil {
			applyErr = err
			for _, id := range item.EventIDs {
				_ = core.UpdateCloudIndexEventError(v.paths, v.Config.PanPath, id, err.Error())
			}
			break
		}
		completed = append(completed, item.EventIDs...)
		if incrementalCreateTypes[item.Event.EventType] {
			old, _ := v.Get(item.Event.FileID)
			if !v.publishedEvent(item.Event, old) {
				touched[item.Event.FileID] = true
			}
		}
	}
	v.mu.Lock()
	for id := range touched {
		if e, ok := v.entries[id]; ok {
			v.invalidateLocalEntryLocked(e)
		}
	}
	v.mu.Unlock()
	if err := core.DeleteCloudIndexEvents(v.paths, v.Config.PanPath, completed); err != nil {
		return err
	}
	return applyErr
}

func (v *FuseVolume) apply(ctx context.Context, event core.CloudIndexEvent, scanned map[string]bool, details map[int64]p115.Entry) error {
	root := v.Config.PanPath
	if event.FileID <= 0 {
		if event.EventType == 22 || incrementalCreateTypes[event.EventType] || incrementalMoveTypes[event.EventType] || incrementalRenameTypes[event.EventType] {
			return v.rescan(ctx, v.Root(), scanned)
		}
		return nil
	}
	old, oldOK, err := core.FindCloudIndexEntryByID(v.paths, root, event.FileID)
	if err != nil {
		return err
	}
	if event.EventType == 22 {
		if !oldOK {
			return nil
		}
		if old.Path == root {
			return errors.New("FUSE 网盘根目录已删除，请检查挂载配置")
		}
		return v.reconcileLocal(old.Path, nil)
	}
	if !incrementalCreateTypes[event.EventType] && !incrementalMoveTypes[event.EventType] && !incrementalRenameTypes[event.EventType] {
		return nil
	}
	parent, ok, err := core.FindCloudIndexEntryByID(v.paths, root, event.ParentID)
	if err != nil {
		return err
	}
	if !ok || !parent.IsDir {
		if oldOK {
			return v.rescan(ctx, v.Root(), scanned)
		} // ambiguous move: reconcile mounted tree, never guess-delete
		return nil // event outside this mount
	}
	for covered := range scanned {
		if fusePathWithin(covered, parent.Path) && (!oldOK || fusePathWithin(covered, old.Path)) {
			return nil
		}
	}
	if v.publishedEvent(event, old) {
		return nil
	}
	if event.EventType == 14 && oldOK && !old.IsDir && v.writer != nil {
		return v.reconcileEventFile(ctx, event, old, oldOK, details)
	}
	life := lifeEventFromCloudIndex(event)
	var oldPtr *core.CloudIndexEntry
	if oldOK {
		oldPtr = &old
	}
	entry, ok := entryFromEvent(life, parent, oldPtr)
	if entry.UpdateTime <= 0 {
		entry.UpdateTime = time.Now().Unix()
	}
	if !ok || !validFuseName(entry.Name) {
		if v.writer != nil && fuseFileEvent(event) {
			return v.reconcileEventFile(ctx, event, old, oldOK, details)
		}
		return v.rescan(ctx, parent, scanned)
	}
	// A new-folder event creates an empty directory. Later child events use
	// this local parent immediately; copied/received trees still need a scan.
	if entry.IsDir && event.EventType == 17 && !oldOK {
		return v.reconcileLocal(entry.Path, []core.CloudIndexEntry{cloudIndexEntryFromP115(entry)})
	}
	if entry.IsDir && (!oldOK || !old.IsDir) {
		return v.rescanEntry(ctx, entry, scanned)
	}
	if !entry.IsDir && (entry.Pickcode == "" || event.EventType == 14 || (incrementalCreateTypes[event.EventType] && (event.Pickcode == "" || (oldOK && (event.Size <= 0 || event.SHA1 == ""))))) {
		if v.writer != nil {
			return v.reconcileEventFile(ctx, event, old, oldOK, details)
		}
		return v.rescan(ctx, parent, scanned)
	}
	if oldOK && old.IsDir {
		subtree, err := core.ListCloudIndexEntriesByPrefix(v.paths, root, old.Path)
		if err != nil {
			return err
		}
		return v.reconcileLocal(old.Path, transformCloudIndexSubtree(subtree, old, entry))
	}
	prefix := entry.Path
	if oldOK {
		prefix = old.Path
	}
	return v.reconcileLocal(prefix, []core.CloudIndexEntry{cloudIndexEntryFromP115(entry)})
}

func (v *FuseVolume) rescan(ctx context.Context, e core.CloudIndexEntry, scanned map[string]bool) error {
	return v.rescanEntry(ctx, p115.Entry{ID: e.ID, ParentID: e.ParentID, Path: e.Path, Name: e.Name, IsDir: e.IsDir, Pickcode: e.Pickcode, UpdateTime: e.UpdateTime}, scanned)
}
func (v *FuseVolume) rescanEntry(ctx context.Context, e p115.Entry, scanned map[string]bool) error {
	entries, err := v.scan(ctx, e)
	if err != nil {
		return err
	}
	if err := v.reconcileLocal(e.Path, entries); err != nil {
		return err
	}
	scanned[e.Path] = true
	return nil
}

func fusePathWithin(root, p string) bool {
	return (root == "/" && strings.HasPrefix(p, "/")) || cloudPathWithin(root, p)
}
