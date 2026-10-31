package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowpan/app/core"
)

const (
	dashboardEmbyTTL             = 5 * time.Minute
	dashboardEmbyErrorTTL        = 15 * time.Second
	dashboardEmbyTimeout         = 20 * time.Second
	dashboardEmbySummaryTTL      = 30 * time.Minute
	dashboardEmbyNowPlayingLimit = 6
	dashboardEmbyMediaLimit      = core.EmbyDashboardDefaultItemLimit
	dashboardEmbyFetchLimit      = 120
	dashboardEmbyWatchedWindow   = 72 * time.Hour
)

const dashboardEmbyImageFields = "DateCreated,UserData,ImageTags,PrimaryImageTag,ThumbImageTag,ParentThumbItemId,ParentThumbImageTag,SeriesId,SeriesName,SeriesPrimaryImageTag,SeriesThumbImageTag,SeasonId,SeasonPrimaryImageTag,AlbumId,AlbumPrimaryImageTag,ParentBackdropItemId,ParentBackdropImageTags,BackdropImageTags,ParentIndexNumber,IndexNumber,ProductionYear"

type dashboardEmbySummaryLoader func(context.Context, *http.Client, *url.URL, string, string) (dashboardEmbySummary, error)

type dashboardEmbyStats struct {
	Enabled       bool                 `json:"enabled"`
	Ready         bool                 `json:"ready"`
	UserID        string               `json:"user_id,omitempty"`
	UserName      string               `json:"user_name,omitempty"`
	Summary       dashboardEmbySummary `json:"summary"`
	NowPlaying    []dashboardEmbyItem  `json:"now_playing"`
	RecentWatched []dashboardEmbyItem  `json:"recent_watched"`
	RecentlyAdded []dashboardEmbyItem  `json:"recently_added"`
	Error         string               `json:"error,omitempty"`
}

type dashboardEmbySummary struct {
	Movies      int `json:"movies"`
	Series      int `json:"series"`
	Collections int `json:"collections"`
	Music       int `json:"music"`
	Libraries   int `json:"libraries"`
	Plays30Days int `json:"plays_30d"`
}

type dashboardEmbyItem struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	SeriesName string `json:"series_name,omitempty"`
	Season     int    `json:"season,omitempty"`
	Episode    int    `json:"episode,omitempty"`
	Year       int    `json:"year,omitempty"`
	PlayedAt   string `json:"played_at,omitempty"`
	AddedAt    string `json:"added_at,omitempty"`
	ImageURL   string `json:"image_url,omitempty"`
	Progress   int    `json:"progress,omitempty"`
	Paused     bool   `json:"paused,omitempty"`
}

type dashboardEmbyAPIUser struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Policy struct {
		IsDisabled bool `json:"IsDisabled"`
	} `json:"Policy"`
}

type dashboardEmbyAPIItem struct {
	ID                      string            `json:"Id"`
	Name                    string            `json:"Name"`
	Type                    string            `json:"Type"`
	ImageTags               map[string]string `json:"ImageTags"`
	PrimaryImageTag         string            `json:"PrimaryImageTag"`
	ThumbImageTag           string            `json:"ThumbImageTag"`
	ParentThumbItemID       string            `json:"ParentThumbItemId"`
	ParentThumbImageTag     string            `json:"ParentThumbImageTag"`
	SeriesID                string            `json:"SeriesId"`
	SeriesName              string            `json:"SeriesName"`
	SeriesPrimaryImageTag   string            `json:"SeriesPrimaryImageTag"`
	SeriesThumbImageTag     string            `json:"SeriesThumbImageTag"`
	SeasonID                string            `json:"SeasonId"`
	SeasonPrimaryImageTag   string            `json:"SeasonPrimaryImageTag"`
	AlbumID                 string            `json:"AlbumId"`
	AlbumPrimaryImageTag    string            `json:"AlbumPrimaryImageTag"`
	ParentBackdropItemID    string            `json:"ParentBackdropItemId"`
	ParentBackdropImageTags []string          `json:"ParentBackdropImageTags"`
	BackdropImageTags       []string          `json:"BackdropImageTags"`
	ParentIndexNumber       int               `json:"ParentIndexNumber"`
	IndexNumber             int               `json:"IndexNumber"`
	ProductionYear          int               `json:"ProductionYear"`
	RunTimeTicks            int64             `json:"RunTimeTicks"`
	DateCreated             string            `json:"DateCreated"`
	UserData                struct {
		LastPlayedDate string `json:"LastPlayedDate"`
	} `json:"UserData"`
}

type dashboardEmbyItemsResponse struct {
	Items      []dashboardEmbyAPIItem `json:"Items"`
	LowerItems []dashboardEmbyAPIItem `json:"items"`
}

type dashboardEmbyCountsResponse struct {
	MovieCount      int `json:"MovieCount"`
	SeriesCount     int `json:"SeriesCount"`
	SongCount       int `json:"SongCount"`
	AlbumCount      int `json:"AlbumCount"`
	MusicVideoCount int `json:"MusicVideoCount"`
	BoxSetCount     int `json:"BoxSetCount"`
}

type dashboardEmbyViewsResponse struct {
	Items            []dashboardEmbyAPIItem `json:"Items"`
	TotalRecordCount int                    `json:"TotalRecordCount"`
}

type dashboardEmbyActivityResponse struct {
	Items            []dashboardEmbyActivityItem `json:"Items"`
	TotalRecordCount int                         `json:"TotalRecordCount"`
}

type dashboardEmbyActivityItem struct {
	Type   string `json:"Type"`
	Date   string `json:"Date"`
	ItemID string `json:"ItemId"`
	UserID string `json:"UserId"`
}

type dashboardEmbySession struct {
	UserName       string               `json:"UserName"`
	Client         string               `json:"Client"`
	DeviceName     string               `json:"DeviceName"`
	NowPlayingItem dashboardEmbyAPIItem `json:"NowPlayingItem"`
	PlayState      struct {
		PositionTicks int64 `json:"PositionTicks"`
		IsPaused      bool  `json:"IsPaused"`
	} `json:"PlayState"`
}

type dashboardEmbyImageCandidate struct {
	ItemID    string
	ImageType string
	Tag       string
	Index     *int
	MaxHeight int
	MaxWidth  int
	Quality   int
}

func (candidate dashboardEmbyImageCandidate) URL() string {
	itemID := strings.TrimSpace(candidate.ItemID)
	imageType := strings.TrimSpace(candidate.ImageType)
	tag := strings.TrimSpace(candidate.Tag)
	if itemID == "" || imageType == "" || tag == "" {
		return ""
	}
	values := candidate.Query()
	return "/api/dashboard/emby/images/" + url.PathEscape(itemID) + "/" + url.PathEscape(imageType) + "?" + values.Encode()
}

func (candidate dashboardEmbyImageCandidate) Query() url.Values {
	values := url.Values{}
	if tag := strings.TrimSpace(candidate.Tag); tag != "" {
		values.Set("tag", tag)
	}
	if candidate.Index != nil {
		values.Set("index", strconv.Itoa(*candidate.Index))
	}
	if candidate.MaxHeight > 0 {
		values.Set("maxHeight", strconv.Itoa(candidate.MaxHeight))
	}
	if candidate.MaxWidth > 0 {
		values.Set("maxWidth", strconv.Itoa(candidate.MaxWidth))
	}
	quality := candidate.Quality
	if quality <= 0 {
		quality = 90
	}
	values.Set("quality", strconv.Itoa(quality))
	return values
}

func dashboardRefreshesEmby(r *http.Request) bool {
	return r.URL.Query().Get("refresh_emby") == "1"
}

func (s *server) handleDashboardEmbyImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodHead)
		return
	}
	itemID, imageType, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/dashboard/emby/images/"), "/")
	if !ok || strings.TrimSpace(itemID) == "" || strings.TrimSpace(imageType) == "" {
		http.NotFound(w, r)
		return
	}
	if strings.EqualFold(strings.TrimSpace(imageType), "Best") {
		s.handleDashboardEmbyBestImage(w, r, itemID)
		return
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, cloudResponse{Code: 500, Data: map[string]any{}, Msg: err.Error()})
		return
	}
	if !cfg.EmbyEnabled || strings.TrimSpace(cfg.EmbyTargetURL) == "" || strings.TrimSpace(cfg.EmbyAPIKey) == "" {
		http.NotFound(w, r)
		return
	}
	target, err := normalizeDashboardEmbyURL(cfg.EmbyTargetURL)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.proxyDashboardEmbyImage(w, r, target, cfg.EmbyAPIKey, itemID, imageType, r.URL.Query())
}

func (s *server) handleDashboardEmbyBestImage(w http.ResponseWriter, r *http.Request, itemID string) {
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, cloudResponse{Code: 500, Data: map[string]any{}, Msg: err.Error()})
		return
	}
	if !cfg.EmbyEnabled || strings.TrimSpace(cfg.EmbyTargetURL) == "" || strings.TrimSpace(cfg.EmbyAPIKey) == "" {
		http.NotFound(w, r)
		return
	}
	target, err := normalizeDashboardEmbyURL(cfg.EmbyTargetURL)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	client := dashboardEmbyHTTPClient(15 * time.Second)
	item, err := fetchDashboardEmbyItem(r.Context(), client, target, cfg.EmbyAPIKey, itemID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	candidate := dashboardEmbyItemImageCandidate(item)
	if candidate.URL() == "" {
		http.NotFound(w, r)
		return
	}
	s.proxyDashboardEmbyImage(w, r, target, cfg.EmbyAPIKey, candidate.ItemID, candidate.ImageType, candidate.Query())
}

func (s *server) proxyDashboardEmbyImage(w http.ResponseWriter, r *http.Request, target *url.URL, apiKey string, itemID string, imageType string, query url.Values) {
	upstreamURL := dashboardEmbyImageUpstreamURL(target, itemID, imageType, query)
	req, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, cloudResponse{Code: 500, Data: map[string]any{}, Msg: err.Error()})
		return
	}
	req.Header.Set("X-Emby-Token", apiKey)
	if accept := strings.TrimSpace(r.Header.Get("Accept")); accept != "" {
		req.Header.Set("Accept", accept)
	}
	client := dashboardEmbyHTTPClient(20 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, cloudResponse{Code: 502, Data: map[string]any{}, Msg: err.Error()})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	copyDashboardEmbyImageHeaders(w.Header(), resp.Header)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, resp.Body)
}

func intPtr(value int) *int {
	return &value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (s *server) clearDashboardEmbyCache() {
	s.dashboardEmbyMu.Lock()
	s.dashboardEmbyCache = dashboardEmbyStats{}
	s.dashboardEmbyCachedAt = time.Time{}
	s.dashboardEmbyMu.Unlock()
	s.dashboardEmbySummaryMu.Lock()
	s.dashboardEmbySummaryCache = dashboardEmbySummary{}
	s.dashboardEmbySummaryCachedAt = time.Time{}
	s.dashboardEmbySummaryMu.Unlock()
}

func (s *server) cachedDashboardEmby(ctx context.Context, forceRefresh bool) dashboardEmbyStats {
	var stats dashboardEmbyStats
	if !forceRefresh {
		s.dashboardEmbyMu.Lock()
		cached := s.dashboardEmbyCache
		cachedAt := s.dashboardEmbyCachedAt
		s.dashboardEmbyMu.Unlock()
		if dashboardEmbyCacheFresh(cached, cachedAt) {
			stats = cached
			return stats
		}
	}
	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dashboardEmbyTimeout)
	defer cancel()
	stats = s.refreshDashboardEmby(refreshCtx, forceRefresh)
	return stats
}

func dashboardEmbyCacheFresh(stats dashboardEmbyStats, cachedAt time.Time) bool {
	if cachedAt.IsZero() {
		return false
	}
	ttl := dashboardEmbyTTL
	if strings.TrimSpace(stats.Error) != "" {
		ttl = dashboardEmbyErrorTTL
	}
	return time.Since(cachedAt) < ttl
}

func (s *server) refreshDashboardEmby(ctx context.Context, forceRefresh bool) dashboardEmbyStats {
	s.dashboardEmbyRefreshMu.Lock()
	defer s.dashboardEmbyRefreshMu.Unlock()

	s.dashboardEmbyMu.Lock()
	previous := s.dashboardEmbyCache
	previousAt := s.dashboardEmbyCachedAt
	s.dashboardEmbyMu.Unlock()
	if !forceRefresh {
		if dashboardEmbyCacheFresh(previous, previousAt) {
			return previous
		}
	}

	stats := dashboardEmbyStats{
		NowPlaying:    []dashboardEmbyItem{},
		RecentWatched: []dashboardEmbyItem{},
		RecentlyAdded: []dashboardEmbyItem{},
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		stats.Error = err.Error()
	} else {
		stats = s.fetchDashboardEmby(ctx, cfg, forceRefresh)
	}
	if strings.TrimSpace(stats.Error) != "" {
		s.appendRuntimeLog("[emby][dashboard] refresh failed: %s", stats.Error)
		if !previousAt.IsZero() && previous.Ready {
			stats = previous
			stats.Error = "Emby 数据刷新失败，已显示缓存数据"
		} else {
			stats.Error = "Emby 数据刷新失败，稍后自动重试"
		}
	}
	s.dashboardEmbyMu.Lock()
	s.dashboardEmbyCache = stats
	s.dashboardEmbyCachedAt = time.Now()
	s.dashboardEmbyMu.Unlock()
	return stats
}

func (s *server) fetchDashboardEmby(ctx context.Context, cfg core.Config, forceRefresh bool) dashboardEmbyStats {
	return fetchDashboardEmbyWithSummary(ctx, cfg, func(ctx context.Context, client *http.Client, target *url.URL, apiKey string, userID string) (dashboardEmbySummary, error) {
		return s.cachedDashboardEmbySummary(ctx, forceRefresh, client, target, apiKey, userID)
	})
}

func (s *server) cachedDashboardEmbySummary(ctx context.Context, forceRefresh bool, client *http.Client, target *url.URL, apiKey string, userID string) (dashboardEmbySummary, error) {
	if !forceRefresh {
		s.dashboardEmbySummaryMu.Lock()
		cached := s.dashboardEmbySummaryCache
		cachedAt := s.dashboardEmbySummaryCachedAt
		s.dashboardEmbySummaryMu.Unlock()
		if !cachedAt.IsZero() && time.Since(cachedAt) < dashboardEmbySummaryTTL {
			return cached, nil
		}
	}
	summary, err := fetchDashboardEmbySummary(ctx, client, target, apiKey, userID)
	if err != nil {
		return summary, err
	}
	s.dashboardEmbySummaryMu.Lock()
	s.dashboardEmbySummaryCache = summary
	s.dashboardEmbySummaryCachedAt = time.Now()
	s.dashboardEmbySummaryMu.Unlock()
	return summary, nil
}

func fetchDashboardEmbyWithSummary(ctx context.Context, cfg core.Config, summaryLoader dashboardEmbySummaryLoader) dashboardEmbyStats {
	stats := dashboardEmbyStats{
		Enabled:       cfg.EmbyEnabled,
		NowPlaying:    []dashboardEmbyItem{},
		RecentWatched: []dashboardEmbyItem{},
		RecentlyAdded: []dashboardEmbyItem{},
	}
	if !cfg.EmbyEnabled {
		return stats
	}
	if strings.TrimSpace(cfg.EmbyTargetURL) == "" || strings.TrimSpace(cfg.EmbyAPIKey) == "" {
		stats.Error = "Emby \u4e0a\u6e38\u5730\u5740\u6216 API Key \u672a\u914d\u7f6e"
		return stats
	}
	target, err := normalizeDashboardEmbyURL(cfg.EmbyTargetURL)
	if err != nil {
		stats.Error = err.Error()
		return stats
	}
	client := dashboardEmbyHTTPClient(15 * time.Second)
	user, err := fetchDashboardEmbyUser(ctx, client, target, cfg.EmbyAPIKey)
	if err != nil {
		stats.Error = err.Error()
		return stats
	}
	stats.Ready = true
	stats.UserID = user.ID
	stats.UserName = user.Name
	watchedLimit := core.NormalizeEmbyDashboardItemLimit(cfg.EmbyDashboardRecentWatchedLimit)
	addedLimit := core.NormalizeEmbyDashboardItemLimit(cfg.EmbyDashboardRecentlyAddedLimit)

	var nowPlaying, watched, added []dashboardEmbyItem
	var summary dashboardEmbySummary
	var nowPlayingErr, watchedErr, addedErr, summaryErr error
	var wait sync.WaitGroup
	wait.Add(4)
	go func() {
		defer wait.Done()
		nowPlaying, nowPlayingErr = fetchDashboardEmbyNowPlaying(ctx, client, target, cfg.EmbyAPIKey)
	}()
	go func() {
		defer wait.Done()
		watched, watchedErr = fetchDashboardEmbyWatched(ctx, client, target, cfg.EmbyAPIKey, user.ID, watchedLimit)
	}()
	go func() {
		defer wait.Done()
		added, addedErr = fetchDashboardEmbyAdded(ctx, client, target, cfg.EmbyAPIKey, user.ID, addedLimit)
	}()
	go func() {
		defer wait.Done()
		summary, summaryErr = summaryLoader(ctx, client, target, cfg.EmbyAPIKey, user.ID)
	}()
	wait.Wait()
	stats.Summary = summary
	stats.NowPlaying = nowPlaying
	stats.RecentWatched = watched
	stats.RecentlyAdded = added
	var errors []string
	for _, err := range []error{nowPlayingErr, watchedErr, addedErr, summaryErr} {
		if err != nil {
			errors = append(errors, err.Error())
		}
	}
	if len(errors) > 0 {
		stats.Error = strings.Join(errors, "; ")
	}
	return stats
}

func normalizeDashboardEmbyURL(rawURL string) (*url.URL, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, fmt.Errorf("Emby \u76ee\u6807\u5730\u5740\u65e0\u6548")
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	target, err := url.Parse(rawURL)
	if err != nil || target.Scheme == "" || target.Host == "" {
		return nil, fmt.Errorf("Emby \u76ee\u6807\u5730\u5740\u65e0\u6548")
	}
	target.Path = strings.TrimRight(target.Path, "/")
	target.RawQuery = ""
	target.Fragment = ""
	return target, nil
}

func fetchDashboardEmbyUser(ctx context.Context, client *http.Client, target *url.URL, apiKey string) (dashboardEmbyAPIUser, error) {
	data, err := requestDashboardEmby(ctx, client, target, apiKey, "/Users", nil)
	if err != nil {
		return dashboardEmbyAPIUser{}, err
	}
	var users []dashboardEmbyAPIUser
	if err := json.Unmarshal(data, &users); err != nil {
		return dashboardEmbyAPIUser{}, err
	}
	for _, user := range users {
		if strings.TrimSpace(user.ID) != "" && !user.Policy.IsDisabled {
			return user, nil
		}
	}
	if len(users) > 0 && strings.TrimSpace(users[0].ID) != "" {
		return users[0], nil
	}
	return dashboardEmbyAPIUser{}, fmt.Errorf("\u672a\u83b7\u53d6\u5230 Emby \u7528\u6237")
}

func fetchDashboardEmbyWatched(ctx context.Context, client *http.Client, target *url.URL, apiKey string, userID string, limits ...int) ([]dashboardEmbyItem, error) {
	limit := dashboardEmbyItemLimit(limits...)
	activities, err := fetchDashboardEmbyPlaybackActivities(ctx, client, target, apiKey, dashboardEmbyWatchedWindow)
	if err != nil {
		return nil, err
	}
	itemIDs := make([]string, 0, len(activities))
	playedAt := make(map[string]string, len(activities))
	for _, activity := range activities {
		itemID := strings.TrimSpace(activity.ItemID)
		if itemID == "" {
			continue
		}
		if _, ok := playedAt[itemID]; ok {
			continue
		}
		itemIDs = append(itemIDs, itemID)
		playedAt[itemID] = activity.Date
	}
	if len(itemIDs) == 0 {
		return fetchDashboardEmbyWatchedHistory(ctx, client, target, apiKey, userID, limit)
	}
	items, err := fetchDashboardEmbyItems(ctx, client, target, apiKey, itemIDs)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]dashboardEmbyAPIItem, len(items))
	for _, item := range items {
		if id := strings.TrimSpace(item.ID); id != "" {
			byID[id] = item
		}
	}
	result := make([]dashboardEmbyItem, 0, limit)
	seen := map[string]bool{}
	for _, itemID := range itemIDs {
		item, ok := byID[itemID]
		if !ok {
			continue
		}
		key := dashboardEmbyWatchedDedupeKey(item)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, dashboardEmbyItemFromAPI(item, playedAt[itemID], ""))
		if len(result) >= limit {
			break
		}
	}
	if len(result) == 0 {
		return fetchDashboardEmbyWatchedHistory(ctx, client, target, apiKey, userID, limit)
	}
	return result, nil
}

func fetchDashboardEmbyWatchedHistory(ctx context.Context, client *http.Client, target *url.URL, apiKey string, userID string, limit int) ([]dashboardEmbyItem, error) {
	query := url.Values{}
	query.Set("Recursive", "true")
	query.Set("IncludeItemTypes", "Movie,Episode")
	query.Set("Filters", "IsPlayed")
	query.Set("SortBy", "DatePlayed")
	query.Set("SortOrder", "Descending")
	query.Set("Limit", strconv.Itoa(dashboardEmbyFetchLimit))
	setDashboardEmbyImageQuery(query)
	query.Set("Fields", dashboardEmbyImageFields)
	items, err := requestDashboardEmbyItems(ctx, client, target, apiKey, "/Users/"+url.PathEscape(userID)+"/Items", query)
	if err != nil {
		return nil, err
	}
	result := make([]dashboardEmbyItem, 0, limit)
	seen := map[string]bool{}
	for _, item := range items {
		key := dashboardEmbyWatchedDedupeKey(item)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, dashboardEmbyItemFromAPI(item, item.UserData.LastPlayedDate, ""))
		if len(result) >= limit {
			break
		}
	}
	return result, nil
}

func fetchDashboardEmbyPlaybackActivities(ctx context.Context, client *http.Client, target *url.URL, apiKey string, window time.Duration) ([]dashboardEmbyActivityItem, error) {
	if window <= 0 {
		window = dashboardEmbyWatchedWindow
	}
	cutoff := time.Now().Add(-window)
	startIndex := 0
	const limit = 100
	result := make([]dashboardEmbyActivityItem, 0, dashboardEmbyMediaLimit*2)
	for {
		query := url.Values{}
		query.Set("MinDate", cutoff.UTC().Format(time.RFC3339Nano))
		query.Set("StartIndex", strconv.Itoa(startIndex))
		query.Set("Limit", strconv.Itoa(limit))
		query.Set("SortOrder", "Descending")
		data, err := requestDashboardEmby(ctx, client, target, apiKey, "/System/ActivityLog/Entries", query)
		if err != nil {
			return nil, err
		}
		var response dashboardEmbyActivityResponse
		if err := json.Unmarshal(data, &response); err != nil {
			return nil, err
		}
		for _, item := range response.Items {
			activityType := strings.TrimSpace(item.Type)
			if !strings.EqualFold(activityType, "playback.start") && !strings.EqualFold(activityType, "playback.stop") {
				continue
			}
			if strings.TrimSpace(item.ItemID) == "" || !dashboardEmbyDateWithin(item.Date, cutoff) {
				continue
			}
			result = append(result, item)
		}
		startIndex += len(response.Items)
		if len(response.Items) < limit || (response.TotalRecordCount > 0 && startIndex >= response.TotalRecordCount) {
			break
		}
	}
	return result, nil
}

func dashboardEmbyWatchedDedupeKey(item dashboardEmbyAPIItem) string {
	itemID := strings.TrimSpace(item.ID)
	if item.Type == "Episode" && strings.TrimSpace(item.SeriesID) != "" {
		return "series:" + strings.TrimSpace(item.SeriesID)
	}
	return itemID
}

func fetchDashboardEmbyNowPlaying(ctx context.Context, client *http.Client, target *url.URL, apiKey string) ([]dashboardEmbyItem, error) {
	data, err := requestDashboardEmby(ctx, client, target, apiKey, "/Sessions", nil)
	if err != nil {
		return nil, err
	}
	var sessions []dashboardEmbySession
	if err := json.Unmarshal(data, &sessions); err != nil {
		return nil, err
	}
	result := make([]dashboardEmbyItem, 0, dashboardEmbyNowPlayingLimit)
	seen := map[string]bool{}
	for _, session := range sessions {
		item := session.NowPlayingItem
		itemID := strings.TrimSpace(item.ID)
		if itemID == "" || seen[itemID] {
			continue
		}
		seen[itemID] = true
		entry := dashboardEmbyItemFromAPI(item, "", "")
		entry.Progress = dashboardEmbyProgressPercent(session.PlayState.PositionTicks, item.RunTimeTicks)
		entry.Paused = session.PlayState.IsPaused
		result = append(result, entry)
		if len(result) >= dashboardEmbyNowPlayingLimit {
			break
		}
	}
	return result, nil
}

func fetchDashboardEmbyAdded(ctx context.Context, client *http.Client, target *url.URL, apiKey string, userID string, limits ...int) ([]dashboardEmbyItem, error) {
	limit := dashboardEmbyItemLimit(limits...)
	query := url.Values{}
	query.Set("Limit", fmt.Sprint(limit))
	query.Set("IncludeItemTypes", "Movie,Episode")
	setDashboardEmbyImageQuery(query)
	query.Set("Fields", dashboardEmbyImageFields)
	items, err := requestDashboardEmbyItems(ctx, client, target, apiKey, "/Users/"+url.PathEscape(userID)+"/Items/Latest", query)
	if err != nil {
		return nil, err
	}
	result := make([]dashboardEmbyItem, 0, limit)
	for _, item := range items {
		result = append(result, dashboardEmbyItemFromAPI(item, "", item.DateCreated))
		if len(result) >= limit {
			break
		}
	}
	return result, nil
}

func dashboardEmbyItemLimit(limits ...int) int {
	if len(limits) == 0 {
		return dashboardEmbyMediaLimit
	}
	return core.NormalizeEmbyDashboardItemLimit(limits[0])
}

func dashboardEmbyDateWithin(value string, cutoff time.Time) bool {
	parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	return err == nil && !parsed.Before(cutoff)
}

func fetchDashboardEmbyItem(ctx context.Context, client *http.Client, target *url.URL, apiKey string, itemID string) (dashboardEmbyAPIItem, error) {
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return dashboardEmbyAPIItem{}, fmt.Errorf("Emby 项目 ID 为空")
	}
	query := url.Values{}
	query.Set("Ids", itemID)
	setDashboardEmbyImageQuery(query)
	query.Set("Fields", dashboardEmbyImageFields)
	items, err := requestDashboardEmbyItems(ctx, client, target, apiKey, "/Items", query)
	if err != nil {
		return dashboardEmbyAPIItem{}, err
	}
	if len(items) == 0 {
		return dashboardEmbyAPIItem{}, fmt.Errorf("Emby 项目不存在")
	}
	item := items[0]
	if strings.TrimSpace(item.ID) == "" {
		item.ID = itemID
	}
	return item, nil
}

func fetchDashboardEmbyItems(ctx context.Context, client *http.Client, target *url.URL, apiKey string, itemIDs []string) ([]dashboardEmbyAPIItem, error) {
	ids := make([]string, 0, len(itemIDs))
	seen := map[string]bool{}
	for _, itemID := range itemIDs {
		itemID = strings.TrimSpace(itemID)
		if itemID == "" || seen[itemID] {
			continue
		}
		seen[itemID] = true
		ids = append(ids, itemID)
	}
	if len(ids) == 0 {
		return []dashboardEmbyAPIItem{}, nil
	}
	query := url.Values{}
	query.Set("Ids", strings.Join(ids, ","))
	setDashboardEmbyImageQuery(query)
	query.Set("Fields", dashboardEmbyImageFields)
	return requestDashboardEmbyItems(ctx, client, target, apiKey, "/Items", query)
}

func fetchDashboardEmbySummary(ctx context.Context, client *http.Client, target *url.URL, apiKey string, userID string) (dashboardEmbySummary, error) {
	summary := dashboardEmbySummary{}
	var counts dashboardEmbyCountsResponse
	var libraries, collections, plays int
	var countsErr, librariesErr, collectionsErr, playsErr error
	var wait sync.WaitGroup
	wait.Add(4)
	go func() {
		defer wait.Done()
		counts, countsErr = fetchDashboardEmbyCounts(ctx, client, target, apiKey, userID)
	}()
	go func() {
		defer wait.Done()
		libraries, librariesErr = fetchDashboardEmbyLibraryCount(ctx, client, target, apiKey, userID)
	}()
	go func() {
		defer wait.Done()
		collections, collectionsErr = fetchDashboardEmbyCollectionCount(ctx, client, target, apiKey, userID)
	}()
	go func() {
		defer wait.Done()
		plays, playsErr = fetchDashboardEmbyPlayCount(ctx, client, target, apiKey, 30)
	}()
	wait.Wait()
	if countsErr == nil {
		summary.Movies = counts.MovieCount
		summary.Series = counts.SeriesCount
		summary.Collections = counts.BoxSetCount
		summary.Music = counts.SongCount + counts.AlbumCount + counts.MusicVideoCount
	}
	if collectionsErr == nil && collections > summary.Collections {
		summary.Collections = collections
	}
	if librariesErr == nil {
		summary.Libraries = libraries
	}
	if playsErr == nil {
		summary.Plays30Days = plays
	}
	switch {
	case countsErr != nil:
		return summary, countsErr
	case librariesErr != nil:
		return summary, librariesErr
	case playsErr != nil:
		return summary, playsErr
	default:
		return summary, nil
	}
}

func fetchDashboardEmbyCounts(ctx context.Context, client *http.Client, target *url.URL, apiKey string, userID string) (dashboardEmbyCountsResponse, error) {
	query := url.Values{}
	if strings.TrimSpace(userID) != "" {
		query.Set("UserId", strings.TrimSpace(userID))
	}
	data, err := requestDashboardEmby(ctx, client, target, apiKey, "/Items/Counts", query)
	if err != nil {
		return dashboardEmbyCountsResponse{}, err
	}
	var counts dashboardEmbyCountsResponse
	if err := json.Unmarshal(data, &counts); err != nil {
		return dashboardEmbyCountsResponse{}, err
	}
	return counts, nil
}

func fetchDashboardEmbyLibraryCount(ctx context.Context, client *http.Client, target *url.URL, apiKey string, userID string) (int, error) {
	data, err := requestDashboardEmby(ctx, client, target, apiKey, "/Users/"+url.PathEscape(userID)+"/Views", nil)
	if err != nil {
		return 0, err
	}
	var response dashboardEmbyViewsResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return 0, err
	}
	if response.TotalRecordCount > 0 {
		return response.TotalRecordCount, nil
	}
	return len(response.Items), nil
}

func fetchDashboardEmbyCollectionCount(ctx context.Context, client *http.Client, target *url.URL, apiKey string, userID string) (int, error) {
	query := url.Values{}
	query.Set("Recursive", "true")
	query.Set("IncludeItemTypes", "BoxSet")
	query.Set("StartIndex", "0")
	query.Set("Limit", "1")
	query.Set("EnableTotalRecordCount", "true")
	data, err := requestDashboardEmby(ctx, client, target, apiKey, "/Users/"+url.PathEscape(userID)+"/Items", query)
	if err != nil {
		return 0, err
	}
	var response dashboardEmbyViewsResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return 0, err
	}
	if response.TotalRecordCount > 0 {
		return response.TotalRecordCount, nil
	}
	return len(response.Items), nil
}

func fetchDashboardEmbyPlayCount(ctx context.Context, client *http.Client, target *url.URL, apiKey string, days int) (int, error) {
	if days <= 0 {
		days = 30
	}
	minDate := time.Now().AddDate(0, 0, -days).UTC()
	count := 0
	startIndex := 0
	const limit = 100
	for {
		query := url.Values{}
		query.Set("MinDate", minDate.Format(time.RFC3339Nano))
		query.Set("StartIndex", strconv.Itoa(startIndex))
		query.Set("Limit", strconv.Itoa(limit))
		data, err := requestDashboardEmby(ctx, client, target, apiKey, "/System/ActivityLog/Entries", query)
		if err != nil {
			return count, err
		}
		var response dashboardEmbyActivityResponse
		if err := json.Unmarshal(data, &response); err != nil {
			return count, err
		}
		for _, item := range response.Items {
			if strings.EqualFold(strings.TrimSpace(item.Type), "playback.start") {
				count++
			}
		}
		startIndex += len(response.Items)
		if len(response.Items) < limit || (response.TotalRecordCount > 0 && startIndex >= response.TotalRecordCount) {
			break
		}
	}
	return count, nil
}

func dashboardEmbyItemFromAPI(item dashboardEmbyAPIItem, playedAt string, addedAt string) dashboardEmbyItem {
	return dashboardEmbyItem{
		ID:         item.ID,
		Name:       item.Name,
		Type:       item.Type,
		SeriesName: item.SeriesName,
		Season:     item.ParentIndexNumber,
		Episode:    item.IndexNumber,
		Year:       item.ProductionYear,
		PlayedAt:   playedAt,
		AddedAt:    addedAt,
		ImageURL:   dashboardEmbyItemImageURL(item),
	}
}

func dashboardEmbyProgressPercent(positionTicks int64, runtimeTicks int64) int {
	if positionTicks <= 0 || runtimeTicks <= 0 {
		return 0
	}
	progress := int(float64(positionTicks) * 100 / float64(runtimeTicks))
	if progress < 0 {
		return 0
	}
	if progress > 100 {
		return 100
	}
	return progress
}

func dashboardEmbyItemImageURL(item dashboardEmbyAPIItem) string {
	candidate := dashboardEmbyItemImageCandidate(item)
	if imageURL := candidate.URL(); imageURL != "" {
		return imageURL
	}
	return ""
}

func dashboardEmbyItemImageCandidate(item dashboardEmbyAPIItem) dashboardEmbyImageCandidate {
	imageTags := item.ImageTags
	if imageTags == nil {
		imageTags = map[string]string{}
	}
	candidates := []dashboardEmbyImageCandidate{
		{ItemID: item.ID, ImageType: "Primary", Tag: firstNonEmpty(imageTags["Primary"], item.PrimaryImageTag), MaxHeight: 420, Quality: 90},
		{ItemID: item.ID, ImageType: "Thumb", Tag: firstNonEmpty(imageTags["Thumb"], item.ThumbImageTag), MaxHeight: 420, Quality: 90},
		{ItemID: item.ParentThumbItemID, ImageType: "Thumb", Tag: item.ParentThumbImageTag, MaxHeight: 420, Quality: 90},
		{ItemID: item.SeriesID, ImageType: "Primary", Tag: item.SeriesPrimaryImageTag, MaxHeight: 420, Quality: 90},
		{ItemID: item.SeriesID, ImageType: "Thumb", Tag: item.SeriesThumbImageTag, MaxHeight: 420, Quality: 90},
		{ItemID: item.SeasonID, ImageType: "Primary", Tag: item.SeasonPrimaryImageTag, MaxHeight: 420, Quality: 90},
		{ItemID: item.AlbumID, ImageType: "Primary", Tag: item.AlbumPrimaryImageTag, MaxHeight: 420, Quality: 90},
	}
	if item.Type == "Episode" && item.SeriesID != "" {
		candidates[0], candidates[3] = candidates[3], candidates[0]
		candidates[1], candidates[4] = candidates[4], candidates[1]
	}
	for _, candidate := range candidates {
		if imageURL := candidate.URL(); imageURL != "" {
			return candidate
		}
	}
	if len(item.ParentBackdropImageTags) > 0 {
		candidate := dashboardEmbyImageCandidate{
			ItemID:    item.ParentBackdropItemID,
			ImageType: "Backdrop",
			Tag:       item.ParentBackdropImageTags[0],
			Index:     intPtr(0),
			MaxWidth:  640,
			Quality:   85,
		}
		if candidate.URL() != "" {
			return candidate
		}
	}
	if len(item.BackdropImageTags) > 0 {
		candidate := dashboardEmbyImageCandidate{
			ItemID:    item.ID,
			ImageType: "Backdrop",
			Tag:       item.BackdropImageTags[0],
			Index:     intPtr(0),
			MaxWidth:  640,
			Quality:   85,
		}
		if candidate.URL() != "" {
			return candidate
		}
	}
	return dashboardEmbyImageCandidate{}
}

func requestDashboardEmbyItems(ctx context.Context, client *http.Client, target *url.URL, apiKey string, requestPath string, query url.Values) ([]dashboardEmbyAPIItem, error) {
	data, err := requestDashboardEmby(ctx, client, target, apiKey, requestPath, query)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(strings.TrimSpace(string(data)), "[") {
		var items []dashboardEmbyAPIItem
		if err := json.Unmarshal(data, &items); err != nil {
			return nil, err
		}
		return items, nil
	}
	var response dashboardEmbyItemsResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, err
	}
	if len(response.Items) > 0 {
		return response.Items, nil
	}
	return response.LowerItems, nil
}

func setDashboardEmbyImageQuery(query url.Values) {
	query.Set("EnableImages", "true")
	query.Set("ImageTypeLimit", "1")
	query.Set("EnableImageTypes", "Primary,Backdrop,Thumb")
}

func dashboardEmbyHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &http.Client{Timeout: timeout}
}

func requestDashboardEmby(ctx context.Context, client *http.Client, target *url.URL, apiKey string, requestPath string, query url.Values) ([]byte, error) {
	if client == nil {
		client = dashboardEmbyHTTPClient(0)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dashboardEmbyURL(target, requestPath, query), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Emby-Token", strings.TrimSpace(apiKey))
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Emby \u8bf7\u6c42\u5931\u8d25: %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func dashboardEmbyURL(target *url.URL, requestPath string, query url.Values) string {
	clone := *target
	basePath := strings.TrimRight(clone.Path, "/")
	if !strings.HasPrefix(requestPath, "/") {
		requestPath = "/" + requestPath
	}
	clone.Path = basePath + requestPath
	clone.RawPath = ""
	clone.RawQuery = query.Encode()
	return clone.String()
}

func dashboardEmbyImageUpstreamURL(target *url.URL, itemID string, imageType string, query url.Values) string {
	values := url.Values{}
	for _, key := range []string{"tag", "index", "maxHeight", "maxWidth", "quality"} {
		if value := strings.TrimSpace(query.Get(key)); value != "" {
			values.Set(key, value)
		}
	}
	imagePath := "/Items/" + strings.TrimSpace(itemID) + "/Images/" + strings.TrimSpace(imageType)
	if index := strings.TrimSpace(values.Get("index")); index != "" {
		imagePath += "/" + index
		values.Del("index")
	}
	return dashboardEmbyURL(target, imagePath, values)
}

func copyDashboardEmbyImageHeaders(dst http.Header, src http.Header) {
	for _, key := range []string{"Content-Type", "Content-Length", "Last-Modified", "ETag"} {
		if value := src.Get(key); value != "" {
			dst.Set(key, value)
		}
	}
}
