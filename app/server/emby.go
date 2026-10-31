package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/emby"
	"flowpan/app/service"
)

func (s *server) handleEmbyConfig(w http.ResponseWriter, r *http.Request) {
	handleFlowpanConfigWithAfter[service.EmbyConfigPayload](s, w, r,
		func(flowpan *service.Flowpan) any { return flowpan.EmbyConfig(baseURL(r)) },
		func(flowpan *service.Flowpan, payload service.EmbyConfigPayload) (any, error) {
			if err := flowpan.SaveEmbyConfig(payload); err != nil {
				return nil, err
			}
			return flowpan.EmbyConfig(baseURL(r)), nil
		},
		func(flowpan *service.Flowpan, result any) (any, error) {
			if err := s.syncEmbyProxy(); err != nil {
				return nil, err
			}
			s.clearDashboardEmbyCache()
			return flowpan.EmbyConfig(baseURL(r)), nil
		},
		"Emby 代理配置保存成功",
	)
}

func (s *server) handleEmbyUsers(w http.ResponseWriter, r *http.Request) {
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
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	users, err := flowpan.ListEmbyUsers(ctx)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, users)
}

func (s *server) syncEmbyProxy() error {
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		return err
	}
	s.embyProxyMu.Lock()
	defer s.embyProxyMu.Unlock()
	if !embyProxyShouldRun(cfg) {
		if s.stopEmbyProxyLocked() {
			s.appendRuntimeLog("[emby] proxy stopped")
		}
		return nil
	}
	port := cfg.EmbyPort
	if port <= 0 {
		port = core.EmbyProxyPort
	}
	if s.embyProxy != nil && s.embyProxyPort == port {
		if s.embyProxyHandler != nil {
			s.embyProxyHandler.ResetRuntime()
		}
		s.appendRuntimeLog("[emby] proxy reloaded port=%d mode=%s", port, cfg.EmbyPlaybackMode)
		return nil
	}
	if s.stopEmbyProxyLocked() {
		s.appendRuntimeLog("[emby] proxy restarting")
	}
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		s.appendRuntimeLog("[emby] listen failed port=%d err=%v", port, err)
		return err
	}
	proxyHandler := emby.NewProxy(s.home, s.baseURL, s.appendRuntimeLog)
	proxyServer := &http.Server{
		Handler: proxyHandler,
	}
	s.embyProxy = proxyServer
	s.embyProxyHandler = proxyHandler
	s.embyProxyClose = listener.Close
	s.embyProxyPort = port
	s.appendRuntimeLog("[emby] proxy started port=%d mode=%s", port, cfg.EmbyPlaybackMode)
	go func() {
		if err := proxyServer.Serve(listener); err != nil && err != http.ErrServerClosed {
			if strings.Contains(err.Error(), "use of closed network connection") {
				s.appendRuntimeLog("[emby] proxy closed")
				return
			}
			s.appendRuntimeLog("[emby] proxy exited err=%v", err)
			fmt.Fprintf(os.Stderr, "emby proxy exited: %v\n", err)
		}
	}()
	return nil
}

func (s *server) resetEmbyProxyRuntime() {
	s.embyProxyMu.Lock()
	defer s.embyProxyMu.Unlock()
	if s.embyProxyHandler != nil {
		s.embyProxyHandler.ResetRuntime()
	}
}

func embyProxyShouldRun(cfg core.Config) bool {
	return cfg.EmbyEnabled && strings.TrimSpace(cfg.EmbyTargetURL) != ""
}

func (s *server) stopEmbyProxyLocked() bool {
	stopped := s.embyProxy != nil || s.embyProxyClose != nil || s.embyProxyHandler != nil
	if s.embyProxyClose != nil {
		_ = s.embyProxyClose()
		s.embyProxyClose = nil
	}
	if s.embyProxy != nil {
		_ = s.embyProxy.Close()
		s.embyProxy = nil
	}
	s.embyProxyHandler = nil
	s.embyProxyPort = 0
	return stopped
}
