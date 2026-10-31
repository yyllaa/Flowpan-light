package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

type deltaFuseWriter struct {
	*budgetFuseWriter
	result          func(*p115.CookieUploadResult)
	lookupError     error
	deleteError     error
	pickcodeLookups int
	requestedIDs    [][]int64
}

func (w *deltaFuseWriter) CookieUploadFile(ctx context.Context, o p115.CookieUploadOptions) (p115.CookieUploadResult, error) {
	r, err := w.budgetFuseWriter.CookieUploadFile(ctx, o)
	if w.result != nil {
		w.result(&r)
	}
	return r, err
}
func (w *deltaFuseWriter) WebFileSkim(ctx context.Context, ids []int64) (map[int64]p115.Entry, error) {
	w.requestedIDs = append(w.requestedIDs, append([]int64(nil), ids...))
	if w.lookupError != nil {
		w.skims++
		return nil, w.lookupError
	}
	return w.budgetFuseWriter.WebFileSkim(ctx, ids)
}
func (w *deltaFuseWriter) WebInfoByPickcode(ctx context.Context, pc string) (p115.Entry, error) {
	w.pickcodeLookups++
	if w.lookupError != nil {
		return p115.Entry{}, w.lookupError
	}
	return w.budgetFuseWriter.WebInfoByPickcode(ctx, pc)
}
func (w *deltaFuseWriter) WebDelete(ctx context.Context, ids []int64) (map[string]any, error) {
	if w.deleteError != nil {
		return nil, w.deleteError
	}
	return w.budgetFuseWriter.WebDelete(ctx, ids)
}
func deltaFixture(t *testing.T) (*FuseVolume, *deltaFuseWriter, string) {
	t.Helper()
	v, base := writeFixture(t)
	w := &deltaFuseWriter{budgetFuseWriter: &budgetFuseWriter{fixtureFuseWriter: base}}
	v.writer = w
	file := t.TempDir() + "/music"
	if err := os.WriteFile(file, []byte("music-fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	return v, w, file
}

func TestFuseUploadTargetedIdentity(t *testing.T) {
	for _, mode := range []string{"complete", "file-id-only", "pickcode-only", "no-identity", "wrong-size", "wrong-name", "bad-hash", "lookup-failed"} {
		t.Run(mode, func(t *testing.T) {
			v, w, file := deltaFixture(t)
			w.result = func(r *p115.CookieUploadResult) {
				if mode == "file-id-only" || mode == "lookup-failed" {
					r.Pickcode = ""
				}
				if mode == "pickcode-only" || mode == "no-identity" {
					r.FileID = 0
				}
				if mode == "no-identity" {
					r.Pickcode = ""
				}
				if mode == "wrong-size" {
					r.Size++
				}
				if mode == "wrong-name" {
					r.Name = "other.flac"
				}
				if mode == "bad-hash" {
					r.SHA1 = strings.Repeat("z", 40)
				}
			}
			if mode == "lookup-failed" {
				w.lookupError = errors.New("lookup failed")
			}
			stage, err := v.StageFile(context.Background(), 10, "song.flac")
			if err != nil {
				t.Fatal(err)
			}
			err = v.CommitFile(context.Background(), stage.ID, file)
			success := mode == "complete" || mode == "file-id-only" || mode == "pickcode-only"
			if (err == nil) != success || w.listings != 0 || w.uploads != 1 {
				t.Fatal(mode, err, w.listings, w.uploads)
			}
			entry, ok := v.Get(stage.ID)
			if !ok || (entry.ID > 0) != success {
				t.Fatal("incorrect staging state", entry, ok)
			}
			if mode == "file-id-only" && (w.skims != 1 || w.pickcodeLookups != 0) {
				t.Fatal("not one targeted ID lookup")
			}
			if mode == "pickcode-only" && (w.skims != 0 || w.pickcodeLookups != 1) {
				t.Fatal("not one targeted pickcode lookup")
			}
			if mode == "no-identity" && (w.skims != 0 || w.pickcodeLookups != 0) {
				t.Fatal("no-identity upload triggered broad lookup")
			}
			if !success {
				if _, err := os.Stat(file); err != nil {
					t.Fatal("staging file lost", err)
				}
			}
		})
	}
	t.Log("UPLOAD_IDENTITY complete=0_reads ID_only=1_skim pickcode_only=1_lookup missing_or_invalid=error_and_stage_retained directory_lists=0")
}

func TestFuseUploadRechecksLocalConflictAndDeleteFailure(t *testing.T) {
	v, w, file := deltaFixture(t)
	ctx := context.Background()
	stage, err := v.StageFile(ctx, 10, "song.flac")
	if err != nil {
		t.Fatal(err)
	}
	// Another client's event arrived between Create and Flush.
	if err := v.Sync(ctx, []p115.LifeEvent{{ID: 101, Type: 2, FileID: 900, ParentID: 10, FileName: "song.flac", Pickcode: "pc900", SHA1: "sha900", Size: 8, FileCategory: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := v.CommitFile(ctx, stage.ID, file); !errors.Is(err, syscall.EEXIST) || w.uploads != 0 || w.listings != 0 {
		t.Fatal("conflict uploaded", err, w.uploads, w.listings)
	}
	w.deleteError = errors.New("remote delete failed")
	if err := v.RemoveEntry(ctx, 900, false); err == nil {
		t.Fatal("failed delete accepted")
	}
	if _, ok := v.Get(900); !ok {
		t.Fatal("failed delete removed local inode")
	}
	if _, ok, err := core.FindCloudIndexEntryByID(v.paths, v.Config.PanPath, 900); err != nil || !ok {
		t.Fatal("failed delete removed persisted inode", err)
	}
	t.Log("DELTA_GUARDS local_conflict=EEXIST remote_delete_failure=local_and_SQL_retained directory_lists=0")
}

func TestFuseConfirmedUploadEchoAndChangedEvent(t *testing.T) {
	v, w, file := deltaFixture(t)
	ctx := context.Background()
	stage, err := v.StageFile(ctx, 10, "song.flac")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.CommitFile(ctx, stage.ID, file); err != nil {
		t.Fatal(err)
	}
	e, _ := v.Get(stage.ID)
	before := w.s.scans
	echo := p115.LifeEvent{ID: 101, Type: 2, FileID: e.ID, ParentID: e.ParentID, FileName: e.Name, UpdateTime: e.UpdateTime, FileCategory: 1}
	if err := v.Sync(ctx, []p115.LifeEvent{echo}); err != nil {
		t.Fatal(err)
	}
	if w.skims != 0 || w.listings != 0 || w.s.scans != before {
		t.Fatal("confirmed echo re-read metadata", w.skims, w.listings)
	}
	// An explicit content-change event must not be swallowed by the receipt.
	for i := range w.s.entries {
		if w.s.entries[i].ID == e.ID {
			w.s.entries[i].SHA1 = strings.Repeat("a", 40)
			w.s.entries[i].Size = 99
		}
	}
	echo.ID = 102
	echo.Type = 14
	echo.FileCategory = 0 // Omitted category must not turn a known file into a tree scan.
	if err := v.Sync(ctx, []p115.LifeEvent{echo}); err != nil {
		t.Fatal(err)
	}
	changed, _ := v.Get(e.ID)
	if changed.Size != 99 || changed.SHA1 != strings.Repeat("a", 40) || w.skims != 1 || w.listings != 0 || w.s.scans != before {
		t.Fatal("external change lost or broadly scanned", changed, w.skims)
	}
	if err := v.RemoveEntry(ctx, e.ID, false); err != nil {
		t.Fatal(err)
	}
	echo.ID = 103
	echo.Type = 2
	echo.UpdateTime = e.UpdateTime
	if err := v.Sync(ctx, []p115.LifeEvent{echo}); err != nil {
		t.Fatal("delayed create after deletion", err)
	}
	if _, ok := v.Get(e.ID); ok || w.skims != 1 {
		t.Fatal("delayed create resurrected a deleted upload")
	}
	t.Log("EVENT_DELTA own_confirmed_echo=0_reads external_change=1_targeted_batch directory_lists=0 tree_scans=0")
}

func TestFuseSparseFileEventsBatchAndRetry(t *testing.T) {
	v, w, _ := deltaFixture(t)
	ctx := context.Background()
	for _, id := range []int64{31, 32} {
		w.s.entries = append(w.s.entries, p115.Entry{ID: id, ParentID: 20, Name: "song" + string(rune(id)) + ".flac", Pickcode: "pc", Size: 5, SHA1: "sha"})
	}
	events := []p115.LifeEvent{{ID: 101, Type: 2, FileID: 31, ParentID: 20, FileName: w.s.entries[3].Name, FileCategory: 1}, {ID: 102, Type: 2, FileID: 32, ParentID: 20, FileName: w.s.entries[4].Name, FileCategory: 1}}
	w.lookupError = errors.New("temporary metadata failure")
	if err := v.Sync(ctx, events); err == nil {
		t.Fatal("lookup failure swallowed")
	}
	pending, err := core.ListPendingCloudIndexEvents(v.paths, v.Config.PanPath, 512)
	if err != nil || len(pending) != 2 {
		t.Fatal("events not durable", pending, err)
	}
	w.lookupError = nil
	before := w.s.scans
	if err := v.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if w.skims != 2 || len(w.requestedIDs[1]) != 2 || w.listings != 0 || w.s.scans != before {
		t.Fatal("sparse events not batched", w.skims, w.requestedIDs)
	}
	for _, id := range []int64{31, 32} {
		if _, ok := v.Get(id); !ok {
			t.Fatal("file missing", id)
		}
	}
	// Missing results remain pending, without a second lookup or a tree scan.
	if err := v.Sync(ctx, []p115.LifeEvent{{ID: 103, Type: 2, FileID: 999, ParentID: 20, FileName: "missing.flac", FileCategory: 1}}); err == nil {
		t.Fatal("missing file accepted")
	}
	if w.skims != 3 || w.s.scans != before || w.listings != 0 {
		t.Fatal("missing result retried within batch or broadly scanned")
	}
	t.Log("SPARSE_EVENTS two_files=1_targeted_batch failure=durable_retry missing_ID=no_second_lookup directory_lists=0 tree_scans=0")
}

func TestFusePublishedReceiptBounds(t *testing.T) {
	v, _, _ := deltaFixture(t)
	for i := int64(1); i <= 5000; i++ {
		v.rememberPublishedLocked(core.CloudIndexEntry{ID: i, UpdateTime: time.Now().Unix()})
	}
	if len(v.published) != 4096 {
		t.Fatal("receipt cache unbounded", len(v.published))
	}
	for id, e := range v.published {
		e.UpdateTime = time.Now().Add(-11 * time.Minute).Unix()
		v.published[id] = e
	}
	v.rememberPublishedLocked(core.CloudIndexEntry{ID: 6000, UpdateTime: time.Now().Unix()})
	if len(v.published) != 1 {
		t.Fatal("expired receipts not reclaimed")
	}
}

func TestFuseRestoreAfterLocalDeleteIsNotSuppressed(t *testing.T) {
	v, w, file := deltaFixture(t)
	ctx := context.Background()
	stage, err := v.StageFile(ctx, 10, "restored.flac")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.CommitFile(ctx, stage.ID, file); err != nil {
		t.Fatal(err)
	}
	e, _ := v.Get(stage.ID)
	if err := v.RemoveEntry(ctx, e.ID, false); err != nil {
		t.Fatal(err)
	}
	w.s.entries = append(w.s.entries, p115.Entry{ID: e.ID, ParentID: e.ParentID, Name: e.Name, Pickcode: e.Pickcode, Size: e.Size, SHA1: e.SHA1})
	// Restore/create-type 23 is never an upload acknowledgement, including a
	// same-second restore with the exact same name and file identity.
	if err := v.Sync(ctx, []p115.LifeEvent{{ID: 101, Type: 23, FileID: e.ID, ParentID: e.ParentID, FileName: e.Name, UpdateTime: e.UpdateTime, FileCategory: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := v.Get(e.ID); !ok || w.skims != 1 || w.listings != 0 {
		t.Fatal("restore suppressed", ok, w.skims, w.listings)
	}
}
