//go:build !linux && !windows

package server

func collectDashboardSystem(storagePath string) dashboardSystemStats {
	return dashboardSystemStats{Error: "当前平台暂不支持系统资源统计"}
}
