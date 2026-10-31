package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

const (
	defaultLinkTransferTargetPath       = "/FlowpanTransfer"
	linkTransferOfflinePollInterval     = 15 * time.Second
	linkTransferOfflinePagesToCheck     = 3
	linkTransferOfflineEmptyPollsToFail = 4
)

type LinkTransferInput struct {
	Text         string   `json:"text"`
	Links        []string `json:"links"`
	TargetPath   string   `json:"target_path"`
	TargetCID    string   `json:"target_cid"`
	RemoveRepeat bool     `json:"remove_repeat"`
	AutoOrganize bool     `json:"auto_organize"`
}

type LinkTransferConfigPayload struct {
	TargetPath   string `json:"target_path"`
	TargetCID    string `json:"target_cid"`
	RemoveRepeat bool   `json:"remove_repeat"`
	AutoOrganize bool   `json:"auto_organize"`
}

type LinkTransferResult struct {
	Parsed              LinkTransferParsed `json:"parsed"`
	Tasks               []LinkTransferTask `json:"tasks"`
	Submitted           int                `json:"submitted"`
	Success             int                `json:"success"`
	Failed              int                `json:"failed"`
	Skipped             int                `json:"skipped"`
	Organize            *OrganizeRunResult `json:"organize,omitempty"`
	OrganizeError       string             `json:"organize_error,omitempty"`
	OrganizeQueued      bool               `json:"organize_queued,omitempty"`
	OrganizeWaitOffline bool               `json:"organize_wait_offline,omitempty"`
	OrganizeTask        *LinkTransferTask  `json:"organize_task,omitempty"`
}

func (f *Flowpan) ListLinkTransferTasks(page int, limit int) (LinkTransferTaskPage, error) {
	return listLinkTransferTasks(f.paths, page, limit)
}

func (f *Flowpan) DeleteLinkTransferTask(id int64) error {
	return deleteLinkTransferTask(f.paths, id)
}

func (f *Flowpan) ClearCompletedLinkTransferTasks() (map[string]any, error) {
	deleted, err := clearCompletedLinkTransferTasks(f.paths)
	if err != nil {
		return nil, err
	}
	f.log("[transfer] cleared completed tasks deleted=%d", deleted)
	return map[string]any{"deleted": deleted}, nil
}

func (f *Flowpan) LinkTransferConfig() LinkTransferConfigPayload {
	cfg := f.Config()
	return LinkTransferConfigPayload{
		TargetPath:   normalizeLinkTransferTargetPath(cfg.TransferTargetPath),
		TargetCID:    strings.TrimSpace(cfg.TransferTargetCID),
		RemoveRepeat: cfg.TransferRemoveRepeat,
		AutoOrganize: cfg.TransferAutoOrganize,
	}
}

func (f *Flowpan) SaveLinkTransferConfig(input LinkTransferConfigPayload) (LinkTransferConfigPayload, error) {
	targetPath := normalizeLinkTransferTargetPath(input.TargetPath)
	targetCID := strings.TrimSpace(input.TargetCID)
	if err := f.updateConfig(func(cfg *core.Config) {
		oldPath := normalizeLinkTransferTargetPath(cfg.TransferTargetPath)
		if targetCID != "" {
			cfg.TransferTargetCID = targetCID
		} else if targetPath != oldPath {
			cfg.TransferTargetCID = ""
		}
		cfg.TransferTargetPath = targetPath
		cfg.TransferRemoveRepeat = input.RemoveRepeat
		cfg.TransferAutoOrganize = input.AutoOrganize
	}); err != nil {
		return LinkTransferConfigPayload{}, err
	}
	return f.LinkTransferConfig(), nil
}

func (f *Flowpan) SubmitLinkTransfer(ctx context.Context, input LinkTransferInput) (LinkTransferResult, error) {
	text := strings.TrimSpace(input.Text + "\n" + strings.Join(input.Links, "\n"))
	parsed := ParseLinkTransferText(text)
	if len(parsed.Shares) == 0 && len(parsed.Offline) == 0 {
		return LinkTransferResult{}, errors.New("未识别到 115 分享、磁力、ed2k 或 http/ftp 链接")
	}
	targetPath, targetCID := f.linkTransferTargetSelection(input)
	result := LinkTransferResult{Parsed: parsed}
	var targetID int64
	targetReady := false
	ensureTarget := func() error {
		if targetReady {
			return nil
		}
		var err error
		targetPath, targetID, err = f.linkTransferTarget(ctx, targetPath, targetCID)
		if err != nil {
			return err
		}
		targetReady = true
		return nil
	}
	for _, share := range parsed.Shares {
		dedupeKey := linkTransferDedupeKey("share115", share.Code, targetPath)
		legacyKey := linkTransferLegacyDedupeKey("share115", share.Code)
		if task, ok := f.skipRepeatedLinkTransfer(dedupeKey, legacyKey, "share_115", share.Link, targetPath, input.RemoveRepeat); ok {
			result.Tasks = append(result.Tasks, task)
			countLinkTransferTask(&result, task)
			continue
		}
		if err := ensureTarget(); err != nil {
			return LinkTransferResult{}, err
		}
		task := f.submit115ShareTransfer(ctx, share, targetPath, targetID, false)
		result.Tasks = append(result.Tasks, task)
		countLinkTransferTask(&result, task)
	}
	pendingOffline := make([]LinkTransferOffline, 0, len(parsed.Offline))
	for _, link := range parsed.Offline {
		dedupeKey := linkTransferDedupeKey(link.Type, link.Link, targetPath)
		legacyKey := linkTransferLegacyDedupeKey(link.Type, link.Link)
		if task, ok := f.skipRepeatedLinkTransfer(dedupeKey, legacyKey, link.Type, link.Link, targetPath, input.RemoveRepeat); ok {
			result.Tasks = append(result.Tasks, task)
			countLinkTransferTask(&result, task)
			continue
		}
		pendingOffline = append(pendingOffline, link)
	}
	var offlineTasks []LinkTransferTask
	if len(pendingOffline) > 0 {
		if err := ensureTarget(); err != nil {
			return LinkTransferResult{}, err
		}
		offlineTasks = f.submit115OfflineTransfers(ctx, pendingOffline, targetPath, targetID, false)
		for _, task := range offlineTasks {
			result.Tasks = append(result.Tasks, task)
			countLinkTransferTask(&result, task)
		}
	}
	result.Submitted = len(result.Tasks)
	result.OrganizeWaitOffline = linkTransferHasSuccessfulOffline(offlineTasks)
	if input.AutoOrganize && result.Success > 0 {
		task, err := f.createLinkTransferOrganizeTask(targetPath)
		if err != nil {
			result.OrganizeError = err.Error()
			f.log("[transfer][organize] queue failed target=%s err=%v", targetPath, err)
		} else {
			result.OrganizeQueued = true
			result.OrganizeTask = &task
			f.log("[transfer][organize] queued task=%d target=%s", task.ID, targetPath)
		}
	}
	f.log("[transfer] done submitted=%d success=%d failed=%d skipped=%d target=%s", result.Submitted, result.Success, result.Failed, result.Skipped, targetPath)
	return result, nil
}

func (f *Flowpan) createLinkTransferOrganizeTask(targetPath string) (LinkTransferTask, error) {
	targetPath = p115.CleanPath(targetPath)
	if targetPath == "" || targetPath == "/" {
		return LinkTransferTask{}, errors.New("自动整理目录不能为空")
	}
	return createLinkTransferTask(f.paths, LinkTransferTask{
		Type:       "organize_115",
		RawLink:    targetPath,
		DedupeKey:  "organize115:" + targetPath + ":" + linkTransferNow(),
		TargetPath: targetPath,
		Status:     linkTransferStatusRunning,
		Message:    "等待后台整理",
		ShareName:  "自动整理",
	})
}

func (f *Flowpan) RunLinkTransferOrganizeTask(ctx context.Context, taskID int64, targetPath string, waitOffline bool) error {
	targetPath = p115.CleanPath(targetPath)
	if taskID <= 0 {
		return errors.New("自动整理任务 ID 无效")
	}
	if targetPath == "" || targetPath == "/" {
		_, _ = updateLinkTransferTask(f.paths, taskID, linkTransferStatusFailed, "自动整理目录不能为空", "自动整理")
		return errors.New("自动整理目录不能为空")
	}
	if waitOffline {
		if err := f.waitLinkTransferOfflineReady(ctx, taskID, targetPath); err != nil {
			_, _ = updateLinkTransferTask(f.paths, taskID, linkTransferStatusFailed, "等待离线下载失败："+err.Error(), "自动整理")
			f.log("[transfer][organize] wait-offline failed task=%d target=%s err=%v", taskID, targetPath, err)
			return err
		}
	}
	_, _ = updateLinkTransferTask(f.paths, taskID, linkTransferStatusRunning, "正在后台整理", "自动整理")
	f.log("[transfer][organize] start task=%d target=%s", taskID, targetPath)
	result, err := f.Run115Organize(ctx, OrganizeConfigPayload{SourcePath: targetPath})
	if err != nil {
		_, _ = updateLinkTransferTask(f.paths, taskID, linkTransferStatusFailed, "整理失败："+err.Error(), "自动整理")
		f.log("[transfer][organize] failed task=%d target=%s err=%v", taskID, targetPath, err)
		return err
	}
	message := formatLinkTransferOrganizeResult(result)
	if result.Failed > 0 {
		err := fmt.Errorf("整理部分失败：失败 %d", result.Failed)
		_, _ = updateLinkTransferTask(f.paths, taskID, linkTransferStatusFailed, message, "自动整理")
		f.log("[transfer][organize] failed task=%d target=%s moved=%d failed=%d", taskID, targetPath, result.Moved, result.Failed)
		return err
	}
	_, _ = updateLinkTransferTask(f.paths, taskID, linkTransferStatusSuccess, message, "自动整理")
	f.log("[transfer][organize] done task=%d target=%s moved=%d failed=%d deferred=%d", taskID, targetPath, result.Moved, result.Failed, result.Deferred)
	return nil
}

func formatLinkTransferOrganizeResult(result OrganizeRunResult) string {
	parts := []string{fmt.Sprintf("扫描 %d", result.Scanned)}
	if result.Moved > 0 {
		parts = append(parts, fmt.Sprintf("移动 %d", result.Moved))
	}
	if result.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("跳过 %d", result.Skipped))
	}
	if result.Redundant > 0 {
		parts = append(parts, fmt.Sprintf("冗余 %d", result.Redundant))
	}
	if result.Deferred > 0 {
		parts = append(parts, fmt.Sprintf("待重试 %d", result.Deferred))
	}
	if result.Failed > 0 {
		parts = append(parts, fmt.Sprintf("失败 %d", result.Failed))
	}
	message := "整理完成：" + strings.Join(parts, "，")
	if result.Failed == 0 {
		return message
	}
	failed := make([]string, 0, 3)
	for _, item := range result.Items {
		if item.Status != "failed" && item.Status != "recognition_pending" {
			continue
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = "未命名文件"
		}
		if detail := strings.TrimSpace(item.Message); detail != "" {
			name += "（" + detail + "）"
		}
		failed = append(failed, name)
		if len(failed) == 3 {
			break
		}
	}
	if len(failed) > 0 {
		message += "；失败项：" + strings.Join(failed, "、")
	}
	return message
}

type linkTransferOfflineState struct {
	Matched  int
	Pending  int
	Finished int
	Failed   int
	Sample   string
}

func (f *Flowpan) waitLinkTransferOfflineReady(ctx context.Context, taskID int64, targetPath string) error {
	targetID, err := f.client.WebDirID(ctx, targetPath)
	if err != nil {
		return err
	}
	emptyPolls := 0
	sawMatched := false
	lastStatusMessage := ""
	updateStatus := func(message string) {
		if message == lastStatusMessage {
			return
		}
		lastStatusMessage = message
		_, _ = updateLinkTransferTask(f.paths, taskID, linkTransferStatusRunning, message, "自动整理")
	}
	for {
		fullCheck := emptyPolls == 0 || sawMatched || emptyPolls+1 >= linkTransferOfflineEmptyPollsToFail
		pagesToCheck := 1
		if fullCheck {
			pagesToCheck = linkTransferOfflinePagesToCheck
		}
		state, err := f.linkTransferOfflineState(ctx, targetID, pagesToCheck)
		if err != nil {
			updateStatus("等待离线任务状态：" + err.Error())
			f.log("[transfer][organize] wait-offline status failed task=%d target=%s err=%v", taskID, targetPath, err)
		} else if state.Matched == 0 {
			if fullCheck {
				hasItems, listErr := f.linkTransferTargetHasItems(ctx, targetID)
				if listErr != nil {
					f.log("[transfer][organize] wait-offline list-target failed task=%d target=%s err=%v", taskID, targetPath, listErr)
				}
				if hasItems {
					updateStatus("离线文件已出现在目标目录，开始整理")
					f.log("[transfer][organize] wait-offline target-ready task=%d target=%s", taskID, targetPath)
					return nil
				}
			}
			if sawMatched {
				return errors.New("离线任务已消失且目标目录没有文件，可能被删除或下载失败")
			}
			emptyPolls++
			updateStatus("等待离线任务出现")
			f.log("[transfer][organize] wait-offline no-task task=%d target=%s targetID=%d poll=%d", taskID, targetPath, targetID, emptyPolls)
			if emptyPolls >= linkTransferOfflineEmptyPollsToFail {
				return errors.New("未找到离线任务且目标目录没有文件")
			}
		} else {
			emptyPolls = 0
			sawMatched = true
			message := fmt.Sprintf("等待离线下载完成：完成 %d / %d", state.Finished, state.Matched)
			if state.Failed > 0 {
				message += fmt.Sprintf("，失败 %d", state.Failed)
			}
			updateStatus(message)
			f.log("[transfer][organize] wait-offline task=%d target=%s matched=%d pending=%d finished=%d failed=%d", taskID, targetPath, state.Matched, state.Pending, state.Finished, state.Failed)
			if state.Pending == 0 {
				if state.Finished == 0 && state.Failed > 0 {
					return fmt.Errorf("离线下载失败：%s", firstNonEmpty(state.Sample, targetPath))
				}
				updateStatus("离线下载已完成，开始整理")
				return nil
			}
		}
		timer := time.NewTimer(linkTransferOfflinePollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (f *Flowpan) linkTransferOfflineState(ctx context.Context, targetID int64, pagesToCheck int) (linkTransferOfflineState, error) {
	var state linkTransferOfflineState
	if pagesToCheck <= 0 || pagesToCheck > linkTransferOfflinePagesToCheck {
		pagesToCheck = linkTransferOfflinePagesToCheck
	}
	for page := 1; page <= pagesToCheck; page++ {
		list, err := f.offlineTaskList(ctx, page)
		if err != nil {
			return state, err
		}
		for _, task := range list.Tasks {
			if task.ParentID != targetID {
				continue
			}
			state.Matched++
			if state.Sample == "" {
				state.Sample = task.Name
			}
			switch {
			case linkTransferOfflineFinished(task):
				state.Finished++
			case linkTransferOfflineFailed(task):
				state.Failed++
			default:
				state.Pending++
			}
		}
		if len(list.Tasks) == 0 || (list.Total > 0 && page*30 >= list.Total) {
			break
		}
	}
	return state, nil
}

func (f *Flowpan) linkTransferTargetHasItems(ctx context.Context, targetID int64) (bool, error) {
	items, err := f.client.WebListAll(ctx, targetID)
	if err != nil {
		return false, err
	}
	return len(items) > 0, nil
}

func (f *Flowpan) submit115ShareTransfer(ctx context.Context, share LinkTransferShare, targetPath string, targetID int64, removeRepeat bool) LinkTransferTask {
	dedupeKey := linkTransferDedupeKey("share115", share.Code, targetPath)
	legacyKey := linkTransferLegacyDedupeKey("share115", share.Code)
	if task, ok := f.skipRepeatedLinkTransfer(dedupeKey, legacyKey, "share_115", share.Link, targetPath, removeRepeat); ok {
		return task
	}
	task, err := createLinkTransferTask(f.paths, LinkTransferTask{
		Type:       "share_115",
		RawLink:    share.Link,
		DedupeKey:  dedupeKey,
		TargetPath: targetPath,
		Status:     linkTransferStatusRunning,
		Message:    "正在读取分享",
	})
	if err != nil {
		return LinkTransferTask{Type: "share_115", RawLink: share.Link, DedupeKey: dedupeKey, TargetPath: targetPath, Status: linkTransferStatusFailed, Message: err.Error()}
	}
	f.log("[transfer][115-share] start code=%s target=%s", share.Code, targetPath)
	items, shareName, err := f.client.ShareSnapAll(ctx, p115.ShareInfo{Code: share.Code, ReceiveCode: share.ReceiveCode}, 0)
	if err != nil {
		return f.finishLinkTransferTask(task, linkTransferStatusFailed, "读取分享失败："+err.Error(), shareName)
	}
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		if item.ID > 0 {
			ids = append(ids, item.ID)
		}
	}
	if len(ids) == 0 {
		return f.finishLinkTransferTask(task, linkTransferStatusFailed, "分享内没有可转存项目", shareName)
	}
	err = f.client.ShareReceiveMany(ctx, p115.ShareInfo{Code: share.Code, ReceiveCode: share.ReceiveCode}, ids, targetID)
	if err != nil {
		if is115AlreadyTransferred(err) {
			return f.finishLinkTransferTask(task, linkTransferStatusSkipped, "115 返回已转存，跳过重复转存", shareName)
		}
		return f.finishLinkTransferTask(task, linkTransferStatusFailed, "转存失败："+err.Error(), shareName)
	}
	message := fmt.Sprintf("已转存 %d 项", len(ids))
	f.log("[transfer][115-share] ok code=%s items=%d target=%s", share.Code, len(ids), targetPath)
	return f.finishLinkTransferTask(task, linkTransferStatusSuccess, message, shareName)
}

func (f *Flowpan) submit115OfflineTransfers(ctx context.Context, links []LinkTransferOffline, targetPath string, targetID int64, removeRepeat bool) []LinkTransferTask {
	var tasks []LinkTransferTask
	var pendingLinks []string
	var pendingIDs []int64
	for _, link := range links {
		dedupeKey := linkTransferDedupeKey(link.Type, link.Link, targetPath)
		legacyKey := linkTransferLegacyDedupeKey(link.Type, link.Link)
		if task, ok := f.skipRepeatedLinkTransfer(dedupeKey, legacyKey, link.Type, link.Link, targetPath, removeRepeat); ok {
			tasks = append(tasks, task)
			continue
		}
		task, err := createLinkTransferTask(f.paths, LinkTransferTask{
			Type:       link.Type,
			RawLink:    link.Link,
			DedupeKey:  dedupeKey,
			TargetPath: targetPath,
			Status:     linkTransferStatusRunning,
			Message:    "等待提交离线任务",
		})
		if err != nil {
			tasks = append(tasks, LinkTransferTask{Type: link.Type, RawLink: link.Link, DedupeKey: dedupeKey, TargetPath: targetPath, Status: linkTransferStatusFailed, Message: err.Error()})
			continue
		}
		tasks = append(tasks, task)
		pendingLinks = append(pendingLinks, link.Link)
		pendingIDs = append(pendingIDs, task.ID)
	}
	if len(pendingLinks) == 0 {
		return tasks
	}
	f.log("[transfer][115-offline] start count=%d target=%s", len(pendingLinks), targetPath)
	_, err := f.offlineAddURLs(ctx, pendingLinks, targetID)
	status := linkTransferStatusSuccess
	message := "已提交 115 离线任务"
	if err != nil {
		status = linkTransferStatusFailed
		message = "提交离线任务失败：" + err.Error()
	}
	for index, id := range pendingIDs {
		updated, updateErr := updateLinkTransferTask(f.paths, id, status, message, "")
		if updateErr == nil {
			for taskIndex := range tasks {
				if tasks[taskIndex].ID == id {
					tasks[taskIndex] = updated
					break
				}
			}
		}
		if status == linkTransferStatusSuccess {
			f.log("[transfer][115-offline] ok link=%s target=%s", pendingLinks[index], targetPath)
		} else {
			f.log("[transfer][115-offline] failed link=%s err=%v", pendingLinks[index], err)
		}
	}
	return tasks
}

func (f *Flowpan) linkTransferTargetSelection(input LinkTransferInput) (string, string) {
	cfg := f.Config()
	rawPath := input.TargetPath
	if strings.TrimSpace(rawPath) == "" {
		rawPath = cfg.TransferTargetPath
	}
	targetPath := normalizeLinkTransferTargetPath(rawPath)
	targetCID := strings.TrimSpace(input.TargetCID)
	if targetCID == "" && normalizeLinkTransferTargetPath(cfg.TransferTargetPath) == targetPath {
		targetCID = strings.TrimSpace(cfg.TransferTargetCID)
	}
	return targetPath, targetCID
}

func (f *Flowpan) linkTransferTarget(ctx context.Context, targetPath string, targetCID string) (string, int64, error) {
	targetPath = normalizeLinkTransferTargetPath(targetPath)
	if targetPath == "" || targetPath == "/" {
		return "/", 0, nil
	}
	targetID := linkTransferTargetCID(targetCID)
	if targetID > 0 {
		if _, err := f.client.WebListAll(ctx, targetID); err != nil {
			f.log("[transfer] target cid failed path=%s cid=%d err=%v; retry ensure path", targetPath, targetID, err)
			targetID = 0
		}
	}
	if targetID <= 0 {
		var err error
		targetID, err = f.client.EnsureWebDir(ctx, targetPath)
		if err != nil {
			return "", 0, err
		}
	}
	rememberOrganizeSourceEntry(targetPath, p115.Entry{ID: targetID, IsDir: true, Path: targetPath, Name: strings.Trim(targetPath, "/")})
	return targetPath, targetID, nil
}

func linkTransferTargetCID(value string) int64 {
	id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0
	}
	if id <= 0 {
		return 0
	}
	return id
}

func normalizeLinkTransferTargetPath(targetPath string) string {
	targetPath = strings.TrimSpace(targetPath)
	if targetPath == "" {
		targetPath = defaultLinkTransferTargetPath
	}
	targetPath = p115.CleanPath(targetPath)
	if targetPath == "" || targetPath == "/" {
		return "/"
	}
	return targetPath
}

func linkTransferDedupeKey(kind string, value string, targetPath string) string {
	return strings.TrimSpace(kind) + ":" + strings.TrimSpace(value) + "|target:" + p115.CleanPath(targetPath)
}

func linkTransferLegacyDedupeKey(kind string, value string) string {
	return strings.TrimSpace(kind) + ":" + strings.TrimSpace(value)
}

func (f *Flowpan) skipRepeatedLinkTransfer(dedupeKey string, legacyDedupeKey string, kind string, rawLink string, targetPath string, removeRepeat bool) (LinkTransferTask, bool) {
	if !removeRepeat {
		return LinkTransferTask{}, false
	}
	exists, err := linkTransferSuccessExists(f.paths, dedupeKey, legacyDedupeKey, targetPath)
	if err != nil || !exists {
		return LinkTransferTask{}, false
	}
	task, err := createLinkTransferTask(f.paths, LinkTransferTask{
		Type:       kind,
		RawLink:    rawLink,
		DedupeKey:  dedupeKey,
		TargetPath: targetPath,
		Status:     linkTransferStatusSkipped,
		Message:    "已存在成功记录，跳过重复处理",
	})
	if err != nil {
		return LinkTransferTask{Type: kind, RawLink: rawLink, DedupeKey: dedupeKey, TargetPath: targetPath, Status: linkTransferStatusSkipped, Message: "已存在成功记录，跳过重复处理"}, true
	}
	return task, true
}

func (f *Flowpan) finishLinkTransferTask(task LinkTransferTask, status string, message string, shareName string) LinkTransferTask {
	updated, err := updateLinkTransferTask(f.paths, task.ID, status, message, shareName)
	if err != nil {
		task.Status = status
		task.Message = message
		task.ShareName = shareName
		return task
	}
	return updated
}

func countLinkTransferTask(result *LinkTransferResult, task LinkTransferTask) {
	switch task.Status {
	case linkTransferStatusSuccess:
		result.Success++
	case linkTransferStatusSkipped:
		result.Skipped++
	case linkTransferStatusFailed:
		result.Failed++
	}
}

func linkTransferHasSuccessfulOffline(tasks []LinkTransferTask) bool {
	for _, task := range tasks {
		switch task.Type {
		case "magnet", "ed2k", "url":
			if task.Status == linkTransferStatusSuccess {
				return true
			}
		}
	}
	return false
}

func linkTransferOfflineFinished(task p115.OfflineTask) bool {
	status := strings.ToLower(strings.TrimSpace(task.Status))
	displayStatus := strings.ToLower(strings.TrimSpace(task.DisplayStatus))
	statusText := strings.TrimSpace(task.StatusText)
	if status == "2" || displayStatus == "finished" {
		return true
	}
	if strings.Contains(statusText, "下载成功") || strings.Contains(statusText, "已完成") {
		return true
	}
	return task.FileID != "" && (task.Pickcode != "" || strings.TrimSpace(task.Percent) == "100")
}

func linkTransferOfflineFailed(task p115.OfflineTask) bool {
	status := strings.ToLower(strings.TrimSpace(task.Status))
	displayStatus := strings.ToLower(strings.TrimSpace(task.DisplayStatus))
	statusText := strings.ToLower(strings.TrimSpace(task.StatusText))
	if status == "-1" || status == "3" || status == "4" || status == "5" {
		return true
	}
	failedText := displayStatus + " " + statusText
	return strings.Contains(failedText, "fail") ||
		strings.Contains(failedText, "error") ||
		strings.Contains(failedText, "失败") ||
		strings.Contains(failedText, "错误") ||
		strings.Contains(failedText, "违规") ||
		strings.Contains(failedText, "超时")
}

func is115AlreadyTransferred(err error) bool {
	var apiErr *p115.APIError
	if errors.As(err, &apiErr) && (apiErr.Code == 4100024 || apiErr.Code == 4200045) {
		return true
	}
	text := err.Error()
	return strings.Contains(text, "已经转存") ||
		strings.Contains(text, "已转存") ||
		strings.Contains(text, "已接收") ||
		strings.Contains(text, "无需重复接收")
}
