package service

import (
	"fmt"
	"path"
	"strings"

	"flowpan/app/core"
)

// Caller holds syncMu. Walk only the affected branch through the existing
// parent/name index; neither unrelated inodes nor the full SQL index are read.
func (v *FuseVolume) localSubtreeLocked(prefix string) []core.CloudIndexEntry {
	e := v.root
	if !fusePathWithin(e.Path, prefix) {
		return nil
	}
	if prefix != e.Path {
		for _, name := range strings.Split(strings.TrimPrefix(strings.TrimPrefix(prefix, e.Path), "/"), "/") {
			var ok bool
			e, ok = v.children[e.ID][name]
			if !ok {
				return nil
			}
		}
	}
	var out []core.CloudIndexEntry
	var walk func(core.CloudIndexEntry)
	walk = func(e core.CloudIndexEntry) {
		out = append(out, e)
		for _, child := range v.children[e.ID] {
			walk(child)
		}
	}
	walk(e)
	return out
}

func (v *FuseVolume) reconcileLocal(prefix string, next []core.CloudIndexEntry) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	removed := map[int64]core.CloudIndexEntry{}
	for _, e := range v.localSubtreeLocked(prefix) {
		removed[e.ID] = e
	}
	incoming := map[int64]core.CloudIndexEntry{}
	paths := map[string]int64{}
	for _, e := range next {
		if !fusePathWithin(v.Config.PanPath, e.Path) || (e.Path != v.Config.PanPath && (!validFuseName(e.Name) || path.Base(e.Path) != e.Name)) {
			return fmt.Errorf("invalid FUSE delta path for id=%d", e.ID)
		}
		if _, ok := incoming[e.ID]; ok {
			return fmt.Errorf("duplicate FUSE delta id=%d", e.ID)
		}
		if _, ok := paths[e.Path]; ok {
			return fmt.Errorf("duplicate FUSE delta path=%s", e.Path)
		}
		incoming[e.ID], paths[e.Path] = e, e.ID
		if old, ok := v.entries[e.ID]; ok {
			removed[e.ID] = old
		}
	}
	for _, e := range next {
		if e.Path == v.Config.PanPath {
			continue
		}
		p, ok := incoming[e.ParentID]
		if !ok {
			p, ok = v.entries[e.ParentID]
			if _, gone := removed[e.ParentID]; gone {
				ok = false
			}
		}
		if !ok || !p.IsDir || path.Dir(e.Path) != p.Path {
			return fmt.Errorf("invalid FUSE delta parent for id=%d", e.ID)
		}
		if conflict, ok := v.children[e.ParentID][e.Name]; ok && conflict.ID != e.ID {
			if _, gone := removed[conflict.ID]; !gone {
				return fmt.Errorf("FUSE delta name conflict for id=%d", e.ID)
			}
		}
	}
	if err := core.ReconcileCloudIndexSubtree(v.paths, v.Config.PanPath, prefix, next); err != nil {
		return err
	}
	for id, old := range removed {
		if _, keep := incoming[id]; !keep {
			v.removeLocalEntryLocked(old)
		}
	}
	for _, e := range next {
		v.setLocalEntryLocked(e)
		if e.Path == v.Config.PanPath {
			v.root = e
		}
	}
	v.deltaEntries += uint64(len(removed) + len(next))
	return nil
}
