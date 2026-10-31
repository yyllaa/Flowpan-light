//go:build windows

package vfs

import "golang.org/x/sys/windows"

func cacheDiskHasSpace(dir string, needed uint64) bool {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return false
	}
	var available uint64
	return windows.GetDiskFreeSpaceEx(p, &available, nil, nil) == nil && available >= needed
}
