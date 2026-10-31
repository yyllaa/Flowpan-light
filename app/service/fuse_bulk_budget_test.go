package service

import (
	"context"
	"flowpan/app/p115"
	"fmt"
	"os"
	"strconv"
	"testing"
)

type budgetFuseWriter struct {
	*fixtureFuseWriter
	listings, skims int
}

func (w *budgetFuseWriter) RefreshWebList(ctx context.Context, id int64) ([]p115.Entry, error) {
	w.listings++
	return w.fixtureFuseWriter.RefreshWebList(ctx, id)
}
func (w *budgetFuseWriter) CookieUploadFile(ctx context.Context, o p115.CookieUploadOptions) (p115.CookieUploadResult, error) {
	r, e := w.fixtureFuseWriter.CookieUploadFile(ctx, o)
	if e == nil {
		r.Pickcode = "uploaded"
	}
	return r, e
}
func (w *budgetFuseWriter) WebFileSkim(ctx context.Context, ids []int64) (map[int64]p115.Entry, error) {
	w.skims++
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
func (w *budgetFuseWriter) WebInfoByPickcode(ctx context.Context, pc string) (p115.Entry, error) {
	for _, e := range w.s.entries {
		if e.Pickcode == pc {
			return e, nil
		}
	}
	return p115.Entry{}, os.ErrNotExist
}
func TestFuseBulkMutationRequestBudget(t *testing.T) {
	n := 30
	if x := os.Getenv("FLOWPAN_FUSE_BULK_FILES"); x != "" {
		var err error
		n, err = strconv.Atoi(x)
		if err != nil || n < 1 {
			t.Fatal(x, err)
		}
	}
	wantLists := 0
	if x := os.Getenv("FLOWPAN_FUSE_EXPECT_FULL_LISTS"); x != "" {
		wantLists, _ = strconv.Atoi(x)
	}
	v, original := writeFixture(t)
	w := &budgetFuseWriter{fixtureFuseWriter: original}
	v.writer = w
	ctx := context.Background()
	file := t.TempDir() + "/music"
	if err := os.WriteFile(file, []byte("music-fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, 0, n)
	for i := 0; i < n; i++ {
		stage, err := v.StageFile(ctx, 10, fmt.Sprintf("song-%04d.flac", i))
		if err != nil {
			t.Fatal(err)
		}
		if err = v.CommitFile(ctx, stage.ID, file); err != nil {
			t.Fatal(i, err)
		}
		e, ok := v.Get(stage.ID)
		if !ok || e.ID <= 0 || e.Size != 13 {
			t.Fatal(e, ok)
		}
		ids = append(ids, e.ID)
	}
	for _, id := range ids {
		if err := v.RemoveEntry(ctx, id, false); err != nil {
			t.Fatal(err)
		}
	}
	if w.uploads != n || w.deletes != n || w.listings != wantLists || w.skims != 0 {
		t.Fatalf("uploads=%d deletes=%d directory_lists=%d skims=%d want_lists=%d", w.uploads, w.deletes, w.listings, w.skims, wantLists)
	}
	if len(v.List(10)) != 1 {
		t.Fatal("unrelated directory changed")
	}
	for _, id := range ids {
		if _, ok := v.Get(id); ok {
			t.Fatal("deleted file remained", id)
		}
	}
	t.Logf("BULK_DELTA files=%d uploads=%d deletes=%d directory_lists=%d targeted_lookups=%d unrelated=preserved", n, w.uploads, w.deletes, w.listings, w.skims)
}
