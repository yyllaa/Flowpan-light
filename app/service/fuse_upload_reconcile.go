package service

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// Called with uploadMu after successful publication, using the current upload's
// confirmed receipt. Only sealed, closed duplicates at the identical destination
// are retired. No cloud operations or directory listings are performed here.
func (v *FuseVolume) retireDuplicateUploads(current string, completed fuseUploadRecord) {
	if v.checkAccount() != nil || completed.Result.FileID <= 0 || completed.Result.Pickcode == "" {
		return
	}
	if _, err := hex.DecodeString(completed.SHA1); len(completed.SHA1) != 40 || err != nil {
		return
	}
	dirs, err := os.ReadDir(v.uploadHome())
	if err != nil {
		return
	}
	for _, d := range dirs {
		if !d.IsDir() || d.Name() == current {
			continue
		}
		rec, dir, err := v.loadUpload(d.Name())
		if err != nil || rec.Phase == "writing" || rec.Phase == "committed" ||
			rec.Stage.ParentID != completed.Stage.ParentID || rec.Stage.Name != completed.Stage.Name ||
			rec.Size != completed.Size || !strings.EqualFold(rec.SHA1, completed.SHA1) {
			continue
		}
		v.mu.RLock()
		live := v.activeStages[rec.Stage.ID]
		v.mu.RUnlock()
		if live {
			continue
		}
		n, sha, err := fuseContentHash(filepath.Join(dir, "content"))
		if err != nil || n != rec.Size || !strings.EqualFold(sha, completed.SHA1) {
			continue
		}
		if v.checkAccount() != nil {
			return
		}
		rec.Phase = "committed"
		if saveFuseUpload(dir, rec) != nil {
			continue
		}
		if v.cleanupUpload(dir) != nil {
			continue
		}
		v.mu.Lock()
		delete(v.uploads, rec.Stage.ID)
		delete(v.pending, rec.Stage.ID)
		v.mu.Unlock()
	}
}
