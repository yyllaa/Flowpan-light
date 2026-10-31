package server

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"flowpan/app/service"
)

const (
	main115PlaybackKeepaliveInterval = 90 * time.Second
	main115PlaybackWarmTimeout       = 12 * time.Second
	main115PlaybackColdThreshold     = 2 * time.Second
)

func (s *server) startStartupSelfCheck(addr string) {
	go func() {
		start := time.Now()
		s.appendRuntimeLog("[system][selfcheck] 启动自检开始 addr=%s", addr)
		s.appendRuntimeLog("[system][selfcheck] 路径 root=%s config=%s logs=%s media=%s", s.paths.Root, s.paths.ConfigDir, s.paths.LogsDir, s.paths.MediaDir)

		s.logPathSelfCheck("程序目录", s.paths.Root, false)
		s.logPathSelfCheck("配置映射", s.paths.ConfigDir, true)
		s.logPathSelfCheck("日志映射", s.paths.LogsDir, true)
		s.logPathSelfCheck("媒体映射", s.paths.MediaDir, true)

		s.logAccountSelfCheck()
		s.logPluginRegistrySelfCheck()
		s.logNetworkSelfCheck()
		s.appendRuntimeLog("[system][selfcheck] 启动自检完成 duration=%s", time.Since(start).Round(time.Millisecond))
	}()
}

func (s *server) logPluginRegistrySelfCheck() {
	flowpan, err := s.flowpanService()
	if err != nil {
		s.appendRuntimeLog("[system][selfcheck] plugins status=skipped err=%v", err)
		return
	}
	registry := flowpan.PluginRegistry()
	health := service.ValidatePluginRegistry(registry)
	s.appendPluginRegistryHTTPHealth(&health, registry)
	status := "ok"
	if !health.OK {
		status = "failed"
	}
	s.appendRuntimeLog("[system][selfcheck] plugins status=%s version=%s checks=%d passed=%d warnings=%d failed=%d", status, health.Version, health.Summary.Total, health.Summary.Passed, health.Summary.Warnings, health.Summary.Failed)
}

func (s *server) startMain115PlaybackKeepalive() {
	go func() {
		ticker := time.NewTicker(main115PlaybackKeepaliveInterval)
		defer ticker.Stop()
		for range ticker.C {
			flowpan, err := s.flowpanService()
			if err != nil {
				s.appendRuntimeLogThrottled("main115-keepalive-service", "[115][direct] connection keepalive skipped err=%v", err)
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), main115PlaybackWarmTimeout)
			duration, configured, warmErr := flowpan.WarmMain115PlaybackConnection(ctx)
			cancel()
			if !configured {
				continue
			}
			if warmErr != nil {
				s.appendRuntimeLogThrottled("main115-keepalive-error", "[115][direct] connection keepalive failed duration=%s err=%v", duration.Round(time.Millisecond), warmErr)
				continue
			}
			if duration >= main115PlaybackColdThreshold {
				s.appendRuntimeLog("[115][direct] connection keepalive recovered duration=%s", duration.Round(time.Millisecond))
			}
		}
	}()
}

func (s *server) logPathSelfCheck(name string, dir string, requireWrite bool) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		s.appendRuntimeLog("[system][selfcheck] 映射 %s 状态=异常 原因=路径为空", name)
		return
	}
	info, err := os.Stat(dir)
	if err != nil {
		s.appendRuntimeLog("[system][selfcheck] 映射 %s path=%s 状态=异常 原因=%v", name, dir, err)
		return
	}
	if !info.IsDir() {
		s.appendRuntimeLog("[system][selfcheck] 映射 %s path=%s 状态=异常 原因=不是目录", name, dir)
		return
	}
	if !requireWrite {
		s.appendRuntimeLog("[system][selfcheck] 映射 %s path=%s 状态=可读", name, dir)
		return
	}

	testFile, err := os.CreateTemp(dir, ".flowpan-write-test-*")
	if err != nil {
		s.appendRuntimeLog("[system][selfcheck] 映射 %s path=%s 状态=只读或不可写 原因=%v", name, dir, err)
		return
	}
	testPath := testFile.Name()
	_, writeErr := testFile.WriteString("ok")
	closeErr := testFile.Close()
	removeErr := os.Remove(testPath)
	if writeErr != nil {
		s.appendRuntimeLog("[system][selfcheck] 映射 %s path=%s 状态=不可写 原因=%v", name, dir, writeErr)
		return
	}
	if closeErr != nil {
		s.appendRuntimeLog("[system][selfcheck] 映射 %s path=%s 状态=写入关闭异常 原因=%v", name, dir, closeErr)
		return
	}
	if removeErr != nil {
		s.appendRuntimeLog("[system][selfcheck] 映射 %s path=%s 状态=可写但清理测试文件失败 file=%s 原因=%v", name, dir, filepath.Base(testPath), removeErr)
		return
	}
	s.appendRuntimeLog("[system][selfcheck] 映射 %s path=%s 状态=可读写", name, dir)
}

func (s *server) logAccountSelfCheck() {
	flowpan, err := s.flowpanService()
	if err != nil {
		s.appendRuntimeLog("[system][selfcheck] 账号 状态=跳过 原因=%v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, item := range flowpan.StartupAccountSelfCheck(ctx) {
		detail := accountSelfCheckDetail(item.UserID, item.Account)
		if item.Error != "" {
			s.appendRuntimeLog("[system][selfcheck] 账号 %s 状态=%s verified=%t %s 原因=%s", item.Name, item.Status, item.Verified, detail, item.Error)
			continue
		}
		s.appendRuntimeLog("[system][selfcheck] 账号 %s 状态=%s verified=%t %s", item.Name, item.Status, item.Verified, detail)
	}
}

func accountSelfCheckDetail(userID int64, account string) string {
	if userID != 0 {
		return "user_id=" + strconv.FormatInt(userID, 10)
	}
	account = strings.TrimSpace(account)
	if account != "" {
		return "account=" + account
	}
	return "账号=-"
}

func (s *server) logNetworkSelfCheck() {
	flowpan, err := s.flowpanService()
	if err != nil {
		s.appendRuntimeLog("[system][selfcheck] 网络 状态=跳过 原因=%v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	summary := flowpan.ProbeNetworkEnvironment(ctx)
	for _, item := range summary.Results {
		status := "失败"
		if item.Reachable {
			status = "可达"
		}
		proxy := "直连"
		if strings.TrimSpace(item.Proxy) != "" {
			proxy = "代理"
		}
		message := strings.TrimSpace(item.Message)
		if message == "" {
			message = "-"
		}
		s.appendRuntimeLog("[system][selfcheck] 网络 %s 状态=%s code=%d latency=%dms mode=%s msg=%s", item.Name, status, item.StatusCode, item.LatencyMS, proxy, message)
	}
	s.appendRuntimeLog("[system][selfcheck] 网络自检完成 duration=%dms", summary.DurationMS)
}
