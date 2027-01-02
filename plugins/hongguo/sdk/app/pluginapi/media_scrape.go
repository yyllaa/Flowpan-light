package pluginapi

import (
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	MediaScrapeMode             = "media_scrape"
	MediaScrapeFeature          = "media.scrape-provider"
	MediaScrapeMatched          = "matched"
	MediaScrapeNotFound         = "not_found"
	MediaScrapeAmbiguous        = "ambiguous"
	MaxMediaScrapeInlineImage   = 384 << 10
	MaxMediaScrapeInlineArtwork = 512 << 10
)

type MediaScrapeDefinition struct {
	Providers []MediaScrapeProvider `json:"providers"`
}

type MediaScrapeProvider struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Kinds []string `json:"kinds"`
}

func (p MediaScrapeProvider) Supports(kind string) bool {
	return slices.Contains(p.Kinds, kind)
}

func (d MediaScrapeDefinition) Validate() error {
	if len(d.Providers) == 0 || len(d.Providers) > 16 {
		return fmt.Errorf("刮削源须为 1–16 个")
	}
	seen := make(map[string]bool, len(d.Providers))
	for _, p := range d.Providers {
		if !identifier.MatchString(p.ID) || seen[p.ID] || !validScrapeText(p.Name, 120) ||
			strings.TrimSpace(p.Name) == "" || len(p.Kinds) == 0 || len(p.Kinds) > 4 {
			return fmt.Errorf("刮削源声明无效：%s", p.ID)
		}
		seen[p.ID] = true
		kinds := make(map[string]bool, len(p.Kinds))
		for _, kind := range p.Kinds {
			if !validMediaScrapeKind(kind) || kinds[kind] {
				return fmt.Errorf("刮削源媒体类型无效：%s", kind)
			}
			kinds[kind] = true
		}
	}
	return nil
}

// MediaScrapeCall is intentionally limited to an item's searchable metadata.
type MediaScrapeCall struct {
	Provider string `json:"provider"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Manual   bool   `json:"manual,omitempty"`
	Year     int    `json:"year,omitempty"`
	ID       string `json:"id,omitempty"`
	SeriesID string `json:"series_id,omitempty"`
	Season   int    `json:"season,omitempty"`
	Episode  int    `json:"episode,omitempty"`
}

func (c MediaScrapeCall) Validate() error {
	if !identifier.MatchString(c.Provider) || !validMediaScrapeKind(c.Kind) ||
		!validScrapeText(c.Name, 4096) || !validScrapeText(c.ID, 256) || !validScrapeText(c.SeriesID, 256) ||
		strings.TrimSpace(c.Name) == "" && strings.TrimSpace(c.ID) == "" && strings.TrimSpace(c.SeriesID) == "" ||
		c.Year < 0 || c.Year > 9999 || c.Season < 0 || c.Season > 999 || c.Episode < 0 || c.Episode > 9999 ||
		c.Kind == "Episode" && c.Episode == 0 {
		return fmt.Errorf("刮削请求上下文无效")
	}
	return nil
}

func validMediaScrapeKind(kind string) bool {
	switch kind {
	case "Movie", "Series", "Season", "Episode":
		return true
	default:
		return false
	}
}

type MediaScrapePerson struct {
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
	Type string `json:"type,omitempty"`
}

type MediaScrapeMetadata struct {
	ID             string              `json:"id"`
	Title          string              `json:"title"`
	OriginalTitle  string              `json:"original_title,omitempty"`
	Overview       string              `json:"overview,omitempty"`
	Year           int                 `json:"year,omitempty"`
	ReleaseDate    string              `json:"release_date,omitempty"`
	RuntimeMinutes int                 `json:"runtime_minutes,omitempty"`
	Rating         *float64            `json:"rating,omitempty"`
	Genres         []string            `json:"genres,omitempty"`
	Aliases        []string            `json:"aliases,omitempty"`
	People         []MediaScrapePerson `json:"people,omitempty"`
	PosterURL      string              `json:"poster_url,omitempty"`
	BackdropURL    string              `json:"backdrop_url,omitempty"`
	Poster         []byte              `json:"poster,omitempty"`
	Backdrop       []byte              `json:"backdrop,omitempty"`
}

func (m MediaScrapeMetadata) Validate() error {
	if strings.TrimSpace(m.ID) == "" || !validScrapeText(m.ID, 256) ||
		strings.TrimSpace(m.Title) == "" || !validScrapeText(m.Title, 512) || !validScrapeText(m.OriginalTitle, 512) ||
		len(m.Overview) > 32<<10 || strings.ContainsRune(m.Overview, 0) || m.Year < 0 || m.Year > 9999 ||
		m.RuntimeMinutes < 0 || m.RuntimeMinutes > 24*60 ||
		m.Rating != nil && (math.IsNaN(*m.Rating) || *m.Rating < 0 || *m.Rating > 10) ||
		len(m.Genres) > 32 || len(m.Aliases) > 32 || len(m.People) > 100 {
		return fmt.Errorf("刮削元数据无效")
	}
	if m.ReleaseDate != "" {
		if _, err := time.Parse(time.DateOnly, m.ReleaseDate); err != nil {
			return fmt.Errorf("刮削发行日期无效")
		}
	}
	if len(m.Poster) > MaxMediaScrapeInlineImage || len(m.Backdrop) > MaxMediaScrapeInlineImage ||
		len(m.Poster)+len(m.Backdrop) > MaxMediaScrapeInlineArtwork ||
		len(m.Poster) != 0 && m.PosterURL != "" || len(m.Backdrop) != 0 && m.BackdropURL != "" {
		return fmt.Errorf("刮削内联图片无效")
	}
	for _, values := range [][]string{m.Genres, m.Aliases} {
		for _, value := range values {
			if !validScrapeText(value, 512) {
				return fmt.Errorf("刮削元数据字段无效")
			}
		}
	}
	for _, person := range m.People {
		if strings.TrimSpace(person.Name) == "" || !validScrapeText(person.Name, 240) || !validScrapeText(person.Role, 240) {
			return fmt.Errorf("刮削演职人员无效")
		}
		switch person.Type {
		case "", "Actor", "Director", "Writer", "Producer":
		default:
			return fmt.Errorf("刮削演职人员类型无效")
		}
	}
	for _, raw := range []string{m.PosterURL, m.BackdropURL} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if len(raw) > 4096 || err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
			return fmt.Errorf("刮削图片地址无效")
		}
	}
	return nil
}

type MediaScrapeResult struct {
	Status     string                `json:"status"`
	Metadata   *MediaScrapeMetadata  `json:"metadata,omitempty"`
	Candidates []MediaScrapeMetadata `json:"candidates,omitempty"`
	Message    string                `json:"message,omitempty"`
}

func (r MediaScrapeResult) Validate() error {
	if !validScrapeText(r.Message, 800) || len([]rune(r.Message)) > 200 || len(r.Candidates) > 12 {
		return fmt.Errorf("刮削候选或说明超出限制")
	}
	if len(r.Candidates) != 0 {
		if r.Status != MediaScrapeAmbiguous {
			return fmt.Errorf("刮削候选状态无效")
		}
		seen := make(map[string]bool, len(r.Candidates))
		for _, candidate := range r.Candidates {
			if err := candidate.Validate(); err != nil {
				return err
			}
			if seen[candidate.ID] || len(candidate.Poster) != 0 || len(candidate.Backdrop) != 0 {
				return fmt.Errorf("刮削候选 ID 重复或包含内嵌图片")
			}
			seen[candidate.ID] = true
		}
	}
	switch r.Status {
	case MediaScrapeMatched:
		if r.Metadata == nil || r.Message != "" {
			return fmt.Errorf("刮削命中须返回元数据")
		}
		return r.Metadata.Validate()
	case MediaScrapeNotFound, MediaScrapeAmbiguous:
		if r.Metadata == nil {
			return nil
		}
	}
	return fmt.Errorf("刮削结果状态无效")
}

func validScrapeText(s string, max int) bool {
	return len(s) <= max && !strings.ContainsAny(s, "\x00\r\n")
}
