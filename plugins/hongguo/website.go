package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"flowpan/app/pluginapi"
)

var jsonLDScript = regexp.MustCompile(`(?is)<script\b[^>]*\btype=["']application/ld\+json["'][^>]*>(.*?)</script\s*>`)
var routerDataMarker = regexp.MustCompile(`\b_ROUTER_DATA\s*=\s*\{`)

type officialNode struct {
	Type          string         `json:"@type"`
	Graph         []officialNode `json:"@graph"`
	List          []officialNode `json:"itemListElement"`
	URL           string         `json:"url"`
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	Image         string         `json:"image"`
	PublishedDate string         `json:"datePublished"`
}

type officialSeries struct {
	ID          string   `json:"series_id"`
	Title       string   `json:"series_name"`
	Overview    string   `json:"series_intro"`
	PosterURL   string   `json:"series_cover"`
	Genres      []string `json:"tags"`
	Celebrities []struct {
		Name    string `json:"nickname"`
		Role    string `json:"sub_title"`
		IsLabel bool   `json:"is_label"`
	} `json:"celebrities"`
}

type routePayload struct {
	LoaderData struct {
		Detail struct {
			Series officialSeries `json:"seriesDetail"`
			Social struct {
				Rating *float64 `json:"rating"`
			} `json:"seriesSocialInfo"`
		} `json:"detail_page"`
		Category struct {
			Entries []officialSeries `json:"recommendList"`
		} `json:"category_$"`
	} `json:"loaderData"`
}

func structuredNodes(page string) []officialNode {
	var nodes []officialNode
	for _, match := range jsonLDScript.FindAllStringSubmatch(page, -1) {
		var node officialNode
		if json.Unmarshal([]byte(match[1]), &node) == nil {
			nodes = append(nodes, node)
			nodes = append(nodes, node.Graph...)
		}
	}
	return nodes
}

func routeData(page string) (routePayload, error) {
	var result routePayload
	span := routerDataMarker.FindStringIndex(page)
	if span == nil {
		return result, fmt.Errorf("红果官网未返回页面数据")
	}
	err := json.NewDecoder(strings.NewReader(page[span[1]-1:])).Decode(&result)
	return result, err
}

func readPublicCatalog(fetch fetchPage) ([]catalogEntry, error) {
	paths := []string{"/rank/hot-real-drama", "/rank/hot-drama", "/category/real-drama"}
	var entries []catalogEntry
	var failures []error
	seen := make(map[catalogEntry]bool)
	appendEntry := func(entry catalogEntry) {
		if validID(entry.ID) && strings.TrimSpace(entry.Title) != "" && !seen[entry] {
			seen[entry] = true
			entries = append(entries, entry)
		}
	}
	for _, path := range paths {
		page, err := fetch(path)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s：%w", path, err))
			continue
		}
		count := 0
		if path == "/category/real-drama" {
			data, err := routeData(page)
			if err != nil {
				failures = append(failures, fmt.Errorf("红果公开分类格式变化：%w", err))
				continue
			}
			for _, series := range data.LoaderData.Category.Entries {
				if validID(series.ID) && strings.TrimSpace(series.Title) != "" {
					count++
					appendEntry(catalogEntry{Title: strings.TrimSpace(series.Title), ID: series.ID})
				}
			}
		} else {
			for _, node := range structuredNodes(page) {
				if node.Type != "ItemList" {
					continue
				}
				for _, item := range node.List {
					id := detailURLID(item.URL)
					if id != "" && strings.TrimSpace(item.Name) != "" {
						count++
						appendEntry(catalogEntry{Title: strings.TrimSpace(item.Name), ID: id})
					}
				}
			}
		}
		if count == 0 {
			failures = append(failures, fmt.Errorf("红果公开目录 %s 未返回剧集，页面格式可能已变化", path))
		}
	}
	return entries, errors.Join(failures...)
}

func readSearchCatalog(body string) ([]catalogEntry, error) {
	var payload struct {
		SearchList json.RawMessage `json:"searchList"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return nil, fmt.Errorf("红果搜索响应格式无效：%w", err)
	}
	if len(payload.SearchList) == 0 || string(payload.SearchList) == "null" {
		return nil, fmt.Errorf("红果搜索响应缺少 searchList")
	}
	var rows []struct {
		VideoData struct {
			Title string `json:"series_title"`
			ID    string `json:"series_id"`
		} `json:"video_data"`
	}
	if err := json.Unmarshal(payload.SearchList, &rows); err != nil {
		return nil, fmt.Errorf("红果搜索结果格式无效：%w", err)
	}
	entries := make([]catalogEntry, 0, len(rows))
	seen := make(map[catalogEntry]bool, len(rows))
	for _, row := range rows {
		entry := catalogEntry{Title: strings.TrimSpace(row.VideoData.Title), ID: strings.TrimSpace(row.VideoData.ID)}
		if entry.Title == "" || !validID(entry.ID) || seen[entry] {
			continue
		}
		seen[entry] = true
		entries = append(entries, entry)
	}
	if len(rows) != 0 && len(entries) == 0 {
		return nil, fmt.Errorf("红果搜索结果缺少可核验的剧名或 ID")
	}
	return entries, nil
}

func detailURLID(raw string) string {
	ref, err := url.Parse(raw)
	if err != nil || ref.Path != "/detail" ||
		(ref.Host != "hongguoduanju.com" && ref.Host != "www.hongguoduanju.com") ||
		ref.Scheme != "https" || ref.User != nil {
		return ""
	}
	id := ref.Query().Get("series_id")
	if !validID(id) {
		return ""
	}
	return id
}

func artworkURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" ||
		(u.Host != "p3-novel.byteimg.com" && u.Host != "p6-novel.byteimg.com" && u.Host != "p3-reading-sign.fqnovelpic.com") {
		return ""
	}
	return raw
}

func readDetail(page, id string) (pluginapi.MediaScrapeMetadata, error) {
	data, _ := routeData(page)
	detail := data.LoaderData.Detail
	series := detail.Series
	result := pluginapi.MediaScrapeMetadata{ID: id}
	if series.ID != "" && series.ID != id {
		return result, fmt.Errorf("红果官网返回了不同的短剧 ID")
	}
	if series.ID == id {
		result.Title = strings.TrimSpace(series.Title)
		result.Overview = strings.TrimSpace(series.Overview)
		result.PosterURL = artworkURL(series.PosterURL)
		result.Genres = series.Genres
		if score := detail.Social.Rating; score != nil && *score > 0 && *score <= 10 {
			result.Rating = score
		}
		for _, person := range series.Celebrities {
			name := strings.TrimSpace(person.Name)
			if person.IsLabel || name == "" {
				continue
			}
			role := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(person.Role), "饰 "))
			result.People = append(result.People, pluginapi.MediaScrapePerson{Name: name, Role: role, Type: "Actor"})
		}
	}
	for _, node := range structuredNodes(page) {
		if (node.Type != "TVSeries" && node.Type != "TVSeason") ||
			detailURLID(node.URL) != id || strings.TrimSpace(node.Name) == "" {
			continue
		}
		if result.Title == "" {
			result.Title = strings.TrimSpace(node.Name)
		}
		if result.Overview == "" {
			result.Overview = strings.TrimSpace(node.Description)
		}
		if result.PosterURL == "" {
			result.PosterURL = artworkURL(node.Image)
		}
		if result.ReleaseDate == "" {
			if _, err := time.Parse(time.DateOnly, node.PublishedDate); err == nil {
				result.ReleaseDate = node.PublishedDate
			}
		}
		break
	}
	if result.Title == "" {
		return result, fmt.Errorf("红果官网未返回该短剧的可核验详情")
	}
	if result.ReleaseDate != "" {
		result.Year, _ = strconv.Atoi(result.ReleaseDate[:4])
	}
	return result, nil
}
