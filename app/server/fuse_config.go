package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"flowpan/app/service"
	"flowpan/app/vfs"
)

func (s *server) fuseConfigFile() string {
	if filename := os.Getenv("FLOWPAN_FUSE_CONFIG"); filename != "" {
		return filename
	}
	if s.paths.ConfigDir == "" {
		return ""
	}
	return filepath.Join(s.paths.ConfigDir, "fuse.json")
}

func (s *server) loadFuseSettings() (service.FuseConfig, error) {
	cfg, err := service.LoadFuseConfig(s.fuseConfigFile())
	if errors.Is(err, os.ErrNotExist) {
		return service.FuseConfig{PanPath: "/", Mountpoint: "/mnt/cloud", ChunkBytes: 1 << 20, CacheBytes: vfs.MemoryCacheLimit, DiskCacheBytes: vfs.DefaultDiskCacheBytes}, nil
	}
	if service.FuseContainerRuntime() {
		cfg.Mountpoint = service.FuseMountpoint
	}
	cfg.PollSeconds = 0
	if cfg.DiskCacheBytes == 0 {
		cfg.DiskCacheBytes = vfs.DefaultDiskCacheBytes
	}
	return cfg, err
}

func (s *server) fuseSettingsResponse(cfg service.FuseConfig) any {
	s.fuseMu.Lock()
	defer s.fuseMu.Unlock()
	restart := cfg.Enabled
	if s.fuseActive != nil {
		restart = cfg != *s.fuseActive
	}
	return map[string]any{
		"mountpoint_fixed": service.FuseContainerRuntime(),
		"config":           cfg, "config_path": s.fuseConfigFile(),
		"platform": runtime.GOOS, "supported": runtime.GOOS == "linux",
		"mounted": s.fuseActive != nil, "active_config": s.fuseActive,
		"restart_required": false, "apply_required": restart, "error": s.fuseError,
		"cache_path": filepath.Join(s.paths.ConfigDir, "fuse", "content-cache"),
	}
}

// GET is local-only. POST explicitly saves and applies the mount configuration;
// changed mount settings replace only FUSE, never the web/STRM service.
func (s *server) handleFuseConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, "GET", "POST")
		return
	}
	if r.Method == http.MethodGet {
		cfg, err := s.loadFuseSettings()
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, s.fuseSettingsResponse(cfg))
		return
	}
	var cfg service.FuseConfig
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil {
		writeAPIBadRequest(w, "挂载配置格式错误")
		return
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		writeAPIBadRequest(w, "挂载配置包含额外内容")
		return
	}
	cfg, err := service.ValidateFuseConfig(cfg)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	if !s.beginStrmTask(strmTask115Incremental) {
		writeAPIBadRequest(w, "同步正在运行，请稍后应用配置")
		return
	}
	defer s.endStrmTask(strmTask115Incremental)
	if !s.fuseControlMu.TryLock() {
		writeAPIBadRequest(w, "FUSE 操作正在运行，请稍后应用配置")
		return
	}
	defer s.fuseControlMu.Unlock()
	if err := s.applyFuseConfig(cfg, func(next service.FuseConfig) error {
		_, err := s.mountFuseConfig(next, false)
		return err
	}); err != nil {
		s.appendRuntimeLog("[fuse] 配置应用失败: %v", err)
		writeAPIBadRequestErr(w, err)
		return
	}
	message := "挂载配置已保存并立即生效"
	if runtime.GOOS != "linux" {
		message = "挂载配置已保存，当前平台不运行 FUSE 挂载"
	}
	writeAPIOK(w, s.fuseSettingsResponse(cfg), message)
}

func saveFuseSettings(filename string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(filename), ".fuse-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filename)
}
