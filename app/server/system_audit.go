package server

import (
	"net/http"
	"strings"
	"time"

	"flowpan/app/service"
)

type systemAuditResponse struct {
	GeneratedAt string               `json:"generated_at"`
	OK          bool                 `json:"ok"`
	Summary     systemAuditSummary   `json:"summary"`
	Checks      []systemAuditCheck   `json:"checks"`
	Findings    []systemAuditFinding `json:"findings"`
}

type systemAuditSummary struct {
	Checks   int `json:"checks"`
	Passed   int `json:"passed"`
	Warnings int `json:"warnings"`
	Failed   int `json:"failed"`
	Findings int `json:"findings"`
}

type systemAuditCheck struct {
	Scope   string `json:"scope"`
	State   string `json:"state"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

type systemAuditFinding struct {
	ID         string `json:"id"`
	Level      string `json:"level"`
	Title      string `json:"title"`
	Detail     string `json:"detail,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
	Count      int    `json:"count,omitempty"`
}

func (s *server) handleSystemAudit(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	audit := systemAuditResponse{
		GeneratedAt: time.Now().Format(time.RFC3339),
		OK:          true,
	}
	audit.addCheck("system.version", "pass", "version loaded", flowpan.UpdateStatus().CurrentVersion)
	audit.addPluginHealthChecks(s, flowpan.PluginRegistry())
	audit.addPluginTaskChecks(s)
	logTail := audit.readRuntimeLogTail(s)
	currentLogTail, currentSince := currentRuntimeLogWindow(logTail)
	audit.addStrmChecks(s, currentSince)
	audit.addRuntimeLogFindings(currentLogTail, currentSince)
	audit.Summary.Findings = len(audit.Findings)
	writeAPIOK(w, audit)
}

func (a *systemAuditResponse) addCheck(scope string, state string, message string, detail string) {
	state = strings.TrimSpace(state)
	if state == "" {
		state = "warning"
	}
	a.Checks = append(a.Checks, systemAuditCheck{
		Scope:   strings.TrimSpace(scope),
		State:   state,
		Message: strings.TrimSpace(message),
		Detail:  strings.TrimSpace(detail),
	})
	a.Summary.Checks++
	switch state {
	case "pass":
		a.Summary.Passed++
	case "warning":
		a.Summary.Warnings++
	default:
		a.Summary.Failed++
		a.OK = false
	}
}

func (a *systemAuditResponse) addFinding(id string, level string, title string, detail string, suggestion string, count int) {
	if count == 0 {
		return
	}
	a.Findings = append(a.Findings, systemAuditFinding{
		ID:         id,
		Level:      level,
		Title:      title,
		Detail:     trimAuditDetail(detail),
		Suggestion: suggestion,
		Count:      count,
	})
}

func (a *systemAuditResponse) addPluginHealthChecks(s *server, registry service.PluginRegistry) {
	health := service.ValidatePluginRegistry(registry)
	s.appendPluginRegistryHTTPHealth(&health, registry)
	if health.OK {
		a.addCheck("plugins.registry", "pass", "plugin registry healthy", health.Version)
		return
	}
	a.addCheck("plugins.registry", "fail", "plugin registry has failed checks", health.Version)
	failed := 0
	warnings := 0
	for _, check := range health.Checks {
		switch check.State {
		case "warning":
			warnings++
		case "pass":
		default:
			failed++
		}
	}
	a.addFinding("plugin_registry_health", "error", "Plugin registry contract has issues", health.Version, "Open /api/plugins/registry/health for exact checks.", failed+warnings)
}

func (a *systemAuditResponse) addPluginTaskChecks(s *server) {
	running := s.pluginActionRunningSnapshot()
	tasks := s.pluginTaskSnapshot("")
	failed := 0
	interrupted := 0
	for _, task := range tasks {
		switch task.Status {
		case "failed":
			failed++
		case "interrupted":
			interrupted++
		}
	}
	if len(running) > 0 {
		a.addCheck("plugins.tasks", "warning", "plugin actions are running", strings.Join(mapKeys(running), ","))
	} else {
		a.addCheck("plugins.tasks", "pass", "no plugin action is running", "")
	}
	a.addFinding("plugin_task_failures", "warning", "Recent plugin tasks failed or were interrupted", "", "Open /api/plugins/registry/tasks to inspect failed task messages.", failed+interrupted)
}

func (a *systemAuditResponse) addStrmChecks(s *server, currentSince string) {
	tasks := s.strmTaskSnapshot()
	progress := s.strmProgressSnapshot()
	running := tasks[strmTask115Generate] || tasks[strmTask115Assets] || tasks[strmTask115Incremental]
	if running {
		a.addCheck("strm.tasks", "warning", "STRM task is running", strings.Join(mapKeysBool(tasks), ","))
	} else {
		a.addCheck("strm.tasks", "pass", "no STRM task is running", "")
	}
	for key, item := range progress {
		if currentSince != "" && item.UpdatedAt != "" && item.UpdatedAt < currentSince {
			continue
		}
		if auditActionableFailure(item.Message) {
			a.addFinding("strm_progress_"+key, "warning", "STRM progress includes a failure", item.Message, "Check source file paths and retry the STRM task after fixing the missing item.", 1)
		}
	}
}

func (a *systemAuditResponse) readRuntimeLogTail(s *server) string {
	text, err := s.readRuntimeLogTail(320)
	if err != nil || strings.TrimSpace(text) == "" {
		a.addCheck("runtime.logs", "warning", "runtime log is not readable", "")
		return ""
	}
	return text
}

func currentRuntimeLogWindow(text string) (string, string) {
	lines := strings.Split(text, "\n")
	start := 0
	since := ""
	for index, line := range lines {
		if strings.Contains(line, "[system] Flowpan 服务已启动") || strings.Contains(line, "[system] Flowpan service started") {
			start = index
			if len(line) >= 19 {
				since = strings.TrimSpace(line[:19])
			}
		}
	}
	return strings.Join(lines[start:], "\n"), since
}

func (a *systemAuditResponse) addRuntimeLogFindings(text string, currentSince string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	detail := "current boot"
	if currentSince != "" {
		detail = "since " + currentSince
	}
	a.addCheck("runtime.logs", "pass", "runtime log tail scanned", detail)

	counters := map[string]int{}
	samples := map[string]string{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(redactRuntimeLogSecrets(raw))
		lower := strings.ToLower(line)
		switch {
		case strings.Contains(line, "[notify][telegram]") && strings.Contains(lower, "photo failed"):
			trackAuditLog(counters, samples, "telegram_photo_failed", line)
		case strings.Contains(line, "[notify][wecom]") && strings.Contains(lower, "image http"):
			trackAuditLog(counters, samples, "wecom_image_failed", line)
		case strings.Contains(lower, "no such file or directory"):
			trackAuditLog(counters, samples, "missing_local_file", line)
		case strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "context canceled"):
			trackAuditLog(counters, samples, "network_timeout_or_cancel", line)
		case auditActionableFailure(line):
			trackAuditLog(counters, samples, "generic_failures", line)
		}
	}

	a.addFinding("telegram_photo_failed", "warning", "Telegram photo push fell back to text", samples["telegram_photo_failed"], "Keep the text fallback; check the image URL/content type when this count keeps growing.", counters["telegram_photo_failed"])
	a.addFinding("wecom_image_failed", "warning", "WeCom news image fetch failed", samples["wecom_image_failed"], "Check hosted image URL reachability from the container before sending news/mpnews.", counters["wecom_image_failed"])
	a.addFinding("missing_local_file", "warning", "Local media or STRM path was missing", samples["missing_local_file"], "Run STRM health check or confirm the mounted media path still exists.", counters["missing_local_file"])
	a.addFinding("network_timeout_or_cancel", "warning", "Recent external requests timed out or were canceled", samples["network_timeout_or_cancel"], "Check proxy/network stability if this repeats during scheduled tasks.", counters["network_timeout_or_cancel"])
	a.addFinding("generic_failures", "info", "Recent logs contain failure lines", samples["generic_failures"], "Use /api/logs for full context if this grows after a new change.", counters["generic_failures"])
}

func trackAuditLog(counters map[string]int, samples map[string]string, key string, line string) {
	counters[key]++
	samples[key] = line
}

func auditActionableFailure(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return false
	}
	for _, zeroMetric := range []string{
		"failed=0",
		"失败=0",
		"warnings=0",
		"warning=0",
	} {
		lower = strings.ReplaceAll(lower, zeroMetric, "")
	}
	return strings.Contains(lower, " failed") ||
		strings.Contains(lower, "failed:") ||
		strings.Contains(lower, "failed,") ||
		strings.Contains(lower, " failed ") ||
		strings.Contains(lower, "失败 ") ||
		strings.Contains(lower, "失败:") ||
		strings.Contains(lower, "失败，")
}

func trimAuditDetail(text string) string {
	text = strings.TrimSpace(text)
	if len(text) <= 220 {
		return text
	}
	return text[:220] + "..."
}

func mapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

func mapKeysBool(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for key, value := range values {
		if value {
			keys = append(keys, key)
		}
	}
	return keys
}
