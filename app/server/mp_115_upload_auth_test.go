package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"flowpan/app/core"
)

func TestRequireMP115UploadTokenRejectsQueryToken(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(paths, core.Config{StrmEventNotifyToken: "event-secret"}); err != nil {
		t.Fatal(err)
	}
	s := &server{paths: paths}
	req := httptest.NewRequest(http.MethodPost, "/api/mp/storage/115/open/dir/list?token=event-secret", nil)
	rec := httptest.NewRecorder()
	if s.requireMP115UploadToken(rec, req) {
		t.Fatal("query token must not authorize bridge requests")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
