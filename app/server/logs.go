package server

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const runtimeLogEventLines = 300
const runtimeLogEventMaxBytes = 256 * 1024
const runtimeLogEventAppendMaxBytes = 64 * 1024
const runtimeLogEventHeartbeat = 15 * time.Second

type logsPageData struct {
	Text string `json:"text"`
}

type runtimeLogEventMessage struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	Size int64  `json:"size,omitempty"`
}

func (s *server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	limit := 1000
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if value, parseErr := strconv.Atoi(raw); parseErr == nil && value > 0 {
			limit = value
		}
	}
	if limit > 200000 {
		limit = 200000
	}
	text, err := s.readRuntimeLogTail(limit)
	if err != nil {
		writeJSON(w, http.StatusOK, cloudResponse{Code: 500, Data: map[string]any{}, Msg: "读取日志失败"})
		return
	}
	writeAPIOK(w, logsPageData{Text: redactRuntimeLogSecrets(text)})
}

func (s *server) handleLogsClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	if err := s.clearRuntimeLogs(); err != nil {
		writeJSON(w, http.StatusOK, cloudResponse{Code: 500, Data: map[string]any{}, Msg: "清空日志失败"})
		return
	}
	writeAPIOK(w, nil, "日志已清空")
}

func (s *server) handleLogsEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	header := w.Header()
	header.Set("Content-Type", "text/event-stream; charset=utf-8")
	header.Set("Cache-Control", "no-cache, no-store, must-revalidate")
	header.Set("Connection", "keep-alive")
	header.Set("X-Accel-Buffering", "no")
	if _, err := w.Write([]byte("retry: 3000\n\n")); err != nil {
		return
	}
	flusher.Flush()

	text, err := s.readRuntimeLogTailForEvents()
	if err != nil {
		text = "读取日志失败：" + err.Error()
	}
	offset, err := s.runtimeLogCurrentSize()
	if err != nil {
		offset = 0
	}
	lastSentAt := time.Now()
	if !writeRuntimeLogEvent(w, flusher, runtimeLogEventMessage{Type: "init", Text: text, Size: offset}) {
		return
	}

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}

		delta, nextOffset, reset, err := s.readRuntimeLogAppend(offset, runtimeLogEventAppendMaxBytes)
		if err != nil {
			if time.Since(lastSentAt) >= runtimeLogEventHeartbeat {
				lastSentAt = time.Now()
				if !writeRuntimeLogEvent(w, flusher, runtimeLogEventMessage{Type: "heartbeat", Size: offset}) {
					return
				}
			}
			continue
		}
		if reset {
			text, err := s.readRuntimeLogTailForEvents()
			if err != nil {
				text = "读取日志失败：" + err.Error()
			}
			offset = nextOffset
			lastSentAt = time.Now()
			if !writeRuntimeLogEvent(w, flusher, runtimeLogEventMessage{Type: "init", Text: text, Size: offset}) {
				return
			}
			continue
		}
		offset = nextOffset
		if delta != "" {
			lastSentAt = time.Now()
			if !writeRuntimeLogEvent(w, flusher, runtimeLogEventMessage{Type: "append", Text: delta, Size: offset}) {
				return
			}
		} else if time.Since(lastSentAt) >= runtimeLogEventHeartbeat {
			lastSentAt = time.Now()
			if !writeRuntimeLogEvent(w, flusher, runtimeLogEventMessage{Type: "heartbeat", Size: offset}) {
				return
			}
		}
	}
}

func writeRuntimeLogEvent(w http.ResponseWriter, flusher http.Flusher, msg runtimeLogEventMessage) bool {
	msg.Text = redactRuntimeLogSecrets(msg.Text)
	data, err := json.Marshal(msg)
	if err != nil {
		return false
	}
	if _, err := w.Write([]byte("data: ")); err != nil {
		return false
	}
	if _, err := w.Write(data); err != nil {
		return false
	}
	if _, err := w.Write([]byte("\n\n")); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func (s *server) readRuntimeLogTailForEvents() (string, error) {
	text, err := s.readRuntimeLogTail(runtimeLogEventLines)
	if err != nil {
		return "", err
	}
	return limitRuntimeLogTextBytes(text, runtimeLogEventMaxBytes), nil
}

func limitRuntimeLogTextBytes(text string, maxBytes int) string {
	if maxBytes <= 0 || len([]byte(text)) <= maxBytes {
		return text
	}
	start := len(text) - maxBytes
	for start < len(text) && !utf8.RuneStart(text[start]) {
		start++
	}
	return "...\n" + text[start:]
}

func (s *server) runtimeLogCurrentSize() (int64, error) {
	s.runtimeLogMu.Lock()
	defer s.runtimeLogMu.Unlock()
	info, err := os.Stat(s.runtimeLogFile)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	return info.Size(), nil
}

func (s *server) readRuntimeLogAppend(offset int64, maxBytes int64) (string, int64, bool, error) {
	s.runtimeLogMu.Lock()
	defer s.runtimeLogMu.Unlock()
	info, err := os.Stat(s.runtimeLogFile)
	if err != nil {
		if os.IsNotExist(err) {
			return "", 0, offset > 0, nil
		}
		return "", offset, false, err
	}
	size := info.Size()
	if size < offset {
		return "", size, true, nil
	}
	if size == offset {
		return "", size, false, nil
	}
	start := offset
	truncated := false
	if maxBytes > 0 && size-start > maxBytes {
		start = size - maxBytes
		truncated = true
	}
	file, err := os.Open(s.runtimeLogFile)
	if err != nil {
		return "", offset, false, err
	}
	defer func() { _ = file.Close() }()
	if _, err := file.Seek(start, 0); err != nil {
		return "", offset, false, err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return "", offset, false, err
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	if truncated {
		if index := strings.IndexByte(text, '\n'); index >= 0 && index+1 < len(text) {
			text = text[index+1:]
		}
		text = "...\n" + text
	}
	return text, size, false, nil
}

func (s *server) readRuntimeLogTail(maxLines int) (string, error) {
	if maxLines <= 0 {
		return "", nil
	}
	lines := make([]string, 0, maxLines)
	s.runtimeLogMu.Lock()
	defer s.runtimeLogMu.Unlock()
	for _, file := range runtimeLogReadFiles(s.runtimeLogFile) {
		data, err := os.ReadFile(file)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return "", err
		}
		textData := strings.TrimPrefix(string(data), "\ufeff")
		scanner := bufio.NewScanner(strings.NewReader(textData))
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
			if len(lines) > maxLines {
				copy(lines, lines[len(lines)-maxLines:])
				lines = lines[:maxLines]
			}
		}
		if err := scanner.Err(); err != nil {
			return "", err
		}
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n"), nil
}

func (s *server) clearRuntimeLogs() error {
	s.resetRuntimeLogNoise()
	s.runtimeLogMu.Lock()
	defer s.runtimeLogMu.Unlock()
	for _, file := range runtimeLogReadFiles(s.runtimeLogFile) {
		if file == s.runtimeLogFile {
			_ = os.MkdirAll(filepath.Dir(file), 0o755)
			if err := os.WriteFile(file, []byte{}, 0o644); err != nil {
				return err
			}
			continue
		}
		if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func runtimeLogReadFiles(base string) []string {
	files := make([]string, 0, runtimeLogMaxFiles)
	for i := runtimeLogMaxFiles - 1; i >= 1; i-- {
		files = append(files, rotatedRuntimeLogPath(base, i))
	}
	return append(files, base)
}
