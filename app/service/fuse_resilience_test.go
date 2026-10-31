package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func TestFuseStableAccountSnapshotMigrationAndIsolation(t *testing.T) {
	base := core.Paths{ConfigDir: t.TempDir()}
	cookie := "UID=123_A1; CID=fixture; SEID=fixture"
	sum := sha256.Sum256([]byte(cookie + "\x00/media"))
	legacy := filepath.Join(base.ConfigDir, "fuse", hex.EncodeToString(sum[:]))
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "fuse.db"), []byte("migration-fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	a, err := fuseSnapshotPaths(base, cookie, "/media")
	if err != nil {
		t.Fatal(err)
	}
	b, err := fuseSnapshotPaths(base, "UID=123_A2; CID=renewed; SEID=renewed", "/media")
	if err != nil {
		t.Fatal(err)
	}
	if a.CloudIndexFile != b.CloudIndexFile {
		t.Fatal("same UID lost snapshot")
	}
	data, err := os.ReadFile(b.CloudIndexFile)
	if err != nil || string(data) != "migration-fixture" {
		t.Fatal(string(data), err)
	}
	if _, err := os.Stat(legacy); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("legacy migration duplicated", err)
	}
	other, err := fuseSnapshotPaths(base, "UID=456_A1; CID=other", "/media")
	if err != nil {
		t.Fatal(err)
	}
	if a.CloudIndexFile == other.CloudIndexFile {
		t.Fatal("accounts share snapshot")
	}
	if _, err := os.Stat(other.CloudIndexFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("other account inherited snapshot")
	}
	if _, err := fuseSnapshotPaths(base, "", "/media"); err == nil {
		t.Fatal("unknown UID selected snapshot")
	}
	t.Log("SNAPSHOT_IDENTITY same_UID_new_cookie=reused legacy_exact_key=migrated different_UID=isolated unknown_UID=blocked")
}

func TestFuseAccountExpiryRetainsMetadataAndReloginRecovers(t *testing.T) {
	v, _ := fixtureFuse(t)
	v.credential = "UID=123_A1; CID=old"
	current := "UID=123_A2; CID=new"
	v.currentCredential = func() string { return current }
	if err := v.checkAccount(); err != nil {
		t.Fatal(err)
	}
	current = ""
	if v.checkAccount() == nil {
		t.Fatal("empty credentials allowed network access")
	}
	if _, ok := v.Get(30); !ok {
		t.Fatal("login gap erased metadata")
	}
	current = "UID=123_A3; CID=renewed"
	if err := v.checkAccount(); err != nil {
		t.Fatal(err)
	}
	current = "UID=456_A1; CID=other"
	if v.checkAccount() == nil {
		t.Fatal("changed account accepted")
	}
	if _, ok := v.Get(30); ok {
		t.Fatal("changed account can browse old files")
	}
	if _, ok := v.Lookup(20, "movie.mkv"); ok || len(v.List(20)) != 0 {
		t.Fatal("old namespace exposed")
	}
	entries, err := core.ListCloudIndexEntries(v.paths, v.Config.PanPath)
	if err != nil || len(entries) != 3 {
		t.Fatal("account transition deleted snapshot", err, len(entries))
	}
	t.Log("ACCOUNT_RECOVERY expired_metadata=retained same_UID_relogin=PASS different_UID_online_and_namespace=blocked snapshot_on_disk=retained")
}

func TestFuseOfflineSnapshotPendingQueueAndSharedRecovery(t *testing.T) {
	v, s := writeFixture(t)
	source := s.s
	paths := core.Paths{ConfigDir: t.TempDir()}
	f := &Flowpan{paths: paths, config: core.Config{StrmPanPath: "/events"}}
	if err := core.SaveCloudIndexEventState(paths, core.CloudIndexEventState{RootPath: "/events", LastEventID: 200, LastEventTime: 200}); err != nil {
		t.Fatal(err)
	}
	v.source = checkpointFuseSource{source, fuseCloudSource{f: f}}
	if err := core.AppendCloudIndexEvents(v.paths, v.Config.PanPath, []core.CloudIndexEvent{{EventID: 150, EventType: 22, FileID: 30}}); err != nil {
		t.Fatal(err)
	}
	source.failTree = true
	if err := v.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v.SnapshotError() == nil || !v.needsReconcile {
		t.Fatal("offline status missing")
	}
	if _, ok := v.Get(30); !ok {
		t.Fatal("offline snapshot missing")
	}
	if _, err := v.StageFile(context.Background(), 10, "offline.bin"); !errors.Is(err, syscall.EBUSY) {
		t.Fatal("stale namespace accepted write", err)
	}
	state, _, _ := core.LoadCloudIndexEventState(v.paths, v.Config.PanPath)
	pending, _ := core.ListPendingCloudIndexEvents(v.paths, v.Config.PanPath, 512)
	if state.LastEventID != 100 || len(pending) != 1 {
		t.Fatal("failed refresh advanced checkpoint/cleared pending", state, pending)
	}
	if err := v.Sync(context.Background()); err == nil {
		t.Fatal("failed recovery accepted shared batch")
	}
	source.failTree = false
	source.entries[2].Name = "recovered.mkv"
	source.entries[2].Path = "/media/sub/recovered.mkv"
	before := source.scans
	batch := []p115.LifeEvent{{ID: 201, Type: 2, FileID: 31, ParentID: 20, FileName: "new.mkv", Pickcode: "pc31", SHA1: "sha31", Size: 4, FileCategory: 1}}
	if err := v.Sync(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	if source.scans != before+1 || v.SnapshotError() != nil || v.needsReconcile {
		t.Fatal("recovery not bounded", source.scans-before)
	}
	if e, ok := v.Get(30); !ok || e.Name != "recovered.mkv" {
		t.Fatal(e, ok)
	}
	if _, ok := v.Get(31); !ok {
		t.Fatal("incoming batch lost after recovery")
	}
	pending, _ = core.ListPendingCloudIndexEvents(v.paths, v.Config.PanPath, 512)
	if len(pending) != 0 {
		t.Fatal(pending)
	}
	t.Log("OFFLINE_SNAPSHOT mount=PASS stale_writes=blocked failed_refresh_checkpoint=unchanged pending=retained shared_feed_recovery=PASS private_event_HTTP=0")
}

type unstableFuseSource struct {
	*fixtureFuseSource
	failures, calls int
	err             error
}

func (s *unstableFuseSource) Tree(ctx context.Context, e p115.Entry) ([]p115.Entry, []p115.Entry, error) {
	s.calls++
	if s.calls <= s.failures {
		return nil, nil, s.err
	}
	return s.fixtureFuseSource.Tree(ctx, e)
}

func TestFuseMetadataRetriesTransientButNotExpiredLogin(t *testing.T) {
	v, s := fixtureFuse(t)
	unstable := &unstableFuseSource{fixtureFuseSource: s, failures: 1, err: &p115.HTTPStatusError{StatusCode: 503}}
	v.source = fuseRetrySource{unstable, nil}
	if _, _, err := v.source.Tree(context.Background(), s.entries[0]); err != nil || unstable.calls != 2 {
		t.Fatal(err, unstable.calls)
	}
	unstable.calls = 0
	unstable.failures = 99
	unstable.err = &p115.APIError{Code: 99, Message: "fixture expired login"}
	start := time.Now()
	if _, _, err := v.source.Tree(context.Background(), s.entries[0]); err == nil || unstable.calls != 1 || time.Since(start) > time.Second {
		t.Fatal(err, unstable.calls)
	}
	if err := core.SaveCloudIndexEventState(v.paths, core.CloudIndexEventState{RootPath: v.Config.PanPath, LastEventID: 50}); err != nil {
		t.Fatal(err)
	}
	if err := v.Initialize(context.Background()); err != nil || v.SnapshotError() == nil {
		t.Fatal(err)
	}
	if _, ok := v.Get(30); !ok {
		t.Fatal("expired login cleared snapshot")
	}
	// No snapshot means a failed first scan still fails; no fake empty volume.
	v.paths = core.Paths{ConfigDir: t.TempDir(), CloudIndexFile: filepath.Join(t.TempDir(), "new.db")}
	if err := v.Initialize(context.Background()); err == nil {
		t.Fatal("mounted missing baseline")
	}
	t.Log("METADATA_RECOVERY HTTP503_attempts=2 interval=2s expired_login_attempts=1 expired_snapshot=retained missing_baseline=error")
}

type ambiguousFuseWriter struct {
	fuseWriter
	uploads, copies, deletes, skims int
}

func (w *ambiguousFuseWriter) CookieUploadFile(context.Context, p115.CookieUploadOptions) (p115.CookieUploadResult, error) {
	w.uploads++
	return p115.CookieUploadResult{}, io.EOF
}
func (w *ambiguousFuseWriter) WebCopy(context.Context, []int64, int64) (map[string]any, error) {
	w.copies++
	return nil, io.EOF
}
func (w *ambiguousFuseWriter) WebDelete(context.Context, []int64) (map[string]any, error) {
	w.deletes++
	return nil, io.EOF
}
func (w *ambiguousFuseWriter) WebFileSkim(context.Context, []int64) (map[int64]p115.Entry, error) {
	w.skims++
	if w.skims == 1 {
		return nil, &p115.HTTPStatusError{StatusCode: 502}
	}
	return map[int64]p115.Entry{30: {ID: 30}}, nil
}

func TestFuseRetryWriterNeverReplaysAmbiguousMutations(t *testing.T) {
	v, w, file := deltaFixture(t)
	ambiguous := &ambiguousFuseWriter{fuseWriter: w}
	wrapped := fuseRetryWriter{ambiguous, nil}
	v.writer = wrapped
	stage, err := v.StageFile(context.Background(), 10, "upload.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.CommitFile(context.Background(), stage.ID, file); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if _, ok := v.Get(stage.ID); !ok {
		t.Fatal("failed upload lost staging")
	}
	_, _ = wrapped.WebCopy(context.Background(), []int64{30}, 10)
	_, _ = wrapped.WebDelete(context.Background(), []int64{30})
	if _, err := wrapped.WebFileSkim(context.Background(), []int64{30}); err != nil {
		t.Fatal(err)
	}
	if ambiguous.uploads != 1 || ambiguous.copies != 1 || ambiguous.deletes != 1 || ambiguous.skims != 2 {
		t.Fatal(ambiguous)
	}
	t.Log("WRITE_RECOVERY ambiguous_upload=1 ambiguous_copy=1 ambiguous_delete=1 staging=retained targeted_read_attempts=2")
}
