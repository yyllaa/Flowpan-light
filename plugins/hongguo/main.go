package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"flowpan/app/pluginapi"
	"flowpan/sdk/pluginwasm"
)

const website = "https://hongguoduanju.com"
const catalogKey = "public-catalog-v2"
const catalogTTL = 20 * time.Minute
const searchPauseKey = "public-search-pause"
const searchPauseTTL = time.Minute
const detailCacheSlots = 16
const searchCacheSlots = 32

type catalogEntry struct {
	Title       string `json:"title"`
	ID          string `json:"id"`
	ReleaseDate string `json:"release_date,omitempty"`
}

type publicCatalog struct {
	Fetched time.Time      `json:"fetched"`
	Entries []catalogEntry `json:"entries"`
	Partial bool           `json:"partial,omitempty"`
}

type cachedMetadata struct {
	Fetched  time.Time                     `json:"fetched"`
	Metadata pluginapi.MediaScrapeMetadata `json:"metadata"`
}

type searchCacheEntry struct {
	Fetched time.Time      `json:"fetched"`
	Query   string         `json:"query"`
	Entries []catalogEntry `json:"entries"`
}

type searchPause struct {
	Fetched time.Time `json:"fetched"`
	Status  int       `json:"status"`
}

type fetchPage func(path string) (string, error)
type loadDetail func(id string) (pluginapi.MediaScrapeMetadata, error)
type loadSearch func(query string) ([]catalogEntry, error)

var errPageNotFound = errors.New("红果官网未找到该页面")

func main() {
	pluginwasm.Serve(pluginwasm.Handlers{MediaScrape: scrape, ConfigValidate: validateConfig})
}

func validateConfig(invocation pluginwasm.Invocation) (pluginapi.Result, error) {
	raw, _ := invocation.Request.Config["title_catalog"].(string)
	_, err := parseTitleCatalog(raw)
	return pluginapi.Result{}, err
}

func scrape(invocation pluginwasm.Invocation) (pluginapi.Result, error) {
	call, err := pluginwasm.MediaScrapeContext(invocation)
	if err != nil {
		return pluginapi.Result{}, err
	}
	raw, _ := invocation.Request.Config["title_catalog"].(string)
	entries, err := parseTitleCatalog(raw)
	if err != nil {
		return pluginapi.Result{}, err
	}
	result, err := resolve(call, entries, cachedCatalog, cachedDetail, cachedSearch)
	if err != nil {
		return pluginapi.Result{}, err
	}
	return pluginwasm.MediaScrapeReply(result)
}

func getPage(path string) (string, error) {
	result, err := pluginwasm.Fetch(pluginwasm.HTTPRequest{
		URL: website + path, Method: http.MethodGet,
		Headers: map[string]string{"Accept": "text/html"},
	})
	if err != nil {
		return "", fmt.Errorf("红果官网请求失败：%w", err)
	}
	if result.Status == http.StatusNotFound {
		return "", errPageNotFound
	}
	if result.Status != http.StatusOK {
		return "", fmt.Errorf("红果官网返回 HTTP %d", result.Status)
	}
	return result.Body, nil
}

func cachedCatalog(name string) ([]catalogEntry, error) {
	if entries := indexedTitles(name); len(entries) != 0 {
		return entries, nil
	}
	var cached publicCatalog
	if err := pluginwasm.Get(catalogKey, &cached); err == nil &&
		len(cached.Entries) > 0 && cacheCurrent(cached.Fetched) {
		if !cached.Partial {
			return cached.Entries, nil
		}
		if time.Since(cached.Fetched) < time.Minute {
			return cached.Entries, errors.New("红果部分公开目录暂不可用")
		}
	}
	entries, err := readPublicCatalog(getPage)
	if len(entries) > 0 {
		_ = pluginwasm.Set(catalogKey, publicCatalog{Fetched: time.Now().UTC(), Entries: entries, Partial: err != nil})
	}
	return entries, err
}

func cacheCurrent(fetched time.Time) bool {
	age := time.Since(fetched)
	return age >= 0 && age < catalogTTL
}

func detailCacheKey(id string) string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(id))
	return "public-detail-v2-" + strconv.Itoa(int(hash.Sum32()%detailCacheSlots))
}

func cachedDetail(id string) (pluginapi.MediaScrapeMetadata, error) {
	key := detailCacheKey(id)
	var cached cachedMetadata
	if err := pluginwasm.Get(key, &cached); err == nil && cached.Metadata.ID == id &&
		cacheCurrent(cached.Fetched) {
		return cached.Metadata, nil
	}
	metadata, err := getDetail(getPage, id)
	if err != nil {
		return metadata, err
	}
	if err := metadata.Validate(); err != nil {
		return metadata, err
	}
	cached = cachedMetadata{Fetched: time.Now().UTC(), Metadata: metadata}
	if payload, err := json.Marshal(cached); err == nil && len(payload) < pluginapi.MaxHostRequest-4096 {
		_ = pluginwasm.Set(key, json.RawMessage(payload))
	}
	return metadata, nil
}

func searchCacheKey(query string) string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(query))
	return "public-search-v2-" + strconv.Itoa(int(hash.Sum32()%searchCacheSlots))
}

func searchQuery(name string) string {
	query := []rune(strings.TrimSpace(name))
	if len(query) > 30 {
		query = query[:30]
	}
	return string(query)
}

func cachedSearch(query string) ([]catalogEntry, error) {
	query = searchQuery(query)
	key := searchCacheKey(query)
	var cached searchCacheEntry
	if err := pluginwasm.Get(key, &cached); err == nil && cached.Query == query && cacheCurrent(cached.Fetched) {
		return cached.Entries, nil
	}
	var pause searchPause
	if err := pluginwasm.Get(searchPauseKey, &pause); err == nil {
		if age := time.Since(pause.Fetched); age >= 0 && age < searchPauseTTL {
			return nil, searchHTTPError(pause.Status)
		}
	}
	entries, err := getSearch(query)
	if err != nil {
		return nil, err
	}
	_ = pluginwasm.Set(key, searchCacheEntry{Fetched: time.Now().UTC(), Query: query, Entries: entries})
	return entries, nil
}

func getSearch(query string) ([]catalogEntry, error) {
	query = searchQuery(query)
	if query == "" {
		return nil, fmt.Errorf("红果搜索标题为空")
	}
	values := url.Values{"aid": {"8662"}, "query": {query}}
	result, err := pluginwasm.Fetch(pluginwasm.HTTPRequest{
		URL: website + "/api/search/result?" + values.Encode(), Method: http.MethodGet,
		Headers: map[string]string{"Accept": "application/json", "Referer": website + "/search/" + url.PathEscape(query)},
	})
	if err != nil {
		return nil, fmt.Errorf("红果公开搜索请求失败：%w", err)
	}
	if result.Status != http.StatusOK {
		switch result.Status {
		case http.StatusForbidden, 444, http.StatusTooManyRequests:
			// Avoid repeating a blocked search for each title in the same library scan.
			_ = pluginwasm.Set(searchPauseKey, searchPause{Fetched: time.Now().UTC(), Status: result.Status})
		}
		return nil, searchHTTPError(result.Status)
	}
	return readSearchCatalog(result.Body)
}

type searchHTTPError int

func (status searchHTTPError) Error() string {
	switch status {
	case http.StatusForbidden, 444:
		return fmt.Sprintf("红果拒绝了在线搜索（HTTP %d），可在插件中填写 标题|红果ID 直接核验", status)
	case http.StatusTooManyRequests:
		return "红果在线搜索已限流（HTTP 429），请稍后重试"
	default:
		return fmt.Sprintf("红果公开搜索返回 HTTP %d", status)
	}
}

func getDetail(fetch fetchPage, id string) (pluginapi.MediaScrapeMetadata, error) {
	body, err := fetch("/detail?series_id=" + url.QueryEscape(id))
	if err != nil {
		return pluginapi.MediaScrapeMetadata{}, err
	}
	return readDetail(body, id)
}

func resolve(call pluginapi.MediaScrapeCall, configured []catalogEntry, catalog loadSearch, details loadDetail, searches ...loadSearch) (pluginapi.MediaScrapeResult, error) {
	if call.Provider != "hongguo" {
		return pluginapi.MediaScrapeResult{}, fmt.Errorf("未声明的红果刮削源")
	}
	if call.Kind != "Series" && call.Kind != "Movie" {
		return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeNotFound}, nil
	}
	if call.Manual && call.ID == "" {
		return manualSearch(call, configured, catalog, details, searches...)
	}

	entry := catalogEntry{ID: call.ID}
	var ambiguous bool
	public := false
	if entry.ID != "" {
		if !validID(entry.ID) {
			return pluginapi.MediaScrapeResult{}, fmt.Errorf("红果短剧 ID 无效")
		}
		for _, item := range configured {
			if item.ID == entry.ID && item.ReleaseDate != "" {
				entry.ReleaseDate = item.ReleaseDate
				break
			}
		}
	} else {
		entry, ambiguous = exactTitle(configured, call.Name, call.Year)
		if entry.ID == "" && !ambiguous && normalizeTitle(call.Name) != "" {
			entries, catalogErr := catalog(call.Name)
			entry, ambiguous = exactTitle(entries, call.Name, call.Year)
			if entry.ID == "" && !ambiguous && len(searches) > 0 {
				searchEntries, searchErr := searches[0](call.Name)
				if searchErr != nil {
					return pluginapi.MediaScrapeResult{}, errors.Join(searchErr, catalogErr)
				}
				entry, ambiguous = exactTitle(searchEntries, call.Name, call.Year)
			}
			if entry.ID == "" && !ambiguous && catalogErr != nil {
				return pluginapi.MediaScrapeResult{}, catalogErr
			}
			public = entry.ID != ""
		}
	}
	if ambiguous {
		return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeAmbiguous}, nil
	}
	if entry.ID == "" {
		return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeNotFound}, nil
	}

	metadata, err := details(entry.ID)
	if errors.Is(err, errPageNotFound) {
		return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeNotFound}, nil
	}
	if err != nil {
		return pluginapi.MediaScrapeResult{}, err
	}
	if entry.ReleaseDate != "" {
		metadata.ReleaseDate = entry.ReleaseDate
		metadata.Year, _ = strconv.Atoi(entry.ReleaseDate[:4])
	}
	if public && normalizeTitle(metadata.Title) != normalizeTitle(call.Name) {
		// A cached listing and the current detail can disagree after a title change.
		return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeAmbiguous}, nil
	}
	return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeMatched, Metadata: &metadata}, nil
}

func parseTitleCatalog(raw string) ([]catalogEntry, error) {
	lines := strings.FieldsFunc(raw, func(r rune) bool { return r == ';' || r == '\n' })
	entries := make([]catalogEntry, 0, len(lines))
	for i, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		values := strings.Split(line, "|")
		if len(values) < 2 || len(values) > 3 {
			return nil, fmt.Errorf("红果标题目录第 %d 条格式无效，请填写 标题|红果ID，多条用分号分隔", i+1)
		}
		entry := catalogEntry{Title: strings.TrimSpace(values[0]), ID: strings.TrimSpace(values[1])}
		if len(values) == 3 {
			entry.ReleaseDate = strings.TrimSpace(values[2])
			if _, err := time.Parse(time.DateOnly, entry.ReleaseDate); entry.ReleaseDate != "" && err != nil {
				return nil, fmt.Errorf("红果标题目录第 %d 条首播日期无效", i+1)
			}
		}
		if normalizeTitle(entry.Title) == "" || len(entry.Title) > 512 || !validID(entry.ID) {
			return nil, fmt.Errorf("红果标题目录第 %d 条标题或 ID 无效", i+1)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func exactTitle(entries []catalogEntry, name string, year int) (catalogEntry, bool) {
	normalized := normalizeTitle(name)
	if normalized == "" {
		return catalogEntry{}, false
	}
	var selected catalogEntry
	for _, entry := range entries {
		if normalizeTitle(entry.Title) != normalized {
			continue
		}
		if year != 0 && entry.ReleaseDate != "" && !strings.HasPrefix(entry.ReleaseDate, fmt.Sprintf("%04d-", year)) {
			continue
		}
		if selected.ID != "" && selected.ID != entry.ID {
			return catalogEntry{}, true
		}
		if selected.ReleaseDate == "" {
			selected = entry
		}
	}
	return selected, false
}
