package service

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

// setLocalEntryLocked changes one inode and its parent/name lookup, not the
// complete mounted tree. Callers persist the same delta first and hold v.mu.
func (v *FuseVolume) setLocalEntryLocked(e core.CloudIndexEntry) {
	if old, ok := v.entries[e.ID]; ok {
		delete(v.children[old.ParentID], old.Name)
		if old.Size != e.Size || old.SHA1 != e.SHA1 || old.Pickcode != e.Pickcode || (old.SHA1 == "" && old.UpdateTime != e.UpdateTime) {
			v.invalidateLocalEntryLocked(old)
		}
	}
	v.entries[e.ID] = e
	if e.Path == v.Config.PanPath {
		v.root = e
		return
	}
	if v.children[e.ParentID] == nil {
		v.children[e.ParentID] = map[string]core.CloudIndexEntry{}
	}
	v.children[e.ParentID][e.Name] = e
}

func (v *FuseVolume) invalidateLocalEntryLocked(e core.CloudIndexEntry) {
	v.reader.Invalidate(e.ID)
	if v.invalidateURL != nil {
		v.invalidateURL(e.Pickcode)
	}
}

func (v *FuseVolume) removeLocalEntryLocked(e core.CloudIndexEntry) {
	v.invalidateLocalEntryLocked(e)
	delete(v.entries, e.ID)
	delete(v.children[e.ParentID], e.Name)
	delete(v.children, e.ID)
	// Keep the bounded upload receipt briefly after deletion: a delayed create
	// echo must not reintroduce a file we have already removed successfully.
	if _, ok := v.published[e.ID]; ok {
		e.UpdateTime = time.Now().Unix()
		v.published[e.ID] = e
	}
	for alias, id := range v.aliases {
		if id == e.ID {
			delete(v.aliases, alias)
		}
	}
}

// Successful SDK results already bind content to the requested destination.
// Only incomplete identity requires a targeted lookup; never list the parent.
func (v *FuseVolume) uploadedEntry(ctx context.Context, stage core.CloudIndexEntry, r p115.CookieUploadResult) (p115.Entry, error) {
	_, hashErr := hex.DecodeString(r.SHA1)
	if r.Name != stage.Name || len(r.SHA1) != 40 || hashErr != nil {
		return p115.Entry{}, errors.New("FUSE upload returned invalid content identity")
	}
	e := p115.Entry{ID: r.FileID, ParentID: stage.ParentID, Name: r.Name, Size: r.Size, SHA1: r.SHA1, Pickcode: r.Pickcode}
	var err error
	switch {
	case r.FileID > 0 && r.Pickcode != "":
		// No metadata request when the upload result is complete.
	case r.FileID > 0:
		var items map[int64]p115.Entry
		items, err = v.writer.WebFileSkim(ctx, []int64{r.FileID})
		e = items[r.FileID]
	case r.Pickcode != "":
		e, err = v.writer.WebInfoByPickcode(ctx, r.Pickcode)
	default:
		err = errors.New("FUSE upload returned no file ID or pickcode; staging file retained")
	}
	if err != nil {
		return e, err
	}
	if e.ID <= 0 || e.IsDir || e.ParentID != stage.ParentID || e.Name != stage.Name || e.Pickcode == "" || e.Size != r.Size || !strings.EqualFold(e.SHA1, r.SHA1) || (r.FileID > 0 && e.ID != r.FileID) || (r.Pickcode != "" && e.Pickcode != r.Pickcode) {
		return e, errors.New("FUSE upload completed but cloud identity is not confirmed; staging file retained")
	}
	e.Path = stage.Path
	e.UpdateTime = time.Now().Unix()
	return e, nil
}

// This bounded, short-lived receipt only avoids re-reading our own confirmed
// upload when its older create event echoes back. It is not an event feed,
// cursor or retry queue. Missing/newer timestamps and conflicting fields always
// go through the existing targeted metadata API instead of being suppressed.
func (v *FuseVolume) rememberPublishedLocked(e core.CloudIndexEntry) {
	if v.published == nil {
		v.published = map[int64]core.CloudIndexEntry{}
	}
	if len(v.published) >= 4096 {
		for id, old := range v.published {
			if old.UpdateTime < time.Now().Add(-10*time.Minute).Unix() {
				delete(v.published, id)
			}
		}
	}
	if len(v.published) < 4096 {
		v.published[e.ID] = e
	}
}

func (v *FuseVolume) publishedEvent(event core.CloudIndexEvent, old core.CloudIndexEntry) bool {
	if event.EventType != 1 && event.EventType != 2 {
		return false
	}
	v.mu.RLock()
	e, ok := v.published[event.FileID]
	v.mu.RUnlock()
	return ok && (e == old || old.ID == 0) && e.UpdateTime >= time.Now().Add(-10*time.Minute).Unix() &&
		event.UpdateTime > 0 && event.UpdateTime <= e.UpdateTime &&
		event.ParentID == e.ParentID && event.FileName == e.Name &&
		(event.Pickcode == "" || event.Pickcode == e.Pickcode) &&
		(event.SHA1 == "" || strings.EqualFold(event.SHA1, e.SHA1)) &&
		(event.Size == 0 || event.Size == e.Size)
}

func fuseFileEvent(e core.CloudIndexEvent) bool {
	switch e.EventType {
	case 1, 2, 5, 6, 23, 24:
		return true
	case 14:
		return e.FileCategory == 1
	}
	return false
}

// Gather only missing file metadata from the shared batch. WebFileSkim already
// deduplicates IDs and splits bounded requests; no second scanner is introduced.
func (v *FuseVolume) eventFileDetails(ctx context.Context, events []pendingIncrementalEvent) (map[int64]p115.Entry, error) {
	ids := []int64{}
	for _, item := range events {
		e := item.Event
		old, oldOK := v.Get(e.FileID)
		if e.FileID <= 0 || (!fuseFileEvent(e) && !(e.EventType == 14 && oldOK && !old.IsDir)) {
			continue
		}
		parent, parentOK := v.Get(e.ParentID)
		if (!oldOK && !parentOK) || (parentOK && !parent.IsDir) || (oldOK && old.IsDir) {
			continue
		}
		if v.publishedEvent(e, old) {
			continue
		}
		if e.FileName == "" || e.EventType == 14 || (e.Pickcode == "" && (!oldOK || old.Pickcode == "")) || (incrementalCreateTypes[e.EventType] && (e.Pickcode == "" || (oldOK && (e.Size <= 0 || e.SHA1 == "")))) {
			ids = append(ids, e.FileID)
		}
	}
	if len(ids) == 0 || v.writer == nil {
		return nil, nil
	}
	details, err := v.writer.WebFileSkim(ctx, ids)
	if err != nil {
		return nil, err
	}
	if details == nil {
		details = map[int64]p115.Entry{}
	}
	// Remember missing results too: an omitted ID is an error, not a reason
	// to send the same lookup again within this batch.
	for _, id := range ids {
		if _, ok := details[id]; !ok {
			details[id] = p115.Entry{}
		}
	}
	return details, nil
}

func (v *FuseVolume) reconcileEventFile(ctx context.Context, event core.CloudIndexEvent, old core.CloudIndexEntry, oldOK bool, details map[int64]p115.Entry) error {
	e, ok := details[event.FileID]
	if !ok {
		items, err := v.writer.WebFileSkim(ctx, []int64{event.FileID})
		if err != nil {
			return err
		}
		e, ok = items[event.FileID]
	}
	if !ok || e.ID != event.FileID || e.IsDir || !validFuseName(e.Name) || e.Pickcode == "" || e.SHA1 == "" || e.Size < 0 {
		return fmt.Errorf("FUSE targeted metadata incomplete for file %d", event.FileID)
	}
	parent, found, err := core.FindCloudIndexEntryByID(v.paths, v.Config.PanPath, e.ParentID)
	if err != nil {
		return err
	}
	if !found || !parent.IsDir {
		return fmt.Errorf("FUSE targeted metadata parent missing for file %d", event.FileID)
	}
	e.Path = joinCloudPath(parent.Path, e.Name)
	if e.UpdateTime <= 0 {
		e.UpdateTime = time.Now().Unix()
	}
	prefix := e.Path
	if oldOK {
		prefix = old.Path
	}
	return v.reconcileLocal(prefix, []core.CloudIndexEntry{cloudIndexEntryFromP115(e)})
}
