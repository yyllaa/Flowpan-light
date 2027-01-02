package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"flowpan/app/pluginapi"
	"flowpan/plugins/storage/wopan/internal/wopan"
)

type objectRef struct {
	ID        string   `json:"i"`
	FID       string   `json:"f,omitempty"`
	Parent    string   `json:"p"`
	Dir       bool     `json:"d,omitempty"`
	Ancestors []string `json:"a,omitempty"`
}

func encodeRef(r objectRef) string {
	// QueryAllFiles returns "0" for directories, whereas CreateDirectory
	// returns only the ID. Both must produce the same opaque reference.
	if r.Dir && r.FID == "" {
		r.FID = "0"
	}
	return marshalRef(r)
}

func marshalRef(r objectRef) string {
	if r.ID == "0" && r.Dir {
		return rootID
	}
	b, _ := json.Marshal(r)
	return "wo1:" + base64.RawURLEncoding.EncodeToString(b)
}
func decodeRef(s string) (objectRef, error) {
	if s == rootID {
		return objectRef{ID: "0", Dir: true}, nil
	}
	if !strings.HasPrefix(s, "wo1:") || len(s) > 16384 {
		return objectRef{}, errors.New("联通云盘文件标识无效")
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, "wo1:"))
	var r objectRef
	if err != nil || json.Unmarshal(b, &r) != nil || r.ID == "" || r.ID == "0" || r.Parent == "" || len(r.ID) > 4096 || len(r.FID) > 4096 || len(r.Ancestors) == 0 || len(r.Ancestors) > 128 || r.Ancestors[0] != "0" || r.Ancestors[len(r.Ancestors)-1] != r.Parent {
		return r, errors.New("联通云盘文件标识无效")
	}
	return r, nil
}

func validObjectID(id string) bool {
	return id != "" && id != "0" && len(id) <= 4096 && strings.TrimSpace(id) == id && !strings.ContainsAny(id, "\x00\r\n")
}

func validDirectoryPath(ref objectRef) bool {
	if len(ref.Ancestors) == 0 || !validObjectID(ref.ID) {
		return false
	}
	seen := map[string]bool{ref.ID: true}
	for _, ancestor := range ref.Ancestors[1:] {
		if !validObjectID(ancestor) || seen[ancestor] {
			return false
		}
		seen[ancestor] = true
	}
	return true
}

// A saved reference describes the path at write time. The host can compare
// its ancestors with an index snapshot without querying the provider.
func directoryChain(id string) ([][]string, error) {
	ref, err := decodeRef(id)
	if err != nil {
		return nil, err
	}
	chain := [][]string{{rootID}}
	if id == rootID {
		return chain, nil
	}
	if !ref.Dir || !validDirectoryPath(ref) || (ref.FID != "" && ref.FID != "0") || marshalRef(ref) != id {
		return nil, errors.New("联通云盘目录标识无效")
	}
	path := append(ref.Ancestors, ref.ID)
	for i := 1; i < len(path); i++ {
		dir := objectRef{ID: path[i], Parent: path[i-1], Dir: true, Ancestors: path[:i]}
		chain = append(chain, []string{encodeRef(dir), marshalRef(dir)})
	}
	return chain, nil
}

func entry(e wopan.Entry, parent objectRef) pluginapi.StorageEntry {
	ancestors := append(append([]string(nil), parent.Ancestors...), parent.ID)
	id := encodeRef(objectRef{ID: e.ID, FID: e.FID, Parent: parent.ID, Dir: e.IsDir, Ancestors: ancestors})
	// Echo an existing caller's legacy parent, including an omitted FID.
	parentID := marshalRef(parent)
	var modified int64
	for _, layout := range []string{time.RFC3339, "20060102150405", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, e.ModTime, time.FixedZone("UTC+8", 8*3600)); err == nil {
			modified = t.Unix()
			break
		}
	}
	if modified == 0 {
		if n, err := strconv.ParseInt(e.ModTime, 10, 64); err == nil {
			if n > 1e12 {
				n /= 1000
			}
			if n > 0 && n < 1e11 {
				modified = n
			}
		}
	}
	result := pluginapi.StorageEntry{ID: id, ParentID: parentID, Name: e.Name, IsDir: e.IsDir, Size: e.Size, Modified: modified, Version: e.FileVersion}
	// A listing is independent of the local digest used to request quick transfer.
	if !e.IsDir && len(e.SHA256) == 64 {
		if _, err := hex.DecodeString(e.SHA256); err == nil {
			result.Hashes = []pluginapi.StorageHash{{Algorithm: "sha256", Value: strings.ToLower(e.SHA256)}}
		}
	}
	return result
}

type cursor struct {
	Parent  string `json:"parent"`
	Offset  int    `json:"offset"`
	Limit   int    `json:"limit"`
	Sort    int    `json:"sort"`
	Keyword string `json:"keyword"`
}

func sortRule(order string, asc bool) int {
	base := 1
	switch order {
	case "size":
		base = 3
	case "mtime", "time", "modified":
		base = 5
	}
	if !asc {
		base++
	}
	return base
}
func (a *adapter) list(ctx context.Context, p pluginapi.StorageParams) (pluginapi.StoragePage, error) {
	parent, err := decodeRef(p.ParentID)
	if err != nil || !parent.Dir {
		return pluginapi.StoragePage{}, errors.New("请选择联通云盘目录")
	}
	size := p.Limit
	if size <= 0 {
		size = 200
	}
	if size > 500 {
		size = 500
	}
	off := p.Offset
	sort := sortRule(p.Order, p.Asc)
	if p.Cursor != "" {
		var c cursor
		b, err := base64.RawURLEncoding.DecodeString(p.Cursor)
		if err != nil || json.Unmarshal(b, &c) != nil || c.Parent != p.ParentID || c.Limit != size || c.Sort != sort || c.Keyword != p.Keyword {
			return pluginapi.StoragePage{}, errors.New("联通云盘分页游标无效")
		}
		off = c.Offset
	}
	if off < 0 || off/size > 1000000 {
		return pluginapi.StoragePage{}, errors.New("联通云盘分页位置无效")
	}
	list, more, err := a.client.ListPage(ctx, parent.ID, off/size, size, sort)
	if err != nil {
		return pluginapi.StoragePage{}, err
	}
	out := pluginapi.StoragePage{Items: []pluginapi.StorageEntry{}, HasMore: more, Offset: off, Limit: size, Total: -1}
	start := off % size
	if start > len(list) {
		start = len(list)
	}
	for _, e := range list[start:] {
		if e.ID == "" || e.Name == "" {
			return out, errors.New("联通云盘目录返回无效文件")
		}
		if p.Keyword != "" && !strings.Contains(strings.ToLower(e.Name), strings.ToLower(p.Keyword)) {
			continue
		}
		out.Items = append(out.Items, entry(e, parent))
	}
	if more {
		b, _ := json.Marshal(cursor{p.ParentID, (off/size + 1) * size, size, sort, p.Keyword})
		out.NextCursor = base64.RawURLEncoding.EncodeToString(b)
	} else {
		out.Total = (off/size)*size + len(list)
	}
	return out, nil
}

var errEntryNotFound = errors.New("联通云盘文件不存在或已移动")

func (a *adapter) find(ctx context.Context, parent string, match func(wopan.Entry) bool) (wopan.Entry, error) {
	return a.findOrdered(ctx, parent, match, 1, false)
}

func (a *adapter) findOrdered(ctx context.Context, parent string, match func(wopan.Entry) bool, sort int, firstPageOnly bool) (wopan.Entry, error) {
	if parent == "" {
		return wopan.Entry{}, errors.New("联通云盘文件缺少父目录")
	}
	for page := 0; page < 1000; page++ {
		items, more, err := a.client.ListPage(ctx, parent, page, 500, sort)
		if err != nil {
			return wopan.Entry{}, err
		}
		for _, e := range items {
			if match(e) {
				return e, nil
			}
		}
		if !more || firstPageOnly {
			return wopan.Entry{}, errEntryNotFound
		}
	}
	return wopan.Entry{}, errors.New("联通云盘目录分页超过上限")
}
func (a *adapter) stat(ctx context.Context, id string) (pluginapi.StorageEntry, error) {
	if id != rootID && a.call.Operation == "stat" {
		ref, err := decodeRef(id)
		if err != nil {
			return pluginapi.StorageEntry{}, err
		}
		if ref.Dir {
			return a.statDirectory(ctx, ref, id)
		}
	}
	page, err := a.statMany(ctx, []string{id})
	if err != nil {
		return pluginapi.StorageEntry{}, err
	}
	return page.Items[0], nil
}

// QueryAllFiles 130004 refers to the directory being listed, not its
// requested child. Walk only the saved ancestor chain until a complete
// listing confirms an absent ID or contradicts the original failure.
func (a *adapter) statDirectory(ctx context.Context, ref objectRef, id string) (pluginapi.StorageEntry, error) {
	if !validDirectoryPath(ref) {
		return pluginapi.StorageEntry{}, &pluginapi.StorageError{Code: "directory_unverified", Message: "联通云盘目录标识无效，目录待核验"}
	}
	var unavailable string
	child := ref.ID
	for i := len(ref.Ancestors) - 1; i >= 0; i-- {
		parent := ref.Ancestors[i]
		item, err := a.directoryChild(ctx, parent, child, unavailable != "")
		if errors.Is(err, errEntryNotFound) {
			return pluginapi.StorageEntry{}, missingDirectory(unavailable)
		}
		if errors.Is(err, wopan.ErrIncompletePage) {
			if unavailable == "" {
				unavailable = "directory_unverified"
			}
			return pluginapi.StorageEntry{}, &pluginapi.StorageError{Code: unavailable, Message: "联通云盘目录返回不完整，目录待核验"}
		}
		if err != nil {
			var apiErr *wopan.APIError
			if !errors.As(err, &apiErr) || apiErr.Code != "130004" {
				return pluginapi.StorageEntry{}, err
			}
			if i == 0 {
				return pluginapi.StorageEntry{}, &pluginapi.StorageError{Code: apiErr.Code, Message: "联通云盘根目录暂不可用，目录待核验"}
			}
			unavailable = apiErr.Code
			child = parent
			continue
		}
		if unavailable != "" {
			return pluginapi.StorageEntry{}, &pluginapi.StorageError{Code: unavailable, Message: "联通云盘上级目录仍列出该目录，目录待核验"}
		}
		return statEntry(item, ref, id), nil
	}
	return pluginapi.StorageEntry{}, errors.New("联通云盘文件标识无效")
}

func missingDirectory(code string) error {
	return &pluginapi.StorageError{Code: code, Status: http.StatusNotFound, Message: "联通云盘目录不存在或已移动"}
}

func (a *adapter) directoryChild(ctx context.Context, parent, child string, childUnavailable bool) (wopan.Entry, error) {
	seen := make(map[string]bool)
	for page := 0; page < 1000; page++ {
		items, more, explicit, err := a.client.ListPageForDirectoryStat(ctx, parent, page, 500, 1)
		if err != nil {
			var apiErr *wopan.APIError
			if page > 0 && errors.As(err, &apiErr) && apiErr.Code == "130004" {
				return wopan.Entry{}, &pluginapi.StorageError{Code: apiErr.Code, Message: "联通云盘分页中断，目录待核验"}
			}
			var status *wopan.HTTPStatusError
			if errors.As(err, &status) && status.StatusCode == http.StatusNotFound {
				return wopan.Entry{}, errors.New("联通云盘目录查询接口返回 HTTP 404")
			}
			return wopan.Entry{}, err
		}
		if len(items) > 500 || len(items) == 0 && (more || page > 0) {
			return wopan.Entry{}, wopan.ErrIncompletePage
		}
		for _, item := range items {
			if !validObjectID(item.ID) || strings.TrimSpace(item.Name) == "" || seen[item.ID] || item.ID == child && !item.IsDir {
				return wopan.Entry{}, wopan.ErrIncompletePage
			}
			if item.ID == child {
				return item, nil
			}
			seen[item.ID] = true
		}
		if !more {
			if !explicit {
				return wopan.Entry{}, a.confirmImplicitEnd(ctx, parent, child, childUnavailable, page, items)
			}
			return wopan.Entry{}, errEntryNotFound
		}
	}
	return wopan.Entry{}, wopan.ErrIncompletePage
}

// An unmarked short page alone cannot establish absence. Require a direct
// 130004 for this directory and a stable, nonempty parent page. While walking
// up the chain the previous lookup already supplied that exact business code.
func (a *adapter) confirmImplicitEnd(ctx context.Context, parent, child string, childUnavailable bool, page int, items []wopan.Entry) error {
	if len(items) == 0 {
		return wopan.ErrIncompletePage
	}
	if !childUnavailable {
		_, _, err := a.client.ListPage(ctx, child, 0, 1, 1)
		if err == nil {
			return wopan.ErrIncompletePage
		}
		var apiErr *wopan.APIError
		if !errors.As(err, &apiErr) || apiErr.Code != "130004" {
			return directoryRecheckError(err)
		}
	}
	again, more, _, err := a.client.ListPageForDirectoryStat(ctx, parent, page, 500, 1)
	if err != nil {
		return directoryRecheckError(err)
	}
	if more || len(again) != len(items) {
		return wopan.ErrIncompletePage
	}
	for i, item := range again {
		if item.ID != items[i].ID || item.IsDir != items[i].IsDir || item.Name != items[i].Name {
			return wopan.ErrIncompletePage
		}
	}
	return missingDirectory("130004")
}

// A failed follow-up must not be taken for a missing ancestor by statDirectory.
func directoryRecheckError(err error) error {
	var status *wopan.HTTPStatusError
	var apiErr *wopan.APIError
	if errors.As(err, &status) && status.StatusCode == http.StatusNotFound ||
		errors.As(err, &apiErr) && apiErr.Code == "130004" {
		return wopan.ErrIncompletePage
	}
	return err
}

const maxStatMany = 100

// Resolve each directory in one pass, stopping once all requested entries are
// present. Positions preserve duplicate opaque IDs and the caller's order.
func (a *adapter) statMany(ctx context.Context, ids []string) (pluginapi.StoragePage, error) {
	if len(ids) == 0 || len(ids) > maxStatMany {
		return pluginapi.StoragePage{}, errors.New("请选择 1 至 100 个联通云盘文件")
	}
	type key struct {
		id  string
		dir bool
	}
	refs := make([]objectRef, len(ids))
	items := make([]pluginapi.StorageEntry, len(ids))
	groups := make(map[string]map[key][]int)
	for i, id := range ids {
		ref, err := decodeRef(id)
		if err != nil {
			return pluginapi.StoragePage{}, err
		}
		if id == rootID {
			items[i] = pluginapi.StorageEntry{ID: rootID, Name: "联通云盘", Path: "/", IsDir: true}
			continue
		}
		refs[i] = ref
		if groups[ref.Parent] == nil {
			groups[ref.Parent] = make(map[key][]int)
		}
		pending := groups[ref.Parent]
		k := key{ref.ID, ref.Dir}
		pending[k] = append(pending[k], i)
	}
	for parent, pending := range groups {
		var stale bool
		_, err := a.find(ctx, parent, func(e wopan.Entry) bool {
			k := key{e.ID, e.IsDir}
			for _, i := range pending[k] {
				// Reads use the FID in the opaque ref. Never pair that
				// content with a different file's listing digest.
				if fid := refs[i].FID; !e.IsDir && fid != "" && e.FID != "" && fid != e.FID {
					stale = true
					return true
				}
				items[i] = statEntry(e, refs[i], ids[i])
			}
			delete(pending, k)
			return len(pending) == 0
		})
		if err != nil {
			return pluginapi.StoragePage{}, err
		}
		if stale {
			return pluginapi.StoragePage{}, errEntryNotFound
		}
	}
	return pluginapi.StoragePage{Items: items, Total: len(items), Limit: len(items)}, nil
}

func statEntry(e wopan.Entry, ref objectRef, id string) pluginapi.StorageEntry {
	parent := objectRef{ID: ref.Parent, FID: "0", Dir: true}
	if len(ref.Ancestors) > 1 {
		parent.Ancestors = append([]string(nil), ref.Ancestors[:len(ref.Ancestors)-1]...)
		parent.Parent = parent.Ancestors[len(parent.Ancestors)-1]
	}
	result := entry(e, parent)
	result.ID = id
	return result
}
