package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"flowpan/app/core"
	"flowpan/app/p115"
	"os"
	"strings"
	"syscall"
	"testing"
)

type fixtureFuseWriter struct {
	s                                        *fixtureFuseSource
	next                                     int64
	uploads, copies, renames, moves, deletes int
	failUpload                               bool
}

func (w *fixtureFuseWriter) RefreshWebList(ctx context.Context, id int64) ([]p115.Entry, error) {
	return w.s.List(ctx, id)
}
func (w *fixtureFuseWriter) WebFileSkim(ctx context.Context, ids []int64) (map[int64]p115.Entry, error) {
	out := map[int64]p115.Entry{}
	for _, id := range ids {
		for _, e := range w.s.entries {
			if e.ID == id {
				out[id] = e
			}
		}
	}
	return out, nil
}
func (w *fixtureFuseWriter) WebInfoByPickcode(ctx context.Context, pc string) (p115.Entry, error) {
	for _, e := range w.s.entries {
		if e.Pickcode == pc {
			return e, nil
		}
	}
	return p115.Entry{}, os.ErrNotExist
}
func (w *fixtureFuseWriter) WebMkdir(ctx context.Context, id int64, name string) (p115.Entry, error) {
	w.next++
	e := p115.Entry{ID: w.next, ParentID: id, Name: name, IsDir: true}
	w.s.entries = append(w.s.entries, e)
	return e, nil
}
func (w *fixtureFuseWriter) CookieUploadFile(ctx context.Context, o p115.CookieUploadOptions) (p115.CookieUploadResult, error) {
	w.uploads++
	if w.failUpload {
		return p115.CookieUploadResult{}, errors.New("fixture upload failed")
	}
	b, err := os.ReadFile(o.LocalPath)
	if err != nil {
		return p115.CookieUploadResult{}, err
	}
	h := sha1.Sum(b)
	sha := hex.EncodeToString(h[:])
	w.next++
	e := p115.Entry{ID: w.next, ParentID: o.TargetCID, Name: o.Name, Size: int64(len(b)), SHA1: sha, Pickcode: "uploaded"}
	w.s.entries = append(w.s.entries, e)
	return p115.CookieUploadResult{FileID: e.ID, Pickcode: e.Pickcode, Size: e.Size, SHA1: sha, Name: e.Name}, nil
}
func (w *fixtureFuseWriter) WebRename(ctx context.Context, id int64, name string) (map[string]any, error) {
	w.renames++
	for i := range w.s.entries {
		if w.s.entries[i].ID == id {
			w.s.entries[i].Name = name
		}
	}
	return nil, nil
}
func (w *fixtureFuseWriter) WebMove(ctx context.Context, ids []int64, parent int64) (map[string]any, error) {
	w.moves++
	for i := range w.s.entries {
		if w.s.entries[i].ID == ids[0] {
			w.s.entries[i].ParentID = parent
		}
	}
	return nil, nil
}
func (w *fixtureFuseWriter) WebCopy(ctx context.Context, ids []int64, parent int64) (map[string]any, error) {
	w.copies++
	for _, e := range w.s.entries {
		if e.ID == ids[0] {
			w.next++
			e.ID = w.next
			e.ParentID = parent
			w.s.entries = append(w.s.entries, e)
			break
		}
	}
	return nil, nil
}
func (w *fixtureFuseWriter) WebDelete(ctx context.Context, ids []int64) (map[string]any, error) {
	w.deletes++
	for i, e := range w.s.entries {
		if e.ID == ids[0] {
			w.s.entries = append(w.s.entries[:i], w.s.entries[i+1:]...)
			break
		}
	}
	return nil, nil
}
func writeFixture(t *testing.T) (*FuseVolume, *fixtureFuseWriter) {
	t.Helper()
	v, s := fixtureFuse(t)
	w := &fixtureFuseWriter{s: s, next: 100}
	v.writer = w
	v.Config.Writable = true
	return v, w
}
func TestFuseWritableLifecycle(t *testing.T) {
	ctx := context.Background()
	v, w := writeFixture(t)
	dir, err := v.MakeDir(ctx, 10, "new")
	if err != nil {
		t.Fatal(err)
	}
	stage, err := v.StageFile(ctx, 10, "upload.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = v.StageFile(ctx, 10, "upload.bin"); !errors.Is(err, syscall.EEXIST) {
		t.Fatal(err)
	}
	file := t.TempDir() + "/data"
	if err = os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = v.CommitFile(ctx, stage.ID, file); err != nil {
		t.Fatal(err)
	}
	e, ok := v.Get(stage.ID)
	if !ok || e.ID <= 0 || e.Size != 7 {
		t.Fatal(e, ok)
	}
	if err = v.RenameEntry(ctx, e.ID, 10, "renamed.bin"); err != nil {
		t.Fatal(err)
	}
	if err = v.RenameEntry(ctx, e.ID, dir.ID, "renamed.bin"); err != nil {
		t.Fatal(err)
	}
	copyStage, err := v.StageFile(ctx, 10, "renamed.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err = v.CopyFile(ctx, e.ID, copyStage.ID); err != nil {
		t.Fatal(err)
	}
	copyEntry, _ := v.Get(copyStage.ID)
	if copyEntry.ID == e.ID || copyEntry.SHA1 != e.SHA1 {
		t.Fatal(copyEntry)
	}
	if err = v.RemoveEntry(ctx, dir.ID, true); !errors.Is(err, syscall.ENOTEMPTY) {
		t.Fatal(err)
	}
	if err = v.RemoveEntry(ctx, e.ID, false); err != nil {
		t.Fatal(err)
	}
	if err = v.RemoveEntry(ctx, copyEntry.ID, false); err != nil {
		t.Fatal(err)
	}
	if err = v.RemoveEntry(ctx, dir.ID, true); err != nil {
		t.Fatal(err)
	}
	if w.uploads != 1 || w.copies != 1 || w.renames != 1 || w.moves != 1 || w.deletes != 3 {
		t.Fatal(w)
	}
	if _, ok = v.Get(stage.ID); ok {
		t.Fatal("deleted alias remained")
	}
	t.Log("WRITE_FIXTURE_OK uploads=1 server_copy=1 rename=1 move=1 delete=3")
}
func TestFuseWritableGuards(t *testing.T) {
	ctx := context.Background()
	v, w := writeFixture(t)
	for _, name := range []string{"..", "a/b", " x", "x ", "\x00"} {
		if _, e := v.StageFile(ctx, 10, name); !errors.Is(e, syscall.EINVAL) {
			t.Fatal(name, e)
		}
	}
	if e := v.RemoveEntry(ctx, 10, true); !errors.Is(e, syscall.EBUSY) {
		t.Fatal(e)
	}
	if e := v.RenameEntry(ctx, 30, 10, "both-changed"); !errors.Is(e, syscall.EXDEV) {
		t.Fatal(e)
	}
	if e := v.RenameEntry(ctx, 20, 20, "child"); !errors.Is(e, syscall.EINVAL) {
		t.Fatal(e)
	}
	v.Config.Writable = false
	if _, e := v.StageFile(ctx, 10, "blocked"); !errors.Is(e, syscall.EROFS) {
		t.Fatal(e)
	}
	v.Config.Writable = true
	v.currentCredential = func() string { return "changed" }
	if _, e := v.MakeDir(ctx, 10, "blocked"); e == nil {
		t.Fatal("account change accepted")
	}
	if w.uploads+w.copies+w.renames+w.moves+w.deletes != 0 {
		t.Fatal("guard issued mutation")
	}
}
func TestFusePendingSurvivesReloadAndUploadFailure(t *testing.T) {
	ctx := context.Background()
	v, w := writeFixture(t)
	s, err := v.StageFile(ctx, 10, "pending")
	if err != nil {
		t.Fatal(err)
	}
	v.ResizeStage(s.ID, 123)
	if err = v.reload(nil); err != nil {
		t.Fatal(err)
	}
	if e, ok := v.Lookup(10, "pending"); !ok || e.Size != 123 {
		t.Fatal(e, ok)
	}
	w.failUpload = true
	file := t.TempDir() + "/data"
	os.WriteFile(file, []byte("data"), 0600)
	if err = v.CommitFile(ctx, s.ID, file); err == nil {
		t.Fatal("failure accepted")
	}
	if _, ok := v.Get(s.ID); !ok {
		t.Fatal("failed stage disappeared")
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "data" {
		t.Fatal("staging lost")
	}
}
func TestFuseRenameSubtreeAtomicallyRebased(t *testing.T) {
	ctx := context.Background()
	v, _ := writeFixture(t)
	if err := v.RenameEntry(ctx, 20, 10, "renamed"); err != nil {
		t.Fatal(err)
	}
	e, ok := v.Get(30)
	if !ok || e.Path != "/media/renamed/movie.mkv" {
		t.Fatal(e, ok)
	}
	entries, err := core.ListCloudIndexEntries(v.paths, v.Config.PanPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Path, "/media/sub") {
			t.Fatal(e)
		}
	}
}
func TestFuseStagedParentRenameUsesIdentity(t *testing.T) {
	ctx := context.Background()
	v, _ := writeFixture(t)
	stage, err := v.StageFile(ctx, 20, "staged.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err = v.RenameEntry(ctx, 20, 10, "new-parent"); err != nil {
		t.Fatal(err)
	}
	file := t.TempDir() + "/data"
	os.WriteFile(file, []byte("data"), 0600)
	if err = v.CommitFile(ctx, stage.ID, file); err != nil {
		t.Fatal(err)
	}
	e, ok := v.Get(stage.ID)
	if !ok || e.Path != "/media/new-parent/staged.bin" || e.ParentID != 20 {
		t.Fatal(e, ok)
	}
}
func TestFusePendingReadNeverResolvesURL(t *testing.T) {
	v, _ := writeFixture(t)
	e, err := v.StageFile(context.Background(), 10, "pending.bin")
	if err != nil {
		t.Fatal(err)
	}
	v.ResizeStage(e.ID, 20)
	if _, err = v.Read(context.Background(), e.ID, make([]byte, 10), 0); !errors.Is(err, syscall.EBUSY) {
		t.Fatal(err)
	}
}
