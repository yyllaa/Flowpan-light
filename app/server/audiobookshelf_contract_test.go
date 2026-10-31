package server

import (
	"fmt"
	"net/http"
	"testing"

	"flowpan/app/core"
)

func TestAudiobookshelfSamePortContract(t *testing.T) {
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
	for range 3 {
		scanAudiobookLibraryFixture(t, store)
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

	handler := s.handler()
	login := audiobookshelfTestRequest(t, handler, http.MethodPost, "/audiobookshelf/login", `{"username":"admin","password":"secret"}`, map[string]string{
		"X-Return-Tokens": "true",
	})
	if login.Code != http.StatusOK {
		t.Fatalf("login code=%d body=%s", login.Code, login.Body.String())
	}
	var loginPayload audiobookshelfTestLoginResponse
	decodeAudiobookshelfTestResponse(t, login, &loginPayload)
	if loginPayload.User.AccessToken == "" || loginPayload.User.RefreshToken == nil || *loginPayload.User.RefreshToken == "" {
		t.Fatalf("missing login tokens: %#v", loginPayload.User)
	}
	accessToken := loginPayload.User.AccessToken
	refreshToken := *loginPayload.User.RefreshToken

	t.Run("native array responses", func(t *testing.T) {
		me := audiobookRouteRequest(t, handler, http.MethodGet, "/audiobookshelf/api/me", "", accessToken)
		if me.Code != http.StatusOK {
			t.Fatalf("GET /api/me code=%d body=%s", me.Code, me.Body.String())
		}
		var user map[string]any
		decodeAudiobookshelfTestResponse(t, me, &user)
		for _, key := range []string{"mediaProgress", "seriesHideFromContinueListening", "bookmarks", "librariesAccessible", "itemTagsSelected"} {
			assertAudiobookshelfJSONArray(t, user, key)
		}

		inProgress := audiobookRouteRequest(t, handler, http.MethodGet, "/audiobookshelf/api/me/items-in-progress", "", accessToken)
		if inProgress.Code != http.StatusOK {
			t.Fatalf("GET /api/me/items-in-progress code=%d body=%s", inProgress.Code, inProgress.Body.String())
		}
		var progressPayload map[string]any
		decodeAudiobookshelfTestResponse(t, inProgress, &progressPayload)
		assertAudiobookshelfJSONArray(t, progressPayload, "libraryItems")

		personalized := audiobookRouteRequest(t, handler, http.MethodGet, "/audiobookshelf/api/libraries/"+audiobookLibraryID+"/personalized", "", accessToken)
		if personalized.Code != http.StatusOK {
			t.Fatalf("GET personalized code=%d body=%s", personalized.Code, personalized.Body.String())
		}
		var shelves []any
		decodeAudiobookshelfTestResponse(t, personalized, &shelves)
		if len(shelves) == 0 {
			t.Fatalf("personalized response is not a populated array: %s", personalized.Body.String())
		}
	})

	t.Run("optional client probes", func(t *testing.T) {
		arrayRoutes := []struct {
			path string
			key  string
		}{
			{"/audiobookshelf/api/libraries/" + audiobookLibraryID + "/collections", "results"},
			{"/audiobookshelf/api/libraries/" + audiobookLibraryID + "/playlists", "results"},
			{"/audiobookshelf/api/collections", "collections"},
			{"/api/collections", "collections"},
			{"/audiobookshelf/api/playlists", "playlists"},
			{"/audiobookshelf/api/tags", "tags"},
			{"/audiobookshelf/api/genres", "genres"},
			{"/audiobookshelf/api/me/listening-sessions?itemsPerPage=15&page=2", "sessions"},
		}
		for _, route := range arrayRoutes {
			response := audiobookRouteRequest(t, handler, http.MethodGet, route.path, "", accessToken)
			if response.Code != http.StatusOK {
				t.Fatalf("GET %s code=%d body=%s", route.path, response.Code, response.Body.String())
			}
			var payload map[string]any
			decodeAudiobookshelfTestResponse(t, response, &payload)
			assertAudiobookshelfJSONArray(t, payload, route.key)
			if route.key == "sessions" && (payload["itemsPerPage"] != float64(15) || payload["page"] != float64(2)) {
				t.Fatalf("listening sessions pagination mismatch: %#v", payload)
			}
		}

		stats := audiobookRouteRequest(t, handler, http.MethodGet, "/audiobookshelf/api/libraries/"+audiobookLibraryID+"/stats", "", accessToken)
		if stats.Code != http.StatusOK {
			t.Fatalf("GET library stats code=%d body=%s", stats.Code, stats.Body.String())
		}
		var statsPayload map[string]any
		decodeAudiobookshelfTestResponse(t, stats, &statsPayload)
		if statsPayload["totalItems"] != float64(3) || statsPayload["numAudioTrack"] == nil {
			t.Fatalf("library stats mismatch: %#v", statsPayload)
		}

		listeningStats := audiobookRouteRequest(t, handler, http.MethodGet, "/audiobookshelf/api/me/listening-stats", "", accessToken)
		if listeningStats.Code != http.StatusOK {
			t.Fatalf("GET listening stats code=%d body=%s", listeningStats.Code, listeningStats.Body.String())
		}
		var listeningStatsPayload map[string]any
		decodeAudiobookshelfTestResponse(t, listeningStats, &listeningStatsPayload)
		assertAudiobookshelfJSONArray(t, listeningStatsPayload, "recentSessions")
		for _, key := range []string{"items", "days", "dayOfWeek"} {
			if _, ok := listeningStatsPayload[key].(map[string]any); !ok {
				t.Fatalf("listening stats %s is not an object: %#v", key, listeningStatsPayload[key])
			}
		}
	})

	t.Run("items page and limit", func(t *testing.T) {
		ids := make([]string, 0, 2)
		for pageNumber := range 2 {
			path := fmt.Sprintf("/audiobookshelf/api/libraries/%s/items?limit=1&page=%d", audiobookLibraryID, pageNumber)
			response := audiobookRouteRequest(t, handler, http.MethodGet, path, "", accessToken)
			if response.Code != http.StatusOK {
				t.Fatalf("GET page %d code=%d body=%s", pageNumber, response.Code, response.Body.String())
			}
			var page struct {
				Results []struct {
					ID string `json:"id"`
				} `json:"results"`
				Total  int `json:"total"`
				Limit  int `json:"limit"`
				Page   int `json:"page"`
				Offset int `json:"offset"`
			}
			decodeAudiobookshelfTestResponse(t, response, &page)
			if page.Total != 3 || page.Limit != 1 || page.Page != pageNumber || page.Offset != pageNumber || len(page.Results) != 1 {
				t.Fatalf("page %d contract mismatch: %+v", pageNumber, page)
			}
			ids = append(ids, page.Results[0].ID)
		}
		if ids[0] == "" || ids[0] == ids[1] {
			t.Fatalf("pagination returned duplicate items: %q", ids)
		}
	})

	t.Run("refresh rotates across auth instances", func(t *testing.T) {
		refreshAuth := newAudiobookshelfAuth(s.paths)
		refreshed := audiobookshelfTestRequest(t, refreshAuth, http.MethodPost, "/audiobookshelf/auth/refresh", "", map[string]string{
			"X-Refresh-Token": refreshToken,
		})
		if refreshed.Code != http.StatusOK {
			t.Fatalf("cross-instance refresh code=%d body=%s", refreshed.Code, refreshed.Body.String())
		}
		var refreshedPayload audiobookshelfTestLoginResponse
		decodeAudiobookshelfTestResponse(t, refreshed, &refreshedPayload)
		if refreshedPayload.User.RefreshToken == nil || *refreshedPayload.User.RefreshToken == "" || *refreshedPayload.User.RefreshToken == refreshToken {
			t.Fatalf("refresh token was not rotated: %#v", refreshedPayload.User)
		}

		replayAuth := newAudiobookshelfAuth(s.paths)
		replayed := audiobookshelfTestRequest(t, replayAuth, http.MethodPost, "/audiobookshelf/auth/refresh", "", map[string]string{
			"X-Refresh-Token": refreshToken,
		})
		if replayed.Code != http.StatusUnauthorized {
			t.Fatalf("replayed refresh token code=%d body=%s", replayed.Code, replayed.Body.String())
		}
	})
}
