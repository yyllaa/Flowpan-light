package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (f *Flowpan) ListInteractionTasks(limit int) ([]InteractionTask, error) {
	return listInteractionTasks(f.paths, limit)
}

func IsInteractionStatusCommand(text string) bool {
	command := normalizeInteractionCommand(text)
	if command == "" {
		return false
	}
	lower := strings.ToLower(command)
	lower = strings.TrimSpace(strings.TrimLeft(lower, " :："))
	switch lower {
	case "状态", "仪表盘", "系统状态", "服务状态", "status", "dashboard":
		return true
	}
	for _, prefix := range []string{"flowpan", "fp"} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(command[len(prefix):]), " :："))
			switch strings.ToLower(rest) {
			case "状态", "仪表盘", "系统状态", "服务状态", "status", "dashboard":
				return true
			}
		}
	}
	return false
}

func IsInteractionEventIncrementalCommand(text string) bool {
	command := normalizeInteractionCommand(text)
	if command == "" {
		return false
	}
	lower := strings.ToLower(command)
	compact := strings.ToLower(strings.Join(strings.Fields(command), ""))
	switch lower {
	case "eventsync", "incremental", "strmincremental":
		return true
	}
	switch compact {
	case "事件增量", "增量", "strm增量", "strm事件增量", "事件同步", "增量同步", "eventsync", "incremental", "strmincremental":
		return true
	}
	for _, prefix := range []string{"flowpan", "fp", "strm"} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(command[len(prefix):]), " :："))
			if rest != "" && IsInteractionEventIncrementalCommand(rest) {
				return true
			}
		}
	}
	return false
}

func IsInteractionFullSyncCommand(text string) bool {
	command := normalizeInteractionCommand(text)
	if command == "" {
		return false
	}
	lower := strings.ToLower(command)
	compact := strings.ToLower(strings.Join(strings.Fields(command), ""))
	switch lower {
	case "full", "fullsync", "strmfull", "strmfullsync":
		return true
	}
	switch compact {
	case "全量", "全量同步", "strm全量", "strm全量同步", "full", "fullsync", "strmfull", "strmfullsync":
		return true
	}
	for _, prefix := range []string{"flowpan", "fp", "strm"} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(command[len(prefix):]), " :："))
			if rest != "" && IsInteractionFullSyncCommand(rest) {
				return true
			}
		}
	}
	return false
}

func (f *Flowpan) ProcessInteractionStatusMessage(ctx context.Context, msg InteractionInboundMessage, statusText string) (InteractionTask, error) {
	cfg := f.Config()
	msg.Channel = strings.TrimSpace(msg.Channel)
	msg.Sender = strings.TrimSpace(msg.Sender)
	msg.ChatID = strings.TrimSpace(msg.ChatID)
	msg.Text = strings.TrimSpace(msg.Text)
	if msg.Text == "" {
		return InteractionTask{}, errors.New("消息内容为空")
	}
	if strings.TrimSpace(msg.Channel) == "wecom" && len(msg.DeptIDs) == 0 && interactionNeedsDeptLookup(cfg.InteractionWeComAllowed) {
		msg.DeptIDs = f.wecomUserDeptIDs(ctx, msg.Sender)
	}
	targetPath := f.interactionTransferTargetPath()
	if targetPath == "" {
		targetPath = defaultLinkTransferTargetPath
	}
	if !f.interactionAllowed(msg) {
		task, _ := createInteractionTask(f.paths, InteractionTask{
			Channel:    msg.Channel,
			Sender:     msg.Sender,
			RawText:    msg.Text,
			TargetPath: targetPath,
			Status:     interactionStatusSkipped,
			Stage:      "auth",
			Message:    "发送人不在白名单",
		})
		f.log("[interaction] blocked channel=%s sender=%s", msg.Channel, msg.Sender)
		return task, errors.New("发送人不在白名单")
	}
	statusText = strings.TrimSpace(statusText)
	if statusText == "" {
		statusText = "仪表盘状态暂不可用"
	}
	task, err := createInteractionTask(f.paths, InteractionTask{
		Channel:    msg.Channel,
		Sender:     msg.Sender,
		RawText:    msg.Text,
		TargetPath: targetPath,
		Status:     interactionStatusRunning,
		Stage:      "dashboard_status",
		Message:    "开始获取仪表盘状态",
	})
	if err != nil {
		return InteractionTask{}, err
	}
	if err := f.sendInteractionDirectMessage(ctx, msg, statusText); err != nil {
		task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusFailed, "dashboard_status", "发送仪表盘状态失败："+err.Error(), 0, "", err.Error(), "", "")
		return task, err
	}
	task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusSuccess, "done", "仪表盘状态已发送", 0, interactionResultModeTool, "", "", "")
	return task, nil
}

type InteractionIncrementalRunner func(context.Context, string) (IncrementalSyncResult, error)
type InteractionFullSyncRunner func(context.Context, string) (StrmGenerateResult, error)

const (
	interactionRecyclePreviewCommand = "__flowpan_recycle_preview__"
	interactionRecycleConfirmCommand = "确认清理回收站"
	interactionRecycleSessionTTL     = 15 * time.Minute
)

type interactionRecycleSession struct {
	CreatedAt int64    `json:"created_at"`
	Days      int      `json:"days"`
	Accounts  []string `json:"accounts"`
	Matched   int      `json:"matched"`
}

func (f *Flowpan) ProcessInteractionEventIncrementalMessage(ctx context.Context, msg InteractionInboundMessage, baseURL string, run InteractionIncrementalRunner) (InteractionTask, error) {
	cfg := f.Config()
	msg.Channel = strings.TrimSpace(msg.Channel)
	msg.Sender = strings.TrimSpace(msg.Sender)
	msg.ChatID = strings.TrimSpace(msg.ChatID)
	msg.Text = strings.TrimSpace(msg.Text)
	if msg.Text == "" {
		return InteractionTask{}, errors.New("消息内容为空")
	}
	if run == nil {
		return InteractionTask{}, errors.New("事件增量执行器未配置")
	}
	if strings.TrimSpace(msg.Channel) == "wecom" && len(msg.DeptIDs) == 0 && interactionNeedsDeptLookup(cfg.InteractionWeComAllowed) {
		msg.DeptIDs = f.wecomUserDeptIDs(ctx, msg.Sender)
	}
	targetPath := f.interactionTransferTargetPath()
	if targetPath == "" {
		targetPath = defaultLinkTransferTargetPath
	}
	if !f.interactionAllowed(msg) {
		task, _ := createInteractionTask(f.paths, InteractionTask{
			Channel:    msg.Channel,
			Sender:     msg.Sender,
			RawText:    msg.Text,
			TargetPath: targetPath,
			Status:     interactionStatusSkipped,
			Stage:      "auth",
			Message:    "发送人不在白名单",
		})
		f.log("[interaction] blocked channel=%s sender=%s", msg.Channel, msg.Sender)
		return task, errors.New("发送人不在白名单")
	}
	task, err := createInteractionTask(f.paths, InteractionTask{
		Channel:    msg.Channel,
		Sender:     msg.Sender,
		RawText:    msg.Text,
		TargetPath: targetPath,
		Status:     interactionStatusRunning,
		Stage:      "strm_incremental",
		Message:    "事件增量同步开始",
	})
	if err != nil {
		return InteractionTask{}, err
	}
	_ = f.sendInteractionDirectMessage(ctx, msg, "事件增量正在执行")
	result, err := run(ctx, baseURL)
	if err != nil {
		task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusFailed, "strm_incremental", "事件增量同步失败："+err.Error(), 0, "", err.Error(), "", "")
		_ = f.sendInteractionDirectMessage(ctx, msg, formatInteractionEventIncrementalReply("失败", result, err))
		return task, err
	}
	status := "完成"
	if result.Initialized {
		status = "增量基线已建立"
	}
	message := formatInteractionEventIncrementalMessage(status, result)
	task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusSuccess, "done", message, 0, interactionResultModeTool, "", "", jsonCompact(result))
	_ = f.sendInteractionDirectMessage(ctx, msg, formatInteractionEventIncrementalReply(status, result, nil))
	return task, nil
}

func (f *Flowpan) ProcessInteractionFullSyncMessage(ctx context.Context, msg InteractionInboundMessage, baseURL string, run InteractionFullSyncRunner) (InteractionTask, error) {
	cfg := f.Config()
	msg.Channel = strings.TrimSpace(msg.Channel)
	msg.Sender = strings.TrimSpace(msg.Sender)
	msg.ChatID = strings.TrimSpace(msg.ChatID)
	msg.Text = strings.TrimSpace(msg.Text)
	if msg.Text == "" {
		return InteractionTask{}, errors.New("消息内容为空")
	}
	if run == nil {
		return InteractionTask{}, errors.New("全量同步执行器未配置")
	}
	if strings.TrimSpace(msg.Channel) == "wecom" && len(msg.DeptIDs) == 0 && interactionNeedsDeptLookup(cfg.InteractionWeComAllowed) {
		msg.DeptIDs = f.wecomUserDeptIDs(ctx, msg.Sender)
	}
	targetPath := f.interactionTransferTargetPath()
	if targetPath == "" {
		targetPath = defaultLinkTransferTargetPath
	}
	if !f.interactionAllowed(msg) {
		task, _ := createInteractionTask(f.paths, InteractionTask{Channel: msg.Channel, Sender: msg.Sender, RawText: msg.Text, TargetPath: targetPath, Status: interactionStatusSkipped, Stage: "auth", Message: "发送人不在白名单"})
		f.log("[interaction] blocked channel=%s sender=%s", msg.Channel, msg.Sender)
		return task, errors.New("发送人不在白名单")
	}
	task, err := createInteractionTask(f.paths, InteractionTask{Channel: msg.Channel, Sender: msg.Sender, RawText: msg.Text, TargetPath: targetPath, Status: interactionStatusRunning, Stage: "strm_full", Message: "全量同步开始"})
	if err != nil {
		return InteractionTask{}, err
	}
	_ = f.sendInteractionDirectMessage(ctx, msg, "全量同步正在执行")
	result, err := run(ctx, baseURL)
	if err != nil {
		task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusFailed, "strm_full", "全量同步失败："+err.Error(), 0, "", err.Error(), "", "")
		_ = f.sendInteractionDirectMessage(ctx, msg, "全量同步失败\n错误："+err.Error())
		return task, err
	}
	message := formatInteractionFullSyncMessage(result)
	task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusSuccess, "done", message, 0, interactionResultModeTool, "", "", jsonCompact(result))
	_ = f.sendInteractionDirectMessage(ctx, msg, message)
	return task, nil
}

func (f *Flowpan) ProcessInteractionMessage(ctx context.Context, msg InteractionInboundMessage, baseURL string) (InteractionTask, error) {
	cfg := f.Config()
	msg.Channel = strings.TrimSpace(msg.Channel)
	msg.Sender = strings.TrimSpace(msg.Sender)
	msg.ChatID = strings.TrimSpace(msg.ChatID)
	msg.Text = strings.TrimSpace(msg.Text)
	if msg.Text == "" {
		return InteractionTask{}, errors.New("消息内容为空")
	}
	if strings.TrimSpace(msg.Channel) == "wecom" && len(msg.DeptIDs) == 0 && interactionNeedsDeptLookup(cfg.InteractionWeComAllowed) {
		msg.DeptIDs = f.wecomUserDeptIDs(ctx, msg.Sender)
	}
	if !f.interactionAllowed(msg) {
		task, _ := createInteractionTask(f.paths, InteractionTask{
			Channel:    msg.Channel,
			Sender:     msg.Sender,
			RawText:    msg.Text,
			TargetPath: f.interactionTransferTargetPath(),
			Status:     interactionStatusSkipped,
			Stage:      "auth",
			Message:    "发送人不在白名单",
		})
		f.log("[interaction] blocked channel=%s sender=%s", msg.Channel, msg.Sender)
		return task, errors.New("发送人不在白名单")
	}
	if task, handled, err := f.processInteractionRecycleMessage(ctx, msg); handled {
		return task, err
	}
	if !InteractionTextLooksLikeLinkTask(msg.Text) {
		if task, handled, err := f.processInteractionRE0Message(ctx, msg, baseURL); handled {
			return task, err
		}
	}
	return f.processInteractionTransfer(ctx, msg, baseURL, msg.Text)
}

func (f *Flowpan) processInteractionRecycleMessage(ctx context.Context, msg InteractionInboundMessage) (InteractionTask, bool, error) {
	command := strings.TrimSpace(msg.Text)
	if command != interactionRecyclePreviewCommand && command != interactionRecycleConfirmCommand {
		return InteractionTask{}, false, nil
	}
	schedule := f.GetPluginScheduleConfig().Recycle
	if f.Config().Plugin115RecycleEnabled == false {
		return f.completeInteractionRecycleTask(ctx, msg, "回收站清理插件未启用，请先在辅助插件中启用并配置规则。", interactionStatusSkipped, "recycle"), true, nil
	}
	if len(schedule.Accounts) == 0 {
		return f.completeInteractionRecycleTask(ctx, msg, "回收站清理未配置账号，请先在辅助插件中配置清理账号。", interactionStatusSkipped, "recycle"), true, nil
	}
	if command == interactionRecycleConfirmCommand {
		session, ok := f.loadInteractionRecycleSession(msg)
		if !ok {
			return f.completeInteractionRecycleTask(ctx, msg, "没有可确认的回收站预览。请先点击“回收站清理”。", interactionStatusSkipped, "recycle_confirm"), true, nil
		}
		task, err := createInteractionTask(f.paths, InteractionTask{
			Channel: msg.Channel, Sender: msg.Sender, RawText: msg.Text, TargetPath: f.interactionTransferTargetPath(),
			Status: interactionStatusRunning, Stage: "recycle_clean", Message: "开始清理 115 回收站",
		})
		if err != nil {
			return InteractionTask{}, true, err
		}
		_ = f.sendInteractionDirectMessage(ctx, msg, "正在清理回收站")
		result, err := f.Clean115RecycleAccountsWithPasswords(ctx, session.Days, RecycleCleanPasswords{Main: schedule.MainPassword, Sub: schedule.SubPassword}, session.Accounts)
		if err != nil {
			task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusFailed, "recycle_clean", "回收站清理失败："+err.Error(), 0, "", err.Error(), "", "")
			_ = f.sendInteractionDirectMessage(ctx, msg, "回收站清理失败："+err.Error())
			return task, true, err
		}
		message := RecycleCleanMessage(result)
		task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusSuccess, "done", message, 0, interactionResultModeTool, "", "", jsonCompact(result))
		_ = f.sendInteractionDirectMessage(ctx, msg, message)
		return task, true, nil
	}

	task, err := createInteractionTask(f.paths, InteractionTask{
		Channel: msg.Channel, Sender: msg.Sender, RawText: msg.Text, TargetPath: f.interactionTransferTargetPath(),
		Status: interactionStatusRunning, Stage: "recycle_preview", Message: "正在预览 115 回收站",
	})
	if err != nil {
		return InteractionTask{}, true, err
	}
	matched := 0
	for _, account := range schedule.Accounts {
		preview, previewErr := f.Preview115Recycle(ctx, schedule.Days, account)
		if previewErr != nil {
			task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusFailed, "recycle_preview", "回收站预览失败："+previewErr.Error(), 0, "", previewErr.Error(), "", "")
			_ = f.sendInteractionDirectMessage(ctx, msg, "回收站预览失败："+previewErr.Error())
			return task, true, previewErr
		}
		matched += preview.Matched
	}
	session := interactionRecycleSession{CreatedAt: time.Now().Unix(), Days: schedule.Days, Accounts: schedule.Accounts, Matched: matched}
	if err := saveInteractionState(f.paths, interactionRecycleSessionKey(msg), jsonCompact(session)); err != nil {
		return task, true, err
	}
	message := fmt.Sprintf("回收站预览完成：按当前规则可清理 %d 项。回复“%s”可在 15 分钟内执行清理。", matched, interactionRecycleConfirmCommand)
	task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusSuccess, "preview", message, 0, interactionResultModeTool, "", "", jsonCompact(session))
	_ = f.sendInteractionDirectMessage(ctx, msg, message)
	return task, true, nil
}

func (f *Flowpan) completeInteractionRecycleTask(ctx context.Context, msg InteractionInboundMessage, message string, status string, stage string) InteractionTask {
	task, _ := createInteractionTask(f.paths, InteractionTask{
		Channel: msg.Channel, Sender: msg.Sender, RawText: msg.Text, TargetPath: f.interactionTransferTargetPath(),
		Status: status, Stage: stage, Message: message,
	})
	_ = f.sendInteractionDirectMessage(ctx, msg, message)
	return task
}

func (f *Flowpan) loadInteractionRecycleSession(msg InteractionInboundMessage) (interactionRecycleSession, bool) {
	var session interactionRecycleSession
	if err := json.Unmarshal([]byte(loadInteractionState(f.paths, interactionRecycleSessionKey(msg))), &session); err != nil || session.CreatedAt == 0 || len(session.Accounts) == 0 {
		return interactionRecycleSession{}, false
	}
	if time.Since(time.Unix(session.CreatedAt, 0)) > interactionRecycleSessionTTL {
		return interactionRecycleSession{}, false
	}
	return session, true
}

func interactionRecycleSessionKey(msg InteractionInboundMessage) string {
	channel := strings.ToLower(strings.TrimSpace(msg.Channel))
	target := strings.TrimSpace(msg.Sender)
	if channel == "telegram" && strings.TrimSpace(msg.ChatID) != "" {
		target = strings.TrimSpace(msg.ChatID)
	}
	return "recycle:session:" + channel + ":" + target
}

func InteractionTextLooksLikeLinkTask(text string) bool {
	parsed := ParseLinkTransferText(text)
	return len(parsed.Shares) > 0 || len(parsed.Offline) > 0
}

func normalizeInteractionCommand(text string) string {
	text = strings.TrimSpace(text)
	text = strings.TrimLeft(text, "/／")
	if text == "" {
		return ""
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return text
	}
	for len(fields) > 0 && strings.HasPrefix(fields[0], "@") {
		fields = fields[1:]
	}
	if len(fields) == 0 {
		return ""
	}
	text = strings.Join(fields, " ")
	if at := strings.Index(fields[0], "@"); at > 0 {
		fields[0] = fields[0][:at]
		text = strings.Join(fields, " ")
	}
	return strings.TrimSpace(text)
}

func (f *Flowpan) processInteractionTransfer(ctx context.Context, msg InteractionInboundMessage, baseURL string, text string) (InteractionTask, error) {
	text = strings.TrimSpace(text)
	parsed := ParseLinkTransferText(text)
	if len(parsed.Shares) == 0 && len(parsed.Offline) == 0 {
		task, _ := createInteractionTask(f.paths, InteractionTask{
			Channel:    msg.Channel,
			Sender:     msg.Sender,
			RawText:    text,
			TargetPath: f.interactionTransferTargetPath(),
			Status:     interactionStatusSkipped,
			Stage:      "parse",
			Message:    "未识别到可处理的 115 分享、磁力、ed2k、http/ftp 链接",
		})
		_ = f.sendInteractionDirectMessage(ctx, msg, "未识别到可处理的链接。请发送 115 分享、磁力、ed2k、http/ftp 链接。")
		return task, errors.New("未识别到可处理的链接")
	}
	parsedJSON := jsonCompact(parsed)
	targetPath := f.interactionTransferTargetPath()
	if targetPath == "" {
		targetPath = defaultLinkTransferTargetPath
	}
	task, err := createInteractionTask(f.paths, InteractionTask{
		Channel:    msg.Channel,
		Sender:     msg.Sender,
		RawText:    text,
		ParsedJSON: parsedJSON,
		TargetPath: targetPath,
		Status:     interactionStatusRunning,
		Stage:      "transfer",
		Message:    "开始处理链接",
	})
	if err != nil {
		return InteractionTask{}, err
	}
	_ = f.sendInteractionDirectMessage(ctx, msg, formatInteractionLinkTaskDirectReply(task))
	f.log("[interaction] start task=%d channel=%s sender=%s target=%s", task.ID, msg.Channel, msg.Sender, targetPath)

	result, err := f.SubmitLinkTransfer(ctx, LinkTransferInput{
		Text:         text,
		TargetPath:   targetPath,
		RemoveRepeat: true,
		AutoOrganize: true,
	})
	linkTaskID := firstLinkTransferTaskID(result.Tasks)
	if linkTaskID > 0 {
		task.LinkTransferTaskID = linkTaskID
	}
	if err != nil {
		task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusFailed, "transfer", "转存失败："+err.Error(), linkTaskID, "", err.Error(), "", "")
		_ = f.sendInteractionDirectMessage(ctx, msg, formatInteractionLinkTaskDirectReply(task))
		return task, err
	}
	transferParts := []string{}
	if result.Success > 0 {
		transferParts = append(transferParts, fmt.Sprintf("成功 %d", result.Success))
	}
	if result.Failed > 0 {
		transferParts = append(transferParts, fmt.Sprintf("失败 %d", result.Failed))
	}
	if result.Skipped > 0 {
		transferParts = append(transferParts, fmt.Sprintf("跳过 %d", result.Skipped))
	}
	if len(transferParts) == 0 {
		transferParts = append(transferParts, "无变化")
	}
	transferMsg := "转存" + strings.Join(transferParts, "，")
	if result.Failed > 0 {
		if details := formatLinkTransferFailureDetails(result.Tasks); details != "" {
			transferMsg += "；失败项：" + details
		}
	}
	task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusRunning, "organize", transferMsg, linkTaskID, "", "", "", "")
	if result.OrganizeQueued && result.OrganizeTask != nil {
		if err := f.RunLinkTransferOrganizeTask(ctx, result.OrganizeTask.ID, result.OrganizeTask.TargetPath, result.OrganizeWaitOffline); err != nil {
			task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusFailed, "organize", "整理失败："+err.Error(), linkTaskID, "", err.Error(), "", "")
			if organizeTask, getErr := getLinkTransferTaskByID(f.paths, result.OrganizeTask.ID); getErr == nil && strings.TrimSpace(organizeTask.Message) != "" {
				task.Message = "转存结果：" + transferMsg + "；" + organizeTask.Message
			}
			_ = f.sendInteractionDirectMessage(ctx, msg, formatInteractionLinkTaskDirectReply(task))
			return task, err
		}
		if organizeTask, getErr := getLinkTransferTaskByID(f.paths, result.OrganizeTask.ID); getErr == nil {
			task, _ = updateInteractionTask(f.paths, task.ID, interactionStatusRunning, "strm", organizeTask.Message, linkTaskID, "", "", jsonCompact(organizeTask), "")
			result.OrganizeError = organizeTask.Message
		}
	}
	strmResult, strmErr := f.SyncIncrementalFromEvents(ctx, baseURL)
	strmJSON := ""
	var strmMessage string
	if strmErr != nil {
		strmMessage = "STRM 增量失败：" + strmErr.Error()
		if details := formatStrmFailureDetails(strmResult.Details); details != "" {
			strmMessage += "；失败项：" + details
		}
	} else {
		strmJSON = jsonCompact(strmResult)
		if strmResult.Initialized {
			strmMessage = "STRM 增量基线已建立"
		} else {
			strmParts := []string{}
			if strmResult.Generated > 0 {
				strmParts = append(strmParts, fmt.Sprintf("生成 %d", strmResult.Generated))
			}
			if strmResult.Removed > 0 {
				strmParts = append(strmParts, fmt.Sprintf("删除 %d", strmResult.Removed))
			}
			if strmResult.Failed > 0 {
				strmParts = append(strmParts, fmt.Sprintf("失败 %d", strmResult.Failed))
			}
			if len(strmParts) == 0 {
				strmParts = append(strmParts, "无变化")
			}
			strmMessage = "STRM 增量完成：" + strings.Join(strmParts, "，")
			if details := formatStrmFailureDetails(strmResult.Details); details != "" {
				strmMessage += "；失败项：" + details
			}
		}
	}
	finalStatus := interactionStatusSuccess
	finalMessage := transferMsg
	if result.OrganizeError != "" {
		finalMessage += "；" + result.OrganizeError
	}
	finalMessage += "；" + strmMessage
	finalErrorReason := ""
	if result.Failed > 0 {
		finalStatus = interactionStatusFailed
		finalErrorReason = fmt.Sprintf("转存失败 %d", result.Failed)
	}
	if strmErr != nil {
		finalStatus = interactionStatusFailed
		finalErrorReason = strmErr.Error()
	}
	task, _ = updateInteractionTask(f.paths, task.ID, finalStatus, "done", finalMessage, linkTaskID, interactionResultModeTool, finalErrorReason, task.OrganizeJSON, strmJSON)
	_ = f.sendInteractionDirectMessage(ctx, msg, formatInteractionLinkTaskDirectReply(task))
	if strmErr != nil {
		return task, strmErr
	}
	if result.Failed > 0 {
		return task, errors.New(finalErrorReason)
	}
	return task, nil
}

func formatLinkTransferFailureDetails(tasks []LinkTransferTask) string {
	details := make([]string, 0, 3)
	for _, task := range tasks {
		if task.Status != linkTransferStatusFailed {
			continue
		}
		name := strings.TrimSpace(task.ShareName)
		if name == "" {
			name = strings.TrimSpace(task.RawLink)
		}
		if name == "" {
			name = "未命名任务"
		}
		if message := strings.TrimSpace(task.Message); message != "" {
			name += "（" + message + "）"
		}
		details = append(details, name)
		if len(details) == 3 {
			break
		}
	}
	return strings.Join(details, "、")
}

func formatStrmFailureDetails(details []StrmGenerateDetail) string {
	failed := make([]string, 0, 3)
	for _, detail := range details {
		if detail.Status != "failed" {
			continue
		}
		name := strings.TrimSpace(detail.Path)
		if name == "" {
			name = "未命名文件"
		}
		if reason := strings.TrimSpace(detail.Reason); reason != "" {
			name += "（" + reason + "）"
		}
		failed = append(failed, name)
		if len(failed) == 3 {
			break
		}
	}
	return strings.Join(failed, "、")
}

func formatInteractionLinkTaskDirectReply(task InteractionTask) string {
	status := strings.TrimSpace(task.Status)
	stage := strings.TrimSpace(task.Stage)
	message := strings.TrimSpace(task.Message)
	if message == "" {
		message = "链接任务已接收"
	}
	title := "链接任务"
	switch status {
	case interactionStatusRunning, interactionStatusQueued:
		title += "处理中"
	case interactionStatusSuccess:
		title += "完成"
	case interactionStatusFailed:
		title += "失败"
	case interactionStatusSkipped:
		title += "已跳过"
	default:
		if status != "" {
			title += " " + status
		}
	}
	lines := []string{title}
	if task.ID > 0 {
		lines = append(lines, fmt.Sprintf("任务 ID：%d", task.ID))
	}
	if stage != "" {
		lines = append(lines, "阶段："+stage)
	}
	if target := strings.TrimSpace(task.TargetPath); target != "" {
		lines = append(lines, "目标目录："+target)
	}
	if task.LinkTransferTaskID > 0 {
		lines = append(lines, fmt.Sprintf("转存任务 ID：%d", task.LinkTransferTaskID))
	}
	lines = append(lines, "结果："+message)
	if errText := strings.TrimSpace(task.ErrorReason); errText != "" && !strings.Contains(message, errText) {
		lines = append(lines, "错误："+errText)
	}
	return strings.Join(lines, "\n")
}

func formatInteractionEventIncrementalMessage(status string, result IncrementalSyncResult) string {
	status = strings.TrimSpace(status)
	if status == "" {
		status = "完成"
	}
	return fmt.Sprintf("事件增量%s：事件 %d，目录 %d，生成 %d，复用 %d，下载 %d，下载复用 %d，删除 %d，失败 %d",
		status, result.Events, result.Directories, result.Generated, result.Reused, result.Downloaded, result.DownloadReused, result.Removed, result.Failed)
}

func formatInteractionEventIncrementalReply(status string, result IncrementalSyncResult, err error) string {
	status = strings.TrimSpace(status)
	if status == "" {
		status = "完成"
	}
	lines := []string{"事件增量" + status}
	if err != nil {
		lines = append(lines, "结果："+err.Error())
		return strings.Join(lines, "\n")
	}
	if result.Initialized {
		lines = append(lines, "结果：增量基线已建立")
	}
	lines = append(lines,
		fmt.Sprintf("事件：%d", result.Events),
		fmt.Sprintf("目录：%d", result.Directories),
		fmt.Sprintf("生成：%d", result.Generated),
		fmt.Sprintf("复用：%d", result.Reused),
		fmt.Sprintf("下载：%d", result.Downloaded),
		fmt.Sprintf("下载复用：%d", result.DownloadReused),
		fmt.Sprintf("删除：%d", result.Removed),
		fmt.Sprintf("失败：%d", result.Failed),
	)
	return strings.Join(lines, "\n")
}

func formatInteractionFullSyncMessage(result StrmGenerateResult) string {
	return fmt.Sprintf("全量同步完成：总数 %d，写入 %d，复用 %d，下载 %d，下载复用 %d，跳过 %d，删除 %d，失败 %d", result.Total, result.Generated, result.Reused, result.Downloaded, result.DownloadReused, result.Skipped, result.Removed, result.Failed)
}
