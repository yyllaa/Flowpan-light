package service

import (
	"strings"
	"testing"
)

func TestNotifyTemplateFormatsRichMediaStyle(t *testing.T) {
	event := InteractionNotifyEvent{
		Title:   "火遮眼 (2026)",
		Status:  "入库成功",
		Message: "时间：2026-07-07 18:56:29\n剧情：女儿在街头被拐走",
	}
	text := formatNotifyMessage(event)
	if !strings.HasPrefix(text, "火遮眼 (2026) 入库成功\n") {
		t.Fatalf("unexpected title format: %s", text)
	}
	caption := formatNotifyCaption(event)
	if caption != text {
		t.Fatalf("caption should share text template: %q != %q", caption, text)
	}
	desc := formatNotifyDescription(event)
	if strings.Contains(desc, "火遮眼") || !strings.Contains(desc, "剧情：女儿在街头被拐走") {
		t.Fatalf("description should only contain body: %s", desc)
	}
}

func TestStrmIncrementalNotificationsIncludeRemovedCount(t *testing.T) {
	result := IncrementalSyncResult{
		Events:    46,
		Generated: 1,
		Removed:   45,
	}
	want := "事件 46，写入 1，复用 0，删除文件 45，失败 0"

	for _, event := range []InteractionNotifyEvent{
		NotifyManualStrmIncrementalDone("完成", result),
		NotifyAutoStrmIncrementalDone("完成", result),
	} {
		if event.Message != want {
			t.Fatalf("unexpected incremental notification: %q", event.Message)
		}
	}
}

func TestTelegramEmbyPlaybackTextKeepsFieldStyle(t *testing.T) {
	event := InteractionNotifyEvent{
		Type:    "emby_playback",
		Title:   "爱情公寓 - 爱情公寓 - S04E15 - 第 15 集",
		Status:  "开始",
		Message: "时间：2026-07-11 06:10:07\n剧情：国际大都会上海\n媒体：爱情公寓 - 爱情公寓 - S04E15 - 第 15 集\n用户：admin\n设备：LAPTOP-IL3I03H2",
	}
	text := formatNotifyMessage(event)
	for _, want := range []string{
		"爱情公寓 - 爱情公寓 - S04E15 - 第 15 集 开始",
		"时间：2026-07-11 06:10:07",
		"剧情：国际大都会上海",
		"媒体：爱情公寓 - 爱情公寓 - S04E15 - 第 15 集",
		"用户：admin",
		"设备：LAPTOP-IL3I03H2",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("telegram text missing %q: %s", want, text)
		}
	}
}

func TestTelegramEmbyPlaybackPhotoCaptionMatchesCompactStyle(t *testing.T) {
	event := InteractionNotifyEvent{
		Type:    "emby_playback",
		Title:   "迷宫 - S1, Ep6 - 暴富后势利眼们排队吻上来了",
		Status:  "停止",
		Message: "时间：2026-06-10 19:31:24\n剧情：倒霉透顶的小夫妻\n媒体：迷宫 - S1, Ep6 - 暴富后势利眼们排队吻上来了\n用户：admin\n设备：iPad",
	}
	caption := formatTelegramNotifyCaption(event)
	for _, want := range []string{
		"iPad 上 admin 已停止播放 迷宫 - S1, Ep6 - 暴富后势利眼们排队吻上来了",
		"时间: 2026-06-10 19:31:24",
		"剧情: 倒霉透顶的小夫妻",
	} {
		if !strings.Contains(caption, want) {
			t.Fatalf("telegram caption missing %q: %s", want, caption)
		}
	}
	for _, unexpected := range []string{"媒体：", "用户：", "设备："} {
		if strings.Contains(caption, unexpected) {
			t.Fatalf("telegram caption should not include %q: %s", unexpected, caption)
		}
	}
}
