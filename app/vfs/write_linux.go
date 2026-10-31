//go:build linux

package vfs

import (
	"context"
	"errors"
	"flowpan/app/core"
	"fmt"
	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"io"
	"os"
	"sync"
	"syscall"
)

func errno(err error) syscall.Errno {
	if err == nil {
		return 0
	}
	var e syscall.Errno
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, context.Canceled) {
		return syscall.EINTR
	}
	return syscall.EIO
}
func (n *cloudNode) writable() (WritableBackend, syscall.Errno) {
	w, ok := n.backend.(WritableBackend)
	if !ok || !w.Writable() {
		return nil, syscall.EROFS
	}
	return w, 0
}
func (n *cloudNode) attributes(e core.CloudIndexEntry, out *fuse.Attr) {
	fillAttr(e, out)
	if _, err := n.writable(); err == 0 {
		out.Mode |= 0220
	}
}
func (n *cloudNode) child(ctx context.Context, e core.CloudIndexEntry, out *fuse.EntryOut) *fs.Inode {
	n.attributes(e, &out.Attr)
	return n.NewInode(ctx, &cloudNode{backend: n.backend, id: e.ID}, fs.StableAttr{Mode: mode(e) & syscall.S_IFMT, Ino: uint64(e.ID) + 2})
}
func (n *cloudNode) Mkdir(ctx context.Context, name string, m uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	w, err := n.writable()
	if err != 0 {
		return nil, err
	}
	e, x := w.MakeDir(ctx, n.id, name)
	if x != nil {
		return nil, errno(x)
	}
	return n.child(ctx, e, out), 0
}
func (n *cloudNode) Create(ctx context.Context, name string, flags, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	w, err := n.writable()
	if err != 0 {
		return nil, nil, 0, err
	}
	if store, ok := w.(interface {
		CreateStagedFile(context.Context, int64, string) (core.CloudIndexEntry, *os.File, error)
	}); ok {
		e, f, x := store.CreateStagedFile(ctx, n.id, name)
		if x != nil {
			return nil, nil, 0, errno(x)
		}
		h := &stageFile{file: f, backend: w, id: e.ID}
		return n.child(ctx, e, out), h, fuse.FOPEN_DIRECT_IO, 0
	}
	f, x := os.CreateTemp("", "flowpan-fuse-stage-*")
	if x != nil {
		return nil, nil, 0, errno(x)
	}
	e, x := w.StageFile(ctx, n.id, name)
	if x != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, nil, 0, errno(x)
	}
	h := &stageFile{file: f, backend: w, id: e.ID}
	return n.child(ctx, e, out), h, fuse.FOPEN_DIRECT_IO, 0
}
func (n *cloudNode) Unlink(ctx context.Context, name string) syscall.Errno {
	return n.remove(ctx, name, false)
}
func (n *cloudNode) Rmdir(ctx context.Context, name string) syscall.Errno {
	return n.remove(ctx, name, true)
}
func (n *cloudNode) remove(ctx context.Context, name string, dir bool) syscall.Errno {
	w, err := n.writable()
	if err != 0 {
		return err
	}
	e, ok := w.Lookup(n.id, name)
	if !ok {
		return syscall.ENOENT
	}
	return errno(w.RemoveEntry(ctx, e.ID, dir))
}
func (n *cloudNode) Rename(ctx context.Context, name string, parent fs.InodeEmbedder, next string, flags uint32) syscall.Errno {
	w, err := n.writable()
	if err != 0 {
		return err
	}
	p, ok := parent.(*cloudNode)
	if !ok || p.backend != n.backend {
		return syscall.EXDEV
	}
	if flags & ^uint32(1) != 0 {
		return syscall.EINVAL
	}
	e, ok := w.Lookup(n.id, name)
	if !ok {
		return syscall.ENOENT
	}
	return errno(w.RenameEntry(ctx, e.ID, p.id, next))
}
func (n *cloudNode) Setattr(ctx context.Context, fh fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	if h, ok := fh.(*stageFile); ok {
		return h.Setattr(ctx, in, out)
	}
	if _, err := n.writable(); err != 0 {
		return err
	}
	return syscall.EOPNOTSUPP
}
func (n *cloudNode) CopyFileRange(ctx context.Context, fh fs.FileHandle, off uint64, out *fs.Inode, fhOut fs.FileHandle, offOut, length, flags uint64) (uint32, syscall.Errno) {
	w, err := n.writable()
	if err != 0 {
		return 0, err
	}
	h, ok := fhOut.(*stageFile)
	if !ok || h.backend != w {
		return 0, syscall.ENOTSUP
	}
	e, ok := w.Get(n.id)
	if !ok {
		return 0, syscall.ENOENT
	}
	if off >= uint64(e.Size) {
		return 0, 0
	}
	if off != 0 || offOut != 0 || length < uint64(e.Size) || e.Size > int64(^uint32(0)) || flags != 0 {
		return 0, syscall.ENOTSUP
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.attempted {
		return 0, syscall.EBUSY
	}
	st, x := h.file.Stat()
	if x != nil {
		return 0, errno(x)
	}
	if st.Size() != 0 {
		return 0, syscall.ENOTSUP
	}
	x = w.CopyFile(ctx, n.id, h.id)
	if errors.Is(x, syscall.ENOTSUP) {
		return 0, syscall.ENOTSUP
	}
	h.attempted = true
	h.result = errno(x)
	if x != nil {
		return 0, h.result
	}
	h.remote = true
	return uint32(e.Size), 0
}

// A newly created file is staged locally (0600), then committed once on the
// first fsync/close. Failed/ambiguous commits are NOT automatically retried.
// Existing-file rewriting and overwrite-rename are deliberately unsupported.
type stageFile struct {
	mu                sync.Mutex
	file              *os.File
	backend           WritableBackend
	id                int64
	attempted, remote bool
	result            syscall.Errno
	released          bool
}

func (h *stageFile) Write(ctx context.Context, b []byte, off int64) (uint32, syscall.Errno) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.attempted {
		return 0, syscall.EBUSY
	}
	n, e := h.file.WriteAt(b, off)
	if st, x := h.file.Stat(); x == nil {
		h.backend.ResizeStage(h.id, st.Size())
	}
	return uint32(n), errno(e)
}
func (h *stageFile) Read(ctx context.Context, b []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var n int
	var e error
	if h.remote {
		n, e = h.backend.Read(ctx, h.id, b, off)
	} else {
		n, e = h.file.ReadAt(b, off)
	}
	if errors.Is(e, io.EOF) {
		e = nil
	}
	return fuse.ReadResultData(b[:n]), errno(e)
}
func (h *stageFile) attr(out *fuse.AttrOut) syscall.Errno {
	e, ok := h.backend.Get(h.id)
	if !ok {
		return syscall.ENOENT
	}
	fillAttr(e, &out.Attr)
	out.Mode |= 0220
	return 0
}
func (h *stageFile) Getattr(ctx context.Context, out *fuse.AttrOut) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.attr(out)
}
func (h *stageFile) Setattr(ctx context.Context, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.attempted {
		return syscall.EBUSY
	}
	if size, ok := in.GetSize(); ok {
		if err := h.file.Truncate(int64(size)); err != nil {
			return errno(err)
		}
		h.backend.ResizeStage(h.id, int64(size))
	}
	// Cosmetic Unix mode/ownership/times are not persisted by cloud storage.
	return h.attr(out)
}
func (h *stageFile) Flush(ctx context.Context) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.attempted {
		return h.result
	}
	h.attempted = true
	if e := h.file.Sync(); e != nil {
		h.result = errno(e)
	} else {
		h.result = errno(h.backend.CommitFile(ctx, h.id, h.file.Name()))
	}
	return h.result
}
func (h *stageFile) Fsync(ctx context.Context, flags uint32) syscall.Errno { return h.Flush(ctx) }
func (h *stageFile) Release(ctx context.Context) syscall.Errno {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.released {
		return 0
	}
	h.released = true
	name := h.file.Name()
	h.file.Close()
	if store, ok := h.backend.(interface{ ReleaseStagedFile(int64) }); ok {
		store.ReleaseStagedFile(h.id)
	}
	if h.attempted && h.result == 0 {
		os.Remove(name)
	} else {
		fmt.Fprintf(os.Stderr, "[fuse] uncommitted staging file retained: %s\n", name)
	}
	return 0
}
