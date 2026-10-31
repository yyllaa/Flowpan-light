package service

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func TestNormalizeOrganizeRecognitionName(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "append original extension", input: "王牌御史.S01E00", want: "王牌御史.S01E00.mkv"},
		{name: "keep original extension", input: "王牌御史.S01E00.MKV", want: "王牌御史.S01E00.MKV"},
		{name: "replace typed media extension", input: "王牌御史.S01E00.mp4", want: "王牌御史.S01E00.mkv"},
		{name: "keep year suffix", input: "王牌御史.2024", want: "王牌御史.2024.mkv"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeOrganizeRecognitionName("原名称.mkv", tt.input)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("normalizeOrganizeRecognitionName() = %q, want %q", got, tt.want)
			}
		})
	}
	if _, err := normalizeOrganizeRecognitionName("原名称.mkv", "目录/文件"); err == nil {
		t.Fatal("path separator should be rejected")
	}
}

func TestOrganizeRecognitionFailureClassification(t *testing.T) {
	for _, message := range []string{
		"TMDB 未命中，AI 辅助后仍无法确认",
		"TMDB 同组连续失败 3 次，已跳过重复请求",
		"AI 连续失败 5 次",
		"剧集未识别出集数",
	} {
		if !isOrganizeRecognitionFailure(message) {
			t.Fatalf("%q should be a recognition failure", message)
		}
	}
	for _, message := range []string{"重命名失败：timeout", "移动失败：permission denied", "目标目录创建失败"} {
		if isOrganizeRecognitionFailure(message) {
			t.Fatalf("%q should not be a recognition failure", message)
		}
	}
}

func TestLegacy115RecognitionFailureIsActionable(t *testing.T) {
	entry := OrganizeLogEntry{
		Provider: "115",
		FileID:   123,
		Status:   "failed",
		Message:  "TMDB 未命中，AI 辅助后仍无法确认",
	}
	if !organizeRecognitionLogActionable(entry) {
		t.Fatal("legacy 115 recognition failure should remain actionable")
	}
}

func TestValidateOrganizeFailedPathConflicts(t *testing.T) {
	base := OrganizeConfigPayload{
		SourcePath: "/待整理",
		MoviePath:  "/电影",
		TVPath:     "/剧集",
		FailedPath: "/整理失败",
	}
	tests := []struct {
		name       string
		failedPath string
		wantError  bool
	}{
		{name: "same as source", failedPath: "/待整理", wantError: true},
		{name: "inside movie library", failedPath: "/电影/整理失败", wantError: true},
		{name: "separate tree", failedPath: "/归档/剧集", wantError: false},
		{name: "similar prefix is allowed", failedPath: "/电影失败", wantError: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base
			cfg.FailedPath = tt.failedPath
			err115 := validateOrganizeConfig(cfg)
			if (err115 != nil) != tt.wantError {
				t.Fatalf("validateOrganizeConfig() error = %v, wantError %t", err115, tt.wantError)
			}
		})
	}

	for _, failedPath := range []string{"/媒体", "/媒体/电影/失败"} {
		cfg := base
		cfg.MoviePath = "/媒体/电影"
		cfg.FailedPath = failedPath
		if err := validateOrganizeConfig(cfg); err == nil {
			t.Fatalf("failed path %q containing movie library should be rejected", failedPath)
		}
	}
}

func TestSaveOrganizeConfigRejectsFailedPathConflicts(t *testing.T) {
	tests := []struct {
		name    string
		payload OrganizeConfigPayload
	}{
		{name: "115", payload: OrganizeConfigPayload{FailedPath: "/电影/整理失败"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths, err := core.NewPaths(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			f := &Flowpan{
				paths: paths,
				config: core.Config{
					OrganizeSourcePath: "/待整理",
					OrganizeMoviePath:  "/电影",
					OrganizeTVPath:     "/剧集",
					OrganizeFailedPath: "/整理失败",
				},
			}
			if _, err := f.SaveOrganizeConfig(tt.payload); err == nil {
				t.Fatal("conflicting failed path should not be saved")
			}
		})
	}
}

func TestOrganizeLogWriterRetainsSaveError(t *testing.T) {
	writer, err := newOrganizeLogWriter(core.Paths{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := writer.Save(OrganizeLogEntry{}); !errors.Is(err, sql.ErrConnDone) {
		t.Fatalf("Save() error = %v, want %v", err, sql.ErrConnDone)
	}
	if !errors.Is(writer.Err(), sql.ErrConnDone) {
		t.Fatalf("Err() = %v, want %v", writer.Err(), sql.ErrConnDone)
	}
}

func TestResolve115OrganizeParentPathUsesCurrentParentChain(t *testing.T) {
	entries := map[int64]p115.Entry{
		110: {ID: 110, ParentID: 100, Name: "外部改名后的目录", IsDir: true},
	}
	lookup := func(_ context.Context, id int64) (p115.Entry, error) {
		entry, ok := entries[id]
		if !ok {
			return p115.Entry{}, errors.New("not found")
		}
		return entry, nil
	}
	got, err := resolve115OrganizeParentPath(context.Background(), "/待整理", 100, 110, lookup)
	if err != nil {
		t.Fatal(err)
	}
	if got != "/待整理/外部改名后的目录" {
		t.Fatalf("parent path = %q", got)
	}

	entries[110] = p115.Entry{ID: 110, ParentID: 200, Name: "已外部移动", IsDir: true}
	entries[200] = p115.Entry{ID: 200, ParentID: 0, Name: "电影", IsDir: true}
	if _, err := resolve115OrganizeParentPath(context.Background(), "/待整理", 100, 110, lookup); err == nil {
		t.Fatal("file moved outside source should be rejected")
	}
}

func TestOrganizeRecognitionRetryBudget(t *testing.T) {
	for _, successAt := range []int{0, 2, 4} {
		calls := 0
		_, err := retryOrganizeRecognition(context.Background(), func() (organizeRecognizedMedia, error) {
			calls++
			if calls == successAt {
				return organizeRecognizedMedia{}, nil
			}
			return organizeRecognizedMedia{}, errors.New("TMDB 未命中")
		})
		want := successAt
		if want == 0 {
			want = 4
		}
		if calls != want {
			t.Fatalf("successAt=%d calls=%d want=%d", successAt, calls, want)
		}
		if successAt == 0 && (err == nil || !strings.HasPrefix(err.Error(), organizeRecognitionExhaustedPrefix)) {
			t.Fatalf("missing exhaustion error: %v", err)
		}
		if successAt > 0 && err != nil {
			t.Fatal(err)
		}
	}
}

func TestOrganizeRecognitionRetryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	_, err := retryOrganizeRecognition(ctx, func() (organizeRecognizedMedia, error) {
		calls++
		cancel()
		return organizeRecognizedMedia{}, errors.New("TMDB 请求取消")
	})
	if calls != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestOrganizeRecognitionDoesNotRetryUnrelatedErrors(t *testing.T) {
	calls := 0
	original := errors.New("target directory error")
	_, err := retryOrganizeRecognition(context.Background(), func() (organizeRecognizedMedia, error) {
		calls++
		return organizeRecognizedMedia{}, original
	})
	if calls != 1 || err != original {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestOrganizeRecognitionBudgetSharedAcrossPlanningPasses(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()
	rt, err := newOrganizeRuntime(OrganizeConfigPayload{MediaExts: "mkv", GPTStatus: "disabled", TMDBAPIKey: "key"})
	if err != nil {
		t.Fatal(err)
	}
	rt.tmdb = &organizeTMDBClient{httpClient: server.Client(), baseURL: server.URL + "/3", apiKey: "key", language: "zh-CN"}
	item := p115.Entry{ID: 123, Name: "Bad.Show.S01E01.tmdb-404.mkv", Path: "/待整理/Bad Show/Season 1/Bad.Show.S01E01.tmdb-404.mkv"}
	for pass := 0; pass < 3; pass++ {
		_, reason := rt.buildPlan(context.Background(), nil, item)
		if !strings.HasPrefix(reason, organizeRecognitionExhaustedPrefix) {
			t.Fatalf("pass=%d reason=%s", pass, reason)
		}
	}
	if calls != 4 {
		t.Fatalf("requests=%d want=4", calls)
	}
	if len(rt.recognitionFailures) != 1 {
		t.Fatalf("exhausted entries=%d", len(rt.recognitionFailures))
	}
}

func TestOrganizeExhaustedFailureSkippedAcrossRuns(t *testing.T) {
	paths := core.Paths{ConfigDir: t.TempDir()}
	for _, entry := range []OrganizeLogEntry{
		{Provider: "115", FileID: 11, Status: "failed", Message: organizeRecognitionExhaustedPrefix + "TMDB 未命中；移入整理失败目录失败：网络错误"},
		{Provider: "115", FileID: 12, Status: "failed", Message: "移动失败"},
	} {
		if err := saveOrganizeLog(paths, entry); err != nil {
			t.Fatal(err)
		}
	}
	pending, err := pendingOrganizeProviderFileIDs(paths, "115")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pending["11"]; !ok {
		t.Fatal("exhausted item would retry automatically")
	}
	if _, ok := pending["12"]; ok {
		t.Fatal("unrelated failure should retain previous behavior")
	}
	if err := saveOrganizeLog(paths, OrganizeLogEntry{Provider: "115", FileID: 11, Status: "moved"}); err != nil {
		t.Fatal(err)
	}
	pending, err = pendingOrganizeProviderFileIDs(paths, "115")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pending["11"]; ok {
		t.Fatal("manual success must clear exhausted state")
	}
}

func TestOrganizeFailureFinalizationDoesNotDuplicateLog(t *testing.T) {
	paths := core.Paths{ConfigDir: t.TempDir()}
	writer, err := newOrganizeLogWriter(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := writer.Save(OrganizeLogEntry{Provider: "115", FileID: 11, Status: "failed", Message: organizeRecognitionExhaustedPrefix + "TMDB 未命中"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Save(OrganizeLogEntry{Provider: "115", FileID: 12, Name: "同名剧集.mkv", Status: "moved", Message: "正常资源"}); err != nil {
		t.Fatal(err)
	}
	writer.UpdateFailure(12, "/整理失败/剧集", "；源目录已移入整理失败目录")
	writer.UpdateFailure(11, "/整理失败/剧集", "；源目录已移入整理失败目录")
	if err := writer.Err(); err != nil {
		t.Fatal(err)
	}
	logs, err := listOrganizeLogsByProvider(paths, "115", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 {
		t.Fatalf("logs=%+v", logs)
	}
	for _, entry := range logs {
		if entry.FileID == 12 && (entry.TargetPath != "" || entry.Message != "正常资源") {
			t.Fatalf("unrelated success changed: %+v", entry)
		}
		if entry.FileID == 11 && (entry.TargetPath != "/整理失败/剧集" || !strings.Contains(entry.Message, "源目录已移入")) {
			t.Fatalf("logs=%+v", logs)
		}
	}
}
