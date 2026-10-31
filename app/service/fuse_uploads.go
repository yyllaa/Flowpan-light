package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"flowpan/app/core"
	"flowpan/app/p115"
)

// Credentials/callbacks stay in this account/root's private local directory.
// The HTTP summary never serializes the SDK session or local content path.
type fuseUploadRecord struct {
	Version int                     `json:"version"`
	UID     int64                   `json:"uid"`
	Root    string                  `json:"root"`
	Stage   core.CloudIndexEntry    `json:"stage"`
	Phase   string                  `json:"phase"`
	Size    int64                   `json:"size"`
	SHA1    string                  `json:"sha1"`
	Session p115.CookieUploadState  `json:"session"`
	Result  p115.CookieUploadResult `json:"result"`
}

type FuseUploadSummary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Phase     string `json:"phase"`
	Size      int64  `json:"size"`
	Uploaded  int64  `json:"uploaded"`
	Resumable bool   `json:"resumable"`
}

func (v *FuseVolume) uploadHome() string { return filepath.Join(v.paths.ConfigDir, "uploads") }

func (v *FuseVolume) uploadDir(id string) (string, error) {
	if !strings.HasPrefix(id, "upload-") || len(id) > 80 || strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-") != "" {
		return "", syscall.EINVAL
	}
	dir := filepath.Join(v.uploadHome(), id)
	st, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", syscall.EINVAL
	}
	return dir, nil
}

func saveFuseUpload(dir string, rec fuseUploadRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".record-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "record.json"))
}

func (v *FuseVolume) loadUpload(id string) (fuseUploadRecord, string, error) {
	dir, err := v.uploadDir(id)
	if err != nil {
		return fuseUploadRecord{}, "", err
	}
	file := filepath.Join(dir, "record.json")
	st, err := os.Lstat(file)
	if err != nil {
		return fuseUploadRecord{}, "", err
	}
	if !st.Mode().IsRegular() || st.Size() > 65536 {
		return fuseUploadRecord{}, "", syscall.EINVAL
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return fuseUploadRecord{}, "", err
	}
	var rec fuseUploadRecord
	if err = json.Unmarshal(b, &rec); err != nil {
		return rec, "", err
	}
	if rec.Version != 1 || rec.UID != p115.UserIDFromCookieString(v.credential) || rec.Root != v.Config.PanPath || rec.Stage.ID >= 0 || !validFuseName(rec.Stage.Name) {
		return rec, "", syscall.EINVAL
	}
	return rec, dir, nil
}

func (v *FuseVolume) registerUpload(stage core.CloudIndexEntry, dir string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.uploads == nil {
		v.uploads = map[int64]string{}
	}
	v.uploads[stage.ID] = filepath.Base(dir)
}

// CreateStagedFile is the optional VFS durable staging seam. Content is written
// directly here (no second full-file copy), including before the first close.
func (v *FuseVolume) CreateStagedFile(ctx context.Context, parent int64, name string) (core.CloudIndexEntry, *os.File, error) {
	e, err := v.StageFile(ctx, parent, name)
	if err != nil {
		return e, nil, err
	}
	_, f, err := v.createJournalForStage(e)
	if err != nil {
		v.mu.Lock()
		delete(v.pending, e.ID)
		v.mu.Unlock()
	} else {
		v.mu.Lock()
		if v.activeStages == nil {
			v.activeStages = map[int64]bool{}
		}
		v.activeStages[e.ID] = true
		v.mu.Unlock()
	}
	return e, f, err
}

func (v *FuseVolume) ReleaseStagedFile(id int64) {
	v.mu.Lock()
	delete(v.activeStages, id)
	v.mu.Unlock()
}

func fuseContentHash(file string) (int64, string, error) {
	st, err := os.Lstat(file)
	if err != nil {
		return 0, "", err
	}
	if !st.Mode().IsRegular() {
		return 0, "", syscall.EINVAL
	}
	f, err := os.Open(file)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha1.New()
	n, err := io.Copy(h, f)
	return n, hex.EncodeToString(h.Sum(nil)), err
}

// uploadMu serializes SDK mutations and journal updates; the index lock is not
// held during hashing, file copies, upload or multipart state persistence.
func (v *FuseVolume) uploadWithJournal(ctx context.Context, stage core.CloudIndexEntry, local string) (p115.CookieUploadResult, error) {
	v.mu.RLock()
	id := v.uploads[stage.ID]
	v.mu.RUnlock()
	var rec fuseUploadRecord
	var dir string
	var err error
	if id != "" {
		rec, dir, err = v.loadUpload(id)
		if err != nil {
			return p115.CookieUploadResult{}, err
		}
		if rec.Phase != "writing" && rec.Phase != "prepared" {
			return rec.Result, errors.New("FUSE upload already attempted; use explicit recovery")
		}
	} else {
		_, f, e := v.createJournalForStage(stage)
		if e != nil {
			return p115.CookieUploadResult{}, e
		}
		dir = filepath.Dir(f.Name())
		input, e := os.Open(local)
		if e != nil {
			_ = f.Close()
			return p115.CookieUploadResult{}, e
		}
		_, e = io.Copy(f, input)
		_ = input.Close()
		if e == nil {
			e = f.Sync()
		}
		closeErr := f.Close()
		if e == nil {
			e = closeErr
		}
		if e != nil {
			return p115.CookieUploadResult{}, e
		}
		rec, _, err = v.loadUpload(filepath.Base(dir))
		if err != nil {
			return p115.CookieUploadResult{}, err
		}
	}
	content := filepath.Join(dir, "content")
	if filepath.Clean(local) != filepath.Clean(content) && id != "" {
		return p115.CookieUploadResult{}, syscall.EINVAL
	}
	rec.Size, rec.SHA1, err = fuseContentHash(content)
	if err != nil {
		return rec.Result, err
	}
	rec.Stage = stage
	rec.Phase = "prepared"
	if err = saveFuseUpload(dir, rec); err != nil {
		return rec.Result, err
	}
	return v.runJournalUpload(ctx, dir, &rec)
}

func (v *FuseVolume) createJournalForStage(stage core.CloudIndexEntry) (core.CloudIndexEntry, *os.File, error) {
	if err := os.MkdirAll(v.uploadHome(), 0700); err != nil {
		return stage, nil, err
	}
	dir, err := os.MkdirTemp(v.uploadHome(), "upload-")
	if err != nil {
		return stage, nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "content"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return stage, nil, err
	}
	rec := fuseUploadRecord{Version: 1, UID: p115.UserIDFromCookieString(v.credential), Root: v.Config.PanPath, Stage: stage, Phase: "writing"}
	if err = saveFuseUpload(dir, rec); err != nil {
		_ = f.Close()
		return stage, nil, err
	}
	v.registerUpload(stage, dir)
	return stage, f, nil
}

func (v *FuseVolume) runJournalUpload(ctx context.Context, dir string, rec *fuseUploadRecord) (p115.CookieUploadResult, error) {
	rec.Phase = "uploading"
	if err := saveFuseUpload(dir, *rec); err != nil {
		return rec.Result, err
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var stateErr error
	result, err := v.writer.CookieUploadFile(callCtx, p115.CookieUploadOptions{
		LocalPath: filepath.Join(dir, "content"), Name: rec.Stage.Name, TargetCID: rec.Stage.ParentID, Size: rec.Size, SHA1: rec.SHA1,
		UploadID: rec.Session.UploadID, Pickcode: rec.Session.Pickcode, Callback: rec.Session.Callback,
		State: func(state p115.CookieUploadState) {
			rec.Session = state
			if e := saveFuseUpload(dir, *rec); e != nil {
				stateErr = e
				cancel()
			}
		},
	})
	if err == nil && (result.Size != rec.Size || !strings.EqualFold(result.SHA1, rec.SHA1) || result.Name != rec.Stage.Name) {
		err = errors.New("FUSE upload result differs from sealed content")
	}
	result.Response = nil // Do not retain an unbounded/raw SDK envelope.
	rec.Result = result
	rec.Phase = "uploaded"
	if err != nil || stateErr != nil {
		rec.Phase = "failed"
	}
	return result, errors.Join(err, stateErr, saveFuseUpload(dir, *rec))
}

func (v *FuseVolume) finishUpload(id int64, commitErr error) {
	if commitErr != nil {
		return
	}
	v.mu.RLock()
	key := v.uploads[id]
	v.mu.RUnlock()
	if key == "" {
		return
	}
	rec, dir, err := v.loadUpload(key)
	if err != nil {
		return
	}
	if rec.Phase == "uploaded" {
		v.retireDuplicateUploads(key, rec)
	}
	rec.Phase = "committed"
	if saveFuseUpload(dir, rec) != nil {
		return
	}
	// The Linux handle can stay open until RELEASE; unlink is local only.
	if v.cleanupUpload(dir) != nil {
		return
	}
	v.mu.Lock()
	delete(v.uploads, id)
	v.mu.Unlock()
}

func (v *FuseVolume) cleanupUpload(dir string) error {
	for _, name := range []string{"content", "record.json"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Remove(dir)
}

func (v *FuseVolume) restoreUploads() error {
	dirs, err := os.ReadDir(v.uploadHome())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if !d.IsDir() || !strings.HasPrefix(d.Name(), "upload-") {
			continue
		}
		rec, dir, err := v.loadUpload(d.Name())
		if err != nil {
			v.uploadJournalErrors++
			continue
		}
		if rec.Phase == "committed" {
			_ = v.cleanupUpload(dir)
			continue
		}
		v.mu.Lock()
		if v.uploads == nil {
			v.uploads = map[int64]string{}
		}
		if v.stageID == 0 {
			v.stageID = -1000
		}
		if rec.Stage.ID < v.stageID {
			v.stageID = rec.Stage.ID
		}
		v.uploads[rec.Stage.ID] = filepath.Base(dir)
		v.mu.Unlock()
	}
	return nil
}

func (v *FuseVolume) UploadSummaries() ([]FuseUploadSummary, error) {
	if err := v.checkAccount(); err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir(v.uploadHome())
	if errors.Is(err, os.ErrNotExist) {
		return []FuseUploadSummary{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []FuseUploadSummary{}
	for _, d := range dirs {
		if !d.IsDir() || !strings.HasPrefix(d.Name(), "upload-") {
			continue
		}
		rec, dir, err := v.loadUpload(d.Name())
		if err != nil {
			out = append(out, FuseUploadSummary{ID: d.Name(), Name: d.Name(), Phase: "invalid"})
			continue
		}
		if rec.Phase == "committed" {
			continue
		}
		size := rec.Size
		if st, e := os.Stat(filepath.Join(dir, "content")); e == nil {
			size = st.Size()
		}
		v.mu.RLock()
		old := v.children[rec.Stage.ParentID][rec.Stage.Name]
		live := v.activeStages[rec.Stage.ID]
		v.mu.RUnlock()
		phase := rec.Phase
		if phase != "writing" && old.ID > 0 && !old.IsDir && old.Size == rec.Size && len(rec.SHA1) == 40 && strings.EqualFold(old.SHA1, rec.SHA1) {
			phase = "verify"
		}
		out = append(out, FuseUploadSummary{ID: d.Name(), Name: rec.Stage.Name, Path: rec.Stage.Path, Phase: phase, Size: size, Uploaded: rec.Session.Uploaded, Resumable: rec.Phase != "writing" && !live})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Explicit recovery reuses the SDK multipart UploadID, never silently creates
// a fresh upload after an ambiguous failure. Completed responses are reconciled
// without re-uploading their bytes. A writing record is not a sealed file.
func (v *FuseVolume) ResumeUpload(ctx context.Context, id string) (err error) {
	if !v.uploadMu.TryLock() {
		return syscall.EBUSY
	}
	defer v.uploadMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	rec, dir, err := v.loadUpload(id)
	if err != nil {
		return err
	}
	v.mu.RLock()
	live := v.activeStages[rec.Stage.ID]
	v.mu.RUnlock()
	if live {
		return syscall.EBUSY
	}
	if rec.Phase == "writing" || rec.Phase == "committed" {
		return syscall.EBUSY
	}
	var matched core.CloudIndexEntry
	v.syncMu.Lock()
	err = v.mutationReady()
	if err == nil {
		parent, ok := v.Get(rec.Stage.ParentID)
		if !ok || !parent.IsDir || !fusePathWithin(v.Config.PanPath, parent.Path) {
			err = syscall.ENOENT
		} else {
			v.mu.RLock()
			old, conflict := v.children[parent.ID][rec.Stage.Name]
			v.mu.RUnlock()
			if conflict {
				if !old.IsDir && old.ID > 0 && old.Size == rec.Size && len(rec.SHA1) == 40 && strings.EqualFold(old.SHA1, rec.SHA1) {
					matched = old
				} else {
					err = syscall.EEXIST
				}
			}
		}
	}
	v.syncMu.Unlock()
	if err != nil {
		return err
	}
	n, sha, err := fuseContentHash(filepath.Join(dir, "content"))
	if err != nil {
		return err
	}
	if n != rec.Size || !strings.EqualFold(sha, rec.SHA1) {
		return errors.New("FUSE staged content changed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A separate re-upload can have a different pickcode. Verify that exact
	// indexed file once; never trust an old snapshot or a matching name alone.
	if matched.ID > 0 {
		candidate := p115.CookieUploadResult{FileID: matched.ID, Name: rec.Stage.Name, Size: rec.Size, SHA1: rec.SHA1}
		confirmed, e := v.uploadedEntry(ctx, rec.Stage, candidate) // empty pickcode forces a targeted skim
		if e != nil {
			return e
		}
		candidate.Pickcode = confirmed.Pickcode
		rec.Result, rec.Phase = candidate, "uploaded"
		if err = saveFuseUpload(dir, rec); err != nil {
			return err
		}
	}
	// Completion may have succeeded immediately before the SDK response was
	// lost. Only a full-byte receipt merits this single targeted verification.
	if rec.Phase != "uploaded" && rec.Session.Pickcode != "" && rec.Session.Uploaded == rec.Size {
		candidate := p115.CookieUploadResult{Name: rec.Stage.Name, Size: rec.Size, SHA1: rec.SHA1, Pickcode: rec.Session.Pickcode}
		if confirmed, e := v.uploadedEntry(ctx, rec.Stage, candidate); e == nil {
			candidate.FileID = confirmed.ID
			rec.Result = candidate
			rec.Phase = "uploaded"
			if err = saveFuseUpload(dir, rec); err != nil {
				return err
			}
		}
	}
	if rec.Phase != "uploaded" {
		if rec.Phase != "prepared" && (rec.Session.UploadID == "" || rec.Session.Pickcode == "" || len(rec.Session.Callback) == 0) {
			return errors.New("FUSE upload outcome unconfirmed; no resumable session; staging retained")
		}
		_, err = v.runJournalUpload(ctx, dir, &rec)
		if err != nil {
			return err
		}
	}
	entry, err := v.uploadedEntry(ctx, rec.Stage, rec.Result)
	if err != nil {
		return err
	}
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	if err = v.mutationReady(); err != nil {
		return err
	}
	parent, ok := v.Get(rec.Stage.ParentID)
	if !ok || !parent.IsDir {
		return syscall.ENOENT
	}
	rec.Stage.Path = joinCloudPath(parent.Path, rec.Stage.Name)
	v.mu.Lock()
	if v.pending == nil {
		v.pending = map[int64]core.CloudIndexEntry{}
	}
	if v.aliases == nil {
		v.aliases = map[int64]int64{}
	}
	old, conflict := v.children[parent.ID][rec.Stage.Name]
	if conflict && (old.ID != entry.ID || old.Pickcode != entry.Pickcode || old.Size != entry.Size || !strings.EqualFold(old.SHA1, entry.SHA1)) {
		v.mu.Unlock()
		return syscall.EEXIST
	}
	v.pending[rec.Stage.ID] = rec.Stage
	v.mu.Unlock()
	if err = v.publishStage(rec.Stage, entry); err != nil {
		return err
	}
	v.finishUpload(rec.Stage.ID, nil)
	return nil
}

func (v *FuseVolume) DiscardUpload(id string) error {
	if !v.uploadMu.TryLock() {
		return syscall.EBUSY
	}
	defer v.uploadMu.Unlock()
	if err := v.checkAccount(); err != nil {
		return err
	}
	rec, dir, err := v.loadUpload(id)
	if err != nil {
		return err
	}
	// Only closed/restarted failures can be discarded. No live writer data is
	// removed through this endpoint, and no cloud delete/abort is sent.
	v.mu.RLock()
	live := v.activeStages[rec.Stage.ID]
	v.mu.RUnlock()
	if live {
		return syscall.EBUSY
	}
	for _, name := range []string{"content", "record.json"} {
		if err = os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err = os.Remove(dir); err != nil {
		return err
	}
	v.mu.Lock()
	delete(v.uploads, rec.Stage.ID)
	delete(v.pending, rec.Stage.ID)
	v.mu.Unlock()
	return nil
}

func (v *FuseVolume) Health() map[string]any {
	v.syncMu.Lock()
	defer v.syncMu.Unlock()
	root, valid, err := core.LoadCloudIndexRoot(v.paths, v.Config.PanPath)
	ready := err == nil && valid && root.LocalPath == fuseBaselineVersion && !v.needsReconcile && !v.accountChanged()
	v.mu.RLock()
	entries := len(v.entries)
	v.mu.RUnlock()
	return map[string]any{"baseline_ready": ready, "baseline_at": root.SyncedAt, "entries": entries, "offline_snapshot": v.needsReconcile, "account_changed": v.accountChanged(), "online_ready": v.checkAccount() == nil, "full_reloads": v.fullReloads, "delta_entries": v.deltaEntries, "upload_journal_errors": v.uploadJournalErrors}
}
