package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"flowpan/app/pluginapi"
)

const sampleID = "7710503618658454553"
const secondID = "7693860194454866969"

func TestResolveKnownCatalogTitle(t *testing.T) {
	entries, err := parseTitleCatalog(" 旧名，短剧 | " + sampleID + " | 2026-10-07 ; 另一部 | " + secondID)
	if err != nil {
		t.Fatal(err)
	}
	call := pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Series", Name: "旧名短剧", Year: 2026}
	result, err := resolve(call, entries, func() ([]catalogEntry, error) {
		t.Fatal("a configured ID must bypass public catalog requests")
		return nil, nil
	}, func(id string) (pluginapi.MediaScrapeMetadata, error) {
		if id != sampleID {
			t.Fatalf("unexpected ID %s", id)
		}
		return readDetail(testDetail, id)
	})
	if err != nil || result.Status != pluginapi.MediaScrapeMatched || result.Validate() != nil {
		t.Fatalf("resolve returned %+v, %v", result, err)
	}
	m := result.Metadata
	if m.ID != sampleID || m.Title != "短剧新名字" || m.Year != 2026 ||
		m.ReleaseDate != "2026-10-07" || m.Overview != "官方简介" ||
		m.PosterURL != "https://p6-novel.byteimg.com/novel-pic/sample.jpg" ||
		!reflect.DeepEqual(m.Genres, []string{"家庭"}) || m.Rating == nil || *m.Rating != 9.4 ||
		!reflect.DeepEqual(m.People, []pluginapi.MediaScrapePerson{{Name: "演员", Role: "主角", Type: "Actor"}}) {
		t.Fatalf("unexpected metadata %+v", m)
	}
}

func TestResolveExactAndAmbiguous(t *testing.T) {
	tests := []struct {
		name    string
		year    int
		entries []catalogEntry
		status  string
	}{{
		name: "短剧", entries: []catalogEntry{{Title: "短剧2", ID: sampleID}}, status: pluginapi.MediaScrapeNotFound,
	}, {
		name: "短剧", entries: []catalogEntry{{Title: "短剧", ID: sampleID}, {Title: "短剧", ID: secondID}}, status: pluginapi.MediaScrapeAmbiguous,
	}, {
		name: "短剧新名字", year: 2026, entries: []catalogEntry{
			{Title: "短剧新名字", ID: sampleID, ReleaseDate: "2026-10-07"},
			{Title: "短剧新名字", ID: secondID, ReleaseDate: "2025-10-07"},
		}, status: pluginapi.MediaScrapeMatched,
	}, {
		name: "短剧", entries: []catalogEntry{{Title: "短剧", ID: sampleID}}, status: pluginapi.MediaScrapeAmbiguous,
	}}
	for i, test := range tests {
		result, err := resolve(pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Movie", Name: test.name, Year: test.year}, nil,
			func() ([]catalogEntry, error) { return test.entries, nil }, func(id string) (pluginapi.MediaScrapeMetadata, error) {
				return readDetail(testDetail, id)
			})
		if err != nil || result.Status != test.status {
			t.Fatalf("case %d: got %s, %v; want %s", i, result.Status, err, test.status)
		}
	}
}

func TestPublicCatalogAndDetailFormat(t *testing.T) {
	ranking := `<script data-rh="true" type="application/ld+json">{"@type":"ItemList","itemListElement":[
	  {"name":"热榜","url":"https://hongguoduanju.com/detail?series_id=7710503618658454553"},
	  {"name":"别站同名","url":"https://other.example/detail?series_id=7693860194454866969"}]}</script>`
	category := `<script>_ROUTER_DATA = {"loaderData":{"category_$":{"recommendList":[{"series_id":"7693860194454866969","series_name":"分类标题"}]}}};</script>`
	entries, err := readPublicCatalog(func(path string) (string, error) {
		if path == "/category/real-drama" {
			return category, nil
		}
		return ranking, nil
	})
	if err != nil || !reflect.DeepEqual(entries, []catalogEntry{{Title: "热榜", ID: sampleID}, {Title: "分类标题", ID: secondID}}) {
		t.Fatalf("unexpected public catalog %+v, %v", entries, err)
	}
	if _, err := readPublicCatalog(func(string) (string, error) { return "<html>站点错误</html>", nil }); err == nil {
		t.Fatal("a structurally empty page cannot be a confirmed miss")
	}
	ld := `<script type='application/ld+json'>{"@graph":[{"@type":"TVSeries"},{"@type":"TVSeason",
	  "name":"标题","description":"简介","url":"https://hongguoduanju.com/detail?series_id=7710503618658454553",
	  "image":"https://not-allowed.example/image"}]}</script>`
	got, err := readDetail(ld, sampleID)
	if err != nil || got.Title != "标题" || got.PosterURL != "" {
		t.Fatalf("unexpected structured fallback %+v, %v", got, err)
	}
	if _, err := readDetail(testDetail, secondID); err == nil {
		t.Fatal("wrong series ID accepted")
	}
}

func TestResolveKeepsReadFailuresSeparate(t *testing.T) {
	call := pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Series", ID: sampleID}
	offline := errors.New("offline")
	_, err := resolve(call, nil, nil, func(string) (pluginapi.MediaScrapeMetadata, error) {
		return pluginapi.MediaScrapeMetadata{}, offline
	})
	if !errors.Is(err, offline) {
		t.Fatalf("upstream error lost: %v", err)
	}
	result, err := resolve(call, nil, nil, func(string) (pluginapi.MediaScrapeMetadata, error) {
		return pluginapi.MediaScrapeMetadata{}, errPageNotFound
	})
	if err != nil || result.Status != pluginapi.MediaScrapeNotFound {
		t.Fatalf("expected confirmed 404, got %+v, %v", result, err)
	}
	if _, err := parseTitleCatalog("标题|" + sampleID + "|2026-99-99"); err == nil || !strings.Contains(err.Error(), "日期") {
		t.Fatalf("bad date accepted: %v", err)
	}
}

func TestDetailCacheUsesFixedSlotsAndExpiry(t *testing.T) {
	keys := make(map[string]bool)
	for i := range 1000 {
		keys[detailCacheKey(fmt.Sprintf("%019d", i))] = true
	}
	if len(keys) != detailCacheSlots || !cacheCurrent(time.Now().Add(-time.Minute)) ||
		cacheCurrent(time.Now().Add(-catalogTTL)) || cacheCurrent(time.Now().Add(time.Hour)) {
		t.Fatal("cache slots or freshness are not bounded")
	}
}

func TestExactTitleSeparatesChineseSeasonNumbers(t *testing.T) {
	entries := []catalogEntry{
		{Title: "全球死考：刚下刑场你让我去考试第4季", ID: sampleID},
		{Title: "全球死考：刚下刑场你让我去考试第一季", ID: secondID},
	}
	match, ambiguous := exactTitle(entries, "全球死考：刚下刑场你让我去考试第四季", 0)
	if ambiguous || match.ID != sampleID {
		t.Fatalf("wrong season match %+v, ambiguous=%v", match, ambiguous)
	}
	match, ambiguous = exactTitle(entries, "全球死考：刚下刑场你让我去考试第二季", 0)
	if ambiguous || match.ID != "" {
		t.Fatalf("unexpected other season match %+v, ambiguous=%v", match, ambiguous)
	}
}

func TestSplitChineseSeasonVariants(t *testing.T) {
	for _, tc := range []struct {
		input, name string
		season      int
	}{
		{"全球死考：刚下刑场你让我去考试第四季", "全球死考：刚下刑场你让我去考试", 4},
		{"剧名 第 １２ 季", "剧名", 12},
		{"剧名（第二十三季）", "剧名", 23},
		{"剧名第两百零一季", "剧名", 201},
	} {
		name, season, ok := splitChineseSeason(tc.input)
		if !ok || name != tc.name || season != tc.season {
			t.Errorf("splitChineseSeason(%q) = %q, %d, %t", tc.input, name, season, ok)
		}
	}
}

const testDetail = `<script data-script-src="modern-inline">
_ROUTER_DATA = {"loaderData":{"detail_page":{
  "seriesDetail":{"series_id":"7710503618658454553","series_name":"短剧新名字","series_intro":"官方简介",
    "series_cover":"https://p6-novel.byteimg.com/novel-pic/sample.jpg","tags":["家庭"],
    "celebrities":[{"nickname":"演员","sub_title":"饰 主角"},{"nickname":"推广","is_label":true}]},
  "seriesSocialInfo":{"rating":9.4}}}};setup();
</script>`
