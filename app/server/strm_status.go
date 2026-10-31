package server

import (
	"net/http"
	"strings"
)

const (
	strmTask115Generate    = "115_generate"
	strmTask115Assets      = "115_assets"
	strmTask115Incremental = "115_incremental"
)

var strm115WriteTasks = [...]string{
	strmTask115Generate,
	strmTask115Assets,
	strmTask115Incremental,
}

type strmTaskProgress struct {
	Message   string `json:"message"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func (s *server) beginStrmTask(key string) bool {
	s.strmTaskMu.Lock()
	defer s.strmTaskMu.Unlock()
	if s.strmTasks == nil {
		s.strmTasks = make(map[string]bool)
	}
	if is115StrmWriteTask(key) {
		for _, task := range strm115WriteTasks {
			if s.strmTasks[task] {
				return false
			}
		}
	} else if s.strmTasks[key] {
		return false
	}
	s.strmTasks[key] = true
	return true
}

func is115StrmWriteTask(key string) bool {
	for _, task := range strm115WriteTasks {
		if key == task {
			return true
		}
	}
	return false
}

func (s *server) endStrmTask(key string) {
	s.strmTaskMu.Lock()
	if s.strmTasks != nil {
		delete(s.strmTasks, key)
	}
	s.strmTaskMu.Unlock()
}

func (s *server) strmTaskSnapshot() map[string]bool {
	s.strmTaskMu.Lock()
	tasks := make(map[string]bool, len(s.strmTasks))
	for key, value := range s.strmTasks {
		tasks[key] = value
	}
	s.strmTaskMu.Unlock()
	return tasks
}

func (s *server) handleStrmStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	tasks := s.strmTaskSnapshot()
	writeAPIOK(w, map[string]any{
		"tasks":    tasks,
		"progress": s.strmProgressSnapshot(),
		"running": tasks[strmTask115Generate] ||
			tasks[strmTask115Assets] ||
			tasks[strmTask115Incremental],
	})
}

func (s *server) strmProgressSnapshot() map[string]strmTaskProgress {
	text, err := s.readRuntimeLogTail(240)
	if err != nil || strings.TrimSpace(text) == "" {
		return map[string]strmTaskProgress{}
	}
	progress := make(map[string]strmTaskProgress)
	for _, line := range strings.Split(text, "\n") {
		key, item, ok := parseStrmProgressLine(line)
		if !ok {
			continue
		}
		progress[key] = item
	}
	return progress
}

func parseStrmProgressLine(line string) (string, strmTaskProgress, bool) {
	line = strings.TrimSpace(line)
	if len(line) < 21 {
		return "", strmTaskProgress{}, false
	}
	stamp := strings.TrimSpace(line[:19])
	body := strings.TrimSpace(line[19:])
	if body == "" {
		return "", strmTaskProgress{}, false
	}

	key := ""
	message := ""
	switch {
	case strings.HasPrefix(body, "[strm-assets] "):
		key = strmTask115Assets
		message = strings.TrimSpace(strings.TrimPrefix(body, "[strm-assets] "))
	case strings.HasPrefix(body, "[strm] "):
		message = strings.TrimSpace(strings.TrimPrefix(body, "[strm] "))
		lower := strings.ToLower(message)
		switch {
		case strings.Contains(lower, "asset download") || strings.Contains(message, "附属文件"):
			key = strmTask115Assets
		case looksLikeIncrementalProgress(lower, message):
			key = strmTask115Incremental
		default:
			key = strmTask115Generate
		}
	default:
		return "", strmTaskProgress{}, false
	}

	if message == "" {
		return "", strmTaskProgress{}, false
	}
	return key, strmTaskProgress{
		Message:   message,
		UpdatedAt: stamp,
	}, true
}

func looksLikeIncrementalProgress(lower string, message string) bool {
	if strings.Contains(lower, "incremental") || strings.Contains(lower, "events=") || strings.Contains(message, "增量") {
		return true
	}
	idx := strings.Index(lower, "processed=")
	if idx < 0 {
		return false
	}
	rest := message[idx+len("processed="):]
	if fields := strings.Fields(rest); len(fields) > 0 {
		return strings.Contains(fields[0], "/")
	}
	return strings.Contains(rest, "/")
}
