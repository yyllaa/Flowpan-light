package main

import (
	"context"
	"errors"
	"slices"

	"flowpan/app/pluginapi"
	"flowpan/plugins/storage/wopan/internal/wopan"
)

// Validate the whole selection before the first write, including entries that
// may have moved since their opaque references were obtained.
func (a *adapter) mutate(ctx context.Context, op string, p pluginapi.StorageParams) error {
	if len(p.IDs) == 0 || len(p.IDs) > 1000 {
		return errors.New("请选择 1 至 1000 个联通云盘文件")
	}
	refs := make([]objectRef, 0, len(p.IDs))
	selected := make(map[string]objectRef, len(p.IDs))
	for _, id := range p.IDs {
		ref, err := decodeRef(id)
		if err != nil {
			return err
		}
		if ref.ID == "0" {
			return errors.New("根目录不支持删除、移动或复制")
		}
		if previous, ok := selected[ref.ID]; ok {
			if previous.Dir != ref.Dir || !slices.Equal(previous.Ancestors, ref.Ancestors) {
				return errors.New("联通云盘文件位置或类型不一致，请刷新目录")
			}
			continue
		}
		selected[ref.ID] = ref
		refs = append(refs, ref)
	}
	var target objectRef
	if op == "move" || op == "copy" {
		var err error
		target, err = decodeRef(p.ParentID)
		if err != nil || !target.Dir {
			return errors.New("请选择联通云盘目录")
		}
		for _, ref := range refs {
			if !ref.Dir {
				continue
			}
			if target.ID == ref.ID {
				return errors.New("目录不能复制或移动到自身或子目录")
			}
			for _, id := range target.Ancestors {
				if id == ref.ID {
					return errors.New("目录不能复制或移动到自身或子目录")
				}
			}
		}
		if _, err = a.stat(ctx, p.ParentID); err != nil {
			return err
		}
	}
	// Read each parent only once for this operation; do not retain stale listings.
	byParent := make(map[string][]objectRef)
	parents := make([]string, 0)
	// A selected directory owns its descendants. Submit it once, and keep
	// everything outside its subtree out of the legacy recursive fallback.
	seen := map[string]bool{"": true, "0": true}
	for _, ref := range refs {
		if op == "delete" {
			if slices.ContainsFunc(ref.Ancestors, func(id string) bool { return selected[id].Dir }) {
				continue
			}
			for _, id := range ref.Ancestors {
				seen[id] = true
			}
		}
		if byParent[ref.Parent] == nil {
			parents = append(parents, ref.Parent)
		}
		byParent[ref.Parent] = append(byParent[ref.Parent], ref)
	}
	found := make(map[string]wopan.Entry, len(refs))
	for _, parent := range parents {
		remaining := make(map[string]objectRef, len(byParent[parent]))
		for _, ref := range byParent[parent] {
			remaining[ref.ID] = ref
		}
		for page := 0; len(remaining) > 0; page++ {
			if page >= 1000 {
				return errors.New("联通云盘目录分页超过上限")
			}
			items, more, err := a.client.ListPage(ctx, parent, page, 500, 1)
			if err != nil {
				return err
			}
			for _, e := range items {
				if op == "delete" {
					seen[e.ID] = true
				}
				if ref, ok := remaining[e.ID]; ok && e.IsDir == ref.Dir {
					found[e.ID] = e
					delete(remaining, e.ID)
				}
			}
			if len(remaining) > 0 && !more {
				return errors.New("联通云盘文件不存在或已移动")
			}
		}
	}
	if op == "delete" {
		if err := waitWrite(ctx); err != nil {
			return err
		}
		for _, parent := range parents {
			var files, dirs []string
			for _, ref := range byParent[parent] {
				if ref.Dir {
					dirs = append(dirs, ref.ID)
				} else {
					files = append(files, ref.ID)
				}
			}
			if err := a.client.DeleteFrom(ctx, parent, files, dirs, seen); err != nil {
				return err
			}
		}
		return nil
	}
	var files, dirs []string
	version := ""
	for _, ref := range refs {
		current := found[ref.ID]
		if op == "move" && ref.Parent == target.ID {
			continue
		}
		if ref.Dir {
			dirs = append(dirs, ref.ID)
		} else {
			files = append(files, ref.ID)
			version = current.FileVersion
		}
	}
	if len(files)+len(dirs) == 0 {
		return nil
	}
	if err := waitWrite(ctx); err != nil {
		return err
	}
	if op == "move" {
		return a.client.Move(ctx, wopan.SpacePersonal, files, dirs, target.ID, "", "", version)
	}
	return a.client.Copy(ctx, wopan.SpacePersonal, files, dirs, target.ID, "", "")
}
