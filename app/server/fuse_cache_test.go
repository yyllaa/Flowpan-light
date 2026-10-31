package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestFuseCacheStatusLocalOnlyAndAuthenticated(t *testing.T) {
	s := &server{paths: core.Paths{ConfigDir: t.TempDir()}, authSessions: map[string]authSession{"fixture": {Username: "admin", ExpiresAt: time.Now().Add(time.Hour)}}}
	h := s.authMiddleware(http.HandlerFunc(s.handleFuseCache))
	for _, loggedIn := range []bool{false, true} {
		r := httptest.NewRequest("GET", "/api/fuse/cache", nil)
		if loggedIn {
			r.AddCookie(&http.Cookie{Name: authCookieName, Value: "fixture"})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if !loggedIn {
			if w.Code != 401 {
				t.Fatal(w.Code)
			}
			continue
		}
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store, no-cache, must-revalidate, max-age=0" {
			t.Fatal(w.Code, w.Body.String())
		}
		var response struct {
			Data struct {
				Running bool  `json:"running"`
				Files   []any `json:"files"`
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Data.Running || response.Data.Files == nil {
			t.Fatal(err, w.Body.String())
		}
	}
	if s.flowpan != nil || s.fuseVolume != nil {
		t.Fatal("status created service")
	}
	files, err := os.ReadDir(s.paths.ConfigDir)
	if err != nil || len(files) != 0 {
		t.Fatal("status created local files", files, err)
	}
	t.Log("CACHE_STATUS unauthenticated=401 local_GET=200 cloud_initialization=0 disk_writes=0")
}
