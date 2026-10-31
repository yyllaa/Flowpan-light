//go:build linux

package vfs

import "golang.org/x/sys/unix"

func cacheDiskHasSpace(dir string, needed uint64) bool {
	var stat unix.Statfs_t
	return unix.Statfs(dir, &stat) == nil && stat.Bavail*uint64(stat.Bsize) >= needed
}
