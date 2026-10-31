package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactRuntimeLogSecretsHidesTelegramBotToken(t *testing.T) {
	token := "123456:secret-token"
	text := `Get "https://api.telegram.org/bot` + token + `/getUpdates?timeout=25": EOF`
	redacted := redactRuntimeLogSecrets(text)
	if strings.Contains(redacted, token) {
		t.Fatalf("telegram token leaked: %s", redacted)
	}
	if !strings.Contains(redacted, "api.telegram.org/bot<redacted>/getUpdates") {
		t.Fatalf("unexpected redacted log: %s", redacted)
	}
}

func TestAppendRuntimeLogRotatesAtTenMBAndKeepsTwentyFiles(t *testing.T) {
	home := t.TempDir()
	logFile := filepath.Join(home, "flowpan.log")
	if err := os.WriteFile(logFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(logFile, runtimeLogMaxBytes); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < runtimeLogMaxFiles; i++ {
		if err := os.WriteFile(rotatedRuntimeLogPath(logFile, i), []byte("old\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	s := &server{runtimeLogFile: logFile}
	s.appendRuntimeLog("[test] rotate")

	current, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(current), "[test] rotate") {
		t.Fatalf("current log missing new line: %q", string(current))
	}
	if info, err := os.Stat(rotatedRuntimeLogPath(logFile, 1)); err != nil || info.Size() != runtimeLogMaxBytes {
		t.Fatalf("rotated .1 size mismatch info=%v err=%v", info, err)
	}
	if _, err := os.Stat(rotatedRuntimeLogPath(logFile, runtimeLogMaxFiles)); !os.IsNotExist(err) {
		t.Fatalf("unexpected extra rotated log: %v", err)
	}
}

func TestReadRuntimeLogTailIncludesRotatedFilesAndClearRemovesThem(t *testing.T) {
	home := t.TempDir()
	logFile := filepath.Join(home, "flowpan.log")
	if err := os.WriteFile(rotatedRuntimeLogPath(logFile, 2), []byte("oldest\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rotatedRuntimeLogPath(logFile, 1), []byte("middle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logFile, []byte("newest\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	s := &server{runtimeLogFile: logFile}
	text, err := s.readRuntimeLogTail(3)
	if err != nil {
		t.Fatal(err)
	}
	if text != "oldest\nmiddle\nnewest" {
		t.Fatalf("unexpected tail: %q", text)
	}
	if err := s.clearRuntimeLogs(); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < runtimeLogMaxFiles; i++ {
		if _, err := os.Stat(rotatedRuntimeLogPath(logFile, i)); !os.IsNotExist(err) {
			t.Fatalf("rotated log still exists index=%d err=%v", i, err)
		}
	}
	current, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(current) != 0 {
		t.Fatalf("current log not cleared: %q", string(current))
	}
}

func TestReadRuntimeLogAppendTracksGrowthAndReset(t *testing.T) {
	home := t.TempDir()
	logFile := filepath.Join(home, "flowpan.log")
	if err := os.WriteFile(logFile, []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &server{runtimeLogFile: logFile}
	offset, err := s.runtimeLogCurrentSize()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logFile, []byte("a\nb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	delta, next, reset, err := s.readRuntimeLogAppend(offset, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if reset || delta != "b\n" || next <= offset {
		t.Fatalf("unexpected append delta=%q next=%d reset=%t offset=%d", delta, next, reset, offset)
	}
	if err := os.WriteFile(logFile, []byte("c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	delta, _, reset, err = s.readRuntimeLogAppend(next, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if !reset || delta != "" {
		t.Fatalf("expected reset after shrink delta=%q reset=%t", delta, reset)
	}
}

func TestTranslateRuntimeLogKeepsRelPathKey(t *testing.T) {
	line := `[emby] skip reason=not-strm path=http://127.0.0.1:8088/api/share-import/playback?record_id=3&rel_path=Movie.mkv&source_id=11`
	got := localizeRuntimeLog(line)
	if strings.Contains(got, "rel_路径=") {
		t.Fatalf("rel_path key was corrupted: %s", got)
	}
	if !strings.Contains(got, "rel_path=Movie.mkv") {
		t.Fatalf("rel_path key missing: %s", got)
	}
}
