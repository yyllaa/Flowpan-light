//go:build windows

package server

import (
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	iphlpapi                 = syscall.NewLazyDLL("iphlpapi.dll")
	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetIfTable           = iphlpapi.NewProc("GetIfTable")
)

func collectDashboardSystem(storagePath string) dashboardSystemStats {
	stats := dashboardSystemStats{}
	if cpu, err := windowsCPUPercent(); err == nil {
		stats.CPU.Percent = cpu
	} else {
		stats.Error = err.Error()
	}
	if memory, err := windowsMemoryStats(); err == nil {
		stats.Memory = memory
	} else if stats.Error == "" {
		stats.Error = err.Error()
	}
	if storage, err := windowsStorageStats(storagePath); err == nil {
		stats.Storage = storage
	} else if stats.Error == "" {
		stats.Error = err.Error()
	}
	if network, err := windowsNetworkStats(); err == nil {
		stats.Network = network
	} else if stats.Error == "" {
		stats.Error = err.Error()
	}
	return stats
}

func windowsCPUPercent() (float64, error) {
	first, err := windowsCPUSample()
	if err != nil {
		return 0, err
	}
	time.Sleep(120 * time.Millisecond)
	second, err := windowsCPUSample()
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

type windowsCPUTime struct {
	idle  uint64
	total uint64
}

func windowsCPUSample() (windowsCPUTime, error) {
	var idle, kernel, user syscall.Filetime
	r1, _, err := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if r1 == 0 {
		return windowsCPUTime{}, err
	}
	idleTicks := filetimeUint64(idle)
	kernelTicks := filetimeUint64(kernel)
	userTicks := filetimeUint64(user)
	return windowsCPUTime{idle: idleTicks, total: kernelTicks + userTicks}, nil
}

func filetimeUint64(value syscall.Filetime) uint64 {
	return uint64(value.HighDateTime)<<32 | uint64(value.LowDateTime)
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func windowsMemoryStats() (dashboardStorageStats, error) {
	status := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	r1, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status)))
	if r1 == 0 {
		return dashboardStorageStats{}, err
	}
	return dashboardStorageStat(status.TotalPhys-status.AvailPhys, status.TotalPhys), nil
}

func windowsStorageStats(storagePath string) (dashboardStorageStats, error) {
	if strings.TrimSpace(storagePath) == "" {
		storagePath = "."
	}
	abs, err := filepath.Abs(storagePath)
	if err == nil {
		storagePath = abs
	}
	root := filepath.VolumeName(storagePath)
	if root == "" {
		root = storagePath
	}
	root += `\`
	path16, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return dashboardStorageStats{}, err
	}
	var freeAvailable, total, free uint64
	r1, _, callErr := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(path16)),
		uintptr(unsafe.Pointer(&freeAvailable)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&free)),
	)
	if r1 == 0 {
		return dashboardStorageStats{}, callErr
	}
	return dashboardStorageStat(total-free, total), nil
}

const (
	maxInterfaceNameLen    = 256
	maxLenPhysAddr         = 8
	maxLenIfDescr          = 256
	ifTypeSoftwareLoopback = 24
)

type mibIfRow struct {
	Name            [maxInterfaceNameLen]uint16
	Index           uint32
	Type            uint32
	Mtu             uint32
	Speed           uint32
	PhysAddrLen     uint32
	PhysAddr        [maxLenPhysAddr]byte
	AdminStatus     uint32
	OperStatus      uint32
	LastChange      uint32
	InOctets        uint32
	InUcastPkts     uint32
	InNUcastPkts    uint32
	InDiscards      uint32
	InErrors        uint32
	InUnknownProtos uint32
	OutOctets       uint32
	OutUcastPkts    uint32
	OutNUcastPkts   uint32
	OutDiscards     uint32
	OutErrors       uint32
	OutQLen         uint32
	DescrLen        uint32
	Descr           [maxLenIfDescr]byte
}

func windowsNetworkStats() (dashboardNetworkStats, error) {
	var size uint32
	_, _, _ = procGetIfTable.Call(0, uintptr(unsafe.Pointer(&size)), 0)
	if size == 0 {
		return dashboardNetworkStats{}, syscall.EINVAL
	}
	buffer := make([]byte, size)
	r1, _, err := procGetIfTable.Call(
		uintptr(unsafe.Pointer(&buffer[0])),
		uintptr(unsafe.Pointer(&size)),
		0,
	)
	if r1 != 0 {
		return dashboardNetworkStats{}, err
	}
	count := *(*uint32)(unsafe.Pointer(&buffer[0]))
	offset := unsafe.Sizeof(count)
	rowSize := unsafe.Sizeof(mibIfRow{})
	var rx, tx uint64
	for i := uint32(0); i < count; i++ {
		rowOffset := offset + uintptr(i)*rowSize
		if rowOffset+rowSize > uintptr(len(buffer)) {
			return dashboardNetworkStats{}, syscall.EINVAL
		}
		row := (*mibIfRow)(unsafe.Add(unsafe.Pointer(&buffer[0]), rowOffset))
		if row.Type == ifTypeSoftwareLoopback {
			continue
		}
		rx += uint64(row.InOctets)
		tx += uint64(row.OutOctets)
	}
	return dashboardNetworkStats{
		ReceiveBytes:  rx,
		TransmitBytes: tx,
		Receive:       formatDashboardBytes(rx),
		Transmit:      formatDashboardBytes(tx),
	}, nil
}
