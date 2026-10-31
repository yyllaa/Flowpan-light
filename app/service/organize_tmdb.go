package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

type organizeTMDBInfo struct {
	TMDBID              string              `json:"tmdb_id"`
	Type                string              `json:"type"`
	Title               string              `json:"title"`
	EnTitle             string              `json:"en_title,omitempty"`
	Year                string              `json:"year"`
	Overview            string              `json:"overview,omitempty"`
	PosterPath          string              `json:"poster_path,omitempty"`
	BackdropPath        string              `json:"backdrop_path,omitempty"`
	Status              string              `json:"status,omitempty"`
	NumberOfEpisodes    int                 `json:"number_of_episodes,omitempty"`
	NumberOfSeasons     int                 `json:"number_of_seasons,omitempty"`
	GenreIDs            []string            `json:"genre_ids,omitempty"`
	OriginCountry       []string            `json:"origin_country,omitempty"`
	ProductionCountries []string            `json:"production_countries,omitempty"`
	OriginalLanguage    string              `json:"original_language,omitempty"`
	NextEpisodeSeason   int                 `json:"next_episode_season,omitempty"`
	NextEpisodeNumber   int                 `json:"next_episode_number,omitempty"`
	NextEpisodeAirDate  string              `json:"next_episode_air_date,omitempty"`
	SeasonName          string              `json:"season_name,omitempty"`
	SeasonYear          string              `json:"season_year,omitempty"`
	EpisodeStillPath    string              `json:"episode_still_path,omitempty"`
	Actors              []organizeTMDBActor `json:"actors,omitempty"`
	Extra               map[string][]string `json:"extra,omitempty"`
}

type organizeTMDBActor struct {
	TMDBID      string `json:"tmdb_id,omitempty"`
	Name        string `json:"name"`
	Role        string `json:"role,omitempty"`
	Order       int    `json:"order"`
	ProfilePath string `json:"profile_path,omitempty"`
}

type organizeSeasonInfo struct {
	Name            string
	Year            string
	AirDate         string
	Episodes        map[int]string
	EpisodeIDs      map[int]string
	EpisodeAirDates map[int]string
	EpisodeStills   map[int]string
}

type organizeTMDBClient struct {
	httpClient *http.Client
	baseURL    string
	apiKey     string
	language   string
}

// Request failures are not evidence that a title does not exist.
type organizeTMDBRequestError struct {
	cause   error
	message string
}

func (e *organizeTMDBRequestError) Error() string { return "TMDB 请求失败：" + e.message }
func (e *organizeTMDBRequestError) Unwrap() error { return e.cause }

func isOrganizeTMDBRequestError(err error) bool {
	var requestErr *organizeTMDBRequestError
	return errors.As(err, &requestErr)
}

func (c *organizeTMDBClient) requestError(err error) error {
	// net/http wraps transport errors with the full URL, including api_key.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	message := err.Error()
	if c.apiKey != "" {
		message = strings.ReplaceAll(message, c.apiKey, "[redacted]")
		message = strings.ReplaceAll(message, url.QueryEscape(c.apiKey), "[redacted]")
	}
	return &organizeTMDBRequestError{cause: err, message: message}
}

func retryableOrganizeTMDBError(err error) bool {
	var netErr net.Error
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EPIPE) ||
		(errors.As(err, &netErr) && (netErr.Timeout() || netErr.Temporary()))
}

var (
	organizeTMDBCacheMu     sync.Mutex
	organizeTMDBMediaCache  = map[string]organizeTMDBInfo{}
	organizeTMDBSeasonCache = map[string]organizeSeasonInfo{}
	organizeTMDBMediaAt     = map[string]time.Time{}
	organizeTMDBSeasonAt    = map[string]time.Time{}
)

const (
	organizeTMDBCacheTTL       = 6 * time.Hour
	organizeTMDBMediaCacheMax  = 4096
	organizeTMDBSeasonCacheMax = 4096
)

func newOrganizeTMDBClient(cfg OrganizeConfigPayload) *organizeTMDBClient {
	if strings.TrimSpace(cfg.TMDBAPIKey) == "" {
		return nil
	}
	domain := strings.Trim(strings.TrimSpace(cfg.TMDBDomain), "/")
	domain = strings.TrimPrefix(strings.TrimPrefix(domain, "https://"), "http://")
	if domain == "" {
		domain = "api.tmdb.org"
	}
	language := strings.TrimSpace(cfg.TMDBLanguage)
	if language == "" {
		language = "zh-CN"
	}
	return &organizeTMDBClient{
		httpClient: newOrganizeTMDBHTTPClient(cfg.HTTPProxy),
		baseURL:    "https://" + domain + "/3",
		apiKey:     strings.TrimSpace(cfg.TMDBAPIKey),
		language:   language,
	}
}

func newOrganizeTMDBHTTPClient(proxyRaw string) *http.Client {
	client, _, err := newHTTPClientWithOptionalProxy(proxyRaw, 12*time.Second)
	if err != nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		return &http.Client{Timeout: 12 * time.Second, Transport: transport}
	}
	return client
}

func (c *organizeTMDBClient) recognize(ctx context.Context, video organizeVideoInfo) (organizeTMDBInfo, error) {
	if c == nil {
		return organizeTMDBInfo{}, errors.New("TMDB 未配置")
	}
	mediaType := video.Type
	if mediaType == "" {
		mediaType = "movie"
	}
	key := strings.Join([]string{strings.TrimRight(c.baseURL, "/"), c.language, mediaType, video.TMDBID, video.title(), video.Year, strconv.Itoa(video.SeasonNum)}, "\x00")
	now := time.Now()
	organizeTMDBCacheMu.Lock()
	if cached, ok := organizeTMDBMediaCache[key]; ok && now.Sub(organizeTMDBMediaAt[key]) < organizeTMDBCacheTTL {
		organizeTMDBCacheMu.Unlock()
		return cached, nil
	}
	organizeTMDBCacheMu.Unlock()

	var info organizeTMDBInfo
	var err error
	if strings.TrimSpace(video.TMDBID) != "" {
		info, err = c.details(ctx, mediaType, video.TMDBID)
	} else {
		titles := organizeTMDBSearchTitles(video)
		info, err = c.searchAny(ctx, mediaType, titles, video.Year, video.SeasonNum)
		if err != nil && !isOrganizeTMDBRequestError(err) && mediaType == "movie" && video.EpisodeNum > 0 {
			info, err = c.searchAny(ctx, "tv", titles, video.Year, video.SeasonNum)
		}
	}
	if err != nil {
		return organizeTMDBInfo{}, err
	}
	if info.Type == "tv" && (video.SeasonNum > 0 || video.SeasonExplicit) {
		if season, seasonErr := c.season(ctx, info.TMDBID, video.SeasonNum); seasonErr == nil {
			info.SeasonName = season.Name
			info.SeasonYear = season.Year
		}
	}
	organizeTMDBCacheMu.Lock()
	organizeTMDBMediaCache[key] = info
	organizeTMDBMediaAt[key] = now
	pruneOrganizeTMDBMediaLocked(now, key)
	organizeTMDBCacheMu.Unlock()
	return info, nil
}

func (c *organizeTMDBClient) searchAny(ctx context.Context, mediaType string, titles []string, year string, season int) (organizeTMDBInfo, error) {
	var lastErr error
	for _, title := range titles {
		info, err := c.search(ctx, mediaType, title, year, season)
		if err == nil {
			return info, nil
		}
		if isOrganizeTMDBRequestError(err) {
			return organizeTMDBInfo{}, err
		}
		lastErr = err
	}
	if lastErr != nil {
		return organizeTMDBInfo{}, lastErr
	}
	return organizeTMDBInfo{}, errors.New("TMDB 搜索标题为空")
}

func organizeTMDBSearchTitles(video organizeVideoInfo) []string {
	var titles []string
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		for _, existing := range titles {
			if strings.EqualFold(existing, value) {
				return
			}
		}
		titles = append(titles, value)
	}
	add(video.Name)
	add(video.EnName)
	add(strings.TrimSuffix(video.OriginalName, video.Ext))
	return titles
}

func (c *organizeTMDBClient) search(ctx context.Context, mediaType string, title string, year string, season ...int) (organizeTMDBInfo, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return organizeTMDBInfo{}, errors.New("TMDB 搜索标题为空")
	}
	endpoint := "/search/movie"
	matchYear := year
	laterSeason := mediaType == "tv" && len(season) > 0 && season[0] > 1
	if laterSeason {
		// A later season's release year is not the series' first-air year.
		matchYear = ""
	}
	query := url.Values{
		"query":         {title},
		"include_adult": {"false"},
		"page":          {"1"},
	}
	if mediaType == "tv" {
		endpoint = "/search/tv"
		if matchYear != "" {
			query.Set("first_air_date_year", matchYear)
		}
	} else if year != "" {
		query.Set("year", year)
	}
	var payload struct {
		Results []map[string]any `json:"results"`
	}
	if err := c.getJSON(ctx, endpoint, query, &payload); err != nil {
		return organizeTMDBInfo{}, err
	}
	if len(payload.Results) == 0 {
		return organizeTMDBInfo{}, fmt.Errorf("TMDB 未找到：%s", title)
	}
	// Title validation precedes any season/detail lookup.
	for _, candidate := range payload.Results {
		if !organizeTMDBSearchResultMatches(candidate, mediaType, title, matchYear) {
			continue
		}
		if id := int64FromAny(candidate["id"]); id > 0 {
			if laterSeason && year != "" && !organizeTMDBSearchResultMatches(candidate, mediaType, title, year) {
				info, err := c.season(ctx, strconv.FormatInt(id, 10), season[0])
				if isOrganizeTMDBRequestError(err) {
					return organizeTMDBInfo{}, err
				}
				if err != nil || info.Year == "" || !organizeTMDBYearMatches(info.Year, year) {
					continue
				}
			}
			return c.details(ctx, mediaType, strconv.FormatInt(id, 10))
		}
	}
	return organizeTMDBInfo{}, fmt.Errorf("TMDB 未找到：%s", title)
}

func organizeTMDBSearchResultMatches(candidate map[string]any, mediaType, title, year string) bool {
	normalize := func(value string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, value)
	}
	wanted := normalize(title)
	matched := false
	for _, field := range []string{"title", "original_title", "name", "original_name"} {
		if wanted != "" && normalize(stringFromAny(candidate[field])) == wanted {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	dateField := "release_date"
	if mediaType == "tv" {
		dateField = "first_air_date"
	}
	candidateYear := yearFromDate(stringFromAny(candidate[dateField]))
	return organizeTMDBYearMatches(candidateYear, year)
}

func organizeTMDBYearMatches(candidateYear, year string) bool {
	// Release dates may differ by one year across regions; reject unrelated eras.
	if requested, err := strconv.Atoi(year); err == nil {
		if actual, err := strconv.Atoi(candidateYear); err == nil {
			return actual >= requested-1 && actual <= requested+1
		}
	}
	return true
}

func (c *organizeTMDBClient) details(ctx context.Context, mediaType string, id string) (organizeTMDBInfo, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return organizeTMDBInfo{}, errors.New("TMDB id 为空")
	}
	endpoint := "/movie/" + url.PathEscape(id)
	if mediaType == "tv" {
		endpoint = "/tv/" + url.PathEscape(id)
	}
	raw := map[string]any{}
	query := url.Values{"append_to_response": {"credits"}}
	if err := c.getJSON(ctx, endpoint, query, &raw); err != nil {
		return organizeTMDBInfo{}, err
	}
	return tmdbInfoFromRaw(mediaType, raw), nil
}

func (c *organizeTMDBClient) season(ctx context.Context, tmdbID string, seasonNum int) (organizeSeasonInfo, error) {
	if c == nil || strings.TrimSpace(tmdbID) == "" || seasonNum < 0 {
		return organizeSeasonInfo{}, errors.New("TMDB 季参数为空")
	}
	key := strings.Join([]string{strings.TrimRight(c.baseURL, "/"), c.language, tmdbID, strconv.Itoa(seasonNum)}, "\x00")
	now := time.Now()
	organizeTMDBCacheMu.Lock()
	if cached, ok := organizeTMDBSeasonCache[key]; ok && now.Sub(organizeTMDBSeasonAt[key]) < organizeTMDBCacheTTL {
		organizeTMDBCacheMu.Unlock()
		return cached, nil
	}
	organizeTMDBCacheMu.Unlock()
	raw := map[string]any{}
	err := c.getJSON(ctx, "/tv/"+url.PathEscape(tmdbID)+"/season/"+strconv.Itoa(seasonNum), nil, &raw)
	if err != nil {
		return organizeSeasonInfo{}, err
	}
	info := organizeSeasonInfo{
		Name:            stringFromAny(raw["name"]),
		AirDate:         stringFromAny(raw["air_date"]),
		Episodes:        map[int]string{},
		EpisodeIDs:      map[int]string{},
		EpisodeAirDates: map[int]string{},
		EpisodeStills:   map[int]string{},
	}
	info.Year = yearFromDate(info.AirDate)
	if episodes, ok := raw["episodes"].([]any); ok {
		for _, item := range episodes {
			episode, ok := item.(map[string]any)
			if !ok {
				continue
			}
			number := int(int64FromAny(episode["episode_number"]))
			name := stringFromAny(episode["name"])
			if number > 0 {
				info.Episodes[number] = name
				if id := int64FromAny(episode["id"]); id > 0 {
					info.EpisodeIDs[number] = strconv.FormatInt(id, 10)
				}
				info.EpisodeAirDates[number] = stringFromAny(episode["air_date"])
				info.EpisodeStills[number] = stringFromAny(episode["still_path"])
			}
		}
	}
	organizeTMDBCacheMu.Lock()
	organizeTMDBSeasonCache[key] = info
	organizeTMDBSeasonAt[key] = now
	pruneOrganizeTMDBSeasonLocked(now, key)
	organizeTMDBCacheMu.Unlock()
	return info, nil
}

func pruneOrganizeTMDBMediaLocked(now time.Time, keep string) {
	for key, stored := range organizeTMDBMediaAt {
		if now.Sub(stored) >= organizeTMDBCacheTTL {
			delete(organizeTMDBMediaAt, key)
			delete(organizeTMDBMediaCache, key)
		}
	}
	for len(organizeTMDBMediaCache) >= organizeTMDBMediaCacheMax {
		oldestKey := ""
		var oldest time.Time
		for key, stored := range organizeTMDBMediaAt {
			if key != keep && (oldestKey == "" || stored.Before(oldest)) {
				oldestKey, oldest = key, stored
			}
		}
		if oldestKey == "" {
			return
		}
		delete(organizeTMDBMediaAt, oldestKey)
		delete(organizeTMDBMediaCache, oldestKey)
	}
}

func pruneOrganizeTMDBSeasonLocked(now time.Time, keep string) {
	for key, stored := range organizeTMDBSeasonAt {
		if now.Sub(stored) >= organizeTMDBCacheTTL {
			delete(organizeTMDBSeasonAt, key)
			delete(organizeTMDBSeasonCache, key)
		}
	}
	for len(organizeTMDBSeasonCache) >= organizeTMDBSeasonCacheMax {
		oldestKey := ""
		var oldest time.Time
		for key, stored := range organizeTMDBSeasonAt {
			if key != keep && (oldestKey == "" || stored.Before(oldest)) {
				oldestKey, oldest = key, stored
			}
		}
		if oldestKey == "" {
			return
		}
		delete(organizeTMDBSeasonAt, oldestKey)
		delete(organizeTMDBSeasonCache, oldestKey)
	}
}

func (c *organizeTMDBClient) getJSON(ctx context.Context, endpoint string, query url.Values, target any) error {
	if query == nil {
		query = url.Values{}
	}
	query.Set("api_key", c.apiKey)
	query.Set("language", c.language)
	rawURL := c.baseURL + endpoint + "?" + query.Encode()
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return c.requestError(err)
		}
		req.Header.Set("Accept", "application/json")
		resp, err := c.httpClient.Do(req)
		retry := retryableOrganizeTMDBError(err)
		if err == nil {
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				err = fmt.Errorf("TMDB HTTP %d", resp.StatusCode)
				retry = resp.StatusCode == 429 || resp.StatusCode == 500 || resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504
			} else {
				// Decode completely before modifying target; a truncated response is retryable.
				var raw json.RawMessage
				err = json.NewDecoder(resp.Body).Decode(&raw)
				if err == nil {
					err = json.Unmarshal(raw, target)
				}
				retry = retryableOrganizeTMDBError(err)
			}
			_ = resp.Body.Close()
			// Preserve the existing missing-resource/recognition fallback.
			if resp.StatusCode == http.StatusNotFound {
				return err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			return nil
		}
		if !retry || attempt >= 2 {
			return c.requestError(err)
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func tmdbInfoFromRaw(mediaType string, raw map[string]any) organizeTMDBInfo {
	title := firstNonEmpty(stringFromAny(raw["title"]), stringFromAny(raw["name"]))
	year := yearFromDate(firstNonEmpty(stringFromAny(raw["release_date"]), stringFromAny(raw["first_air_date"])))
	info := organizeTMDBInfo{
		TMDBID:              strconv.FormatInt(int64FromAny(raw["id"]), 10),
		Type:                mediaType,
		Title:               title,
		Year:                year,
		Overview:            stringFromAny(raw["overview"]),
		PosterPath:          stringFromAny(raw["poster_path"]),
		BackdropPath:        stringFromAny(raw["backdrop_path"]),
		Status:              stringFromAny(raw["status"]),
		NumberOfEpisodes:    int(int64FromAny(raw["number_of_episodes"])),
		NumberOfSeasons:     int(int64FromAny(raw["number_of_seasons"])),
		OriginalLanguage:    strings.ToUpper(stringFromAny(raw["original_language"])),
		OriginCountry:       stringSliceFromAny(raw["origin_country"]),
		ProductionCountries: productionCountriesFromAny(raw["production_countries"]),
		Extra:               map[string][]string{},
	}
	if info.Type == "" {
		info.Type = "movie"
	}
	if genres, ok := raw["genres"].([]any); ok {
		for _, item := range genres {
			genre, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id := strconv.FormatInt(int64FromAny(genre["id"]), 10)
			name := stringFromAny(genre["name"])
			if id != "0" {
				info.GenreIDs = append(info.GenreIDs, id)
			}
			if name != "" {
				info.GenreIDs = append(info.GenreIDs, strings.ToUpper(name))
			}
		}
	}
	if next, ok := raw["next_episode_to_air"].(map[string]any); ok {
		info.NextEpisodeSeason = int(int64FromAny(next["season_number"]))
		info.NextEpisodeNumber = int(int64FromAny(next["episode_number"]))
		info.NextEpisodeAirDate = stringFromAny(next["air_date"])
	}
	info.Actors = tmdbActorsFromRaw(raw["credits"])
	return info
}

func tmdbActorsFromRaw(value any) []organizeTMDBActor {
	credits, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	cast, ok := credits["cast"].([]any)
	if !ok {
		return nil
	}
	actors := make([]organizeTMDBActor, 0, len(cast))
	for index, item := range cast {
		member, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name := firstNonEmpty(stringFromAny(member["name"]), stringFromAny(member["original_name"]))
		if name == "" {
			continue
		}
		order := index
		if _, exists := member["order"]; exists {
			order = int(int64FromAny(member["order"]))
		}
		actor := organizeTMDBActor{
			Name:        name,
			Role:        stringFromAny(member["character"]),
			Order:       order,
			ProfilePath: stringFromAny(member["profile_path"]),
		}
		if id := int64FromAny(member["id"]); id > 0 {
			actor.TMDBID = strconv.FormatInt(id, 10)
		}
		actors = append(actors, actor)
	}
	return actors
}

func productionCountriesFromAny(value any) []string {
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	var result []string
	for _, item := range list {
		country, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if code := strings.ToUpper(stringFromAny(country["iso_3166_1"])); code != "" {
			result = append(result, code)
		}
	}
	return result
}

func stringSliceFromAny(value any) []string {
	switch typed := value.(type) {
	case []any:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := strings.ToUpper(stringFromAny(item)); text != "" {
				result = append(result, text)
			}
		}
		return result
	case []string:
		return upperList(typed)
	case string:
		if typed == "" {
			return nil
		}
		return []string{strings.ToUpper(typed)}
	}
	return nil
}

func yearFromDate(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 4 {
		return value[:4]
	}
	return ""
}

func int64FromAny(value any) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	case json.Number:
		n, _ := typed.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		return n
	}
	return 0
}

func stringFromAny(value any) string {
	if value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
