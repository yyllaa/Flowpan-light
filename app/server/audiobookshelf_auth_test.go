package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flowpan/app/audiobook"
	"flowpan/app/core"
)

type audiobookshelfTestLoginResponse struct {
	User struct {
		Username     string  `json:"username"`
		AccessToken  string  `json:"accessToken"`
		RefreshToken *string `json:"refreshToken"`
	} `json:"user"`
	ServerSettings struct {
		Version  string `json:"version"`
		Language string `json:"language"`
	} `json:"serverSettings"`
}

func TestAudiobookshelfStatusPingAndLoginPayload(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)

	status := audiobookshelfTestRequest(t, auth, http.MethodGet, "/audiobookshelf/status", "", nil)
	if status.Code != http.StatusOK {
		t.Fatalf("status code=%d body=%s", status.Code, status.Body.String())
	}
	var statusPayload map[string]any
	decodeAudiobookshelfTestResponse(t, status, &statusPayload)
	if statusPayload["app"] != "audiobookshelf" || statusPayload["serverVersion"] != audiobookshelfServerVersion || statusPayload["isInit"] != true {
		t.Fatalf("unexpected status payload: %#v", statusPayload)
	}
	assertAudiobookshelfNativeResponse(t, statusPayload)
	assertAudiobookshelfJSONArray(t, statusPayload, "authMethods")

	ping := audiobookshelfTestRequest(t, auth, http.MethodGet, "/audiobookshelf/ping", "", nil)
	if ping.Code != http.StatusOK {
		t.Fatalf("ping code=%d body=%s", ping.Code, ping.Body.String())
	}
	var pingPayload map[string]any
	decodeAudiobookshelfTestResponse(t, ping, &pingPayload)
	if pingPayload["success"] != true {
		t.Fatalf("unexpected ping payload: %#v", pingPayload)
	}
	assertAudiobookshelfNativeResponse(t, pingPayload)

	login := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/login", `{"username":"ADMIN","password":"secret"}`, map[string]string{
		"X-Return-Tokens": "true",
	})
	if login.Code != http.StatusOK {
		t.Fatalf("login code=%d body=%s", login.Code, login.Body.String())
	}
	var loginPayload map[string]any
	decodeAudiobookshelfTestResponse(t, login, &loginPayload)
	assertAudiobookshelfNativeResponse(t, loginPayload)
	user, ok := loginPayload["user"].(map[string]any)
	if !ok {
		t.Fatalf("user payload=%#v", loginPayload["user"])
	}
	if user["username"] != "admin" || user["accessToken"] == "" || user["refreshToken"] == "" {
		t.Fatalf("unexpected user payload: %#v", user)
	}
	for _, key := range []string{"mediaProgress", "seriesHideFromContinueListening", "bookmarks", "librariesAccessible", "itemTagsAccessible", "itemTagsSelected"} {
		assertAudiobookshelfJSONArray(t, user, key)
	}
	settings, ok := loginPayload["serverSettings"].(map[string]any)
	if !ok || settings["version"] != audiobookshelfServerVersion || settings["language"] != "en-us" {
		t.Fatalf("unexpected server settings: %#v", loginPayload["serverSettings"])
	}
	assertAudiobookshelfJSONArray(t, settings, "authActiveAuthMethods")
	assertAudiobookshelfJSONArray(t, loginPayload, "ereaderDevices")
}

func TestAudiobookshelfInitCreatesFlowpanAuth(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.LoadConfig(paths); err != nil {
		t.Fatal(err)
	}
	auth := newAudiobookshelfAuth(paths)
	status := audiobookshelfTestRequest(t, auth, http.MethodGet, "/audiobookshelf/status", "", nil)
	var statusPayload map[string]any
	decodeAudiobookshelfTestResponse(t, status, &statusPayload)
	if statusPayload["isInit"] != false {
		t.Fatalf("unconfigured status=%#v", statusPayload)
	}
	init := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/init", `{"newRoot":{"username":"reader","password":"secret"}}`, nil)
	if init.Code != http.StatusOK {
		t.Fatalf("init code=%d body=%s", init.Code, init.Body.String())
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil || cfg.AuthUsername != "reader" || !verifyPassword(cfg.AuthPasswordHash, "secret") {
		t.Fatalf("init config=%+v err=%v", cfg, err)
	}
	repeat := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/init", `{"newRoot":{"username":"other","password":"secret"}}`, nil)
	if repeat.Code != http.StatusInternalServerError {
		t.Fatalf("repeat init code=%d body=%s", repeat.Code, repeat.Body.String())
	}
}

func TestAudiobookshelfLoginAndAuthorizeRestoreUserState(t *testing.T) {
	auth, cfg := newAudiobookshelfTestAuth(t)
	store, book, _, _ := newAudiobookshelfPlaybackFixture(t, auth, 3000)
	userID := audiobookshelfUserID(cfg.AuthUsername)
	if _, _, err := store.UpsertProgress(context.Background(), audiobook.Progress{
		UserID: userID, BookID: book.ID, PositionMS: 1250, DurationMS: 3000,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateBookmark(context.Background(), userID, book.ID, 1000, "first"); err != nil {
		t.Fatal(err)
	}

	login := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/login", `{"username":"admin","password":"secret"}`, map[string]string{
		"X-Return-Tokens": "true",
	})
	if login.Code != http.StatusOK {
		t.Fatalf("login code=%d body=%s", login.Code, login.Body.String())
	}
	var loginPayload map[string]any
	decodeAudiobookshelfTestResponse(t, login, &loginPayload)
	user := loginPayload["user"].(map[string]any)
	progress := user["mediaProgress"].([]any)
	bookmarks := user["bookmarks"].([]any)
	if len(progress) != 1 || len(bookmarks) != 1 {
		t.Fatalf("login progress=%#v bookmarks=%#v", progress, bookmarks)
	}
	item := progress[0].(map[string]any)
	if item["userId"] != userID || item["libraryItemId"] != book.ID || item["mediaItemId"] != book.ID || item["mediaItemType"] != "book" {
		t.Fatalf("login progress item=%#v", item)
	}
	accessToken := user["accessToken"].(string)

	if _, err := store.CreateBookmark(context.Background(), userID, book.ID, 2000, "second"); err != nil {
		t.Fatal(err)
	}
	authorized := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/api/authorize", "", map[string]string{
		"Authorization": "Bearer " + accessToken,
	})
	if authorized.Code != http.StatusOK {
		t.Fatalf("authorize code=%d body=%s", authorized.Code, authorized.Body.String())
	}
	var authorizePayload map[string]any
	decodeAudiobookshelfTestResponse(t, authorized, &authorizePayload)
	authorizedUser := authorizePayload["user"].(map[string]any)
	if got := len(authorizedUser["mediaProgress"].([]any)); got != 1 {
		t.Fatalf("authorize progress count=%d", got)
	}
	if got := len(authorizedUser["bookmarks"].([]any)); got != 2 {
		t.Fatalf("authorize bookmark count=%d", got)
	}
}

func TestAudiobookshelfMethodRestrictions(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	tests := []struct {
		name   string
		method string
		path   string
		allow  string
	}{
		{name: "status", method: http.MethodPost, path: "/audiobookshelf/status", allow: http.MethodGet},
		{name: "ping", method: http.MethodPost, path: "/audiobookshelf/ping", allow: http.MethodGet},
		{name: "login", method: http.MethodGet, path: "/audiobookshelf/login", allow: http.MethodPost},
		{name: "refresh", method: http.MethodGet, path: "/audiobookshelf/auth/refresh", allow: http.MethodPost},
		{name: "authorize", method: http.MethodGet, path: "/audiobookshelf/api/authorize", allow: http.MethodPost},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := audiobookshelfTestRequest(t, auth, test.method, test.path, "", nil)
			if recorder.Code != http.StatusMethodNotAllowed {
				t.Fatalf("code=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if got := recorder.Header().Get("Allow"); got != test.allow {
				t.Fatalf("Allow=%q want %q", got, test.allow)
			}
			var payload map[string]any
			decodeAudiobookshelfTestResponse(t, recorder, &payload)
			if payload["error"] != "Method not allowed" {
				t.Fatalf("payload=%#v", payload)
			}
			assertAudiobookshelfNativeResponse(t, payload)
		})
	}
}

func TestAudiobookshelfUnauthorizedResponses(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	accessToken, _ := audiobookshelfTestLogin(t, auth)
	tests := []struct {
		name    string
		path    string
		body    string
		headers map[string]string
	}{
		{
			name: "wrong password",
			path: "/audiobookshelf/login",
			body: `{"username":"admin","password":"wrong"}`,
		},
		{
			name: "authorize missing token",
			path: "/audiobookshelf/api/authorize",
		},
		{
			name:    "authorize invalid token",
			path:    "/audiobookshelf/api/authorize",
			headers: map[string]string{"Authorization": "Bearer invalid"},
		},
		{
			name: "refresh missing token",
			path: "/audiobookshelf/auth/refresh",
		},
		{
			name:    "access token cannot refresh",
			path:    "/audiobookshelf/auth/refresh",
			headers: map[string]string{"X-Refresh-Token": accessToken},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := audiobookshelfTestRequest(t, auth, http.MethodPost, test.path, test.body, test.headers)
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("code=%d body=%s", recorder.Code, recorder.Body.String())
			}
			var payload map[string]any
			decodeAudiobookshelfTestResponse(t, recorder, &payload)
			if payload["error"] == "" {
				t.Fatalf("missing error: %#v", payload)
			}
			assertAudiobookshelfNativeResponse(t, payload)
		})
	}
}

func TestAudiobookshelfBearerAndQueryTokenAuthorization(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	accessToken, _ := audiobookshelfTestLogin(t, auth)

	for _, test := range []struct {
		name    string
		path    string
		headers map[string]string
	}{
		{
			name:    "bearer",
			path:    "/audiobookshelf/api/authorize",
			headers: map[string]string{"Authorization": "Bearer " + accessToken},
		},
		{
			name: "query",
			path: "/audiobookshelf/api/authorize?token=" + accessToken,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := audiobookshelfTestRequest(t, auth, http.MethodPost, test.path, "", test.headers)
			if recorder.Code != http.StatusOK {
				t.Fatalf("code=%d body=%s", recorder.Code, recorder.Body.String())
			}
			var payload map[string]any
			decodeAudiobookshelfTestResponse(t, recorder, &payload)
			user := payload["user"].(map[string]any)
			if user["username"] != "admin" {
				t.Fatalf("payload=%#v", payload)
			}
		})
	}

	precedence := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/api/authorize?token="+accessToken, "", map[string]string{
		"Authorization": "Bearer invalid",
	})
	if precedence.Code != http.StatusUnauthorized {
		t.Fatalf("invalid bearer must not fall through to query token: code=%d body=%s", precedence.Code, precedence.Body.String())
	}
}

func TestAudiobookshelfRejectsExpiredAndTamperedTokens(t *testing.T) {
	auth, cfg := newAudiobookshelfTestAuth(t)
	expired := auth.issueToken(cfg, audiobookshelfAccessPurpose, auth.now().Add(-time.Second))
	valid := auth.issueToken(cfg, audiobookshelfAccessPurpose, auth.now().Add(time.Minute))
	parts := strings.Split(valid, ".")
	if strings.HasPrefix(parts[3], "X") {
		parts[3] = "Y" + parts[3][1:]
	} else {
		parts[3] = "X" + parts[3][1:]
	}
	tampered := strings.Join(parts, ".")

	for _, test := range []struct {
		name  string
		token string
	}{
		{name: "expired", token: expired},
		{name: "tampered", token: tampered},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/api/authorize", "", map[string]string{
				"Authorization": "Bearer " + test.token,
			})
			if recorder.Code != http.StatusUnauthorized {
				t.Fatalf("code=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestAudiobookshelfRefreshRotatesToken(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	_, firstRefreshToken := audiobookshelfTestLogin(t, auth)

	firstRefresh := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/auth/refresh", "", map[string]string{
		"X-Refresh-Token": firstRefreshToken,
	})
	if firstRefresh.Code != http.StatusOK {
		t.Fatalf("first refresh code=%d body=%s", firstRefresh.Code, firstRefresh.Body.String())
	}
	var refreshed audiobookshelfTestLoginResponse
	decodeAudiobookshelfTestResponse(t, firstRefresh, &refreshed)
	if refreshed.User.RefreshToken == nil || *refreshed.User.RefreshToken == "" || *refreshed.User.RefreshToken == firstRefreshToken {
		t.Fatalf("refresh token was not rotated: %#v", refreshed.User)
	}
	if refreshed.User.AccessToken == "" {
		t.Fatal("refresh response has no access token")
	}

	reused := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/auth/refresh", "", map[string]string{
		"X-Refresh-Token": firstRefreshToken,
	})
	if reused.Code != http.StatusUnauthorized {
		t.Fatalf("reused refresh code=%d body=%s", reused.Code, reused.Body.String())
	}

	secondRefresh := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/auth/refresh", "", map[string]string{
		"X-Refresh-Token": *refreshed.User.RefreshToken,
	})
	if secondRefresh.Code != http.StatusOK {
		t.Fatalf("rotated refresh code=%d body=%s", secondRefresh.Code, secondRefresh.Body.String())
	}

	authorized := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/api/authorize", "", map[string]string{
		"Authorization": "Bearer " + refreshed.User.AccessToken,
	})
	if authorized.Code != http.StatusOK {
		t.Fatalf("new access token code=%d body=%s", authorized.Code, authorized.Body.String())
	}
}

func TestAudiobookshelfRefreshPersistsAcrossAuthRestart(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	_, oldRefreshToken := audiobookshelfTestLogin(t, auth)

	restarted := newAudiobookshelfAuth(auth.paths)
	restarted.now = auth.now
	refresh := audiobookshelfTestRequest(t, restarted, http.MethodPost, "/audiobookshelf/auth/refresh", "", map[string]string{
		"X-Refresh-Token": oldRefreshToken,
	})
	if refresh.Code != http.StatusOK {
		t.Fatalf("refresh after restart code=%d body=%s", refresh.Code, refresh.Body.String())
	}
	var refreshed audiobookshelfTestLoginResponse
	decodeAudiobookshelfTestResponse(t, refresh, &refreshed)
	if refreshed.User.RefreshToken == nil || *refreshed.User.RefreshToken == "" {
		t.Fatalf("refresh after restart returned no token: %#v", refreshed.User)
	}

	restartedAgain := newAudiobookshelfAuth(auth.paths)
	restartedAgain.now = auth.now
	replayed := audiobookshelfTestRequest(t, restartedAgain, http.MethodPost, "/audiobookshelf/auth/refresh", "", map[string]string{
		"X-Refresh-Token": oldRefreshToken,
	})
	if replayed.Code != http.StatusUnauthorized {
		t.Fatalf("replayed old token code=%d body=%s", replayed.Code, replayed.Body.String())
	}
	continued := audiobookshelfTestRequest(t, restartedAgain, http.MethodPost, "/audiobookshelf/auth/refresh", "", map[string]string{
		"X-Refresh-Token": *refreshed.User.RefreshToken,
	})
	if continued.Code != http.StatusOK {
		t.Fatalf("rotated token after restart code=%d body=%s", continued.Code, continued.Body.String())
	}
}

func TestAudiobookshelfTokensSurviveServerRestart(t *testing.T) {
	home := t.TempDir()
	first, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := core.LoadConfig(first.paths)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AuthUsername = "admin"
	cfg.AuthPasswordHash, err = hashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(first.paths, cfg); err != nil {
		t.Fatal(err)
	}

	login := audiobookshelfTestRequest(t, first.handler(), http.MethodPost, "/audiobookshelf/login", `{"username":"admin","password":"secret"}`, map[string]string{
		"X-Return-Tokens": "true",
	})
	if login.Code != http.StatusOK {
		t.Fatalf("login code=%d body=%s", login.Code, login.Body.String())
	}
	var loginPayload audiobookshelfTestLoginResponse
	decodeAudiobookshelfTestResponse(t, login, &loginPayload)
	if loginPayload.ServerSettings.Version != audiobookshelfServerVersion {
		t.Fatalf("server settings version=%q", loginPayload.ServerSettings.Version)
	}
	if loginPayload.User.AccessToken == "" || loginPayload.User.RefreshToken == nil || *loginPayload.User.RefreshToken == "" {
		t.Fatalf("missing login tokens: %#v", loginPayload.User)
	}
	first.audiobookshelfSocket.Close()

	restarted, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.audiobookshelfSocket.Close)

	authorized := audiobookshelfTestRequest(t, restarted.handler(), http.MethodPost, "/audiobookshelf/api/authorize", "", map[string]string{
		"Authorization": "Bearer " + loginPayload.User.AccessToken,
	})
	if authorized.Code != http.StatusOK {
		t.Fatalf("authorize after server restart code=%d body=%s", authorized.Code, authorized.Body.String())
	}
	var authorizePayload audiobookshelfTestLoginResponse
	decodeAudiobookshelfTestResponse(t, authorized, &authorizePayload)
	if authorizePayload.ServerSettings.Version != audiobookshelfServerVersion {
		t.Fatalf("authorize server settings version=%q", authorizePayload.ServerSettings.Version)
	}

	refreshed := audiobookshelfTestRequest(t, restarted.handler(), http.MethodPost, "/audiobookshelf/auth/refresh", "", map[string]string{
		"X-Refresh-Token": *loginPayload.User.RefreshToken,
	})
	if refreshed.Code != http.StatusOK {
		t.Fatalf("refresh after server restart code=%d body=%s", refreshed.Code, refreshed.Body.String())
	}
	var refreshPayload audiobookshelfTestLoginResponse
	decodeAudiobookshelfTestResponse(t, refreshed, &refreshPayload)
	if refreshPayload.User.AccessToken == "" || refreshPayload.User.RefreshToken == nil || *refreshPayload.User.RefreshToken == "" {
		t.Fatalf("missing refreshed tokens: %#v", refreshPayload.User)
	}
}

func TestAudiobookshelfRefreshCookieFlow(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	login := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/login", `{"username":"admin","password":"secret"}`, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("login code=%d body=%s", login.Code, login.Body.String())
	}
	var payload audiobookshelfTestLoginResponse
	decodeAudiobookshelfTestResponse(t, login, &payload)
	if payload.User.RefreshToken != nil {
		t.Fatalf("cookie login exposed refresh token: %#v", payload.User.RefreshToken)
	}
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "refresh_token" || !cookies[0].HttpOnly {
		t.Fatalf("unexpected cookies: %#v", cookies)
	}

	request := httptest.NewRequest(http.MethodPost, "/audiobookshelf/auth/refresh", nil)
	request.AddCookie(cookies[0])
	recorder := httptest.NewRecorder()
	auth.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("cookie refresh code=%d body=%s", recorder.Code, recorder.Body.String())
	}
	decodeAudiobookshelfTestResponse(t, recorder, &payload)
	if payload.User.RefreshToken != nil {
		t.Fatalf("cookie refresh exposed refresh token: %#v", payload.User.RefreshToken)
	}
}

func TestAudiobookshelfRoutesDoNotMatchSimilarPaths(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	accessToken, _ := audiobookshelfTestLogin(t, auth)
	mux := http.NewServeMux()
	mux.Handle("/audiobookshelf", auth)
	mux.Handle("/audiobookshelf/", auth)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	for _, requestPath := range []string{
		"/audiobookshelf/api/authorize-extra",
		"/audiobookshelf/api/authorize/child",
		"/audiobookshelf/auth/refreshing",
	} {
		recorder := audiobookshelfTestRequest(t, mux, http.MethodPost, requestPath, "", map[string]string{
			"Authorization": "Bearer " + accessToken,
		})
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("path %q code=%d body=%s", requestPath, recorder.Code, recorder.Body.String())
		}
	}

	nonAudiobookshelf := audiobookshelfTestRequest(t, mux, http.MethodPost, "/audiobookshelfish/api/authorize", "", nil)
	if nonAudiobookshelf.Code != http.StatusNoContent {
		t.Fatalf("similar prefix was captured: code=%d body=%s", nonAudiobookshelf.Code, nonAudiobookshelf.Body.String())
	}
}

func TestAudiobookshelfAccessMiddleware(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	accessToken, _ := audiobookshelfTestLogin(t, auth)
	called := false
	protected := auth.requireAccessToken(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}))

	valid := audiobookshelfTestRequest(t, protected, http.MethodGet, "/future?token="+accessToken, "", nil)
	if valid.Code != http.StatusNoContent || !called {
		t.Fatalf("valid middleware request code=%d called=%v body=%s", valid.Code, called, valid.Body.String())
	}
	called = false
	invalid := audiobookshelfTestRequest(t, protected, http.MethodGet, "/future?token=invalid", "", nil)
	if invalid.Code != http.StatusUnauthorized || called {
		t.Fatalf("invalid middleware request code=%d called=%v body=%s", invalid.Code, called, invalid.Body.String())
	}
}

func newAudiobookshelfTestAuth(t *testing.T) (*audiobookshelfAuth, core.Config) {
	t.Helper()
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := hashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	cfg.AuthUsername = "admin"
	cfg.AuthPasswordHash = hash
	if err := core.SaveConfig(paths, cfg); err != nil {
		t.Fatal(err)
	}
	auth := newAudiobookshelfAuth(paths)
	fixedNow := time.Unix(1_800_000_000, 0).UTC()
	auth.now = func() time.Time { return fixedNow }
	return auth, cfg
}

func audiobookshelfTestLogin(t *testing.T, auth *audiobookshelfAuth) (string, string) {
	t.Helper()
	recorder := audiobookshelfTestRequest(t, auth, http.MethodPost, "/audiobookshelf/login", `{"username":"admin","password":"secret"}`, map[string]string{
		"X-Return-Tokens": "true",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("login code=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var payload audiobookshelfTestLoginResponse
	decodeAudiobookshelfTestResponse(t, recorder, &payload)
	if payload.User.AccessToken == "" || payload.User.RefreshToken == nil || *payload.User.RefreshToken == "" {
		t.Fatalf("missing login tokens: %#v", payload.User)
	}
	return payload.User.AccessToken, *payload.User.RefreshToken
}

func audiobookshelfTestRequest(t *testing.T, handler http.Handler, method string, target string, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func decodeAudiobookshelfTestResponse(t *testing.T, recorder *httptest.ResponseRecorder, target any) {
	t.Helper()
	if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("Content-Type=%q body=%s", contentType, recorder.Body.String())
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), target); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
}

func assertAudiobookshelfNativeResponse(t *testing.T, payload map[string]any) {
	t.Helper()
	for _, key := range []string{"code", "data", "msg"} {
		if _, exists := payload[key]; exists {
			t.Fatalf("Flowpan response wrapper leaked into Audiobookshelf payload: %#v", payload)
		}
	}
}

func assertAudiobookshelfJSONArray(t *testing.T, payload map[string]any, key string) {
	t.Helper()
	value, exists := payload[key]
	if !exists {
		t.Fatalf("missing array %q in %#v", key, payload)
	}
	if _, ok := value.([]any); !ok {
		t.Fatalf("%s=%#v, want JSON array", key, value)
	}
}

// TestAudiobookshelfModernClientReconnect follows the official app's
// setUserAndConnection oldAuthToken predicate on /api/authorize responses.
func TestAudiobookshelfModernClientReconnect(t *testing.T) {
	auth, _ := newAudiobookshelfTestAuth(t)
	access, refresh := audiobookshelfTestLogin(t, auth)
	check := func(label string, current *audiobookshelfAuth, token string) {
		t.Helper()
		res := audiobookshelfTestRequest(t, current, http.MethodPost, "/audiobookshelf/api/authorize", "", map[string]string{"Authorization": "Bearer " + token})
		if res.Code != http.StatusOK {
			t.Fatalf("%s authorize status=%d", label, res.Code)
		}
		var payload map[string]any
		decodeAudiobookshelfTestResponse(t, res, &payload)
		user := payload["user"].(map[string]any)
		forceRelogin := user["accessToken"] == nil && (user["token"] == token || user["isOldToken"] == true)
		t.Logf("%s authorize=200 oldAuthToken=%t", label, forceRelogin)
		if forceRelogin {
			t.Errorf("%s: modern access token misclassified as legacy token", label)
		}
		if user["accessToken"] != nil || user["refreshToken"] != nil {
			t.Errorf("%s: authorize must not issue session tokens", label)
		}
	}
	check("reconnect", auth, access)
	restarted := newAudiobookshelfAuth(auth.paths)
	restarted.now = auth.now
	check("restart", restarted, access)
	now := auth.now().Add(2 * time.Hour)
	restarted.now = func() time.Time { return now }
	res := audiobookshelfTestRequest(t, restarted, http.MethodPost, "/audiobookshelf/auth/refresh", "", map[string]string{"X-Refresh-Token": refresh})
	if res.Code != http.StatusOK {
		t.Fatalf("refresh status=%d", res.Code)
	}
	var payload audiobookshelfTestLoginResponse
	decodeAudiobookshelfTestResponse(t, res, &payload)
	if payload.User.AccessToken == "" || payload.User.RefreshToken == nil || *payload.User.RefreshToken == "" {
		t.Fatal("refresh missing tokens")
	}
	check("refreshed", restarted, payload.User.AccessToken)
}
