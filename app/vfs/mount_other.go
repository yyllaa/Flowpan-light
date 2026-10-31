//go:build !linux

package vfs

import (
	"context"
	"errors"
)

func Mount(ctx context.Context, point string, backend Backend, allowOther bool) (*MountHandle, error) {
	return nil, errors.New("FUSE 首版挂载运行在 Linux，请在 Linux 或 WSL2 中运行")
}
