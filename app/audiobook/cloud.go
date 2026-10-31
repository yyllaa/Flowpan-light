package audiobook

import (
	"context"
	"crypto/sha256"
	"flowpan/app/pluginapi"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// CloudAudioEntry carries stable cloud identity, never an expiring URL.
type CloudAudioEntry struct {
	AccountID, ID, BookID                        int64
	Pickcode, Name, RelativePath, BookName, SHA1 string
	Size, UpdateTime                             int64
}
type CloudScanOptions struct {
	EventScope  pluginapi.Scope
	FFprobePath string
	Resolve     func(context.Context, CloudAudioEntry) (string, error)
	// Tests inject a probe. Production always uses bounded ffprobe with the playback UA.
	probe func(context.Context, string, string) (fileMetadata, error)
}

func IsAudioFile(name string) bool { return isAudioFile(name) && !IsSTRM(name) }
func IsImageFile(name string) bool { return isImageFile(name) }
func CloudBookPath(root string, id int64) string {
	return filepath.Join(root, "books", strconv.FormatInt(id, 10))
}

// ScanCloud shares the local catalog transaction, identity resolution, chapter
// ordering, metadata edits and progress store. Only the discovery stage differs.
func (s *Store) ScanCloud(ctx context.Context, root string, entries []CloudAudioEntry, images map[string][]string, opts CloudScanOptions) (ScanRun, error) {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	root, err := absolutePath(root)
	if err != nil {
		return ScanRun{}, err
	}
	old, err := loadTracksByPath(ctx, s.db, root)
	if err != nil {
		return ScanRun{}, err
	}
	id, err := newID("scan")
	if err != nil {
		return ScanRun{}, err
	}
	run := ScanRun{ID: id, RootPath: root, Status: scanStatusRunning, StartedAt: s.timestamp()}
	if err = s.createScanRun(ctx, run); err != nil {
		return run, err
	}
	fail := func(e error) (ScanRun, error) { s.failScanRun(&run, e); return run, e }
	probe := opts.probe
	if probe == nil {
		probe = func(ctx context.Context, ff, url string) (fileMetadata, error) {
			return probeAudioInput(ctx, ff, url, true)
		}
	}
	ff := opts.FFprobePath
	if ff == "" {
		ff, _ = exec.LookPath("ffprobe")
	}
	files := make([]*scannedFile, 0, len(entries))
	byCloudID := map[int64]Track{}
	for _, t := range old {
		if t.CloudFileID > 0 {
			byCloudID[t.CloudFileID] = t
		}
	}
	seen := map[int64]bool{}
	for _, e := range entries {
		if err = ctx.Err(); err != nil {
			return fail(err)
		}
		if e.ID <= 0 || e.AccountID <= 0 || e.Pickcode == "" || e.Size < 0 || seen[e.ID] || !IsAudioFile(e.Name) {
			return fail(fmt.Errorf("invalid cloud audio identity"))
		}
		seen[e.ID] = true
		bookPath := CloudBookPath(root, e.BookID)
		if err = os.MkdirAll(bookPath, 0755); err != nil {
			return fail(err)
		}
		p := filepath.Join(bookPath, "tracks", strconv.FormatInt(e.ID, 10))
		stamp := fmt.Sprintf("%d:%d:%d:%s", e.AccountID, e.ID, e.Size, strings.ToUpper(e.SHA1))
		if e.SHA1 == "" {
			stamp += fmt.Sprintf(":%d", e.UpdateTime)
		}
		fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte(stamp)))
		f := &scannedFile{path: p, bookPath: bookPath, relPath: e.RelativePath, filename: e.Name, size: e.Size, modTimeNS: e.UpdateTime * 1e9, fingerprint: fingerprint, metadata: fallbackMetadata(e.Name), cloud: &e}
		previous, found := old[p]
		if !found {
			if t, ok := byCloudID[e.ID]; ok && t.CloudAccountID == e.AccountID {
				previous, found = t, true
			}
		}
		if found {
			f.existing = &previous
			delete(old, previous.Path)
		}
		if found && previous.Fingerprint == fingerprint && previous.DurationMS > 0 {
			f.cached = true
			f.metadata = metadataFromTrack(previous)
		} else {
			if ff == "" || opts.Resolve == nil {
				return fail(fmt.Errorf("cloud audio scan requires ffprobe and source resolver"))
			}
			url, er := opts.Resolve(ctx, e)
			if er != nil {
				return fail(fmt.Errorf("resolve cloud audio %s failed", e.Name))
			}
			m, er := probe(ctx, ff, url)
			if er != nil {
				return fail(fmt.Errorf("probe cloud audio %s failed", e.Name))
			}
			if m.DurationMS <= 0 {
				return fail(fmt.Errorf("cloud audio duration missing: %s", e.Name))
			}
			f.metadata = mergeMetadata(f.metadata, m)
		}
		files = append(files, f)
	}
	run.FilesSeen = len(files)
	if err = s.applySnapshot(ctx, &run, files, images, old, opts.EventScope); err != nil {
		return fail(err)
	}
	return run, nil
}

// CloudBookDirectory reuses the local scanner grouping rules with native paths.
func CloudBookDirectory(root, filename string, metadataDirectories map[string]struct{}) string {
	return bookDirectoryWithMetadata(root, filename, metadataDirectories)
}
