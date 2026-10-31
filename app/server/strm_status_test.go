package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestParseStrmProgressLine(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		wantKey string
		wantMsg string
	}{
		{
			name:    "115 full",
			line:    "2026-07-10 10:00:00 [strm] 实时进度 processed=25 generated=10",
			wantKey: strmTask115Generate,
			wantMsg: "实时进度 processed=25 generated=10",
		},
		{
			name:    "115 incremental",
			line:    "2026-07-10 10:00:00 [strm] 增量进度 processed=2/8 generated=1",
			wantKey: "115_incremental",
			wantMsg: "增量进度 processed=2/8 generated=1",
		},
		{
			name:    "115 incremental events",
			line:    "2026-07-10 10:00:00 [strm] incremental start events=8 root=/media",
			wantKey: "115_incremental",
			wantMsg: "incremental start events=8 root=/media",
		},
		{
			name:    "115 assets",
			line:    "2026-07-10 10:00:00 [strm-assets] 实时进度 processed=50 downloaded=8",
			wantKey: strmTask115Assets,
			wantMsg: "实时进度 processed=50 downloaded=8",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			key, progress, ok := parseStrmProgressLine(tc.line)
			if !ok {
				t.Fatal("expected line to be parsed")
			}
			if key != tc.wantKey {
				t.Fatalf("key = %q, want %q", key, tc.wantKey)
			}
			if progress.Message != tc.wantMsg {
				t.Fatalf("message = %q, want %q", progress.Message, tc.wantMsg)
			}
			if progress.UpdatedAt != "2026-07-10 10:00:00" {
				t.Fatalf("updated_at = %q", progress.UpdatedAt)
			}
		})
	}
}

func TestParseStrmProgressLineIgnoresDetailLine(t *testing.T) {
	line := "2026-07-10 10:00:00 [strm][success] path=/media/a.strm reason=reused"
	if _, _, ok := parseStrmProgressLine(line); ok {
		t.Fatal("detail line should be ignored")
	}
}

func TestHandleStrmStatusIncludesProgress(t *testing.T) {
	home := t.TempDir()
	s, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	s.runtimeLogFile = filepath.Join(home, "flowpan.log")
	s.strmTasks = map[string]bool{
		strmTask115Generate: true,
	}
	logText := "" +
		"2026-07-10 10:00:00 [strm] 实时进度 processed=25 generated=10\n" +
		"2026-07-10 10:00:02 [strm] 增量进度 processed=2/8 generated=1\n" +
		"2026-07-10 10:00:04 [strm] 实时进度 processed=50 generated=30"
	if err := os.WriteFile(s.runtimeLogFile, []byte(logText), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/strm/status", nil)
	rec := httptest.NewRecorder()
	s.handleStrmStatus(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	var payload struct {
		Code int `json:"code"`
		Data struct {
			Tasks    map[string]bool             `json:"tasks"`
			Progress map[string]strmTaskProgress `json:"progress"`
			Running  bool                        `json:"running"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Code != 200 {
		t.Fatalf("code = %d", payload.Code)
	}
	if !payload.Data.Running {
		t.Fatal("expected running=true")
	}
	if !payload.Data.Tasks[strmTask115Generate] {
		t.Fatal("expected 115 full task running")
	}
	if got := payload.Data.Progress[strmTask115Generate].Message; got != "实时进度 processed=50 generated=30" {
		t.Fatalf("115 progress = %q", got)
	}
	if got := payload.Data.Progress["115_incremental"].Message; got != "增量进度 processed=2/8 generated=1" {
		t.Fatalf("incremental progress = %q", got)
	}
}
