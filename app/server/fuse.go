package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"flowpan/app/service"
	"flowpan/app/vfs"
)

// Opt-in via enabled config. Mounting within serve shares its client, scan flights, event
// page cache, redirect cache and existing web API throttle with STRM.
func (s *server) startFuse() (func(), error) { return s.startFuseMode(false) }

func (s *server) startFuseMode(full bool) (func(), error) {
	filename := s.fuseConfigFile()
	if filename == "" {
		return func() {}, nil
	}
	cfg, err := service.LoadFuseConfig(filename)
	if errors.Is(err, os.ErrNotExist) && os.Getenv("FLOWPAN_FUSE_CONFIG") == "" {
		return func() {}, nil
	}
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return func() {}, nil
	}
	if runtime.GOOS != "linux" {
		return nil, fmt.Errorf("当前平台 %s；实际挂载请在 Linux 或 WSL2 中运行服务", runtime.GOOS)
	}
	return s.mountFuseConfig(cfg, full)
}

func (s *server) mountFuseConfig(cfg service.FuseConfig, full bool) (func(), error) {
	f, err := s.flowpanService()
	if err != nil {
		return nil, err
	}
	v, err := f.NewFuseVolume(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	initCtx, initCancel := context.WithTimeout(ctx, 10*time.Minute)
	if full {
		err = v.InitializeFull(initCtx)
	} else {
		err = v.Initialize(initCtx)
	}
	initCancel()
	if err != nil {
		v.CancelReads()
		cancel()
		return nil, err
	}
	mount, err := vfs.Mount(ctx, cfg.Mountpoint, v, cfg.AllowOther)
	if err != nil {
		cancel()
		v.CancelReads()
		return nil, err
	}
	unfollow := f.FollowFuseVolume(v)
	s.fuseMu.Lock()
	s.fuseActive = &cfg
	s.fuseVolume = v
	s.fuseError = ""
	s.fuseMu.Unlock()
	go func() {
		mount.Wait()
		unfollow()
		cancel()
		s.fuseMu.Lock()
		if s.fuseVolume == v {
			s.fuseActive = nil
			s.fuseVolume = nil
		}
		s.fuseMu.Unlock()
	}()
	s.appendRuntimeLog("[fuse] 已挂载 pan=%s mount=%s", cfg.PanPath, cfg.Mountpoint)
	stop := func() error {
		// Unmount first: a busy mount must keep its live reader and context.
		if err := mount.Unmount(); err != nil {
			return err
		}
		cancel()
		mount.Wait()
		unfollow()
		s.fuseMu.Lock()
		if s.fuseVolume == v {
			s.fuseActive = nil
			s.fuseVolume = nil
		}
		s.fuseMu.Unlock()
		return nil
	}
	s.fuseStop = stop
	return func() { _ = stop() }, nil
}

func (s *server) stopFuseRuntime() {
	s.fuseControlMu.Lock()
	defer s.fuseControlMu.Unlock()
	if s.fuseStop != nil {
		if err := s.fuseStop(); err != nil {
			s.appendRuntimeLog("[fuse] 卸载失败: %v", err)
		}
		s.fuseStop = nil
	}
}

// Return through Serve's defers for environment and UI-configured mounts.
func serveFuseAware(server *http.Server) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdownCtx)
		case <-done:
		}
	}()
	err := server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
