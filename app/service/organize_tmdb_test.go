package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOrganizeTMDBDetailsParsesCredits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/3/movie/1" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("append_to_response"); got != "credits" {
			t.Fatalf("missing credits append: %q", got)
		}
		_, _ = w.Write([]byte(`{"id":1,"title":"Movie","credits":{"cast":[{"id":10,"name":"Actor A","character":"Hero","order":0,"profile_path":"/a.jpg"},{"id":11,"original_name":"Actor B","order":2}]}}`))
	}))
	defer server.Close()

	client := &organizeTMDBClient{httpClient: server.Client(), baseURL: server.URL + "/3", apiKey: "key", language: "zh-CN"}
	info, err := client.details(context.Background(), "movie", "1")
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Actors) != 2 {
		t.Fatalf("expected two actors, got %+v", info.Actors)
	}
	first := info.Actors[0]
	if first.TMDBID != "10" || first.Name != "Actor A" || first.Role != "Hero" || first.Order != 0 || first.ProfilePath != "/a.jpg" {
		t.Fatalf("unexpected first actor: %+v", first)
	}
	if info.Actors[1].Name != "Actor B" || info.Actors[1].Order != 2 {
		t.Fatalf("unexpected second actor: %+v", info.Actors[1])
	}
}

func TestOrganizeTMDBSearchFallsBackToEnglishName(t *testing.T) {
	var searches []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/3/search/tv":
			query := r.URL.Query().Get("query")
			searches = append(searches, query)
			if query == "Souryo to Majiwaru Shikiyoku no Yoru ni" {
				_, _ = w.Write([]byte(`{"results":[{"id":70998,"name":"Correct Title","original_name":"Souryo to Majiwaru Shikiyoku no Yoru ni","first_air_date":"2017-04-02"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "/3/tv/70998":
			_, _ = w.Write([]byte(`{"id":70998,"name":"Correct Title","first_air_date":"2017-04-02","genres":[{"id":16,"name":"Animation"}],"origin_country":["JP"],"original_language":"ja"}`))
		case "/3/tv/70998/season/1":
			_, _ = w.Write([]byte(`{"name":"Season 1","air_date":"2017-04-02","episodes":[{"episode_number":10,"name":"Episode 10"}]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client := &organizeTMDBClient{
		httpClient: server.Client(),
		baseURL:    server.URL + "/3",
		apiKey:     "key",
		language:   "zh-CN",
	}
	info, err := client.recognize(context.Background(), organizeVideoInfo{
		Name:      "Bad Alias",
		EnName:    "Souryo to Majiwaru Shikiyoku no Yoru ni",
		Type:      "tv",
		SeasonNum: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.TMDBID != "70998" || info.Title != "Correct Title" {
		t.Fatalf("unexpected tmdb info: %+v", info)
	}
	if len(searches) != 2 || searches[0] != "Bad Alias" || searches[1] != "Souryo to Majiwaru Shikiyoku no Yoru ni" {
		t.Fatalf("unexpected search order: %+v", searches)
	}
}

func TestOrganizeTMDBSeasonParsesEpisodeStills(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/3/tv/123/season/1" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"name":"Season 1","episodes":[{"id":1001,"episode_number":1,"name":"第一集","air_date":"2024-01-01","still_path":"/s01e01.jpg"},{"id":1002,"episode_number":2,"name":"第二集","air_date":"2024-01-08","still_path":"/s01e02.jpg"}]}`))
	}))
	defer server.Close()

	client := &organizeTMDBClient{
		httpClient: server.Client(),
		baseURL:    server.URL + "/3",
		apiKey:     "key",
		language:   "zh-CN",
	}
	season, err := client.season(context.Background(), "123", 1)
	if err != nil {
		t.Fatal(err)
	}
	if season.EpisodeStills[1] != "/s01e01.jpg" || season.EpisodeStills[2] != "/s01e02.jpg" {
		t.Fatalf("episode stills not parsed: %#v", season.EpisodeStills)
	}
	if season.EpisodeIDs[1] != "1001" || season.EpisodeAirDates[1] != "2024-01-01" {
		t.Fatalf("episode metadata not parsed: ids=%#v air_dates=%#v", season.EpisodeIDs, season.EpisodeAirDates)
	}
}

func TestOrganizeTMDBGroupCacheReusesSeriesInfo(t *testing.T) {
	rt := organizeRuntime{tmdbGroupCache: map[string]organizeTMDBInfo{}}
	first := organizeVideoInfo{
		Type:       "tv",
		EnName:     "Souryo to Majiwaru Shikiyoku no Yoru ni",
		ParentName: "[H-Enc] Souryo to Majiwaru Shikiyoku no Yoru ni... (BDRip 1080p HEVC FLAC)",
	}
	want := organizeTMDBInfo{TMDBID: "70998", Type: "tv", Title: "Correct Title"}
	rt.rememberTMDBGroup(first, want)

	got, ok := rt.cachedTMDBGroup(organizeVideoInfo{
		Type:       "tv",
		EnName:     "Souryo to Majiwaru Shikiyoku no Yoru ni",
		ParentName: "[H-Enc] Souryo to Majiwaru Shikiyoku no Yoru ni... (BDRip 1080p HEVC FLAC)",
	})
	if !ok || got.TMDBID != want.TMDBID {
		t.Fatalf("expected cached tmdb info, got ok=%t info=%+v", ok, got)
	}
}

func TestOrganizeTMDBGroupCacheDoesNotUseSeasonDirAlone(t *testing.T) {
	rt := organizeRuntime{tmdbGroupCache: map[string]organizeTMDBInfo{}}
	rt.rememberTMDBGroup(organizeVideoInfo{
		Type:       "tv",
		ParentName: "Season 1",
	}, organizeTMDBInfo{TMDBID: "111", Type: "tv", Title: "Wrong Series"})

	if got, ok := rt.cachedTMDBGroup(organizeVideoInfo{
		Type:       "tv",
		ParentName: "Season 1",
	}); ok {
		t.Fatalf("season directory alone should not hit group cache: %+v", got)
	}
}

func TestOrganizeTMDBGroupCacheKeepsExplicitTMDBID(t *testing.T) {
	rt := organizeRuntime{tmdbGroupCache: map[string]organizeTMDBInfo{}}
	rt.rememberTMDBGroup(organizeVideoInfo{
		Type:   "tv",
		TMDBID: "111",
	}, organizeTMDBInfo{TMDBID: "111", Type: "tv", Title: "Cached Series"})

	if got, ok := rt.cachedTMDBGroup(organizeVideoInfo{
		Type:   "tv",
		TMDBID: "222",
	}); ok {
		t.Fatalf("different explicit tmdb id should not hit group cache: %+v", got)
	}
}
