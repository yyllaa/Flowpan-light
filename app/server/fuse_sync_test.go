package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFuseSyncAuthValidationAndTaskGate(t *testing.T) {
	s := &server{authSessions: map[string]authSession{"fixture": {Username: "admin", ExpiresAt: time.Now().Add(time.Hour), CSRFToken: "csrf"}}}
	h := s.authMiddleware(http.HandlerFunc(s.handleFuseSync))
	for _, tc := range []struct {
		method, body  string
		session, csrf bool
		status        int
		want          string
	}{
		{"POST", `{"mode":"full"}`, false, false, 401, ""},
		{"POST", `{"mode":"full"}`, true, false, 403, ""},
		{"GET", "", true, true, 405, `"code":405`},
		{"POST", `{"mode":"bad"}`, true, true, 200, `"code":400`},
		{"POST", `{"mode":"full","other":true}`, true, true, 200, `"code":400`},
		{"POST", `{"mode":"incremental"}{}`, true, true, 200, `"code":400`},
		{"POST", `{"mode":"incremental"}`, true, true, 200, "FUSE 未挂载"},
	} {
		r := httptest.NewRequest(tc.method, "/api/fuse/sync", strings.NewReader(tc.body))
		if tc.session {
			r.AddCookie(&http.Cookie{Name: authCookieName, Value: "fixture"})
		}
		if tc.csrf {
			r.Header.Set(authCSRFHeaderName, "csrf")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatalf("%+v %d %s", tc, w.Code, w.Body.String())
		}
	}
	if !s.beginStrmTask(strmTask115Generate) {
		t.Fatal("gate")
	}
	w := httptest.NewRecorder()
	s.handleFuseSync(w, httptest.NewRequest("POST", "/api/fuse/sync", strings.NewReader(`{"mode":"full"}`)))
	if !strings.Contains(w.Body.String(), "同步正在运行") {
		t.Fatal("FUSE bypassed shared task gate", w.Body.String())
	}
	s.endStrmTask(strmTask115Generate)
	if s.flowpan != nil {
		t.Fatal("invalid requests initialized cloud")
	}
}
