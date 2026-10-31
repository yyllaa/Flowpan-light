package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/service"
)

const (
	embyNotifyDedupWindow        = 45 * time.Second
	embyNotifyBatchQuietWindow   = 180 * time.Second
	embyNotifyBatchMaxWait       = 1800 * time.Second
	embyNotifyRemoteImageTimeout = 4 * time.Second
)

var errEmbyNotifyIgnored = errors.New("忽略 Emby 进度事件")

type embyNotifyEvent struct {
	Type          string
	Title         string
	Status        string
	Message       string
	ImageURL      string
	ImageFetchURL string
	Key           string
	ItemID        string
	ItemType      string
	Series        string
	Season        int
	Episode       int
}

type embyNotifyKind struct {
	Type   string
	Status string
}

type embyNotifyRemoteImage struct {
	ProviderName string `json:"ProviderName"`
	Type         string `json:"Type"`
	URL          string `json:"Url"`
}

type embyNotifyRemoteImagesResponse struct {
	Images []embyNotifyRemoteImage `json:"Images"`
}

type embyNotifyBatch struct {
	Type          string
	Status        string
	Series        string
	Season        int
	StartedAt     time.Time
	Items         []embyNotifyEvent
	Seen          map[string]bool
	Timer         *time.Timer
	ImageURL      string
	ImageFetchURL string
}

func (s *server) handleEmbyNotify(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method == http.MethodGet {
		writeAPIOK(w, map[string]any{"ready": true}, "Emby 通知入口可用")
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
		return
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !embyNotifyTokenOK(r, cfg.EmbyNotifyToken) {
		writeJSON(w, http.StatusUnauthorized, cloudResponse{Code: 401, Msg: "Emby 通知密钥不匹配"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	internalBaseURL := baseURL(r)
	publicBaseURL := strings.TrimRight(strings.TrimSpace(cfg.InteractionCallbackBaseURL), "/")
	if publicBaseURL == "" {
		publicBaseURL = internalBaseURL
	}
	event, rawName, err := parseEmbyNotifyWithImageBases(body, publicBaseURL, internalBaseURL, cfg.EmbyNotifyToken)
	if err != nil {
		if errors.Is(err, errEmbyNotifyIgnored) {
			writeAPIOK(w, map[string]any{"skipped": true, "reason": err.Error()})
			return
		}
		s.appendRuntimeLog("[emby][notify] skipped err=%v raw=%s", err, trimLogText(string(body), 160))
		writeAPIOK(w, map[string]any{"skipped": true, "reason": err.Error()})
		return
	}
	if s.skipEmbyNotify(event.Key) {
		s.appendRuntimeLog("[emby][notify] duplicate type=%s key=%s", event.Type, event.Key)
		writeAPIOK(w, map[string]any{"skipped": true, "reason": "duplicate"})
		return
	}
	if s.queueEmbyNotifyBatch(event) {
		s.appendRuntimeLog("[emby][notify] queued event=%s type=%s title=%s", rawName, event.Type, trimLogText(event.Title, 120))
		s.clearDashboardEmbyCache()
		writeAPIOK(w, map[string]any{"queued": true, "type": event.Type})
		return
	}
	s.appendRuntimeLog("[emby][notify] event=%s type=%s message=%s", rawName, event.Type, trimLogText(event.Message, 180))
	s.notifyEmbyInteractionEvent(event, cfg)
	s.clearDashboardEmbyCache()
	writeAPIOK(w, map[string]any{"notified": true, "type": event.Type})
}

func embyNotifyTokenOK(r *http.Request, token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	candidates := []string{
		r.URL.Query().Get("token"),
		r.Header.Get("X-Flowpan-Token"),
		r.Header.Get("X-Emby-Notify-Token"),
	}
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		candidates = append(candidates, strings.TrimSpace(auth[7:]))
	}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if len(candidate) == len(token) && subtle.ConstantTimeCompare([]byte(candidate), []byte(token)) == 1 {
			return true
		}
	}
	return false
}

func parseEmbyNotify(body []byte, appBaseURL ...string) (embyNotifyEvent, string, error) {
	imageBaseURL := ""
	imageFetchBaseURL := ""
	imageToken := ""
	if len(appBaseURL) > 0 {
		imageBaseURL = appBaseURL[0]
		imageFetchBaseURL = imageBaseURL
	}
	if len(appBaseURL) > 1 {
		imageToken = appBaseURL[1]
	}
	return parseEmbyNotifyWithImageBases(body, imageBaseURL, imageFetchBaseURL, imageToken)
}

func parseEmbyNotifyWithImageBases(body []byte, imageBaseURL string, imageFetchBaseURL string, imageToken string) (embyNotifyEvent, string, error) {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return embyNotifyEvent{}, "", err
	}
	rawName := firstJSONText(payload, "Event", "event", "NotificationType", "Type", "Name", "Title", "EventName")
	kind := classifyEmbyNotify(rawName)
	if kind.Type == "_ignore" {
		return embyNotifyEvent{}, rawName, errEmbyNotifyIgnored
	}
	if kind.Type == "" {
		kind = classifyEmbyNotify(strings.Join(jsonTextValues(payload), " "))
	}
	if kind.Type == "_ignore" {
		return embyNotifyEvent{}, rawName, errEmbyNotifyIgnored
	}
	if kind.Type == "" {
		return embyNotifyEvent{}, rawName, fmt.Errorf("未识别 Emby 事件")
	}
	itemName := embyNotifyItemName(payload)
	itemID := embyNotifyItemID(payload)
	itemType := embyNotifyItemType(payload)
	series := embyNotifySeriesName(payload)
	season := embyNotifySeasonNumber(payload, itemType)
	episode := embyNotifyEpisodeNumber(payload, itemType)
	userName := embyNotifyUserName(payload)
	device := embyNotifyDevice(payload)
	overview := embyNotifyOverview(payload)
	message := embyNotifyMessage(kind.Type, itemName, userName, device, overview)
	status := strings.TrimSpace(kind.Status)
	if status == "" {
		status = map[string]string{
			"emby_added":    "入库成功",
			"emby_deleted":  "删除成功",
			"emby_login":    "登录",
			"emby_playback": "播放",
			"emby_test":     "测试",
		}[kind.Type]
	}
	if status == "" {
		status = "通知"
	}
	key := strings.Join([]string{kind.Type, strings.ToLower(status), strings.ToLower(userName), strings.ToLower(itemName), strings.ToLower(device)}, "\x00")
	title := map[string]string{
		"emby_added":    "Emby 入库",
		"emby_deleted":  "Emby 删除",
		"emby_playback": "Emby 播放",
		"emby_login":    "Emby 登录",
		"emby_test":     "Emby 通知测试",
	}[kind.Type]
	if itemName != "" && kind.Type != "emby_test" {
		title = itemName
	}
	imageURL := ""
	if strings.TrimSpace(imageBaseURL) != "" {
		imageURL = embyNotifyImageURL(payload, imageBaseURL, imageToken)
	}
	imageFetchURL := ""
	if strings.TrimSpace(imageFetchBaseURL) != "" {
		imageFetchURL = embyNotifyImageURL(payload, imageFetchBaseURL, imageToken)
	}
	return embyNotifyEvent{
		Type:          kind.Type,
		Title:         title,
		Status:        status,
		Message:       message,
		ImageURL:      imageURL,
		ImageFetchURL: imageFetchURL,
		Key:           key,
		ItemID:        itemID,
		ItemType:      itemType,
		Series:        series,
		Season:        season,
		Episode:       episode,
	}, rawName, nil
}

func classifyEmbyNotify(name string) embyNotifyKind {
	text := strings.ToLower(strings.TrimSpace(name))
	text = strings.NewReplacer("_", "", "-", "", ".", "", " ", "", ":", "").Replace(text)
	switch {
	case strings.Contains(text, "playbackprogress") || strings.Contains(text, "playprogress"):
		return embyNotifyKind{Type: "_ignore"}
	case strings.Contains(text, "notificationtest") || strings.Contains(text, "systemnotificationtest") || strings.Contains(text, "testnotification"):
		return embyNotifyKind{Type: "emby_test", Status: "测试"}
	case strings.Contains(text, "playbackstart") || strings.Contains(text, "playbackstarted") || strings.Contains(text, "playstart"):
		return embyNotifyKind{Type: "emby_playback", Status: "开始"}
	case strings.Contains(text, "playbackunpause") || strings.Contains(text, "playbackresume") || strings.Contains(text, "playbackresumed") || strings.Contains(text, "playresume"):
		return embyNotifyKind{Type: "emby_playback", Status: "恢复"}
	case strings.Contains(text, "playbackpause") || strings.Contains(text, "playbackpaused") || strings.Contains(text, "playpause"):
		return embyNotifyKind{Type: "emby_playback", Status: "暂停"}
	case strings.Contains(text, "playbackstop") || strings.Contains(text, "playbackstopped") || strings.Contains(text, "playstop"):
		return embyNotifyKind{Type: "emby_playback", Status: "停止"}
	case strings.Contains(text, "userlogin") || strings.Contains(text, "userauthenticated") || strings.Contains(text, "authentication") || strings.Contains(text, "login"):
		return embyNotifyKind{Type: "emby_login"}
	case strings.Contains(text, "itemadded") || strings.Contains(text, "itemcreated") || strings.Contains(text, "librarynew") || strings.Contains(text, "mediaadded") || strings.Contains(text, "newitem"):
		return embyNotifyKind{Type: "emby_added"}
	case strings.Contains(text, "itemdeleted") || strings.Contains(text, "itemremoved") || strings.Contains(text, "librarydeleted") || strings.Contains(text, "mediaremoved") || strings.Contains(text, "delete") || strings.Contains(text, "removed"):
		return embyNotifyKind{Type: "emby_deleted"}
	default:
		return embyNotifyKind{}
	}
}

func embyNotifyItemName(payload map[string]any) string {
	if series := firstNestedJSONText(payload, []string{"Item", "SeriesName"}, []string{"item", "SeriesName"}); series != "" {
		episode := firstNestedJSONText(payload, []string{"Item", "Name"}, []string{"item", "Name"})
		if episode != "" && episode != series {
			return series + " - " + episode
		}
		return series
	}
	return firstJSONText(payload,
		"ItemName", "item_name", "Name", "Title", "MediaName", "SeriesName",
		"Item.Name", "Item.Title", "item.Name", "item.Title",
		"MediaItem.Name", "MediaItem.Title",
	)
}

func embyNotifyItemID(payload map[string]any) string {
	return firstJSONText(payload,
		"ItemId", "ItemID", "item_id", "Id", "ID",
		"Item.Id", "Item.ID", "item.Id", "item.ID",
		"MediaItem.Id", "MediaItem.ID",
		"NowPlayingItem.Id", "NowPlayingItem.ID",
		"Session.NowPlayingItem.Id", "Session.NowPlayingItem.ID",
	)
}

func embyNotifyItemType(payload map[string]any) string {
	return firstJSONText(payload,
		"Item.Type", "item.Type",
		"MediaItem.Type", "mediaItem.Type",
		"NowPlayingItem.Type", "NowPlayingItem.type",
		"ItemType", "item_type",
	)
}

func embyNotifySeriesName(payload map[string]any) string {
	return firstJSONText(payload,
		"Item.SeriesName", "item.SeriesName",
		"SeriesName", "series_name",
		"MediaItem.SeriesName", "mediaItem.SeriesName",
	)
}

func embyNotifySeasonNumber(payload map[string]any, itemType string) int {
	for _, text := range []string{
		firstJSONText(payload, "Item.ParentIndexNumber", "item.ParentIndexNumber"),
		firstJSONText(payload, "ParentIndexNumber", "parent_index_number"),
		firstJSONText(payload, "Item.SeasonNumber", "item.SeasonNumber"),
		firstJSONText(payload, "SeasonNumber", "season_number"),
		firstJSONText(payload, "Season.IndexNumber", "season.IndexNumber"),
	} {
		if value, ok := parseEmbyNotifyInt(text); ok {
			return value
		}
	}
	if strings.EqualFold(strings.TrimSpace(itemType), "Season") {
		for _, text := range []string{
			firstJSONText(payload, "Item.IndexNumber", "item.IndexNumber"),
			firstJSONText(payload, "IndexNumber", "index_number"),
		} {
			if value, ok := parseEmbyNotifyInt(text); ok {
				return value
			}
		}
	}
	return 0
}

func embyNotifyEpisodeNumber(payload map[string]any, itemType string) int {
	if !strings.EqualFold(strings.TrimSpace(itemType), "Episode") {
		return 0
	}
	for _, text := range []string{
		firstJSONText(payload, "Item.IndexNumber", "item.IndexNumber"),
		firstJSONText(payload, "IndexNumber", "index_number"),
		firstJSONText(payload, "Item.EpisodeNumber", "item.EpisodeNumber"),
		firstJSONText(payload, "EpisodeNumber", "episode_number"),
		firstJSONText(payload, "MediaItem.IndexNumber", "mediaItem.IndexNumber"),
	} {
		if value, ok := parseEmbyNotifyInt(text); ok {
			return value
		}
	}
	return 0
}

func parseEmbyNotifyInt(text string) (int, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, false
	}
	value, err := strconv.Atoi(text)
	return value, err == nil
}

func embyNotifyUserName(payload map[string]any) string {
	return firstJSONText(payload,
		"UserName", "Username", "User", "User.Name", "User.Username", "user.Name", "user.Username",
		"Session.UserName", "Session.User.Name", "session.UserName",
	)
}

func embyNotifyDevice(payload map[string]any) string {
	return firstJSONText(payload,
		"DeviceName", "Client", "AppName", "Session.DeviceName", "Session.Client", "Session.AppName",
		"session.DeviceName", "session.Client", "session.AppName",
	)
}

func embyNotifyOverview(payload map[string]any) string {
	return firstJSONText(payload,
		"Overview", "overview", "Description", "description",
		"Item.Overview", "item.Overview", "MediaItem.Overview",
	)
}

func embyNotifyImageURL(payload map[string]any, appBaseURL string, notifyToken ...string) string {
	itemID := embyNotifyItemID(payload)
	itemID = strings.TrimSpace(itemID)
	appBaseURL = strings.TrimRight(strings.TrimSpace(appBaseURL), "/")
	if itemID == "" || appBaseURL == "" {
		return ""
	}
	values := url.Values{}
	values.Set("maxWidth", "900")
	values.Set("quality", "88")
	if len(notifyToken) > 0 && strings.TrimSpace(notifyToken[0]) != "" {
		values.Set("token", strings.TrimSpace(notifyToken[0]))
	}
	return appBaseURL + "/api/dashboard/emby/images/" + url.PathEscape(itemID) + "/Best?" + values.Encode()
}

func (s *server) notifyEmbyInteractionEvent(event embyNotifyEvent, cfg core.Config) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), embyNotifyRemoteImageTimeout)
		defer cancel()
		originalLinkURL := strings.TrimSpace(event.ImageURL)
		event = embyNotifyWithRemoteImage(ctx, cfg, event)
		s.notifyInteractionEvent(embyNotifyInteraction(event, originalLinkURL))
	}()
}

func embyNotifyInteraction(event embyNotifyEvent, originalLinkURL string) service.InteractionNotifyEvent {
	notifyEvent := service.NotifyEmby(event.Type, event.Title, event.Status, event.Message, event.ImageURL)
	notifyEvent.ImageFetchURL = strings.TrimSpace(event.ImageFetchURL)
	if originalLinkURL = strings.TrimSpace(originalLinkURL); originalLinkURL != "" && strings.TrimSpace(event.ImageURL) != originalLinkURL {
		notifyEvent.LinkURL = originalLinkURL
	}
	return notifyEvent
}

func embyNotifyWithRemoteImage(ctx context.Context, cfg core.Config, event embyNotifyEvent) embyNotifyEvent {
	if imageURL := embyNotifyRemoteImageURL(ctx, cfg, event.ItemID); imageURL != "" {
		event.ImageURL = imageURL
	}
	return event
}

func embyNotifyRemoteImageURL(ctx context.Context, cfg core.Config, itemID string) string {
	itemID = strings.TrimSpace(itemID)
	if itemID == "" || !cfg.EmbyEnabled || strings.TrimSpace(cfg.EmbyTargetURL) == "" || strings.TrimSpace(cfg.EmbyAPIKey) == "" {
		return ""
	}
	target, err := normalizeDashboardEmbyURL(cfg.EmbyTargetURL)
	if err != nil {
		return ""
	}
	data, err := requestDashboardEmby(ctx, dashboardEmbyHTTPClient(embyNotifyRemoteImageTimeout), target, cfg.EmbyAPIKey, "/Items/"+url.PathEscape(itemID)+"/RemoteImages", nil)
	if err != nil {
		return ""
	}
	var payload embyNotifyRemoteImagesResponse
	if err := json.Unmarshal(data, &payload); err != nil {
		return ""
	}
	primaryURL := ""
	for _, image := range payload.Images {
		if !strings.EqualFold(strings.TrimSpace(image.ProviderName), "TheMovieDb") {
			continue
		}
		imageURL := strings.TrimSpace(image.URL)
		if imageURL == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(image.Type), "Backdrop") {
			return imageURL
		}
		if primaryURL == "" && strings.EqualFold(strings.TrimSpace(image.Type), "Primary") {
			primaryURL = imageURL
		}
	}
	return primaryURL
}

func embyNotifyMessage(eventType string, itemName string, userName string, device string, overview string) string {
	var lines []string
	lines = append(lines, "时间："+core.DisplayNow().Format(time.DateTime))
	if overview != "" {
		lines = append(lines, "剧情："+trimLogText(overview, 180))
	}
	if eventType == "emby_login" {
		if userName != "" {
			lines = append(lines, "用户："+userName)
		}
		if device != "" {
			lines = append(lines, "设备："+device)
		}
	} else {
		if itemName != "" {
			lines = append(lines, "媒体："+itemName)
		}
		if userName != "" {
			lines = append(lines, "用户："+userName)
		}
		if device != "" {
			lines = append(lines, "设备："+device)
		}
	}
	if len(lines) == 1 {
		return "收到 Emby 事件"
	}
	return strings.Join(lines, "\n")
}

func firstJSONText(payload map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := nestedJSONText(payload, strings.Split(key, ".")); value != "" {
			return value
		}
	}
	return ""
}

func firstNestedJSONText(payload map[string]any, paths ...[]string) string {
	for _, path := range paths {
		if value := nestedJSONText(payload, path); value != "" {
			return value
		}
	}
	return ""
}

func nestedJSONText(value any, path []string) string {
	if len(path) == 0 {
		switch typed := value.(type) {
		case string:
			return strings.TrimSpace(typed)
		case float64:
			return fmt.Sprintf("%.0f", typed)
		case int:
			return fmt.Sprint(typed)
		case int64:
			return fmt.Sprint(typed)
		case fmt.Stringer:
			return strings.TrimSpace(typed.String())
		default:
			return ""
		}
	}
	object, ok := value.(map[string]any)
	if !ok {
		return ""
	}
	want := strings.ToLower(path[0])
	for key, child := range object {
		if strings.ToLower(key) == want {
			return nestedJSONText(child, path[1:])
		}
	}
	return ""
}

func jsonTextValues(value any) []string {
	var result []string
	switch typed := value.(type) {
	case map[string]any:
		for _, child := range typed {
			result = append(result, jsonTextValues(child)...)
		}
	case []any:
		for _, child := range typed {
			result = append(result, jsonTextValues(child)...)
		}
	case string:
		if text := strings.TrimSpace(typed); text != "" {
			result = append(result, text)
		}
	}
	return result
}

func (s *server) skipEmbyNotify(key string) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	now := time.Now()
	s.embyNotifyMu.Lock()
	defer s.embyNotifyMu.Unlock()
	if s.embyNotifySeen == nil {
		s.embyNotifySeen = map[string]time.Time{}
	}
	for seenKey, seenAt := range s.embyNotifySeen {
		if now.Sub(seenAt) > embyNotifyDedupWindow {
			delete(s.embyNotifySeen, seenKey)
		}
	}
	if seenAt, ok := s.embyNotifySeen[key]; ok && now.Sub(seenAt) <= embyNotifyDedupWindow {
		return true
	}
	s.embyNotifySeen[key] = now
	return false
}

func (s *server) queueEmbyNotifyBatch(event embyNotifyEvent) bool {
	key := embyNotifyBatchKey(event)
	if key == "" {
		return false
	}
	now := time.Now()
	s.embyNotifyMu.Lock()
	defer s.embyNotifyMu.Unlock()
	if s.embyNotifyBatches == nil {
		s.embyNotifyBatches = map[string]*embyNotifyBatch{}
	}
	batch := s.embyNotifyBatches[key]
	if batch == nil {
		batch = &embyNotifyBatch{
			Type:          event.Type,
			Status:        event.Status,
			Series:        strings.TrimSpace(event.Series),
			Season:        event.Season,
			StartedAt:     now,
			Seen:          map[string]bool{},
			ImageURL:      strings.TrimSpace(event.ImageURL),
			ImageFetchURL: strings.TrimSpace(event.ImageFetchURL),
		}
		s.embyNotifyBatches[key] = batch
	}
	if batch.StartedAt.IsZero() {
		batch.StartedAt = now
	}
	seenKey := embyNotifyBatchSeenKey(event)
	if seenKey != "" && !batch.Seen[seenKey] {
		batch.Items = append(batch.Items, event)
		batch.Seen[seenKey] = true
	}
	if batch.ImageURL == "" {
		batch.ImageURL = strings.TrimSpace(event.ImageURL)
	}
	if batch.ImageFetchURL == "" {
		batch.ImageFetchURL = strings.TrimSpace(event.ImageFetchURL)
	}
	delay := embyNotifyBatchDelay(batch, now)
	if delay <= 0 {
		if batch.Timer != nil {
			batch.Timer.Stop()
			batch.Timer = nil
		}
		go s.flushEmbyNotifyBatch(key)
		return true
	}
	if batch.Timer == nil {
		batch.Timer = time.AfterFunc(delay, func() {
			s.flushEmbyNotifyBatch(key)
		})
	} else {
		batch.Timer.Reset(delay)
	}
	return true
}

func embyNotifyBatchDelay(batch *embyNotifyBatch, now time.Time) time.Duration {
	if batch == nil {
		return 0
	}
	startedAt := batch.StartedAt
	if startedAt.IsZero() {
		startedAt = now
	}
	deadline := startedAt.Add(embyNotifyBatchMaxWait)
	if quietDeadline := now.Add(embyNotifyBatchQuietWindow); quietDeadline.Before(deadline) {
		deadline = quietDeadline
	}
	return deadline.Sub(now)
}

func (s *server) flushEmbyNotifyBatch(key string) {
	s.embyNotifyMu.Lock()
	batch := s.embyNotifyBatches[key]
	delete(s.embyNotifyBatches, key)
	s.embyNotifyMu.Unlock()
	if batch == nil || len(batch.Items) == 0 {
		return
	}
	event := embyNotifyBatchEvent(batch)
	s.appendRuntimeLog("[emby][notify] batch type=%s title=%s count=%d", event.Type, event.Title, len(batch.Items))
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		cfg = core.Config{}
	}
	s.notifyEmbyInteractionEvent(event, cfg)
	s.clearDashboardEmbyCache()
}

func embyNotifyBatchKey(event embyNotifyEvent) string {
	if event.Type != "emby_added" && event.Type != "emby_deleted" {
		return ""
	}
	itemType := strings.TrimSpace(event.ItemType)
	if !strings.EqualFold(itemType, "Episode") && !strings.EqualFold(itemType, "Season") {
		return ""
	}
	series := strings.TrimSpace(event.Series)
	if series == "" {
		return ""
	}
	return strings.Join([]string{event.Type, strings.ToLower(event.Status), strings.ToLower(series), strconv.Itoa(event.Season)}, "\x00")
}

func embyNotifyBatchSeenKey(event embyNotifyEvent) string {
	if id := strings.TrimSpace(event.ItemID); id != "" {
		return "id:" + id
	}
	return "title:" + strings.ToLower(strings.TrimSpace(event.Title))
}

func embyNotifyBatchEvent(batch *embyNotifyBatch) embyNotifyEvent {
	if batch == nil || len(batch.Items) == 0 {
		return embyNotifyEvent{}
	}
	episodes := embyNotifyBatchEpisodes(batch.Items)
	count := len(episodes)
	if count == 0 {
		count = len(batch.Items)
	}
	if len(batch.Items) == 1 {
		return batch.Items[0]
	}
	title := strings.TrimSpace(batch.Series)
	if batch.Season > 0 {
		title = fmt.Sprintf("%s S%02d", title, batch.Season)
	}
	if title == "" {
		title = batch.Items[0].Title
	}
	lines := []string{
		"时间：" + core.DisplayNow().Format(time.DateTime),
		"媒体：" + title,
		fmt.Sprintf("集数：%d 集", count),
	}
	if detail := embyNotifyBatchDetail(episodes); detail != "" {
		lines = append(lines, "明细："+detail)
	}
	return embyNotifyEvent{
		Type:          batch.Type,
		Title:         title,
		Status:        batch.Status,
		Message:       strings.Join(lines, "\n"),
		ImageURL:      batch.ImageURL,
		ImageFetchURL: batch.ImageFetchURL,
	}
}

func embyNotifyBatchDetail(items []embyNotifyEvent) string {
	if detail := embyNotifyBatchEpisodeRanges(items); detail != "" {
		return detail
	}
	const maxItems = 8
	parts := make([]string, 0, min(len(items), maxItems))
	for i, item := range items {
		if i >= maxItems {
			break
		}
		name := strings.TrimSpace(item.Title)
		if name == "" {
			continue
		}
		if series := strings.TrimSpace(item.Series); series != "" {
			name = strings.TrimSpace(strings.TrimPrefix(name, series+" - "))
		}
		parts = append(parts, name)
	}
	if len(parts) == 0 {
		return ""
	}
	text := strings.Join(parts, "、")
	if len(items) > maxItems {
		text += fmt.Sprintf(" 等 %d 集", len(items))
	}
	return text
}

func embyNotifyBatchEpisodeRanges(items []embyNotifyEvent) string {
	seen := map[int]bool{}
	numbers := make([]int, 0, len(items))
	season := 0
	for _, item := range items {
		if item.Episode <= 0 {
			continue
		}
		if season == 0 && item.Season > 0 {
			season = item.Season
		}
		if seen[item.Episode] {
			continue
		}
		seen[item.Episode] = true
		numbers = append(numbers, item.Episode)
	}
	if len(numbers) == 0 {
		return ""
	}
	sort.Ints(numbers)
	parts := make([]string, 0, len(numbers))
	start := numbers[0]
	prev := numbers[0]
	for _, number := range numbers[1:] {
		if number == prev+1 {
			prev = number
			continue
		}
		parts = append(parts, embyNotifyEpisodeRangeText(season, start, prev))
		start = number
		prev = number
	}
	parts = append(parts, embyNotifyEpisodeRangeText(season, start, prev))
	return strings.Join(parts, "、")
}

func embyNotifyEpisodeRangeText(season int, start int, end int) string {
	prefix := ""
	if season > 0 {
		prefix = fmt.Sprintf("S%02d", season)
	}
	from := fmt.Sprintf("%sE%02d", prefix, start)
	if end <= start {
		return from
	}
	return fmt.Sprintf("%s-%sE%02d", from, prefix, end)
}

func embyNotifyBatchEpisodes(items []embyNotifyEvent) []embyNotifyEvent {
	episodes := make([]embyNotifyEvent, 0, len(items))
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item.ItemType), "Episode") {
			episodes = append(episodes, item)
		}
	}
	return episodes
}

func trimLogText(text string, max int) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\n", " "))
	if max <= 0 || len(text) <= max {
		return text
	}
	return text[:max] + "..."
}
