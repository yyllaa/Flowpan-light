package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"flowpan/app/p115"
	"flowpan/app/service"
)

type fileCopyTask struct {
	Action      string          `json:"action,omitempty"`
	Source      string          `json:"source,omitempty"`
	Manifest    []fileMoveEntry `json:"manifest,omitempty"`
	ID          string          `json:"id"`
	Account     string          `json:"account"`
	Scope       string          `json:"scope"`
	Target      string          `json:"target"`
	TargetScope string          `json:"target_scope"`
	Parent      string          `json:"parent"`
	IDs         []string        `json:"ids"`
	Name        string          `json:"name"`
	Phase       string          `json:"phase"`
	Error       string          `json:"error,omitempty"`
	Created     int64           `json:"created"`
	// Only the private task file contains the temporary share credentials.
	Share p115.ShareInfo `json:"share"`
}

func (s *server) fileTaskDir() string { return filepath.Join(s.paths.ConfigDir, "files", "copies") }
func validFileTaskID(id string) bool {
	return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == ""
}
func (s *server) saveFileTask(t fileCopyTask) error {
	if !validFileTaskID(t.ID) {
		return errors.New("任务 ID 错误")
	}
	if e := os.MkdirAll(s.fileTaskDir(), 0700); e != nil {
		return e
	}
	b, e := json.Marshal(t)
	if e != nil {
		return e
	}
	p := filepath.Join(s.fileTaskDir(), t.ID+".json")
	if e = os.WriteFile(p+".tmp", b, 0600); e != nil {
		return e
	}
	return os.Rename(p+".tmp", p)
}
func (s *server) readFileTasks() []fileCopyTask {
	entries, _ := os.ReadDir(s.fileTaskDir())
	out := []fileCopyTask{}
	for _, en := range entries {
		if !strings.HasSuffix(en.Name(), ".json") {
			continue
		}
		b, e := os.ReadFile(filepath.Join(s.fileTaskDir(), en.Name()))
		var t fileCopyTask
		if e == nil && json.Unmarshal(b, &t) == nil && validFileTaskID(t.ID) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created < out[j].Created })
	return out
}
func (s *server) handleFilesCopies(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
		return
	}
	f, e := s.flowpanService()
	if e != nil {
		writeAPIBadRequestErr(w, e)
		return
	}
	s.files.taskMu.Lock()
	defer s.files.taskMu.Unlock()
	tasks := s.readFileTasks()
	if r.Method == http.MethodGet {
		out := []map[string]any{}
		for i := len(tasks) - 1; i >= 0; i-- {
			t := tasks[i]
			a, ae := f.FileAccount(t.Account)
			b, be := f.FileAccount(t.Target)
			if ae == nil && be == nil && a.Scope == t.Scope && b.Scope == t.TargetScope {
				out = append(out, map[string]any{"id": t.ID, "name": t.Name, "phase": t.Phase, "error": t.Error, "account": a.Name, "target": b.Name, "action": t.Action, "count": len(t.IDs)})
			}
		}
		writeAPIOK(w, out)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in fileCopyTask
	if !decodeRequestJSON(w, r, &in) {
		return
	}
	if (in.Action != "" && in.Action != "copy" && in.Action != "move") || !validFileTaskID(in.ID) || len(in.IDs) == 0 || len(in.IDs) > 100 || len(in.Name) > 255 {
		writeAPIBadRequest(w, "复制任务参数错误")
		return
	}
	for _, id := range in.IDs {
		if _, e = fileID(id, false); e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
	}
	if _, e = fileID(in.Parent, true); e != nil {
		writeAPIBadRequestErr(w, e)
		return
	}
	if in.Action == "move" {
		if _, e = fileID(in.Source, true); e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
	}
	a, ae := f.FileAccount(in.Account)
	b, be := f.FileAccount(in.Target)
	if ae != nil || be != nil || a.ID == b.ID || a.Scope != in.Scope || b.Scope != in.TargetScope {
		writeAPIBadRequest(w, "复制账号已变化，请重新选择")
		return
	}
	for _, t := range tasks {
		if t.ID == in.ID {
			if t.Action != in.Action || t.Source != in.Source || t.Account != a.ID || t.Target != b.ID || t.Scope != in.Scope || t.TargetScope != in.TargetScope || t.Parent != in.Parent || strings.Join(t.IDs, ",") != strings.Join(in.IDs, ",") {
				writeAPIBadRequest(w, "任务 ID 已使用")
				return
			}
			writeAPIOK(w, map[string]any{"id": t.ID, "phase": t.Phase})
			return
		}
	}
	if len(tasks) >= 200 {
		writeAPIBadRequest(w, "复制任务记录已满")
		return
	}
	t := fileCopyTask{Action: in.Action, Source: in.Source, ID: in.ID, Account: a.ID, Scope: a.Scope, Target: b.ID, TargetScope: b.Scope, Parent: in.Parent, IDs: in.IDs, Name: in.Name, Phase: "queued", Created: time.Now().UnixNano()}
	if e = s.saveFileTask(t); e != nil {
		writeAPIBadRequestErr(w, e)
		return
	}
	s.wakeFileTasks()
	writeAPIOK(w, map[string]any{"id": t.ID, "phase": t.Phase})
}

func (s *server) wakeFileTasks() {
	s.files.workerOnce.Do(func() {
		s.files.taskWake = make(chan struct{}, 1)
		s.runtime.goRun(func(ctx context.Context) {
			s.recoverFileTasks()
			s.drainFileTasks(ctx)
			for {
				select {
				case <-ctx.Done():
					return
				case <-s.files.taskWake:
					s.drainFileTasks(ctx)
				}
			}
		})
	})
	select {
	case s.files.taskWake <- struct{}{}:
	default:
	}
}
func (s *server) recoverFileTasks() {
	s.files.taskMu.Lock()
	defer s.files.taskMu.Unlock()
	for _, t := range s.readLocalTasks() {
		if t.Phase == "pending" || t.Phase == "planning" || t.Phase == "verifying" || t.Phase == "removing-source" {
			t.Phase = "check"
			t.Error = "服务中断，请核验目标目录；未自动重放复制"
			_ = s.saveLocalTask(t)
		}
	}
	for _, t := range s.readFileTasks() {
		if t.Phase == "sharing" || t.Phase == "receiving" || t.Phase == "verifying" || t.Phase == "removing-source" {
			t.Phase = "check"
			t.Error = "上次执行中断，请核验目标目录；未自动重放复制"
			_ = s.saveFileTask(t)
		}
	}
	entries, _ := os.ReadDir(s.fileUploadDir())
	for _, en := range entries {
		if !strings.HasSuffix(en.Name(), ".json") {
			continue
		}
		p := filepath.Join(s.fileUploadDir(), strings.TrimSuffix(en.Name(), ".json"))
		rec, e := readFileUpload(p)
		if e == nil && rec.Phase == "pending" {
			rec.Phase = "failed"
			rec.Error = "服务中断，暂存已保留，请核验后重试"
			_ = saveFileUpload(p, rec)
		}
	}
}
func (s *server) drainFileTasks(ctx context.Context) {
	entries, _ := os.ReadDir(s.fileUploadDir())
	for _, en := range entries {
		if ctx.Err() != nil {
			return
		}
		if !strings.HasSuffix(en.Name(), ".json") {
			continue
		}
		p := filepath.Join(s.fileUploadDir(), strings.TrimSuffix(en.Name(), ".json"))
		rec, e := readFileUpload(p)
		if e == nil && rec.Phase == "queued" {
			run, cancel := context.WithTimeout(ctx, 2*time.Hour)
			s.runFileUpload(run, p, rec)
			cancel()
		}
	}
	for _, t := range s.readFileTasks() {
		if ctx.Err() != nil {
			return
		}
		if t.Phase == "queued" || t.Phase == "shared" || t.Phase == "cleanup" {
			run, cancel := context.WithTimeout(ctx, 30*time.Minute)
			s.runFileCopy(run, t)
			cancel()
		}
	}
	for _, t := range s.readLocalTasks() {
		if ctx.Err() != nil {
			return
		}
		if t.Phase == "queued" {
			run, cancel := context.WithTimeout(ctx, 24*time.Hour)
			s.runLocalTask(run, t)
			cancel()
		}
	}

}
func (s *server) runFileCopy(ctx context.Context, t fileCopyTask) {
	f, e := s.flowpanService()
	if e != nil {
		return
	}
	a, ae := f.FileAccount(t.Account)
	b, be := f.FileAccount(t.Target)
	if ae != nil || be != nil || a.Scope != t.Scope || b.Scope != t.TargetScope {
		t.Phase = "failed"
		t.Error = "账号已变化，任务已停止"
		_ = s.saveFileTask(t)
		return
	}
	s.executeFileCopy(ctx, t, a, b)
}

type fileCopier interface {
	CreateCopyShare(context.Context, []int64) (p115.ShareInfo, error)
	ReceiveCopyShare(context.Context, p115.ShareInfo, int64) error
	CloseCopyShare(context.Context, p115.ShareInfo) error
}

func (s *server) executeFileCopy(ctx context.Context, t fileCopyTask, a, b fileCopier) {
	var e error
	if t.Phase == "queued" {
		if t.Action == "move" {
			if e = prepareCloudMove(ctx, &t, a, b); e != nil {
				t.Phase = "failed"
				t.Error = fileTransferError(e)
				_ = s.saveFileTask(t)
				return
			}
		}
		t.Phase = "sharing"
		if s.saveFileTask(t) != nil {
			return
		}
		ids := []int64{}
		for _, id := range t.IDs {
			n, _ := fileID(id, false)
			ids = append(ids, n)
		}
		t.Share, e = a.CreateCopyShare(ctx, ids)
		if e != nil {
			t.Phase = "check"
			t.Error = "创建复制分享未完成，请核验分享记录"
			_ = s.saveFileTask(t)
			return
		}
		t.Phase = "shared"
		if s.saveFileTask(t) != nil {
			return
		}
	}
	if t.Phase == "shared" {
		t.Phase = "receiving"
		if s.saveFileTask(t) != nil {
			return
		}
		parent, _ := fileID(t.Parent, true)
		e = b.ReceiveCopyShare(ctx, t.Share, parent)
		s.files.invalidate(t.Parent)
		if e != nil {
			t.Phase = "check"
			t.Error = "复制结果未确认，请核验目标目录；未自动重试"
			_ = s.saveFileTask(t)
			clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if a.CloseCopyShare(clean, t.Share) == nil {
				t.Share = p115.ShareInfo{}
				_ = s.saveFileTask(t)
			}
			return
		}
		t.Phase = "cleanup"
		if s.saveFileTask(t) != nil {
			return
		}
	}
	if t.Phase == "cleanup" {
		if e = a.CloseCopyShare(ctx, t.Share); e != nil {
			t.Phase = "cleanup_failed"
			t.Error = "复制已完成，临时分享关闭失败，请到源账号分享管理核验"
		} else {
			t.Share = p115.ShareInfo{}
			if t.Action == "move" {
				if e = s.finishCloudMove(ctx, &t, a, b); e != nil {
					t.Phase = "check"
					t.Error = "目标复制已完成，来源待核验：" + fileTransferError(e)
					_ = s.saveFileTask(t)
					return
				}
				s.files.invalidate(t.Source)
			}
			t.Phase = "complete"
			t.Error = ""
		}
		_ = s.saveFileTask(t)
	}
}

func validUploadRelative(rel string) bool {
	if len(rel) > 2048 || strings.Contains(rel, "\\") || strings.HasPrefix(rel, "/") {
		return false
	}
	parts := strings.Split(rel, "/")
	if len(parts) > 32 {
		return false
	}
	for _, p := range parts {
		if !service.ValidFileBrowserName(p) {
			return false
		}
	}
	return len(parts) > 1
}

// Persist each created directory before starting its files. Ambiguous mkdir is
// not blindly repeated after a restart, avoiding duplicate directory trees.
func (s *server) uploadFolder(ctx context.Context, a *service.FileAccount, rec fileUploadRecord, parent int64) (int64, error) {
	if !validUploadRelative(rec.Relative) || !validFileTaskID(rec.Batch) {
		return 0, errors.New("上传目录路径错误")
	}
	dir := filepath.Join(s.fileUploadDir(), "folders")
	if e := os.MkdirAll(dir, 0700); e != nil {
		return 0, e
	}
	p := filepath.Join(dir, rec.Batch+".json")
	type folders struct {
		Scope  string           `json:"scope"`
		Parent string           `json:"parent"`
		IDs    map[string]int64 `json:"ids"`
	}
	data := folders{Scope: rec.Scope, Parent: rec.Parent, IDs: map[string]int64{}}
	raw, e := os.ReadFile(p)
	if e == nil {
		if e = json.Unmarshal(raw, &data); e != nil {
			return 0, e
		}
	} else if !os.IsNotExist(e) {
		return 0, e
	}
	if data.Scope != rec.Scope || data.Parent != rec.Parent {
		return 0, errors.New("上传目录归属已变化")
	}
	save := func() error {
		b, e := json.Marshal(data)
		if e != nil {
			return e
		}
		if e = os.WriteFile(p+".tmp", b, 0600); e != nil {
			return e
		}
		return os.Rename(p+".tmp", p)
	}
	parts := strings.Split(rec.Relative, "/")
	key := ""
	for _, name := range parts[:len(parts)-1] {
		key += "/" + name
		if id, ok := data.IDs[key]; ok {
			if id <= 0 {
				return 0, errors.New("目录创建结果未确认，请核验后重新选择文件夹")
			}
			parent = id
			continue
		}
		data.IDs[key] = 0
		if e = save(); e != nil {
			return 0, e
		}
		id, err := a.Mkdir(ctx, parent, name)
		if err != nil {
			return 0, errors.New("创建上传目录失败，请核验目标目录")
		}
		data.IDs[key] = id
		if e = save(); e != nil {
			return 0, e
		}
		parent = id
	}
	return parent, nil
}
