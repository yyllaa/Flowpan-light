package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func TestStrmOutputPathKeepsISOAndSanitizesName(t *testing.T) {
	dir := t.TempDir()
	flowpan := &Flowpan{
		config: core.Config{
			StrmLocalPath: dir,
			StrmPanPath:   "/电影",
		},
	}
	got, err := flowpan.strmOutputPath(flowpan.Config(), p115.Entry{
		Name: "A:B?.iso",
		Path: "/电影/合集/A:B?.iso",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "电影", "合集", "A：B_.iso.strm")
	if got != want {
		t.Fatalf("期望 %s，实际 %s", want, got)
	}
}

func TestStrmOutputPathKeepsSelectedRootDirectory(t *testing.T) {
	dir := t.TempDir()
	flowpan := &Flowpan{
		config: core.Config{
			StrmLocalPath: dir,
			StrmPanPath:   "/影视资源",
		},
	}
	got, err := flowpan.strmOutputPath(flowpan.Config(), p115.Entry{
		Name: "A.mkv",
		Path: "/影视资源/剧集/A.mkv",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "影视资源", "剧集", "A.strm")
	if got != want {
		t.Fatalf("期望 %s，实际 %s", want, got)
	}
}

func TestStrmOutputPathDoesNotAddDirectoryForCloudRoot(t *testing.T) {
	dir := t.TempDir()
	flowpan := &Flowpan{
		config: core.Config{
			StrmLocalPath: dir,
			StrmPanPath:   "/",
		},
	}
	got, err := flowpan.strmOutputPath(flowpan.Config(), p115.Entry{
		Name: "A.mkv",
		Path: "/剧集/A.mkv",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "剧集", "A.strm")
	if got != want {
		t.Fatalf("期望 %s，实际 %s", want, got)
	}
}

func TestStrmOutputPathPreservesExistingCanonicalOnExtensionCollision(t *testing.T) {
	dir := t.TempDir()
	flowpan := &Flowpan{config: core.Config{StrmLocalPath: dir, StrmPanPath: "/影视资源"}}
	canonical := filepath.Join(dir, "影视资源", "剧集", "同名.strm")
	if err := os.MkdirAll(filepath.Dir(canonical), 0o755); err != nil {
		t.Fatal(err)
	}
	original := "http://127.0.0.1:8080/d/mkvpick.mkv\n"
	if err := os.WriteFile(canonical, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	mkvPath, err := flowpan.strmOutputPath(flowpan.Config(), p115.Entry{Name: "同名.mkv", Path: "/影视资源/剧集/同名.mkv", Pickcode: "MKVPICK"})
	if err != nil {
		t.Fatal(err)
	}
	mp4Path, err := flowpan.strmOutputPath(flowpan.Config(), p115.Entry{Name: "同名.mp4", Path: "/影视资源/剧集/同名.mp4", Pickcode: "mp4pick"})
	if err != nil {
		t.Fatal(err)
	}
	if mkvPath != canonical {
		t.Fatalf("existing owner path = %s, want %s", mkvPath, canonical)
	}
	wantMP4 := filepath.Join(dir, "影视资源", "剧集", "同名.mp4.strm")
	if mp4Path != wantMP4 {
		t.Fatalf("collision path = %s, want %s", mp4Path, wantMP4)
	}
	content, err := os.ReadFile(canonical)
	if err != nil || string(content) != original {
		t.Fatalf("canonical STRM changed: content=%q err=%v", content, err)
	}
}

func TestStrmOutputPathGeneratesFreshExtensionCollisionWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	flowpan := &Flowpan{config: core.Config{StrmLocalPath: dir, StrmPanPath: "/影视资源"}}
	mkv := p115.Entry{Name: "同名.mkv", Path: "/影视资源/剧集/同名.mkv", Pickcode: "mkvpick"}
	mp4 := p115.Entry{Name: "同名.mp4", Path: "/影视资源/剧集/同名.mp4", Pickcode: "mp4pick"}
	mkvPath, err := flowpan.strmOutputPath(flowpan.Config(), mkv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := syncStrmFile(mkvPath, flowpan.strmURL(flowpan.Config(), "http://127.0.0.1:8080", mkv)); err != nil {
		t.Fatal(err)
	}
	mp4Path, err := flowpan.strmOutputPath(flowpan.Config(), mp4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := syncStrmFile(mp4Path, flowpan.strmURL(flowpan.Config(), "http://127.0.0.1:8080", mp4)); err != nil {
		t.Fatal(err)
	}
	if mkvPath == mp4Path {
		t.Fatalf("collision paths are equal: %s", mkvPath)
	}
	mkvContent, err := os.ReadFile(mkvPath)
	if err != nil {
		t.Fatal(err)
	}
	mp4Content, err := os.ReadFile(mp4Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mkvContent), "mkvpick.mkv") || !strings.Contains(string(mp4Content), "mp4pick.mp4") {
		t.Fatalf("unexpected contents: mkv=%q mp4=%q", mkvContent, mp4Content)
	}
}

func TestStrmOutputPathKeepsVariantAfterCanonicalRemoval(t *testing.T) {
	dir := t.TempDir()
	flowpan := &Flowpan{config: core.Config{StrmLocalPath: dir, StrmPanPath: "/影视资源"}}
	variant := filepath.Join(dir, "影视资源", "剧集", "同名.mp4.strm")
	if err := os.MkdirAll(filepath.Dir(variant), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(variant, []byte("http://127.0.0.1:8080/d/mp4pick.mp4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := flowpan.strmOutputPath(flowpan.Config(), p115.Entry{Name: "同名.mp4", Path: "/影视资源/剧集/同名.mp4", Pickcode: "mp4pick"})
	if err != nil {
		t.Fatal(err)
	}
	if got != variant {
		t.Fatalf("variant path = %s, want %s", got, variant)
	}
}

func TestStrmOutputPathUpdatesCanonicalWhenSameExtensionGetsNewPickcode(t *testing.T) {
	dir := t.TempDir()
	flowpan := &Flowpan{config: core.Config{StrmLocalPath: dir, StrmPanPath: "/影视资源"}}
	canonical := filepath.Join(dir, "影视资源", "剧集", "同名.strm")
	if err := os.MkdirAll(filepath.Dir(canonical), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canonical, []byte("http://127.0.0.1:8080/d/oldpick.mkv\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := flowpan.strmOutputPath(flowpan.Config(), p115.Entry{Name: "同名.mkv", Path: "/影视资源/剧集/同名.mkv", Pickcode: "newpick"})
	if err != nil {
		t.Fatal(err)
	}
	if got != canonical {
		t.Fatalf("replacement path = %s, want %s", got, canonical)
	}
}

func TestStrmFilePickcodeSupportsQueryFormat(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "movie.strm")
	if err := os.WriteFile(filename, []byte("http://127.0.0.1:8080/api/strm/redirect?pickcode=ABC123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := strmFilePickcode(filename)
	if !ok || got != "abc123" {
		t.Fatalf("pickcode = %q, ok=%v", got, ok)
	}
}

func TestStrmOutputPathResolvesQueryFormatOwnerFromCloudIndex(t *testing.T) {
	dir := t.TempDir()
	paths, err := core.NewPaths(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{RootPath: "/影视资源", RootID: 1}, []core.CloudIndexEntry{
		{ID: 2, ParentID: 1, Path: "/影视资源/剧集/同名.mkv", Name: "同名.mkv", Pickcode: "oldpick"},
	}); err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{paths: paths, config: core.Config{StrmLocalPath: filepath.Join(dir, "media"), StrmPanPath: "/影视资源", StrmURLFormat: "query"}}
	canonical := filepath.Join(flowpan.Config().StrmLocalPath, "影视资源", "剧集", "同名.strm")
	if err := os.MkdirAll(filepath.Dir(canonical), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(canonical, []byte("http://127.0.0.1:8080/api/strm/redirect?pickcode=oldpick\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mp4Path, err := flowpan.strmOutputPath(flowpan.Config(), p115.Entry{Name: "同名.mp4", Path: "/影视资源/剧集/同名.mp4", Pickcode: "newmp4"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.Dir(canonical), "同名.mp4.strm"); mp4Path != want {
		t.Fatalf("query collision path = %s, want %s", mp4Path, want)
	}
	mkvPath, err := flowpan.strmOutputPath(flowpan.Config(), p115.Entry{Name: "同名.mkv", Path: "/影视资源/剧集/同名.mkv", Pickcode: "newmkv"})
	if err != nil {
		t.Fatal(err)
	}
	if mkvPath != canonical {
		t.Fatalf("query replacement path = %s, want %s", mkvPath, canonical)
	}
}

func TestStrmOutputPathRejectsSiblingPrefix(t *testing.T) {
	flowpan := &Flowpan{
		config: core.Config{
			StrmLocalPath: t.TempDir(),
			StrmPanPath:   "/电影",
		},
	}
	if _, err := flowpan.strmOutputPath(flowpan.Config(), p115.Entry{Name: "A.mkv", Path: "/电影2/A.mkv"}); err == nil {
		t.Fatal("期望非子目录路径返回错误")
	}
}

func TestStrmURLCanIncludeFileName(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{StrmURLFormat: "pickname"}}
	got := flowpan.strmURL(flowpan.Config(), "http://127.0.0.1:8080", p115.Entry{
		Name:     "南部档案 - S01E03 - 第 3 集.mp4",
		Pickcode: "abc123",
	})
	want := "http://127.0.0.1:8080/d/abc123.mp4?/南部档案%20-%20S01E03%20-%20第%203%20集.mp4"
	if got != want {
		t.Fatalf("STRM URL 不正确：%s", got)
	}
}

func TestStrmURLCanEncodeFileName(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{StrmURLFormat: "pickname", StrmURLEncode: true}}
	got := flowpan.strmURL(flowpan.Config(), "http://127.0.0.1:8080", p115.Entry{
		Name:     "电影 A.mkv",
		Pickcode: "abc123",
	})
	want := "http://127.0.0.1:8080/d/abc123.mkv?/%E7%94%B5%E5%BD%B1%20A.mkv"
	if got != want {
		t.Fatalf("STRM URL 未编码：%s", got)
	}
}

func TestStrmURLPickcodeFormatOmitsFileName(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{StrmURLFormat: "pickcode"}}
	got := flowpan.strmURL(flowpan.Config(), "http://127.0.0.1:8080", p115.Entry{
		Name:     "电影 A.mkv",
		Pickcode: "abc123",
	})
	want := "http://127.0.0.1:8080/d/abc123.mkv"
	if got != want {
		t.Fatalf("STRM URL 不正确：%s", got)
	}
}

func TestStrmURLQueryFormat(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{StrmURLFormat: "query"}}
	got := flowpan.strmURL(flowpan.Config(), "http://127.0.0.1:8080", p115.Entry{
		Name:     "电影 A.mkv",
		Pickcode: "ABC123",
	})
	want := "http://127.0.0.1:8080/api/strm/redirect?pickcode=abc123"
	if got != want {
		t.Fatalf("STRM URL 不正确：%s", got)
	}
}

func TestManagedOutputPlanCanDownloadSubtitle(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{
		StrmLocalPath:         t.TempDir(),
		StrmPanPath:           "/电影",
		StrmMediaExts:         "mp4,mkv",
		StrmDownloadSubtitles: true,
	}}
	plan, err := flowpan.managedOutputPlan(flowpan.Config(), p115.Entry{
		Name: "movie.srt",
		Path: "/电影/合集/movie.srt",
	}, strmExtSet(flowpan.config.StrmMediaExts))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Mode != "download" || filepath.Base(plan.Path) != "movie.srt" {
		t.Fatalf("字幕下载计划错误：%+v", plan)
	}
}

func TestManagedOutputPlanCanGenerateAudioSTRM(t *testing.T) {
	flowpan := &Flowpan{config: core.Config{
		StrmLocalPath: t.TempDir(),
		StrmPanPath:   "/音乐",
		StrmMediaExts: "mp4,flac,mp3",
	}}
	entry := p115.Entry{
		Name:     "FrogMonster 蛙蛙 - Remember Our Summer.flac",
		Path:     "/音乐/FrogMonster 蛙蛙 - Remember Our Summer.flac",
		Pickcode: "abc123",
	}
	plan, err := flowpan.managedOutputPlan(flowpan.Config(), entry, strmExtSet(flowpan.Config().StrmMediaExts))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Mode != "strm" || filepath.Base(plan.Path) != "FrogMonster 蛙蛙 - Remember Our Summer.strm" {
		t.Fatalf("音频 STRM 计划错误：%+v", plan)
	}
	if got := flowpan.strmURL(flowpan.Config(), "http://127.0.0.1:8080", entry); got != "http://127.0.0.1:8080/d/abc123.flac" {
		t.Fatalf("音频 STRM URL 不正确：%s", got)
	}
}

func TestEntryFromEventCanReuseIndexedFields(t *testing.T) {
	parent := core.CloudIndexEntry{ID: 10, Path: "/电影/合集", Name: "合集", IsDir: true}
	oldEntry := core.CloudIndexEntry{ID: 20, ParentID: 10, Path: "/电影/合集/old.mkv", Name: "old.mkv", Pickcode: "abc123", Size: 99, SHA1: "sha-old"}
	entry, ok := entryFromEvent(p115.LifeEvent{
		FileID:     20,
		ParentID:   10,
		FileName:   "new.mkv",
		UpdateTime: 123,
	}, parent, &oldEntry)
	if !ok {
		t.Fatal("期望能从事件构建文件条目")
	}
	if entry.Path != "/电影/合集/new.mkv" || entry.Pickcode != "abc123" || entry.Size != 99 || entry.SHA1 != "sha-old" {
		t.Fatalf("事件条目构建错误：%+v", entry)
	}
}

func TestEntryFromEventBuildsDirectoryEntry(t *testing.T) {
	parent := core.CloudIndexEntry{ID: 10, Path: "/电影", Name: "电影", IsDir: true}
	entry, ok := entryFromEvent(p115.LifeEvent{
		FileID:       30,
		ParentID:     10,
		FileName:     "新目录",
		FileCategory: 0,
	}, parent, nil)
	if !ok {
		t.Fatal("期望能从目录事件构建条目")
	}
	if !entry.IsDir || entry.Path != "/电影/新目录" {
		t.Fatalf("目录事件条目构建错误：%+v", entry)
	}
}

func TestEntryFromEventTreatsUploadWithZeroCategoryAsFile(t *testing.T) {
	parent := core.CloudIndexEntry{ID: 10, Path: "/电影/合集", Name: "合集", IsDir: true}
	entry, ok := entryFromEvent(p115.LifeEvent{
		Type:         2,
		FileID:       31,
		ParentID:     10,
		FileName:     "movie.zh.srt",
		Pickcode:     "subtitle-pick",
		FileCategory: 0,
	}, parent, nil)
	if !ok {
		t.Fatal("期望能从上传事件构建字幕文件条目")
	}
	if entry.IsDir || entry.Path != "/电影/合集/movie.zh.srt" || entry.Pickcode != "subtitle-pick" {
		t.Fatalf("上传字幕事件不应被识别成目录：%+v", entry)
	}
}

func TestCaptureStrmEventCheckpointUsesLatestEvent(t *testing.T) {
	state, ok := captureStrmEventCheckpointWith(context.Background(), "/电影", func(context.Context) (p115.LifeEvent, bool, error) {
		return p115.LifeEvent{ID: 123, UpdateTime: 456}, true, nil
	}, nil)
	if !ok {
		t.Fatal("期望捕获全量同步事件游标")
	}
	if state.RootPath != "/电影" || state.LastEventID != 123 || state.LastEventTime != 456 {
		t.Fatalf("事件游标错误：%+v", state)
	}
}

func TestCaptureStrmEventCheckpointSavesEmptyStateWhenNoEvents(t *testing.T) {
	state, ok := captureStrmEventCheckpointWith(context.Background(), "/电影", func(context.Context) (p115.LifeEvent, bool, error) {
		return p115.LifeEvent{}, false, nil
	}, nil)
	if !ok {
		t.Fatal("没有历史事件时也应保存空游标，避免首次增量只初始化")
	}
	if state.RootPath != "/电影" || state.LastEventID != 0 || state.LastEventTime != 0 {
		t.Fatalf("空事件游标错误：%+v", state)
	}
}

func TestCaptureStrmEventCheckpointSkipsOnError(t *testing.T) {
	var logged string
	state, ok := captureStrmEventCheckpointWith(context.Background(), "/电影", func(context.Context) (p115.LifeEvent, bool, error) {
		return p115.LifeEvent{}, false, errors.New("boom")
	}, func(format string, args ...any) {
		logged = format
	})
	if ok {
		t.Fatal("事件接口失败时不应保存游标")
	}
	if state.RootPath != "/电影" {
		t.Fatalf("失败时仍应保留 root path：%+v", state)
	}
	if logged == "" {
		t.Fatal("事件接口失败时应写日志")
	}
}

func TestCoalescePendingCloudIndexEventsKeepsLatestPerFileID(t *testing.T) {
	events := []core.CloudIndexEvent{
		{RootPath: "/电影", EventID: 1, EventType: 2, FileID: 10, FileName: "a.mkv"},
		{RootPath: "/电影", EventID: 2, EventType: 24, FileID: 10, FileName: "b.mkv"},
		{RootPath: "/电影", EventID: 3, EventType: 22, FileID: 20, FileName: "c.mkv"},
		{RootPath: "/电影", EventID: 4, EventType: 22, FileID: 10, FileName: "b.mkv"},
	}
	got := coalescePendingCloudIndexEvents(events)
	if len(got) != 2 {
		t.Fatalf("期望合并后 2 条事件，实际 %d", len(got))
	}
	if got[0].Event.EventID != 3 || got[1].Event.EventID != 4 {
		t.Fatalf("合并后顺序错误：%+v", got)
	}
	if len(got[1].EventIDs) != 3 {
		t.Fatalf("file_id=10 的合并事件应携带 3 个 event_id，实际 %+v", got[1].EventIDs)
	}
}

func TestCoalescePendingCloudIndexEventsKeepsHighestEventIDWhenInputIsNewestFirst(t *testing.T) {
	events := []core.CloudIndexEvent{
		{RootPath: "/电影", EventID: 4, EventType: 22, FileID: 10, FileName: "b.mkv"},
		{RootPath: "/电影", EventID: 2, EventType: 24, FileID: 10, FileName: "b.mkv"},
		{RootPath: "/电影", EventID: 1, EventType: 2, FileID: 10, FileName: "a.mkv"},
	}
	got := coalescePendingCloudIndexEvents(events)
	if len(got) != 1 || got[0].Event.EventID != 4 {
		t.Fatalf("倒序事件合并后应保留最大 event_id：%+v", got)
	}
	if len(got[0].EventIDs) != 3 {
		t.Fatalf("合并事件应保留全部 event_id：%+v", got[0].EventIDs)
	}
}

func TestShouldSkipIncrementalEventOnlyForDirectory(t *testing.T) {
	synced := map[string]bool{"10\x00新目录": true}
	if !shouldSkipIncrementalEvent(p115.LifeEvent{Type: 17, ParentID: 10, FileName: "新目录", FileCategory: 0}, synced) {
		t.Fatal("目录事件应被同目录合并跳过")
	}
	if shouldSkipIncrementalEvent(p115.LifeEvent{Type: 2, ParentID: 10, FileName: "新目录", FileCategory: 1}, synced) {
		t.Fatal("文件事件不应被目录合并规则跳过")
	}
}

func TestCollectIncrementalParentBursts(t *testing.T) {
	events := []pendingIncrementalEvent{
		{Event: core.CloudIndexEvent{ParentID: 10}, EventIDs: []int64{1}},
		{Event: core.CloudIndexEvent{ParentID: 10}, EventIDs: []int64{2, 3}},
		{Event: core.CloudIndexEvent{ParentID: 11}, EventIDs: []int64{4}},
	}
	bursts := collectIncrementalParentBursts(events, 3)
	if len(bursts) != 1 {
		t.Fatalf("期望只命中 1 个父目录 burst，实际 %+v", bursts)
	}
	if bursts[0].ParentID != 10 || len(bursts[0].EventIDs) != 3 {
		t.Fatalf("父目录 burst 聚合错误：%+v", bursts[0])
	}
}

func TestRewritePathPrefix(t *testing.T) {
	if got := rewritePathPrefix("/电影/旧目录/文件.mkv", "/电影/旧目录", "/电影/新目录"); got != "/电影/新目录/文件.mkv" {
		t.Fatalf("路径前缀改写错误：%s", got)
	}
	if got := rewritePathPrefix("/电影/旧目录", "/电影/旧目录", "/电影/新目录"); got != "/电影/新目录" {
		t.Fatalf("目录根路径改写错误：%s", got)
	}
}

func TestRenameManifestPrefixes(t *testing.T) {
	files := []string{
		"旧目录/A.strm",
		"旧目录/B/C.srt",
		"别的目录/X.strm",
	}
	got := renameManifestPrefixes(files, "旧目录", "新目录")
	want := []string{
		"别的目录/X.strm",
		"新目录/A.strm",
		"新目录/B/C.srt",
	}
	if len(got) != len(want) {
		t.Fatalf("manifest 平移数量错误：%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("manifest 平移错误：got=%v want=%v", got, want)
		}
	}
}

func TestSyncStrmFileReusesUnchangedContent(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "movie.strm")
	if _, err := syncStrmFile(filename, "http://127.0.0.1:8080/d/abc.mp4"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	firstMtime := info.ModTime()
	time.Sleep(20 * time.Millisecond)
	status, err := syncStrmFile(filename, "http://127.0.0.1:8080/d/abc.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if status != "reused" {
		t.Fatalf("期望复用，实际 %s", status)
	}
	info, err = os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(firstMtime) {
		t.Fatalf("复用未变化内容时不应改写文件时间：%v != %v", info.ModTime(), firstMtime)
	}
}

func TestSyncStrmFileUpdatesChangedContent(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "movie.strm")
	if _, err := syncStrmFile(filename, "old"); err != nil {
		t.Fatal(err)
	}
	status, err := syncStrmFile(filename, "new")
	if err != nil {
		t.Fatal(err)
	}
	if status != "updated" {
		t.Fatalf("期望更新，实际 %s", status)
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Fatalf("内容未更新：%s", string(data))
	}
}

func TestReusableDownloadedFileMatchesSHA1(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "movie.mkv")
	data := []byte("downloaded-file")
	if err := os.WriteFile(filename, data, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum(data)
	if !reusableDownloadedFile(filename, int64(len(data)), hex.EncodeToString(sum[:])) {
		t.Fatal("期望大小和 SHA1 一致时可复用")
	}
}

func TestReusableDownloadedFileRejectsDifferentSHA1(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "movie.mkv")
	data := []byte("downloaded-file")
	if err := os.WriteFile(filename, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if reusableDownloadedFile(filename, int64(len(data)), "0000000000000000000000000000000000000000") {
		t.Fatal("SHA1 不一致时不应复用")
	}
}

func TestStrmManifestPersistsInSQLite(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "strm.db")
	localPath := filepath.Join(dir, "media")
	if err := saveStrmManifest(dbPath, localPath, strmManifest{
		PanPath: "/电影",
		Files:   []string{"A/movie.strm", "B/show.strm"},
		Dirs: []strmManifestDir{
			{Path: "/movies", ID: "dir-1", UpdatedAt: "2026-07-09T01:02:03Z"},
			{Path: "/movies/A", ID: "dir-2", UpdatedAt: "2026-07-09T01:03:03Z"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := loadStrmManifest(dbPath, localPath)
	if err != nil {
		t.Fatal(err)
	}
	if got.PanPath != "/电影" {
		t.Fatalf("期望 pan_path 为 /电影，实际 %s", got.PanPath)
	}
	if len(got.Files) != 2 || got.Files[0] != "A/movie.strm" || got.Files[1] != "B/show.strm" {
		t.Fatalf("SQLite manifest 文件列表不正确：%v", got.Files)
	}
	if len(got.Dirs) != 2 || got.Dirs[0].Path != "/movies" || got.Dirs[1].ID != "dir-2" {
		t.Fatalf("SQLite manifest dirs mismatch: %+v", got.Dirs)
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("未生成 strm.db：%v", err)
	}
}

func TestCleanMissingStrmOnlyRemovesUnexpectedStrm(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "keep.strm")
	remove := filepath.Join(dir, "remove.strm")
	other := filepath.Join(dir, "cover.jpg")
	for _, filename := range []string{keep, remove, other} {
		if err := os.WriteFile(filename, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flowpan := &Flowpan{config: core.Config{StrmLocalPath: dir, StrmPanPath: "/电影"}}
	removed, err := flowpan.cleanMissingStrm(flowpan.Config(), map[string]bool{"keep.strm": true}, strmManifest{
		PanPath: "/电影",
		Files:   []string{"keep.strm", "remove.strm"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("期望清理 1 个，实际 %d", removed)
	}
	if _, err := os.Stat(remove); !os.IsNotExist(err) {
		t.Fatalf("失效 STRM 未清理：%v", err)
	}
	for _, filename := range []string{keep, other} {
		if _, err := os.Stat(filename); err != nil {
			t.Fatalf("不应删除 %s：%v", filename, err)
		}
	}
}

func TestCleanMissingStrmRemovesGeneratedSidecarsAndEmptyFolder(t *testing.T) {
	dir := t.TempDir()
	localDir := filepath.Join(dir, "Movie")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"movie.strm", "movie.nfo", "movie-poster.jpg", "movie-fanart.jpg"} {
		if err := os.WriteFile(filepath.Join(localDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flowpan := &Flowpan{config: core.Config{StrmLocalPath: dir, StrmPanPath: "/movies"}}
	removed, err := flowpan.cleanMissingStrm(flowpan.Config(), map[string]bool{}, strmManifest{
		PanPath: "/movies",
		Files:   []string{"Movie/movie.strm"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 4 {
		t.Fatalf("expected 4 managed artifacts removed, got %d", removed)
	}
	if _, err := os.Stat(localDir); !os.IsNotExist(err) {
		t.Fatalf("expected empty movie folder to be pruned, stat err=%v", err)
	}
}

func TestCleanMissingStrmRemovesGeneratedSeriesSidecars(t *testing.T) {
	dir := t.TempDir()
	showDir := filepath.Join(dir, "Show")
	seasonDir := filepath.Join(showDir, "Season 1")
	if err := os.MkdirAll(seasonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, filename := range []string{
		filepath.Join(seasonDir, "episode.strm"),
		filepath.Join(seasonDir, "episode.nfo"),
		filepath.Join(seasonDir, "episode-thumb.jpg"),
		filepath.Join(showDir, "tvshow.nfo"),
		filepath.Join(showDir, "poster.jpg"),
		filepath.Join(showDir, "fanart.jpg"),
	} {
		if err := os.WriteFile(filename, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flowpan := &Flowpan{config: core.Config{StrmLocalPath: dir, StrmPanPath: "/shows"}}
	removed, err := flowpan.cleanMissingStrm(flowpan.Config(), map[string]bool{}, strmManifest{
		PanPath: "/shows",
		Files:   []string{"Show/Season 1/episode.strm"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 6 {
		t.Fatalf("expected 6 generated artifacts removed, got %d", removed)
	}
	if _, err := os.Stat(showDir); !os.IsNotExist(err) {
		t.Fatalf("expected empty show tree to be pruned, stat err=%v", err)
	}
}

func TestCleanMissingStrmPreservesExpectedCloudSidecar(t *testing.T) {
	dir := t.TempDir()
	localDir := filepath.Join(dir, "Movie")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"movie.strm", "movie.nfo", "movie-poster.jpg", "movie.srt"} {
		if err := os.WriteFile(filepath.Join(localDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flowpan := &Flowpan{config: core.Config{StrmLocalPath: dir, StrmPanPath: "/movies"}}
	_, err := flowpan.cleanMissingStrm(flowpan.Config(), map[string]bool{"Movie/movie.srt": true}, strmManifest{
		PanPath: "/movies",
		Files:   []string{"Movie/movie.strm", "Movie/movie.srt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(localDir, "movie.srt")); err != nil {
		t.Fatalf("expected cloud sidecar to remain, stat err=%v", err)
	}
	for _, name := range []string{"movie.strm", "movie.nfo", "movie-poster.jpg"} {
		if _, err := os.Stat(filepath.Join(localDir, name)); !os.IsNotExist(err) {
			t.Fatalf("expected stale artifact %s to be removed, stat err=%v", name, err)
		}
	}
}

func TestCleanMissingStrmSkipsWhenPanPathChanged(t *testing.T) {
	dir := t.TempDir()
	filename := filepath.Join(dir, "movie.strm")
	if err := os.WriteFile(filename, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{config: core.Config{StrmLocalPath: dir, StrmPanPath: "/新目录"}}
	removed, err := flowpan.cleanMissingStrm(flowpan.Config(), map[string]bool{}, strmManifest{
		PanPath: "/旧目录",
		Files:   []string{"movie.strm"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 0 {
		t.Fatalf("期望不删除文件，实际删除 %d 个", removed)
	}
	if _, err := os.Stat(filename); err != nil {
		t.Fatalf("切换目录时不应误删旧 STRM：%v", err)
	}
}

func TestCleanMissingStrmRemovesWhenPanPathChangedAndEnabled(t *testing.T) {
	dir := t.TempDir()
	filename := filepath.Join(dir, "movie.strm")
	if err := os.WriteFile(filename, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{config: core.Config{
		StrmLocalPath:            dir,
		StrmPanPath:              "/new",
		StrmCleanOnPanPathChange: true,
	}}
	removed, err := flowpan.cleanMissingStrm(flowpan.Config(), map[string]bool{}, strmManifest{
		PanPath: "/old",
		Files:   []string{"movie.strm"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("expected 1 removed file, got %d", removed)
	}
	if _, err := os.Stat(filename); !os.IsNotExist(err) {
		t.Fatalf("expected stale STRM to be removed, stat err=%v", err)
	}
}

func TestRemoveSidecarFilesForDeletedMedia(t *testing.T) {
	dir := t.TempDir()
	paths, err := core.NewPaths(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	rootPath := "/电影"
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{RootPath: rootPath, RootID: 1, LocalPath: filepath.Join(dir, "media")}, []core.CloudIndexEntry{
		{ID: 1, ParentID: 0, Path: "/电影", Name: "电影", IsDir: true},
		{ID: 2, ParentID: 1, Path: "/电影/movie.mkv", Name: "movie.mkv", Size: 10},
	}); err != nil {
		t.Fatal(err)
	}
	localRoot := filepath.Join(dir, "media")
	localDir := filepath.Join(localRoot, "电影")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"movie.nfo", "movie.srt", "movie.jpg", "movie-poster.jpg", "movie-fanart.jpg", "movie-thumb.jpg"} {
		if err := os.WriteFile(filepath.Join(localDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flowpan := &Flowpan{paths: paths, config: core.Config{StrmLocalPath: localRoot, StrmPanPath: rootPath, StrmMediaExts: "mp4"}}
	removed, err := flowpan.removeSidecarFilesForDeletedMedia(flowpan.Config(), rootPath, core.CloudIndexEntry{ID: 2, ParentID: 1, Path: "/电影/movie.mkv", Name: "movie.mkv", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 6 {
		t.Fatalf("期望删除 6 个侧车文件，实际 %d", removed)
	}
}

func TestRemoveSidecarFilesSkipsWhenIndexedSiblingStillExists(t *testing.T) {
	dir := t.TempDir()
	paths, err := core.NewPaths(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	rootPath := "/电影"
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{RootPath: rootPath, RootID: 1, LocalPath: filepath.Join(dir, "media")}, []core.CloudIndexEntry{
		{ID: 1, ParentID: 0, Path: "/电影", Name: "电影", IsDir: true},
		{ID: 2, ParentID: 1, Path: "/电影/movie.mkv", Name: "movie.mkv", Size: 10},
		{ID: 3, ParentID: 1, Path: "/电影/movie.srt", Name: "movie.srt", Size: 5},
	}); err != nil {
		t.Fatal(err)
	}
	localRoot := filepath.Join(dir, "media")
	localDir := filepath.Join(localRoot, "电影")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"movie.nfo", "movie.srt", "movie.jpg"} {
		if err := os.WriteFile(filepath.Join(localDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flowpan := &Flowpan{paths: paths, config: core.Config{StrmLocalPath: localRoot, StrmPanPath: rootPath, StrmMediaExts: "mkv"}}
	removed, err := flowpan.removeSidecarFilesForDeletedMedia(flowpan.Config(), rootPath, core.CloudIndexEntry{ID: 2, ParentID: 1, Path: "/电影/movie.mkv", Name: "movie.mkv", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("expected generated sidecars to be removed while preserving cloud subtitle, got %d", removed)
	}
	if _, err := os.Stat(filepath.Join(localDir, "movie.srt")); err != nil {
		t.Fatalf("expected indexed subtitle to remain, stat err=%v", err)
	}
	for _, name := range []string{"movie.nfo", "movie.jpg"} {
		if _, err := os.Stat(filepath.Join(localDir, name)); !os.IsNotExist(err) {
			t.Fatalf("expected generated sidecar %s to be removed, stat err=%v", name, err)
		}
	}
}

func TestRemoveIndexedVariantDeletesOnlyItsOwnSidecars(t *testing.T) {
	dir := t.TempDir()
	paths, err := core.NewPaths(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	rootPath := "/电影"
	localRoot := filepath.Join(dir, "media")
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{RootPath: rootPath, RootID: 1, LocalPath: localRoot}, []core.CloudIndexEntry{
		{ID: 1, Path: "/电影", Name: "电影", IsDir: true},
		{ID: 2, ParentID: 1, Path: "/电影/movie.mkv", Name: "movie.mkv", Pickcode: "mkvpick"},
		{ID: 3, ParentID: 1, Path: "/电影/movie.mp4", Name: "movie.mp4", Pickcode: "mp4pick"},
	}); err != nil {
		t.Fatal(err)
	}
	localDir := filepath.Join(localRoot, "电影")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"movie.strm":           "http://127.0.0.1:8080/d/mkvpick.mkv",
		"movie.nfo":            "canonical metadata",
		"movie-poster.jpg":     "canonical poster",
		"movie.mp4.strm":       "http://127.0.0.1:8080/d/mp4pick.mp4",
		"movie.mp4.nfo":        "variant metadata",
		"movie.mp4-poster.jpg": "variant poster",
		"movie.mp4-thumb.jpg":  "variant thumb",
		"notes.md":             "unmanaged",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(localDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveStrmManifest(filepath.Join(paths.ConfigDir, "strm.db"), localRoot, strmManifest{
		PanPath: rootPath, Files: []string{"电影/movie.strm", "电影/movie.mp4.strm"},
	}); err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{paths: paths, config: core.Config{StrmLocalPath: localRoot, StrmPanPath: rootPath, StrmMediaExts: "mkv,mp4"}}
	removed, err := flowpan.removeIndexedPath(flowpan.Config(), rootPath, "/电影/movie.mp4", &IncrementalSyncResult{})
	if err != nil {
		t.Fatal(err)
	}
	if removed != 4 {
		t.Fatalf("removed = %d, want variant STRM plus 3 sidecars", removed)
	}
	for _, name := range []string{"movie.mp4.strm", "movie.mp4.nfo", "movie.mp4-poster.jpg", "movie.mp4-thumb.jpg"} {
		if _, err := os.Stat(filepath.Join(localDir, name)); !os.IsNotExist(err) {
			t.Fatalf("variant artifact %s was not deleted: %v", name, err)
		}
	}
	for _, name := range []string{"movie.strm", "movie.nfo", "movie-poster.jpg", "notes.md"} {
		content, err := os.ReadFile(filepath.Join(localDir, name))
		if err != nil || string(content) != files[name] {
			t.Fatalf("preserved file %s changed: content=%q err=%v", name, content, err)
		}
	}
	entries, err := core.ListCloudIndexEntriesByPrefix(paths, rootPath, "/电影/movie.mkv")
	if err != nil || len(entries) != 1 {
		t.Fatalf("canonical cloud entry changed: count=%d err=%v", len(entries), err)
	}
}

func TestRemoveIndexedCanonicalPreservesVariantSidecars(t *testing.T) {
	dir := t.TempDir()
	paths, err := core.NewPaths(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	rootPath := "/电影"
	localRoot := filepath.Join(dir, "media")
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{RootPath: rootPath, RootID: 1, LocalPath: localRoot}, []core.CloudIndexEntry{
		{ID: 1, Path: "/电影", Name: "电影", IsDir: true},
		{ID: 2, ParentID: 1, Path: "/电影/movie.mkv", Name: "movie.mkv", Pickcode: "mkvpick"},
		{ID: 3, ParentID: 1, Path: "/电影/movie.mp4", Name: "movie.mp4", Pickcode: "mp4pick"},
	}); err != nil {
		t.Fatal(err)
	}
	localDir := filepath.Join(localRoot, "电影")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"movie.strm": "http://127.0.0.1:8080/d/mkvpick.mkv", "movie.nfo": "canonical",
		"movie.mp4.strm": "http://127.0.0.1:8080/d/mp4pick.mp4", "movie.mp4.nfo": "variant",
	} {
		if err := os.WriteFile(filepath.Join(localDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveStrmManifest(filepath.Join(paths.ConfigDir, "strm.db"), localRoot, strmManifest{PanPath: rootPath, Files: []string{"电影/movie.strm", "电影/movie.mp4.strm"}}); err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{paths: paths, config: core.Config{StrmLocalPath: localRoot, StrmPanPath: rootPath, StrmMediaExts: "mkv,mp4"}}
	if _, err := flowpan.removeIndexedPath(flowpan.Config(), rootPath, "/电影/movie.mkv", &IncrementalSyncResult{}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"movie.strm", "movie.nfo"} {
		if _, err := os.Stat(filepath.Join(localDir, name)); !os.IsNotExist(err) {
			t.Fatalf("canonical artifact %s was not deleted: %v", name, err)
		}
	}
	for _, name := range []string{"movie.mp4.strm", "movie.mp4.nfo"} {
		if _, err := os.Stat(filepath.Join(localDir, name)); err != nil {
			t.Fatalf("variant artifact %s was deleted: %v", name, err)
		}
	}
}

func TestRemoveIndexedPathPrunesDeletedDirectoryWithGeneratedSidecars(t *testing.T) {
	dir := t.TempDir()
	paths, err := core.NewPaths(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	rootPath := "/shows"
	localRoot := filepath.Join(dir, "media")
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{RootPath: rootPath, RootID: 1, LocalPath: localRoot}, []core.CloudIndexEntry{
		{ID: 1, ParentID: 0, Path: "/shows", Name: "shows", IsDir: true},
		{ID: 2, ParentID: 1, Path: "/shows/Show", Name: "Show", IsDir: true},
		{ID: 3, ParentID: 2, Path: "/shows/Show/Season 1", Name: "Season 1", IsDir: true},
		{ID: 4, ParentID: 3, Path: "/shows/Show/Season 1/episode.mkv", Name: "episode.mkv", Size: 10},
	}); err != nil {
		t.Fatal(err)
	}
	showDir := filepath.Join(localRoot, "shows", "Show")
	seasonDir := filepath.Join(showDir, "Season 1")
	if err := os.MkdirAll(seasonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, filename := range []string{
		filepath.Join(seasonDir, "episode.strm"),
		filepath.Join(seasonDir, "episode.nfo"),
		filepath.Join(seasonDir, "episode-thumb.jpg"),
		filepath.Join(showDir, "tvshow.nfo"),
		filepath.Join(showDir, "poster.jpg"),
		filepath.Join(showDir, "fanart.jpg"),
	} {
		if err := os.WriteFile(filename, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveStrmManifest(filepath.Join(paths.ConfigDir, "strm.db"), localRoot, strmManifest{
		PanPath: rootPath,
		Files:   []string{"shows/Show/Season 1/episode.strm"},
	}); err != nil {
		t.Fatal(err)
	}
	flowpan := &Flowpan{paths: paths, config: core.Config{StrmLocalPath: localRoot, StrmPanPath: rootPath, StrmMediaExts: "mp4"}}
	removed, err := flowpan.removeIndexedPath(flowpan.Config(), rootPath, "/shows/Show", &IncrementalSyncResult{})
	if err != nil {
		t.Fatal(err)
	}
	if removed == 0 {
		t.Fatal("expected deleted directory artifacts to be counted")
	}
	if _, err := os.Stat(showDir); !os.IsNotExist(err) {
		t.Fatalf("expected deleted show directory to be pruned, stat err=%v", err)
	}
	entries, err := core.ListCloudIndexEntriesByPrefix(paths, rootPath, "/shows/Show")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected deleted cloud index subtree to be empty, got %d entries", len(entries))
	}
}

func TestRemoveIndexedPathDeletesLocalDirectoryTree(t *testing.T) {
	dir := t.TempDir()
	paths, err := core.NewPaths(filepath.Join(dir, "config"))
	if err != nil {
		t.Fatal(err)
	}
	rootPath := "/movies"
	localRoot := filepath.Join(dir, "media")
	if err := core.ReplaceCloudIndex(paths, core.CloudIndexRoot{RootPath: rootPath, RootID: 1, LocalPath: localRoot}, []core.CloudIndexEntry{
		{ID: 1, ParentID: 0, Path: "/movies", Name: "movies", IsDir: true},
		{ID: 2, ParentID: 1, Path: "/movies/Movie", Name: "Movie", IsDir: true},
		{ID: 3, ParentID: 2, Path: "/movies/Movie/movie.mkv", Name: "movie.mkv", Size: 10},
	}); err != nil {
		t.Fatal(err)
	}
	localDir := filepath.Join(localRoot, "movies", "Movie")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"movie.strm", "movie.nfo", "movie-poster.jpg", "season.nfo", "notes.md"} {
		if err := os.WriteFile(filepath.Join(localDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flowpan := &Flowpan{paths: paths, config: core.Config{StrmLocalPath: localRoot, StrmPanPath: rootPath, StrmMediaExts: "mkv"}}
	if _, err := flowpan.removeIndexedPath(flowpan.Config(), rootPath, "/movies/Movie", &IncrementalSyncResult{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(localDir); !os.IsNotExist(err) {
		t.Fatalf("expected deleted cloud directory to remove local directory tree, stat err=%v", err)
	}
}
