package service

import (
	"context"
	"errors"
	"flowpan/app/core"
	"flowpan/app/p115"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
)

// All mutations share the existing Cookie client, throttle, and metadata index.
// syncMu serializes index changes with event replay; uploads use short sections.
type fuseWriter interface {
	WebMkdir(context.Context, int64, string) (p115.Entry, error)
	CookieUploadFile(context.Context, p115.CookieUploadOptions) (p115.CookieUploadResult, error)
	WebRename(context.Context, int64, string) (map[string]any, error)
	WebMove(context.Context, []int64, int64) (map[string]any, error)
	WebCopy(context.Context, []int64, int64) (map[string]any, error)
	WebDelete(context.Context, []int64) (map[string]any, error)
	RefreshWebList(context.Context, int64) ([]p115.Entry, error)
	WebFileSkim(context.Context, []int64) (map[int64]p115.Entry, error)
	WebInfoByPickcode(context.Context, string) (p115.Entry, error)
}

func (v *FuseVolume) Writable() bool { return v.Config.Writable && v.writer != nil }
func (v *FuseVolume) mutationReady() error {
	if v.remounting {
		return syscall.EBUSY
	}
	if !v.Writable() {
		return syscall.EROFS
	}
	if err := v.checkAccount(); err != nil {
		return err
	}
	if v.needsReconcile {
		return syscall.EBUSY
	}
	return nil
}
func (v *FuseVolume) writableParent(id int64, name string) (core.CloudIndexEntry, error) {
	if !validFuseName(name) || strings.TrimSpace(name) != name {
		return core.CloudIndexEntry{}, syscall.EINVAL
	}
	e, ok := v.Get(id)
	if !ok {
		return e, syscall.ENOENT
	}
	if !e.IsDir {
		return e, syscall.ENOTDIR
	}
	if !fusePathWithin(v.Config.PanPath, e.Path) {
		return e, syscall.EPERM
	}
	if _, exists := v.Lookup(e.ID, name); exists {
		return e, syscall.EEXIST
	}
	return e, nil
}
func (v *FuseVolume) StageFile(ctx context.Context, parent int64, name string) (core.CloudIndexEntry, error) {
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	if err := v.mutationReady(); err != nil {
		return core.CloudIndexEntry{}, err
	}
	p, err := v.writableParent(parent, name)
	if err != nil {
		return p, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.pending == nil {
		v.pending = map[int64]core.CloudIndexEntry{}
	}
	if v.aliases == nil {
		v.aliases = map[int64]int64{}
	}
	if v.stageID == 0 {
		v.stageID = -1000
	}
	v.stageID--
	e := core.CloudIndexEntry{ID: v.stageID, ParentID: p.ID, Name: name, Path: joinCloudPath(p.Path, name), UpdateTime: time.Now().Unix()}
	v.pending[e.ID] = e
	return e, nil
}
func (v *FuseVolume) ResizeStage(id, size int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if e, ok := v.pending[id]; ok {
		e.Size = size
		v.pending[id] = e
	}
}
func (v *FuseVolume) pendingFile(id int64) (core.CloudIndexEntry, error) {
	v.mu.RLock()
	e, ok := v.pending[id]
	v.mu.RUnlock()
	if !ok {
		return e, syscall.EBADF
	}
	parent, ok := v.Get(e.ParentID)
	if !ok || !parent.IsDir || !fusePathWithin(v.Config.PanPath, parent.Path) {
		return e, syscall.ENOENT
	}
	// A directory can be renamed by a remote event while its file is staged.
	// Keep the destination bound to parent identity, not an obsolete path.
	e.Path = joinCloudPath(parent.Path, e.Name)
	return e, nil
}
func (v *FuseVolume) publishStage(stage core.CloudIndexEntry, e p115.Entry) error {
	if e.ID <= 0 || e.IsDir || e.Name != stage.Name {
		return errors.New("FUSE commit returned invalid file identity")
	}
	e.ParentID = stage.ParentID
	e.Path = stage.Path
	if err := core.ReconcileCloudIndexSubtree(v.paths, v.Config.PanPath, e.Path, []core.CloudIndexEntry{cloudIndexEntryFromP115(e)}); err != nil {
		return err
	}
	v.mu.Lock()
	v.setLocalEntryLocked(cloudIndexEntryFromP115(e))
	v.rememberPublishedLocked(cloudIndexEntryFromP115(e))
	v.aliases[stage.ID] = e.ID
	delete(v.pending, stage.ID)
	v.mu.Unlock()
	return nil
}
func (v *FuseVolume) CommitFile(ctx context.Context, id int64, local string) (err error) {
	// Keep the previous one-upload-at-a-time API budget, without blocking
	// unrelated staging or shared event application during the upload.
	if err := ctx.Err(); err != nil {
		return err
	}
	v.uploadMu.Lock()
	defer v.uploadMu.Unlock()
	defer func() { v.finishUpload(id, err) }()
	if err := ctx.Err(); err != nil {
		return err
	}
	v.syncMu.Lock()
	e, err := v.prepareFuseUpload(id)
	v.syncMu.Unlock()
	if err != nil {
		return err
	}
	st, err := os.Stat(local)
	if err != nil {
		return err
	}
	result, err := v.uploadWithJournal(ctx, e, local)
	if err != nil {
		return err
	}
	if result.Size != st.Size() {
		return errors.New("FUSE upload size mismatch")
	}
	entry, err := v.uploadedEntry(ctx, e, result)
	if err != nil {
		return err
	}
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	if err := v.mutationReady(); err != nil {
		return err
	}
	current, err := v.pendingFile(id)
	if err != nil {
		return err
	}
	if current.ParentID != e.ParentID || current.Name != e.Name {
		return syscall.EBUSY
	}
	// An own upload echo can arrive before the response is published. Accept
	// only the exact returned identity; never overwrite an external conflict.
	v.mu.RLock()
	old, conflict := v.children[current.ParentID][current.Name]
	v.mu.RUnlock()
	if conflict && (old.ID != entry.ID || old.Pickcode != entry.Pickcode || old.Size != entry.Size || !strings.EqualFold(old.SHA1, entry.SHA1)) {
		return syscall.EEXIST
	}
	return v.publishStage(current, entry)
}

func (v *FuseVolume) prepareFuseUpload(id int64) (core.CloudIndexEntry, error) {
	if err := v.mutationReady(); err != nil {
		return core.CloudIndexEntry{}, err
	}
	e, err := v.pendingFile(id)
	if err != nil {
		return e, err
	}
	v.mu.RLock()
	_, conflict := v.children[e.ParentID][e.Name]
	v.mu.RUnlock()
	if conflict {
		return e, syscall.EEXIST
	}
	return e, nil
}
func (v *FuseVolume) CopyFile(ctx context.Context, source, dest int64) (err error) {
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	defer func() { v.finishUpload(dest, err) }()
	if err := v.mutationReady(); err != nil {
		return err
	}
	src, ok := v.Get(source)
	if !ok {
		return syscall.ENOENT
	}
	dst, err := v.pendingFile(dest)
	if err != nil {
		return err
	}
	v.mu.RLock()
	_, conflict := v.children[dst.ParentID][dst.Name]
	v.mu.RUnlock()
	if conflict {
		return syscall.EEXIST
	}
	if src.ID <= 0 || src.IsDir || src.Name != dst.Name || src.ParentID == dst.ParentID {
		return syscall.ENOTSUP
	}
	response, err := v.writer.WebCopy(ctx, []int64{src.ID}, dst.ParentID)
	if err != nil {
		return err
	}
	if copied, ok := fuseCopyIdentity(response); ok {
		items, err := v.writer.WebFileSkim(ctx, []int64{copied})
		if err != nil {
			return err
		}
		x, ok := items[copied]
		if !ok || x.ID == src.ID || x.ParentID != dst.ParentID || x.Name != dst.Name || x.IsDir || x.Pickcode == "" || x.Size != src.Size || !strings.EqualFold(x.SHA1, src.SHA1) {
			return errors.New("FUSE copy identity mismatch")
		}
		return v.publishStage(dst, x)
	}
	after, err := v.writer.RefreshWebList(ctx, dst.ParentID)
	if err != nil {
		return err
	}
	for _, x := range after {
		if x.ID != src.ID && x.ParentID == dst.ParentID && x.Pickcode != "" && x.Name == dst.Name && !x.IsDir && x.Size == src.Size && strings.EqualFold(x.SHA1, src.SHA1) {
			return v.publishStage(dst, x)
		}
	}
	return errors.New("FUSE copy completed but cloud identity is not confirmed")
}

func fuseCopyIdentity(resp map[string]any) (int64, bool) {
	for _, key := range []string{"file_id", "fid", "id", "copy_id"} {
		if value, ok := resp[key]; ok {
			switch x := value.(type) {
			case float64:
				if int64(x) > 0 {
					return int64(x), true
				}
			case int64:
				if x > 0 {
					return x, true
				}
			case int:
				if x > 0 {
					return int64(x), true
				}
			case string:
				var id int64
				if _, err := fmt.Sscan(strings.TrimSpace(x), &id); err == nil && id > 0 {
					return id, true
				}
			}
		}
	}
	if data, ok := resp["data"].(map[string]any); ok {
		return fuseCopyIdentity(data)
	}
	return 0, false
}
func (v *FuseVolume) MakeDir(ctx context.Context, parent int64, name string) (core.CloudIndexEntry, error) {
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	if err := v.mutationReady(); err != nil {
		return core.CloudIndexEntry{}, err
	}
	p, err := v.writableParent(parent, name)
	if err != nil {
		return p, err
	}
	e, err := v.writer.WebMkdir(ctx, p.ID, name)
	if err != nil {
		return core.CloudIndexEntry{}, err
	}
	if e.ID <= 0 {
		return core.CloudIndexEntry{}, errors.New("FUSE mkdir returned no identity")
	}
	e.Path = joinCloudPath(p.Path, name)
	e.ParentID = p.ID
	e.Name = name
	e.IsDir = true
	entry := cloudIndexEntryFromP115(e)
	if err = v.reconcileLocal(e.Path, []core.CloudIndexEntry{entry}); err != nil {
		return entry, err
	}
	return entry, nil
}
func (v *FuseVolume) RenameEntry(ctx context.Context, id, parent int64, name string) error {
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	if err := v.mutationReady(); err != nil {
		return err
	}
	e, ok := v.Get(id)
	if !ok {
		return syscall.ENOENT
	}
	if e.ID <= 0 || e.ID == v.Root().ID {
		return syscall.EBUSY
	}
	if e.ParentID == parent && e.Name == name {
		return nil
	}
	p, err := v.writableParent(parent, name)
	if err != nil {
		return err
	}
	if e.IsDir && fusePathWithin(e.Path, p.Path) {
		return syscall.EINVAL
	}
	// Different-parent plus different-name needs two remote mutations; reject
	// rather than claim atomic rename or leave a half-moved file on failure.
	if p.ID != e.ParentID && name != e.Name {
		return syscall.EXDEV
	}
	if p.ID == e.ParentID {
		_, err = v.writer.WebRename(ctx, e.ID, name)
	} else {
		_, err = v.writer.WebMove(ctx, []int64{e.ID}, p.ID)
	}
	if err != nil {
		return err
	}
	next := p115.Entry{ID: e.ID, ParentID: p.ID, Path: joinCloudPath(p.Path, name), Name: name, UpdateTime: time.Now().Unix()}
	entries, err := core.ListCloudIndexEntriesByPrefix(v.paths, v.Config.PanPath, e.Path)
	if err != nil {
		return err
	}
	transformed := transformCloudIndexSubtree(entries, e, next)
	if err = v.reconcileLocal(e.Path, transformed); err != nil {
		return err
	}
	return nil
}
func (v *FuseVolume) RemoveEntry(ctx context.Context, id int64, directory bool) error {
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	if err := v.mutationReady(); err != nil {
		return err
	}
	e, ok := v.Get(id)
	if !ok {
		return syscall.ENOENT
	}
	if e.ID <= 0 || e.ID == v.Root().ID {
		return syscall.EBUSY
	}
	if e.IsDir != directory {
		if e.IsDir {
			return syscall.EISDIR
		}
		return syscall.ENOTDIR
	}
	if directory {
		if len(v.List(e.ID)) > 0 {
			return syscall.ENOTEMPTY
		}
		items, err := v.writer.RefreshWebList(ctx, e.ID)
		if err != nil {
			return err
		}
		if len(items) > 0 {
			return syscall.ENOTEMPTY
		}
	}
	if _, err := v.writer.WebDelete(ctx, []int64{e.ID}); err != nil {
		return err
	}
	if err := core.ReconcileCloudIndexSubtree(v.paths, v.Config.PanPath, e.Path, nil); err != nil {
		return err
	}
	v.mu.Lock()
	v.removeLocalEntryLocked(e)
	v.mu.Unlock()
	return nil
}
