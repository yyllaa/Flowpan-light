package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flowpan/app/core"
)

func TestAuthBackgroundMetaHeader(t *testing.T) {
	recorder := httptest.NewRecorder()
	want := authBackgroundCandidate{
		URL:      "https://image.example/backdrop.jpg",
		Source:   "TMDB",
		Title:    "示例影视 (2026)",
		Overview: "这是当前壁纸对应的剧情简介。",
	}
	setAuthBackgroundMetaHeader(recorder, want)
	encoded := recorder.Header().Get("X-Flowpan-Wallpaper-Meta")
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var got authBackgroundCandidate
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Source != want.Source || got.Title != want.Title || got.Overview != want.Overview {
		t.Fatalf("metadata = %+v", got)
	}
	if got.URL != "" {
		t.Fatalf("metadata leaked image URL: %q", got.URL)
	}
}

func TestAuthRequiredExemptPlaybackAndCallbacks(t *testing.T) {
	s := &server{}
	cases := map[string]bool{
		"/api/dashboard":                    true,
		"/api/dashboard/emby/images/a/Best": true,
		"/api/config/core":                  true,
		"/api/auth/status":                  false,
		"/d/pickcode.mkv":                   false,
		"/api/strm/redirect":                false,
		"/api/strm/redirect/foo":            false,
		"/api/share-import/playback":        true,
		"/api/strm/events/notify":           false,
		"/api/v1/storage/115/cookie/usage":  false,
		"/api/emby/notify":                  false,
		"/api/interaction/wecom/callback":   false,
		"/api/collections":                  false,
		"/api/playlists":                    false,
		"/api/tags":                         false,
		"/api/genres":                       false,
	}
	for path, want := range cases {
		req, _ := http.NewRequest(http.MethodGet, path, nil)
		if got := s.authRequired(req); got != want {
			t.Fatalf("authRequired(%s)=%v want %v", path, got, want)
		}
	}
}

func TestAuthRequiredAllowsEmbyNotifyImageToken(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(paths, core.Config{
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmRequestInterval: 1.5,
		EmbyNotifyToken:     "notify-secret",
	}); err != nil {
		t.Fatal(err)
	}
	s := &server{paths: paths}
	req, _ := http.NewRequest(http.MethodGet, "/api/dashboard/emby/images/a/Best?token=notify-secret", nil)
	if got := s.authRequired(req); got {
		t.Fatal("notify image token should bypass web auth")
	}
	req, _ = http.NewRequest(http.MethodGet, "/api/dashboard/emby/images/a/Best?token=bad", nil)
	if got := s.authRequired(req); !got {
		t.Fatal("wrong notify image token should still require web auth")
	}
}

func TestPasswordHashVerify(t *testing.T) {
	hash, err := hashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, authArgon2Prefix) || passwordHashNeedsUpgrade(hash) {
		t.Fatalf("password hash did not use Argon2id: %q", hash)
	}
	if !verifyPassword(hash, "secret") {
		t.Fatal("expected password to verify")
	}
	if verifyPassword(hash, "bad") {
		t.Fatal("expected bad password to fail")
	}
}

func TestLegacyPasswordHashRemainsVerifiable(t *testing.T) {
	salt := []byte("0123456789abcdef")
	sum := passwordSum(salt, "secret")
	legacy := authHashPrefix + base64.RawStdEncoding.EncodeToString(salt) + ":" + base64.RawStdEncoding.EncodeToString(sum[:])
	if !verifyPassword(legacy, "secret") {
		t.Fatal("expected legacy password to verify")
	}
	if !passwordHashNeedsUpgrade(legacy) {
		t.Fatal("legacy password hash should require upgrade")
	}
}

func TestAuthLoginUpgradesLegacyPasswordHash(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	salt := []byte("0123456789abcdef")
	sum := passwordSum(salt, "secret")
	legacy := authHashPrefix + base64.RawStdEncoding.EncodeToString(salt) + ":" + base64.RawStdEncoding.EncodeToString(sum[:])
	if err := core.SaveConfig(paths, core.Config{AuthUsername: "admin", AuthPasswordHash: legacy}); err != nil {
		t.Fatal(err)
	}
	s := &server{paths: paths, authSessions: map[string]authSession{}}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"secret"}`))
	rec := httptest.NewRecorder()
	s.handleAuthLogin(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", rec.Code, rec.Body.String())
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cfg.AuthPasswordHash, authArgon2Prefix) || !verifyPassword(cfg.AuthPasswordHash, "secret") {
		t.Fatalf("legacy hash was not upgraded: %q", cfg.AuthPasswordHash)
	}
}

func TestAuthMiddlewareRequiresCSRFForMutations(t *testing.T) {
	const sessionToken = "session-token"
	const csrfToken = "csrf-token"
	s := &server{authSessions: map[string]authSession{
		sessionToken: {Username: "admin", ExpiresAt: time.Now().Add(time.Hour), CSRFToken: csrfToken},
	}}
	handler := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for name, test := range map[string]struct {
		method string
		token  string
		want   int
	}{
		"safe get":        {method: http.MethodGet, want: http.StatusNoContent},
		"missing token":   {method: http.MethodPost, want: http.StatusForbidden},
		"incorrect token": {method: http.MethodPost, token: "wrong", want: http.StatusForbidden},
		"valid token":     {method: http.MethodPost, token: csrfToken, want: http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(test.method, "/api/dashboard", nil)
			req.AddCookie(&http.Cookie{Name: authCookieName, Value: sessionToken})
			if test.token != "" {
				req.Header.Set(authCSRFHeaderName, test.token)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != test.want {
				t.Fatalf("status=%d want %d body=%s", rec.Code, test.want, rec.Body.String())
			}
		})
	}
}

func TestAuthCookieRememberSelection(t *testing.T) {
	hash, err := hashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name       string
		remember   bool
		persistent bool
	}{
		{name: "session", remember: false, persistent: false},
		{name: "remembered", remember: true, persistent: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &server{authSessions: map[string]authSession{}}
			recorder := httptest.NewRecorder()
			s.setAuthCookie(recorder, "admin", hash, tt.remember)
			cookies := recorder.Result().Cookies()
			if len(cookies) != 2 {
				t.Fatalf("cookie count=%d want 2", len(cookies))
			}
			var cookie *http.Cookie
			for _, candidate := range cookies {
				if candidate.Name == authCookieName {
					cookie = candidate
					break
				}
			}
			if cookie == nil {
				t.Fatal("session cookie missing")
			}
			if tt.persistent {
				if cookie.MaxAge != int(authRememberTTL.Seconds()) || cookie.Expires.IsZero() {
					t.Fatalf("remembered cookie is not persistent: max_age=%d expires=%s", cookie.MaxAge, cookie.Expires)
				}
				return
			}
			if cookie.MaxAge != 0 || !cookie.Expires.IsZero() {
				t.Fatalf("session cookie unexpectedly persisted: max_age=%d expires=%s", cookie.MaxAge, cookie.Expires)
			}
		})
	}
}

func TestRememberedAuthSurvivesServerRestart(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hash, err := hashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Config{AuthUsername: "admin", AuthPasswordHash: hash}
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}

	first := &server{paths: paths, authSessions: map[string]authSession{}}
	recorder := httptest.NewRecorder()
	first.setAuthCookie(recorder, "admin", hash, true)
	cookie := recorder.Result().Cookies()[0]

	restarted := &server{paths: paths, authSessions: map[string]authSession{}}
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard", nil)
	req.AddCookie(cookie)
	username, ok := restarted.currentAuth(req)
	if !ok || username != "admin" {
		t.Fatalf("remembered auth after restart = %q, %v", username, ok)
	}

	newHash, err := hashPassword("changed")
	if err != nil {
		t.Fatal(err)
	}
	cfg.AuthPasswordHash = newHash
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	afterPasswordChange := &server{paths: paths, authSessions: map[string]authSession{}}
	if _, ok := afterPasswordChange.currentAuth(req); ok {
		t.Fatal("remembered auth should be invalid after password change")
	}
}

func TestSessionAuthDoesNotSurviveServerRestart(t *testing.T) {
	hash, err := hashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	first := &server{authSessions: map[string]authSession{}}
	recorder := httptest.NewRecorder()
	first.setAuthCookie(recorder, "admin", hash, false)
	cookie := recorder.Result().Cookies()[0]

	restarted := &server{authSessions: map[string]authSession{}}
	req := httptest.NewRequest(http.MethodGet, "/api/dashboard", nil)
	req.AddCookie(cookie)
	if _, ok := restarted.currentAuth(req); ok {
		t.Fatal("session auth should not survive server restart")
	}
}

func TestAuthPasswordInvalidCurrentPasswordIsBusinessError(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hash, err := hashPassword("right")
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(paths, core.Config{
		AuthUsername:        "admin",
		AuthPasswordHash:    hash,
		CookieFilePath:      paths.CookiesFile,
		Device:              core.DefaultDevice,
		APIWaitTime:         1,
		StrmMediaExts:       core.DefaultStrmExts,
		StrmRequestInterval: 1.5,
	}); err != nil {
		t.Fatal(err)
	}
	s := &server{paths: paths}
	for name, body := range map[string]string{
		"empty": `{"current_password":"","username":"admin","password":""}`,
		"wrong": `{"current_password":"bad","username":"admin","password":""}`,
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/password", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			s.handleAuthPassword(rec, req)
			if rec.Code == http.StatusUnauthorized {
				t.Fatal("invalid current password should not invalidate frontend auth state with HTTP 401")
			}
			var resp cloudResponse
			if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
				t.Fatal(err)
			}
			if resp.Code != 400 {
				t.Fatalf("response code=%d want 400", resp.Code)
			}
		})
	}
}

func TestAuthBackgroundSourcesHonorConfiguredSource(t *testing.T) {
	if got := authBackgroundSources(core.Config{PluginWallpaperSource: "tmdb"}); len(got) != 2 || got[0] != "tmdb" || got[1] != "bing" {
		t.Fatalf("tmdb source order unexpected: %#v", got)
	}
	if got := authBackgroundSources(core.Config{PluginWallpaperSource: "bing"}); len(got) != 2 || got[0] != "bing" || got[1] != "tmdb" {
		t.Fatalf("bing source order unexpected: %#v", got)
	}
}

func TestNormalizeAuthBackgroundSource(t *testing.T) {
	if got := normalizeAuthBackgroundSource("TMDB"); got != "tmdb" {
		t.Fatalf("normalize tmdb = %q", got)
	}
	if got := normalizeAuthBackgroundSource("bad"); got != "rotate" {
		t.Fatalf("normalize fallback = %q", got)
	}
}
