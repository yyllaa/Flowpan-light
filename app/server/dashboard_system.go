package server

import "fmt"

type dashboardSystemStats struct {
	CPU     dashboardCPUStats     `json:"cpu"`
	Memory  dashboardStorageStats `json:"memory"`
	Storage dashboardStorageStats `json:"storage"`
	Network dashboardNetworkStats `json:"network"`
	Error   string                `json:"error,omitempty"`
}

type dashboardCPUStats struct {
	Percent float64 `json:"percent"`
}

type dashboardStorageStats struct {
	UsedBytes  uint64  `json:"used_bytes"`
	TotalBytes uint64  `json:"total_bytes"`
	Used       string  `json:"used"`
	Total      string  `json:"total"`
	Percent    float64 `json:"percent"`
}

type dashboardNetworkStats struct {
	ReceiveBytes      uint64  `json:"receive_bytes"`
	TransmitBytes     uint64  `json:"transmit_bytes"`
	Receive           string  `json:"receive"`
	Transmit          string  `json:"transmit"`
	ReceivePerSecond  float64 `json:"receive_per_second"`
	TransmitPerSecond float64 `json:"transmit_per_second"`
	ReceiveSpeed      string  `json:"receive_speed"`
	TransmitSpeed     string  `json:"transmit_speed"`
}

func dashboardStorageStat(used uint64, total uint64) dashboardStorageStats {
	stat := dashboardStorageStats{
		UsedBytes:  used,
		TotalBytes: total,
		Used:       formatDashboardBytes(used),
		Total:      formatDashboardBytes(total),
	}
	if total > 0 {
		stat.Percent = float64(used) * 100 / float64(total)
	}
	return stat
}

func formatDashboardBytes(value uint64) string {
	const unit = 1024
	if value < unit {
		return fmt.Sprintf("%dB", value)
	}
	size := float64(value)
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	for _, suffix := range units {
		size /= unit
		if size < unit {
			return fmt.Sprintf("%.2f%s", size, suffix)
		}
	}
	return fmt.Sprintf("%.2fEB", size/unit)
}

func formatDashboardSpeed(value float64) string {
	if value < 0 {
		value = 0
	}
	return formatDashboardBytes(uint64(value)) + "/s"
}
