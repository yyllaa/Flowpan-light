package server

import (
	"context"
	"net/http"
	"time"

	"flowpan/app/service"
)

func (s *server) handleStrmConfig(w http.ResponseWriter, r *http.Request) {
	handleFlowpanConfigWithAfter[service.StrmConfigPayload](s, w, r,
		func(flowpan *service.Flowpan) any { return flowpan.StrmConfig(baseURL(r)) },
		func(flowpan *service.Flowpan, payload service.StrmConfigPayload) (any, error) {
			if err := flowpan.SaveStrmConfig(payload); err != nil {
				return nil, err
			}
			return flowpan.StrmConfig(baseURL(r)), nil
		},
		func(flowpan *service.Flowpan, result any) (any, error) {
			s.clearDashboardStrmCache()
			return result, nil
		},
		"STRM 配置保存成功",
	)
}

func (s *server) handleStrmGenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	if !s.beginStrmTask(strmTask115Generate) {
		writeAPIBadRequest(w, "115 STRM 同步正在运行")
		return
	}
	defer s.endStrmTask(strmTask115Generate)
	s.appendRuntimeLog("[strm] full sync start")
	flowpan, err := s.flowpanService()
	if err != nil {
		s.appendRuntimeLog("[strm] full sync failed: %v", err)
		s.notifyInteractionEvent(service.NotifyManualStrmFullFailed(err))
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	result, err := flowpan.GenerateStrm(ctx, baseURL(r))
	if err != nil {
		s.appendRuntimeLog("[strm] full sync failed: %v", err)
		s.notifyInteractionEvent(service.NotifyManualStrmFullFailed(err))
		writeAPIBadRequestErr(w, err)
		return
	}
	for _, item := range result.Details {
		s.appendRuntimeLog("[strm][%s] path=%s reason=%s", item.Status, item.Path, item.Reason)
	}
	result.Details = nil
	s.appendRuntimeLog("[strm] full sync done total=%d generated=%d reused=%d skipped=%d failed=%d removed=%d", result.Total, result.Generated, result.Reused, result.Skipped, result.Failed, result.Removed)
	s.notifyInteractionEvent(service.NotifyManualStrmFullDone(result))
	s.clearDashboardStrmCache()
	writeAPIOK(w, result, "STRM \u751f\u6210\u5b8c\u6210")
}

func (s *server) handleStrmDownloadAssets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	if !s.beginStrmTask(strmTask115Assets) {
		writeAPIBadRequest(w, "附属文件下载正在运行")
		return
	}
	defer s.endStrmTask(strmTask115Assets)
	s.appendRuntimeLog("[strm] asset download start")
	flowpan, err := s.flowpanService()
	if err != nil {
		s.appendRuntimeLog("[strm] asset download failed: %v", err)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()
	result, err := flowpan.DownloadStrmAssets(ctx)
	if err != nil {
		s.appendRuntimeLog("[strm] asset download failed: %v", err)
		writeAPIBadRequestErr(w, err)
		return
	}
	for _, item := range result.Details {
		s.appendRuntimeLog("[strm-assets][%s] path=%s reason=%s", item.Status, item.Path, item.Reason)
	}
	result.Details = nil
	s.appendRuntimeLog("[strm] asset download done total=%d downloaded=%d reused=%d skipped=%d failed=%d", result.Total, result.Downloaded, result.DownloadReused, result.Skipped, result.Failed)
	s.clearDashboardStrmCache()
	writeAPIOK(w, result, "\u9644\u5c5e\u6587\u4ef6\u4e0b\u8f7d\u5b8c\u6210")
}

func (s *server) handleStrmIncremental(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	s.appendRuntimeLog("[strm] incremental sync start")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	result, err := s.runIncrementalSync(ctx, baseURL(r), false)
	if err != nil {
		s.appendRuntimeLog("[strm] incremental sync failed: %v", err)
		s.notifyInteractionEvent(service.NotifyManualStrmIncrementalFailed(err))
		writeAPIBadRequestErr(w, err)
		return
	}
	msg := "\u4e8b\u4ef6\u589e\u91cf\u540c\u6b65\u5b8c\u6210"
	if result.Initialized {
		msg = "\u4e8b\u4ef6\u589e\u91cf\u57fa\u7ebf\u5df2\u5efa\u7acb"
	}
	for _, item := range result.Details {
		s.appendRuntimeLog("[strm-incremental][%s] path=%s reason=%s", item.Status, item.Path, item.Reason)
	}
	result.Details = nil
	s.appendRuntimeLog("[strm] incremental sync done events=%d directories=%d generated=%d reused=%d downloaded=%d download_reused=%d removed=%d failed=%d initialized=%t", result.Events, result.Directories, result.Generated, result.Reused, result.Downloaded, result.DownloadReused, result.Removed, result.Failed, result.Initialized)
	s.notifyInteractionEvent(service.NotifyManualStrmIncrementalDone(msg, result))
	s.clearDashboardStrmCache()
	writeAPIOK(w, result, msg)
}
