package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"flowpan/app/p115"
)

const tulsaRelease = "塔尔萨之王.Tulsa.King.S03.2025.2160p.WEB-DL.DDP5.1.H265-Pure@HDSWEB"

func TestOrganizeSeriesIdentityParsing(t *testing.T) {
	for _, input := range []string{tulsaRelease, tulsaRelease + ".mkv", tulsaRelease + "/E10.mkv", "待整理/" + tulsaRelease + "/E10.mkv"} {
		v := newOrganizeVideoInfo(input, 0, OrganizeConfigPayload{})
		if v.Name != "塔尔萨之王" || v.EnName != "Tulsa King" || v.Year != "2025" || v.Type != "tv" {
			t.Errorf("input=%s name=%q en=%q year=%q type=%q", input, v.Name, v.EnName, v.Year, v.Type)
		}
	}
}

func TestOrganizeSeriesIdentityCache(t *testing.T) {
	for _, parent := range []string{"待整理", "我的收藏", "电视剧", "Batch.2025"} {
		t.Run(parent, func(t *testing.T) {
			rt := organizeRuntime{tmdbGroupCache: map[string]organizeTMDBInfo{}, aiGroupCache: map[string]organizeAIResult{}}
			wolf := newOrganizeVideoInfo(parent+"/狼王.Wolf.King.S01.2025/Wolf.King.S01E01.2025.mkv", 0, OrganizeConfigPayload{})
			rt.rememberTMDBGroup(wolf, organizeTMDBInfo{Type: "tv", TMDBID: "999001", Title: "狼王"})
			rt.rememberAIGroup(wolf, organizeAIResult{Type: "tv", Name: "狼王", TMDBID: "999001"})
			for _, ep := range []int{1, 5, 10} {
				v := newOrganizeVideoInfo(fmt.Sprintf("%s/%s/Tulsa.King.S03E%02d.2025.mkv", parent, tulsaRelease, ep), 0, OrganizeConfigPayload{})
				if got, hit := rt.cachedTMDBGroup(v); hit {
					t.Errorf("TMDB cross-show cache episode=%d got=%+v", ep, got)
				}
				if got, hit := rt.cachedAIGroup(v); hit {
					t.Errorf("AI cross-show cache episode=%d got=%+v", ep, got)
				}
			}
			next := newOrganizeVideoInfo(parent+"/狼王.Wolf.King.S01.2025/Wolf.King.S01E02.2025.mkv", 0, OrganizeConfigPayload{})
			if _, hit := rt.cachedTMDBGroup(next); !hit {
				t.Error("same-show TMDB cache lost")
			}
			if _, hit := rt.cachedAIGroup(next); !hit {
				t.Error("same-show AI cache lost")
			}
		})
	}
	// A shared translated title must not override conflicting original titles or years.
	rt := organizeRuntime{tmdbGroupCache: map[string]organizeTMDBInfo{}}
	first := organizeVideoInfo{Type: "tv", Name: "同名剧", EnName: "First Show", Year: "2025"}
	rt.rememberTMDBGroup(first, organizeTMDBInfo{Type: "tv", TMDBID: "11"})
	for _, v := range []organizeVideoInfo{
		{Type: "tv", Name: "同名剧", EnName: "Second Show", Year: "2025"},
		{Type: "tv", Name: "同名剧", EnName: "First Show", Year: "2000"},
		{Type: "tv", EnName: "mkv", ParentName: "Shared", GrandParentName: "Batch"},
	} {
		if _, hit := rt.cachedTMDBGroup(v); hit {
			t.Errorf("identity conflict accepted: %+v", v)
		}
	}
}

func TestOrganizeSeriesIdentityEndToEnd(t *testing.T) {
	organizeTMDBCacheMu.Lock()
	organizeTMDBMediaCache = map[string]organizeTMDBInfo{}
	organizeTMDBSeasonCache = map[string]organizeSeasonInfo{}
	organizeTMDBCacheMu.Unlock()
	searches, details := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/3/search/tv":
			searches++
			if y := r.URL.Query().Get("first_air_date_year"); y != "" {
				t.Errorf("season year incorrectly filters series premiere: %s", y)
			}
			fmt.Fprint(w, `{"results":[{"id":999001,"name":"狼王","original_name":"Wolf King","first_air_date":"2025-01-01"},{"id":999003,"name":"塔尔萨之王","original_name":"Tulsa King","first_air_date":"1990-01-01"},{"id":153312,"name":"塔尔萨之王","original_name":"Tulsa King","first_air_date":"2022-11-13"}]}`)
		case "/3/tv/999003/season/3":
			fmt.Fprint(w, `{"name":"Season 3","air_date":"1993-01-01","episodes":[]}`)
		case "/3/tv/153312":
			details++
			fmt.Fprint(w, `{"id":153312,"name":"塔尔萨之王","original_name":"Tulsa King","first_air_date":"2022-11-13"}`)
		case "/3/tv/153312/season/3":
			fmt.Fprint(w, `{"name":"Season 3","air_date":"2025-09-21","episodes":[]}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.Error(w, "unexpected", 404)
		}
	}))
	defer server.Close()
	rt, err := newOrganizeRuntime(OrganizeConfigPayload{MediaExts: "mkv", GPTStatus: "disabled", TVDirRule: "{title}", TVFileRule: "{{title}} - {{season_episode}}{% if episode %} - 第 {{episode}} 集{% endif %}{{fileExt}}"})
	if err != nil {
		t.Fatal(err)
	}
	rt.tmdb = &organizeTMDBClient{httpClient: server.Client(), baseURL: server.URL + "/3", apiKey: "local-test", language: "zh-CN"}
	wolf := newOrganizeVideoInfo("我的收藏/狼王.Wolf.King.S01.2025/Wolf.King.S01E01.2025.mkv", 0, rt.cfg)
	rt.rememberTMDBGroup(wolf, organizeTMDBInfo{TMDBID: "999001", Type: "tv", Title: "狼王"})
	for _, ep := range []int{1, 5, 10} {
		name := fmt.Sprintf("Tulsa.King.S03E%02d.2025.mkv", ep)
		media, err := rt.recognize(context.Background(), p115.Entry{Name: name, Path: "我的收藏/" + tulsaRelease + "/" + name})
		want := fmt.Sprintf("塔尔萨之王 - S03E%02d - 第 %d 集.mkv", ep, ep)
		if err != nil || media.TMDBID != "153312" || media.FileName != want {
			t.Errorf("episode=%d id=%s file=%q err=%v", ep, media.TMDBID, media.FileName, err)
		}
		t.Logf("episode=%d id=%s filename=%s", ep, media.TMDBID, media.FileName)
	}
	if searches != 1 || details != 1 {
		t.Errorf("same-show reuse: searches=%d details=%d want 1 each", searches, details)
	}
	// A season-year mismatch must still reject every candidate, not select the first result.
	if got, err := rt.tmdb.recognize(context.Background(), organizeVideoInfo{Name: "Tulsa King", Type: "tv", Year: "2040", SeasonNum: 3}); err == nil {
		t.Errorf("wrong season year accepted: %+v", got)
	}
	// Series premiere year in a later-season filename remains supported.
	if got, err := rt.tmdb.recognize(context.Background(), organizeVideoInfo{Name: "Tulsa King", Type: "tv", Year: "2022", SeasonNum: 3}); err != nil || got.TMDBID != "153312" {
		t.Errorf("series year rejected: %+v %v", got, err)
	}
}
