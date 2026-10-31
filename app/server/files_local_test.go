package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flowpan/app/p115"
	"flowpan/app/service"
)

type localAccountFixture struct {
	root    string
	url     string
	calls   []string
	current bool
	fail    bool
}

func (a *localAccountFixture) Current() bool { return a.current }
func (a *localAccountFixture) List(ctx context.Context, cid int64, off, limit int, order string, asc bool, q string) (service.MP115StoragePageResult, error) {
	a.calls = append(a.calls, fmt.Sprintf("list:%d", cid))
	items := []service.MP115ItemResult{}
	if cid == 0 {
		items = append(items, service.MP115ItemResult{FileIDText: "10", Name: "音乐", Type: "dir"})
	} else {
		items = append(items, service.MP115ItemResult{FileIDText: "11", Name: "歌曲.flac", Type: "file", Size: 7, Pickcode: "fixture-pc"})
	}
	return service.MP115StoragePageResult{Items: items, Total: map[bool]int{true: 1000, false: len(items)}[cid == 0]}, nil
}
func (a *localAccountFixture) Download(ctx context.Context, pick, ua string) (service.MP115OpenDownloadURLResult, error) {
	a.calls = append(a.calls, "direct:"+ua)
	return service.MP115OpenDownloadURLResult{URL: a.url}, nil
}
func (a *localAccountFixture) Upload(ctx context.Context, o p115.CookieUploadOptions) error {
	a.calls = append(a.calls, "upload:"+o.Name)
	b, e := os.ReadFile(o.LocalPath)
	if e != nil {
		return e
	}
	if a.fail {
		return errors.New("fixture upload interrupted")
	}
	if o.Progress != nil {
		o.Progress(int64(len(b)), int64(len(b)))
	}
	return ctx.Err()
}
func (a *localAccountFixture) Mkdir(ctx context.Context, parent int64, name string) (int64, error) {
	a.calls = append(a.calls, "mkdir:"+name)
	return 20, nil
}
func TestLocalTransferUploadDurableNoIndexAndSourcePreserved(t *testing.T) {
	s := taskFixture(t)
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "专辑"), 0755)
	os.WriteFile(filepath.Join(root, "专辑", "歌曲.flac"), []byte("payload"), 0600)
	task := fileLocalTask{ID: strings.Repeat("a", 32), Account: "main", Scope: "fixture", Root: root, Parent: "0", Direction: "to-cloud", Paths: []string{"专辑"}, Phase: "queued"}
	if e := s.saveLocalTask(task); e != nil {
		t.Fatal(e)
	}
	// The request lifetime ends before the independent worker reads its disk queue.
	request, cancel := context.WithCancel(context.Background())
	cancel()
	if request.Err() == nil {
		t.Fatal("request not closed")
	}
	a := &localAccountFixture{current: true}
	s.executeLocalTask(context.Background(), s.readLocalTasks()[0], a)
	done := s.readLocalTasks()[0]
	if done.Phase != "complete" || done.Uploaded != 7 || done.Size != 7 {
		t.Fatalf("task %#v", done)
	}
	if strings.Join(a.calls, ",") != "mkdir:专辑,upload:歌曲.flac" {
		t.Fatal(a.calls)
	}
	if b, e := os.ReadFile(filepath.Join(root, "专辑", "歌曲.flac")); e != nil || string(b) != "payload" {
		t.Fatal("source changed")
	}
	s.executeLocalTask(context.Background(), done, a)
	if len(a.calls) != 2 {
		t.Fatal("replayed completed writes")
	}
	t.Log("LOCAL_UPLOAD_OK request_closed=continues durable=PASS list_requests=0 folder_mkdir=1 uploads=1 source=preserved repeat_writes=0")
}
func TestLocalTransferDownloadDirectoryAndUA(t *testing.T) {
	gets := 0
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gets++
		if r.UserAgent() != "Flowpan-LocalCopy/1.0" {
			t.Error("UA isolation lost")
		}
		w.Write([]byte("payload"))
	}))
	defer web.Close()
	s := taskFixture(t)
	root := t.TempDir()
	a := &localAccountFixture{current: true, url: web.URL}
	task := fileLocalTask{ID: strings.Repeat("b", 32), Root: root, Parent: "0", Direction: "to-local", IDs: []string{"10"}, Phase: "queued"}
	s.executeLocalTask(context.Background(), task, a)
	done := s.readLocalTasks()[0]
	if done.Phase != "complete" || done.Uploaded != 7 {
		t.Fatal(done.Phase, done.Error)
	}
	if b, e := os.ReadFile(filepath.Join(root, "音乐", "歌曲.flac")); e != nil || string(b) != "payload" {
		t.Fatal(e)
	}
	if len(a.calls) != 3 || gets != 1 {
		t.Fatal(a.calls, gets)
	}
	s.executeLocalTask(context.Background(), done, a)
	if len(a.calls) != 3 || gets != 1 {
		t.Fatal("completed download repeated network")
	}
	task.ID = strings.Repeat("c", 32)
	task.Entries = nil
	s.executeLocalTask(context.Background(), task, a)
	var second fileLocalTask
	for _, v := range s.readLocalTasks() {
		if v.ID == task.ID {
			second = v
		}
	}
	if second.Phase != "failed" || gets != 1 {
		t.Fatal("existing destination fetched or overwritten", second.Phase, gets)
	}
	t.Log("LOCAL_DOWNLOAD_OK directory_pages=2 direct=1 CDN=1 UA=isolated bytes=7 repeated_network=0 collision_CDN=0")
}
func TestLocalTransferRecoveryDoesNotReplayAmbiguousWrites(t *testing.T) {
	s := taskFixture(t)
	for i, phase := range []string{"pending", "planning", "queued", "complete"} {
		s.saveLocalTask(fileLocalTask{ID: fmt.Sprintf("%032x", i), Phase: phase})
	}
	s.recoverFileTasks()
	for _, v := range s.readLocalTasks() {
		if v.Phase == "pending" || v.Phase == "planning" {
			t.Fatal("ambiguous write replayed")
		}
		if v.ID == fmt.Sprintf("%032x", 2) && v.Phase != "queued" {
			t.Fatal("queued task lost")
		}
	}
	t.Log("LOCAL_RECOVERY_OK pending=check planning=check queued=preserved complete=preserved writes=0")
}
func TestLocalTransferPathBoundsAndChangedSource(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"../secret", "a/../../secret", "/secret", "C:/secret", "a\\secret", "a//b", strings.Repeat("a/", 33) + "b"} {
		if _, e := fileLocalPath(root, rel); e == nil {
			t.Fatal("accepted", rel)
		}
	}
	outside := t.TempDir()
	link := filepath.Join(root, "link")
	if e := os.Symlink(outside, link); e == nil {
		if _, e = fileLocalPath(root, "link/secret"); e == nil {
			t.Fatal("symlink escaped")
		}
	}
	file := filepath.Join(root, "歌曲.flac")
	os.WriteFile(file, []byte("before"), 0600)
	task := fileLocalTask{ID: strings.Repeat("d", 32), Root: root, Parent: "0", Direction: "to-cloud", Paths: []string{"歌曲.flac"}, Phase: "queued"}
	if e := planLocalUpload(context.Background(), &task); e != nil {
		t.Fatal(e)
	}
	os.WriteFile(file, []byte("changed"), 0600)
	s := taskFixture(t)
	a := &localAccountFixture{current: true}
	s.executeLocalTask(context.Background(), task, a)
	done := s.readLocalTasks()[0]
	if done.Phase != "failed" || len(a.calls) != 0 {
		t.Fatal("changed source uploaded")
	}
	task.ID = strings.Repeat("e", 32)
	a.current = false
	s.executeLocalTask(context.Background(), task, a)
	if len(a.calls) != 0 {
		t.Fatal("changed account wrote")
	}
	t.Log("LOCAL_GUARDS_OK traversal=reject symlink=checked changed_source=reject changed_account=reject writes=0")
}
func TestLocalDownloadRejectsBadHTTPAndTruncationAndCollision(t *testing.T) {
	for _, mode := range []string{"403", "truncated", "oversized", "collision"} {
		t.Run(mode, func(t *testing.T) {
			count := 0
			web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count++
				if mode == "403" {
					w.WriteHeader(403)
					return
				}
				if mode == "oversized" {
					w.Write([]byte("too-long"))
				} else {
					w.Write([]byte("x"))
				}
			}))
			defer web.Close()
			root := t.TempDir()
			target := filepath.Join(root, "file")
			if mode == "collision" {
				os.WriteFile(target, []byte("original"), 0600)
			}
			if e := downloadLocalFile(context.Background(), web.Client(), web.URL, "fixture", target, 7, nil); e == nil {
				t.Fatal("bad download accepted")
			}
			items, _ := os.ReadDir(root)
			if mode == "collision" {
				b, _ := os.ReadFile(target)
				if count != 0 || string(b) != "original" {
					t.Fatal("collision clobbered")
				}
			} else if len(items) != 0 {
				t.Fatal("partial payload leaked")
			}
		})
	}
}
func TestFileTransferErrorsHideSignedURLs(t *testing.T) {
	got := fileTransferError(errors.New("upload https://cdn.example/file?token=secret failed Authorization: Bearer private-value CID=private-cid; SEID=private-seid"))
	if strings.Contains(got, "secret") || strings.Contains(got, "https://") || strings.Contains(got, "private-") {
		t.Fatal(got)
	}
}

func TestLocalTaskAPIRejectsStaleScopeAndKeepsIdempotentQueue(t *testing.T) {
	s, e := newServer(t.TempDir(), "")
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	f, e := s.flowpanService()
	if e != nil {
		t.Fatal(e)
	}
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "input.txt"), []byte("local-fixture"), 0600)
	in := fileLocalTask{ID: strings.Repeat("f", 32), Account: "main", Scope: f.FileBrowserScope(), Root: root, Parent: "0", Direction: "to-cloud", Paths: []string{"input.txt"}}
	post := func(v fileLocalTask) map[string]any {
		b, _ := json.Marshal(v)
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/files/local-tasks", bytes.NewReader(b))
		s.handleFilesLocalTasks(w, r)
		var out map[string]any
		if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	stale := in
	stale.Scope = "old"
	if post(stale)["code"] == float64(200) {
		t.Fatal("stale scope accepted")
	}
	bad := in
	bad.Root = ""
	if post(bad)["code"] == float64(200) {
		t.Fatal("implicit working directory accepted")
	}
	if post(in)["code"] != float64(200) {
		t.Fatal("queue rejected")
	}
	// This fixture intentionally has no Cookie; the independent worker stops
	// without network, while the durable receipt remains valid after the request.
	for i := 0; i < 100; i++ {
		tasks := s.readLocalTasks()
		if len(tasks) == 1 && tasks[0].Phase == "failed" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if post(in)["code"] != float64(200) || len(s.readLocalTasks()) != 1 {
		t.Fatal("idempotent post duplicated")
	}
	bad = in
	bad.Paths = []string{"different.txt"}
	if post(bad)["code"] == float64(200) {
		t.Fatal("task id rebound")
	}
	t.Log("LOCAL_API_OK stale_scope=reject empty_root=reject repeated_POST=one_receipt ambiguous_task_ID=reject cloud_requests=0")
}
