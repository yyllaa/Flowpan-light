package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"flowpan/app/p115"
	"flowpan/app/service"
)

const fileUploadLimit int64 = 2 << 30

type fileUploadRecord struct {
	ID       string `json:"id"`
	Account  string `json:"account,omitempty"`
	Relative string `json:"relative,omitempty"`
	Batch    string `json:"batch,omitempty"`
	Uploaded int64  `json:"uploaded"`
	Error    string `json:"error,omitempty"`
	Name     string `json:"name"`
	Parent   string `json:"parent"`
	Size     int64  `json:"size"`
	Phase    string `json:"phase"`
	// The private record stays on the server; credentials never reach the browser.
	Scope   string                 `json:"scope"`
	State   p115.CookieUploadState `json:"state"`
	Receive *fileReceiveState      `json:"receive,omitempty"`
}

func (s *server) fileUploadDir() string { return filepath.Join(s.paths.ConfigDir, "files", "uploads") }
func (s *server) fileUploadPath(id string) (string, error) {
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
		return "", errors.New("上传记录错误")
	}
	return filepath.Join(s.fileUploadDir(), id), nil
}
func saveFileUpload(path string, rec fileUploadRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".json.tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".json.tmp", path+".json")
}
func readFileUpload(path string) (fileUploadRecord, error) {
	var rec fileUploadRecord
	data, err := os.ReadFile(path + ".json")
	if err == nil {
		err = json.Unmarshal(data, &rec)
	}
	return rec, err
}

func (s *server) handleFilesUploads(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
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
	entries, err := os.ReadDir(s.fileUploadDir())
	if err != nil && !os.IsNotExist(err) {
		writeAPIBadRequestErr(w, err)
		return
	}
	items := []map[string]any{}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(s.fileUploadDir(), strings.TrimSuffix(entry.Name(), ".json"))
		rec, e := readFileUpload(path)
		if e == nil && rec.Scope == account.Scope {
			items = append(items, map[string]any{"id": rec.ID, "name": rec.Name, "parent": rec.Parent, "size": rec.Size, "phase": rec.Phase, "uploaded": rec.Uploaded, "error": rec.Error, "relative": rec.Relative, "account": rec.Account, "resumable": rec.Receive != nil && rec.Phase == "receiving_file"})
		}
	}
	writeAPIOK(w, items)
}

func (s *server) handleFilesUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	// One staged/committing file per server; no unbounded upload goroutines.
	if !s.files.uploadMu.TryLock() {
		writeAPIBadRequest(w, "已有文件正在上传，请稍后重试")
		return
	}
	defer s.files.uploadMu.Unlock()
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
	scope := account.Scope
	var path string
	var rec fileUploadRecord
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if r.URL.Query().Get("scope") != scope {
			writeAPIBadRequest(w, "账号已变化，请重新进入文件浏览")
			return
		}
		parent := r.URL.Query().Get("parent")
		cid, e := fileID(parent, true)
		if e != nil {
			writeAPIBadRequest(w, "请先进入上传目标文件夹")
			return
		}
		_ = cid
		if err = os.MkdirAll(s.fileUploadDir(), 0700); err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		entries, _ := os.ReadDir(s.fileUploadDir())
		var used int64
		count := 0
		for _, entry := range entries {
			if info, e := entry.Info(); e == nil {
				used += info.Size()
			}
			if strings.HasSuffix(entry.Name(), ".json") {
				p := filepath.Join(s.fileUploadDir(), strings.TrimSuffix(entry.Name(), ".json"))
				if old, e := readFileUpload(p); e == nil && old.Phase != "complete" {
					count++
				}
			}
		}
		if count >= 50 || used >= 4<<30 {
			writeAPIBadRequest(w, "上传暂存已满，请先处理未完成项目")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, fileUploadLimit+(1<<20))
		reader, e := r.MultipartReader()
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		part, e := reader.NextPart()
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		defer part.Close()
		name := part.FileName()
		if part.FormName() != "file" || !service.ValidFileBrowserName(name) {
			writeAPIBadRequest(w, "文件名错误")
			return
		}
		id := make([]byte, 16)
		if _, e = rand.Read(id); e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		relative := r.URL.Query().Get("relative")
		batch := r.URL.Query().Get("batch")
		if relative != "" && (!validUploadRelative(relative) || strings.Split(relative, "/")[len(strings.Split(relative, "/"))-1] != name || len(batch) != 32 || strings.Trim(batch, "0123456789abcdef") != "") {
			writeAPIBadRequest(w, "上传目录路径错误")
			return
		}
		rec = fileUploadRecord{Account: account.ID, Relative: relative, Batch: batch, ID: hex.EncodeToString(id), Name: name, Parent: parent, Scope: scope, Phase: "staged"}
		path, _ = s.fileUploadPath(rec.ID)
		dst, e := os.OpenFile(path+".data", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		limit := fileUploadLimit
		if remain := int64(4<<30) - used; remain < limit {
			limit = remain
		}
		n, e := io.Copy(dst, io.LimitReader(part, limit+1))
		closeErr := dst.Close()
		if e == nil {
			e = closeErr
		}
		if n > limit {
			e = errors.New("单文件上限 2 GiB，暂存总量上限 4 GiB")
		}
		if e == nil {
			_, e = reader.NextPart()
			if e == io.EOF {
				e = nil
			} else if e == nil {
				e = errors.New("每次仅接收一个文件")
			}
		}
		if e != nil {
			os.Remove(path + ".data")
			writeAPIBadRequestErr(w, e)
			return
		}
		rec.Size = n
		if e = saveFileUpload(path, rec); e != nil {
			os.Remove(path + ".data")
			writeAPIBadRequestErr(w, e)
			return
		}
		writeAPIOK(w, map[string]any{"id": rec.ID, "phase": "staged"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var in struct {
		ID       string `json:"id"`
		Account  string `json:"account,omitempty"`
		Relative string `json:"relative,omitempty"`
		Batch    string `json:"batch,omitempty"`
		Uploaded int64  `json:"uploaded"`
		Error    string `json:"error,omitempty"`
		Action   string `json:"action"`
		fileReceiveInit
	}
	if !decodeRequestJSON(w, r, &in) {
		return
	}
	if in.Action == "init" {
		in.fileReceiveInit.Relative, in.fileReceiveInit.Batch = in.Relative, in.Batch
		data, e := s.initFileReceive(account, in.fileReceiveInit)
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		writeAPIOK(w, data)
		return
	}
	path, err = s.fileUploadPath(in.ID)
	if err == nil {
		rec, err = readFileUpload(path)
	}
	if err != nil || rec.ID != in.ID || rec.Scope != scope {
		writeAPIBadRequest(w, "上传记录不属于当前账号或已失效")
		return
	}
	if rec.Phase == "pending" || rec.Phase == "queued" {
		if in.Action == "commit" {
			writeAPIOK(w, map[string]any{"phase": rec.Phase})
			return
		}
		writeAPIBadRequest(w, "任务正在执行")
		return
	}
	if in.Action == "discard" {
		// Only these local files are discarded; never issue a cloud delete.
		if e := os.Remove(path + ".data"); e != nil && !os.IsNotExist(e) {
			writeAPIBadRequestErr(w, e)
			return
		}
		if e := os.Remove(path + ".json"); e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		writeAPIOK(w, nil)
		return
	}
	if in.Action != "commit" {
		writeAPIBadRequest(w, "未知上传操作")
		return
	}
	if rec.Receive != nil && (rec.Receive.Offset != rec.Size || rec.Phase == "receiving_file") {
		writeAPIBadRequest(w, "文件尚未接收完整，请重新选择文件续传")
		return
	}
	if rec.Phase == "complete" {
		writeAPIOK(w, map[string]any{"phase": "complete"})
		return
	}
	if rec.Phase == "queued" || rec.Phase == "pending" {
		writeAPIOK(w, map[string]any{"phase": rec.Phase})
		return
	}
	rec.Phase = "queued"
	rec.Error = ""
	if err = saveFileUpload(path, rec); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	s.wakeFileTasks()
	writeAPIOK(w, map[string]any{"phase": "queued"})
}

func (s *server) runFileUpload(ctx context.Context, path string, rec fileUploadRecord) {
	f, err := s.flowpanService()
	var account *service.FileAccount
	if err == nil {
		account, err = f.FileAccount(rec.Account)
	}
	if err == nil && account.Scope != rec.Scope {
		err = errors.New("账号已变化，请核验后重试")
	}
	cid, e := fileID(rec.Parent, true)
	if err == nil {
		err = e
	}
	if err == nil && rec.Relative != "" {
		cid, err = s.uploadFolder(ctx, account, rec, cid)
	}
	if err != nil {
		rec.Phase = "failed"
		rec.Error = err.Error()
		_ = saveFileUpload(path, rec)
		return
	}
	rec.Phase = "pending"
	rec.Uploaded = 0
	if err = saveFileUpload(path, rec); err != nil {
		return
	}
	lastSave := time.Time{}
	err = account.Upload(ctx, p115.CookieUploadOptions{LocalPath: path + ".data", Name: rec.Name, Size: rec.Size, TargetCID: cid, SHA1: rec.State.SHA1, Pickcode: rec.State.Pickcode, UploadID: rec.State.UploadID, Callback: rec.State.Callback,
		Progress: func(n, total int64) {
			rec.Uploaded = n
			if time.Since(lastSave) > time.Second || n == total {
				_ = saveFileUpload(path, rec)
				lastSave = time.Now()
			}
		},
		State: func(state p115.CookieUploadState) { rec.State = state; _ = saveFileUpload(path, rec) },
	})
	s.files.invalidate(rec.Parent)
	if err != nil {
		rec.Phase = "failed"
		rec.Error = fileTransferError(err)
		s.appendRuntimeLog("[files][upload] 失败 task=%s parent=%s uploaded=%d error=%s", rec.ID, rec.Parent, rec.Uploaded, rec.Error)
		_ = saveFileUpload(path, rec)
		return
	}
	rec.Phase = "complete"
	rec.Uploaded = rec.Size
	rec.State = p115.CookieUploadState{}
	if saveFileUpload(path, rec) == nil {
		_ = os.Remove(path + ".data")
	}
}
