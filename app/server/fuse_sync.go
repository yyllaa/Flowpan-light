package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// All API routes inherit the existing session + CSRF middleware.
// The existing STRM task gate serializes manual and scheduled shared fetches.
func (s *server) handleFuseSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil {
		writeAPIBadRequest(w, "FUSE 同步参数错误")
		return
	}
	if err := d.Decode(new(any)); err != io.EOF || (body.Mode != "full" && body.Mode != "incremental") {
		writeAPIBadRequest(w, "FUSE 同步参数错误")
		return
	}
	if !s.beginStrmTask(strmTask115Incremental) {
		writeAPIBadRequest(w, "同步正在运行，请稍后重试")
		return
	}
	defer s.endStrmTask(strmTask115Incremental)
	if !s.fuseControlMu.TryLock() {
		writeAPIBadRequest(w, "FUSE 同步正在运行")
		return
	}
	defer s.fuseControlMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	s.fuseMu.Lock()
	v := s.fuseVolume
	s.fuseMu.Unlock()
	if v != nil {
		cfg, err := s.loadFuseSettings()
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		if cfg != v.Config {
			writeAPIBadRequest(w, "挂载配置尚未应用，请重新保存并应用配置")
			return
		}
	}
	s.appendRuntimeLog("[fuse] sync start mode=%s", body.Mode)
	var err error
	if v == nil {
		if body.Mode != "full" {
			writeAPIBadRequest(w, "FUSE 未挂载，请先全量同步恢复挂载")
			return
		}
		_, err = s.startFuseMode(true)
		s.fuseMu.Lock()
		v = s.fuseVolume
		s.fuseMu.Unlock()
		if err == nil && v == nil {
			writeAPIBadRequest(w, "请先启用并保存 FUSE 配置")
			return
		}
	} else if body.Mode == "full" {
		err = v.FullSync(ctx)
	} else {
		f, loadErr := s.flowpanService()
		err = loadErr
		if err == nil {
			err = f.SyncFuseIncremental(ctx, v)
		}
	}
	if err != nil {
		s.appendRuntimeLog("[fuse] sync failed mode=%s: %v", body.Mode, err)
		writeAPIBadRequestErr(w, err)
		return
	}
	s.appendRuntimeLog("[fuse] sync done mode=%s", body.Mode)
	writeAPIOK(w, map[string]any{"health": v.Health()}, "FUSE 同步已完成")
}
