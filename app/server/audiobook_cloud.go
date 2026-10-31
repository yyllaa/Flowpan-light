package server

import (
	"context"
	"net/http"
	"time"
)

func (s *server) handleAudiobookCloudSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var input struct {
		Full bool `json:"full"`
	}
	if !decodeRequestJSON(w, r, &input) {
		return
	}
	f, err := s.flowpanService()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	cfg := f.Config()
	if !cfg.AudiobookEnabled || !cfg.AudiobookCloudEnabled {
		writeAPIBadRequest(w, "请先保存并启用网盘入库配置")
		return
	}
	if f.AudiobookCloudStatus().Running {
		writeAPIBadRequest(w, "有声书网盘同步正在运行")
		return
	}
	store, err := s.audiobookService()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	if !s.beginStrmTask("audiobook_cloud_sync") {
		writeAPIBadRequest(w, "有声书网盘同步正在运行")
		return
	}
	s.runtime.goRun(func(ctx context.Context) {
		defer s.endStrmTask("audiobook_cloud_sync")
		ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
		defer cancel()
		var err error
		if input.Full {
			_, err = f.SyncAudiobookCloud(ctx, store, true)
		} else {
			_, err = s.runIncrementalSync(ctx, s.baseURL, false)
		}
		if err != nil {
			f.SetAudiobookCloudError(err)
			s.appendRuntimeLog("[audiobook] cloud sync failed: %v", err)
		}
	})
	writeAPIOK(w, map[string]any{"started": true}, "有声书网盘同步已启动")
}
