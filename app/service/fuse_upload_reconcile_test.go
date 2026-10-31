package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func failedUploadFixture(t *testing.T) (*FuseVolume, *fixtureFuseWriter, string, string) {
	t.Helper()
	v, w := writeFixture(t)
	w.failUpload = true
	stage, f, err := v.CreateStagedFile(context.Background(), 10, "retry.flac")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("sealed music fixture"); err != nil {
		t.Fatal(err)
	}
	local := f.Name()
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err = v.CommitFile(context.Background(), stage.ID, local); err == nil {
		t.Fatal("expected interruption")
	}
	v.ReleaseStagedFile(stage.ID)
	items, err := v.UploadSummaries()
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	w.failUpload = false
	return restartFuseForRecovery(t, v), w, items[0].ID, local
}

func TestFuseReuploadRetiresOnlyExactClosedContent(t *testing.T) {
	for _, mode := range []string{"same", "different-content", "tampered", "live", "other-directory"} {
		t.Run(mode, func(t *testing.T) {
			v, w, id, local := failedUploadFixture(t)
			rec, dir, err := v.loadUpload(id)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "tampered" {
				if err = os.WriteFile(local, []byte("changed after failure"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "live" {
				v.activeStages = map[int64]bool{rec.Stage.ID: true}
			}
			parent := int64(10)
			if mode == "other-directory" {
				e, err := v.MakeDir(context.Background(), 10, "elsewhere")
				if err != nil {
					t.Fatal(err)
				}
				parent = e.ID
			}
			stage, f, err := v.CreateStagedFile(context.Background(), parent, "retry.flac")
			if err != nil {
				t.Fatal(err)
			}
			content := "sealed music fixture"
			if mode == "different-content" {
				content = "new music"
			}
			if _, err = f.WriteString(content); err != nil {
				t.Fatal(err)
			}
			path := f.Name()
			_ = f.Close()
			if err = v.CommitFile(context.Background(), stage.ID, path); err != nil {
				t.Fatal(err)
			}
			v.ReleaseStagedFile(stage.ID)
			items, err := v.UploadSummaries()
			if err != nil {
				t.Fatal(err)
			}
			if mode == "same" {
				if len(items) != 0 {
					t.Fatalf("stale failed upload remains: %+v", items)
				}
				if _, err = os.Stat(dir); !os.IsNotExist(err) {
					t.Fatal("old content not retired", err)
				}
			} else {
				if len(items) != 1 {
					t.Fatal("non-duplicate lost", items)
				}
				if _, err = os.Stat(local); err != nil {
					t.Fatal("local content lost", err)
				}
			}
			if w.deletes != 0 || w.s.lists != 0 || w.s.scans != 1 || w.uploads != 2 {
				t.Fatal("API budget changed", w.deletes, w.s.lists, w.s.scans, w.uploads)
			}
		})
	}
	t.Log("REUPLOAD exact_duplicate=retired different_content/live/tampered/destination=retained cloud_deletes=0 directory_lists=0 extra_uploads=0")
}

type reconcileUploadWriter struct {
	*fixtureFuseWriter
	skims   int
	missing bool
}

func (w *reconcileUploadWriter) WebFileSkim(ctx context.Context, ids []int64) (map[int64]p115.Entry, error) {
	w.skims++
	if w.missing {
		return map[int64]p115.Entry{}, nil
	}
	return w.fixtureFuseWriter.WebFileSkim(ctx, ids)
}

func TestFuseExistingReuploadTargetedVerification(t *testing.T) {
	for _, mode := range []string{"confirmed", "missing", "different", "tampered", "live", "account"} {
		t.Run(mode, func(t *testing.T) {
			v, base, id, local := failedUploadFixture(t)
			rec, _, err := v.loadUpload(id)
			if err != nil {
				t.Fatal(err)
			}
			entry := p115.Entry{ID: 901, ParentID: rec.Stage.ParentID, Name: rec.Stage.Name, Size: rec.Size, SHA1: rec.SHA1, Pickcode: "different-reupload-pickcode"}
			base.s.entries = append(base.s.entries, entry)
			indexed := cloudIndexEntryFromP115(entry)
			indexed.Path = rec.Stage.Path
			if err = v.reconcileLocal(rec.Stage.Path, []core.CloudIndexEntry{indexed}); err != nil {
				t.Fatal(err)
			}
			w := &reconcileUploadWriter{fixtureFuseWriter: base, missing: mode == "missing"}
			v.writer = w
			if mode == "different" {
				base.s.entries[len(base.s.entries)-1].SHA1 = "0000000000000000000000000000000000000000"
			}
			if mode == "tampered" {
				_ = os.WriteFile(local, []byte("tampered"), 0600)
			}
			if mode == "live" {
				v.activeStages = map[int64]bool{rec.Stage.ID: true}
			}
			if mode == "account" {
				v.currentCredential = func() string { return "UID=999999_A1_fixture;" }
			}
			if mode != "account" {
				items, err := v.UploadSummaries()
				if err != nil || len(items) != 1 || items[0].Phase != "verify" {
					t.Fatal(items, err)
				}
				if w.skims != 0 {
					t.Fatal("GET made cloud request")
				}
			}
			err = v.ResumeUpload(context.Background(), id)
			if mode == "confirmed" {
				if err != nil {
					t.Fatal(err)
				}
				items, _ := v.UploadSummaries()
				if len(items) != 0 {
					t.Fatal(items)
				}
				if _, err = os.Stat(filepath.Dir(local)); !os.IsNotExist(err) {
					t.Fatal(err)
				}
			} else {
				if err == nil {
					t.Fatal("unverified content retired")
				}
				if _, e := os.Stat(local); e != nil {
					t.Fatal("content lost", e)
				}
			}
			wantSkims := 1
			if mode == "tampered" || mode == "live" || mode == "account" {
				wantSkims = 0
			}
			if w.skims != wantSkims || base.uploads != 1 || base.deletes != 0 || base.s.lists != 0 {
				t.Fatal("API budget", w.skims, base.uploads, base.deletes, base.s.lists)
			}
		})
	}
	t.Log("EXISTING_REUPLOAD local_summary_requests=0 explicit_targeted_skim=1 additional_uploads=0 cloud_deletes=0 unverified_content=retained")
}
