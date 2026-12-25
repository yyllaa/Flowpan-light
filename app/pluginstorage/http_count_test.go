package pluginstorage

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flowpan/app/core"
	"flowpan/app/storage"
	"flowpan/tests/wopanfixture"
)

func TestWopanUploadCountsMetadataAndParts(t *testing.T) {
	srv := wopanfixture.New()
	defer srv.Close()
	d, _ := wopanTestDriver(t, srv)
	a := configureWopan(t, d, srv, wopanfixture.TokenA, "refresh-a")
	f, err := d.open(context.Background(), d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	total := func() int {
		n := 0
		for path := range srv.Calls {
			if strings.HasPrefix(path, "/") {
				n += srv.Count(path)
			}
		}
		return n
	}
	before := total()
	ctx, count := core.WithAPIRequestCounter(context.Background())
	data := bytes.Repeat([]byte("c"), (16<<20)+1)
	path := filepath.Join(t.TempDir(), "counter.bin")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = f.Upload(ctx, f.Ref(a.RootID), storage.UploadOptions{LocalPath: path, Name: "counter.bin", Size: int64(len(data)), Persist: func(storage.Checkpoint) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	parts, _ := srv.Counts()
	if actual := total() - before; parts != 3 || actual <= parts || count.Load() != uint64(actual) {
		t.Fatalf("cloud request count=%d actual=%d uploaded parts=%d", count.Load(), actual, parts)
	}
	t.Logf("WOPAN_UPLOAD_COUNTER_OK actual=%d counted=%d parts=3", total()-before, count.Load())
}
