//go:build !linux && !windows

package vfs

// Content reads still work where no disk-space probe has been implemented.
func cacheDiskHasSpace(string, uint64) bool { return false }
