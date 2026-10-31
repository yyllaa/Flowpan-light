//go:build linux

package vfs

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"

	"flowpan/app/core"
	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

type cloudNode struct {
	fs.Inode
	backend Backend
	id      int64
}

func mode(e core.CloudIndexEntry) uint32 {
	if e.IsDir {
		return syscall.S_IFDIR | 0555
	}
	return syscall.S_IFREG | 0444
}
func fillAttr(e core.CloudIndexEntry, out *fuse.Attr) {
	out.Ino = uint64(e.ID) + 2
	out.Mode = mode(e)
	out.Nlink = 1
	if e.UpdateTime > 0 {
		out.Mtime = uint64(e.UpdateTime)
		out.Ctime = out.Mtime
		out.Atime = out.Mtime
	}
	out.Uid = uint32(os.Getuid())
	out.Gid = uint32(os.Getgid())
	if e.Size > 0 {
		out.Size = uint64(e.Size)
	}
	out.Blksize = 4096
	out.Blocks = (out.Size + 511) / 512
}

func (n *cloudNode) Getattr(ctx context.Context, fh fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	if h, ok := fh.(*stageFile); ok {
		return h.Getattr(ctx, out)
	}
	e, ok := n.backend.Get(n.id)
	if !ok {
		return syscall.ENOENT
	}
	n.attributes(e, &out.Attr)
	return 0
}
func (n *cloudNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	e, ok := n.backend.Lookup(n.id, name)
	if !ok {
		return nil, syscall.ENOENT
	}
	n.attributes(e, &out.Attr)
	child := n.NewInode(ctx, &cloudNode{backend: n.backend, id: e.ID}, fs.StableAttr{Mode: mode(e) & syscall.S_IFMT, Ino: uint64(e.ID) + 2})
	return child, 0
}
func (n *cloudNode) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	e, ok := n.backend.Get(n.id)
	if !ok {
		return nil, syscall.ENOENT
	}
	if !e.IsDir {
		return nil, syscall.ENOTDIR
	}
	items := n.backend.List(n.id)
	out := make([]fuse.DirEntry, 0, len(items))
	for _, e := range items {
		out = append(out, fuse.DirEntry{Name: e.Name, Mode: mode(e), Ino: uint64(e.ID) + 2})
	}
	return fs.NewListDirStream(out), 0
}
func (n *cloudNode) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if flags&(syscall.O_ACCMODE|syscall.O_TRUNC|syscall.O_APPEND) != 0 {
		if w, ok := n.backend.(WritableBackend); ok && w.Writable() {
			return nil, 0, syscall.EOPNOTSUPP
		}
		return nil, 0, syscall.EROFS
	}
	e, ok := n.backend.Get(n.id)
	if !ok {
		return nil, 0, syscall.ENOENT
	}
	if e.ID < 0 {
		return nil, 0, syscall.EBUSY
	}
	if e.IsDir {
		return nil, 0, syscall.EISDIR
	}
	// No remote call at open; direct I/O avoids stale kernel pages and kernel
	// readahead. All reuse is in the bounded, version-invalidated chunk cache.
	return nil, fuse.FOPEN_DIRECT_IO, 0
}
func (n *cloudNode) Read(ctx context.Context, fh fs.FileHandle, dest []byte, offset int64) (fuse.ReadResult, syscall.Errno) {
	if h, ok := fh.(*stageFile); ok {
		return h.Read(ctx, dest, offset)
	}
	count, err := n.backend.Read(ctx, n.id, dest, offset)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, syscall.EINTR
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil, syscall.ENOENT
		}
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(dest[:count]), 0
}

func Mount(ctx context.Context, point string, backend Backend, allowOther bool) (*MountHandle, error) {
	if err := prepareMountpoint(point); err != nil {
		return nil, err
	}
	ttl := time.Second
	zero := time.Duration(0)
	root := backend.Root()
	mountOptions := []string{"ro"}
	if w, ok := backend.(WritableBackend); ok && w.Writable() {
		mountOptions = nil
	}
	server, err := fs.Mount(point, &cloudNode{backend: backend, id: root.ID}, &fs.Options{
		MountOptions: fuse.MountOptions{Options: mountOptions, AllowOther: allowOther, FsName: "Flowpan-FUSE", Name: "flowpan", DisableXAttrs: true},
		EntryTimeout: &ttl, AttrTimeout: &ttl, NegativeTimeout: &zero, RootStableAttr: &fs.StableAttr{Ino: uint64(root.ID) + 2},
	})
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		server.Wait()
		if closer, ok := backend.(interface{ CancelReads() }); ok {
			closer.CancelReads()
		}
		close(done)
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = server.Unmount()
		case <-done:
		}
	}()
	return &MountHandle{Unmount: server.Unmount, Wait: func() { <-done }}, nil
}
