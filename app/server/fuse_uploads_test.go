package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/service"
)

func TestFuseRecoveryAPIAuthAndLocalOnly(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	cfg.CookieString = "UID=1_A1_1; CID=fixture"
	cfg.CookieFilePath = ""
	if err = core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	f, err := service.New(home)
	if err != nil {
		t.Fatal(err)
	}
	v, err := f.NewFuseVolume(service.FuseConfig{Enabled: true, PanPath: "/media", Mountpoint: "/mnt/fixture"})
	if err != nil {
		t.Fatal(err)
	}
	s := &server{paths: paths, fuseVolume: v, authSessions: map[string]authSession{"fixture": {Username: "admin", ExpiresAt: time.Now().Add(time.Hour), CSRFToken: "csrf"}}}
	handler := s.authMiddleware(http.HandlerFunc(s.handleFuseUploads))
	for _, tc := range []struct {
		method        string
		session, csrf bool
		status        int
	}{{"GET", false, false, 401}, {"POST", true, false, 403}, {"GET", true, false, 200}, {"POST", true, true, 200}} {
		r := httptest.NewRequest(tc.method, "/api/fuse/uploads", strings.NewReader(`{"id":"../outside","action":"resume"}`))
		if tc.session {
			r.AddCookie(&http.Cookie{Name: authCookieName, Value: "fixture"})
		}
		if tc.csrf {
			r.Header.Set(authCSRFHeaderName, "csrf")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatal(tc, w.Code, w.Body.String())
		}
		if tc.method == "POST" && tc.csrf && !strings.Contains(w.Body.String(), `"code":400`) {
			t.Fatal("traversal accepted")
		}
		if strings.Contains(w.Body.String(), "CID=") || strings.Contains(w.Body.String(), "callback") || strings.Contains(w.Body.String(), "fixture-pc") {
			t.Fatal("session leaked")
		}
	}
	if s.flowpan != nil {
		t.Fatal("status endpoint initialized cloud service")
	}
	t.Log("RECOVERY_API auth=401 csrf=403 traversal=API400 local_status=200 credential_session_fields=absent")
}
