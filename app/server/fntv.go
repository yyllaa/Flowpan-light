package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"flowpan/app/core"
	"flowpan/app/fntv"
	"flowpan/app/service"
)

type fntvRuntime struct {
	applyMu sync.Mutex
	mu      sync.Mutex
	server  *http.Server
	proxy   *fntv.Proxy
	port    int
}

func (s *server) handleFNTVConfig(w http.ResponseWriter, r *http.Request) {
	handleFlowpanConfigWithAfter[service.FNTVConfigPayload](s, w, r,
		func(f *service.Flowpan) any { return s.fntvConfigData(f) },
		func(f *service.Flowpan, payload service.FNTVConfigPayload) (any, error) {
			s.fntv.applyMu.Lock()
			defer s.fntv.applyMu.Unlock()
			before := f.FNTVConfig()
			if err := f.SaveFNTVConfig(payload); err != nil {
				return nil, err
			}
			if err := s.syncFNTVProxy(); err != nil {
				if rollbackErr := f.SaveFNTVConfig(before); rollbackErr != nil {
					return nil, fmt.Errorf("飞牛代理应用失败且配置恢复失败，请检查服务日志")
				}
				return nil, fmt.Errorf("飞牛代理应用失败，已恢复原配置：%w", err)
			}
			return s.fntvConfigData(f), nil
		}, nil, "飞牛影视代理配置已应用")
}

func (s *server) fntvConfigData(f *service.Flowpan) any {
	s.fntv.mu.Lock()
	running, port := s.fntv.server != nil, s.fntv.port
	s.fntv.mu.Unlock()
	return struct {
		service.FNTVConfigPayload
		Running    bool `json:"running"`
		ListenPort int  `json:"listen_port"`
	}{f.FNTVConfig(), running, port}
}

func (s *server) syncFNTVProxy() error {
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		return err
	}
	s.fntv.mu.Lock()
	defer s.fntv.mu.Unlock()
	if !cfg.FNTVEnabled {
		s.stopFNTVProxyLocked()
		return nil
	}
	port := cfg.FNTVPort
	if port == 0 {
		port = service.FNTVProxyPort
	}
	proxy, err := fntv.NewProxy(fntv.Config{TargetURL: cfg.FNTVTargetURL, Logf: s.appendRuntimeLog},
		func(ctx context.Context, pickcode, ua string) (string, error) {
			f, err := s.flowpanService()
			if err != nil {
				return "", err
			}
			playback, err := f.PlaybackRedirectURL(ctx, pickcode, ua, "fntv")
			return playback.URL, err
		}, func() string {
			f, err := s.flowpanService()
			if err != nil {
				return ""
			}
			return f.PlaybackDirectURLCacheScope("", false)
		})
	if err != nil {
		return err
	}
	if s.fntv.server != nil && s.fntv.port == port {
		// Swap handlers under the same lock used by requests; no listener interruption.
		old := s.fntv.proxy
		s.fntv.proxy = proxy
		old.Close()
		s.appendRuntimeLog("[fntv] 代理配置已应用 port=%d", port)
		return nil
	}
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		proxy.Close()
		return fmt.Errorf("飞牛代理端口 %d 监听失败", port)
	}
	s.stopFNTVProxyLocked()
	s.fntv.proxy, s.fntv.port = proxy, port
	srv := &http.Server{ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.fntv.mu.Lock()
		handler := s.fntv.proxy
		s.fntv.mu.Unlock()
		if handler == nil {
			http.Error(w, "飞牛代理已关闭", http.StatusServiceUnavailable)
			return
		}
		handler.ServeHTTP(w, r)
	})}
	s.fntv.server = srv
	go func() { _ = srv.Serve(listener) }()
	s.appendRuntimeLog("[fntv] 代理已启动 port=%d", port)
	return nil
}

func (s *server) stopFNTVProxyLocked() {
	if s.fntv.server != nil {
		_ = s.fntv.server.Close()
	}
	if s.fntv.proxy != nil {
		s.fntv.proxy.Close()
	}
	s.fntv.server, s.fntv.proxy, s.fntv.port = nil, nil, 0
}
