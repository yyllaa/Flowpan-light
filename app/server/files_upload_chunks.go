package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"flowpan/app/service"
)

const fileReceiveChunk int64 = 8 << 20
const fileReceiveLimit int64 = 128 << 30
const fileReceiveBudget int64 = 256 << 30

type fileReceiveState struct {
	Fingerprint string `json:"fingerprint"`
	Modified    int64  `json:"modified"`
	Offset      int64  `json:"offset"`
}
type fileReceiveInit struct {
	UploadID    string `json:"upload_id,omitempty"`
	Name        string `json:"name"`
	Parent      string `json:"parent"`
	Scope       string `json:"scope"`
	Relative    string `json:"relative"`
	Batch       string `json:"batch"`
	Fingerprint string `json:"fingerprint"`
	Size        int64  `json:"size"`
	Modified    int64  `json:"modified"`
}

func fileReceivePublic(rec fileUploadRecord) map[string]any {
	offset := rec.Size
	if rec.Receive != nil {
		offset = rec.Receive.Offset
	}
	return map[string]any{"id": rec.ID, "phase": rec.Phase, "offset": offset, "size": rec.Size, "scope": rec.Scope, "parent": rec.Parent, "relative": rec.Relative, "batch": rec.Batch, "chunk_size": fileReceiveChunk, "max_size": fileReceiveLimit}
}

// uploadMu covers reservation, offsets, the data write and its durable receipt.
func (s *server) initFileReceive(account *service.FileAccount, in fileReceiveInit) (map[string]any, error) {
	if in.Scope != account.Scope {
		return nil, errors.New("账号已变化，请重新进入文件浏览")
	}
	if in.UploadID != "" && !validFileTaskID(in.UploadID) {
		return nil, errors.New("上传记录错误")
	}
	if _, err := fileID(in.Parent, true); err != nil {
		return nil, errors.New("请先进入上传目标文件夹")
	}
	if !service.ValidFileBrowserName(in.Name) || in.Size < 0 || in.Modified < 0 || len(in.Fingerprint) != 8 || strings.Trim(in.Fingerprint, "0123456789abcdef") != "" {
		return nil, errors.New("文件信息错误")
	}
	if in.Size > fileReceiveLimit {
		return nil, errors.New("单文件上限 128 GiB")
	}
	if in.Relative != "" && (!validUploadRelative(in.Relative) || filepath.Base(in.Relative) != in.Name || !validFileTaskID(in.Batch)) {
		return nil, errors.New("上传目录路径错误")
	}
	if err := os.MkdirAll(s.fileUploadDir(), 0700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.fileUploadDir())
	if err != nil {
		return nil, err
	}
	var reserved int64
	count := 0
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".data") {
			if info, e := entry.Info(); e == nil {
				reserved += info.Size()
			}
		}
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(s.fileUploadDir(), strings.TrimSuffix(entry.Name(), ".json"))
		rec, e := readFileUpload(path)
		if e != nil {
			return nil, errors.New("上传暂存记录损坏，请先核验")
		}
		if rec.Phase != "complete" {
			present := int64(0)
			if info, e := os.Stat(path + ".data"); e == nil {
				present = info.Size()
			}
			if rec.Size > present {
				reserved += rec.Size - present
			}
			count++
		}
		if rec.Receive == nil || rec.Scope != account.Scope || rec.Parent != in.Parent || rec.Name != in.Name || rec.Size != in.Size || rec.Relative != in.Relative || rec.Receive.Modified != in.Modified || rec.Receive.Fingerprint != in.Fingerprint || rec.Phase == "complete" || (in.UploadID != "" && in.UploadID != rec.ID) {
			continue
		}
		// Reuse the original folder batch and target; reopening must not create
		// another folder tree or another cloud upload after a lost response.
		return fileReceivePublic(rec), nil
	}
	if in.UploadID != "" {
		return nil, errors.New("所选文件与待续传文件不一致，或记录已失效")
	}
	if count >= 50 || reserved > fileReceiveBudget-in.Size {
		return nil, errors.New("上传暂存已满，请先处理未完成项目")
	}
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return nil, err
	}
	rec := fileUploadRecord{ID: hex.EncodeToString(id), Account: account.ID, Scope: account.Scope, Parent: in.Parent, Name: in.Name, Size: in.Size, Relative: in.Relative, Batch: in.Batch, Phase: "receiving_file", Receive: &fileReceiveState{Fingerprint: in.Fingerprint, Modified: in.Modified}}
	if in.Size == 0 {
		rec.Phase = "staged"
	}
	path, _ := s.fileUploadPath(rec.ID)
	file, err := os.OpenFile(path+".data", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err == nil {
		err = saveFileUpload(path, rec)
	}
	if err != nil {
		_ = os.Remove(path + ".data")
		return nil, err
	}
	return fileReceivePublic(rec), nil
}

func (s *server) handleFilesUploadChunks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPut)
		return
	}
	if !s.files.uploadMu.TryLock() {
		writeError(w, http.StatusConflict, errors.New("已有文件正在上传，请稍后重试"))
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
	path, err := s.fileUploadPath(r.URL.Query().Get("id"))
	var rec fileUploadRecord
	if err == nil {
		rec, err = readFileUpload(path)
	}
	if err != nil || rec.ID != r.URL.Query().Get("id") || rec.Scope != account.Scope || rec.Receive == nil || (r.Method == http.MethodPut && r.URL.Query().Get("scope") != account.Scope) {
		writeAPIBadRequest(w, "上传记录不属于当前账号或已失效")
		return
	}
	if r.Method == http.MethodGet {
		writeAPIOK(w, fileReceivePublic(rec))
		return
	}
	if rec.Phase != "receiving_file" {
		writeError(w, http.StatusConflict, errors.New("文件已提交，请刷新上传状态"))
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset != rec.Receive.Offset {
		writeError(w, http.StatusConflict, errors.New("上传位置已变化，请读取已接收位置"))
		return
	}
	remaining := rec.Size - offset
	want := fileReceiveChunk
	if remaining < want {
		want = remaining
	}
	r.Body = http.MaxBytesReader(w, r.Body, fileReceiveChunk+1)
	data, err := io.ReadAll(io.LimitReader(r.Body, fileReceiveChunk+1))
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	checksum := r.Header.Get("X-Upload-CRC32")
	if int64(len(data)) != want || checksum != formatCRC32(data) {
		writeAPIBadRequest(w, "上传分片不完整或校验失败")
		return
	}
	if err = s.appendFileReceive(path, &rec, data); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, fileReceivePublic(rec))
}

func formatCRC32(data []byte) string {
	text := strconv.FormatUint(uint64(crc32.ChecksumIEEE(data)), 16)
	return strings.Repeat("0", 8-len(text)) + text
}

func (s *server) appendFileReceive(path string, rec *fileUploadRecord, data []byte) error {
	file, err := os.OpenFile(path+".data", os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	start := rec.Receive.Offset
	if !info.Mode().IsRegular() || info.Size() < start {
		return errors.New("上传暂存不完整，请重新选择文件")
	}
	if err = file.Truncate(start); err != nil {
		return err
	}
	if _, err = file.Seek(start, io.SeekStart); err != nil {
		return err
	}
	if _, err = io.Copy(file, bytes.NewReader(data)); err == nil {
		err = file.Sync()
	}
	if err != nil {
		_ = file.Truncate(start)
		return err
	}
	previous := *rec
	state := *rec.Receive
	state.Offset += int64(len(data))
	rec.Receive = &state
	rec.Uploaded = state.Offset
	if state.Offset == rec.Size {
		rec.Phase = "staged"
	}
	if err = saveFileUpload(path, *rec); err != nil {
		*rec = previous
		_ = file.Truncate(start)
		return err
	}
	return nil
}
