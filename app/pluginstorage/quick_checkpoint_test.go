package pluginstorage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flowpan/app/storage"
	"flowpan/tests/wopanfixture"
)

// Use the actual plugin snapshots, including the last-part snapshot left
// behind when the remote has committed the file but failed its HTTP response.
func TestUnconfirmedPartCheckpoint(t *testing.T) {
	ctx := t.Context()
	peer := wopanfixture.New()
	defer peer.Close()
	d, _ := wopanTestDriver(t, peer)
	a := configureWopan(t, d, peer, wopanfixture.TokenA, "refresh-a")
	f, err := d.open(ctx, d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("b"), (16<<20)+1)
	path := filepath.Join(t.TempDir(), "sample.flac")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	hashes := []storage.Hash{{Algorithm: "sha256", Value: hex.EncodeToString(digest[:])}}
	var snapshots []storage.Checkpoint
	o := storage.UploadOptions{LocalPath: path, Name: "sample.flac", Size: int64(len(data)), Hashes: hashes, Persist: func(cp storage.Checkpoint) error {
		snapshots = append(snapshots, cp)
		return nil
	}}
	peer.SetFailFinal()
	if _, err := f.Upload(ctx, f.Ref(a.RootID), o); err == nil || len(snapshots) != 4 {
		t.Fatalf("expected failed final response after 4 snapshots, got %d", len(snapshots))
	}
	accept := func(cp storage.Checkpoint) bool {
		return IsUnconfirmedPartCheckpoint(&cp, o.Name, o.Size, hashes)
	}
	for i, cp := range snapshots {
		if accept(cp) != (i > 0) || IsQuickCheckpoint(&cp, o.Name, o.Size, hashes) != (i == 0) {
			t.Fatalf("unexpected recovery kind for snapshot %d", i)
		}
	}
	cp := snapshots[3]
	if IsUnconfirmedPartCheckpoint(&cp, "other.flac", o.Size, hashes) ||
		IsUnconfirmedPartCheckpoint(&cp, o.Name, o.Size+1, hashes) ||
		IsUnconfirmedPartCheckpoint(&cp, o.Name, o.Size, nil) ||
		IsUnconfirmedPartCheckpoint(&cp, o.Name, o.Size, []storage.Hash{{Algorithm: "sha256", Value: strings.Repeat("0", 64)}}) {
		t.Fatal("changed upload binding was accepted")
	}
	invalid := cp
	invalid.VerifyOnly = true
	if accept(invalid) {
		t.Fatal("accepted verification-only receipt")
	}
	invalid = cp
	invalid.ParentID = "other"
	if accept(invalid) {
		t.Fatal("accepted a different parent")
	}
	var outer uploadCheckpoint
	var provider map[string]any
	if json.Unmarshal(cp.Data, &outer) != nil || json.Unmarshal(outer.Provider, &provider) != nil {
		t.Fatal("cannot read final snapshot")
	}
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"phase", "verify"}, {"fid", "accepted"}, {"fid", nil}, {"unknown", true},
		{"id", "other"}, {"batch", "invalid"}, {"access", ""}, {"info", "invalid"},
		{"part", 0}, {"part", 4}, {"part", nil}, {"total", 4}, {"name", "other.flac"},
		{"size", o.Size - 1}, {"parent", "other"}, {"sha256", strings.Repeat("0", 64)},
	} {
		modified := maps.Clone(provider)
		modified[tc.key] = tc.value
		outer.Provider, err = json.Marshal(modified)
		if err != nil {
			t.Fatal(err)
		}
		invalid = cp
		invalid.Data, err = json.Marshal(outer)
		if err != nil || accept(invalid) {
			t.Fatalf("invalid part accepted: %s", tc.key)
		}
	}
	if parts, n := peer.Counts(); parts != 3 || n != o.Size || peer.Check() != nil {
		t.Fatalf("unexpected writes: %d parts, %d bytes", parts, n)
	}
}
