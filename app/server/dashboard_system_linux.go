//go:build linux

package server

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func collectDashboardSystem(storagePath string) dashboardSystemStats {
	stats := dashboardSystemStats{}
	if cpu, err := linuxCPUPercent(); err == nil {
		stats.CPU.Percent = cpu
	} else {
		stats.Error = err.Error()
	}
	if memory, err := linuxMemoryStats(); err == nil {
		stats.Memory = memory
	} else if stats.Error == "" {
		stats.Error = err.Error()
	}
	if storage, err := linuxStorageStats(storagePath); err == nil {
		stats.Storage = storage
	} else if stats.Error == "" {
		stats.Error = err.Error()
	}
	if network, err := linuxNetworkStats(); err == nil {
		stats.Network = network
	} else if stats.Error == "" {
		stats.Error = err.Error()
	}
	return stats
}

func linuxCPUPercent() (float64, error) {
	first, err := readLinuxCPUSample()
	if err != nil {
		return 0, err
	}
	time.Sleep(120 * time.Millisecond)
	second, err := readLinuxCPUSample()
	if err != nil {
		return 0, err
	}
	totalDelta := float64(second.total - first.total)
	if totalDelta <= 0 {
		return 0, nil
	}
	idleDelta := float64(second.idle - first.idle)
	return (totalDelta - idleDelta) * 100 / totalDelta, nil
}

type linuxCPUSample struct {
	idle  uint64
	total uint64
}

func readLinuxCPUSample() (linuxCPUSample, error) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return linuxCPUSample{}, err
	}
	fields := strings.Fields(strings.SplitN(string(raw), "\n", 2)[0])
	var sample linuxCPUSample
	for index, value := range fields[1:] {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			return linuxCPUSample{}, err
		}
		sample.total += n
		if index == 3 || index == 4 {
			sample.idle += n
		}
	}
	return sample, nil
}

func linuxMemoryStats() (dashboardStorageStats, error) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return dashboardStorageStats{}, err
	}
	values := map[string]uint64{}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err == nil {
			values[key] = value * 1024
		}
	}
	total := values["MemTotal"]
	available := values["MemAvailable"]
	return dashboardStorageStat(total-available, total), nil
}

func linuxStorageStats(storagePath string) (dashboardStorageStats, error) {
	if strings.TrimSpace(storagePath) == "" {
		storagePath = "."
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(storagePath, &stat); err != nil {
		return dashboardStorageStats{}, err
	}
	total := stat.Blocks * uint64(stat.Bsize)
	free := stat.Bavail * uint64(stat.Bsize)
	return dashboardStorageStat(total-free, total), nil
}

func linuxNetworkStats() (dashboardNetworkStats, error) {
	raw, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return dashboardNetworkStats{}, err
	}
	var rx, tx uint64
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.Contains(line, ":") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		name := strings.TrimSpace(parts[0])
		if name == "lo" {
			continue
		}
		fields := strings.Fields(parts[1])
		if len(fields) < 16 {
			continue
		}
		inBytes, _ := strconv.ParseUint(fields[0], 10, 64)
		outBytes, _ := strconv.ParseUint(fields[8], 10, 64)
		rx += inBytes
		tx += outBytes
	}
	return dashboardNetworkStats{
		ReceiveBytes:  rx,
		TransmitBytes: tx,
		Receive:       formatDashboardBytes(rx),
		Transmit:      formatDashboardBytes(tx),
	}, nil
}
