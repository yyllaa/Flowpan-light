package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowpan/app/service"
)

type fileBrowserState struct {
	mu             sync.Mutex
	cache          *dirCache[service.MP115StoragePageResult]
	scope          string
	revision       uint64
	generation     uint64
	epochs         map[string]uint64
	searchRevision uint64
	writeMu        sync.Mutex
	uploadMu       sync.Mutex
	taskMu         sync.Mutex
	workerOnce     sync.Once
	taskWake       chan struct{}
}

func fileID(text string, root bool) (int64, error) {
	if text == "" || strings.Trim(text, "0123456789") != "" {
		return 0, errors.New("文件 ID 格式错误")
	}
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil || id < 0 || (!root && id == 0) || strconv.FormatInt(id, 10) != text {
		return 0, errors.New("文件 ID 格式错误")
	}
	return id, nil
}

func cloneFilesPage(p service.MP115StoragePageResult) service.MP115StoragePageResult {
	p.Items = append([]service.MP115ItemResult{}, p.Items...)
	return p
}

func (b *fileBrowserState) page(ctx context.Context, scope string, revision uint64, cid string, refresh bool, key string, fetch func(context.Context) (service.MP115StoragePageResult, error)) (service.MP115StoragePageResult, error) {
	b.mu.Lock()
	if b.cache == nil {
		b.cache = newDirCache[service.MP115StoragePageResult]()
	}
	if b.scope != scope || b.revision != revision {
		b.scope, b.revision = scope, revision
		b.generation++
		b.cache.clear()
		b.epochs = map[string]uint64{}
	}
	cache := b.cache
	cache.mu.Lock()
	// Bound retained pages, including search results; this only drops local data.
	if len(cache.items) >= 128 {
		cache.items = map[string]dirCacheEntry[service.MP115StoragePageResult]{}
	}
	cache.mu.Unlock()
	if b.epochs == nil {
		b.epochs = map[string]uint64{}
	}
	if _, ok := b.epochs[cid]; !ok {
		b.epochs[cid] = 0
	}
	if len(b.epochs) > 256 {
		b.generation++
		b.epochs = map[string]uint64{}
		cache.clear()
	}
	searchRev := uint64(0)
	if strings.HasPrefix(key, "search:") {
		searchRev = b.searchRevision
	}
	key = fmt.Sprintf("%d|%s|%d|%d|%s", b.generation, cid, b.epochs[cid], searchRev, key)
	b.mu.Unlock()
	return cache.load(ctx, key, refresh, 30*time.Second, cloneFilesPage, fetch)
}

// Remove affected directory pages and search pages. A new generation prevents
// an older in-flight response becoming visible after a successful mutation.
func (b *fileBrowserState) invalidate(dirs ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.epochs == nil {
		b.epochs = map[string]uint64{}
	}
	affected := map[string]bool{}
	for _, dir := range dirs {
		b.epochs[dir]++
		affected[dir] = true
	}
	b.searchRevision++
	if b.cache != nil {
		b.cache.mu.Lock()
		for key := range b.cache.items {
			parts := strings.SplitN(key, "|", 5)
			if len(parts) == 5 && (affected[parts[1]] || strings.HasPrefix(parts[4], "search:")) {
				delete(b.cache.items, key)
			}
		}
		b.cache.mu.Unlock()
	}
}

// Search can return descendants. Discover their cached parents locally rather
// than treating the search root as the item's parent or querying file details.
func (b *fileBrowserState) affectedParents(ids []int64) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cache == nil {
		return nil
	}
	b.cache.mu.Lock()
	defer b.cache.mu.Unlock()
	selected := map[int64]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	dirs := map[string]bool{}
	for _, page := range b.cache.items {
		for _, item := range page.data.Items {
			if selected[item.FileID] {
				dirs[strconv.FormatInt(item.ParentID, 10)] = true
			}
		}
	}
	result := make([]string, 0, len(dirs))
	for dir := range dirs {
		result = append(result, dir)
	}
	return result
}

func (s *server) handleFilesList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	q := r.URL.Query()
	cid, err := fileID(q.Get("cid"), true)
	offset, e1 := strconv.Atoi(q.Get("offset"))
	limit, e2 := strconv.Atoi(q.Get("limit"))
	order := q.Get("order")
	keyword := strings.TrimSpace(q.Get("q"))
	if err != nil || e1 != nil || e2 != nil || offset < 0 || offset > 10000000 || limit < 1 || limit > 100 || len(keyword) > 200 {
		writeAPIBadRequest(w, "列表参数错误")
		return
	}
	if order != "file_name" && order != "file_size" && order != "user_utime" {
		writeAPIBadRequest(w, "排序参数错误")
		return
	}
	f, err := s.flowpanService()
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	account, err := f.FileAccount(q.Get("account"))
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	if q.Get("scope") != "" && q.Get("scope") != account.Scope {
		writeAPIBadRequest(w, "账号已变化，请重新进入文件浏览")
		return
	}
	asc := q.Get("asc") != "false"
	prefix := "list:"
	if keyword != "" {
		prefix = "search:"
	}
	scope := account.Scope
	page, err := s.files.page(r.Context(), scope, f.FileBrowserRevision(), q.Get("cid"), q.Get("refresh") == "1", prefix+fmt.Sprintf("%d:%d:%s:%t:%s", offset, limit, order, asc, keyword), func(ctx context.Context) (service.MP115StoragePageResult, error) {
		return account.List(ctx, cid, offset, limit, order, asc, keyword)
	})
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	if !account.Current() {
		writeAPIBadRequest(w, "账号已变化，请重新进入文件浏览")
		return
	}
	writeAPIOK(w, struct {
		service.MP115StoragePageResult
		Scope string `json:"scope"`
	}{page, scope})
}

type fileActionRequest struct {
	Account string   `json:"account"`
	Scope   string   `json:"scope"`
	Action  string   `json:"action"`
	IDs     []string `json:"ids"`
	Parent  string   `json:"parent"`
	Source  string   `json:"source"`
	Name    string   `json:"name"`
}

func (in fileActionRequest) validate() ([]int64, int64, error) {
	parent, err := fileID(in.Parent, true)
	if err != nil {
		return nil, 0, err
	}
	if _, err = fileID(in.Source, true); err != nil {
		return nil, 0, err
	}
	if len(in.IDs) > 100 {
		return nil, 0, errors.New("一次最多操作 100 项")
	}
	ids := make([]int64, 0, len(in.IDs))
	seen := map[int64]bool{}
	for _, text := range in.IDs {
		id, e := fileID(text, false)
		if e != nil {
			return nil, 0, e
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	switch in.Action {
	case "mkdir":
		if len(ids) != 0 || !service.ValidFileBrowserName(in.Name) {
			err = errors.New("文件夹名称错误")
		}
	case "rename":
		if len(ids) != 1 || !service.ValidFileBrowserName(in.Name) {
			err = errors.New("请选择一个项目并填写有效名称")
		}
	case "copy", "move":
		if len(ids) == 0 || seen[parent] || in.Parent == in.Source {
			err = errors.New("请选择不同的目标目录")
		}
	case "delete":
		if len(ids) == 0 {
			err = errors.New("请选择要删除的项目")
		}
	default:
		err = errors.New("未知文件操作")
	}
	return ids, parent, err
}

func (s *server) handleFilesAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in fileActionRequest
	if !decodeRequestJSON(w, r, &in) {
		return
	}
	ids, parent, err := in.validate()
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	s.files.writeMu.Lock()
	defer s.files.writeMu.Unlock()
	f, err := s.flowpanService()
	var account *service.FileAccount
	if err == nil {
		account, err = f.FileAccount(in.Account)
	}
	if err == nil && (in.Scope == "" || in.Scope != account.Scope) {
		writeAPIBadRequest(w, "账号已变化，请重新进入文件浏览")
		return
	}
	parents := append(s.files.affectedParents(ids), in.Source, in.Parent)
	if err == nil {
		err = account.Action(r.Context(), in.Action, ids, parent, in.Name)
	}
	// Also expire on ambiguous transport failure: never retry writes automatically.
	s.files.invalidate(parents...)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{"completed": true})
}

func (s *server) handleFilesDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	pick := r.URL.Query().Get("pickcode")
	if len(pick) < 5 || len(pick) > 64 || strings.Trim(pick, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") != "" {
		writeAPIBadRequest(w, "提取码格式错误")
		return
	}
	f, err := s.flowpanService()
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	account, err := f.FileAccount(r.URL.Query().Get("account"))
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	if r.URL.Query().Get("scope") != account.Scope {
		writeAPIBadRequest(w, "账号已变化，请刷新文件列表")
		return
	}
	result, err := account.Download(r.Context(), pick, r.UserAgent())
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, result.URL, http.StatusFound)
}

func (s *server) handleFilesAccounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	f, e := s.flowpanService()
	if e != nil {
		writeAPIBadRequestErr(w, e)
		return
	}
	writeAPIOK(w, f.FileAccounts())
}
