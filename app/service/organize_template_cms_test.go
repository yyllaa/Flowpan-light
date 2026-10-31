package service

import (
	"context"
	"testing"

	"flowpan/app/p115"
)

func TestOrganizeTemplateCMSStyle(t *testing.T) {
	movie := renderOrganizeTemplate("{{title}}{% if year %} ({{year}}){% endif %}{% if videoFormat %} - {{videoFormat}}{% endif %}{{fileExt}}", map[string]any{
		"title":       "Go Mars",
		"year":        "2026",
		"videoFormat": "2160p",
		"fileExt":     ".mkv",
	})
	if movie != "Go Mars (2026) - 2160p.mkv" {
		t.Fatalf("unexpected movie render: %s", movie)
	}
	tv := renderOrganizeTemplate("{{title}} - {{season_episode}}{% if episode %} - 第 {{episode}} 集{% endif %}{{fileExt}}", map[string]any{
		"title":          "Spider Noir",
		"season_episode": "S01E04",
		"episode":        4,
		"fileExt":        ".mkv",
	})
	if tv != "Spider Noir - S01E04 - 第 4 集.mkv" {
		t.Fatalf("unexpected tv render: %s", tv)
	}
}

func TestOrganizeRecognizeCMSNamingRules(t *testing.T) {
	rt, err := newOrganizeRuntime(OrganizeConfigPayload{
		MoviePath:       "/movies",
		TVPath:          "/tv",
		MediaExts:       "mp4,mkv",
		MovieDirRule:    "{{title}}{% if year %} ({{year}}){% endif %}",
		MovieFileRule:   "{{title}}{% if year %} ({{year}}){% endif %}{% if part %}-{{part}}{% endif %}{% if videoFormat %} - {{videoFormat}}{% endif %}{{fileExt}}",
		TVDirRule:       "{{title}}{% if year %} ({{year}}){% endif %}",
		TVSeasonDirRule: "Season {{season}}",
		TVFileRule:      "{{title}} - {{season_episode}}{% if part %}-{{part}}{% endif %}{% if episode %} - 第 {{episode}} 集{% endif %}{{fileExt}}",
		TMDBDomain:      "api.tmdb.org",
		TMDBImageDomain: "https://image.tmdb.org",
		TMDBLanguage:    "zh-CN",
		GPTStatus:       "disabled",
	})
	if err != nil {
		t.Fatal(err)
	}
	rt.tmdb = newTestOrganizeTMDBServer(t)
	movie, err := rt.recognize(context.Background(), p115.Entry{Name: "去火星.2026.2160p.WEB-DL.mkv", Path: "/FlowpanTransfer/去火星.2026.2160p.WEB-DL.mkv"})
	if err != nil {
		t.Fatal(err)
	}
	if movie.DirName != "去火星 (2026)" || movie.FileName != "去火星 (2026) - 2160p.mkv" {
		t.Fatalf("unexpected movie naming: %+v", movie)
	}
	tv, err := rt.recognize(context.Background(), p115.Entry{Name: "Spider-Noir.S01E04.2160p.WEB-DL.mkv", Path: "/FlowpanTransfer/Spider-Noir.S01E04.2160p.WEB-DL.mkv"})
	if err != nil {
		t.Fatal(err)
	}
	if tv.DirName != "Spider Noir" || tv.SeasonDirName != "Season 1" || tv.FileName != "Spider Noir - S01E04 - 第 4 集.mkv" {
		t.Fatalf("unexpected tv naming: %+v", tv)
	}
}
