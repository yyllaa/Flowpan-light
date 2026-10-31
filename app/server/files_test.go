package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flowpan/app/service"
)

func TestFilesIDsAndActions(t *testing.T) {
	for _, s := range []string{"", "-1", "1.0", "1e3", "9007199254740993x", "9223372036854775808", " 12", "00", "01"} {
		if _, err := fileID(s, true); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
	if n, err := fileID("346948501234567891", false); err != nil || n != 346948501234567891 {
		t.Fatal("ID lost precision", n, err)
	}
	in := fileActionRequest{Action: "delete", Parent: "0", Source: "0", IDs: []string{"346948501234567891", "346948501234567891"}}
	ids, _, err := in.validate()
	if err != nil || len(ids) != 1 {
		t.Fatal("dedup failed", ids, err)
	}
	for _, in := range []fileActionRequest{
		{Action: "move", Parent: "1", Source: "2", IDs: []string{"1"}},
		{Action: "copy", Parent: "2", Source: "2", IDs: []string{"1"}},
		{Action: "rename", Parent: "0", Source: "0", IDs: []string{"1", "2"}, Name: "new"},
		{Action: "mkdir", Parent: "0", Source: "0", Name: "../x"},
		{Action: "delete", Parent: "0", Source: "0", IDs: []string{"0"}},
		{Action: "wipe", Parent: "0", Source: "0", IDs: []string{"1"}},
	} {
		if _, _, e := in.validate(); e == nil {
			t.Fatalf("invalid action accepted: %+v", in)
		}
	}
}

func TestFilesCacheAndTargetedInvalidation(t *testing.T) {
	var b fileBrowserState
	var calls int
	fetch := func(context.Context) (service.MP115StoragePageResult, error) {
		calls++
		return service.MP115StoragePageResult{Items: []service.MP115ItemResult{{Name: "original"}}}, nil
	}
	load := func(scope, cid, key string, rev uint64, refresh bool) service.MP115StoragePageResult {
		p, e := b.page(context.Background(), scope, rev, cid, refresh, key, fetch)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	p := load("a", "1", "list:page", 0, false)
	p.Items[0].Name = "mutated"
	if load("a", "1", "list:page", 0, false).Items[0].Name != "original" {
		t.Fatal("shared mutable cache")
	}
	load("a", "2", "list:page", 0, false)
	load("a", "3", "search:query", 0, false)
	b.invalidate("1")
	load("a", "1", "list:page", 0, false)
	load("a", "2", "list:page", 0, false)
	load("a", "3", "search:query", 0, false)
	if calls != 5 {
		t.Fatal("targeted invalidation calls", calls)
	}
	load("a", "2", "list:page", 1, false)
	load("b", "2", "list:page", 1, false)
	load("b", "2", "list:page", 1, true)
	if calls != 8 {
		t.Fatal("event/account/refresh invalidation", calls)
	}
	t.Log("FILE_BROWSER_CACHE cached_repeat=0 affected_directory=1 unaffected_directory=0 shared_event=local_invalidation account_switch=isolated")
}

func TestFilesConcurrentAndMutationDuringFetch(t *testing.T) {
	var b fileBrowserState
	var calls atomic.Int32
	start := make(chan struct{})
	release := make(chan struct{})
	fetch := func(context.Context) (service.MP115StoragePageResult, error) {
		if calls.Add(1) == 1 {
			close(start)
		}
		<-release
		return service.MP115StoragePageResult{Total: 1}, nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := b.page(context.Background(), "a", 0, "1", false, "list:page", fetch)
			if e != nil {
				t.Error(e)
			}
		}()
	}
	<-start
	time.Sleep(30 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("singleflight calls", calls.Load())
	}
	b.invalidate("1")
	oldStarted := make(chan struct{})
	oldRelease := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.page(context.Background(), "a", 0, "1", false, "list:page", func(context.Context) (service.MP115StoragePageResult, error) {
			close(oldStarted)
			<-oldRelease
			return service.MP115StoragePageResult{Total: 2}, nil
		})
	}()
	<-oldStarted
	b.invalidate("1")
	fresh := func(context.Context) (service.MP115StoragePageResult, error) {
		return service.MP115StoragePageResult{Total: 3}, nil
	}
	p, _ := b.page(context.Background(), "a", 0, "1", false, "list:page", fresh)
	close(oldRelease)
	<-done
	again, _ := b.page(context.Background(), "a", 0, "1", false, "list:page", fresh)
	if p.Total != 3 || again.Total != 3 {
		t.Fatal("stale in-flight response revived")
	}
}

func TestFilesRoutesRequireWebsiteAuthAndCSRF(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	s.authSessions["fixture"] = authSession{Username: "fixture", ExpiresAt: time.Now().Add(time.Hour), CSRFToken: "csrf"}
	for _, path := range []string{"/api/files/list", "/api/files/action", "/api/files/download", "/api/files/upload", "/api/files/uploads", "/api/files/accounts", "/api/files/copies", "/api/files/local-tasks"} {
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("%s unauth=%d", path, w.Code)
		}
		r = httptest.NewRequest("POST", path, strings.NewReader("{}"))
		r.AddCookie(&http.Cookie{Name: authCookieName, Value: "fixture"})
		w = httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("%s no csrf=%d", path, w.Code)
		}
	}
}

func TestFilesUploadStageListFailureAndDiscard(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	f, err := s.flowpanService()
	if err != nil {
		t.Fatal(err)
	}
	// Deliberately no cloud credentials: staging and listing must work locally.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, _ := mw.CreateFormFile("file", "测试.txt")
	part.Write([]byte("fixture-local-file"))
	mw.Close()
	req := httptest.NewRequest("POST", "/api/files/upload?parent=346948501234567891&scope="+f.FileBrowserScope(), &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	s.handleFilesUpload(w, req)
	var response struct {
		Code int `json:"code"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &response)
	if response.Code != 200 || response.Data.ID == "" {
		t.Fatal(w.Body.String())
	}
	id := response.Data.ID
	path, _ := s.fileUploadPath(id)
	rec, e := readFileUpload(path)
	if e != nil || rec.Size != 18 || rec.Parent != "346948501234567891" {
		t.Fatal(rec, e)
	}
	w = httptest.NewRecorder()
	s.handleFilesUploads(w, httptest.NewRequest("GET", "/api/files/uploads", nil))
	if !strings.Contains(w.Body.String(), id) || strings.Contains(w.Body.String(), "scope") || strings.Contains(w.Body.String(), "callback") {
		t.Fatal("public staging response", w.Body.String())
	}
	w = httptest.NewRecorder()
	s.handleFilesUpload(w, httptest.NewRequest("POST", "/api/files/upload", strings.NewReader(`{"id":"`+id+`","action":"commit"}`)))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rec, e = readFileUpload(path)
		if e == nil && rec.Phase == "failed" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if e != nil || rec.Phase != "failed" {
		t.Fatal("failed stage lost", rec, e)
	}
	w = httptest.NewRecorder()
	s.handleFilesUpload(w, httptest.NewRequest("POST", "/api/files/upload", strings.NewReader(`{"id":"`+id+`","action":"discard"}`)))
	if _, e = os.Stat(path + ".data"); !os.IsNotExist(e) {
		t.Fatal("discard did not remove local data")
	}
	if _, e = os.Stat(path + ".json"); !os.IsNotExist(e) {
		t.Fatal("discard did not remove local record")
	}
	t.Log("FILE_BROWSER_UPLOAD stage=stream_to_disk public_secrets=0 failure=retained discard=local_only cloud_requests=0")
}

func TestFilesRejectNumericJSONIDsAndTraversal(t *testing.T) {
	s := &server{}
	w := httptest.NewRecorder()
	s.handleFilesAction(w, httptest.NewRequest("POST", "/api/files/action", strings.NewReader(`{"action":"delete","parent":"0","source":"0","ids":[346948501234567891]}`)))
	if !strings.Contains(w.Body.String(), `"code":400`) {
		t.Fatal(w.Body.String())
	}
	if _, err := s.fileUploadPath("../../config"); err == nil {
		t.Fatal("path traversal accepted")
	}
}

func TestFilesUploadRootStagesLocally(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	f, err := s.flowpanService()
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, _ := mw.CreateFormFile("file", "root-fixture.txt")
	_, _ = part.Write([]byte("local-only"))
	_ = mw.Close()
	req := httptest.NewRequest("POST", "/api/files/upload?parent=0&scope="+f.FileBrowserScope(), &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	s.handleFilesUpload(w, req)
	var response struct {
		Code int `json:"code"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Code != 200 {
		t.Fatal(w.Body.String(), err)
	}
	p, _ := s.fileUploadPath(response.Data.ID)
	rec, err := readFileUpload(p)
	if err != nil || rec.Parent != "0" || rec.Size != 10 {
		t.Fatal(rec, err)
	}
	t.Log("ROOT_UPLOAD_OK staged=local parent=0 cloud_writes=0")
}

func TestFilesSearchMutationInvalidatesRealParentWithoutDetailRequest(t *testing.T) {
	var b fileBrowserState
	fetch := func(context.Context) (service.MP115StoragePageResult, error) {
		return service.MP115StoragePageResult{Items: []service.MP115ItemResult{{FileID: 123, ParentID: 456}}}, nil
	}
	b.page(context.Background(), "a", 0, "0", false, "search:query", fetch)
	parents := b.affectedParents([]int64{123})
	if len(parents) != 1 || parents[0] != "456" {
		t.Fatal("lost real parent", parents)
	}
}

func TestFilesActionRejectsOldScopeBeforeCloudMutation(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	w := httptest.NewRecorder()
	s.handleFilesAction(w, httptest.NewRequest("POST", "/api/files/action", strings.NewReader(`{"scope":"old-account","action":"delete","ids":["123"],"parent":"0","source":"0"}`)))
	if !strings.Contains(w.Body.String(), "账号已变化") {
		t.Fatal("missing account guard", w.Body.String())
	}
}
