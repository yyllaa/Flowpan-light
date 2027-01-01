package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"flowpan/app/pluginapi"
	"flowpan/sdk/pluginwasm"
)

const sampleID = "7710503618658454553"
const secondID = "7693860194454866969"

func TestValidateTitleCatalogConfig(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "public catalog"},
		{name: "blank public catalog", raw: " \r\n; "},
		{name: "single mapping", raw: "短剧|" + sampleID},
		{name: "mapping with date", raw: "短剧|" + sampleID + "|2026-10-07"},
		{name: "multiple mappings", raw: "短剧|" + sampleID + ";另一部|" + secondID},
		{name: "line separated mappings", raw: "短剧|" + sampleID + "\n另一部|" + secondID},
		{name: "search keyword", raw: "盗墓", want: "标题|红果ID"},
		{name: "missing ID", raw: "短剧|", want: "标题或 ID"},
		{name: "invalid ID", raw: "短剧|invalid", want: "标题或 ID"},
		{name: "invalid date", raw: "短剧|" + sampleID + "|2026-99-99", want: "首播日期"},
		{name: "extra fields", raw: "短剧|" + sampleID + "|2026-10-07|额外内容", want: "标题|红果ID"},
		{name: "invalid second mapping", raw: "短剧|" + sampleID + ";盗墓", want: "第 2 条"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			invocation := pluginwasm.Invocation{Request: pluginapi.Request{Config: map[string]any{"title_catalog": test.raw}}}
			_, err := validateConfig(invocation)
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want error containing %q", err, test.want)
			}
		})
	}
	if _, err := validateConfig(pluginwasm.Invocation{}); err != nil {
		t.Fatalf("default public catalog rejected: %v", err)
	}
}

func TestResolveKnownCatalogTitle(t *testing.T) {
	entries, err := parseTitleCatalog(" 旧名，短剧 | " + sampleID + " | 2026-10-07 ; 另一部 | " + secondID)
	if err != nil {
		t.Fatal(err)
	}
	call := pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Series", Name: "旧名短剧", Year: 2026}
	result, err := resolve(call, entries, func(string) ([]catalogEntry, error) {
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
			func(string) ([]catalogEntry, error) { return test.entries, nil }, func(id string) (pluginapi.MediaScrapeMetadata, error) {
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

func TestSearchCatalogFormat(t *testing.T) {
	body := `{"searchList":[
	  {"video_data":{"series_title":" 家里家外 ","series_id":"7481108346636864536","create_time":"2026-01-01"}},
	  {"video_data":{"series_title":"家里家外","series_id":"7481108346636864536"}},
	  {"video_data":{"series_title":"相近标题","series_id":"invalid"}},
	  {"video_data":{"series_title":"捞偏门","series_id":"7392796364217797656"}}
	]}`
	entries, err := readSearchCatalog(body)
	want := []catalogEntry{{Title: "家里家外", ID: "7481108346636864536"}, {Title: "捞偏门", ID: "7392796364217797656"}}
	if err != nil || !reflect.DeepEqual(entries, want) {
		t.Fatalf("unexpected search results %+v, %v", entries, err)
	}
	if entries[0].ReleaseDate != "" {
		t.Fatalf("search create_time must not become a release date: %+v", entries[0])
	}
	if entries, err := readSearchCatalog(`{"searchList":[]}`); err != nil || len(entries) != 0 {
		t.Fatalf("an empty search list is a valid miss, got %+v, %v", entries, err)
	}
	for _, malformed := range []string{`not json`, `{}`, `{"searchList":null}`, `{"searchList":{}}`} {
		if _, err := readSearchCatalog(malformed); err == nil {
			t.Fatalf("invalid search payload accepted: %s", malformed)
		}
	}
}

func TestResolveSearchFallbackRequiresUniqueExactVerifiedTitle(t *testing.T) {
	call := pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Series", Name: "家里家外", Year: 2026}
	t.Run("unique exact match", func(t *testing.T) {
		searchCalls := 0
		result, err := resolve(call, nil,
			func(string) ([]catalogEntry, error) { return nil, nil },
			func(id string) (pluginapi.MediaScrapeMetadata, error) {
				if id != "7481108346636864536" {
					t.Fatalf("unexpected series ID %s", id)
				}
				metadata := pluginapi.MediaScrapeMetadata{ID: id, Title: "家里家外"}
				return metadata, nil
			},
			func(query string) ([]catalogEntry, error) {
				searchCalls++
				if query != call.Name {
					t.Fatalf("unexpected query %q", query)
				}
				return []catalogEntry{{Title: "家里家外", ID: "7481108346636864536"}}, nil
			})
		if err != nil || result.Status != pluginapi.MediaScrapeMatched || result.Metadata == nil || searchCalls != 1 {
			t.Fatalf("unexpected resolved result %+v, calls=%d, err=%v", result, searchCalls, err)
		}
	})

	t.Run("similar title is not an automatic match", func(t *testing.T) {
		detailCalls := 0
		result, err := resolve(call, nil,
			func(string) ([]catalogEntry, error) { return nil, nil },
			func(string) (pluginapi.MediaScrapeMetadata, error) {
				detailCalls++
				return pluginapi.MediaScrapeMetadata{}, nil
			},
			func(string) ([]catalogEntry, error) {
				return []catalogEntry{{Title: "家里家外之外", ID: "7481108346636864536"}}, nil
			})
		if err != nil || result.Status != pluginapi.MediaScrapeNotFound || detailCalls != 0 {
			t.Fatalf("near match was accepted: %+v, detail calls=%d, err=%v", result, detailCalls, err)
		}
	})

	t.Run("duplicate exact results are ambiguous", func(t *testing.T) {
		result, err := resolve(call, nil,
			func(string) ([]catalogEntry, error) { return nil, nil },
			func(string) (pluginapi.MediaScrapeMetadata, error) {
				t.Fatal("ambiguous results must not request detail")
				return pluginapi.MediaScrapeMetadata{}, nil
			},
			func(string) ([]catalogEntry, error) {
				return []catalogEntry{{Title: "家里家外", ID: "7481108346636864536"}, {Title: "家里家外", ID: "7392796364217797656"}}, nil
			})
		if err != nil || result.Status != pluginapi.MediaScrapeAmbiguous {
			t.Fatalf("duplicate exact results were not marked ambiguous: %+v, %v", result, err)
		}
	})

	t.Run("detail title is verified", func(t *testing.T) {
		result, err := resolve(call, nil,
			func(string) ([]catalogEntry, error) { return nil, nil },
			func(id string) (pluginapi.MediaScrapeMetadata, error) {
				return pluginapi.MediaScrapeMetadata{ID: id, Title: "家里家外之外"}, nil
			},
			func(string) ([]catalogEntry, error) {
				return []catalogEntry{{Title: "家里家外", ID: "7481108346636864536"}}, nil
			})
		if err != nil || result.Status != pluginapi.MediaScrapeAmbiguous {
			t.Fatalf("mismatched detail title was accepted: %+v, %v", result, err)
		}
	})
}

func TestResolveUsesSearchOnlyWhenCatalogCannotMatch(t *testing.T) {
	searchCalls := 0
	search := func(string) ([]catalogEntry, error) { searchCalls++; return nil, nil }
	detail := func(id string) (pluginapi.MediaScrapeMetadata, error) {
		return pluginapi.MediaScrapeMetadata{ID: id, Title: "短剧新名字"}, nil
	}
	call := pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Series", Name: "短剧新名字"}
	result, err := resolve(call, []catalogEntry{{Title: "短剧新名字", ID: sampleID}},
		func(string) ([]catalogEntry, error) {
			t.Fatal("configured title should bypass catalog")
			return nil, nil
		}, detail, search)
	if err != nil || result.Status != pluginapi.MediaScrapeMatched || searchCalls != 0 {
		t.Fatalf("configured mapping did not bypass search: %+v, calls=%d, err=%v", result, searchCalls, err)
	}
	result, err = resolve(call, nil,
		func(string) ([]catalogEntry, error) {
			return []catalogEntry{{Title: "短剧新名字", ID: sampleID}}, nil
		}, detail, search)
	if err != nil || result.Status != pluginapi.MediaScrapeMatched || searchCalls != 0 {
		t.Fatalf("public catalog match did not bypass search: %+v, calls=%d, err=%v", result, searchCalls, err)
	}
	upstream := errors.New("HTTP 503")
	_, err = resolve(call, nil, func(string) ([]catalogEntry, error) { return nil, upstream }, detail, search)
	if !errors.Is(err, upstream) || searchCalls != 1 {
		t.Fatalf("catalog failure was hidden by fallback: %v, search calls=%d", err, searchCalls)
	}
	found := []catalogEntry{{Title: call.Name, ID: sampleID}}
	result, err = resolve(call, nil, func(string) ([]catalogEntry, error) { return nil, upstream }, detail,
		func(string) ([]catalogEntry, error) { return found, nil })
	if err != nil || result.Status != pluginapi.MediaScrapeMatched {
		t.Fatalf("catalog failure blocked a verified search match: %+v, %v", result, err)
	}
	upstream = errors.New("红果公开搜索返回 HTTP 503")
	_, err = resolve(call, nil, func(string) ([]catalogEntry, error) { return nil, nil }, detail,
		func(string) ([]catalogEntry, error) { return nil, upstream })
	if !errors.Is(err, upstream) {
		t.Fatalf("search failure must remain retryable: %v", err)
	}
}

func TestIndexedTitlesVerifyOfficialDetailWithoutSearch(t *testing.T) {
	if len(titleIndex) == 0 || len(titleIndex)%recordBytes != 0 {
		t.Fatal("invalid title index")
	}
	call := pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Series", Name: "《初见玫瑰》"}
	for _, title := range []string{"初见玫瑰", "初见玫瑰第二季"} {
		result, err := resolve(call, nil, cachedCatalog, func(id string) (pluginapi.MediaScrapeMetadata, error) {
			if id != sampleID {
				t.Fatalf("unexpected indexed ID %s", id)
			}
			return pluginapi.MediaScrapeMetadata{Title: title, ID: id}, nil
		}, func(string) ([]catalogEntry, error) {
			t.Fatal("index hit reached online search")
			return nil, nil
		})
		want := pluginapi.MediaScrapeMatched
		if title != "初见玫瑰" {
			want = pluginapi.MediaScrapeAmbiguous
		}
		if err != nil || result.Status != want {
			t.Fatalf("detail %q: got %+v, %v", title, result, err)
		}
	}
	duplicate := "宿舍求生：从刷广告开始变强"
	if _, ambiguous := exactTitle(indexedTitles(duplicate), duplicate, 0); !ambiguous {
		t.Fatal("multiple indexed IDs must remain ambiguous")
	}
}

func TestPartialCatalogRetainsMatches(t *testing.T) {
	upstream := errors.New("HTTP 503")
	entries, failure := readPublicCatalog(func(path string) (string, error) {
		if path != "/category/real-drama" {
			return "", upstream
		}
		return `_ROUTER_DATA = {"loaderData":{"category_$":{"recommendList":[{"series_id":"7710503618658454553","series_name":"分类标题"}]}}}`, nil
	})
	if !errors.Is(failure, upstream) || len(entries) != 1 {
		t.Fatalf("expected a partial catalog, got %+v, %v", entries, failure)
	}
	call := pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Series", Name: "分类标题"}
	result, err := resolve(call, nil, func(string) ([]catalogEntry, error) { return entries, failure },
		func(id string) (pluginapi.MediaScrapeMetadata, error) {
			return pluginapi.MediaScrapeMetadata{Title: call.Name, ID: id}, nil
		}, func(string) ([]catalogEntry, error) { return nil, searchHTTPError(444) })
	if err != nil || result.Status != pluginapi.MediaScrapeMatched {
		t.Fatalf("usable catalog page was discarded: %+v, %v", result, err)
	}
}

func TestSignedPosterAndBlockedSearch(t *testing.T) {
	poster := "https://p3-reading-sign.fqnovelpic.com/novel-pic/poster.image?x-expires=123&x-signature=abc%3D"
	page := strings.Replace(testDetail, "https://p6-novel.byteimg.com/novel-pic/sample.jpg", poster, 1)
	metadata, err := readDetail(page, sampleID)
	if err != nil || metadata.PosterURL != poster || artworkURL(strings.Replace(poster, ".com/", ".com.invalid/", 1)) != "" {
		t.Fatalf("unexpected signed poster handling: %v, %v", metadata.PosterURL, err)
	}
	if _, err := readSearchCatalog(`{"searchList":[{"error":"blocked"}]}`); err == nil {
		t.Fatal("invalid search results were treated as a confirmed miss")
	}
	for _, code := range []int{403, 444, 429} {
		if !strings.Contains(searchHTTPError(code).Error(), fmt.Sprintf("HTTP %d", code)) {
			t.Fatalf("missing search status %d", code)
		}
	}
}

func TestSearchCacheKeyIsBounded(t *testing.T) {
	keys := make(map[string]bool)
	for i := range 1000 {
		keys[searchCacheKey(fmt.Sprintf("剧名%d", i))] = true
	}
	if len(keys) != searchCacheSlots || searchCacheKey("家里家外") != searchCacheKey("家里家外") {
		t.Fatal("search cache keys are not stable and bounded")
	}
}

func TestSearchQueryLimitsUnicodeLength(t *testing.T) {
	name := "全球死考：刚下刑场你让我去考试第四季这个名称超过三十个字用于验证"
	want := string([]rune(name)[:30])
	if got := searchQuery(" " + name + " "); got != want || len([]rune(got)) != 30 {
		t.Fatalf("unexpected long-title query %q, want %q", got, want)
	}
	for _, title := range []string{"家里家外", "", " "} {
		if got := searchQuery(title); got != strings.TrimSpace(title) {
			t.Fatalf("unexpected short-title query %q for %q", got, title)
		}
	}
}

func TestResolveLongSearchTitleVerifiesCompleteName(t *testing.T) {
	name := "全球死考：刚下刑场你让我去考试第四季这个名称超过三十个字用于验证"
	for _, resultTitle := range []string{name, searchQuery(name)} {
		t.Run(resultTitle, func(t *testing.T) {
			detailCalls := 0
			result, err := resolve(pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Series", Name: name}, nil,
				func(string) ([]catalogEntry, error) { return nil, nil },
				func(id string) (pluginapi.MediaScrapeMetadata, error) {
					detailCalls++
					return pluginapi.MediaScrapeMetadata{ID: id, Title: resultTitle}, nil
				},
				func(query string) ([]catalogEntry, error) {
					if query != name {
						t.Fatalf("matching name was truncated before the search callback: %q", query)
					}
					return []catalogEntry{{Title: resultTitle, ID: sampleID}}, nil
				})
			wantStatus := pluginapi.MediaScrapeNotFound
			wantDetailCalls := 0
			if resultTitle == name {
				wantStatus = pluginapi.MediaScrapeMatched
				wantDetailCalls = 1
			}
			if err != nil || result.Status != wantStatus || detailCalls != wantDetailCalls {
				t.Fatalf("long-title match returned %+v, detail calls=%d, err=%v", result, detailCalls, err)
			}
		})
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

const testDetail = `<script data-script-src="modern-inline">
_ROUTER_DATA = {"loaderData":{"detail_page":{
  "seriesDetail":{"series_id":"7710503618658454553","series_name":"短剧新名字","series_intro":"官方简介",
    "series_cover":"https://p6-novel.byteimg.com/novel-pic/sample.jpg","tags":["家庭"],
    "celebrities":[{"nickname":"演员","sub_title":"饰 主角"},{"nickname":"推广","is_label":true}]},
  "seriesSocialInfo":{"rating":9.4}}}};setup();
</script>`

func TestExactTitleSeparatesChineseSeasonNumbers(t *testing.T) {
	entries := []catalogEntry{{Title: "全球死考：刚下刑场你让我去考试第4季", ID: sampleID}, {Title: "全球死考：刚下刑场你让我去考试第一季", ID: secondID}}
	match, ambiguous := exactTitle(entries, "全球死考：刚下刑场你让我去考试第四季", 0)
	if ambiguous || match.ID != sampleID {
		t.Fatalf("wrong season match %+v, ambiguous=%v", match, ambiguous)
	}
	match, ambiguous = exactTitle(entries, "全球死考：刚下刑场你让我去考试第二季", 0)
	if ambiguous || match.ID != "" {
		t.Fatalf("unexpected other season match %+v, ambiguous=%v", match, ambiguous)
	}
}
