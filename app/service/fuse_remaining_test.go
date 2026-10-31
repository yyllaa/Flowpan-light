package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func assertFuseLocalMatchesSQL(t *testing.T, v *FuseVolume) {
	t.Helper()
	entries, err := core.ListCloudIndexEntries(v.paths, v.Config.PanPath)
	if err != nil {
		t.Fatal(err)
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	if len(entries) != len(v.entries) {
		t.Fatal("index cardinality mismatch", len(entries), len(v.entries))
	}
	for _, e := range entries {
		if !reflect.DeepEqual(e, v.entries[e.ID]) {
			t.Fatal("index mismatch", e, v.entries[e.ID])
		}
	}
}

func TestFuseRemainingLocalDeltaAndFailureAtomicity(t *testing.T) {
	v, s := fixtureFuse(t)
	ctx := context.Background()
	initial := v.fullReloads
	events := []p115.LifeEvent{{ID: 101, Type: 17, FileID: 40, ParentID: 10, FileName: "newdir", FileCategory: 0, UpdateTime: 101},
		{ID: 102, Type: 1, FileID: 41, ParentID: 40, FileName: "song.flac", FileCategory: 1, Pickcode: "newpc", SHA1: "newsha", Size: 13, UpdateTime: 102}}
	if err := v.Sync(ctx, events); err != nil {
		t.Fatal(err)
	}
	if _, ok := v.Lookup(40, "song.flac"); !ok {
		t.Fatal("same batch parent not applied")
	}
	if err := v.Sync(ctx, []p115.LifeEvent{{ID: 103, Type: 20, FileID: 40, ParentID: 10, FileName: "renamed", UpdateTime: 103}}); err != nil {
		t.Fatal(err)
	}
	if e, _ := v.Get(41); e.Path != "/media/renamed/song.flac" {
		t.Fatal(e)
	}
	if err := v.Sync(ctx, []p115.LifeEvent{{ID: 104, Type: 22, FileID: 40, UpdateTime: 104}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := v.Get(41); ok {
		t.Fatal("deleted child retained")
	}
	if v.fullReloads != initial || s.scans != 1 || s.lists != 0 {
		t.Fatal(v.fullReloads, initial, s.scans, s.lists)
	}
	assertFuseLocalMatchesSQL(t, v)
	before, _ := v.Get(30)
	bad := v.paths
	v.paths.CloudIndexFile = t.TempDir()
	if err := v.reconcileLocal(before.Path, nil); err == nil {
		t.Fatal("storage failure ignored")
	}
	if after, _ := v.Get(30); after != before {
		t.Fatal("memory changed before DB commit")
	}
	v.paths = bad
	if err := v.reconcileLocal("/media/bad", []core.CloudIndexEntry{{ID: 99, ParentID: 999, Path: "/media/bad", Name: "bad"}}); err == nil {
		t.Fatal("invalid parent accepted")
	}
	assertFuseLocalMatchesSQL(t, v)
	t.Log("LOCAL_DELTA same_batch_parent=PASS subtree_rename_delete=PASS additional_full_reloads=0 additional_cloud_scans=0 DB_failure_memory_unchanged=PASS")
}

type identityCopyWriter struct{ *budgetFuseWriter }

func (w *identityCopyWriter) WebCopy(ctx context.Context, ids []int64, parent int64) (map[string]any, error) {
	_, err := w.fixtureFuseWriter.WebCopy(ctx, ids, parent)
	return map[string]any{"data": map[string]any{"file_id": w.next}}, err
}

func TestFuseRemainingCopyTargetedIdentity(t *testing.T) {
	v, base := writeFixture(t)
	w := &identityCopyWriter{&budgetFuseWriter{fixtureFuseWriter: base}}
	v.writer = w
	dir, err := v.MakeDir(context.Background(), 10, "dest")
	if err != nil {
		t.Fatal(err)
	}
	stage, local, err := v.CreateStagedFile(context.Background(), dir.ID, "movie.mkv")
	if err != nil {
		t.Fatal(err)
	}
	_ = local.Close()
	if err = v.CopyFile(context.Background(), 30, stage.ID); err != nil {
		t.Fatal(err)
	}
	if w.listings != 0 || w.skims != 1 || w.copies != 1 {
		t.Fatal(w.listings, w.skims, w.copies)
	}
	v.ReleaseStagedFile(stage.ID)
	if items, err := v.UploadSummaries(); err != nil || len(items) != 0 {
		t.Fatal("copy staging not cleaned", items, err)
	}
	assertFuseLocalMatchesSQL(t, v)
	t.Log("COPY_TARGETED cloud_copy=1 directory_lists=0 identity_lookup=1 full_reload=0")
}

type resumeFuseWriter struct {
	*fixtureFuseWriter
	calls, resumed int
	fail           bool
}

func (w *resumeFuseWriter) CookieUploadFile(ctx context.Context, o p115.CookieUploadOptions) (p115.CookieUploadResult, error) {
	w.calls++
	if w.fail {
		if o.State == nil {
			panic("missing state sink")
		}
		o.State(p115.CookieUploadState{Name: o.Name, Size: o.Size, SHA1: o.SHA1, TargetCID: o.TargetCID, Pickcode: "fixture-pc", UploadID: "fixture-multipart", Uploaded: 5, Callback: map[string]string{"callback": "fixture-callback"}})
		return p115.CookieUploadResult{}, errors.New("fixture interruption")
	}
	if o.UploadID != "fixture-multipart" || o.Pickcode != "fixture-pc" || o.Callback["callback"] != "fixture-callback" {
		return p115.CookieUploadResult{}, errors.New("resume state not reused")
	}
	w.resumed++
	return w.fixtureFuseWriter.CookieUploadFile(ctx, o)
}

func restartFuseForRecovery(t *testing.T, v *FuseVolume) *FuseVolume {
	t.Helper()
	next := &FuseVolume{Config: v.Config, paths: v.paths, source: v.source, reader: v.reader, writer: v.writer, credential: v.credential, currentCredential: v.currentCredential}
	if err := next.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	return next
}

func TestFuseRemainingPersistentResumeAndGuards(t *testing.T) {
	v, base := writeFixture(t)
	w := &resumeFuseWriter{fixtureFuseWriter: base, fail: true}
	v.writer = w
	stage, file, err := v.CreateStagedFile(context.Background(), 10, "resume.flac")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString("music-fixture"); err != nil {
		t.Fatal(err)
	}
	if err = file.Sync(); err != nil {
		t.Fatal(err)
	}
	local := file.Name()
	_ = file.Close()
	if err = v.CommitFile(context.Background(), stage.ID, local); err == nil {
		t.Fatal("expected interruption")
	}
	items, err := v.UploadSummaries()
	if err != nil || len(items) != 1 || items[0].Uploaded != 5 {
		t.Fatal(items, err)
	}
	id := items[0].ID
	next := restartFuseForRecovery(t, v)
	if w.calls != 1 {
		t.Fatal("restart uploaded automatically")
	}
	w.fail = false
	if err = next.ResumeUpload(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if w.calls != 2 || w.resumed != 1 || base.uploads != 1 {
		t.Fatal(w.calls, w.resumed, base.uploads)
	}
	if e, ok := next.Lookup(10, "resume.flac"); !ok || e.Size != 13 {
		t.Fatal(e, ok)
	}
	if items, err = next.UploadSummaries(); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	if _, err = os.Stat(local); !os.IsNotExist(err) {
		t.Fatal("committed local content retained", err)
	}
	if err = next.ResumeUpload(context.Background(), "../outside"); err == nil {
		t.Fatal("path traversal accepted")
	}
	t.Log("PERSISTENT_RESUME restart_upload_calls=0 resumed_same_upload_id=YES multipart_resume_calls=1 committed_uploads=1 staged_cleanup=PASS path_guard=PASS")
}

func TestFuseRemainingUnknownResultAndContentGuards(t *testing.T) {
	for _, mode := range []string{"unknown-outcome", "tampered", "account-switch", "writing", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			v, base := writeFixture(t)
			base.failUpload = true
			stage, f, err := v.CreateStagedFile(context.Background(), 10, "guard.flac")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = f.WriteString("music-fixture")
			_ = f.Sync()
			local := f.Name()
			_ = f.Close()
			if mode != "writing" && mode != "corrupt" {
				if err = v.CommitFile(context.Background(), stage.ID, local); err == nil {
					t.Fatal("expected failed upload")
				}
			}
			items, _ := v.UploadSummaries()
			id := items[0].ID
			if mode == "tampered" {
				_ = os.WriteFile(local, []byte("different"), 0600)
			}
			if mode == "account-switch" {
				v.currentCredential = func() string { return "UID=2_A1_1" }
			}
			if mode == "corrupt" {
				_ = os.WriteFile(filepath.Join(filepath.Dir(local), "record.json"), []byte("{"), 0600)
				next := restartFuseForRecovery(t, v)
				if next.uploadJournalErrors != 1 {
					t.Fatal("corrupt record not isolated")
				}
			}
			before := base.uploads
			if err = v.ResumeUpload(context.Background(), id); err == nil {
				t.Fatal("guard did not reject", mode)
			}
			if base.uploads != before {
				t.Fatal("guard sent upload", mode)
			}
			if _, err = os.Stat(local); err != nil {
				t.Fatal("stage lost", err)
			}
		})
	}
	t.Log("RECOVERY_GUARDS unknown_outcome_no_reupload=PASS changed_content=blocked account_switch=blocked unsealed=blocked corrupt_record_mount=retained")
}

func TestFuseRemainingCompletedReceiptRecovery(t *testing.T) {
	v, w, file := deltaFixture(t)
	w.result = func(r *p115.CookieUploadResult) { r.Pickcode = "" }
	w.lookupError = errors.New("fixture metadata offline")
	stage, err := v.StageFile(context.Background(), 10, "receipt.flac")
	if err != nil {
		t.Fatal(err)
	}
	if err = v.CommitFile(context.Background(), stage.ID, file); err == nil {
		t.Fatal("expected identity failure")
	}
	items, _ := v.UploadSummaries()
	next := restartFuseForRecovery(t, v)
	w.lookupError = nil
	if err = next.ResumeUpload(context.Background(), items[0].ID); err != nil {
		t.Fatal(err)
	}
	if w.uploads != 1 {
		t.Fatal("completed upload repeated", w.uploads)
	}
	t.Log("RECEIPT_RECOVERY upload_calls=1 restart_reupload=0 targeted_identity_recovery=PASS")
}

func TestFuseRemainingDiscardLocalOnlyAndLiveHandleGuard(t *testing.T) {
	v, w := writeFixture(t)
	stage, f, err := v.CreateStagedFile(context.Background(), 10, "local.flac")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("unfinished")
	items, _ := v.UploadSummaries()
	id := items[0].ID
	local := f.Name()
	if err = v.DiscardUpload(id); err == nil {
		t.Fatal("live handle discarded")
	}
	_ = f.Close()
	v.ReleaseStagedFile(stage.ID)
	if err = v.DiscardUpload(id); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(local); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if w.uploads != 0 || w.deletes != 0 {
		t.Fatal("discard touched cloud", w.uploads, w.deletes)
	}
	if _, ok := v.Get(stage.ID); ok {
		t.Fatal("discarded stage retained")
	}
	t.Log("LOCAL_DISCARD live_handle=blocked closed_stage=removed cloud_uploads=0 cloud_deletes=0")
}

func TestFuseRemainingRootZeroDelta(t *testing.T) {
	v, _ := fixtureFuse(t)
	v.Config.PanPath = "/"
	entries := []core.CloudIndexEntry{{ID: 0, Path: "/", IsDir: true}, {ID: 1, ParentID: 0, Path: "/song.flac", Name: "song.flac", Pickcode: "pc", Size: 1}}
	if err := core.ReplaceCloudIndex(v.paths, core.CloudIndexRoot{RootPath: "/", RootID: 0}, entries); err != nil {
		t.Fatal(err)
	}
	if err := v.reload(nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := v.reconcileLocal("/", entries); err != nil {
			t.Fatal(err)
		}
	}
	if children := v.List(0); len(children) != 1 || children[0].ID != 1 {
		t.Fatal(children)
	}
	assertFuseLocalMatchesSQL(t, v)
	t.Log("ROOT_ZERO_DELTA repeated_root_reconcile=PASS root_not_own_child=PASS")
}

type lostCompletionWriter struct{ *fixtureFuseWriter }

func (w *lostCompletionWriter) CookieUploadFile(ctx context.Context, o p115.CookieUploadOptions) (p115.CookieUploadResult, error) {
	r, err := w.fixtureFuseWriter.CookieUploadFile(ctx, o)
	if err != nil {
		return r, err
	}
	o.State(p115.CookieUploadState{Name: o.Name, TargetCID: o.TargetCID, Size: r.Size, SHA1: r.SHA1, Pickcode: r.Pickcode, Uploaded: r.Size})
	return p115.CookieUploadResult{}, errors.New("fixture lost completion response")
}
func TestFuseRemainingLostCompletionDoesNotReupload(t *testing.T) {
	v, base := writeFixture(t)
	v.writer = &lostCompletionWriter{base}
	stage, f, err := v.CreateStagedFile(context.Background(), 10, "complete.flac")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("music-fixture")
	_ = f.Sync()
	local := f.Name()
	_ = f.Close()
	if err = v.CommitFile(context.Background(), stage.ID, local); err == nil {
		t.Fatal("expected lost response")
	}
	items, _ := v.UploadSummaries()
	next := restartFuseForRecovery(t, v)
	if err = next.ResumeUpload(context.Background(), items[0].ID); err != nil {
		t.Fatal(err)
	}
	if base.uploads != 1 {
		t.Fatal("completed content uploaded again")
	}
	t.Log("LOST_COMPLETION targeted_confirmation=PASS cloud_uploads=1 resumed_uploads=0")
}
