package server

import (
	"encoding/json"
	"flowpan/app/p115"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func transferFixtureUpload(t *testing.T, s *server, id, account, scope, phase string) string {
	t.Helper()
	os.MkdirAll(s.fileUploadDir(), 0700)
	p, _ := s.fileUploadPath(id)
	if e := saveFileUpload(p, fileUploadRecord{ID: id, Account: account, Scope: scope, Name: "fixture.flac", Parent: "1234567890123456789", Size: 7, Phase: phase, State: p115.CookieUploadState{UploadID: "resume-only", SHA1: strings.Repeat("A", 40)}}); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p+".data", []byte("payload"), 0600); e != nil {
		t.Fatal(e)
	}
	return p
}
func TestTransfersAllAccountsAndPublicFields(t *testing.T) {
	s := taskFixture(t)
	scopes := map[string]string{"main": "scope-main", "sub": "scope-sub"}
	transferFixtureUpload(t, s, strings.Repeat("a", 32), "main", "scope-main", "failed")
	transferFixtureUpload(t, s, strings.Repeat("b", 32), "sub", "scope-sub", "complete")
	transferFixtureUpload(t, s, strings.Repeat("c", 32), "sub", "old-account", "failed")
	s.saveFileTask(fileCopyTask{ID: strings.Repeat("d", 32), Account: "main", Scope: "scope-main", Target: "sub", TargetScope: "scope-sub", Phase: "check", Share: p115.ShareInfo{Code: "private-code", ReceiveCode: "private-password"}})
	s.saveLocalTask(fileLocalTask{ID: strings.Repeat("e", 32), Direction: "local-copy", Root: t.TempDir(), Target: t.TempDir(), Phase: "complete"})
	jobs := s.fileTransfers(scopes)
	if len(jobs) != 4 {
		t.Fatal(len(jobs))
	}
	for _, j := range jobs {
		b, e := json.Marshal(transferPublic(j))
		if e != nil {
			t.Fatal(e)
		}
		for _, secret := range []string{"scope-main", "scope-sub", "resume-only", "private-code", "private-password", "target_scope", "\"state\""} {
			if strings.Contains(string(b), secret) {
				t.Fatal("private field exposed", secret)
			}
		}
	}
}
func TestTransfersArchivePreservesPayloadAndRunningJobs(t *testing.T) {
	s := taskFixture(t)
	scopes := map[string]string{"main": "scope"}
	failed := transferFixtureUpload(t, s, strings.Repeat("a", 32), "main", "scope", "failed")
	running := transferFixtureUpload(t, s, strings.Repeat("b", 32), "main", "scope", "pending")
	completed := strings.Repeat("c", 32)
	s.saveLocalTask(fileLocalTask{ID: completed, Direction: "local-copy", Phase: "complete"})
	result, e := s.manageTransfers(scopes, fileTransferAction{Action: "clear-complete"})
	if e != nil || result["removed"] != 1 {
		t.Fatal(result, e)
	}
	if _, e = os.Stat(failed + ".json"); e != nil {
		t.Fatal(e)
	}
	result, e = s.manageTransfers(scopes, fileTransferAction{Action: "clear-all"})
	if e != nil || result["removed"] != 1 || result["skipped"] != 1 {
		t.Fatal(result, e)
	}
	if b, _ := os.ReadFile(failed + ".data"); string(b) != "payload" {
		t.Fatal("lost failed upload data")
	}
	if _, e = os.Stat(running + ".json"); e != nil {
		t.Fatal("running record removed")
	}
	archive := filepath.Join(s.paths.ConfigDir, "files", "history", "upload", strings.Repeat("a", 32)+".json")
	rec, e := readFileUpload(strings.TrimSuffix(archive, ".json"))
	if e != nil || rec.State.UploadID != "resume-only" {
		t.Fatal("archived state lost", e)
	}
	result, e = s.manageTransfers(scopes, fileTransferAction{Action: "clear-all"})
	if e != nil || result["removed"] != 0 {
		t.Fatal("not idempotent", result, e)
	}
}
func TestTransfersRetryPinsOriginalAndRejectsAmbiguous(t *testing.T) {
	s := taskFixture(t)
	scopes := map[string]string{"main": "scope"}
	id := strings.Repeat("a", 32)
	p := transferFixtureUpload(t, s, id, "main", "scope", "failed")
	result, e := s.manageTransfers(scopes, fileTransferAction{Action: "retry", Kind: "upload", ID: id})
	if e != nil || result["retried"] != 1 {
		t.Fatal(result, e)
	}
	rec, e := readFileUpload(p)
	if e != nil || rec.Phase != "queued" || rec.Parent != "1234567890123456789" || rec.State.UploadID != "resume-only" || rec.Account != "main" {
		t.Fatal(rec, e)
	}
	if _, e = s.manageTransfers(scopes, fileTransferAction{Action: "retry", Kind: "upload", ID: id}); e == nil {
		t.Fatal("replayed queued upload")
	}
	s.saveLocalTask(fileLocalTask{ID: strings.Repeat("b", 32), Account: "main", Scope: "scope", Direction: "to-cloud", Phase: "failed", Entries: []fileLocalEntry{{Phase: "pending"}}})
	if _, e = s.manageTransfers(scopes, fileTransferAction{Action: "retry", Kind: "mapped", ID: strings.Repeat("b", 32)}); e == nil {
		t.Fatal("replayed ambiguous cloud write")
	}
	s.saveLocalTask(fileLocalTask{ID: strings.Repeat("c", 32), Account: "main", Scope: "scope", Direction: "to-local", Phase: "failed", Entries: []fileLocalEntry{{Phase: "pending"}}})
	result, e = s.manageTransfers(scopes, fileTransferAction{Action: "retry", Kind: "mapped", ID: strings.Repeat("c", 32)})
	if e != nil || result["retried"] != 1 {
		t.Fatal(result, e)
	}
}
func TestTransfersRetryCleanupOnlyAndScopeGuards(t *testing.T) {
	s := taskFixture(t)
	scopes := map[string]string{"main": "s", "sub": "t"}
	id := strings.Repeat("a", 32)
	s.saveFileTask(fileCopyTask{ID: id, Account: "main", Scope: "s", Target: "sub", TargetScope: "t", Phase: "cleanup_failed", Share: p115.ShareInfo{Code: "share"}})
	result, e := s.manageTransfers(scopes, fileTransferAction{Action: "retry", Kind: "copy", ID: id})
	if e != nil || result["retried"] != 1 {
		t.Fatal(result, e)
	}
	jobs := s.readFileTasks()
	if jobs[0].Phase != "cleanup" || jobs[0].Share.Code != "share" {
		t.Fatal(jobs)
	}
	s.saveFileTask(fileCopyTask{ID: strings.Repeat("b", 32), Account: "main", Scope: "s", Target: "sub", TargetScope: "t", Phase: "check"})
	if _, e = s.manageTransfers(scopes, fileTransferAction{Action: "retry", Kind: "copy", ID: strings.Repeat("b", 32)}); e == nil {
		t.Fatal("replayed unconfirmed copy")
	}
	if _, e = s.manageTransfers(map[string]string{"main": "changed"}, fileTransferAction{Action: "delete", Kind: "copy", ID: id}); e == nil {
		t.Fatal("changed account accepted")
	}
	for _, a := range []fileTransferAction{{Action: "delete", Kind: "../", ID: id}, {Action: "delete", Kind: "copy", ID: "../x"}, {Action: "other"}} {
		if _, e = s.manageTransfers(scopes, a); e == nil {
			t.Fatal(a)
		}
	}
}
func TestTransfersBatchRetrySkipsBadPayloadAndPending(t *testing.T) {
	s := taskFixture(t)
	scopes := map[string]string{"main": "s"}
	a := transferFixtureUpload(t, s, strings.Repeat("a", 32), "main", "s", "failed")
	_ = a
	b := transferFixtureUpload(t, s, strings.Repeat("b", 32), "main", "s", "failed")
	os.WriteFile(b+".data", []byte("bad"), 0600)
	transferFixtureUpload(t, s, strings.Repeat("c", 32), "main", "s", "pending")
	result, e := s.manageTransfers(scopes, fileTransferAction{Action: "retry-failed"})
	if e != nil || result["retried"] != 1 || result["skipped"] != 1 {
		t.Fatal(result, e)
	}
}

func TestTransfersAuthAndCSRF(t *testing.T) {
	s := &server{authSessions: map[string]authSession{"fixture-session": {Username: "fixture", ExpiresAt: time.Now().Add(time.Hour), CSRFToken: "fixture-csrf"}}}
	handler := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for _, c := range []struct {
		method, session, csrf string
		want                  int
	}{{"GET", "", "", 401}, {"POST", "", "", 401}, {"POST", "fixture-session", "", 403}, {"POST", "fixture-session", "fixture-csrf", 204}, {"GET", "fixture-session", "", 204}} {
		req := httptest.NewRequest(c.method, "/api/files/transfers", nil)
		if c.session != "" {
			req.AddCookie(&http.Cookie{Name: authCookieName, Value: c.session})
		}
		req.Header.Set(authCSRFHeaderName, c.csrf)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Fatalf("%s status=%d want=%d", c.method, rec.Code, c.want)
		}
	}
}
