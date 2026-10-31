//go:build linux

package vfs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Read mountinfo, rather than guessing from a directory name or an EEXIST.
func flowpanMountAt(table, point string) (mounted, own bool) {
	decode := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for _, line := range strings.Split(table, "\n") {
		parts := strings.SplitN(line, " - ", 2)
		if len(parts) != 2 {
			continue
		}
		left, right := strings.Fields(parts[0]), strings.Fields(parts[1])
		if len(left) < 5 || len(right) < 2 || filepath.Clean(decode.Replace(left[4])) != point {
			continue
		}
		if mounted { // stacked mounts are ambiguous; never clean them automatically
			return true, false
		}
		mounted, own = true, right[0] == "fuse.flowpan" && right[1] == "Flowpan-FUSE"
	}
	return
}

func recoverDisconnectedMount(point string, cause error, table string, unmount func(string) error) error {
	mounted, own := flowpanMountAt(table, point)
	if !errors.Is(cause, syscall.ENOTCONN) || !mounted || !own {
		return fmt.Errorf("FUSE 挂载路径异常，原路径保持不变 %s: %w", point, cause)
	}
	// No lazy/force unmount and absolutely no Remove/RemoveAll on the mountpoint.
	if err := unmount(point); err != nil {
		return fmt.Errorf("FUSE 失效挂载卸载失败 %s: %w", point, err)
	}
	return nil
}

func prepareMountpoint(point string) error {
	point = filepath.Clean(point)
	if !filepath.IsAbs(point) {
		return fmt.Errorf("FUSE 需要绝对挂载路径: %s", point)
	}
	table, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	st, err := os.Lstat(point)
	if errors.Is(err, syscall.ENOTCONN) {
		if err := recoverDisconnectedMount(point, err, string(table), func(p string) error { return syscall.Unmount(p, 0) }); err != nil {
			return err
		}
		st, err = os.Lstat(point)
	} else if mounted, _ := flowpanMountAt(string(table), point); mounted {
		return fmt.Errorf("FUSE 挂载路径已被占用，请先卸载原挂载: %s", point)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("FUSE 挂载路径检查失败 %s: %w", point, err)
	}
	if err == nil && !st.IsDir() {
		return fmt.Errorf("FUSE 挂载路径不是普通目录，原文件保持不变: %s", point)
	}
	if err := os.MkdirAll(point, 0755); err != nil {
		return fmt.Errorf("FUSE 创建挂载目录失败 %s: %w", point, err)
	}
	entries, err := os.ReadDir(point)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("mountpoint must be empty: %s", point)
	}
	return nil
}
