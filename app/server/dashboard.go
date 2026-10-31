package server

import (
	"context"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

type dashboardData struct {
	Strm     dashboardStrmStats    `json:"strm"`
	System   dashboardSystemStats  `json:"system"`
	APICalls dashboardAPICallStats `json:"api_calls"`
	Emby     dashboardEmbyStats    `json:"emby"`
	Fuse     dashboardFuseStats    `json:"fuse"`
}

type dashboardStrmStats struct {
	Path      string `json:"path"`
	Files     int    `json:"files"`
	Subtitles int    `json:"subtitles"`
	Error     string `json:"error,omitempty"`
}

type dashboardAPICallStats struct {
	Total         uint64                       `json:"total"`
	ByPath        map[string]uint64            `json:"by_path,omitempty"`
	ByAccount     map[string]uint64            `json:"by_account,omitempty"`
	ByAccountPath map[string]map[string]uint64 `json:"by_account_path,omitempty"`
}

func (s *server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	writeAPIOK(w, s.collectDashboardData(ctx, dashboardRefreshesStrm(r), dashboardRefreshesEmby(r)))
}

func (s *server) collectDashboardData(ctx context.Context, refreshStrm bool, refreshEmby bool) dashboardData {
	data := dashboardData{}
	storagePath := s.paths.Root
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		data.Strm.Error = err.Error()
	} else {
		strmRoot := dashboardStrmRoot(cfg)
		data.Strm = s.cachedDashboardStrm(strmRoot, refreshStrm)
		if strings.TrimSpace(strmRoot) != "" {
			storagePath = strmRoot
		}
	}
	data.System = collectDashboardSystem(storagePath)
	s.fillDashboardNetworkSpeed(&data.System.Network)

	data.Emby = s.cachedDashboardEmby(ctx, refreshEmby)
	data.Fuse = s.collectDashboardFuse()
	data.APICalls = collectDashboardAPICalls()
	return data
}

func (s *server) collectDashboardDataForInteraction(ctx context.Context) dashboardData {
	data := s.collectDashboardData(ctx, false, false)
	timer := time.NewTimer(time.Second)
	select {
	case <-ctx.Done():
		timer.Stop()
		return data
	case <-timer.C:
	}
	storagePath := s.paths.Root
	if path := strings.TrimSpace(data.Strm.Path); path != "" {
		storagePath = path
	}
	data.System = collectDashboardSystem(storagePath)
	s.fillDashboardNetworkSpeed(&data.System.Network)
	data.APICalls = collectDashboardAPICalls()
	return data
}

func dashboardStrmRoot(cfg core.Config) string {
	return strings.TrimSpace(cfg.StrmLocalPath)
}

func collectDashboardAPICalls() dashboardAPICallStats {
	data := dashboardAPICallStats{
		ByPath:        map[string]uint64{},
		ByAccount:     map[string]uint64{},
		ByAccountPath: map[string]map[string]uint64{},
	}
	p115Stats := p115.APIRequestStats()
	mergeDashboardAPICalls(&data, p115Stats.Total, p115Stats.ByPath, p115Stats.ByAccount, p115Stats.ByAccountPath)
	return data
}

func mergeDashboardAPICalls(target *dashboardAPICallStats, total uint64, byPath map[string]uint64, byAccount map[string]uint64, byAccountPath map[string]map[string]uint64) {
	target.Total += total
	for key, count := range byPath {
		target.ByPath[key] += count
	}
	for account, count := range byAccount {
		target.ByAccount[account] += count
	}
	for account, values := range byAccountPath {
		if target.ByAccountPath[account] == nil {
			target.ByAccountPath[account] = map[string]uint64{}
		}
		for key, count := range values {
			target.ByAccountPath[account][key] += count
		}
	}
}

func dashboardRefreshesStrm(r *http.Request) bool {
	return r.URL.Query().Get("refresh_strm") == "1"
}

func (s *server) clearDashboardStrmCache() {
	s.dashboardStrmMu.Lock()
	s.dashboardStrmPath = ""
	s.dashboardStrmCache = dashboardStrmStats{}
	s.dashboardStrmCachedAt = time.Time{}
	s.dashboardStrmMu.Unlock()
}

func (s *server) cachedDashboardStrm(root string, forceRefresh bool) dashboardStrmStats {
	root = strings.TrimSpace(root)
	if !forceRefresh {
		s.dashboardStrmMu.Lock()
		cached := s.dashboardStrmCache
		cachedAt := s.dashboardStrmCachedAt
		cachedPath := s.dashboardStrmPath
		s.dashboardStrmMu.Unlock()
		if !cachedAt.IsZero() && cachedPath == root {
			return cached
		}
	}
	return s.refreshDashboardStrm(root, forceRefresh)
}

func (s *server) refreshDashboardStrm(root string, forceRefresh bool) dashboardStrmStats {
	root = strings.TrimSpace(root)
	s.dashboardStrmRefreshMu.Lock()
	defer s.dashboardStrmRefreshMu.Unlock()

	if !forceRefresh {
		s.dashboardStrmMu.Lock()
		cached := s.dashboardStrmCache
		cachedAt := s.dashboardStrmCachedAt
		cachedPath := s.dashboardStrmPath
		s.dashboardStrmMu.Unlock()
		if !cachedAt.IsZero() && cachedPath == root {
			return cached
		}
	}

	stats := countDashboardFiles(root)
	s.dashboardStrmMu.Lock()
	s.dashboardStrmPath = root
	s.dashboardStrmCache = stats
	s.dashboardStrmCachedAt = time.Now()
	s.dashboardStrmMu.Unlock()
	return stats
}

func (s *server) fillDashboardNetworkSpeed(network *dashboardNetworkStats) {
	if network == nil {
		return
	}
	now := time.Now()
	s.dashboardNetworkMu.Lock()
	defer s.dashboardNetworkMu.Unlock()
	if !s.dashboardNetworkAt.IsZero() {
		elapsed := now.Sub(s.dashboardNetworkAt).Seconds()
		if elapsed > 0 {
			if network.ReceiveBytes >= s.dashboardNetworkLast.ReceiveBytes {
				network.ReceivePerSecond = float64(network.ReceiveBytes-s.dashboardNetworkLast.ReceiveBytes) / elapsed
			}
			if network.TransmitBytes >= s.dashboardNetworkLast.TransmitBytes {
				network.TransmitPerSecond = float64(network.TransmitBytes-s.dashboardNetworkLast.TransmitBytes) / elapsed
			}
		}
	}
	network.ReceiveSpeed = formatDashboardSpeed(network.ReceivePerSecond)
	network.TransmitSpeed = formatDashboardSpeed(network.TransmitPerSecond)
	s.dashboardNetworkLast = *network
	s.dashboardNetworkAt = now
}

func countDashboardFiles(root string) dashboardStrmStats {
	root = strings.TrimSpace(root)
	stats := dashboardStrmStats{Path: root}
	if root == "" {
		return stats
	}
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext == ".strm" {
			stats.Files++
			return nil
		}
		if dashboardSubtitleExts[ext] {
			stats.Subtitles++
		}
		return nil
	}); err != nil {
		stats.Error = err.Error()
	}
	return stats
}

var dashboardSubtitleExts = map[string]bool{
	".srt":  true,
	".ass":  true,
	".ssa":  true,
	".sub":  true,
	".idx":  true,
	".sup":  true,
	".vtt":  true,
	".lrc":  true,
	".smi":  true,
	".sami": true,
	".ttml": true,
	".dfxp": true,
	".stl":  true,
	".scc":  true,
	".mcc":  true,
	".cap":  true,
	".sbv":  true,
	".usf":  true,
	".rt":   true,
	".aqt":  true,
	".jss":  true,
	".mpl":  true,
	".mpl2": true,
	".pjs":  true,
	".psb":  true,
	".mks":  true,
}
