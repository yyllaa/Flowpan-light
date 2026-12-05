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
	"unicode"

	"flowpan/app/pluginapi"
	"flowpan/sdk/pluginwasm"
	"golang.org/x/text/unicode/norm"
)

const website = "https://hongguoduanju.com"
const catalogKey = "public-catalog-v1"
const catalogTTL = 20 * time.Minute
const detailCacheSlots = 16

type catalogEntry struct {
	Title       string `json:"title"`
	ID          string `json:"id"`
	ReleaseDate string `json:"release_date,omitempty"`
}

type publicCatalog struct {
	Fetched time.Time      `json:"fetched"`
	Entries []catalogEntry `json:"entries"`
}

type cachedMetadata struct {
	Fetched  time.Time                     `json:"fetched"`
	Metadata pluginapi.MediaScrapeMetadata `json:"metadata"`
}

type fetchPage func(path string) (string, error)
type loadCatalog func() ([]catalogEntry, error)
type loadDetail func(id string) (pluginapi.MediaScrapeMetadata, error)

var errPageNotFound = errors.New("红果官网未找到该页面")

func main() {
	pluginwasm.Serve(pluginwasm.Handlers{MediaScrape: scrape})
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
	result, err := resolve(call, entries, cachedCatalog, cachedDetail)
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

func cachedCatalog() ([]catalogEntry, error) {
	var cached publicCatalog
	if err := pluginwasm.Get(catalogKey, &cached); err == nil &&
		len(cached.Entries) > 0 && cacheCurrent(cached.Fetched) {
		return cached.Entries, nil
	}
	entries, err := readPublicCatalog(getPage)
	if err != nil {
		return nil, err
	}
	// Cache failures do not turn an otherwise usable public read into an error.
	_ = pluginwasm.Set(catalogKey, publicCatalog{Fetched: time.Now().UTC(), Entries: entries})
	return entries, nil
}

func cacheCurrent(fetched time.Time) bool {
	age := time.Since(fetched)
	return age >= 0 && age < catalogTTL
}

func detailCacheKey(id string) string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(id))
	return "public-detail-v1-" + strconv.Itoa(int(hash.Sum32()%detailCacheSlots))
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

func getDetail(fetch fetchPage, id string) (pluginapi.MediaScrapeMetadata, error) {
	body, err := fetch("/detail?series_id=" + url.QueryEscape(id))
	if err != nil {
		return pluginapi.MediaScrapeMetadata{}, err
	}
	return readDetail(body, id)
}

func resolve(call pluginapi.MediaScrapeCall, configured []catalogEntry, catalog loadCatalog, details loadDetail) (pluginapi.MediaScrapeResult, error) {
	if call.Provider != "hongguo" {
		return pluginapi.MediaScrapeResult{}, fmt.Errorf("未声明的红果刮削源")
	}
	if call.Kind != "Series" && call.Kind != "Movie" {
		return pluginapi.MediaScrapeResult{Status: pluginapi.MediaScrapeNotFound}, nil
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
		if entry.ID == "" && !ambiguous {
			entries, err := catalog()
			if err != nil {
				return pluginapi.MediaScrapeResult{}, err
			}
			entry, ambiguous = exactTitle(entries, call.Name, call.Year)
			public = true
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
	if public && normalizeTitle(metadata.Title) != normalizeTitle(entry.Title) {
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
			return nil, fmt.Errorf("红果标题目录第 %d 条格式无效", i+1)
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

func normalizeTitle(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || strings.ContainsRune("，。！？、·:：,.!?—–-《》「」『』()", r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKC.String(value))
}

func validID(id string) bool {
	return len(id) >= 10 && len(id) <= 24 &&
		strings.IndexFunc(id, func(r rune) bool { return r < '0' || r > '9' }) < 0
}
