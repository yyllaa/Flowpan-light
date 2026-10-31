package server

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
	"flowpan/app/service"
)

func fntvUnusedPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func TestFNTVConfigApplyReloadConflictAndDisable(t *testing.T) {
	home := t.TempDir()
	paths, err := core.NewPaths(home)
	if err != nil {
		t.Fatal(err)
	}
	if err = core.SaveConfig(paths, core.Config{StrmLocalPath: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(home, "http://127.0.0.1:18080")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "native-ui:"+r.URL.Path) }))
	defer upstream.Close()
	payload := service.FNTVConfigPayload{Enabled: true, TargetURL: upstream.URL, Port: fntvUnusedPort(t)}
	post := func(cfg service.FNTVConfigPayload) *httptest.ResponseRecorder {
		b, _ := json.Marshal(cfg)
		w := httptest.NewRecorder()
		s.handleFNTVConfig(w, httptest.NewRequest("POST", "/api/config/fntv", strings.NewReader(string(b))))
		return w
	}
	if w := post(payload); w.Code != 200 {
		t.Fatalf("apply %d %s", w.Code, w.Body)
	}
	client := &http.Client{Timeout: time.Second}
	check := func() {
		t.Helper()
		resp, err := client.Get("http://127.0.0.1:" + strconv.Itoa(payload.Port) + "/v/")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if string(b) != "native-ui:/v/" {
			t.Fatalf("proxy response=%s", b)
		}
	}
	check()
	oldServer := s.fntv.server
	oldProxy := s.fntv.proxy
	if w := post(payload); w.Code != 200 {
		t.Fatalf("reload %s", w.Body)
	}
	if s.fntv.server != oldServer || s.fntv.proxy == oldProxy {
		t.Fatal("same-port update restarted listener or retained old handler")
	}
	check()
	busy, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	bad := payload
	bad.Port = busy.Addr().(*net.TCPAddr).Port
	if w := post(bad); !strings.Contains(w.Body.String(), `"code":400`) || !strings.Contains(w.Body.String(), "已恢复原配置") {
		t.Fatalf("conflict rollback %d %s", w.Code, w.Body)
	}
	persisted, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.FNTVPort != payload.Port || s.fntv.server != oldServer {
		t.Fatal("conflict changed active config")
	}
	check()
	payload.Enabled = false
	if w := post(payload); w.Code != 200 {
		t.Fatalf("disable %s", w.Body)
	}
	if s.fntv.server != nil || s.fntv.proxy != nil {
		t.Fatal("disabled listener remains active")
	}
	if resp, err := client.Get("http://127.0.0.1:" + strconv.Itoa(payload.Port) + "/v/"); err == nil {
		resp.Body.Close()
		t.Fatal("disabled port still accepts requests")
	}
	t.Log("enable=live reload=same-listener conflict=old-proxy-live+saved-config-restored disable=port-closed")
}

func TestFNTVConfigRequiresLoginAndCSRF(t *testing.T) {
	s := &server{authSessions: map[string]authSession{"fixture-session": {Username: "fixture", ExpiresAt: time.Now().Add(time.Hour), CSRFToken: "fixture-csrf"}}}
	called := false
	handler := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(204) }))
	for _, tc := range []struct {
		name         string
		cookie, csrf bool
		want         int
	}{
		{"anonymous", false, false, 401}, {"missing csrf", true, false, 403}, {"authenticated", true, true, 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			r := httptest.NewRequest("POST", "/api/config/fntv", strings.NewReader(`{}`))
			if tc.cookie {
				r.AddCookie(&http.Cookie{Name: authCookieName, Value: "fixture-session"})
			}
			if tc.csrf {
				r.Header.Set(authCSRFHeaderName, "fixture-csrf")
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.want || called != (tc.want == 204) {
				t.Fatalf("status=%d called=%v", w.Code, called)
			}
		})
	}
}
