package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/vfs"
)

// Bind persisted metadata to the stable account ID, not expiring login tokens.
// A legacy snapshot is migrated only when its exact current-cookie key matches;
// unknown legacy keys are never guessed, mixed between accounts, or deleted.
func fuseSnapshotPaths(base core.Paths, credential, panPath string) (core.Paths, error) {
	uid := p115.UserIDFromCookieString(credential)
	if uid <= 0 {
		return base, errors.New("FUSE account identity missing")
	}
	sum := sha256.Sum256([]byte(panPath))
	legacySum := sha256.Sum256([]byte(credential + "\x00" + panPath))
	legacy := filepath.Join(base.ConfigDir, "fuse", hex.EncodeToString(legacySum[:]))
	base.ConfigDir = filepath.Join(base.ConfigDir, "fuse", "account-"+strconv.FormatInt(uid, 10), hex.EncodeToString(sum[:]))
	base.CloudIndexFile = filepath.Join(base.ConfigDir, "fuse.db")
	if _, err := os.Stat(base.ConfigDir); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(filepath.Join(legacy, "fuse.db")); err == nil {
			if err := os.MkdirAll(filepath.Dir(base.ConfigDir), 0700); err != nil {
				return base, err
			}
			if err := os.Rename(legacy, base.ConfigDir); err != nil {
				return base, err
			}
		}
	}
	return base, os.MkdirAll(base.ConfigDir, 0700)
}

// Empty login state is not evidence of an account switch. Keep offline metadata
// visible, but prevent online work until the same stable UID is available again.
func (v *FuseVolume) accountChanged() bool {
	if v.currentCredential == nil {
		return false
	}
	old := p115.UserIDFromCookieString(v.credential)
	now := p115.UserIDFromCookieString(v.currentCredential())
	return old > 0 && now > 0 && old != now
}

func fuseRetryValue[T any](ctx context.Context, guard func() error, read func() (T, error)) (out T, err error) {
	err = vfs.RetryNetwork(ctx, func() error {
		if guard != nil {
			if err := guard(); err != nil {
				return err
			}
		}
		var e error
		out, e = read()
		return e
	})
	return
}

type fuseRetrySource struct {
	fuseMetadataSource
	guard func() error
}

func (s fuseRetrySource) Resolve(ctx context.Context, p string) (p115.Entry, error) {
	return fuseRetryValue(ctx, s.guard, func() (p115.Entry, error) { return s.fuseMetadataSource.Resolve(ctx, p) })
}
func (s fuseRetrySource) List(ctx context.Context, id int64) ([]p115.Entry, error) {
	return fuseRetryValue(ctx, s.guard, func() ([]p115.Entry, error) { return s.fuseMetadataSource.List(ctx, id) })
}
func (s fuseRetrySource) Tree(ctx context.Context, root p115.Entry) (dirs, files []p115.Entry, err error) {
	err = vfs.RetryNetwork(ctx, func() error {
		if s.guard != nil {
			if e := s.guard(); e != nil {
				return e
			}
		}
		var e error
		dirs, files, e = s.fuseMetadataSource.Tree(ctx, root)
		return e
	})
	return
}

// Embedding deliberately leaves all mutations unwrapped. No duplicate upload,
// mkdir, copy, move, rename or delete is introduced by this recovery layer.
type fuseRetryWriter struct {
	fuseWriter
	guard func() error
}

func (w fuseRetryWriter) RefreshWebList(ctx context.Context, id int64) ([]p115.Entry, error) {
	return fuseRetryValue(ctx, w.guard, func() ([]p115.Entry, error) { return w.fuseWriter.RefreshWebList(ctx, id) })
}
func (w fuseRetryWriter) WebFileSkim(ctx context.Context, ids []int64) (map[int64]p115.Entry, error) {
	return fuseRetryValue(ctx, w.guard, func() (map[int64]p115.Entry, error) { return w.fuseWriter.WebFileSkim(ctx, ids) })
}
func (w fuseRetryWriter) WebInfoByPickcode(ctx context.Context, pc string) (p115.Entry, error) {
	return fuseRetryValue(ctx, w.guard, func() (p115.Entry, error) { return w.fuseWriter.WebInfoByPickcode(ctx, pc) })
}

func (v *FuseVolume) snapshotFallback(ctx context.Context, err error, available, allow bool) error {
	if !available || !allow || ctx.Err() != nil || v.accountChanged() {
		return err
	}
	if loadErr := v.reload(nil); loadErr != nil {
		return errors.Join(err, loadErr)
	}
	// A durable receipt may advance during deferred reconciliation. Persist
	// the gap independently so a restart cannot mistake it for a fresh baseline.
	if markErr := os.WriteFile(v.reconcileMarker(), []byte("1\n"), 0600); markErr != nil {
		return errors.Join(err, markErr)
	}
	v.needsReconcile, v.snapshotErr = true, err
	if v.onSnapshotFallback != nil {
		v.onSnapshotFallback(err)
	}
	return nil
}

// SnapshotError reports offline fallback without pretending the last snapshot
// is current. Only the existing shared feed triggers reconciliation later.
func (v *FuseVolume) SnapshotError() error {
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	return v.snapshotErr
}

func (v *FuseVolume) CancelReads() { v.reader.Close() }

func (v *FuseVolume) reconcileMarker() string {
	return filepath.Join(v.paths.ConfigDir, "fuse-needs-reconcile")
}
