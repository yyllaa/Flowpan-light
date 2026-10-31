package service

import (
	"fmt"
	"strings"
)

func NotifyTest(message string) InteractionNotifyEvent {
	return InteractionNotifyEvent{Title: "测试通知", Status: "测试", Message: message}
}

func NotifyPluginFailed(title string, err error) InteractionNotifyEvent {
	return InteractionNotifyEvent{Type: "plugin", Title: title, Status: "失败", Message: errText(err)}
}

func NotifyPluginDone(title string, message string) InteractionNotifyEvent {
	return InteractionNotifyEvent{Type: "plugin", Title: title, Status: "完成", Message: message}
}

func NotifyPluginStatus(title string, status string, message string) InteractionNotifyEvent {
	return InteractionNotifyEvent{Type: "plugin", Title: title, Status: status, Message: message}
}

func Notify115RecycleDone(scheduled bool, result RecycleCleanResult) InteractionNotifyEvent {
	return NotifyPluginDone(scheduledTitle(scheduled, "115 回收站清理"), RecycleCleanMessage(result))
}

func Notify115RecycleFailed(scheduled bool, err error) InteractionNotifyEvent {
	return NotifyPluginFailed(scheduledTitle(scheduled, "115 回收站清理"), err)
}

func Notify115SignSuccess(result Sign115Result) InteractionNotifyEvent {
	return InteractionNotifyEvent{Type: "plugin", Title: "115 签到", Status: "成功", Message: Sign115Message(result)}
}

func Notify115SignFailed(scheduled bool, account string, err error) InteractionNotifyEvent {
	message := errText(err)
	if account != "" {
		message = account + "：" + message
	}
	return InteractionNotifyEvent{Type: "plugin", Title: scheduledTitle(scheduled, "115 签到"), Status: "失败", Message: message}
}

func Notify115FolderCleanDone(status string, message string) InteractionNotifyEvent {
	return NotifyPluginStatus("115 文件夹清理", status, message)
}

func Notify115FolderCleanFailed(err error) InteractionNotifyEvent {
	return NotifyPluginFailed("115 文件夹清理", err)
}

func NotifyManualStrmFullFailed(err error) InteractionNotifyEvent {
	return InteractionNotifyEvent{Type: "strm_full", Title: "手动全量 STRM", Status: "失败", Message: errText(err)}
}

func NotifyManualStrmFullDone(result StrmGenerateResult) InteractionNotifyEvent {
	return InteractionNotifyEvent{
		Type:    "strm_full",
		Title:   "手动全量 STRM",
		Status:  "完成",
		Message: fmt.Sprintf("总数 %d，写入 %d，复用 %d，失败 %d", result.Total, result.Generated, result.Reused, result.Failed),
	}
}

func NotifyManualStrmIncrementalFailed(err error) InteractionNotifyEvent {
	return InteractionNotifyEvent{Type: "strm_incremental", Title: "手动增量 STRM", Status: "失败", Message: errText(err)}
}

func NotifyManualStrmIncrementalDone(status string, result IncrementalSyncResult) InteractionNotifyEvent {
	return InteractionNotifyEvent{
		Type:    "strm_incremental",
		Title:   "手动增量 STRM",
		Status:  status,
		Message: incrementalSummary(result),
	}
}

func NotifyAutoStrmIncrementalFailed(err error) InteractionNotifyEvent {
	return InteractionNotifyEvent{Type: "strm_incremental", Title: "自动增量 STRM", Status: "失败", Message: errText(err)}
}

func NotifyAutoStrmIncrementalDone(status string, result IncrementalSyncResult) InteractionNotifyEvent {
	return InteractionNotifyEvent{
		Type:    "strm_incremental",
		Title:   "自动增量 STRM",
		Status:  status,
		Message: incrementalSummary(result),
	}
}

func NotifyEmby(typeName string, title string, status string, message string, imageURL ...string) InteractionNotifyEvent {
	event := InteractionNotifyEvent{Type: typeName, Title: title, Status: status, Message: message}
	if len(imageURL) > 0 {
		event.ImageURL = strings.TrimSpace(imageURL[0])
		event.LinkURL = event.ImageURL
	}
	return event
}

func scheduledTitle(scheduled bool, title string) string {
	if scheduled {
		return "定时 " + title
	}
	return title
}

func incrementalSummary(result IncrementalSyncResult) string {
	return fmt.Sprintf("事件 %d，写入 %d，复用 %d，删除文件 %d，失败 %d", result.Events, result.Generated, result.Reused, result.Removed, result.Failed)
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func nonEmptyLines(lines ...string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}
