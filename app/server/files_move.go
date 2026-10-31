package server

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"flowpan/app/service"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Move reuses copy workers. Only an independently verified destination permits
// source removal; ambiguous/interrupted removal is never automatically replayed.
type fileMoveEntry struct {
	Path string `json:"path"`
	ID   string `json:"id"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
	SHA1 string `json:"sha1"`
}
type fileMoveAccount interface {
	Current() bool
	List(context.Context, int64, int, int, string, bool, string) (service.MP115StoragePageResult, error)
	Action(context.Context, string, []int64, int64, string) error
}

func listMoveDir(ctx context.Context, a fileMoveAccount, parent int64) ([]service.MP115ItemResult, error) {
	var out []service.MP115ItemResult
	for off := 0; ; {
		if !a.Current() {
			return nil, errors.New("账号已变化，来源保留")
		}
		p, e := a.List(ctx, parent, off, 200, "file_name", true, "")
		if e != nil {
			return nil, e
		}
		out = append(out, p.Items...)
		off += len(p.Items)
		if len(out) > 10000 {
			return nil, errors.New("移动核验最多 10000 项")
		}
		if off >= p.Total {
			return out, nil
		}
		if len(p.Items) == 0 {
			return nil, errors.New("移动核验目录分页不完整")
		}
	}
}
func moveSnapshot(ctx context.Context, a fileMoveAccount, parent int64, ids, names []string) ([]fileMoveEntry, error) {
	var result []fileMoveEntry
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	for _, name := range names {
		wanted[name] = true
	}
	selected := map[string]bool{}
	for key := range wanted {
		selected[key] = true
	}
	var walk func(int64, string, int, bool) error
	walk = func(cid int64, prefix string, depth int, top bool) error {
		if depth > 32 {
			return errors.New("移动核验层级超过 32 层")
		}
		items, e := listMoveDir(ctx, a, cid)
		if e != nil {
			return e
		}
		seen := map[string]bool{}
		for _, it := range items {
			key := it.FileIDText
			if len(names) > 0 {
				key = it.Name
			}
			if top && !selected[key] {
				continue
			}
			if !service.ValidFileBrowserName(it.Name) || seen[it.Name] {
				return errors.New("移动核验名称重复或错误")
			}
			seen[it.Name] = true
			if top {
				delete(wanted, key)
			}
			path := prefix + it.Name
			entry := fileMoveEntry{Path: path, ID: it.FileIDText, Dir: it.Type == "dir", Size: it.Size, SHA1: strings.ToUpper(it.SHA1)}
			if entry.Dir {
				entry.Size = 0
				entry.SHA1 = ""
			} else if decoded, err := hex.DecodeString(entry.SHA1); err != nil || len(decoded) != 20 {
				return errors.New("文件 SHA1 不完整，来源保留")
			}
			result = append(result, entry)
			if len(result) > 10000 {
				return errors.New("移动核验最多 10000 项")
			}
			if entry.Dir {
				id, e := fileID(it.FileIDText, false)
				if e != nil {
					return e
				}
				if e = walk(id, path+"/", depth+1, false); e != nil {
					return e
				}
			}
		}
		return nil
	}
	if e := walk(parent, "", 0, true); e != nil {
		return nil, e
	}
	if len(wanted) > 0 {
		return nil, errors.New("移动核验项目缺失，来源保留")
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, nil
}
func sameMoveSnapshot(a, b []fileMoveEntry, identity bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Path != b[i].Path || a[i].Dir != b[i].Dir || a[i].Size != b[i].Size || !strings.EqualFold(a[i].SHA1, b[i].SHA1) || (identity && a[i].ID != b[i].ID) {
			return false
		}
	}
	return true
}
func topMoveNames(entries []fileMoveEntry) []string {
	var out []string
	for _, en := range entries {
		if !strings.Contains(en.Path, "/") {
			out = append(out, en.Path)
		}
	}
	return out
}
func prepareCloudMove(ctx context.Context, t *fileCopyTask, a, b fileCopier) error {
	src, ok := a.(fileMoveAccount)
	if !ok {
		return errors.New("来源移动核验未就绪")
	}
	dst, ok := b.(fileMoveAccount)
	if !ok {
		return errors.New("目标移动核验未就绪")
	}
	parent, e := fileID(t.Source, true)
	if e != nil {
		return e
	}
	t.Manifest, e = moveSnapshot(ctx, src, parent, t.IDs, nil)
	if e != nil {
		return e
	}
	target, e := fileID(t.Parent, true)
	if e != nil {
		return e
	}
	existing, e := listMoveDir(ctx, dst, target)
	if e != nil {
		return e
	}
	names := topMoveNames(t.Manifest)
	for _, it := range existing {
		for _, name := range names {
			if it.Name == name {
				return errors.New("目标已存在同名项目，未执行跨盘移动")
			}
		}
	}
	return nil
}
func (s *server) finishCloudMove(ctx context.Context, t *fileCopyTask, a, b fileCopier) error {
	src, ok := a.(fileMoveAccount)
	if !ok {
		return errors.New("来源移动核验未就绪")
	}
	dst, ok := b.(fileMoveAccount)
	if !ok {
		return errors.New("目标移动核验未就绪")
	}
	t.Phase = "verifying"
	if e := s.saveFileTask(*t); e != nil {
		return e
	}
	if len(t.Manifest) == 0 {
		return errors.New("移动核验基线缺失，来源保留")
	}
	sp, _ := fileID(t.Source, true)
	tp, _ := fileID(t.Parent, true)
	fresh, e := moveSnapshot(ctx, src, sp, t.IDs, nil)
	if e != nil {
		return e
	}
	if !sameMoveSnapshot(t.Manifest, fresh, true) {
		return errors.New("来源已变化，复制保留，未移除来源")
	}
	target, e := moveSnapshot(ctx, dst, tp, nil, topMoveNames(t.Manifest))
	if e != nil {
		return e
	}
	if !sameMoveSnapshot(t.Manifest, target, false) {
		return errors.New("目标内容核验未通过，来源保留")
	}
	if !src.Current() || !dst.Current() {
		return errors.New("账号已变化，来源保留")
	}
	t.Phase = "removing-source"
	if e = s.saveFileTask(*t); e != nil {
		return e
	}
	var ids []int64
	for _, id := range t.IDs {
		n, e := fileID(id, false)
		if e != nil {
			return e
		}
		ids = append(ids, n)
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	return src.Action(ctx, "delete", ids, 0, "")
}
func localMoveHash(ctx context.Context, path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha1.New()
	buf := make([]byte, 256<<10)
	for {
		if e = ctx.Err(); e != nil {
			return "", e
		}
		n, re := f.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return "", re
		}
	}
	return strings.ToUpper(hex.EncodeToString(h.Sum(nil))), nil
}
func prepareLocalMove(ctx context.Context, t *fileLocalTask) error {
	for i := range t.Entries {
		en := &t.Entries[i]
		if en.Dir {
			continue
		}
		if t.Direction == "to-cloud" {
			p, e := fileLocalPath(t.Root, en.Relative)
			if e != nil {
				return e
			}
			en.SHA1, e = localMoveHash(ctx, p)
			if e != nil {
				return e
			}
		} else if decoded, err := hex.DecodeString(en.SHA1); err != nil || len(decoded) != 20 {
			return errors.New("文件 SHA1 不完整，来源保留")
		}
	}
	return nil
}
func verifyLocalMoveSource(ctx context.Context, t fileLocalTask) error {
	fresh := fileLocalTask{Root: t.Root, Paths: t.Paths}
	if e := planLocalUpload(ctx, &fresh); e != nil {
		return e
	}
	if len(fresh.Entries) != len(t.Entries) {
		return errors.New("来源目录已变化，来源保留")
	}
	for i, en := range t.Entries {
		other := fresh.Entries[i]
		if en.Relative != other.Relative || en.Dir != other.Dir || en.Modified != other.Modified || (!en.Dir && en.Size != other.Size) {
			return errors.New("来源已变化，来源保留")
		}
		if !en.Dir && en.SHA1 != "" {
			p, e := fileLocalPath(t.Root, en.Relative)
			if e != nil {
				return e
			}
			sum, e := localMoveHash(ctx, p)
			if e != nil {
				return e
			}
			if !strings.EqualFold(sum, en.SHA1) {
				return errors.New("来源内容已变化，来源保留")
			}
		}
	}
	return nil
}
func recycleLocalMove(t fileLocalTask) error {
	for _, name := range t.Paths {
		if name == ".flowpan-trash" {
			return errors.New("来源回收目录不参与移动")
		}
	}
	if !validFileTaskID(t.ID) {
		return errors.New("移动任务 ID 错误")
	}
	if e := validateLocalSelection(t.Root, t.Paths); e != nil {
		return e
	}
	trash, e := fileLocalPath(t.Root, ".flowpan-trash")
	if e != nil {
		return e
	}
	if e = os.MkdirAll(trash, 0700); e != nil {
		return e
	}
	dest, e := fileLocalPath(t.Root, ".flowpan-trash/"+t.ID)
	if e != nil {
		return e
	}
	if e = os.Mkdir(dest, 0700); e != nil {
		return e
	}
	for _, name := range t.Paths {
		src, e := fileLocalPath(t.Root, name)
		if e != nil {
			return e
		}
		if e = os.Rename(src, filepath.Join(dest, name)); e != nil {
			return e
		}
	}
	return nil
}
func (s *server) finishLocalMove(ctx context.Context, t *fileLocalTask, a localTransferAccount) error {
	cloud, ok := a.(fileMoveAccount)
	if !ok {
		return errors.New("移动核验未就绪，来源保留")
	}
	t.Phase = "verifying"
	if e := s.saveLocalTask(*t); e != nil {
		return e
	}
	if t.Direction == "to-cloud" {
		if e := verifyLocalMoveSource(ctx, *t); e != nil {
			return e
		}
		parent, _ := fileID(t.Parent, true)
		wanted := make([]fileMoveEntry, 0, len(t.Entries))
		for _, en := range t.Entries {
			size := en.Size
			if en.Dir {
				size = 0
			}
			wanted = append(wanted, fileMoveEntry{Path: en.Relative, Dir: en.Dir, Size: size, SHA1: en.SHA1})
		}
		sort.Slice(wanted, func(i, j int) bool { return wanted[i].Path < wanted[j].Path })
		target, e := moveSnapshot(ctx, cloud, parent, nil, t.Paths)
		if e != nil {
			return e
		}
		if !sameMoveSnapshot(wanted, target, false) {
			return errors.New("目标内容核验未通过，来源保留")
		}
	} else {
		fresh := fileLocalTask{Root: t.Root, Parent: t.Parent, IDs: t.IDs}
		if e := planCloudDownload(ctx, &fresh, a); e != nil {
			return e
		}
		if len(fresh.Entries) != len(t.Entries) {
			return errors.New("云盘来源已变化，来源保留")
		}
		for i, en := range t.Entries {
			other := fresh.Entries[i]
			if en.Relative != other.Relative || en.ID != other.ID || en.Size != other.Size || !strings.EqualFold(en.SHA1, other.SHA1) {
				return errors.New("云盘来源已变化，来源保留")
			}
			if !en.Dir {
				p, e := fileLocalPath(t.Root, en.Relative)
				if e != nil {
					return e
				}
				sum, e := localMoveHash(ctx, p)
				if e != nil {
					return e
				}
				if !strings.EqualFold(sum, en.SHA1) {
					return errors.New("本机目标内容核验未通过，云盘来源保留")
				}
			}
		}
	}
	if !cloud.Current() {
		return errors.New("账号已变化，来源保留")
	}
	t.Phase = "removing-source"
	if e := s.saveLocalTask(*t); e != nil {
		return e
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	if t.Direction == "to-cloud" {
		return recycleLocalMove(*t)
	}
	var ids []int64
	for _, id := range t.IDs {
		n, e := fileID(id, false)
		if e != nil {
			return e
		}
		ids = append(ids, n)
	}
	return cloud.Action(ctx, "delete", ids, 0, "")
}
