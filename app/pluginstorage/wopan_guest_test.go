package pluginstorage

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"flowpan/app/accounts"
	"flowpan/app/pluginapi"
	"flowpan/app/pluginruntime"
	"flowpan/app/plugins"
	"flowpan/app/service"
	"flowpan/app/storage"
	"flowpan/tests/wopanfixture"
)

var wopanGuest struct {
	sync.Once
	Archive []byte
	Err     error
}

func wopanArchive(t *testing.T) []byte {
	t.Helper()
	wopanGuest.Do(func() {
		if archive := os.Getenv("FLOWPAN_WOPAN_PACKAGE"); archive != "" {
			wopanGuest.Archive, wopanGuest.Err = os.ReadFile(archive)
			return
		}
		root, e := filepath.Abs("../..")
		if e != nil {
			wopanGuest.Err = e
			return
		}
		goexe := filepath.Join(runtime.GOROOT(), "bin", "go")
		if runtime.GOOS == "windows" {
			goexe += ".exe"
		}
		output := filepath.Join(t.TempDir(), "wopan.wasm")
		cmd := exec.Command(goexe, "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", output, "./plugins/storage/wopan")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
		if b, e := cmd.CombinedOutput(); e != nil {
			wopanGuest.Err = errors.New(string(b))
			return
		}
		module, e := os.ReadFile(output)
		if e != nil {
			wopanGuest.Err = e
			return
		}
		manifest, e := os.ReadFile(filepath.Join(root, "plugins/storage/wopan/manifest.json"))
		if e != nil {
			wopanGuest.Err = e
			return
		}
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create("manifest.json")
		_, _ = w.Write(manifest)
		w, _ = z.Create("plugin.wasm")
		_, _ = w.Write(module)
		wopanGuest.Err = z.Close()
		wopanGuest.Archive = b.Bytes()
	})
	if wopanGuest.Err != nil {
		t.Fatal(wopanGuest.Err)
	}
	return wopanGuest.Archive
}
func wopanTestDriver(t *testing.T, srv *wopanfixture.Server) (*driver, *service.Flowpan) {
	t.Helper()
	ctx := context.Background()
	store, err := plugins.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err = store.InitExtensions(ctx); err != nil {
		t.Fatal(err)
	}
	// Reuse the compiled storage module as the production host does. Each call
	// still gets a new guest and must recover its state from the checkpoint.
	cache, err := pluginruntime.NewWASMCompilationCache("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close(ctx) })
	modules := &pluginruntime.StorageModules{}
	t.Cleanup(modules.Close)
	runner := &pluginruntime.Runner{Store: store, Client: srv.Client(), CompilationCache: cache, StorageModules: modules}
	_, err = store.ImportPackage(ctx, wopanArchive(t), func(i plugins.Installation, _ string) error {
		res, err := runner.Run(ctx, i, pluginapi.Request{}, "health")
		if err == nil && res.Failed {
			return errors.New(res.Message)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetInstallationEnabled(ctx, "storage-wopan", true); err != nil {
		t.Fatal(err)
	}
	h := &Host{Store: store, Client: srv.Client(), Execute: func(ctx context.Context, i plugins.Installation, r pluginapi.Request) (pluginapi.Result, error) {
		return runner.Run(ctx, i, r, "storage")
	}}
	f, err := service.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Sync(ctx, f); err != nil {
		t.Fatal(err)
	}
	d := h.bound["storage-wopan"]
	if d == nil {
		t.Fatal("Wopan not dynamically registered")
	}
	return d, f
}
func configureWopan(t *testing.T, d *driver, srv *wopanfixture.Server, token, refresh string) account {
	t.Helper()
	ctx := context.Background()
	v, err := d.Create(ctx, accounts.CreateOptions{Name: "联通测试账号"})
	if err != nil {
		t.Fatal(err)
	}
	srv.SetQRAccount(token, refresh)
	pending, _, err := d.Begin(ctx, v.Ref, accounts.LoginOptions{Method: "qrcode"})
	if err != nil {
		t.Fatal(err)
	}
	srv.SetQRState(3)
	if state, e := pending.Poll(ctx); e != nil || state != accounts.Confirmed {
		t.Fatal(state, e)
	}
	if err = pending.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := d.load(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func TestWopanRealWASMLifecycle(t *testing.T) {
	ctx := context.Background()
	srv := wopanfixture.New()
	defer srv.Close()
	d, app := wopanTestDriver(t, srv)
	for _, p := range app.StorageProviders() {
		if p.ID == "wopan" {
			goto registered
		}
	}
	t.Fatal("native provider missing")
registered:
	a := configureWopan(t, d, srv, wopanfixture.TokenA, "refresh-a")
	b := configureWopan(t, d, srv, wopanfixture.TokenB, "refresh-b")
	if a.Identity != "uid-a" || b.Identity != "uid-b" || d.source(a).ID == d.source(b).ID {
		t.Fatal("account identities not isolated")
	}
	f, err := d.open(ctx, d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	before := srv.Count("QueryAllFiles")
	page, err := f.List(ctx, f.Ref(a.RootID), storage.ListOptions{Limit: 2, Asc: true})
	if err != nil || len(page.Items) != 2 || srv.Count("QueryAllFiles") != before+1 {
		t.Fatalf("single-page list: %+v %v", page, err)
	}
	movie := page.Items[1]
	if movie.IsDir || movie.Name != "测试影片.mkv" {
		t.Fatal(movie)
	}
	read, err := f.Open(ctx, movie.Ref, storage.ReadOptions{Offset: 2, Length: 4})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(read.Body)
	_ = read.Body.Close()
	if string(data) != "2345" {
		t.Fatalf("range=%q", data)
	}
	before = srv.Count("QueryAllFiles")
	link, err := f.Link(ctx, movie.Ref, storage.ReadOptions{})
	if err != nil || link.URL != "https://tjdownload.pan.wo.cn/download?sig=fake%2B%2F%3D" || srv.Count("QueryAllFiles") != before {
		t.Fatalf("signed link rewrite or listing overhead: %v %v", link, err)
	}
	dir, err := f.Mkdir(ctx, page.Items[0].Ref, "新建目录")
	if err != nil {
		t.Fatal(err)
	}
	if dir.ParentID != page.Items[0].Ref.ObjectID {
		t.Fatal("nested parent changed", dir)
	}
	if err = f.Rename(ctx, movie.Ref, "重命名影片.mkv"); err != nil {
		t.Fatal(err)
	}
	renamed, err := f.Stat(ctx, movie.Ref)
	if err != nil || renamed.Name != "重命名影片.mkv" {
		t.Fatal(renamed, err)
	}
	// A directory's parent reference remains the same object at arbitrary depth.
	if _, err = f.Stat(ctx, f.Ref(dir.ParentID)); err != nil {
		t.Fatalf("nested parent stat: %v", err)
	}
	srv.SetExpired()
	if _, err = f.List(ctx, f.Ref(a.RootID), storage.ListOptions{Limit: 200}); err != nil {
		t.Fatal(err)
	}
	fresh, err := d.load(ctx, a.ID)
	if err != nil || !bytes.Contains(fresh.Credentials, []byte(wopanfixture.TokenNew)) || fresh.Revision != a.Revision {
		t.Fatal("rotation persistence", fresh, err)
	}
	renewals := srv.Count("AppRefreshToken")
	if _, err = f.List(ctx, f.Ref(a.RootID), storage.ListOptions{Limit: 200}); err != nil || srv.Count("AppRefreshToken") != renewals {
		t.Fatal("repeated refresh", err)
	}
	// Read persisted credentials through a fresh host/driver, like after restart.
	other := &driver{host: &Host{Store: d.host.Store, Execute: d.host.Execute, Client: d.host.Client}, installation: d.installation, definition: d.definition, revision: d.revision}
	restored, _ := other.load(ctx, a.ID)
	reopened, err := other.open(ctx, other.source(restored))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.List(ctx, reopened.Ref(restored.RootID), storage.ListOptions{}); err != nil || srv.Count("AppRefreshToken") != renewals {
		t.Fatal("restart lost tokens", err)
	}
	settings, _ := d.Settings(ctx, d.view(fresh).Ref)
	raw, _ := json.Marshal(settings)
	if bytes.Contains(raw, []byte(wopanfixture.TokenA)) || bytes.Contains(raw, []byte(wopanfixture.TokenNew)) {
		t.Fatal("token exposed in native settings")
	}
	// Both credentials and the native provider disappear from active discovery.
	if err = d.host.Store.SetInstallationEnabled(ctx, "storage-wopan", false); err != nil {
		t.Fatal(err)
	}
	if err = d.host.Sync(ctx, app); err != nil {
		t.Fatal(err)
	}
	if _, err = f.List(ctx, f.Ref(a.RootID), storage.ListOptions{}); err == nil {
		t.Fatal("disabled plugin handle still usable")
	}
	if err = srv.Check(); err != nil {
		t.Fatal(err)
	}
	t.Log("WOPAN_REAL_WASM_OK native_registration=dynamic accounts=isolated list_requests=1_per_page range=2345 rotation=persisted restart=retained disable=effective")
}
func TestWopanRealWASMQRAndPagination(t *testing.T) {
	ctx := context.Background()
	srv := wopanfixture.New()
	defer srv.Close()
	d, _ := wopanTestDriver(t, srv)
	v, err := d.Create(ctx, accounts.CreateOptions{Name: "扫码账号"})
	if err != nil {
		t.Fatal(err)
	}
	beforeQR := srv.Count("/wohome/open/v1/QRCode/generate")
	if _, _, err = d.Begin(ctx, v.Ref, accounts.LoginOptions{Method: "token"}); !errors.Is(err, accounts.ErrUnsupported) {
		t.Fatal("manual login remained available", err)
	}
	if err = d.Configure(ctx, v.Ref, json.RawMessage(`{"access_token":"manual-token"}`)); err == nil {
		t.Fatal("manual credential fields remained available")
	}
	if srv.Count("/wohome/open/v1/QRCode/generate") != beforeQR {
		t.Fatal("rejected manual login requested QR API")
	}
	pending, qr, err := d.Begin(ctx, v.Ref, accounts.LoginOptions{Method: "qrcode"})
	if err != nil || qr != wopanfixture.PNG {
		t.Fatalf("QR image: %v %q", err, qr)
	}
	if state, e := pending.Poll(ctx); e != nil || state != accounts.Waiting {
		t.Fatal(state, e)
	}
	srv.SetQRState(2)
	if state, e := pending.Poll(ctx); e != nil || state != accounts.Scanned {
		t.Fatal(state, e)
	}
	srv.SetQRState(3)
	if state, e := pending.Poll(ctx); e != nil || state != accounts.Confirmed {
		t.Fatal(state, e)
	}
	if err = pending.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ := d.load(ctx, v.ID)
	if a.Identity != "uid-a" {
		t.Fatal(a.Identity)
	}
	f, err := d.open(ctx, d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	srv.Fill(501)
	before := srv.Count("QueryAllFiles")
	page, err := f.List(ctx, f.Ref(a.RootID), storage.ListOptions{Limit: 500, Asc: true})
	if err != nil || len(page.Items) != 500 || !page.HasMore || page.NextCursor == "" {
		t.Fatalf("page1: %d %v", len(page.Items), err)
	}
	next, err := f.List(ctx, f.Ref(a.RootID), storage.ListOptions{Limit: 500, Asc: true, Cursor: page.NextCursor})
	if err != nil || len(next.Items) != 1 || next.HasMore || srv.Count("QueryAllFiles")-before != 2 {
		t.Fatalf("page2: %+v %v requests=%d", next, err, srv.Count("QueryAllFiles")-before)
	}
	if err = srv.Check(); err != nil {
		t.Fatal(err)
	}
	t.Log("WOPAN_QR_PAGINATION_OK qr=png waiting=scanned=confirmed files=501 listing_requests=2")
}
func TestWopanRealWASMUpload(t *testing.T) {
	ctx := context.Background()
	srv := wopanfixture.New()
	defer srv.Close()
	d, _ := wopanTestDriver(t, srv)
	a := configureWopan(t, d, srv, wopanfixture.TokenA, "refresh-a")
	f, err := d.open(ctx, d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "audio.m4a")
	data := bytes.Repeat([]byte("a"), (16<<20)+7)
	digest := sha256.Sum256(data)
	hashes := []storage.Hash{{Algorithm: "sha256", Value: hex.EncodeToString(digest[:])}}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var saved storage.Checkpoint
	checkpoints := 0
	var progress int64
	options := storage.UploadOptions{LocalPath: path, Name: "测试上传.m4a", Size: int64(len(data)), Persist: func(cp storage.Checkpoint) error { saved = cp; checkpoints++; return nil }, Progress: func(done, total int64) {
		if done < progress || done > total {
			t.Errorf("invalid progress %d -> %d/%d", progress, done, total)
		}
		progress = done
	}}
	uploaded, err := f.Upload(ctx, f.Ref(a.RootID), options)
	if err != nil || uploaded.Reused || uploaded.Entry.Size != int64(len(data)) {
		t.Fatal(uploaded, err)
	}
	parts, n := srv.Counts()
	if parts != 3 || n != int64(len(data)) || progress != n || checkpoints != 5 {
		t.Fatal("stream stats", parts, n, progress, checkpoints)
	}
	if IsQuickCheckpoint(&saved, options.Name, options.Size, hashes) {
		t.Fatal("accepted upload offered for replacement")
	}
	verifyResume := func(want storage.UploadResult) {
		t.Helper()
		before := srv.Count("/openapi/transfer/quickTransfer")
		var receipt uploadCheckpoint
		if err := json.Unmarshal(saved.Data, &receipt); err != nil || bytes.Contains(receipt.Provider, []byte(wopanfixture.TokenA)) {
			t.Fatal("invalid receipt or retained upload token")
		}
		resume := options
		resume.Resume = &saved
		resume.Persist = func(storage.Checkpoint) error { return errors.New("verification must not plan new writes") }
		got, err := f.Upload(ctx, f.Ref(a.RootID), resume)
		if err != nil || got.Entry.Ref != want.Entry.Ref || got.Reused != want.Reused {
			t.Fatal("receipt verification failed", err)
		}
		if p, _ := srv.Counts(); p != parts || srv.Count("/openapi/transfer/quickTransfer") != before {
			t.Fatal("receipt verification replayed upload")
		}
	}
	verifyResume(uploaded)
	srv.SetQuick("0000", true)
	options.Name = "秒传.m4a"
	progress = 0
	quick, err := f.Upload(ctx, f.Ref(a.RootID), options)
	if err != nil || !quick.Reused {
		t.Fatal(quick, err)
	}
	verifyResume(quick)
	if p, _ := srv.Counts(); p != parts {
		t.Fatal("quick hit uploaded bytes")
	}
	srv.SetQuick("2001", false)
	options.Name = "配额不足.m4a"
	progress = 0
	if _, err = f.Upload(ctx, f.Ref(a.RootID), options); err == nil {
		t.Fatal("quota allowed upload")
	}
	if p, _ := srv.Counts(); p != parts {
		t.Fatal("quota uploaded bytes")
	}
	if !IsQuickCheckpoint(&saved, options.Name, options.Size, hashes) ||
		IsQuickCheckpoint(&saved, options.Name+"other", options.Size, hashes) ||
		IsQuickCheckpoint(&saved, options.Name, options.Size+1, hashes) ||
		IsQuickCheckpoint(&saved, options.Name, options.Size, []storage.Hash{{Algorithm: "sha256", Value: strings.Repeat("0", 64)}}) {
		t.Fatal("incorrect binding of pre-quick checkpoint")
	}
	beforeQuick := srv.Count("/openapi/transfer/quickTransfer")
	old := options
	old.Resume = &saved
	if _, err = f.Upload(ctx, f.Ref(a.RootID), old); err == nil || !strings.Contains(err.Error(), "秒传回执未确认") ||
		srv.Count("/openapi/transfer/quickTransfer") != beforeQuick {
		t.Fatal("ordinary resume replayed an ambiguous quick transfer", err)
	}
	srv.SetQuick("0000", false)
	srv.SetFailFinal()
	options.Name = "未知回执.m4a"
	progress = 0
	if _, err = f.Upload(ctx, f.Ref(a.RootID), options); err == nil {
		t.Fatal("unknown receipt reported success")
	}
	if IsQuickCheckpoint(&saved, options.Name, options.Size, hashes) {
		t.Fatal("ambiguous final part offered for replacement")
	}
	parts, _ = srv.Counts()
	quickCalls := srv.Count("/openapi/transfer/quickTransfer")
	options.Resume = &saved
	progress = 0
	if _, err = f.Upload(ctx, f.Ref(a.RootID), options); err == nil || !strings.Contains(err.Error(), "回执未确认") {
		t.Fatal("unknown write replay", err)
	}
	if p, _ := srv.Counts(); p != parts || srv.Count("/openapi/transfer/quickTransfer") != quickCalls {
		t.Fatal("unknown write replayed")
	}
	// The pre-quick checkpoint must be durable before even a metadata write.
	options.Resume = nil
	options.Name = "保存失败.m4a"
	options.Persist = func(storage.Checkpoint) error { return errors.New("fixture checkpoint save failed") }
	if _, err = f.Upload(ctx, f.Ref(a.RootID), options); err == nil || !strings.Contains(err.Error(), "checkpoint save failed") {
		t.Fatal("checkpoint persistence failure ignored", err)
	}
	if p, _ := srv.Counts(); p != parts || srv.Count("/openapi/transfer/quickTransfer") != quickCalls {
		t.Fatal("write happened before checkpoint persistence")
	}
	if err = srv.Check(); err != nil {
		t.Fatal(err)
	}
	t.Log("WOPAN_UPLOAD_OK bytes=16777223 parts=3 checkpoints=5 progress=100% quick=zero_bytes quota=zero_bytes receipt_resume=read_only unknown_receipt=no_replay persist_failure=zero_writes")
}

func TestWopanRealWASMUploadQuick1009Fallback(t *testing.T) {
	ctx := t.Context()
	srv := wopanfixture.New()
	defer srv.Close()
	d, _ := wopanTestDriver(t, srv)
	a := configureWopan(t, d, srv, wopanfixture.TokenA, "refresh-a")
	f, err := d.open(ctx, d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	root := f.Ref(a.RootID)
	const name = "사랑하는 마음 ♥︎ 夜のしずく.flac"
	const size = (178*(1<<20) + 5) / 10 // 17.8 MiB
	const quick = "/openapi/transfer/quickTransfer"
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), size), 0600); err != nil {
		t.Fatal(err)
	}
	options := storage.UploadOptions{
		LocalPath: path, Name: name, Size: size,
		Persist: func(storage.Checkpoint) error { return nil },
	}
	srv.SetQuick("1009", false)
	before := srv.Count("QueryAllFiles")
	uploaded, err := f.Upload(ctx, root, options)
	if err != nil || uploaded.Reused || uploaded.Entry.Name != name || uploaded.Entry.Size != size || uploaded.Entry.Ref.ObjectID == "" {
		t.Fatalf("1009 fallback: %+v, err=%v", uploaded, err)
	}
	parts, n := srv.Counts()
	if calls, lists := srv.Count(quick), srv.Count("QueryAllFiles")-before; calls != 1 || parts != 3 || n != size || lists < 3 {
		t.Fatalf("1009 fallback: quick=%d parts=%d bytes=%d listings=%d", calls, parts, n, lists)
	}

	// The first successful upload is now visible in the target directory.
	for _, tc := range []struct{ code, name string }{
		{"1009", name},
		{"2001", "配额不足.flac"},
	} {
		srv.SetQuick(tc.code, false)
		options.Name = tc.name
		calls := srv.Count(quick)
		if _, err := f.Upload(ctx, root, options); err == nil || (tc.code == "1009" && !strings.Contains(err.Error(), "同名")) {
			t.Fatalf("expected upload rejection for %s, got %v", tc.code, err)
		}
		if p, b := srv.Counts(); p != parts || b != n || srv.Count(quick) != calls+1 {
			t.Fatalf("unexpected writes for %s: quick=%d parts=%d bytes=%d", tc.code, srv.Count(quick)-calls, p-parts, b-n)
		}
	}
	if err := srv.Check(); err != nil {
		t.Fatal(err)
	}
	t.Logf("WOPAN_1009_FALLBACK_OK bytes=%d parts=%d quick=1 duplicate=blocked quota=blocked", n, parts)
}
