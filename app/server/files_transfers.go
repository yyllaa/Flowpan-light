package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Transfer history is local metadata. Removing history never removes a source,
// target, retained upload payload or temporary cloud share.
type fileTransferRecord struct {
	kind, id, path, phase string
	upload                *fileUploadRecord
	copy                  *fileCopyTask
	local                 *fileLocalTask
}

func transferAccount(id string) string {
	if id == "" {
		return "main"
	}
	return id
}
func transferTerminal(phase string) bool {
	return phase == "complete" || phase == "failed" || phase == "staged" || phase == "check" || phase == "cleanup_failed" || phase == "receiving_file"
}
func (t fileTransferRecord) retryable() bool {
	if t.upload != nil {
		return t.phase == "failed" || t.phase == "staged"
	}
	if t.copy != nil {
		return t.phase == "failed" || t.phase == "cleanup_failed"
	}
	if t.local != nil && t.phase == "failed" {
		// An interrupted cloud write may already have succeeded; never replay it.
		if t.local.Direction == "to-cloud" {
			for _, entry := range t.local.Entries {
				if entry.Phase == "pending" {
					return false
				}
			}
		}
		return true
	}
	return false
}
func (s *server) fileTransfers(scopes map[string]string) []fileTransferRecord {
	out := []fileTransferRecord{}
	entries, _ := os.ReadDir(s.fileUploadDir())
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		if !strings.HasSuffix(entry.Name(), ".json") || !validFileTaskID(id) {
			continue
		}
		path, _ := s.fileUploadPath(id)
		rec, err := readFileUpload(path)
		if err == nil && rec.ID == id && scopes[transferAccount(rec.Account)] != "" && scopes[transferAccount(rec.Account)] == rec.Scope {
			out = append(out, fileTransferRecord{kind: "upload", id: id, path: path + ".json", phase: rec.Phase, upload: &rec})
		}
	}
	for _, t := range s.readFileTasks() {
		if scopes[transferAccount(t.Account)] != "" && scopes[transferAccount(t.Account)] == t.Scope && scopes[transferAccount(t.Target)] != "" && scopes[transferAccount(t.Target)] == t.TargetScope {
			out = append(out, fileTransferRecord{kind: "copy", id: t.ID, path: filepath.Join(s.fileTaskDir(), t.ID+".json"), phase: t.Phase, copy: &t})
		}
	}
	for _, t := range s.readLocalTasks() {
		if t.Direction == "local-copy" || t.Direction == "local-move" || (scopes[transferAccount(t.Account)] != "" && scopes[transferAccount(t.Account)] == t.Scope) {
			out = append(out, fileTransferRecord{kind: "mapped", id: t.ID, path: filepath.Join(s.fileLocalDir(), t.ID+".json"), phase: t.Phase, local: &t})
		}
	}
	return out
}
func transferPublic(t fileTransferRecord) map[string]any {
	v := map[string]any{"id": t.id, "kind": t.kind, "phase": t.phase, "retryable": t.retryable(), "removable": transferTerminal(t.phase)}
	if t.upload != nil {
		r := t.upload
		v["name"] = r.Name
		v["relative"] = r.Relative
		v["size"] = r.Size
		v["uploaded"] = r.Uploaded
		v["error"] = r.Error
		v["parent"] = r.Parent
		v["account"] = transferAccount(r.Account)
		v["resumable"] = r.Receive != nil && r.Phase == "receiving_file"
	}
	if t.copy != nil {
		r := t.copy
		v["name"] = r.Name
		v["error"] = r.Error
		v["action"] = r.Action
		v["count"] = len(r.IDs)
	}
	if t.local != nil {
		r := t.local
		v["name"] = r.Name
		v["error"] = r.Error
		v["size"] = r.Size
		v["uploaded"] = r.Uploaded
		v["move"] = r.Move
		v["direction"] = r.Direction
	}
	return v
}
func (s *server) archiveTransfer(t fileTransferRecord) error {
	if !transferTerminal(t.phase) {
		return errors.New("任务正在执行，暂不清理")
	}
	st, err := os.Lstat(t.path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("任务记录类型错误")
	}
	dir := filepath.Join(s.paths.ConfigDir, "files", "history", t.kind)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	dst := filepath.Join(dir, t.id+".json")
	if _, err = os.Lstat(dst); !os.IsNotExist(err) {
		return errors.New("任务历史已存在")
	}
	return os.Rename(t.path, dst)
}
func (s *server) retryTransfer(t fileTransferRecord) error {
	if !t.retryable() {
		return errors.New("任务结果待核验，未重复执行")
	}
	if t.upload != nil {
		path, _ := s.fileUploadPath(t.id)
		st, err := os.Lstat(path + ".data")
		if err != nil || !st.Mode().IsRegular() || st.Size() != t.upload.Size {
			return errors.New("上传暂存不完整，请重新选择文件")
		}
		r := *t.upload
		r.Phase = "queued"
		r.Error = ""
		return saveFileUpload(path, r)
	}
	if t.copy != nil {
		r := *t.copy
		r.Phase = "queued"
		r.Error = ""
		if t.phase == "cleanup_failed" {
			r.Phase = "cleanup"
		}
		return s.saveFileTask(r)
	}
	r := *t.local
	r.Phase = "queued"
	r.Error = ""
	return s.saveLocalTask(r)
}

type fileTransferAction struct {
	Action string `json:"action"`
	Kind   string `json:"kind"`
	ID     string `json:"id"`
}

func (s *server) manageTransfers(scopes map[string]string, in fileTransferAction) (map[string]int, error) {
	if in.Action != "delete" && in.Action != "retry" && in.Action != "clear-complete" && in.Action != "clear-all" && in.Action != "retry-failed" {
		return nil, errors.New("未知任务操作")
	}
	one := in.Action == "delete" || in.Action == "retry"
	if one && (!validFileTaskID(in.ID) || (in.Kind != "upload" && in.Kind != "copy" && in.Kind != "mapped")) {
		return nil, errors.New("任务参数错误")
	}
	result := map[string]int{"removed": 0, "retried": 0, "skipped": 0}
	found := false
	for _, t := range s.fileTransfers(scopes) {
		if one && (t.id != in.ID || t.kind != in.Kind) {
			continue
		}
		found = true
		if in.Action == "retry" || in.Action == "retry-failed" {
			if in.Action == "retry-failed" && (t.phase != "failed" && t.phase != "cleanup_failed") {
				continue
			}
			if err := s.retryTransfer(t); err != nil {
				if one {
					return nil, err
				}
				result["skipped"]++
				continue
			}
			result["retried"]++
		} else {
			if in.Action == "clear-complete" && t.phase != "complete" {
				continue
			}
			if !transferTerminal(t.phase) {
				if one {
					return nil, errors.New("任务正在执行，暂不清理")
				}
				result["skipped"]++
				continue
			}
			if err := s.archiveTransfer(t); err != nil {
				if one {
					return nil, err
				}
				result["skipped"]++
				continue
			}
			result["removed"]++
		}
	}
	if one && !found {
		return nil, errors.New("任务不存在或账号已变化")
	}
	return result, nil
}
func (s *server) handleFilesTransfers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
		return
	}
	f, err := s.flowpanService()
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	scopes := map[string]string{}
	for _, a := range f.FileAccounts() {
		scopes[a.ID] = a.Scope
	}
	// Reuse the existing upload/task locks. Running phases are never deleted.
	if r.Method == http.MethodPost && !s.files.uploadMu.TryLock() {
		writeAPIBadRequest(w, "正在传送文件，请稍后操作")
		return
	}
	if r.Method == http.MethodPost {
		defer s.files.uploadMu.Unlock()
	}
	s.files.taskMu.Lock()
	defer s.files.taskMu.Unlock()
	if r.Method == http.MethodGet {
		out := []map[string]any{}
		for _, t := range s.fileTransfers(scopes) {
			out = append(out, transferPublic(t))
		}
		writeAPIOK(w, out)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var in fileTransferAction
	if !decodeRequestJSON(w, r, &in) {
		return
	}
	result, err := s.manageTransfers(scopes, in)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	if result["retried"] > 0 {
		s.wakeFileTasks()
	}
	writeAPIOK(w, result)
}
