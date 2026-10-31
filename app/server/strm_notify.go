package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/service"
)

const (
	strmNotifyMaxAttempts    = 5
	strmNotifyRetryBaseDelay = 5 * time.Second
	strmNotifyRetryMaxDelay  = 30 * time.Second
)

type strmNotifyRunFunc func() (service.IncrementalSyncResult, error)

type strmNotifyRetryObserver func(attempt int, maxAttempts int, delay time.Duration, err error)

type strmEventNotifyRequest struct {
	Source string `json:"source"`
	Events int    `json:"events"`
}

func (s *server) handleStrmEventNotify(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !strmEventNotifyTokenOK(r, cfg.StrmEventNotifyToken) {
		writeJSON(w, http.StatusUnauthorized, cloudResponse{Code: 401, Data: map[string]any{}, Msg: "事件通知密钥不匹配"})
		return
	}
	payload, err := decodeStrmEventNotifyRequest(r)
	if err != nil {
		writeAPIBadRequest(w, "请求体格式错误")
		return
	}
	started := s.queueStrmEventSync(baseURL(r))
	s.appendRuntimeLog("[strm][notify] accepted source=%s events=%d started=%t", trimLogText(payload.Source, 80), payload.Events, started)
	writeJSON(w, http.StatusAccepted, cloudResponse{
		Code: http.StatusAccepted,
		Data: map[string]any{"queued": true, "started": started},
		Msg:  "事件更新通知已接收",
	})
}

func decodeStrmEventNotifyRequest(r *http.Request) (strmEventNotifyRequest, error) {
	var payload strmEventNotifyRequest
	err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&payload)
	if errors.Is(err, io.EOF) {
		return payload, nil
	}
	if err != nil {
		return strmEventNotifyRequest{}, err
	}
	payload.Source = strings.TrimSpace(payload.Source)
	if payload.Events < 0 {
		payload.Events = 0
	}
	return payload, nil
}

func strmEventNotifyTokenOK(r *http.Request, expected string) bool {
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return false
	}
	candidates := []string{
		r.Header.Get("X-Flowpan-Token"),
		r.Header.Get("X-Flowpan-Event-Token"),
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		candidates = append(candidates, strings.TrimSpace(auth[7:]))
	}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if len(candidate) == len(expected) && subtle.ConstantTimeCompare([]byte(candidate), []byte(expected)) == 1 {
			return true
		}
	}
	return false
}

func (s *server) queueStrmEventSync(syncBaseURL string) bool {
	s.strmNotifyMu.Lock()
	s.strmNotifyPending = true
	if s.strmNotifyRunning {
		s.strmNotifyMu.Unlock()
		return false
	}
	s.strmNotifyRunning = true
	s.strmNotifyMu.Unlock()
	go s.runStrmEventSyncQueue(syncBaseURL)
	return true
}

func (s *server) runStrmEventSyncQueue(syncBaseURL string) {
	s.runStrmEventSyncQueueWith(syncBaseURL, strmNotifyMaxAttempts, strmNotifyRetryDelay, s.runIncrementalSync)
}

func (s *server) runStrmEventSyncQueueWith(
	syncBaseURL string,
	maxAttempts int,
	retryDelay func(int) time.Duration,
	run func(context.Context, string, bool) (service.IncrementalSyncResult, error),
) {
	for {
		s.strmNotifyMu.Lock()
		if !s.strmNotifyPending {
			s.strmNotifyRunning = false
			s.strmNotifyMu.Unlock()
			return
		}
		s.strmNotifyPending = false
		s.strmNotifyMu.Unlock()

		result, err, attempts := runStrmNotifyWithRetry(maxAttempts, retryDelay, func() (service.IncrementalSyncResult, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			return run(ctx, syncBaseURL, false)
		}, func(attempt int, maxAttempts int, delay time.Duration, err error) {
			s.appendRuntimeLog("[strm][notify] incremental sync retry attempt=%d/%d retry_in=%s err=%v", attempt, maxAttempts, delay, err)
		})
		for _, item := range result.Details {
			s.appendRuntimeLog("[strm-incremental][%s] path=%s reason=%s", item.Status, item.Path, item.Reason)
		}
		if err != nil {
			s.appendRuntimeLog("[strm][notify] incremental sync failed attempts=%d: %v", attempts, err)
			s.notifyInteractionEvent(service.NotifyAutoStrmIncrementalFailed(err))
			s.clearDashboardStrmCache()

			if s.parkStrmNotifyAfterFailure() {
				return
			}
			continue
		}
		if shouldLogAutoIncrementalResult(result) {
			s.appendRuntimeLog("[strm][notify] incremental sync done events=%d directories=%d generated=%d reused=%d downloaded=%d download_reused=%d removed=%d failed=%d initialized=%t", result.Events, result.Directories, result.Generated, result.Reused, result.Downloaded, result.DownloadReused, result.Removed, result.Failed, result.Initialized)
			status := "完成"
			if result.Initialized {
				status = "增量基线已建立"
			}
			s.notifyInteractionEvent(service.NotifyAutoStrmIncrementalDone(status, result))
		}
		s.clearDashboardStrmCache()
		s.incrementalMu.Lock()
		if s.autoIncrementalMinutes > 0 {
			s.autoIncrementalNextRun = time.Now().Add(time.Duration(s.autoIncrementalMinutes) * time.Minute)
		}
		s.incrementalMu.Unlock()
	}
}

func (s *server) parkStrmNotifyAfterFailure() bool {
	s.strmNotifyMu.Lock()
	defer s.strmNotifyMu.Unlock()
	if s.strmNotifyPending {
		return false
	}
	s.strmNotifyPending = true
	s.strmNotifyRunning = false
	return true
}

func runStrmNotifyWithRetry(
	maxAttempts int,
	retryDelay func(int) time.Duration,
	run strmNotifyRunFunc,
	onRetry strmNotifyRetryObserver,
) (service.IncrementalSyncResult, error, int) {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if retryDelay == nil {
		retryDelay = func(int) time.Duration { return 0 }
	}

	var result service.IncrementalSyncResult
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		result, err = run()
		err = strmNotifyAttemptError(result, err)
		if err == nil || attempt == maxAttempts {
			return result, err, attempt
		}
		delay := retryDelay(attempt)
		if delay < 0 {
			delay = 0
		}
		if onRetry != nil {
			onRetry(attempt, maxAttempts, delay, err)
		}
		if delay > 0 {
			time.Sleep(delay)
		}
	}
	return result, err, maxAttempts
}

func strmNotifyAttemptError(result service.IncrementalSyncResult, err error) error {
	if err != nil {
		return err
	}
	if result.Failed > 0 {
		return fmt.Errorf("incremental sync reported %d failed item(s)", result.Failed)
	}
	return nil
}

func strmNotifyRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := strmNotifyRetryBaseDelay
	for current := 1; current < attempt; current++ {
		if delay >= strmNotifyRetryMaxDelay/2 {
			return strmNotifyRetryMaxDelay
		}
		delay *= 2
	}
	if delay > strmNotifyRetryMaxDelay {
		return strmNotifyRetryMaxDelay
	}
	return delay
}
