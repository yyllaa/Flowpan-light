package main

import (
	"errors"
	"strings"
	"testing"

	"flowpan/app/pluginapi"
)

func TestManualPrefixSearchUsesVerifiedIndex(t *testing.T) {
	titles := map[string]string{
		"7691621315962211390": "反派亲妈不好惹",
		"7703911643398278169": "反派亲妈在线养娃",
		"7699715111585336382": "反派亲妈：重写人生",
	}
	call := pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Series", Name: "反派亲妈", Manual: true}
	noSearch := func(name string) ([]catalogEntry, error) {
		t.Fatalf("unexpected search for indexed title %q", name)
		return nil, nil
	}
	n := 0
	details := func(id string) (pluginapi.MediaScrapeMetadata, error) {
		n++
		title := titles[id]
		if title == "" {
			return pluginapi.MediaScrapeMetadata{Title: "另一部剧", ID: id}, nil
		}
		return pluginapi.MediaScrapeMetadata{Title: title, ID: id, Overview: "剧情"}, nil
	}
	r, err := resolve(call, nil, noSearch, details, noSearch)
	if err != nil || r.Status != pluginapi.MediaScrapeAmbiguous || r.Validate() != nil || len(r.Candidates) != len(titles) || n > 5 {
		t.Fatalf("got %+v, %v, detail calls=%d", r, err, n)
	}
	for _, metadata := range r.Candidates {
		if titles[metadata.ID] != metadata.Title || metadata.Overview != "剧情" {
			t.Fatalf("unverified candidate %+v", metadata)
		}
	}
	call.ID = r.Candidates[0].ID
	r, err = resolve(call, nil, noSearch, details, noSearch)
	if err != nil || r.Status != pluginapi.MediaScrapeMatched || r.Metadata.ID != call.ID {
		t.Fatalf("failed to verify selected candidate: %+v, %v", r, err)
	}
	call.Manual, call.ID = false, ""
	empty := func(string) ([]catalogEntry, error) { return nil, nil }
	r, err = resolve(call, nil, empty, details, empty)
	if err != nil || r.Status != pluginapi.MediaScrapeNotFound {
		t.Fatalf("partial match entered automatic scraping: %+v, %v", r, err)
	}
}

func TestManualSearchExactIDAndSuffix(t *testing.T) {
	for _, name := range []string{"《初见玫瑰》", "初见玫瑰 (2026) [全80集] 1080p", sampleID, website + "/detail?series_id=" + sampleID} {
		call := pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Series", Manual: true, Name: name}
		r, err := resolve(call, nil, nil, func(id string) (pluginapi.MediaScrapeMetadata, error) {
			return pluginapi.MediaScrapeMetadata{ID: id, Title: "初见玫瑰"}, nil
		})
		if err != nil || r.Status != pluginapi.MediaScrapeMatched || r.Metadata.ID != sampleID {
			t.Fatalf("query %q got %+v, %v", name, r, err)
		}
	}
}

func TestManualSearchFallback(t *testing.T) {
	call := pluginapi.MediaScrapeCall{Provider: "hongguo", Kind: "Movie", Manual: true, Name: "NoSuchTitleForHongguoFixture"}
	empty := func(string) ([]catalogEntry, error) { return nil, nil }
	blocked := func(string) ([]catalogEntry, error) { return nil, searchHTTPError(444) }
	noDetail := func(string) (pluginapi.MediaScrapeMetadata, error) {
		return pluginapi.MediaScrapeMetadata{}, errPageNotFound
	}
	r, err := resolve(call, nil, empty, noDetail, blocked)
	if err != nil || r.Status != pluginapi.MediaScrapeNotFound || !strings.Contains(r.Message, "HTTP 444") || r.Validate() != nil {
		t.Fatalf("missing upstream status %+v, %v", r, err)
	}
	title := "公开榜单" + call.Name
	r, err = resolve(call, nil, func(string) ([]catalogEntry, error) {
		return []catalogEntry{{Title: title, ID: sampleID}, {Title: title, ID: sampleID}}, nil
	}, noDetail, blocked)
	if err != nil || r.Status != pluginapi.MediaScrapeAmbiguous || r.Validate() != nil || len(r.Candidates) != 1 || r.Candidates[0].Title != title {
		t.Fatalf("public listing discarded %+v, %v", r, err)
	}
	call.Manual = false
	if _, err := resolve(call, nil, empty, noDetail, blocked); !errors.Is(err, searchHTTPError(444)) {
		t.Fatalf("automatic upstream failure was hidden: %v", err)
	}
}
