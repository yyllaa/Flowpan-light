package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"flowpan/app/service"
)

var errIncrementalSyncRunning = errors.New("\u4e8b\u4ef6\u589e\u91cf\u540c\u6b65\u6b63\u5728\u8fd0\u884c")

func (s *server) runIncrementalSync(ctx context.Context, baseURL string, scheduled bool) (service.IncrementalSyncResult, error) {
	if !s.beginStrmTask(strmTask115Incremental) {
		if scheduled {
			return service.IncrementalSyncResult{}, nil
		}
		return service.IncrementalSyncResult{}, errIncrementalSyncRunning
	}
	defer s.endStrmTask(strmTask115Incremental)
	flowpan, err := s.flowpanService()
	if err != nil {
		return service.IncrementalSyncResult{}, err
	}
	cfg := flowpan.Config()
	if cfg.AudiobookEnabled && cfg.AudiobookCloudEnabled {
		store, e := s.audiobookService()
		if e != nil {
			return service.IncrementalSyncResult{}, e
		}
		return flowpan.SyncLibraryEvents(ctx, baseURL, store)
	}
	return flowpan.SyncIncrementalFromEvents(ctx, baseURL)
}

func (s *server) startIncrementalScheduler() {
	if s.baseURL == "" {
		return
	}
	s.runtime.goRun(func(ctx context.Context) {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			flowpan, err := s.flowpanService()
			if err != nil {
				continue
			}
			cfg := flowpan.Config()
			audio := cfg.AudiobookEnabled && cfg.AudiobookCloudEnabled && cfg.AudiobookCloudPath != ""
			if (!cfg.StrmEnabled || strings.TrimSpace(cfg.StrmPanPath) == "") && !audio {
				s.incrementalMu.Lock()
				s.autoIncrementalMinutes = 0
				s.autoIncrementalNextRun = time.Time{}
				s.incrementalMu.Unlock()
				continue
			}
			minutes := cfg.StrmIncrementalIntervalMinutes
			if audio && (minutes <= 0 || cfg.AudiobookScanIntervalMinutes < minutes) {
				minutes = cfg.AudiobookScanIntervalMinutes
			}
			now := time.Now()
			s.incrementalMu.Lock()
			if minutes != s.autoIncrementalMinutes {
				s.autoIncrementalMinutes = minutes
				if minutes > 0 {
					s.autoIncrementalNextRun = now.Add(time.Duration(minutes) * time.Minute)
				} else {
					s.autoIncrementalNextRun = time.Time{}
				}
			}
			nextRun := s.autoIncrementalNextRun
			s.incrementalMu.Unlock()
			if minutes <= 0 || nextRun.IsZero() || now.Before(nextRun) {
				continue
			}
			runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
			result, err := s.runIncrementalSync(runCtx, s.baseURL, true)
			cancel()
			if err != nil {
				s.appendRuntimeLog("[strm] auto incremental failed: %v", err)
				s.notifyInteractionEvent(service.NotifyAutoStrmIncrementalFailed(err))
			} else if shouldLogAutoIncrementalResult(result) {
				s.appendRuntimeLog("[strm] auto incremental done events=%d directories=%d generated=%d reused=%d downloaded=%d download_reused=%d removed=%d failed=%d initialized=%t", result.Events, result.Directories, result.Generated, result.Reused, result.Downloaded, result.DownloadReused, result.Removed, result.Failed, result.Initialized)
				status := "完成"
				if result.Initialized {
					status = "增量基线已建立"
				}
				s.notifyInteractionEvent(service.NotifyAutoStrmIncrementalDone(status, result))
			}
			s.incrementalMu.Lock()
			if s.autoIncrementalMinutes > 0 {
				s.autoIncrementalNextRun = time.Now().Add(time.Duration(s.autoIncrementalMinutes) * time.Minute)
			}
			s.incrementalMu.Unlock()
		}
	})
}

func shouldLogAutoIncrementalResult(result service.IncrementalSyncResult) bool {
	return result.Initialized ||
		result.Events != 0 ||
		result.Directories != 0 ||
		result.Generated != 0 ||
		result.Reused != 0 ||
		result.Downloaded != 0 ||
		result.DownloadReused != 0 ||
		result.Removed != 0 ||
		result.Failed != 0
}

func schedulerBaseURL(addr string) string {
	addr = strings.TrimSpace(addr)
	switch {
	case addr == "", addr == ":8080":
		return "http://127.0.0.1:8080"
	case strings.HasPrefix(addr, ":"):
		return "http://127.0.0.1" + addr
	case strings.HasPrefix(addr, "0.0.0.0:"):
		return "http://127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	case strings.HasPrefix(addr, "[::]:"):
		return "http://127.0.0.1:" + strings.TrimPrefix(addr, "[::]:")
	case strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://"):
		return addr
	default:
		return "http://" + addr
	}
}
