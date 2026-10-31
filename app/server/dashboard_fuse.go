package server

import "runtime"

type dashboardFuseStats struct {
	Enabled       bool   `json:"enabled"`
	Supported     bool   `json:"supported"`
	Mounted       bool   `json:"mounted"`
	PanPath       string `json:"pan_path"`
	Mountpoint    string `json:"mountpoint"`
	Writable      bool   `json:"writable"`
	ApplyRequired bool   `json:"apply_required"`
	Error         string `json:"error,omitempty"`
}

// Report local configuration and the live runtime only: no scans, cloud calls or mount operations.
func (s *server) collectDashboardFuse() dashboardFuseStats {
	cfg, err := s.loadFuseSettings()
	data := dashboardFuseStats{Supported: runtime.GOOS == "linux"}
	s.fuseMu.Lock()
	defer s.fuseMu.Unlock()
	data.Mounted = s.fuseActive != nil
	data.Enabled = cfg.Enabled
	data.ApplyRequired = cfg.Enabled
	data.Error = s.fuseError
	if s.fuseActive != nil {
		data.ApplyRequired = cfg != *s.fuseActive
		cfg = *s.fuseActive
	}
	data.PanPath, data.Mountpoint, data.Writable = cfg.PanPath, cfg.Mountpoint, cfg.Writable
	if err != nil {
		data.Error = err.Error()
	}
	return data
}
