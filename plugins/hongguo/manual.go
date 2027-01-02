package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"flowpan/app/pluginapi"
)

var querySuffix = regexp.MustCompile(`(?i)[\s._-]*[（(【\[]?(?:(?:19|20)[0-9]{2}|全?\d{1,4}集全?|第\d{1,4}集|(?:S\d{1,2})?E\d{1,4}|(?:720|1080|2160)p|4K)[）)】\]]?\s*$`)

func manualSearch(call pluginapi.MediaScrapeCall, configured []catalogEntry, catalog loadSearch, details loadDetail, searches ...loadSearch) (pluginapi.MediaScrapeResult, error) {
	name := strings.TrimSpace(call.Name)
	if id := detailURLID(name); id != "" || validID(name) {
		if id == "" {
			id = name
		}
		call.ID = id
		return resolve(call, configured, catalog, details)
	}
	// Keep real titles ending in digits intact. Only peel release or file
	// suffixes when the unmodified title was absent from both local sources.
	exact := indexedTitles(name)
	if entry, ambiguous := exactTitle(configured, name, call.Year); entry.ID != "" && !ambiguous {
		call.ID = entry.ID
		return resolve(call, configured, catalog, details)
	} else if ambiguous {
		exact = configured
	}
	if len(exact) == 0 {
		for {
			short := querySuffix.ReplaceAllString(name, "")
			if short == name || normalizeTitle(short) == "" {
				break
			}
			name = short
			exact = indexedTitles(name)
			if len(exact) > 0 {
				break
			}
		}
	}
	query := normalizeTitle(name)
	if query == "" {
		return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeNotFound}, nil
	}
	result := pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeAmbiguous}
	seen := make(map[string]bool)
	var detailErr error
	read := func(id string, whole bool) {
		if seen[id] || len(seen) >= 5 {
			return
		}
		seen[id] = true
		m, err := details(id)
		if err != nil {
			if !errors.Is(err, errPageNotFound) {
				detailErr = err
			}
			return
		}
		title := normalizeTitle(m.Title)
		if m.ID != id || !strings.HasPrefix(title, query) || whole && title != query {
			return
		}
		result.Candidates = append(result.Candidates, m)
	}
	for _, entry := range exact {
		if normalizeTitle(entry.Title) == query {
			read(entry.ID, true)
		}
	}
	if len(exact) == 1 && len(result.Candidates) == 1 {
		return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeMatched, Metadata: &result.Candidates[0]}, nil
	}
	if len(result.Candidates) == 0 {
		for _, id := range prefixIDs(query, 5) {
			read(id, false)
		}
	}
	if len(result.Candidates) > 0 {
		return result, nil
	}
	if utf8.RuneCountInString(query) < 2 {
		if detailErr != nil {
			return pluginapi.MediaScrapeResult{}, detailErr
		}
		return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeNotFound, Message: "请输入至少两个剧名字或红果 ID。"}, nil
	}
	add := func(entries []catalogEntry) {
		for _, entry := range entries {
			if len(result.Candidates) >= 12 {
				break
			}
			if seen[entry.ID] || !strings.Contains(normalizeTitle(entry.Title), query) {
				continue
			}
			seen[entry.ID] = true
			result.Candidates = append(result.Candidates, pluginapi.MediaScrapeMetadata{ID: entry.ID, Title: entry.Title})
		}
	}
	add(configured)
	entries, catalogErr := catalog(name)
	add(entries)
	if len(result.Candidates) > 0 {
		return result, nil
	}
	var searchErr error
	if len(searches) > 0 {
		entries, searchErr = searches[0](name)
		add(entries)
		if len(result.Candidates) > 0 {
			return result, nil
		}
	}
	if detailErr != nil || catalogErr != nil {
		return pluginapi.MediaScrapeResult{}, errors.Join(detailErr, searchErr, catalogErr)
	}
	var status searchHTTPError
	if errors.As(searchErr, &status) && (status == 403 || status == 444 || status == 429) {
		return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeNotFound,
			Message: fmt.Sprintf("红果索引和榜单未命中，官网搜索受限（HTTP %d）。可输入剧名开头、完整剧名或红果 ID。", status)}, nil
	}
	return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeNotFound}, searchErr
}
