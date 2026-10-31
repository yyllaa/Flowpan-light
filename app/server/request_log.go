package server

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"flowpan/app/core"
)

const runtimeLogThrottleWindow = 30 * time.Second
const runtimeLogMaxBytes int64 = 10 * 1024 * 1024
const runtimeLogMaxFiles = 20

var telegramBotTokenLogPattern = regexp.MustCompile(`(?i)(api\.telegram\.org/bot)[^/\s"?]+`)

func (s *server) appendRuntimeLog(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	if s.mergeRuntimeLog(line) {
		return
	}
	s.writeRuntimeLog(line)
}

func (s *server) writeRuntimeLog(line string) {
	s.runtimeLogMu.Lock()
	defer s.runtimeLogMu.Unlock()

	line = localizeRuntimeLog(redactRuntimeLogSecrets(line))
	timestamp := core.DisplayNow().Format(time.DateTime)
	logLine := timestamp + " " + line
	fmt.Println(logLine)

	if err := s.rotateRuntimeLogIfNeeded(int64(len([]byte(logLine))) + 1); err != nil {
		fmt.Fprintf(os.Stderr, "rotate runtime log failed: %v\n", err)
	}
	_ = os.MkdirAll(filepath.Dir(s.runtimeLogFile), 0o755)
	file, err := os.OpenFile(s.runtimeLogFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()

	_, _ = file.WriteString(logLine + "\n")
}

func redactRuntimeLogSecrets(text string) string {
	return telegramBotTokenLogPattern.ReplaceAllString(text, `${1}<redacted>`)
}

func (s *server) rotateRuntimeLogIfNeeded(incomingBytes int64) error {
	if runtimeLogMaxFiles <= 1 {
		return nil
	}
	info, err := os.Stat(s.runtimeLogFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Size() == 0 || info.Size()+incomingBytes <= runtimeLogMaxBytes {
		return nil
	}
	oldest := rotatedRuntimeLogPath(s.runtimeLogFile, runtimeLogMaxFiles-1)
	_ = os.Remove(oldest)
	for i := runtimeLogMaxFiles - 2; i >= 1; i-- {
		from := rotatedRuntimeLogPath(s.runtimeLogFile, i)
		to := rotatedRuntimeLogPath(s.runtimeLogFile, i+1)
		if _, statErr := os.Stat(from); statErr == nil {
			if renameErr := os.Rename(from, to); renameErr != nil {
				return renameErr
			}
		} else if !os.IsNotExist(statErr) {
			return statErr
		}
	}
	return os.Rename(s.runtimeLogFile, rotatedRuntimeLogPath(s.runtimeLogFile, 1))
}

func rotatedRuntimeLogPath(base string, index int) string {
	return fmt.Sprintf("%s.%d", base, index)
}

func (s *server) appendRuntimeLogThrottled(key string, format string, args ...any) {
	key = fmt.Sprint(key)
	if key == "" {
		s.appendRuntimeLog(format, args...)
		return
	}
	now := time.Now()
	s.runtimeLogThrottleMu.Lock()
	if s.runtimeLogThrottle == nil {
		s.runtimeLogThrottle = map[string]time.Time{}
	}
	for itemKey, loggedAt := range s.runtimeLogThrottle {
		if now.Sub(loggedAt) >= runtimeLogThrottleWindow {
			delete(s.runtimeLogThrottle, itemKey)
		}
	}
	if loggedAt, ok := s.runtimeLogThrottle[key]; ok && now.Sub(loggedAt) < runtimeLogThrottleWindow {
		s.runtimeLogThrottleMu.Unlock()
		return
	}
	s.runtimeLogThrottle[key] = now
	s.runtimeLogThrottleMu.Unlock()

	s.appendRuntimeLog(format, args...)
}

func localizeRuntimeLog(line string) string {
	replacer := strings.NewReplacer(
		"full sync start", "全量同步开始",
		"full sync done", "全量同步完成",
		"full sync failed", "全量同步失败",
		"incremental sync start", "增量同步开始",
		"incremental sync done", "增量同步完成",
		"incremental sync failed", "增量同步失败",
		"auto incremental failed", "自动增量失败",
		"auto incremental done", "自动增量完成",
		"asset download start", "附属文件下载开始",
		"asset download done", "附属文件下载完成",
		"asset download failed", "附属文件下载失败",
		"scheduled done", "定时任务完成",
		"scheduled failed", "定时任务失败",
		"stop requested", "已请求停止",
		"proxy started", "代理已启动",
		"proxy stopped", "代理已停止",
		"proxy reloaded", "代理已重载",
		"proxy restarting", "代理重启中",
		"proxy closed", "代理已关闭",
		"proxy exited", "代理退出",
		"listen failed", "监听失败",
		"request rejected", "请求已拒绝",
		"proxy disabled", "代理未启用",
		"invalid upstream url", "上游地址无效",
		"playback failed", "播放失败",
		"redirect resolve failed", "直链解析失败",
		"lookup failed", "查询失败",
		"verify failed", "验证失败",
		"callback parse failed", "回调解析失败",
		"poll started", "轮询已启动",
		"poll stopped", "轮询已停止",
		"poll init failed", "轮询初始化失败",
		"poll failed", "轮询失败",
		"task dropped", "任务已丢弃",
		"task failed", "任务失败",
		"task done", "任务完成",
		"init failed", "初始化失败",
		"background init failed", "后台初始化失败",
		"queue failed", "入队失败",
		"queued", "已入队",
		"] ok ", "] 成功 ",
		"] failed ", "] 失败 ",
		"] done ", "] 完成 ",
		"] start ", "] 开始 ",
		" ok ", " 成功 ",
		" failed ", " 失败 ",
		" done ", " 完成 ",
		" start ", " 开始 ",
		" request ", " 请求 ",
		" error ", " 错误 ",
		"reason=", "原因=",
		"source=", "来源=",
		"target=", "目标=",
		"targetID=", "目标ID=",
		"path=", "路径=",
		"file=", "文件=",
		"mode=", "模式=",
		"status=", "状态=",
		"type=", "类型=",
		"channel=", "通道=",
		"sender=", "发送人=",
		"account=", "账号=",
		"device=", "设备=",
		"items=", "项目=",
		"count=", "数量=",
		"total=", "总数=",
		"generated=", "生成=",
		"reused=", "复用=",
		"skipped=", "跳过=",
		"failed=", "失败=",
		"removed=", "删除=",
		"downloaded=", "下载=",
		"moved=", "移动=",
		"renamed=", "改名=",
		"duration=", "耗时=",
		"err=", "错误=",
		"cache=hit", "缓存=命中",
		"cache=miss", "缓存=未命中",
		"cache=error", "缓存=错误",
		"cache=group", "缓存=分组",
		"cache save failed", "缓存保存失败",
		"circuit=open", "熔断=开启",
		"fallback=", "兜底=",
		"fallback provider=", "备用AI=",
		"reason=no-item-id", "原因=未找到项目ID",
		"reason=lookup-failed", "原因=查询失败",
		"reason=strm-path-miss", "原因=STRM路径不匹配",
		"reason=strm-empty", "原因=STRM内容为空",
		"reason=not-strm", "原因=不是STRM",
		"reason=queue-timeout", "原因=队列超时",
		"reason=empty", "原因=空列表",
		"reason=source-too-large", "原因=待整理目录过大",
	)
	return strings.ReplaceAll(replacer.Replace(line), "rel_路径=", "rel_path=")
}
