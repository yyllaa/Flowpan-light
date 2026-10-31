package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"

	"flowpan/app/service"
)

// Caller holds the shared task gate and fuseControlMu. start is the same
// production mount path on success and recovery; tests can use local mounts.
func (s *server) applyFuseConfig(cfg service.FuseConfig, start func(service.FuseConfig) error) error {
	filename := s.fuseConfigFile()
	original, err := os.ReadFile(filename)
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	s.fuseMu.Lock()
	v := s.fuseVolume
	var previous *service.FuseConfig
	if s.fuseActive != nil {
		copy := *s.fuseActive
		previous = &copy
	}
	s.fuseMu.Unlock()
	if runtime.GOOS != "linux" || (previous != nil && *previous == cfg) || (previous == nil && !cfg.Enabled) {
		if err := saveFuseSettings(filename, append(data, '\n')); err != nil {
			return err
		}
		s.fuseMu.Lock()
		s.fuseError = ""
		s.fuseMu.Unlock()
		return nil
	}
	if previous != nil && s.fuseStop == nil {
		return errors.New("FUSE 挂载状态不完整，请先检查挂载进程")
	}
	if v != nil {
		thaw, err := v.PrepareRemount()
		if err != nil {
			return err
		}
		defer thaw()
	}
	if err := saveFuseSettings(filename, append(data, '\n')); err != nil {
		return err
	}
	restoreConfig := func() error {
		if existed {
			return saveFuseSettings(filename, original)
		}
		err := os.Remove(filename)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if previous == nil {
		s.fuseStop = nil // A naturally exited mount has no live stop target.
	}
	if s.fuseStop != nil {
		if err := s.fuseStop(); err != nil {
			return errors.Join(fmt.Errorf("FUSE 原挂载正在使用或卸载失败，原挂载已保留: %w", err), restoreConfig())
		}
		s.fuseStop = nil
	}
	if !cfg.Enabled {
		s.fuseMu.Lock()
		s.fuseError = ""
		s.fuseMu.Unlock()
		return nil
	}
	if err := start(cfg); err != nil {
		configErr := restoreConfig()
		var recoveryErr error
		if previous != nil {
			recoveryErr = start(*previous)
		}
		message := "FUSE 新配置应用失败"
		if previous != nil && recoveryErr == nil {
			message += "，旧挂载已恢复"
		}
		if recoveryErr != nil {
			message += "，旧挂载恢复失败"
		}
		result := errors.Join(fmt.Errorf("%s: %w", message, err), configErr, recoveryErr)
		s.fuseMu.Lock()
		s.fuseError = result.Error()
		s.fuseMu.Unlock()
		return result
	}
	return nil
}
