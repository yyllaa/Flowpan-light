package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"flowpan/app/core"
	"flowpan/app/p115"
)

func testOrganizeRuntime(t *testing.T) organizeRuntime {
	t.Helper()
	tmdb := newTestOrganizeTMDBServer(t)
	rt, err := newOrganizeRuntime(OrganizeConfigPayload{
		MoviePath:       "/电影",
		TVPath:          "/剧集",
		MediaExts:       "mp4,mkv",
		SidecarExts:     "srt,ass,nfo,jpg",
		MovieDirRule:    "{title} ({year})",
		MovieFileRule:   "{title}.{year}<.{resource_pix}>",
		TVDirRule:       "{title} ({year})",
		TVSeasonDirRule: "Season {season_num:02d}",
		TVFileRule:      "{title}.{year}.{season_episode}<.{resource_pix}>",
		CategoryRules:   "",
		TidyRules:       "",
		TMDBDomain:      "api.tmdb.org",
		TMDBImageDomain: "https://image.tmdb.org",
		TMDBLanguage:    "zh-CN",
		GPTStatus:       "disabled",
	})
	if err != nil {
		t.Fatal(err)
	}
	rt.tmdb = tmdb
	return rt
}

func TestOrganizeRuntimeApplyAIUsesFallbackProvider(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]string{
					"content": `{"name":"西虹市首富","year":"2018","type":"movie","season":null,"episode":null,"tmdb_id":"","confidence":0.98,"reason":"片名明确"}`,
				},
			}},
		})
	}))
	defer fallback.Close()

	cfg := OrganizeConfigPayload{
		MediaExts: "mp4,mkv",
		AIConfig: AIConfigPayload{
			Primary: AIProviderConfig{
				Name:    "主 AI",
				BaseURL: primary.URL,
				Model:   "primary-model",
				APIKey:  "test-key",
				WireAPI: "chat_completions",
			},
			Fallbacks: []AIProviderConfig{{
				Name:    "备用 AI",
				BaseURL: fallback.URL,
				Model:   "fallback-model",
				APIKey:  "test-key",
				WireAPI: "chat_completions",
			}},
			TimeoutMS: 2000,
		},
	}
	rt, err := newOrganizeRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	rt.paths = core.Paths{ConfigDir: t.TempDir()}
	video := newOrganizeVideoInfo("no tmdb movie.mkv", 0, cfg)
	got := rt.applyAI(context.Background(), video, "no tmdb movie.mkv")
	if got.Name != "西虹市首富" || got.Year != "2018" || got.Type != "movie" {
		t.Fatalf("applyAI() = %+v, want fallback AI result", got)
	}
}

func newTestOrganizeTMDBServer(t *testing.T) *organizeTMDBClient {
	t.Helper()
	type entry struct {
		mediaType string
		title     string
		year      string
	}
	nextID := int64(1000)
	items := map[string]entry{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/3/search/") {
			title := strings.TrimSpace(r.URL.Query().Get("query"))
			if title == "" || strings.Contains(strings.ToLower(title), "no tmdb") {
				_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
				return
			}
			mediaType := "movie"
			year := strings.TrimSpace(r.URL.Query().Get("year"))
			if strings.HasSuffix(r.URL.Path, "/tv") {
				mediaType = "tv"
				year = strings.TrimSpace(r.URL.Query().Get("first_air_date_year"))
			}
			nextID++
			id := strconv.FormatInt(nextID, 10)
			items[id] = entry{mediaType: mediaType, title: title, year: year}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"id": id, "title": title, "name": title, "release_date": year + "-01-01", "first_air_date": year + "-01-01"}}})
			return
		}
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) >= 3 && parts[0] == "3" && (parts[1] == "movie" || parts[1] == "tv") {
			id := parts[2]
			item := items[id]
			if item.title == "" {
				item = entry{mediaType: parts[1], title: "Mock Title"}
			}
			raw := map[string]any{
				"id":                id,
				"overview":          "mock",
				"original_language": "zh",
				"genres":            []map[string]any{{"id": 18, "name": "剧情"}},
			}
			if parts[1] == "tv" {
				raw["name"] = item.title
				if item.year != "" {
					raw["first_air_date"] = item.year + "-01-01"
				}
				raw["origin_country"] = []string{"CN"}
			} else {
				raw["title"] = item.title
				if item.year != "" {
					raw["release_date"] = item.year + "-01-01"
				}
				raw["production_countries"] = []map[string]any{{"iso_3166_1": "CN"}}
			}
			_ = json.NewEncoder(w).Encode(raw)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"episodes": []any{}})
	}))
	t.Cleanup(server.Close)
	return &organizeTMDBClient{
		httpClient: server.Client(),
		baseURL:    server.URL + "/3",
		apiKey:     "test",
		language:   "zh-CN",
	}
}

func TestOrganizeVideoInfoTVEpisode(t *testing.T) {
	info := newOrganizeVideoInfo("/FlowpanTransfer/Spider-Noir.S01E04.2160p.AMZN.WEB-DL.mkv", 0, OrganizeConfigPayload{})
	if info.Type != "tv" || info.title() != "Spider Noir" || info.SeasonNum != 1 || info.EpisodeNum != 4 || info.ResourcePix != "2160p" || info.ResourceSource != "WEB-DL" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestOrganizeVideoInfoFlatSourceKeepsFilenameSeriesTitle(t *testing.T) {
	info := newOrganizeVideoInfo("/整理/如果历史是一群喵.When.History.Meows.S13E11.2026.2160p.WEB-DL.H265.AAC-ADWeb.mkv", 0, OrganizeConfigPayload{})
	if info.Type != "tv" || info.title() != "如果历史是一群喵" || info.SeasonNum != 13 || info.EpisodeNum != 11 || info.SeasonEpisode != "S13E11" {
		t.Fatalf("unexpected flat-source info: %+v", info)
	}
}

func TestOrganizeSeasonNumberNormalizesExistingNames(t *testing.T) {
	for _, name := range []string{"Season 1", "Season 01", "S01", "第1季", "第 01 季"} {
		if got := organizeSeasonNumber(name); got != 1 {
			t.Fatalf("organizeSeasonNumber(%q) = %d, want 1", name, got)
		}
	}
}

func TestOrganizeVideoInfoChineseEpisodeZeroDefaultsSeasonOne(t *testing.T) {
	info := newOrganizeVideoInfo("/FlowpanTransfer/【HD 720P】【王牌御史】第00集【Ace censor】.flv", 0, OrganizeConfigPayload{})
	if info.Type != "tv" || info.title() != "王牌御史" || info.SeasonNum != 1 || info.EpisodeNum != 0 || !info.EpisodeExplicit || info.SeasonEpisode != "S01E00" || info.ResourcePix != "720p" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestOrganizeVideoInfoChineseEpisodeZeroKeepsSeasonZeroDir(t *testing.T) {
	info := newOrganizeVideoInfo("/王牌御史/Season 0/【HD 720P】【王牌御史】第00集【Ace censor】.flv", 0, OrganizeConfigPayload{})
	if info.Type != "tv" || info.title() != "王牌御史" || info.SeasonNum != 0 || !info.SeasonExplicit || info.EpisodeNum != 0 || !info.EpisodeExplicit || info.SeasonEpisode != "S00E00" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestOrganizeVideoInfoUsesQuotedChineseTitleFromReleaseFolder(t *testing.T) {
	info := newOrganizeVideoInfo("/【zero搬运】【国产动漫】《王牌御史》 【全40集】【720P】【Ace censor】/第00集.flv", 0, OrganizeConfigPayload{})
	if info.title() != "王牌御史" || info.SeasonEpisode != "S01E00" {
		t.Fatalf("title = %q, info = %+v", info.title(), info)
	}
}

func TestOrganizeVideoInfoKeepsExplicitSeasonZero(t *testing.T) {
	info := newOrganizeVideoInfo("/FlowpanTransfer/无职转生：到了异世界就拿出真本事.2021.S00E01.第1集.1080p.BDRip.H.264.mp4", 0, OrganizeConfigPayload{})
	data := info.toMap()
	if info.Type != "tv" || info.SeasonNum != 0 || !info.SeasonExplicit || info.EpisodeNum != 1 || info.SeasonEpisode != "S00E01" {
		t.Fatalf("unexpected season zero info: %+v", info)
	}
	if data["season"] != 0 || data["season_padded"] != "00" {
		t.Fatalf("unexpected season zero template data: %#v", data)
	}
}

func TestSplitPreparedOrganizeBatchKeepsSafeItemsBatchable(t *testing.T) {
	const parentID int64 = 100
	rt := organizeRuntime{
		entryCache: map[int64]map[string]p115.Entry{
			parentID: {
				"exists.mkv": {ID: 900, Name: "exists.mkv", ParentID: parentID},
			},
		},
	}
	item := func(id int64, target string) organizePreparedItem {
		return organizePreparedItem{
			item: p115.Entry{ID: id, Name: "source.mkv", ParentID: 1},
			plan: organizePlan{
				TargetParentID:   parentID,
				TargetParentPath: "cid:100/Season 1",
				TargetName:       target,
			},
		}
	}
	group := []organizePreparedItem{
		item(1, "safe-1.mkv"),
		item(2, "dup.mkv"),
		item(3, "safe-2.mkv"),
		item(4, "dup.mkv"),
		item(5, "exists.mkv"),
	}

	batch, fallback := (&Flowpan{}).splitPreparedOrganizeBatch(context.Background(), group, rt)
	if len(batch) != 2 || batch[0].item.ID != 1 || batch[1].item.ID != 3 {
		t.Fatalf("batch = %+v, want safe items 1 and 3", batch)
	}
	if len(fallback) != 3 || fallback[0].item.ID != 2 || fallback[1].item.ID != 4 || fallback[2].item.ID != 5 {
		t.Fatalf("fallback = %+v, want duplicate and existing-conflict items", fallback)
	}
}

func TestOrganizeVideoInfoUsesSeriesFolderMetadataForSeasonEpisode(t *testing.T) {
	info := newOrganizeVideoInfo("/刺客伍六七 (2018) [中国] [动画, 喜剧, 动作, 科幻] [IMDB-tt10384610] [TMDB-79141] [TVDB-358612]/Season 02/S02E10 - 宿命.mp4", 0, OrganizeConfigPayload{})
	if info.Type != "tv" || info.title() != "刺客伍六七" || info.Year != "2018" || info.TMDBID != "79141" || info.SeasonNum != 2 || info.EpisodeNum != 10 {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestOrganizeRecognizeStripsSourcePath(t *testing.T) {
	rt := testOrganizeRuntime(t)
	rt.cfg.SourcePath = "/FlowpanOrganizeTest-20260703-194715/incoming"
	media, err := rt.recognize(context.Background(), p115.Entry{
		Name: "Spider-Noir.S01E04.2160p.WEB-DL.mkv",
		Path: "/FlowpanOrganizeTest-20260703-194715/incoming/Spider-Noir.S01E04.2160p.WEB-DL.mkv",
	})
	if err != nil {
		t.Fatal(err)
	}
	if media.Type != "tv" || media.Title != "Spider Noir" || media.Year != "" || media.Video.SeasonNum != 1 || media.Video.EpisodeNum != 4 {
		t.Fatalf("unexpected media: %+v", media)
	}
}

func TestOrganizeRecognizeTVFile(t *testing.T) {
	rt := testOrganizeRuntime(t)
	media, err := rt.recognize(context.Background(), p115.Entry{Name: "玲珑渡.2026.S01E01.2160p.WEB-DL.mkv", Path: "/FlowpanTransfer/玲珑渡.2026.S01E01.2160p.WEB-DL.mkv"})
	if err != nil {
		t.Fatal(err)
	}
	if media.Type != "tv" || media.Title != "玲珑渡" || media.Year != "2026" || media.SeasonDirName != "Season 01" {
		t.Fatalf("unexpected media: %+v", media)
	}
	if media.FileName != "玲珑渡.2026.S01E01.2160p.mkv" {
		t.Fatalf("unexpected filename: %s", media.FileName)
	}
}

func TestOrganizeRecognizeUsesTMDBGroupCacheBeforeRequest(t *testing.T) {
	rt := testOrganizeRuntime(t)
	first := newOrganizeVideoInfo("/Cached Show/Cached.Show.S01E01.mkv", 0, rt.cfg)
	rt.rememberTMDBGroup(first, organizeTMDBInfo{TMDBID: "12345", Type: "tv", Title: "Cached Series", Year: "2026"})
	rt.tmdb = nil

	media, err := rt.recognize(context.Background(), p115.Entry{
		Name: "Cached.Show.S01E02.mkv",
		Path: "/Cached Show/Cached.Show.S01E02.mkv",
	})
	if err != nil {
		t.Fatal(err)
	}
	if media.TMDBID != "12345" || media.Title != "Cached Series" || media.Video.EpisodeNum != 2 {
		t.Fatalf("unexpected cached media: %+v", media)
	}
}

func TestOrganizeRecognizeMovieFile(t *testing.T) {
	rt := testOrganizeRuntime(t)
	media, err := rt.recognize(context.Background(), p115.Entry{Name: "镖人：风起大漠 (2026) - 1080p.mkv", Path: "/FlowpanTransfer/镖人：风起大漠 (2026) - 1080p.mkv"})
	if err != nil {
		t.Fatal(err)
	}
	if media.Type != "movie" || media.Title != "镖人：风起大漠" || media.Year != "2026" {
		t.Fatalf("unexpected media: %+v", media)
	}
	if media.FileName != "镖人：风起大漠.2026.1080p.mkv" {
		t.Fatalf("unexpected filename: %s", media.FileName)
	}
}

func TestOrganizeRecognizeFailsWhenTMDBMissesAfterAI(t *testing.T) {
	tmdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/search/") {
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
			return
		}
		http.NotFound(w, r)
	}))
	defer tmdb.Close()
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": `{"name":"Still No TMDB","year":"2026","type":"movie","confidence":0.95}`}},
			},
		})
	}))
	defer ai.Close()

	rt, err := newOrganizeRuntime(OrganizeConfigPayload{
		MoviePath:     "/电影",
		TVPath:        "/剧集",
		MediaExts:     "mp4,mkv",
		MovieDirRule:  "{title} ({year})",
		MovieFileRule: "{title}.{year}",
		TMDBAPIKey:    "test",
		TMDBDomain:    strings.TrimPrefix(ai.URL, "http://"),
		GPTStatus:     "assist_use",
		OpenAIBaseURL: ai.URL,
		OpenAIModel:   "test-model",
		OpenAIAPIKey:  "key",
	})
	if err != nil {
		t.Fatal(err)
	}
	rt.paths = core.Paths{ConfigDir: t.TempDir()}
	rt.tmdb = &organizeTMDBClient{httpClient: tmdb.Client(), baseURL: tmdb.URL + "/3", apiKey: "test", language: "zh-CN"}
	rt.ai = &organizeAIClient{httpClient: ai.Client(), baseURL: ai.URL, model: "test-model", apiKey: "key"}
	rt.aiCircuit = &organizeAICircuit{}

	_, err = rt.recognize(context.Background(), p115.Entry{Name: "No.TMDB.Movie.2026.mkv", Path: "/FlowpanTransfer/No.TMDB.Movie.2026.mkv"})
	if err == nil || !strings.Contains(err.Error(), "TMDB 未命中") {
		t.Fatalf("expected strict TMDB miss error, got %v", err)
	}
}

func TestOrganizeForceAIUsesAIBeforeTMDB(t *testing.T) {
	organizeTMDBCacheMu.Lock()
	organizeTMDBMediaCache = map[string]organizeTMDBInfo{}
	organizeTMDBCacheMu.Unlock()

	var searchCalls int
	var detailCalls int
	tmdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/search/") {
			searchCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
			return
		}
		if r.URL.Path == "/3/movie/999" {
			detailCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":            999,
				"title":         "AI 命中电影",
				"release_date":  "2031-01-01",
				"overview":      "ok",
				"genres":        []any{},
				"poster_path":   "/poster.jpg",
				"backdrop_path": "/backdrop.jpg",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer tmdb.Close()
	var aiCalls int
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		aiCalls++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{"content": `{"name":"AI 命中电影","year":"2031","type":"movie","tmdb_id":"999","confidence":0.99}`}},
			},
		})
	}))
	defer ai.Close()

	rt, err := newOrganizeRuntime(OrganizeConfigPayload{
		MoviePath:     "/电影",
		TVPath:        "/剧集",
		MediaExts:     "mp4,mkv",
		MovieDirRule:  "{title} ({year})",
		MovieFileRule: "{title}.{year}",
		TMDBAPIKey:    "test",
		TMDBDomain:    strings.TrimPrefix(tmdb.URL, "http://"),
		GPTStatus:     "force_use",
		OpenAIBaseURL: ai.URL,
		OpenAIModel:   "test-model",
		OpenAIAPIKey:  "key",
	})
	if err != nil {
		t.Fatal(err)
	}
	rt.paths = core.Paths{ConfigDir: t.TempDir()}
	rt.tmdb = &organizeTMDBClient{httpClient: tmdb.Client(), baseURL: tmdb.URL + "/3", apiKey: "test", language: "zh-CN"}
	rt.ai = &organizeAIClient{httpClient: ai.Client(), baseURL: ai.URL, model: "test-model", apiKey: "key"}
	rt.aiCircuit = &organizeAICircuit{}

	media, err := rt.recognize(context.Background(), p115.Entry{Name: "Force.AI.Unique.2031.mkv", Path: "/FlowpanTransfer/Force.AI.Unique.2031.mkv"})
	if err != nil {
		t.Fatal(err)
	}
	if media.TMDBID != "999" || media.Title != "AI 命中电影" {
		t.Fatalf("unexpected media: %+v", media)
	}
	if aiCalls == 0 {
		t.Fatal("force_use should call AI before TMDB")
	}
	if detailCalls != 1 || searchCalls != 0 {
		t.Fatalf("TMDB calls: details=%d search=%d; want details=1 search=0", detailCalls, searchCalls)
	}
}

func TestOrganizeTMDBGroupFailureStopsAfterFourAttempts(t *testing.T) {
	var detailCalls int
	tmdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/3/tv/404" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		detailCalls++
		http.Error(w, `{"status_message":"not found"}`, http.StatusNotFound)
	}))
	defer tmdb.Close()

	rt, err := newOrganizeRuntime(OrganizeConfigPayload{
		MediaExts:  "mkv",
		GPTStatus:  "disabled",
		TMDBAPIKey: "key",
		TMDBDomain: strings.TrimPrefix(tmdb.URL, "http://"),
	})
	if err != nil {
		t.Fatal(err)
	}
	rt.tmdb = &organizeTMDBClient{httpClient: tmdb.Client(), baseURL: tmdb.URL + "/3", apiKey: "key", language: "zh-CN"}

	for i := 1; i <= 6; i++ {
		name := "Bad.Show.S01E" + leftPad2(i) + ".tmdb-404.mkv"
		_, err := rt.recognize(context.Background(), p115.Entry{
			Name: name,
			Path: "/FlowpanTransfer/Bad Show/Season 1/" + name,
		})
		if err == nil {
			t.Fatalf("expected recognize error for episode %d", i)
		}
	}
	if detailCalls != 4 {
		t.Fatalf("detail calls = %d, want %d", detailCalls, organizeTMDBGroupMaxFailures)
	}
}

func TestOrganizeTitleDropsReleaseBracketTags(t *testing.T) {
	first := newOrganizeVideoInfo("阿凡达：火与烬[国英多音轨+简繁英双语特效字幕].2025.2160p.iTunes.WEB-DL.DDP.7.1.Atmos.HDR10+.H.265-DreamHD/Avatar.Fire.and.Ash.2025.2160p.iTunes.WEB-DL.DDP.7.1.Atmos.HDR10+.H.265-DreamHD.mkv", 0, OrganizeConfigPayload{})
	second := newOrganizeVideoInfo("阿凡达：火与烬 (2025) - 2160p.iTunes.WEB-DL.DoVi.HEVC.DDP.5.1.Atmos.mp4", 0, OrganizeConfigPayload{})

	if first.title() != "阿凡达：火与烬" {
		t.Fatalf("unexpected cleaned first title: %+v", first)
	}
	if second.title() != "阿凡达：火与烬" {
		t.Fatalf("unexpected second title: %+v", second)
	}
}

func TestOrganizeTVPrefersChineseParentTitle(t *testing.T) {
	info := newOrganizeVideoInfo("【高清剧集网发布 www.BPHDTV.com】逆爱[全24集][国语配音+中文字幕].Revenged.Love.S01.1080p.GagaOOLala.WEB-DL.AAC2.0.H.264-BlackTV/Revenged.Love.S01E01.1080p.GagaOOLala.WEB-DL.AAC2.0.H.264-BlackTV.mkv", 0, OrganizeConfigPayload{})
	if info.Type != "tv" || info.title() != "逆爱" || info.SeasonNum != 1 || info.EpisodeNum != 1 {
		t.Fatalf("unexpected info: %+v", info)
	}
	if strings.Contains(info.EnName, "GagaOOLala") {
		t.Fatalf("platform should not be part of english title: %+v", info)
	}
}

func TestOrganizeVideoInfoRecognizesDotHDR(t *testing.T) {
	info := newOrganizeVideoInfo("Mortal.Kombat.II.2026.2160p.WEB-DL.DV.HDR.H.265.mkv", 0, OrganizeConfigPayload{})
	if info.ResourceEffect != "DV.HDR" {
		t.Fatalf("unexpected resource effect: %q", info.ResourceEffect)
	}
}

func TestDefaultTidyRulesPreferDoviOverSDR(t *testing.T) {
	rules, err := parseOrganizeTidyRules(core.DefaultOrganizeTidyRules)
	if err != nil {
		t.Fatal(err)
	}
	sdr := organizeRecognizedMedia{
		Type:     "movie",
		Category: "外语电影",
		Video: organizeVideoInfo{
			ResourcePix:    "2160p",
			ResourceSource: "WEB-DL",
			ResourceType:   "x265",
			VideoEncode:    "x265",
		},
	}
	dovi := sdr
	dovi.Video.ResourceEffect = "DV"

	if decision := decideOrganizeTidy(rules, sdr, dovi); decision.Action != "replace" {
		t.Fatalf("DoVi should replace SDR, got %+v", decision)
	}
	if decision := decideOrganizeTidy(rules, dovi, sdr); decision.Action != "skip" {
		t.Fatalf("SDR should not replace DoVi, got %+v", decision)
	}
	doviHDR := dovi
	doviHDR.Video.ResourceEffect = "DV.HDR"
	if decision := decideOrganizeTidy(rules, dovi, doviHDR); decision.Action != "replace" {
		t.Fatalf("DoVi HDR should replace DoVi, got %+v", decision)
	}
	if decision := decideOrganizeTidy(rules, doviHDR, dovi); decision.Action != "skip" {
		t.Fatalf("DoVi should not replace DoVi HDR, got %+v", decision)
	}
}

func TestOrganizeCategoryAnyFallbackByName(t *testing.T) {
	rules, err := parseOrganizeCategoryRules(`tv:
  Guoman:
    cid115: "123"
    any:
      - genre_ids: "16"
        origin_country: "CN"
      - name_regex: "Ling Cage|灵笼"
  Other:
    cid115: "456"
`)
	if err != nil {
		t.Fatal(err)
	}
	category := matchOrganizeCategory(rules, organizeRecognizedMedia{
		Type:  "tv",
		Title: "灵笼",
		TMDB:  organizeTMDBInfo{Type: "tv", Title: "灵笼", Year: "2019"},
		Video: organizeVideoInfo{Name: "灵笼", FormatName: "灵笼.S01E01.mp4"},
	})
	if category.Category != "Guoman" || category.CID != 123 {
		t.Fatalf("unexpected category: %+v", category)
	}
}

func TestValidateOrganizeCategoryRulesRejectsTopLevelCID(t *testing.T) {
	err := validateOrganizeCategoryRulesStructure(`movie:
  Foreign:
    cid115: "1"
cid115: "bad"
tv:
  Other:
    cid115: "2"
`)
	if err == nil || !strings.Contains(err.Error(), "unexpected top-level key") {
		t.Fatalf("expected top-level key error, got %v", err)
	}
}

func TestProtectOrganizeCategoryCIDLoss(t *testing.T) {
	current := `movie:
  Foreign:
    cid115: "1"
    cid115: "a"
tv:
  Other:
    cid115: "2"
    cid115: "b"
`
	next := `movie:
  Foreign:
    cid115: "a"
tv:
  Other:
    cid115: "b"
`
	err := protectOrganizeCategoryCIDLoss(current, next)
	if err == nil || !strings.Contains(err.Error(), "cid115") {
		t.Fatalf("expected cid115 loss error, got %v", err)
	}
}

func TestOrganizeCategoryAnimationFallbackWhenGenreMissing(t *testing.T) {
	rules, err := parseOrganizeCategoryRules(`tv:
  国漫:
    cid115: "123"
    genre_ids: "16"
    origin_country: "CN"
  其它:
    cid115: "456"
`)
	if err != nil {
		t.Fatal(err)
	}

	category := matchOrganizeCategory(rules, organizeRecognizedMedia{
		Type: "tv",
		TMDB: organizeTMDBInfo{
			Type:             "tv",
			Title:            "灵笼",
			OriginalLanguage: "ZH",
		},
		Video: organizeVideoInfo{
			Name:       "灵笼",
			FormatName: "国漫.灵笼.S01E01.1080p.WEB-DL.mp4",
		},
	})
	if category.Category != "国漫" || category.CID != 123 {
		t.Fatalf("unexpected category: %+v", category)
	}
}

func TestOrganizeCategoryIgnoresLegacyProviderMetadata(t *testing.T) {
	rules, err := parseOrganizeCategoryRules(`tv:
  其它:
    cid115: "123"
    cid139: "legacy"
    path115: "/剧集/其它"
`)
	if err != nil {
		t.Fatal(err)
	}

	category := matchOrganizeCategory(rules, organizeRecognizedMedia{
		Type:  "tv",
		Title: "猫之茗",
		TMDB:  organizeTMDBInfo{Type: "tv", Title: "猫之茗", Year: "2021"},
		Video: organizeVideoInfo{Name: "猫之茗", FormatName: "猫之茗.S01E01.mp4"},
	})
	if category.Category != "其它" || category.CID != 123 {
		t.Fatalf("unexpected category: %+v", category)
	}
}

func TestOrganizeCategoryJapaneseAnimeFallbackWhenCountryMissing(t *testing.T) {
	rules, err := parseOrganizeCategoryRules(`tv:
  日番:
    cid115: "123"
    genre_ids: "16"
    origin_country: "JP"
  其它:
    cid115: "456"
`)
	if err != nil {
		t.Fatal(err)
	}

	category := matchOrganizeCategory(rules, organizeRecognizedMedia{
		Type: "tv",
		TMDB: organizeTMDBInfo{
			Type:             "tv",
			Title:            "Test Anime",
			Overview:         "A new anime series.",
			OriginalLanguage: "JA",
		},
		Video: organizeVideoInfo{
			Name:       "Test Anime",
			FormatName: "Test.Anime.S01E01.1080p.WEB-DL.mkv",
		},
	})
	if category.Category != "日番" || category.CID != 123 {
		t.Fatalf("unexpected category: %+v", category)
	}
}

func TestMergeOrganizeConfigKeepsSavedRuntimeFields(t *testing.T) {
	minVideoSizeMB := 100.0
	got := mergeOrganizeConfig(OrganizeConfigPayload{
		SourcePath:     "/old",
		MoviePath:      "/movies",
		TVPath:         "/tv",
		MinVideoSizeMB: &minVideoSizeMB,
		CategoryRules:  "category rules",
		TidyRules:      "tidy rules",
		CustomWords:    "custom words",
		CustomRegex:    "custom regex",
		TMDBAPIKey:     "tmdb key",
		OpenAIBaseURL:  "openai url",
		OpenAIModel:    "openai model",
		OpenAIAPIKey:   "openai key",
	}, OrganizeConfigPayload{SourcePath: "/new"})

	if got.SourcePath != "/new" {
		t.Fatalf("source path was not updated: %+v", got)
	}
	if got.MinVideoSizeMB == nil || *got.MinVideoSizeMB != minVideoSizeMB || got.CategoryRules == "" || got.TidyRules == "" || got.CustomWords == "" || got.CustomRegex == "" || got.TMDBAPIKey == "" || got.OpenAIBaseURL == "" || got.OpenAIModel == "" || got.OpenAIAPIKey == "" {
		t.Fatalf("saved runtime fields were cleared: %+v", got)
	}
}

func TestOrganizeConfigCID(t *testing.T) {
	if got := organizeConfigCID("123456"); got != 123456 {
		t.Fatalf("cid parse got %d", got)
	}
	for _, value := range []string{"", "bad", "0", "-1"} {
		if got := organizeConfigCID(value); got != 0 {
			t.Fatalf("cid parse %q got %d, want 0", value, got)
		}
	}
}

func TestOrganizeRuntimeConfiguredDirCID(t *testing.T) {
	rt, err := newOrganizeRuntime(OrganizeConfigPayload{
		SourcePath:    "/Flowpan/待整理",
		SourceCID:     "111",
		ExistingPath:  "/Flowpan/已存在",
		ExistingCID:   "222",
		FailedPath:    "/Flowpan/整理失败",
		FailedCID:     "333",
		RedundantPath: "/Flowpan/冗余",
		RedundantCID:  "444",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		path string
		want int64
	}{
		{"/Flowpan/待整理", 111},
		{"/Flowpan/已存在", 222},
		{"/Flowpan/整理失败", 333},
		{"/Flowpan/冗余", 444},
		{"/Flowpan/其它", 0},
	} {
		if got := rt.configuredDirCID(tt.path); got != tt.want {
			t.Fatalf("configuredDirCID(%q)=%d, want %d", tt.path, got, tt.want)
		}
	}
}

func TestSaveOrganizeConfigKeepsSavedTMDBKeyWhenPayloadBlank(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			OrganizeSourcePath:      "/source",
			OrganizeMoviePath:       "/movies",
			OrganizeTVPath:          "/tv",
			OrganizeCategoryRules:   "movie:\n  Foreign:\n    cid115: \"1\"\n",
			OrganizeTMDBDomain:      "api.tmdb.org",
			OrganizeTMDBImageDomain: "https://image.tmdb.org",
			OrganizeTMDBAPIKey:      "saved-tmdb-key",
		},
	}

	if _, err := f.SaveOrganizeConfig(OrganizeConfigPayload{
		SourcePath:    "/source",
		MoviePath:     "/movies",
		TVPath:        "/tv",
		CategoryRules: "movie:\n  Foreign:\n    cid115: \"1\"\n",
		TMDBDomain:    "api.tmdb.org",
	}); err != nil {
		t.Fatal(err)
	}
	if f.config.OrganizeTMDBAPIKey != "saved-tmdb-key" {
		t.Fatalf("tmdb key was cleared: %q", f.config.OrganizeTMDBAPIKey)
	}
}

func TestSaveOrganizeConfigKeepsSavedRulesWhenPayloadBlank(t *testing.T) {
	paths, err := core.NewPaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &Flowpan{
		paths: paths,
		config: core.Config{
			OrganizeSourcePath:      "/source",
			OrganizeMoviePath:       "/movies",
			OrganizeTVPath:          "/tv",
			OrganizeCategoryRules:   "movie:\n  Foreign:\n    cid115: \"1\"\n",
			OrganizeTidyRules:       "movie:\n  mode: replace\n",
			OrganizeCustomWords:     "old=>new",
			OrganizeCustomRegex:     "regex",
			OrganizeTMDBDomain:      "api.tmdb.org",
			OrganizeTMDBImageDomain: "https://image.tmdb.org",
		},
	}

	if _, err := f.SaveOrganizeConfig(OrganizeConfigPayload{
		SourcePath: "/source",
		MoviePath:  "/movies",
		TVPath:     "/tv",
	}); err != nil {
		t.Fatal(err)
	}
	if f.config.OrganizeCategoryRules == "" ||
		f.config.OrganizeTidyRules == "" ||
		f.config.OrganizeCustomWords == "" ||
		f.config.OrganizeCustomRegex == "" {
		t.Fatalf("saved organize rules were cleared: %#v", f.config)
	}
}

func TestOrganizeRuntimeSidecarsOnlySubtitles(t *testing.T) {
	rt := testOrganizeRuntime(t)
	if !rt.isSidecarFile("movie.srt") || !rt.isSidecarFile("movie.ass") {
		t.Fatalf("subtitle sidecars should be accepted")
	}
	if rt.isSidecarFile("movie.nfo") || rt.isSidecarFile("poster.jpg") {
		t.Fatalf("non-subtitle sidecars should be ignored")
	}
}

func TestOrganizeRuntimeSkipsSmallVideos(t *testing.T) {
	rt := testOrganizeRuntime(t)
	minVideoSizeMB := 100.0
	rt.cfg.MinVideoSizeMB = &minVideoSizeMB
	if !rt.shouldSkipSmallVideo(p115.Entry{Name: "sample.mkv", Size: 99 * 1024 * 1024}) {
		t.Fatalf("video smaller than threshold should be skipped")
	}
	if rt.shouldSkipSmallVideo(p115.Entry{Name: "movie.mkv", Size: 100 * 1024 * 1024}) {
		t.Fatalf("video at threshold should not be skipped")
	}
	if rt.shouldSkipSmallVideo(p115.Entry{Name: "unknown.mkv", Size: 0}) {
		t.Fatalf("unknown size should not be skipped")
	}
}

func TestFilterOrganizeWorkItemsIncludesStandaloneSubtitles(t *testing.T) {
	rt := testOrganizeRuntime(t)
	items := []p115.Entry{
		{ParentID: 1, Name: "Movie.mkv"},
		{ParentID: 1, Name: "movie.zh-CN.srt"},
		{ParentID: 1, Name: "lonely.zh-CN.srt"},
		{ParentID: 1, Name: "poster.jpg"},
		{Name: "folder", IsDir: true},
	}
	got := filterOrganizeWorkItems(items, rt)
	if len(got) != 2 || got[0].Name != "Movie.mkv" || got[1].Name != "lonely.zh-CN.srt" {
		t.Fatalf("unexpected work items: %+v", got)
	}
}

func TestFilterOrganizeWorkItemsSkipsKnownAdVideos(t *testing.T) {
	rt := testOrganizeRuntime(t)
	items := []p115.Entry{
		{ParentID: 1, Name: "剧集.S01E01.mkv"},
		{ParentID: 1, Name: "【更多高清剧集下载请访问 www.DDHDTV.com】.mp4"},
		{ParentID: 1, Name: "【更多剧集打包下载请访问 www.DDHDTV.com】.mkv"},
	}

	got := filterOrganizeWorkItems(items, rt)
	if len(got) != 1 || got[0].Name != "剧集.S01E01.mkv" {
		t.Fatalf("ad videos should not become organize work items: %+v", got)
	}
}

func TestOrganizeRedundantMoveCandidatesSkipTargetDir(t *testing.T) {
	source := p115.Entry{ID: 10, IsDir: true, Path: "/待整理"}
	items := []p115.Entry{
		{ID: 11, Name: "readme.txt"},
		{ID: 12, Name: "残留目录", IsDir: true},
		{ID: 20, Name: "冗余数据", IsDir: true},
		{ID: 0, Name: "bad.txt"},
	}

	got := organizeRedundantMoveCandidates(items, source, 20, nil, testOrganizeRuntime(t))
	if len(got) != 2 {
		t.Fatalf("unexpected candidates: %+v", got)
	}
	if got[0].Name != "readme.txt" || got[0].ParentID != source.ID || got[0].Path != "/待整理/readme.txt" {
		t.Fatalf("unexpected first candidate: %+v", got[0])
	}
	if got[1].Name != "残留目录" || !got[1].IsDir {
		t.Fatalf("unexpected empty directory candidate: %+v", got[1])
	}
}

func TestOrganizeRedundantMoveCandidatesMoveKnownAdVideos(t *testing.T) {
	source := p115.Entry{ID: 10, IsDir: true, Path: "/待整理"}
	items := []p115.Entry{
		{ID: 11, ParentID: 10, Name: "剧集.S01E01.mkv", Path: "/待整理/剧集.S01E01.mkv"},
		{ID: 12, ParentID: 10, Name: "【更多高清剧集下载请访问 www.DDHDTV.com】.mp4", Path: "/待整理/【更多高清剧集下载请访问 www.DDHDTV.com】.mp4"},
	}

	got := organizeRedundantMoveCandidates(items, source, 0, nil, testOrganizeRuntime(t))
	if len(got) != 1 || got[0].ID != 12 {
		t.Fatalf("known ad video should be moved as redundant: %+v", got)
	}
}

func TestOrganizeRedundantMoveCandidatesCollapseKnownAdOnlyDirectory(t *testing.T) {
	source := p115.Entry{ID: 10, IsDir: true, Path: "/待整理"}
	items := []p115.Entry{
		{ID: 11, ParentID: 10, Name: "残留广告目录", Path: "/待整理/残留广告目录", IsDir: true},
		{ID: 12, ParentID: 11, Name: "【更多剧集打包下载请访问 www.DDHDTV.com】.mp4", Path: "/待整理/残留广告目录/【更多剧集打包下载请访问 www.DDHDTV.com】.mp4"},
	}

	got := organizeRedundantMoveCandidates(items, source, 0, nil, testOrganizeRuntime(t))
	if len(got) != 1 || got[0].ID != 11 {
		t.Fatalf("ad-only directory should be collapsed into one redundant candidate: %+v", got)
	}
}

func TestOrganizeRedundantMoveCandidatesSkipProtectedTargetDir(t *testing.T) {
	source := p115.Entry{ID: 10, IsDir: true, Path: "/待整理"}
	items := []p115.Entry{
		{ID: 11, Name: "电视剧", IsDir: true},
		{ID: 12, Name: "leftover.txt"},
	}
	protected := organizeProtectedSourceChildNames("/待整理", OrganizeConfigPayload{
		TVPath: "/待整理/电视剧",
	})

	got := organizeRedundantMoveCandidates(items, source, 0, protected, testOrganizeRuntime(t))
	if len(got) != 1 || got[0].Name != "leftover.txt" {
		t.Fatalf("unexpected candidates: %+v", got)
	}
}

func TestOrganizeRedundantMoveCandidatesCollapseArchiveOnlyDirectory(t *testing.T) {
	source := p115.Entry{ID: 10, IsDir: true, Path: "/待整理"}
	items := []p115.Entry{
		{ID: 11, ParentID: 10, Name: "电影合集", Path: "/待整理/电影合集", IsDir: true},
		{ID: 12, ParentID: 11, Name: "附件.zip", Path: "/待整理/电影合集/附件.zip"},
	}

	got := organizeRedundantMoveCandidates(items, source, 0, nil, testOrganizeRuntime(t))
	if len(got) != 1 || got[0].ID != 11 {
		t.Fatalf("archive-only directory should move as one candidate: %+v", got)
	}
}

func TestOrganizeRedundantMoveCandidatesKeepMediaAndMoveArchive(t *testing.T) {
	source := p115.Entry{ID: 10, IsDir: true, Path: "/待整理"}
	items := []p115.Entry{
		{ID: 11, ParentID: 10, Name: "待重试", Path: "/待整理/待重试", IsDir: true},
		{ID: 12, ParentID: 11, Name: "待重试.mkv", Path: "/待整理/待重试/待重试.mkv"},
		{ID: 13, ParentID: 11, Name: "原始压缩包.zip", Path: "/待整理/待重试/原始压缩包.zip"},
	}

	got := organizeRedundantMoveCandidates(items, source, 0, nil, testOrganizeRuntime(t))
	if len(got) != 1 || got[0].ID != 13 {
		t.Fatalf("media directory should stay while archive moves: %+v", got)
	}
	if target := organizeRedundantTargetDir("/冗余数据", source.Path, got[0].Path); target != "/冗余数据/待重试" {
		t.Fatalf("unexpected archive target: %s", target)
	}
}

func TestOrganizeSidecarSuffix(t *testing.T) {
	if suffix, ok := organizeSidecarSuffix("movie", "movie.zh-CN.srt"); !ok || suffix != ".zh-CN" {
		t.Fatalf("unexpected subtitle suffix: %q %t", suffix, ok)
	}
	if suffix, ok := organizeSidecarSuffix("Movie", "movie.zh-CN.srt"); !ok || suffix != ".zh-CN" {
		t.Fatalf("subtitle suffix should be case-insensitive: %q %t", suffix, ok)
	}
	if suffix, ok := organizeSidecarSuffix("movie", "movie.ass"); !ok || suffix != "" {
		t.Fatalf("unexpected plain subtitle suffix: %q %t", suffix, ok)
	}
	if _, ok := organizeSidecarSuffix("movie", "other.srt"); ok {
		t.Fatalf("unrelated subtitle should not match")
	}
}

func TestOrganizeSidecarTargetNamePreservesSubtitleSuffix(t *testing.T) {
	got, ok := organizeSidecarTargetName("Old.Movie.mkv", "New.Movie.mkv", "old.movie.zh-CN.forced.ass")
	if !ok || got != "New.Movie.zh-CN.forced.ass" {
		t.Fatalf("unexpected sidecar target: %q %t", got, ok)
	}
	if _, ok := organizeSidecarTargetName("Old.Movie.mkv", "New.Movie.mkv", "Other.Movie.srt"); ok {
		t.Fatalf("unrelated subtitle should not get target name")
	}
}

func TestStandaloneSubtitleRecognitionEntry(t *testing.T) {
	item := p115.Entry{
		ID:       2,
		ParentID: 1,
		Name:     "Some.Movie.2024.zh-CN.forced.srt",
		Path:     "/待整理/Some.Movie.2024.zh-CN.forced.srt",
	}
	pseudo, suffix, ext := organizeStandaloneSubtitleRecognitionEntry(item)
	if pseudo.Name != "Some.Movie.2024.mkv" || pseudo.Path != "/待整理/Some.Movie.2024.mkv" {
		t.Fatalf("unexpected pseudo entry: %+v", pseudo)
	}
	if suffix != ".zh-CN.forced" || ext != ".srt" {
		t.Fatalf("unexpected suffix/ext: %q %q", suffix, ext)
	}
}

func TestNormalizeOrganizeTidyNoRecordAction(t *testing.T) {
	if got := normalizeOrganizeTidyNoRecordAction(""); got != "replace" {
		t.Fatalf("empty action should default to replace, got %s", got)
	}
	if got := normalizeOrganizeTidyNoRecordAction(" skip "); got != "skip" {
		t.Fatalf("skip action was not preserved, got %s", got)
	}
	if got := normalizeOrganizeTidyNoRecordAction("bad"); got != "replace" {
		t.Fatalf("bad action should fall back to replace, got %s", got)
	}
}

func TestOrganizeTemplateConditionalBlock(t *testing.T) {
	got := renderOrganizeTemplate("{title}<.{resource_pix}><-{resource_team}>", map[string]any{
		"title":        "测试",
		"resource_pix": "1080p",
	})
	if got != "测试.1080p" {
		t.Fatalf("unexpected render: %s", got)
	}
}
