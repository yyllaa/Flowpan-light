package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOrganizeFilenameLongBilingualRelease(t *testing.T) {
	cases := []struct{ name, chinese, english, year string }{
		{"生化危机4：战神再生 (2010).生化危机4：战神再生 [UHD原盘DIY国配对应简体特效中英特效字幕 保留Dolby Vision]Resident.Evil.Afterlife.2010.2160p.FRA.UHD.Blu-ray.HEVC.TrueHD.Atmos.7.1", "生化危机4：战神再生", "Resident Evil Afterlife", "2010"},
		{"生化危机6：终章 (2016)[UHD原盘DIY国配对应简体特效中英特效字幕 保留Dolby Vision]Resident.Evil.The.Final.Chapter.2016.2160p.FRA.UHD.Blu-ray.HEVC.TrueHD.7.1", "生化危机6：终章", "Resident Evil The Final Chapter", "2016"},
		{"生化危机5：惩罚 (2012).生化危机5：惩罚 [UHD原盘DIY国配对应简体特效中英特效字幕 保留Dolby Vision]Resident.Evil.Retribution.2012.2160p.FRA.UHD.Blu-ray.HEVC.TrueHD.Atmos.7.1", "生化危机5：惩罚", "Resident Evil Retribution", "2012"},
		{"The.Dark.Knight.2008.1080p.mkv", "", "The Dark Knight", "2008"},
		{"无名 (2023).1080p.mkv", "无名", "", "2023"},
		{"一九四二 (2012).1080p.mkv", "一九四二", "", "2012"},
	}
	for _, c := range cases {
		for _, name := range []string{c.name, "/待整理/" + c.name + ".mkv"} {
			v := newOrganizeVideoInfo(name, 0, OrganizeConfigPayload{})
			if v.Name != c.chinese || v.EnName != c.english || v.Year != c.year {
				t.Errorf("%s: name=%q en=%q year=%q; want %q / %q / %q", name, v.Name, v.EnName, v.Year, c.chinese, c.english, c.year)
			}
		}
	}
}

func TestOrganizeFilenameTMDBRejectsUnrelatedSearchResult(t *testing.T) {
	details := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/3/search/movie" {
			fmt.Fprint(w, `{"results":[{"id":999,"title":"Unrelated Movie","release_date":"1999-01-01"}]}`)
			return
		}
		details++
		fmt.Fprint(w, `{"id":999,"title":"Unrelated Movie","release_date":"1999-01-01"}`)
	}))
	defer server.Close()
	client := &organizeTMDBClient{httpClient: server.Client(), baseURL: server.URL + "/3", apiKey: "test", language: "zh-CN"}
	if info, err := client.search(context.Background(), "movie", "Resident Evil Afterlife", "2010"); err == nil {
		t.Errorf("accepted unrelated result: %+v", info)
	}
	if details != 0 {
		t.Errorf("unrelated detail requests=%d want 0", details)
	}
}

func TestOrganizeFilenameTMDBChoosesMatchingCandidate(t *testing.T) {
	searches, details := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/3/search/movie" {
			searches++
			fmt.Fprint(w, `{"results":[{"id":1,"title":"Resident Evil: Afterlife","release_date":"1999-01-01"},{"id":2,"title":"Other Movie","release_date":"2010-01-01"},{"id":3,"title":"生化危机：战神再生","original_title":"Resident Evil: Afterlife","release_date":"2010-09-10"}]}`)
			return
		}
		details++
		if r.URL.Path != "/3/movie/3" {
			t.Errorf("wrong details path: %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"id":3,"title":"生化危机：战神再生","original_title":"Resident Evil: Afterlife","release_date":"2010-09-10"}`)
	}))
	defer server.Close()
	client := &organizeTMDBClient{httpClient: server.Client(), baseURL: server.URL + "/3", apiKey: "test", language: "zh-CN"}
	info, err := client.search(context.Background(), "movie", "Resident Evil Afterlife", "2010")
	if err != nil || info.TMDBID != "3" || searches != 1 || details != 1 {
		t.Fatalf("info=%+v err=%v searches=%d details=%d", info, err, searches, details)
	}
}
