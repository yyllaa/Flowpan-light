package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowpan/app/service"
)

func (s *server) handleInteractionConfig(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	handleFlowpanConfigWithAfter[service.InteractionConfigPayload](s, w, r,
		func(flowpan *service.Flowpan) any { return flowpan.InteractionConfig(baseURL(r)) },
		func(flowpan *service.Flowpan, payload service.InteractionConfigPayload) (any, error) {
			if _, err := flowpan.SaveInteractionConfig(payload); err != nil {
				return nil, err
			}
			return flowpan.InteractionConfig(baseURL(r)), nil
		},
		func(flowpan *service.Flowpan, result any) (any, error) {
			s.syncTelegramPoller()
			if flowpan.WeComMenuReady() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				err := flowpan.SyncWeComMenu(ctx)
				cancel()
				if err != nil {
					s.appendRuntimeLog("[interaction][wecom] menu auto sync failed: %v", err)
				} else {
					s.appendRuntimeLog("[interaction][wecom] menu auto synced")
				}
			}
			return flowpan.InteractionConfig(baseURL(r)), nil
		},
		"交互配置已保存",
	)
}

func (s *server) handleInteractionTest(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload service.InteractionTestRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := flowpan.TestInteractionNotify(ctx, payload); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, nil, "测试通知已发送")
}

func (s *server) handleInteractionWeComMenuSync(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := flowpan.SyncWeComMenu(ctx); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, nil, "企业微信菜单已同步")
}

func (s *server) handleInteractionWeComMenuDelete(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := flowpan.DeleteWeComMenu(ctx); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, nil, "企业微信菜单已删除")
}

func (s *server) handleInteractionTasks(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	tasks, err := flowpan.ListInteractionTasks(limit)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{"tasks": tasks})
}

func (s *server) handleInteractionWeComCallback(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	query := r.URL.Query()
	switch r.Method {
	case http.MethodGet:
		echo, err := flowpan.VerifyWeComURL(query.Get("msg_signature"), query.Get("timestamp"), query.Get("nonce"), query.Get("echostr"))
		if err != nil {
			s.appendRuntimeLog("[interaction][wecom] verify failed: %v", err)
			writeAPIBadRequestErr(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(echo))
	case http.MethodPost:
		body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		msg, err := flowpan.ParseWeComCallback(query.Get("msg_signature"), query.Get("timestamp"), query.Get("nonce"), body)
		if err != nil {
			s.appendRuntimeLog("[interaction][wecom] callback parse failed: %v", err)
			writeAPIBadRequestErr(w, err)
			return
		}
		if strings.TrimSpace(msg.Text) != "" {
			go s.processInteractionInbound(msg)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("success"))
	default:
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (s *server) syncTelegramPoller() {
	flowpan, err := s.flowpanService()
	if err != nil {
		s.stopTelegramPoller()
		return
	}
	cfg := flowpan.Config()
	if cfg.InteractionTelegramEnabled && cfg.InteractionTelegramPollEnabled && strings.TrimSpace(cfg.InteractionTelegramBotToken) != "" {
		s.startTelegramPoller()
		return
	}
	s.stopTelegramPoller()
}

func (s *server) syncWeComMenuOnStart() {
	s.runtime.goRun(func(parent context.Context) {
		flowpan, err := s.flowpanService()
		if err != nil {
			s.appendRuntimeLog("[interaction][wecom] menu startup sync skipped: %v", err)
			return
		}
		if !flowpan.WeComMenuReady() {
			return
		}
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		if err := flowpan.SyncWeComMenu(ctx); err != nil {
			s.appendRuntimeLog("[interaction][wecom] menu startup sync failed: %v", err)
			return
		}
		s.appendRuntimeLog("[interaction][wecom] menu startup synced")
	})
}

func (s *server) startTelegramPoller() bool {
	flowpan, err := s.flowpanService()
	if err != nil {
		return false
	}
	cfg := flowpan.Config()
	token := strings.TrimSpace(cfg.InteractionTelegramBotToken)
	if !cfg.InteractionTelegramEnabled || !cfg.InteractionTelegramPollEnabled || token == "" {
		return false
	}
	s.telegramPollMu.Lock()
	if s.telegramPollCancel != nil && s.telegramPollToken == token {
		s.telegramPollMu.Unlock()
		return true
	}
	if s.telegramPollCancel != nil {
		s.telegramPollCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.telegramPollCancel = cancel
	s.telegramPollToken = token
	s.telegramPollLastConflictLog = time.Time{}
	s.telegramPollLastFailureLog = time.Time{}
	s.telegramPollMu.Unlock()
	go s.runTelegramPoller(ctx)
	return true
}

func (s *server) stopTelegramPoller() {
	s.telegramPollMu.Lock()
	cancel := s.telegramPollCancel
	s.telegramPollCancel = nil
	s.telegramPollToken = ""
	s.telegramPollLastConflictLog = time.Time{}
	s.telegramPollLastFailureLog = time.Time{}
	s.telegramPollMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *server) runTelegramPoller(ctx context.Context) {
	s.appendRuntimeLog("[interaction][tg] poll started")
	flowpan, err := s.flowpanService()
	if err != nil {
		s.appendRuntimeLog("[interaction][tg] poll init failed: %v", err)
		return
	}
	for ctx.Err() == nil {
		if err := flowpan.PrepareTelegramPolling(ctx); err == nil {
			break
		} else if s.shouldLogTelegramPollFailure() {
			s.appendRuntimeLog("[interaction][tg] poll init failed: %v", err)
		}
		sleepTelegramPoll(ctx, 10*time.Second)
	}
	if ctx.Err() != nil {
		s.appendRuntimeLog("[interaction][tg] poll stopped")
		return
	}
	s.resetTelegramPollErrorLogs()
	if err := flowpan.SyncTelegramCommands(ctx); err != nil {
		s.appendRuntimeLog("[interaction][tg] 菜单同步失败: %v", err)
	} else {
		s.appendRuntimeLog("[interaction][tg] 菜单已同步")
	}
	offset := flowpan.TelegramLastUpdateID() + 1
	for ctx.Err() == nil {
		updates, err := flowpan.TelegramGetUpdates(ctx, offset, 25)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			if isTelegramPollConflict(err) {
				if s.shouldLogTelegramPollConflict() {
					s.appendRuntimeLog("[interaction][tg] 轮询冲突：检测到同一 Bot 已被其它实例轮询，60 秒后重试")
				}
				sleepTelegramPoll(ctx, 60*time.Second)
				continue
			}
			if isTelegramPollTransient(err) {
				sleepTelegramPoll(ctx, 2*time.Second)
				continue
			}
			if s.shouldLogTelegramPollFailure() {
				s.appendRuntimeLog("[interaction][tg] 轮询失败: %v", err)
			}
			sleepTelegramPoll(ctx, 10*time.Second)
			continue
		}
		s.resetTelegramPollErrorLogs()
		for _, update := range updates {
			if update.UpdateID >= offset {
				offset = update.UpdateID + 1
			}
			flowpan.SaveTelegramLastUpdateID(update.UpdateID)
			if update.Message != nil {
				if msg, ok := telegramInboundMessage(update.Message); ok {
					go s.processInteractionInbound(msg)
				}
			}
		}
	}
	s.appendRuntimeLog("[interaction][tg] poll stopped")
}

func isTelegramPollTransient(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func telegramInboundMessage(message *service.InteractionTelegramMessage) (service.InteractionInboundMessage, bool) {
	if message == nil {
		return service.InteractionInboundMessage{}, false
	}
	text := firstNonEmptyString(message.Text, message.Caption)
	if strings.TrimSpace(text) == "" {
		return service.InteractionInboundMessage{}, false
	}
	sender := ""
	if message.From != nil {
		sender = strconv.FormatInt(message.From.ID, 10)
	}
	return service.InteractionInboundMessage{
		Channel: "telegram",
		Sender:  sender,
		ChatID:  strconv.FormatInt(message.Chat.ID, 10),
		Text:    text,
	}, true
}

func isTelegramPollConflict(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "conflict") || strings.Contains(msg, "terminated by other getupdates")
}

func (s *server) shouldLogTelegramPollConflict() bool {
	return s.shouldLogTelegramPollError(true, 5*time.Minute)
}

func (s *server) shouldLogTelegramPollFailure() bool {
	return s.shouldLogTelegramPollError(false, time.Minute)
}

func (s *server) shouldLogTelegramPollError(conflict bool, interval time.Duration) bool {
	now := time.Now()
	s.telegramPollMu.Lock()
	defer s.telegramPollMu.Unlock()
	last := s.telegramPollLastFailureLog
	if conflict {
		last = s.telegramPollLastConflictLog
	}
	if !last.IsZero() && now.Sub(last) < interval {
		return false
	}
	if conflict {
		s.telegramPollLastConflictLog = now
	} else {
		s.telegramPollLastFailureLog = now
	}
	return true
}

func (s *server) resetTelegramPollErrorLogs() {
	s.telegramPollMu.Lock()
	s.telegramPollLastConflictLog = time.Time{}
	s.telegramPollLastFailureLog = time.Time{}
	s.telegramPollMu.Unlock()
}

func sleepTelegramPoll(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (s *server) processInteractionInbound(msg service.InteractionInboundMessage) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
	defer cancel()
	unlockSession := s.lockInteractionSession(msg)
	defer unlockSession()
	if !s.acquireInteractionTaskSlot(ctx) {
		s.appendRuntimeLog("[interaction] task dropped channel=%s sender=%s reason=queue-timeout", msg.Channel, msg.Sender)
		return
	}
	defer s.releaseInteractionTaskSlot()

	flowpan, err := s.flowpanService()
	if err != nil {
		s.appendRuntimeLog("[interaction] init failed channel=%s sender=%s err=%v", msg.Channel, msg.Sender, err)
		return
	}
	var task service.InteractionTask
	if service.IsInteractionStatusCommand(msg.Text) {
		statusText := formatDashboardInteractionStatus(s.collectDashboardDataForInteraction(ctx))
		task, err = flowpan.ProcessInteractionStatusMessage(ctx, msg, statusText)
	} else if service.IsInteractionFullSyncCommand(msg.Text) {
		task, err = flowpan.ProcessInteractionFullSyncMessage(ctx, msg, s.baseURL, func(runCtx context.Context, baseURL string) (service.StrmGenerateResult, error) {
			if !s.beginStrmTask(strmTask115Generate) {
				return service.StrmGenerateResult{}, fmt.Errorf("115 STRM 全量同步正在运行")
			}
			defer s.endStrmTask(strmTask115Generate)
			s.appendRuntimeLog("[strm] interaction full sync start")
			result, runErr := flowpan.GenerateStrm(runCtx, baseURL)
			if runErr != nil {
				s.appendRuntimeLog("[strm] interaction full sync failed: %v", runErr)
				s.notifyInteractionEvent(service.NotifyManualStrmFullFailed(runErr))
				return result, runErr
			}
			for _, item := range result.Details {
				s.appendRuntimeLog("[strm][%s] path=%s reason=%s", item.Status, item.Path, item.Reason)
			}
			result.Details = nil
			s.appendRuntimeLog("[strm] interaction full sync done total=%d generated=%d reused=%d skipped=%d failed=%d removed=%d", result.Total, result.Generated, result.Reused, result.Skipped, result.Failed, result.Removed)
			s.notifyInteractionEvent(service.NotifyManualStrmFullDone(result))
			s.clearDashboardStrmCache()
			return result, nil
		})
	} else if service.IsInteractionEventIncrementalCommand(msg.Text) {
		task, err = flowpan.ProcessInteractionEventIncrementalMessage(ctx, msg, s.baseURL, func(runCtx context.Context, baseURL string) (service.IncrementalSyncResult, error) {
			s.appendRuntimeLog("[strm] interaction incremental sync start")
			result, runErr := s.runIncrementalSync(runCtx, baseURL, false)
			if runErr != nil {
				s.appendRuntimeLog("[strm] interaction incremental sync failed: %v", runErr)
				return result, runErr
			}
			for _, item := range result.Details {
				s.appendRuntimeLog("[strm-incremental][%s] path=%s reason=%s", item.Status, item.Path, item.Reason)
			}
			result.Details = nil
			s.appendRuntimeLog("[strm] interaction incremental sync done events=%d directories=%d generated=%d reused=%d downloaded=%d download_reused=%d removed=%d failed=%d initialized=%t", result.Events, result.Directories, result.Generated, result.Reused, result.Downloaded, result.DownloadReused, result.Removed, result.Failed, result.Initialized)
			s.clearDashboardStrmCache()
			return result, nil
		})
	} else if service.InteractionTextLooksLikeLinkTask(msg.Text) {
		task, err = flowpan.ProcessInteractionMessage(ctx, msg, s.baseURL)
	} else {
		task, err = flowpan.ProcessInteractionMessage(ctx, msg, s.baseURL)
	}
	if err != nil {
		s.appendRuntimeLog("[interaction] task failed id=%d channel=%s sender=%s err=%v", task.ID, msg.Channel, msg.Sender, err)
		return
	}
	s.appendRuntimeLog("[interaction] task done id=%d channel=%s sender=%s status=%s", task.ID, msg.Channel, msg.Sender, task.Status)
}

func (s *server) lockInteractionSession(msg service.InteractionInboundMessage) func() {
	key := interactionSessionLockKey(msg)
	s.interactionSessionMu.Lock()
	lock := s.interactionSessionLocks[key]
	if lock == nil {
		lock = &sync.Mutex{}
		s.interactionSessionLocks[key] = lock
	}
	s.interactionSessionMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

func interactionSessionLockKey(msg service.InteractionInboundMessage) string {
	channel := strings.TrimSpace(msg.Channel)
	if channel == "" {
		channel = "unknown"
	}
	switch channel {
	case "telegram":
		if chatID := strings.TrimSpace(msg.ChatID); chatID != "" {
			return channel + ":" + chatID
		}
	case "wecom":
		if sender := strings.TrimSpace(msg.Sender); sender != "" {
			return channel + ":" + sender
		}
	}
	if sender := strings.TrimSpace(msg.Sender); sender != "" {
		return channel + ":" + sender
	}
	return channel + ":default"
}

func (s *server) acquireInteractionTaskSlot(ctx context.Context) bool {
	if s.interactionTaskSem == nil {
		return true
	}
	select {
	case s.interactionTaskSem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *server) releaseInteractionTaskSlot() {
	if s.interactionTaskSem == nil {
		return
	}
	select {
	case <-s.interactionTaskSem:
	default:
	}
}

func (s *server) notifyInteractionEvent(event service.InteractionNotifyEvent) {
	go func() {
		flowpan, err := s.flowpanService()
		if err != nil {
			s.appendRuntimeLog("[notify] init failed: %v", err)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		flowpan.Notify(ctx, event)
	}()
}
