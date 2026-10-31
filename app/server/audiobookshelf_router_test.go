package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"flowpan/app/core"
)

func TestAudiobookshelfMountedUnderProjectPort(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	s.handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/audiobookshelf/status", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestAudiobookshelfSamePortLibraryAndDirectPlay(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.audiobookshelfSocket.Close)
	store, err := s.audiobookService()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	book := scanAudiobookLibraryFixture(t, store)
	tracks, err := store.AllTracks(t.Context(), book.ID)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("tracks=%d err=%v", len(tracks), err)
	}

	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AuthUsername = "admin"
	cfg.AuthPasswordHash, err = hashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfig(s.paths, cfg); err != nil {
		t.Fatal(err)
	}

	login := audiobookRouteRequest(t, s.handler(), http.MethodPost, "/login", `{"username":"admin","password":"secret"}`, "")
	if login.Code != http.StatusOK {
		t.Fatalf("login code=%d body=%s", login.Code, login.Body.String())
	}
	var loginPayload audiobookshelfTestLoginResponse
	if err := json.Unmarshal(login.Body.Bytes(), &loginPayload); err != nil {
		t.Fatal(err)
	}
	token := loginPayload.User.AccessToken
	if token == "" {
		t.Fatal("missing access token")
	}

	for _, path := range []string{
		"/api/libraries",
		"/api/libraries/" + audiobookLibraryID + "/items?limit=20&page=0",
		"/api/items/" + book.ID + "?expanded=1",
	} {
		response := audiobookRouteRequest(t, s.handler(), http.MethodGet, path, "", token)
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s code=%d body=%s", path, response.Code, response.Body.String())
		}
	}

	play := audiobookRouteRequest(t, s.handler(), http.MethodPost, "/api/items/"+book.ID+"/play", `{}`, token)
	if play.Code != http.StatusOK {
		t.Fatalf("play code=%d body=%s", play.Code, play.Body.String())
	}
	var session struct {
		AudioTracks []struct {
			ContentURL string `json:"contentUrl"`
		} `json:"audioTracks"`
	}
	if err := json.Unmarshal(play.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if len(session.AudioTracks) != 1 || !strings.HasPrefix(session.AudioTracks[0].ContentURL, "/public/session/") {
		t.Fatalf("unexpected session: %s", play.Body.String())
	}

	request := httptest.NewRequest(http.MethodGet, session.AudioTracks[0].ContentURL, nil)
	request.Header.Set("Range", "bytes=0-3")
	stream := httptest.NewRecorder()
	s.handler().ServeHTTP(stream, request)
	if stream.Code != http.StatusPartialContent || stream.Body.Len() != 4 {
		t.Fatalf("stream code=%d len=%d headers=%v", stream.Code, stream.Body.Len(), stream.Header())
	}

	downloadPath := "/api/items/" + book.ID + "/file/" + tracks[0].ID + "/download?token=" + url.QueryEscape(token)
	downloadRequest := httptest.NewRequest(http.MethodGet, downloadPath, nil)
	downloadRequest.Header.Set("Range", "bytes=0-3")
	download := httptest.NewRecorder()
	s.handler().ServeHTTP(download, downloadRequest)
	if download.Code != http.StatusPartialContent || download.Body.Len() != 4 || download.Header().Get("Content-Disposition") == "" {
		t.Fatalf("download code=%d len=%d headers=%v", download.Code, download.Body.Len(), download.Header())
	}
}

func audiobookRouteRequest(t *testing.T, handler http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
