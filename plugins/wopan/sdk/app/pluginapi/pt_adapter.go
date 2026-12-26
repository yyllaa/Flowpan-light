package pluginapi

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	PTAdapterMode         = "pt_adapter"
	PTAdapterFeature      = "pt.adapter"
	PTAdapterPermission   = "pt.adapter"
	PTAdapterHTTPTool     = "pt.http"
	PTAdapterSearch       = "search"
	PTAdapterProbe        = "probe"
	PTAdapterDownload     = "download"
	PTAdapterSiteOrigin   = "site"
	PTAdapterAPIOrigin    = "api"
	MaxPTAdapterHTTPCalls = 8
	MaxPTAdapterHTTPBody  = 512 << 10
)

type PTAdapterDefinition struct {
	Protocol string   `json:"protocol"`
	Domains  []string `json:"domains"`
}

var (
	ptAdapterDomainPart = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	ptAdapterReference  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]{0,255}$`)
	ptAdapterPath       = regexp.MustCompile(`^/[A-Za-z0-9._~/-]*$`)
	ptAdapterBTIH       = regexp.MustCompile(`(?i)^urn:btih:([a-f0-9]{40}|[a-z2-7]{32})$`)
	ptAdapterBTMH       = regexp.MustCompile(`(?i)^urn:btmh:1220[a-f0-9]{64}$`)
)

func (d PTAdapterDefinition) Validate() error {
	if !identifier.MatchString(d.Protocol) || len(d.Domains) == 0 || len(d.Domains) > 32 {
		return fmt.Errorf("PT 站点适配器声明无效")
	}
	seen := make(map[string]bool, len(d.Domains))
	for _, domain := range d.Domains {
		if len(domain) > 253 || !strings.Contains(domain, ".") || net.ParseIP(domain) != nil || seen[domain] {
			return fmt.Errorf("PT 站点适配器域名无效")
		}
		for _, part := range strings.Split(domain, ".") {
			if !ptAdapterDomainPart.MatchString(part) {
				return fmt.Errorf("PT 站点适配器域名无效")
			}
		}
		seen[domain] = true
	}
	return nil
}

func (d PTAdapterDefinition) MatchesDomain(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, domain := range d.Domains {
		if domain == host {
			return true
		}
	}
	return false
}

// PTAdapterCall contains only host-selected, non-secret site data. References
// and cursors are opaque identifiers, never authenticated request URLs.
type PTAdapterCall struct {
	Protocol     string              `json:"protocol"`
	Operation    string              `json:"operation"`
	SiteURL      string              `json:"site_url"`
	APIURL       string              `json:"api_url,omitempty"`
	Query        string              `json:"query,omitempty"`
	Cursor       string              `json:"cursor,omitempty"`
	Reference    string              `json:"reference,omitempty"`
	SearchPath   string              `json:"search_path,omitempty"`
	DownloadPath string              `json:"download_path,omitempty"`
	Categories   map[string][]string `json:"categories,omitempty"`
}

func (c PTAdapterCall) Validate() error {
	if !identifier.MatchString(c.Protocol) || !validPTAdapterBase(c.SiteURL) || c.APIURL != "" && !validPTAdapterBase(c.APIURL) ||
		c.SearchPath != "" && !validPTAdapterPath(c.SearchPath) || c.DownloadPath != "" && !validPTAdapterPath(c.DownloadPath) {
		return fmt.Errorf("PT 站点适配器调用上下文无效")
	}
	switch c.Operation {
	case PTAdapterSearch:
		if c.Reference != "" || !validPTAdapterText(c.Query, 1024) || c.Cursor != "" && !ptAdapterReference.MatchString(c.Cursor) {
			return fmt.Errorf("PT 站点搜索参数无效")
		}
	case PTAdapterProbe:
		if c.Query != "" || c.Cursor != "" || c.Reference != "" {
			return fmt.Errorf("PT 站点检测参数无效")
		}
	case PTAdapterDownload:
		if c.Query != "" || c.Cursor != "" || !ptAdapterReference.MatchString(c.Reference) {
			return fmt.Errorf("PT 站点下载引用无效")
		}
	default:
		return fmt.Errorf("PT 站点适配器操作无效")
	}
	if len(c.Categories) > 16 {
		return fmt.Errorf("PT 站点分类超过上限")
	}
	for kind, values := range c.Categories {
		if !identifier.MatchString(kind) || len(values) > 128 || !validPTAdapterStrings(values, 128) {
			return fmt.Errorf("PT 站点分类无效")
		}
	}
	return nil
}

// AllowsURL compares a guest result with the origins approved by the host for
// this operation. The transport must also validate any redirect it follows.
func (c PTAdapterCall) AllowsURL(raw string) bool {
	target, ok := parsePTAdapterHTTPURL(raw)
	if !ok {
		return false
	}
	for _, rawOrigin := range []string{c.SiteURL, c.APIURL} {
		if base, ok := parsePTAdapterHTTPURL(rawOrigin); ok && target.Scheme == base.Scheme && strings.EqualFold(target.Host, base.Host) {
			return true
		}
	}
	return false
}

// PTAdapterHTTPRequest describes a request to one of the current site's
// approved origins. Authentication and transport policy are supplied by the host.
type PTAdapterHTTPRequest struct {
	Origin string            `json:"origin"`
	Method string            `json:"method"`
	Path   string            `json:"path"`
	Query  map[string]string `json:"query,omitempty"`
	Body   json.RawMessage   `json:"body,omitempty"`
}

func (r PTAdapterHTTPRequest) Validate() error {
	if (r.Origin != PTAdapterSiteOrigin && r.Origin != PTAdapterAPIOrigin) ||
		(r.Method != "GET" && r.Method != "POST") || !validPTAdapterPath(r.Path) || len(r.Query) > 64 {
		return fmt.Errorf("PT 站点请求目标无效")
	}
	if len(r.Body) > 32<<10 || len(r.Body) != 0 && (r.Method != "POST" || !json.Valid(r.Body)) {
		return fmt.Errorf("PT 站点请求内容无效")
	}
	for key, value := range r.Query {
		if strings.TrimSpace(key) == "" || !validPTAdapterText(key, 96) || !validPTAdapterText(value, 2048) {
			return fmt.Errorf("PT 站点请求参数无效")
		}
	}
	return nil
}

type PTAdapterHTTPResponse struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

func (r PTAdapterHTTPResponse) Validate() error {
	if r.Status < 100 || r.Status > 599 || len(r.Body) > MaxPTAdapterHTTPBody || !utf8.ValidString(r.Body) {
		return fmt.Errorf("PT 站点响应超出限制或格式无效")
	}
	return nil
}

type PTAdapterRelease struct {
	Reference      string   `json:"reference"`
	Title          string   `json:"title"`
	DetailURL      string   `json:"detail_url,omitempty"`
	TMDB           string   `json:"tmdb,omitempty"`
	Kind           string   `json:"kind,omitempty"`
	Seeders        int      `json:"seeders,omitempty"`
	SeedersKnown   bool     `json:"seeders_known,omitempty"`
	Size           int64    `json:"size,omitempty"`
	Free           bool     `json:"free,omitempty"`
	FreeUntil      int64    `json:"free_until,omitempty"`
	Hash           string   `json:"hash,omitempty"`
	Effects        []string `json:"effects,omitempty"`
	Resolution     string   `json:"resolution,omitempty"`
	Quality        string   `json:"quality,omitempty"`
	Codec          string   `json:"codec,omitempty"`
	Group          string   `json:"group,omitempty"`
	Attributes     string   `json:"attributes,omitempty"`
	Subtitles      []string `json:"subtitles,omitempty"`
	Description    string   `json:"description,omitempty"`
	Leechers       *int     `json:"leechers,omitempty"`
	Published      *int64   `json:"published,omitempty"`
	DownloadFactor *float64 `json:"download_factor,omitempty"`
	UploadFactor   *float64 `json:"upload_factor,omitempty"`
}

func (r PTAdapterRelease) validate() error {
	if !ptAdapterReference.MatchString(r.Reference) || strings.TrimSpace(r.Title) == "" || !validPTAdapterText(r.Title, 1024) ||
		r.Seeders < 0 || r.Size < 0 || r.FreeUntil < 0 || r.Leechers != nil && *r.Leechers < 0 ||
		r.Published != nil && *r.Published < 0 || !validPTAdapterNumber(r.DownloadFactor) || !validPTAdapterNumber(r.UploadFactor) {
		return fmt.Errorf("PT 站点搜索结果无效")
	}
	if r.DetailURL != "" {
		if _, valid := parsePTAdapterHTTPURL(r.DetailURL); !valid {
			return fmt.Errorf("PT 站点详情地址无效")
		}
	}
	values := []string{r.TMDB, r.Kind, r.Hash, r.Resolution, r.Quality, r.Codec, r.Group}
	if !validPTAdapterStrings(values, 256) || !validPTAdapterText(r.Attributes, 2048) ||
		len(r.Description) > 16<<10 || !utf8.ValidString(r.Description) || strings.ContainsRune(r.Description, 0) ||
		len(r.Effects) > 64 || len(r.Subtitles) > 64 || !validPTAdapterStrings(r.Effects, 256) || !validPTAdapterStrings(r.Subtitles, 256) {
		return fmt.Errorf("PT 站点刊载属性无效")
	}
	return nil
}

type PTAdapterCategory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type PTAdapterUserData struct {
	UserID      string   `json:"user_id,omitempty"`
	Username    string   `json:"username,omitempty"`
	Level       string   `json:"level,omitempty"`
	Uploaded    *int64   `json:"uploaded,omitempty"`
	Downloaded  *int64   `json:"downloaded,omitempty"`
	Ratio       *float64 `json:"ratio,omitempty"`
	Bonus       *float64 `json:"bonus,omitempty"`
	Seeding     *int     `json:"seeding,omitempty"`
	SeedingSize *int64   `json:"seeding_size,omitempty"`
	Leeching    *int     `json:"leeching,omitempty"`
}

type PTAdapterProbeResult struct {
	Name           string              `json:"name,omitempty"`
	SupportedTypes []string            `json:"supported_types,omitempty"`
	Categories     []PTAdapterCategory `json:"categories,omitempty"`
	UserData       *PTAdapterUserData  `json:"user_data,omitempty"`
	Releases       int                 `json:"releases,omitempty"`
}

func (r PTAdapterProbeResult) validate() error {
	if !validPTAdapterText(r.Name, 256) || r.Releases < 0 || r.Releases > 200 || len(r.SupportedTypes) > 8 || len(r.Categories) > 300 {
		return fmt.Errorf("PT 站点检测结果无效")
	}
	for _, kind := range r.SupportedTypes {
		switch kind {
		case "movie", "tv", "music", "book":
		default:
			return fmt.Errorf("PT 站点媒体类型无效")
		}
	}
	for _, category := range r.Categories {
		if strings.TrimSpace(category.ID) == "" || strings.TrimSpace(category.Name) == "" ||
			!validPTAdapterStrings([]string{category.ID, category.Name}, 256) {
			return fmt.Errorf("PT 站点分类无效")
		}
	}
	if data := r.UserData; data != nil {
		if !validPTAdapterStrings([]string{data.UserID, data.Username, data.Level}, 256) ||
			data.Uploaded != nil && *data.Uploaded < 0 || data.Downloaded != nil && *data.Downloaded < 0 ||
			!validPTAdapterNumber(data.Ratio) || !validPTAdapterNumber(data.Bonus) ||
			data.Seeding != nil && *data.Seeding < 0 || data.SeedingSize != nil && *data.SeedingSize < 0 ||
			data.Leeching != nil && *data.Leeching < 0 {
			return fmt.Errorf("PT 站点账号资料无效")
		}
	}
	return nil
}

type PTAdapterDownloadResult struct {
	URL    string `json:"url,omitempty"`
	Magnet string `json:"magnet,omitempty"`
}

func (r PTAdapterDownloadResult) validate() error {
	if r.URL != "" && r.Magnet == "" {
		if _, ok := parsePTAdapterHTTPURL(r.URL); ok {
			return nil
		}
	}
	if r.URL == "" && validPTAdapterText(r.Magnet, 8192) {
		u, err := url.Parse(r.Magnet)
		if err == nil && u.Scheme == "magnet" && u.Host == "" && u.User == nil && u.Path == "" && u.Opaque == "" && u.Fragment == "" {
			for _, exactTopic := range u.Query()["xt"] {
				if ptAdapterBTIH.MatchString(exactTopic) || ptAdapterBTMH.MatchString(exactTopic) {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("PT 站点下载地址无效")
}

type PTAdapterResult struct {
	Releases []PTAdapterRelease       `json:"releases,omitempty"`
	Next     string                   `json:"next,omitempty"`
	Probe    *PTAdapterProbeResult    `json:"probe,omitempty"`
	Download *PTAdapterDownloadResult `json:"download,omitempty"`
}

func (r PTAdapterResult) Validate(operation string) error {
	switch operation {
	case PTAdapterSearch:
		if r.Probe != nil || r.Download != nil || len(r.Releases) > 200 || r.Next != "" && !ptAdapterReference.MatchString(r.Next) {
			break
		}
		for _, release := range r.Releases {
			if err := release.validate(); err != nil {
				return err
			}
		}
		return nil
	case PTAdapterProbe:
		if r.Probe != nil && r.Download == nil && len(r.Releases) == 0 && r.Next == "" {
			return r.Probe.validate()
		}
	case PTAdapterDownload:
		if r.Download != nil && r.Probe == nil && len(r.Releases) == 0 && r.Next == "" {
			return r.Download.validate()
		}
	}
	return fmt.Errorf("PT 站点适配器返回了与操作不符的结果")
}

func validPTAdapterBase(raw string) bool {
	u, ok := parsePTAdapterHTTPURL(raw)
	return ok && u.RawQuery == "" && !u.ForceQuery
}

func parsePTAdapterHTTPURL(raw string) (*url.URL, bool) {
	if !validPTAdapterText(raw, 4096) {
		return nil, false
	}
	u, err := url.Parse(raw)
	return u, err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" &&
		u.User == nil && u.Opaque == "" && !strings.Contains(raw, "#")
}

func validPTAdapterPath(path string) bool {
	if len(path) > 1024 || !ptAdapterPath.MatchString(path) || strings.Contains(path, "//") {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

func validPTAdapterText(text string, maxBytes int) bool {
	return len(text) <= maxBytes && utf8.ValidString(text) && !strings.ContainsAny(text, "\x00\r\n")
}

func validPTAdapterStrings(values []string, maxBytes int) bool {
	for _, value := range values {
		if !validPTAdapterText(value, maxBytes) {
			return false
		}
	}
	return true
}

func validPTAdapterNumber(value *float64) bool {
	return value == nil || !math.IsNaN(*value) && !math.IsInf(*value, 0) && *value >= 0
}
