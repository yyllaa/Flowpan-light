package server

import (
	"encoding/json"
	"io"
	"net/http"
)

// Protected by the existing API authentication/CSRF middleware. Only opaque
// journal IDs are accepted, never a caller-supplied local file or SDK session.
func (s *server) handleFuseUploads(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, "GET", "POST")
		return
	}
	if r.Method == http.MethodPost {
		if !s.fuseControlMu.TryLock() {
			writeAPIBadRequest(w, "FUSE 操作正在运行，请稍后重试")
			return
		}
		defer s.fuseControlMu.Unlock()
	}
	s.fuseMu.Lock()
	v := s.fuseVolume
	s.fuseMu.Unlock()
	if v == nil {
		if r.Method == http.MethodGet {
			writeAPIOK(w, map[string]any{"uploads": []any{}, "health": nil})
			return
		}
		writeAPIBadRequest(w, "FUSE 挂载未运行")
		return
	}
	if r.Method == http.MethodGet {
		health := v.Health()
		if health["online_ready"] == false {
			writeAPIOK(w, map[string]any{"uploads": []any{}, "health": health})
			return
		}
		uploads, err := v.UploadSummaries()
		if err != nil {
			writeAPIBadRequest(w, "读取 FUSE 暂存记录失败")
			return
		}
		writeAPIOK(w, map[string]any{"uploads": uploads, "health": health})
		return
	}
	var body struct {
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil {
		writeAPIBadRequest(w, "FUSE 恢复参数错误")
		return
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		writeAPIBadRequest(w, "FUSE 恢复参数错误")
		return
	}
	var err error
	switch body.Action {
	case "resume":
		err = v.ResumeUpload(r.Context(), body.ID)
	case "discard":
		err = v.DiscardUpload(body.ID)
	default:
		writeAPIBadRequest(w, "FUSE 恢复操作错误")
		return
	}
	if err != nil {
		s.appendRuntimeLog("[fuse] local recovery action=%s failed", body.Action)
		writeAPIBadRequest(w, "FUSE 操作未完成，暂存记录已保留；上传结果待确认时请先核验云端文件")
		return
	}
	writeAPIOK(w, map[string]any{"completed": true}, "FUSE 暂存操作已完成")
}
