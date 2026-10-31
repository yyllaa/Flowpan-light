package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalManageCopyAndMoveDurable(t *testing.T) {
	for _, action := range []string{"copy", "move"} {
		t.Run(action, func(t *testing.T) {
			s := taskFixture(t)
			root, target := t.TempDir(), t.TempDir()
			os.Mkdir(filepath.Join(root, "专辑"), 0755)
			os.WriteFile(filepath.Join(root, "专辑", "歌曲.flac"), []byte("music payload"), 0600)
			job := fileLocalTask{ID: strings.Repeat("e", 32), Direction: "local-" + action, Root: root, Target: target, Paths: []string{"专辑"}, Phase: "queued"}
			if e := s.saveLocalTask(job); e != nil {
				t.Fatal(e)
			}
			jobs := s.readLocalTasks()
			if len(jobs) != 1 || jobs[0].Target != target {
				t.Fatal(jobs)
			}
			// Load the persisted job after the browser request is gone; no browser File object is used.
			s.executeLocalManage(context.Background(), jobs[0])
			done := s.readLocalTasks()[0]
			if done.Phase != "complete" || done.Size != 13 || done.Uploaded != 13 {
				t.Fatalf("%+v", done)
			}
			b, e := os.ReadFile(filepath.Join(target, "专辑", "歌曲.flac"))
			if e != nil || string(b) != "music payload" {
				t.Fatal(string(b), e)
			}
			_, e = os.Stat(filepath.Join(root, "专辑"))
			if action == "move" && !os.IsNotExist(e) {
				t.Fatal("move source remains", e)
			}
			if action == "copy" && e != nil {
				t.Fatal("copy source removed", e)
			}
		})
	}
}
func localManageRequest(t *testing.T, s *server, in fileLocalAction) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(in)
	w := httptest.NewRecorder()
	s.handleFilesLocalAction(w, httptest.NewRequest(http.MethodPost, "/api/files/local-action", bytes.NewReader(b)))
	return w
}
func localManageCode(t *testing.T, w *httptest.ResponseRecorder) int {
	t.Helper()
	var b struct {
		Code int `json:"code"`
	}
	if e := json.Unmarshal(w.Body.Bytes(), &b); e != nil {
		t.Fatal(w.Body.String())
	}
	return b.Code
}
func TestLocalManageActionsRecycleAndDownload(t *testing.T) {
	s := taskFixture(t)
	root := t.TempDir()
	id := strings.Repeat("f", 32)
	for _, in := range []fileLocalAction{{Action: "mkdir", Root: root, Name: "目录"}, {Action: "rename", Root: root, Paths: []string{"目录"}, Name: "重命名"}} {
		w := localManageRequest(t, s, in)
		if localManageCode(t, w) != 200 {
			t.Fatal(w.Body.String())
		}
	}
	os.WriteFile(filepath.Join(root, "读取.txt"), []byte("abcdef"), 0600)
	r := httptest.NewRequest(http.MethodGet, "/api/files/local-action?root="+url.QueryEscape(root)+"&name="+url.QueryEscape("读取.txt"), nil)
	r.Header.Set("Range", "bytes=1-3")
	w := httptest.NewRecorder()
	s.handleFilesLocalAction(w, r)
	if w.Code != 206 || w.Body.String() != "bcd" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
	w = localManageRequest(t, s, fileLocalAction{ID: id, Action: "delete", Root: root, Paths: []string{"读取.txt", "重命名"}})
	if localManageCode(t, w) != 200 {
		t.Fatal(w.Body.String())
	}
	b, e := os.ReadFile(filepath.Join(root, ".flowpan-trash", id, "读取.txt"))
	if e != nil || string(b) != "abcdef" {
		t.Fatal("recycle missing", e)
	}
	if _, e = os.Stat(filepath.Join(root, "读取.txt")); !os.IsNotExist(e) {
		t.Fatal("source not recycled")
	}
}
func TestLocalManageQueueIdempotency(t *testing.T) {
	s := taskFixture(t)
	s.files.workerOnce.Do(func() {})
	root, target := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(root, "a"), []byte("a"), 0600)
	in := fileLocalAction{ID: strings.Repeat("d", 32), Action: "copy", Root: root, Target: target, Paths: []string{"a"}}
	for i := 0; i < 2; i++ {
		w := localManageRequest(t, s, in)
		if localManageCode(t, w) != 200 {
			t.Fatal(w.Body.String())
		}
	}
	if len(s.readLocalTasks()) != 1 {
		t.Fatal("duplicate task")
	}
	in.Target = t.TempDir()
	w := localManageRequest(t, s, in)
	if localManageCode(t, w) == 200 {
		t.Fatal("ID reused")
	}
}
func TestLocalManageRejectsTraversalCollisionAndDescendant(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	os.Mkdir(filepath.Join(root, "dir"), 0755)
	os.Mkdir(filepath.Join(root, "dir", "child"), 0755)
	os.WriteFile(filepath.Join(root, "a"), []byte("original"), 0600)
	os.WriteFile(filepath.Join(target, "a"), []byte("existing"), 0600)
	for _, names := range [][]string{{"../a"}, {"a/a"}, {"a", "a"}, {}} {
		if validateLocalSelection(root, names) == nil {
			t.Fatal("invalid selection", names)
		}
	}
	for _, dest := range []string{root, filepath.Join(root, "dir"), filepath.Join(root, "dir", "child")} {
		if validateLocalDestination(root, dest, []string{"dir"}) == nil {
			t.Fatal("descendant accepted", dest)
		}
	}
	s := taskFixture(t)
	job := fileLocalTask{ID: strings.Repeat("c", 32), Direction: "local-copy", Root: root, Target: target, Paths: []string{"a"}}
	s.executeLocalManage(context.Background(), job)
	if s.readLocalTasks()[0].Phase != "failed" {
		t.Fatal("collision accepted")
	}
	b, _ := os.ReadFile(filepath.Join(target, "a"))
	if string(b) != "existing" {
		t.Fatal("target overwritten")
	}
}
func TestLocalManageCancelledCopyRemovesPartialAndKeepsSource(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "a"), filepath.Join(root, "b")
	data := bytes.Repeat([]byte("a"), 600000)
	os.WriteFile(src, data, 0600)
	ctx, cancel := context.WithCancel(context.Background())
	e := copyLocalExclusive(ctx, src, dst, int64(len(data)), func(int64) { cancel() })
	if e == nil {
		t.Fatal("cancel ignored")
	}
	if _, e = os.Stat(dst); !os.IsNotExist(e) {
		t.Fatal("partial retained")
	}
	b, _ := os.ReadFile(src)
	if !bytes.Equal(b, data) {
		t.Fatal("source changed")
	}
}
