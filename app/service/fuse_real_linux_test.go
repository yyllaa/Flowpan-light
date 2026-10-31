//go:build linux

package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/vfs"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type realFuseCountTransport struct {
	base http.RoundTripper
	n    *atomic.Int32
}

func (c realFuseCountTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.n.Add(1)
	return c.base.RoundTrip(r)
}
func realTestFingerprint(items []p115.Entry) string {
	a := []string{}
	for _, e := range items {
		a = append(a, fmt.Sprintf("%d:%d:%s:%d:%t:%s", e.ID, e.ParentID, e.Name, e.Size, e.IsDir, e.SHA1))
	}
	sort.Strings(a)
	h := sha256.Sum256([]byte(strings.Join(a, "\n")))
	return hex.EncodeToString(h[:])
}

// Opt-in ONLY. Writes are confined to a newly created unique /test subdirectory.
// Cookies are supplied at runtime from a read-only secret mount, never source.
func TestFuseRealAccount(t *testing.T) {
	if os.Getenv("FLOWPAN_FUSE_REAL") != "1" {
		t.Skip("explicit real-account opt-in required")
	}
	secret := os.Getenv("FLOWPAN_FUSE_SECRET")
	if secret == "" {
		t.Fatal("secret path required")
	}
	b, err := os.ReadFile(secret)
	if err != nil {
		t.Fatal("secret read failed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	cfg.CookieString = string(b)
	cfg.CookieFilePath = ""
	cfg.APIWaitTime = 1
	if err = core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	f, err := New(paths.ConfigDir)
	if err != nil {
		t.Fatal("isolated client initialization failed")
	}
	cl := f.client
	if _, err = cl.LoginInfo(ctx); err != nil {
		t.Fatal("real account authentication failed")
	}
	roots, err := cl.RefreshWebList(ctx, 0)
	if err != nil {
		t.Fatal("root enumeration failed")
	}
	var testDir p115.Entry
	for _, e := range roots {
		if e.Name == "test" && e.IsDir {
			if testDir.ID != 0 {
				t.Fatal("ambiguous /test")
			}
			testDir = e
		}
	}
	if testDir.ID <= 0 || testDir.ParentID != 0 {
		t.Fatal("existing root /test not found")
	}
	before, err := cl.RefreshWebList(ctx, testDir.ID)
	if err != nil {
		t.Fatal("/test enumeration failed")
	}
	fingerprint := realTestFingerprint(before)
	v, err := f.NewFuseVolume(FuseConfig{Enabled: true, PanPath: "/test", Mountpoint: t.TempDir(), PollSeconds: 60, ChunkBytes: 65536, CacheBytes: 1048576})
	if err != nil {
		t.Fatal("volume creation failed")
	}
	if err = v.Initialize(ctx); err != nil {
		t.Fatal("real metadata initialization failed")
	}
	if v.Root().ID != testDir.ID {
		t.Fatal("mount root identity mismatch")
	}
	// Baseline default remains read-only even when a writer is available.
	mount, err := vfs.Mount(ctx, v.Config.Mountpoint, v, false)
	if err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(v.Config.Mountpoint, "flowpan-readonly-probe")
	err = os.WriteFile(blocked, []byte("blocked"), 0600)
	if !errors.Is(err, syscall.EROFS) {
		mount.Unmount()
		t.Fatal("read-only baseline failed", err)
	}
	if err = mount.Unmount(); err != nil {
		t.Fatal(err)
	}
	mount.Wait()
	t.Log("BASELINE_REAL default_writable=false create=EROFS remote_mutations=0")
	v.Config.Writable = true
	v.writer = &liveTraceWriter{fuseWriter: v.writer, t: t}
	budget := v.writer.(*liveTraceWriter)
	initialReloads := v.fullReloads
	var cdn atomic.Int32
	httpClient := cl.ContentHTTPClient()
	httpClient.Transport = realFuseCountTransport{httpClient.Transport, &cdn}
	v.reader = vfs.NewReader(httpClient, func(ctx context.Context, pc string, fresh bool) (string, error) {
		if fresh {
			return cl.CookieDownloadURLFresh(ctx, pc, vfs.UserAgent)
		}
		return cl.CookieDownloadURL(ctx, pc, vfs.UserAgent)
	}, 65536, 1048576)
	mount, err = vfs.Mount(ctx, v.Config.Mountpoint, v, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { mount.Unmount(); mount.Wait() }()
	runName := "flowpan-fuse-" + time.Now().UTC().Format("20060102T150405") + fmt.Sprintf("-%d", os.Getpid())
	run := filepath.Join(v.Config.Mountpoint, runName)
	// Cleanup only our own exact generated paths. If FUSE fails, log cleanup
	// failure and leave identity in the evidence instead of deleting /test.
	created := []string{}
	defer func() {
		for i := len(created) - 1; i >= 0; i-- {
			if e := os.Remove(created[i]); e != nil && !os.IsNotExist(e) {
				t.Logf("CLEANUP_PENDING path=%s errno=%v", strings.TrimPrefix(created[i], v.Config.Mountpoint), e)
			}
		}
	}()
	check := func(err error, op string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s failed: %v", op, err)
		}
	}
	check(os.Mkdir(run, 0755), "fuse mkdir run")
	created = append(created, run)
	runEntry, ok := v.Lookup(testDir.ID, runName)
	if !ok || runEntry.ID <= 0 {
		t.Fatal("run identity missing")
	}
	t.Logf("REAL_SCOPE /test/%s id=%d initial_test_fingerprint=%s", runName, runEntry.ID, fingerprint)
	copyDir := filepath.Join(run, "copy")
	moveDir := filepath.Join(run, "move")
	check(os.Mkdir(copyDir, 0755), "fuse mkdir copy")
	created = append(created, copyDir)
	check(os.Mkdir(moveDir, 0755), "fuse mkdir move")
	created = append(created, moveDir)
	if budget.lists.Load() != 0 || v.fullReloads != initialReloads {
		t.Fatal("mkdir performed listing/reload")
	}
	t.Log("REAL_MKDIR_BUDGET directories=3 preflight_lists=0 full_reloads=0")
	data := make([]byte, 131089)
	if _, err = rand.Read(data); err != nil {
		t.Fatal(err)
	}
	sha := sha256.Sum256(data)
	file := filepath.Join(run, "payload.bin")
	created = append(created, file)
	a := p115.APIRequestStats().Total
	check(os.WriteFile(file, data, 0644), "fuse upload")
	if cdn.Load() != 0 {
		t.Fatal("upload unexpectedly downloaded")
	}
	t.Logf("REAL_UPLOAD bytes=%d sha256=%x api_delta=%d cdn_delta=0", len(data), sha, p115.APIRequestStats().Total-a)
	uploaded, ok := v.Lookup(runEntry.ID, "payload.bin")
	if !ok || uploaded.ID <= 0 || uploaded.Size != int64(len(data)) {
		t.Fatal("uploaded index invalid")
	}
	remote, err := cl.RefreshWebList(ctx, runEntry.ID)
	if err != nil {
		t.Fatal("upload cloud verification failed")
	}
	found := false
	for _, e := range remote {
		if e.ID == uploaded.ID && e.Name == "payload.bin" && e.Size == uploaded.Size {
			found = true
		}
	}
	if !found {
		t.Fatal("uploaded cloud object missing")
	}
	// Already indexed readdir/stat/open must not generate cloud or CDN traffic.
	a = p115.APIRequestStats().Total
	c := cdn.Load()
	for i := 0; i < 20; i++ {
		_, err = os.ReadDir(run)
		check(err, "local readdir")
		_, err = os.Stat(file)
		check(err, "local stat")
		fd, e := os.Open(file)
		check(e, "local open")
		fd.Close()
	}
	if p115.APIRequestStats().Total != a || cdn.Load() != c {
		t.Fatal("metadata/open generated outbound requests")
	}
	t.Log("REAL_METADATA repetitions=20 api_delta=0 cdn_delta=0")
	got, err := os.ReadFile(file)
	check(err, "fuse download")
	if !bytes.Equal(got, data) {
		t.Fatal("download content mismatch")
	}
	first := cdn.Load()
	repeatAPI := p115.APIRequestStats().Total
	got, err = os.ReadFile(file)
	check(err, "cached fuse download")
	if !bytes.Equal(got, data) || cdn.Load() != first || p115.APIRequestStats().Total != repeatAPI {
		t.Fatal("cached download mismatch or extra CDN")
	}
	t.Logf("REAL_DOWNLOAD bytes=%d sha256=%x first_cdn_ranges=%d repeat_cdn_delta=0 repeat_api_delta=0", len(got), sha, first)
	renamed := filepath.Join(run, "renamed.bin")
	created = append(created, renamed)
	check(os.Rename(file, renamed), "fuse rename")
	if _, e := os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("old rename path remains")
	}
	renamedEntry, ok := v.Lookup(runEntry.ID, "renamed.bin")
	if !ok || renamedEntry.ID != uploaded.ID {
		t.Fatal("rename changed identity")
	}
	t.Log("REAL_RENAME old=payload.bin new=renamed.bin id_preserved=true")
	if budget.lists.Load() != 0 || v.fullReloads != initialReloads {
		t.Fatal("upload/rename performed listing/reload")
	}
	t.Log("REAL_UPLOAD_RENAME_BUDGET directory_lists=0 full_reloads=0")
	copied := filepath.Join(copyDir, "renamed.bin")
	created = append(created, copied)
	in, err := os.Open(renamed)
	check(err, "copy open source")
	out, err := os.OpenFile(copied, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	check(err, "copy create target")
	a = p115.APIRequestStats().Total
	c = cdn.Load()
	copyBefore := p115.APIRequestStats().ByPath["POST https://webapi.115.com/files/copy"]
	count, err := io.Copy(out, in)
	check(err, "fuse copy_file_range")
	check(out.Close(), "copy flush")
	in.Close()
	copyAfter := p115.APIRequestStats().ByPath["POST https://webapi.115.com/files/copy"]
	if count != int64(len(data)) || copyAfter-copyBefore != 1 || cdn.Load() != c {
		t.Fatal("server-side copy did not avoid content traffic")
	}
	t.Logf("REAL_COPY bytes=%d server_copy_posts=1 api_delta=%d cdn_delta=0 upload_delta=0", count, p115.APIRequestStats().Total-a)
	t.Logf("REAL_COPY_IDENTITY directory_lists=%d targeted_skims=%d targeted_infos=%d full_reloads=%d", budget.lists.Load(), budget.skims.Load(), budget.infos.Load(), v.fullReloads-initialReloads)
	if budget.lists.Load()+budget.skims.Load()+budget.infos.Load() > 1 || v.fullReloads != initialReloads {
		t.Fatal("copy identity over budget")
	}
	got, err = os.ReadFile(copied)
	check(err, "copied content verification")
	if !bytes.Equal(got, data) {
		t.Fatal("copied content mismatch")
	}
	moved := filepath.Join(moveDir, "renamed.bin")
	created = append(created, moved)
	check(os.Rename(renamed, moved), "fuse move")
	if _, e := os.Stat(renamed); !os.IsNotExist(e) {
		t.Fatal("old moved path remains")
	}
	me, _ := v.Lookup(runEntry.ID, "move")
	movedEntry, ok := v.Lookup(me.ID, "renamed.bin")
	if !ok || movedEntry.ID != uploaded.ID {
		t.Fatal("move identity mismatch")
	}
	got, err = os.ReadFile(moved)
	check(err, "moved content verification")
	if !bytes.Equal(got, data) {
		t.Fatal("moved data mismatch")
	}
	t.Log("REAL_MOVE source=renamed.bin destination=move/renamed.bin id_preserved=true hash_match=true")
	// Re-enumerate real cloud parents independently, not only local index.
	copiedParent, _ := v.Lookup(runEntry.ID, "copy")
	for _, parent := range []int64{copiedParent.ID, me.ID} {
		items, e := cl.RefreshWebList(ctx, parent)
		if e != nil {
			t.Fatal("cloud parent verification failed")
		}
		if len(items) != 1 || items[0].Name != "renamed.bin" || items[0].Size != int64(len(data)) {
			t.Fatal("cloud state mismatch")
		}
	}
	check(os.Remove(copied), "fuse unlink copied")
	check(os.Remove(moved), "fuse unlink moved")
	for _, parent := range []int64{copiedParent.ID, me.ID} {
		items, e := cl.RefreshWebList(ctx, parent)
		if e != nil || len(items) != 0 {
			t.Fatal("remote delete verification failed")
		}
	}
	check(os.Remove(copyDir), "fuse rmdir copy")
	check(os.Remove(moveDir), "fuse rmdir move")
	check(os.Remove(run), "fuse rmdir run")
	after, err := cl.RefreshWebList(ctx, testDir.ID)
	if err != nil {
		t.Fatal("final cloud listing failed")
	}
	if realTestFingerprint(after) != fingerprint {
		t.Fatal("/test pre-existing children changed or run directory remains")
	}
	t.Log("REAL_DELETE files=2 directories=3 cloud_reenumeration=empty test_initial_children=unchanged")
	if err = mount.Unmount(); err != nil {
		t.Fatal(err)
	}
	mount.Wait()
	t.Log("REAL_FUSE_OK upload=PASS download=PASS rename=PASS copy=PASS move=PASS delete=PASS cleanup=PASS unmount=PASS")
}
