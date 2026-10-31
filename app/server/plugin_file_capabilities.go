package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flowpan/app/core"
	"flowpan/app/pluginapi"
	"flowpan/app/service"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
)

// A plugin can enqueue existing durable copy/upload tasks. Paths and IDs are
// checked against host indexes and explicit grants before any cloud request.
func (s *server) pluginUploadCapability(ctx context.Context, r pluginapi.Request, raw json.RawMessage) (any, error) {
	var input struct {
		Account string `json:"account"`
	}
	if e := json.Unmarshal(raw, &input); e != nil {
		return nil, e
	}
	if input.Account != "local" {
		return nil, fmt.Errorf("上传能力需要本机来源")
	}
	return s.pluginCopyCapability(ctx, r, raw)
}

func (s *server) pluginCopyCapability(ctx context.Context, r pluginapi.Request, raw json.RawMessage) (any, error) {
	var p struct {
		Account    string   `json:"account"`
		Root       string   `json:"root"`
		IDs        []string `json:"ids"`
		Paths      []string `json:"paths"`
		Target     string   `json:"target"`
		TargetRoot string   `json:"target_root"`
		TargetPath string   `json:"target_path"`
		Parent     string   `json:"parent"`
		Name       string   `json:"name"`
	}
	if e := json.Unmarshal(raw, &p); e != nil {
		return nil, e
	}
	if len(p.IDs) > 100 || len(p.Paths) > 100 {
		return nil, fmt.Errorf("复制项目过多")
	}
	if p.Account == "" {
		p.Account = "main"
	}
	if p.Target == "" {
		p.Target = "main"
	}
	// The current shared scan index belongs to main; pool accounts retain their
	// normal UI API until they have an independently scoped persistent index.
	if p.Account != "main" && p.Account != "local" || p.Target != "main" && p.Target != "local" || p.Account == "local" && p.Target == "local" {
		return nil, fmt.Errorf("复制账号未建立宿主索引")
	}
	var sourceParent int64
	if p.Account == "main" {
		if len(p.IDs) == 0 {
			return nil, fmt.Errorf("请选择文件")
		}
		for _, id := range p.IDs {
			n, e := strconv.ParseInt(id, 10, 64)
			if e != nil {
				return nil, e
			}
			entry, found, e := core.FindCloudIndexEntryByID(s.paths, p.Root, n)
			if e != nil {
				return nil, e
			}
			sourceParent = entry.ParentID
			if !found || !scopeAllows(r.Scope, p.Account, entry.Path) {
				return nil, fmt.Errorf("来源文件不在授权索引内")
			}
		}
	} else {
		if len(p.Paths) == 0 {
			return nil, fmt.Errorf("请选择本机文件")
		}
		for _, path := range p.Paths {
			if !localScopeAllows(r.Scope, path) {
				return nil, fmt.Errorf("本机来源目录未授权")
			}
		}
	}
	if p.Target == "main" {
		parent, e := strconv.ParseInt(p.Parent, 10, 64)
		if e != nil {
			return nil, fmt.Errorf("目标目录 ID 无效")
		}
		path := "/"
		if parent != 0 {
			entry, found, e := core.FindCloudIndexEntryByID(s.paths, p.TargetRoot, parent)
			if e != nil {
				return nil, e
			}
			if !found || !entry.IsDir {
				return nil, fmt.Errorf("目标目录不在宿主索引内")
			}
			path = entry.Path
		}
		if !scopeAllows(r.Scope, "main", path) {
			return nil, fmt.Errorf("目标目录未授权")
		}
	} else if !localScopeAllows(r.Scope, p.TargetPath) {
		return nil, fmt.Errorf("本机目标目录未授权")
	}
	sum := sha256.Sum256(append([]byte(r.TaskID+":"), raw...))
	id := hex.EncodeToString(sum[:16])
	f, e := s.flowpanService()
	if e != nil {
		return nil, e
	}
	var input any
	endpoint := "/api/files/action"
	if p.Account == "local" {
		account, e := f.FileAccount(p.Target)
		if e != nil {
			return nil, e
		}
		root := commonLocalRoot(p.Paths)
		relative := make([]string, 0, len(p.Paths))
		for _, path := range p.Paths {
			rel, e := filepath.Rel(root, path)
			if e != nil {
				return nil, e
			}
			relative = append(relative, filepath.ToSlash(rel))
		}
		input = fileLocalTask{ID: id, Account: account.ID, Scope: account.Scope, Direction: "to-cloud", Root: root, Paths: relative, Parent: p.Parent, Name: p.Name}
		endpoint = "/api/files/local-tasks"
	} else if p.Target == "local" {
		account, e := f.FileAccount(p.Account)
		if e != nil {
			return nil, e
		}
		input = fileLocalTask{ID: id, Account: account.ID, Scope: account.Scope, Direction: "to-local", Root: p.TargetPath, Parent: "0", IDs: p.IDs, Name: p.Name}
		endpoint = "/api/files/local-tasks"
	} else {
		account, e := f.FileAccount(p.Account)
		if e != nil {
			return nil, e
		}
		input = fileActionRequest{Account: account.ID, Scope: account.Scope, Parent: p.Parent, Source: strconv.FormatInt(sourceParent, 10), IDs: p.IDs, Name: p.Name, Action: "copy"}
	}
	payload, _ := json.Marshal(input)
	source := httptest.NewRequest("POST", "/", nil).WithContext(ctx)
	code, _, b := s.dispatchPluginRegistryAction(source, service.PluginAction{Method: "POST", Endpoint: endpoint}, payload)
	var response struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data any    `json:"data"`
	}
	if e := json.Unmarshal(b, &response); e != nil {
		return nil, e
	}
	if code >= 400 || response.Code != 200 {
		return nil, fmt.Errorf("%s", response.Msg)
	}
	return map[string]any{"task_id": id, "result": response.Data}, nil
}
func localScopeAllows(scope pluginapi.Scope, p string) bool {
	actual, e := filepath.EvalSymlinks(p)
	if e != nil {
		return false
	}
	for _, root := range scope.Directories {
		resolved, e := filepath.EvalSymlinks(root)
		if e != nil {
			continue
		}
		rel, e := filepath.Rel(resolved, actual)
		if e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && scopeAllows(pluginapi.Scope{Accounts: scope.Accounts, Directories: []string{resolved}}, "local", actual) {
			return true
		}
	}
	return false
}
func commonLocalRoot(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	root := filepath.Dir(paths[0])
	for _, p := range paths[1:] {
		for {
			rel, e := filepath.Rel(root, p)
			if e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				break
			}
			parent := filepath.Dir(root)
			if parent == root {
				return root
			}
			root = parent
		}
	}
	return root
}
