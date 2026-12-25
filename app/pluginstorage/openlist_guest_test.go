package pluginstorage

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/accounts"
	"flowpan/app/medialibrary"
	"flowpan/app/pluginapi"
	"flowpan/app/pluginruntime"
	"flowpan/app/plugins"
	"flowpan/app/service"
	"flowpan/app/storage"
)

var openlistGuest struct {
	sync.Once
	Archive []byte
	Err     error
}

func openlistArchive(t *testing.T) []byte {
	t.Helper()
	openlistGuest.Do(func() {
		if archive := os.Getenv("FLOWPAN_OPENLIST_PACKAGE"); archive != "" {
			openlistGuest.Archive, openlistGuest.Err = os.ReadFile(archive)
			return
		}
		root, e := filepath.Abs("../..")
		if e != nil {
			openlistGuest.Err = e
			return
		}
		goexe := filepath.Join(runtime.GOROOT(), "bin", "go")
		if runtime.GOOS == "windows" {
			goexe += ".exe"
		}
		output := filepath.Join(t.TempDir(), "openlist.wasm")
		cmd := exec.Command(goexe, "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", output, "./plugins/storage/openlist")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
		if b, e := cmd.CombinedOutput(); e != nil {
			openlistGuest.Err = errors.New(string(b))
			return
		}
		module, e := os.ReadFile(output)
		if e != nil {
			openlistGuest.Err = e
			return
		}
		manifest, e := os.ReadFile(filepath.Join(root, "plugins/storage/openlist/manifest.json"))
		if e != nil {
			openlistGuest.Err = e
			return
		}
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create("manifest.json")
		_, _ = w.Write(manifest)
		w, _ = z.Create("plugin.wasm")
		_, _ = w.Write(module)
		openlistGuest.Err = z.Close()
		openlistGuest.Archive = b.Bytes()
	})
	if openlistGuest.Err != nil {
		t.Fatal(openlistGuest.Err)
	}
	return openlistGuest.Archive
}

func TestOpenListRealWASMContainer(t *testing.T) {
	endpoint := os.Getenv("FLOWPAN_OPENLIST_URL")
	secretFile := os.Getenv("FLOWPAN_OPENLIST_SECRETS")
	if endpoint == "" || secretFile == "" {
		t.Skip("set FLOWPAN_OPENLIST_URL and FLOWPAN_OPENLIST_SECRETS for the disposable OpenList fixture")
	}
	ctx := context.Background()
	var secrets struct {
		Password string `json:"password"`
		Token    string `json:"token"`
	}
	b, err := os.ReadFile(secretFile)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &secrets); err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	var renameCount, lists atomic.Int32
	var loseRename atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/openlist/") {
			http.NotFound(w, r)
			return
		}
		upstream := r.Clone(r.Context())
		upstream.URL.Scheme = target.Scheme
		upstream.URL.Host = target.Host
		upstream.URL.Path = strings.TrimPrefix(r.URL.Path, "/openlist")
		upstream.URL.RawPath = ""
		upstream.Host = target.Host
		upstream.RequestURI = ""
		if upstream.URL.Path == "/api/fs/rename" {
			renameCount.Add(1)
		}
		if upstream.URL.Path == "/api/fs/list" {
			lists.Add(1)
		}
		res, e := http.DefaultClient.Do(upstream)
		if e != nil {
			http.Error(w, "fixture upstream", 502)
			return
		}
		defer res.Body.Close()
		for k, vs := range res.Header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		if upstream.URL.Path == "/api/fs/rename" && loseRename.CompareAndSwap(true, false) {
			w.Header().Del("Content-Length")
			_, _ = io.Copy(io.Discard, res.Body)
			_, _ = w.Write([]byte("lost receipt"))
			return
		}
		w.WriteHeader(res.StatusCode)
		_, _ = io.Copy(w, res.Body)
	}))
	defer proxy.Close()
	storeDir := t.TempDir()
	store, err := plugins.Open(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err = store.InitExtensions(ctx); err != nil {
		t.Fatal(err)
	}
	runner := &pluginruntime.Runner{Store: store}
	if _, err = store.ImportPackage(ctx, openlistArchive(t), func(i plugins.Installation, _ string) error {
		result, e := runner.Run(ctx, i, pluginapi.Request{}, "health")
		if e == nil && result.Failed {
			return errors.New(result.Message)
		}
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if err = store.SetInstallationEnabled(ctx, "storage-openlist", true); err != nil {
		t.Fatal(err)
	}
	h := &Host{Store: store, Execute: func(ctx context.Context, i plugins.Installation, r pluginapi.Request) (pluginapi.Result, error) {
		return runner.Run(ctx, i, r, "storage")
	}}
	app, err := service.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Sync(ctx, app); err != nil {
		t.Fatal(err)
	}
	d := h.bound["storage-openlist"]
	if d == nil {
		t.Fatal("provider not registered")
	}
	configure := func(mode, root string) account {
		t.Helper()
		v, e := d.Create(ctx, accounts.CreateOptions{Name: "同名账号"})
		if e != nil {
			t.Fatal(e)
		}
		settings := map[string]any{"endpoint": proxy.URL + "/openlist", "auth_mode": mode, "root": root, "username": "admin", "password": secrets.Password, "token": secrets.Token}
		raw, _ := json.Marshal(settings)
		if e = d.Configure(ctx, v.Ref, raw); e != nil {
			t.Fatal("configure", e)
		}
		a, e := d.load(ctx, v.ID)
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	a := configure("password", "/media")
	other := configure("token", "/media/音频")
	if d.source(a).ID == d.source(other).ID || a.RootID == other.RootID {
		t.Fatal("accounts or roots not isolated")
	}
	f, err := d.open(ctx, d.source(a))
	if err != nil {
		t.Fatal(err)
	}
	otherFiles, err := d.open(ctx, d.source(other))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = otherFiles.Stat(ctx, otherFiles.Ref(a.RootID)); err == nil {
		t.Fatal("cross-account reference was accepted")
	}
	find := func(parent storage.Ref, name string) storage.Entry {
		t.Helper()
		p, e := f.List(ctx, parent, storage.ListOptions{Limit: 100})
		if e != nil {
			t.Fatal(e)
		}
		for _, v := range p.Items {
			if v.Name == name {
				return v
			}
		}
		t.Fatalf("entry %q absent", name)
		return storage.Entry{}
	}
	root := f.Ref(a.RootID)
	videoDir := find(root, "视频")
	audioDir := find(root, "音频")
	paging := find(root, "分页")
	before := lists.Load()
	page, err := f.List(ctx, paging.Ref, storage.ListOptions{Limit: 7})
	if err != nil || len(page.Items) != 7 || !page.HasMore || lists.Load() != before+1 {
		t.Fatal("first page", page, err)
	}
	seen := map[string]bool{}
	for {
		for _, e := range page.Items {
			if seen[e.Ref.ObjectID] {
				t.Fatal("duplicate pagination item")
			}
			seen[e.Ref.ObjectID] = true
		}
		if !page.HasMore {
			break
		}
		page, err = f.List(ctx, paging.Ref, storage.ListOptions{Limit: 7, Cursor: page.NextCursor})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 23 {
		t.Fatal("pagination total", len(seen))
	}
	offset, err := f.List(ctx, paging.Ref, storage.ListOptions{Limit: 7, Offset: 3})
	if err != nil || len(offset.Items) != 7 {
		t.Fatal("unaligned offset", offset, err)
	}
	video := find(videoDir.Ref, "电影 #1 + 100%.mp4")
	read, err := f.Open(ctx, video.Ref, storage.ReadOptions{Offset: 257, Length: 1024})
	if err != nil {
		t.Fatal("range", err)
	}
	content, err := io.ReadAll(read.Body)
	_ = read.Body.Close()
	if err != nil || len(content) != 1024 || content[0] != 1 || content[1023] != 0 {
		t.Fatal("range bytes", len(content), err)
	}
	link, err := f.Link(ctx, video.Ref, storage.ReadOptions{})
	if err != nil || strings.Contains(link.URL, secrets.Token) || len(link.Headers) != 0 || !strings.Contains(link.URL, "/openlist/p/") {
		t.Fatal("playback link", err)
	}
	audio := find(audioDir.Ref, "鬼抬棺-苗棋淼-第001集.m4a")
	read, err = f.Open(ctx, audio.Ref, storage.ReadOptions{Offset: 0, Length: 27})
	if err != nil {
		t.Fatal("audiobook read", err)
	}
	audioData, _ := io.ReadAll(read.Body)
	_ = read.Body.Close()
	if string(audioData) != "flowpan-openlist-audio-fixture"[:27] {
		t.Fatalf("audio bytes %q", audioData)
	}
	work, err := f.Mkdir(ctx, root, fmt.Sprintf("回归-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatal("mkdir", err)
	}
	defer func() { _ = f.Delete(ctx, []storage.Ref{work.Ref}) }()
	dest, err := f.Mkdir(ctx, work.Ref, "目标")
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(t.TempDir(), "upload.bin")
	payload := bytes.Repeat([]byte("真实上传-OpenList-"), 8192)
	if err = os.WriteFile(local, payload, 0600); err != nil {
		t.Fatal(err)
	}
	var checkpoint storage.Checkpoint
	var progress int64
	uploaded, err := f.Upload(ctx, work.Ref, storage.UploadOptions{LocalPath: local, Name: "上传 #+%.bin", Size: int64(len(payload)), Persist: func(cp storage.Checkpoint) error { checkpoint = cp; return nil }, Progress: func(done, total int64) { progress = done }})
	if err != nil || progress != int64(len(payload)) || len(checkpoint.Data) == 0 {
		t.Fatal("stream upload", err, progress)
	}
	read, err = f.Open(ctx, uploaded.Entry.Ref, storage.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	content, _ = io.ReadAll(read.Body)
	_ = read.Body.Close()
	if !bytes.Equal(payload, content) {
		t.Fatal("upload content differs")
	}
	loseRename.Store(true)
	count := renameCount.Load()
	if err = f.Rename(ctx, uploaded.Entry.Ref, "回执丢失.bin"); err == nil {
		t.Fatal("lost receipt incorrectly reported success")
	}
	if err = f.Rename(ctx, uploaded.Entry.Ref, "回执丢失.bin"); err != nil {
		t.Fatal("recover rename receipt", err)
	}
	if renameCount.Load() != count+1 {
		t.Fatal("unknown write was replayed")
	}
	if err = f.Move(ctx, []storage.Ref{uploaded.Entry.Ref}, dest.Ref); err != nil {
		t.Fatal("move", err)
	}
	renamed, err := f.Stat(ctx, uploaded.Entry.Ref)
	if err != nil || renamed.Name != "回执丢失.bin" || renamed.ParentID != dest.Ref.ObjectID {
		t.Fatal("stable ref after move", renamed, err)
	}
	if err = f.Copy(ctx, []storage.Ref{uploaded.Entry.Ref}, work.Ref); err != nil {
		t.Fatal("copy task", err)
	}
	if err = f.Rename(ctx, dest.Ref, "目标已改名"); err != nil {
		t.Fatal("directory rename", err)
	}
	if nested, e := f.Stat(ctx, uploaded.Entry.Ref); e != nil || nested.Path != work.Path+"/目标已改名/回执丢失.bin" {
		t.Fatal("descendant reference", nested, e)
	}
	if _, err = f.Upload(ctx, work.Ref, storage.UploadOptions{LocalPath: local, Name: "回执丢失.bin", Size: int64(len(payload))}); err == nil {
		t.Fatal("existing file overwritten")
	}
	if _, err = app.StorageSourcesContext(ctx); err != nil {
		t.Fatal(err)
	}
	volume, err := app.NewSourceFuseVolume(service.FuseConfig{Enabled: true, Writable: true, SourceID: d.source(a).ID, RootID: work.Ref.ObjectID, PanPath: work.Path, Mountpoint: "/mnt/openlist-fixture", DiskCacheDisabled: true})
	if err != nil {
		t.Fatal("FUSE preflight", err)
	}
	defer volume.CancelReads()
	if err = volume.Initialize(ctx); err != nil {
		t.Fatal("FUSE initialize", err)
	}
	fuseFile, ok := volume.Lookup(volume.Root().ID, "回执丢失.bin")
	if !ok {
		t.Fatal("FUSE lookup")
	}
	buf := make([]byte, 128)
	n, err := volume.Read(ctx, fuseFile.ID, buf, 10)
	if err != nil || n != 128 || !bytes.Equal(buf, payload[10:138]) {
		t.Fatal("FUSE Range read", n, err)
	}
	if err = volume.RenameEntry(ctx, fuseFile.ID, volume.Root().ID, "FUSE改名.bin"); err != nil {
		t.Fatal("FUSE rename", err)
	}
	source := d.source(a)
	mediaFiles, err := app.StorageFiles(ctx, source.ID)
	if err != nil {
		t.Fatal("media source", err)
	}
	mediaPage, err := mediaFiles.List(ctx, videoDir.Ref, storage.ListOptions{Limit: 100})
	if err != nil || mediaPage.HasMore {
		t.Fatal("media directory listing", mediaPage, err)
	}
	entries := make([]medialibrary.CloudEntry, 0, len(mediaPage.Items))
	for _, entry := range mediaPage.Items {
		if !entry.IsDir {
			entries = append(entries, medialibrary.CloudEntry{Entry: entry, Relative: entry.Name})
		}
	}
	items, err := medialibrary.BuildCloudCatalog(medialibrary.Library{ID: "movies", Name: "视频", Collection: "movies",
		SourceID: source.ID, RootID: videoDir.Ref.ObjectID, RootPath: "/视频"}, entries)
	if err != nil || len(items) != 1 || items[0].Source.ObjectID != video.Ref.ObjectID || items[0].Source.StorageID != source.ID {
		t.Fatal("OpenList media catalog", items, err)
	}
	playback, err := mediaFiles.Open(ctx, mediaFiles.Ref(items[0].Source.ObjectID), storage.ReadOptions{Offset: 257, Length: 128})
	if err != nil {
		t.Fatal("media playback read", err)
	}
	playBytes, err := io.ReadAll(playback.Body)
	closeErr := playback.Body.Close()
	if err != nil || closeErr != nil || !bytes.Equal(playBytes, content[:128]) {
		t.Fatal("media playback range", len(playBytes), err, closeErr)
	}
	settings, err := d.Settings(ctx, d.view(a).Ref)
	if err != nil {
		t.Fatal(err)
	}
	redacted, _ := json.Marshal(settings)
	if bytes.Contains(redacted, []byte(secrets.Password)) || bytes.Contains(redacted, []byte(secrets.Token)) {
		t.Fatal("credential leak")
	}
	// Reopen SQLite and the runtime to verify persisted references after restart.
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = plugins.Open(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	runner.Store = store
	h.Store = store
	fresh, err := d.load(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := d.open(ctx, d.source(fresh))
	if err != nil {
		t.Fatal(err)
	}
	if entry, e := reopened.Stat(ctx, uploaded.Entry.Ref); e != nil || entry.ParentID != dest.Ref.ObjectID {
		t.Fatal("restart reference persistence", entry, e)
	}
	if err = reopened.Delete(ctx, []storage.Ref{uploaded.Entry.Ref}); err != nil {
		t.Fatal("delete", err)
	}
	if _, err = reopened.Stat(ctx, uploaded.Entry.Ref); err == nil {
		t.Fatal("deleted reference resolved")
	}
	if err = store.SetInstallationEnabled(ctx, "storage-openlist", false); err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.List(ctx, root, storage.ListOptions{}); err == nil {
		t.Fatal("disabled plugin remained active")
	}
	_ = store.SetInstallationEnabled(ctx, "storage-openlist", true)
	t.Log("OPENLIST_REAL_WASM_OK password_login=passed token_login=passed prefix=passed accounts=isolated paging=23 range=1024 playback_link=passed audiobook=passed upload=byte_equal progress=passed unknown_receipt=submitted_once copy_task=completed rename_move=stable subtree=stable restart=persisted fuse_read_write=passed secrets=redacted disable=effective")
}
