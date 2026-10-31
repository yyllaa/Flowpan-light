package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	telegramAPIBaseURL    = "https://api.telegram.org"
	telegramHTTPClientsMu sync.Mutex
	telegramHTTPClients   = map[string]*http.Client{}
	notifyImageCacheMu    sync.Mutex
	notifyImageCache      = map[string]notifyImageCacheEntry{}
)

type notifyImageCacheEntry struct {
	data      []byte
	errText   string
	expiresAt time.Time
}

type telegramTransportError struct {
	err   error
	token string
}

func (e telegramTransportError) Error() string {
	message := e.err.Error()
	if token := strings.TrimSpace(e.token); token != "" {
		message = strings.ReplaceAll(message, token, "<redacted>")
	}
	return message
}

func (e telegramTransportError) Unwrap() error {
	return e.err
}

func (f *Flowpan) Notify(ctx context.Context, event InteractionNotifyEvent) {
	f.notifyInteraction(ctx, event, InteractionInboundMessage{})
}

func (f *Flowpan) TestInteractionNotify(ctx context.Context, req InteractionTestRequest) error {
	cfg := f.Config()
	message := strings.TrimSpace(req.Message)
	if message == "" {
		message = "Flowpan 交互通知测试"
	}
	switch strings.TrimSpace(req.Channel) {
	case "telegram":
		if !cfg.InteractionTelegramEnabled || strings.TrimSpace(cfg.InteractionTelegramBotToken) == "" || len(splitCSV(cfg.InteractionTelegramNotifyChats)) == 0 {
			return errors.New("Telegram 未启用、Bot Token 为空或通知 chat_id 未配置")
		}
	case "wecom":
		if !cfg.InteractionWeComEnabled ||
			strings.TrimSpace(cfg.InteractionWeComCorpID) == "" ||
			strings.TrimSpace(cfg.InteractionWeComAgentID) == "" ||
			strings.TrimSpace(cfg.InteractionWeComSecret) == "" ||
			strings.TrimSpace(cfg.InteractionWeComNotifyTo) == "" {
			return errors.New("企业微信未启用或 CorpID/AgentID/Secret/通知接收人未配置")
		}
	default:
		return errors.New("未知通知通道")
	}
	return f.sendNotification(ctx, req.Channel, NotifyTest(message))
}

func (f *Flowpan) SyncTelegramCommands(ctx context.Context) error {
	cfg := f.Config()
	if !cfg.InteractionTelegramEnabled || strings.TrimSpace(cfg.InteractionTelegramBotToken) == "" {
		return nil
	}
	client, err := f.telegramHTTPClient()
	if err != nil {
		return err
	}
	commands := []map[string]string{
		{"command": "status", "description": "查看仪表盘状态"},
		{"command": "eventsync", "description": "执行 STRM 事件增量"},
	}
	values := url.Values{}
	values.Set("commands", jsonCompact(commands))
	endpoint := telegramBotEndpoint(cfg.InteractionTelegramBotToken, "setMyCommands")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return telegramRequestError(err, cfg.InteractionTelegramBotToken)
	}
	defer func() { _ = resp.Body.Close() }()
	var payload struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return err
	}
	if !payload.OK {
		if payload.Description == "" {
			payload.Description = resp.Status
		}
		return errors.New(payload.Description)
	}
	return nil
}

func (f *Flowpan) PrepareTelegramPolling(ctx context.Context) error {
	cfg := f.Config()
	if !cfg.InteractionTelegramEnabled || strings.TrimSpace(cfg.InteractionTelegramBotToken) == "" {
		return nil
	}
	client, err := f.telegramHTTPClient()
	if err != nil {
		return err
	}
	values := url.Values{"drop_pending_updates": {"false"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, telegramBotEndpoint(cfg.InteractionTelegramBotToken, "deleteWebhook"), strings.NewReader(values.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return telegramRequestError(err, cfg.InteractionTelegramBotToken)
	}
	defer func() { _ = resp.Body.Close() }()
	var payload struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return err
	}
	if !payload.OK {
		return errors.New(firstNonEmpty(payload.Description, resp.Status))
	}
	return nil
}

func (f *Flowpan) notifyInteraction(ctx context.Context, event InteractionNotifyEvent, inbound InteractionInboundMessage) {
	cfg := f.Config()
	if event.Type == "strm_full" && !cfg.InteractionNotifyStrmFull {
		return
	}
	if event.Type == "strm_incremental" && !cfg.InteractionNotifyStrmIncremental {
		return
	}
	if event.Type == "audiobook" && !cfg.InteractionNotifyAudiobook {
		return
	}
	if event.Type == "plugin" && !cfg.InteractionNotifyPlugin {
		return
	}
	if event.Type == "emby_added" && !cfg.InteractionNotifyEmbyAdded {
		return
	}
	if event.Type == "emby_deleted" && !cfg.InteractionNotifyEmbyDeleted {
		return
	}
	if event.Type == "emby_playback" && !cfg.InteractionNotifyEmbyPlayback {
		return
	}
	if event.Type == "emby_login" && !cfg.InteractionNotifyEmbyLogin {
		return
	}
	if err := f.sendNotification(ctx, "", event); err != nil {
		f.log("[notify] failed type=%s err=%v", event.Type, err)
	}
	if inbound.Channel == "telegram" && inbound.ChatID != "" && !csvContains(cfg.InteractionTelegramNotifyChats, inbound.ChatID) {
		_ = f.sendTelegramNotify(ctx, inbound.ChatID, event)
	}
	if inbound.Channel == "wecom" && inbound.Sender != "" && !recipientListContains(cfg.InteractionWeComNotifyTo, inbound.Sender) {
		_ = f.sendWeComNotifyTo(ctx, inbound.Sender, event)
	}
}

func (f *Flowpan) sendNotification(ctx context.Context, channel string, event InteractionNotifyEvent) error {
	cfg := f.Config()
	var errs []string
	if (channel == "" || channel == "telegram") && cfg.InteractionTelegramEnabled {
		for _, chatID := range splitCSV(cfg.InteractionTelegramNotifyChats) {
			if err := f.sendTelegramNotify(ctx, chatID, event); err != nil {
				errs = append(errs, "TG:"+err.Error())
			}
		}
	}
	if (channel == "" || channel == "wecom") && cfg.InteractionWeComEnabled {
		if err := f.sendWeComNotify(ctx, event); err != nil {
			errs = append(errs, "企微:"+err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "；"))
	}
	return nil
}

func formatNotifyMessage(event InteractionNotifyEvent) string {
	title := formatNotifyTitle(event)
	body := formatNotifyBody(event.Message, 0)
	if body == "" {
		return title
	}
	return title + "\n" + body
}

func formatNotifyCaption(event InteractionNotifyEvent) string {
	title := formatNotifyTitle(event)
	body := formatNotifyBody(event.Message, 900)
	if body == "" {
		return title
	}
	return title + "\n" + body
}

func formatTelegramNotifyCaption(event InteractionNotifyEvent) string {
	if event.Type == "emby_playback" {
		title := formatTelegramEmbyPlaybackTitle(event)
		body := formatTelegramEmbyPlaybackPhotoBody(event.Message, 900)
		if body == "" {
			return title
		}
		return cleanNotifyUTF8(title + "\n" + body)
	}
	return formatNotifyCaption(event)
}

func formatTelegramEmbyPlaybackTitle(event InteractionNotifyEvent) string {
	media := notifyMessageField(event.Message, "媒体")
	if media == "" {
		media = strings.TrimSpace(event.Title)
	}
	if media == "" {
		media = "Emby 播放"
	}
	user := notifyMessageField(event.Message, "用户")
	device := notifyMessageField(event.Message, "设备")
	action := telegramEmbyPlaybackAction(event.Status)
	switch {
	case device != "" && user != "":
		return device + " 上 " + user + " " + action + " " + media
	case user != "":
		return user + " " + action + " " + media
	case device != "":
		return device + " " + action + " " + media
	default:
		return strings.TrimSpace(media + " " + strings.TrimSpace(event.Status))
	}
}

func telegramEmbyPlaybackAction(status string) string {
	switch strings.TrimSpace(status) {
	case "开始":
		return "已开始播放"
	case "停止":
		return "已停止播放"
	case "暂停":
		return "已暂停播放"
	case "恢复":
		return "已恢复播放"
	default:
		return "已播放"
	}
}

func formatTelegramEmbyPlaybackPhotoBody(message string, limit int) string {
	var lines []string
	if value := notifyMessageField(message, "时间"); value != "" {
		lines = append(lines, "时间: "+value)
	}
	if value := notifyMessageField(message, "剧情"); value != "" {
		lines = append(lines, "剧情: "+value)
	}
	body := strings.Join(lines, "\n")
	if body == "" {
		body = formatNotifyBody(message, limit)
	} else if limit > 0 {
		body = trimNotifyRunes(body, limit)
	}
	return cleanNotifyUTF8(body)
}

func formatNotifyTitle(event InteractionNotifyEvent) string {
	title := strings.TrimSpace(event.Title)
	if title == "" {
		title = "Flowpan"
	}
	status := strings.TrimSpace(event.Status)
	if status != "" && !strings.Contains(title, status) {
		title += " " + status
	}
	return cleanNotifyUTF8(title)
}

func formatNotifyBody(message string, limit int) string {
	lines := normalizeNotifyLines(message)
	if len(lines) == 0 {
		return ""
	}
	body := strings.Join(lines, "\n")
	if limit > 0 {
		body = trimNotifyRunes(body, limit)
	}
	return cleanNotifyUTF8(body)
}

func notifyMessageField(message string, label string) string {
	label = strings.TrimSpace(label)
	for _, line := range normalizeNotifyLines(message) {
		for _, sep := range []string{"：", ":"} {
			prefix := label + sep
			if strings.HasPrefix(line, prefix) {
				return strings.TrimSpace(strings.TrimPrefix(line, prefix))
			}
		}
	}
	return ""
}

func formatNotifyDescription(event InteractionNotifyEvent) string {
	body := formatNotifyBody(event.Message, 420)
	if body != "" {
		return body
	}
	return formatNotifyTitle(event)
}

func normalizeNotifyLines(message string) []string {
	message = strings.ReplaceAll(message, "\r\n", "\n")
	message = strings.ReplaceAll(message, "\r", "\n")
	raw := strings.Split(message, "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.ReplaceAll(line, "： ", "：")
		lines = append(lines, line)
	}
	return lines
}

func trimNotifyRunes(text string, limit int) string {
	if limit <= 0 {
		return text
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "..."
}

func (f *Flowpan) sendInteractionDirectMessage(ctx context.Context, inbound InteractionInboundMessage, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	switch strings.TrimSpace(strings.ToLower(inbound.Channel)) {
	case "telegram":
		target := firstNonEmpty(strings.TrimSpace(inbound.ChatID), strings.TrimSpace(inbound.Sender))
		if target == "" {
			return errors.New("Telegram 回发目标为空")
		}
		return f.sendTelegramMessage(ctx, target, text)
	case "wecom":
		target := strings.TrimSpace(inbound.Sender)
		if target == "" {
			return errors.New("企业微信回发目标为空")
		}
		return f.sendWeComMessageTo(ctx, target, text)
	default:
		return errors.New("未知交互通道")
	}
}

func (f *Flowpan) SendInteractionDirectMessage(ctx context.Context, inbound InteractionInboundMessage, text string) error {
	return f.sendInteractionDirectMessage(ctx, inbound, text)
}

func (f *Flowpan) interactionAllowed(msg InteractionInboundMessage) bool {
	cfg := f.Config()
	var allowList string
	switch msg.Channel {
	case "telegram":
		allowList = cfg.InteractionTelegramAllowed
	case "wecom":
		allowList = cfg.InteractionWeComAllowed
	default:
		return false
	}
	allowed := splitCSV(allowList)
	if len(allowed) == 0 {
		return true
	}
	candidates := []string{msg.Sender, msg.ChatID}
	for _, deptID := range msg.DeptIDs {
		deptID = strings.TrimSpace(deptID)
		if deptID != "" {
			candidates = append(candidates, "dept:"+deptID, deptID)
		}
	}
	for _, item := range allowed {
		for _, candidate := range candidates {
			if strings.EqualFold(strings.TrimSpace(item), strings.TrimSpace(candidate)) {
				return true
			}
		}
	}
	return false
}

func (f *Flowpan) TelegramGetUpdates(ctx context.Context, offset int64, timeout int) ([]InteractionTelegramUpdate, error) {
	cfg := f.Config()
	if !cfg.InteractionTelegramEnabled || strings.TrimSpace(cfg.InteractionTelegramBotToken) == "" {
		return nil, errors.New("Telegram 未启用或 Bot Token 为空")
	}
	client, err := f.telegramHTTPClientForTimeout(telegramPollHTTPTimeout(timeout))
	if err != nil {
		return nil, err
	}
	values := url.Values{}
	if offset > 0 {
		values.Set("offset", strconv.FormatInt(offset, 10))
	}
	if timeout > 0 {
		values.Set("timeout", strconv.Itoa(timeout))
	}
	endpoint := telegramBotEndpoint(cfg.InteractionTelegramBotToken, "getUpdates") + "?" + values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, telegramRequestError(err, cfg.InteractionTelegramBotToken)
	}
	defer func() { _ = resp.Body.Close() }()
	var payload struct {
		OK          bool                        `json:"ok"`
		Result      []InteractionTelegramUpdate `json:"result"`
		Description string                      `json:"description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	if !payload.OK {
		return nil, errors.New(firstNonEmpty(payload.Description, resp.Status))
	}
	return payload.Result, nil
}

func (f *Flowpan) TelegramLastUpdateID() int64 {
	return interactionTelegramLastUpdate(f.paths)
}

func (f *Flowpan) SaveTelegramLastUpdateID(updateID int64) {
	_ = saveInteractionState(f.paths, "telegram_last_update_id", strconv.FormatInt(updateID, 10))
}

func (f *Flowpan) sendTelegramMessage(ctx context.Context, chatID string, text string) error {
	cfg := f.Config()
	chatID = strings.TrimSpace(chatID)
	if chatID == "" || strings.TrimSpace(cfg.InteractionTelegramBotToken) == "" {
		return nil
	}
	text = cleanNotifyUTF8(text)
	client, err := f.telegramHTTPClient()
	if err != nil {
		return err
	}
	for _, chunk := range telegramMessageChunks(text) {
		values := url.Values{}
		values.Set("chat_id", chatID)
		values.Set("text", chunk)
		endpoint := telegramBotEndpoint(cfg.InteractionTelegramBotToken, "sendMessage")
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(values.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := client.Do(req)
		if err != nil {
			return telegramRequestError(err, cfg.InteractionTelegramBotToken)
		}
		if resp.StatusCode/100 != 2 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			_ = resp.Body.Close()
			return fmt.Errorf("HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		_ = resp.Body.Close()
	}
	return nil
}

func (f *Flowpan) sendTelegramNotify(ctx context.Context, chatID string, event InteractionNotifyEvent) error {
	if strings.TrimSpace(event.ImageURL) == "" {
		return f.sendTelegramMessage(ctx, chatID, formatNotifyMessage(event))
	}
	if err := f.sendTelegramPhoto(ctx, chatID, notifyImageFetchURL(event), formatTelegramNotifyCaption(event)); err == nil {
		return nil
	} else {
		f.log("[notify][telegram] photo failed, fallback text: %v", err)
	}
	return f.sendTelegramMessage(ctx, chatID, formatNotifyMessage(event))
}

func notifyImageFetchURL(event InteractionNotifyEvent) string {
	if imageURL := strings.TrimSpace(event.ImageFetchURL); imageURL != "" {
		return imageURL
	}
	return strings.TrimSpace(event.ImageURL)
}

func (f *Flowpan) sendTelegramPhoto(ctx context.Context, chatID string, imageURL string, caption string) error {
	cfg := f.Config()
	chatID = strings.TrimSpace(chatID)
	if chatID == "" || strings.TrimSpace(cfg.InteractionTelegramBotToken) == "" {
		return nil
	}
	caption = trimNotifyRunes(cleanNotifyUTF8(caption), 1000)
	client, err := f.telegramHTTPClient()
	if err != nil {
		return err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("chat_id", chatID)
	if caption != "" {
		_ = writer.WriteField("caption", caption)
	}
	image, err := fetchNotifyImage(ctx, imageURL)
	if err != nil {
		return err
	}
	if len(image) == 0 {
		return fmt.Errorf("image is empty")
	}
	part, err := writer.CreateFormFile("photo", "notify.jpg")
	if err != nil {
		return err
	}
	if _, err := part.Write(image); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	endpoint := telegramBotEndpoint(cfg.InteractionTelegramBotToken, "sendPhoto")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := client.Do(req)
	if err != nil {
		return telegramRequestError(err, cfg.InteractionTelegramBotToken)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func telegramMessageChunks(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	const limit = 3800
	runes := []rune(text)
	if len(runes) <= limit {
		return []string{text}
	}
	chunks := make([]string, 0, len(runes)/limit+1)
	for len(runes) > 0 {
		size := limit
		if len(runes) < size {
			size = len(runes)
		}
		cut := size
		for cut > 0 && cut < len(runes) && runes[cut-1] != '\n' {
			cut--
		}
		if cut < limit/2 {
			cut = size
		}
		chunk := strings.TrimSpace(string(runes[:cut]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		runes = runes[cut:]
	}
	return chunks
}

func cleanNotifyUTF8(text string) string {
	return strings.ToValidUTF8(text, "")
}

func fetchNotifyImage(ctx context.Context, imageURL string) ([]byte, error) {
	imageURL = strings.TrimSpace(imageURL)
	if imageURL == "" {
		return nil, fmt.Errorf("image URL is empty")
	}
	if data, err, ok := cachedNotifyImage(imageURL); ok {
		return data, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/svg+xml,image/*,*/*;q=0.8")
	req.Header.Set("User-Agent", "Flowpan/notify-image")
	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		cacheNotifyImageFailure(imageURL, err)
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		err := fmt.Errorf("image HTTP %d", resp.StatusCode)
		cacheNotifyImageFailure(imageURL, err)
		return nil, err
	}
	if contentType := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))); contentType != "" && !strings.HasPrefix(contentType, "image/") {
		err := fmt.Errorf("image content-type %s", contentType)
		cacheNotifyImageFailure(imageURL, err)
		return nil, err
	}
	const maxNotifyImageBytes = 10 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxNotifyImageBytes+1))
	if err != nil {
		cacheNotifyImageFailure(imageURL, err)
		return nil, err
	}
	if len(data) > maxNotifyImageBytes {
		err := fmt.Errorf("image too large")
		cacheNotifyImageFailure(imageURL, err)
		return nil, err
	}
	cacheNotifyImageSuccess(imageURL, data)
	return data, nil
}

func cachedNotifyImage(imageURL string) ([]byte, error, bool) {
	notifyImageCacheMu.Lock()
	defer notifyImageCacheMu.Unlock()
	entry, ok := notifyImageCache[imageURL]
	if !ok {
		return nil, nil, false
	}
	if time.Now().After(entry.expiresAt) {
		delete(notifyImageCache, imageURL)
		return nil, nil, false
	}
	if entry.errText != "" {
		return nil, errors.New(entry.errText), true
	}
	return append([]byte(nil), entry.data...), nil, true
}

func cacheNotifyImageFailure(imageURL string, err error) {
	if err == nil {
		return
	}
	notifyImageCacheMu.Lock()
	defer notifyImageCacheMu.Unlock()
	notifyImageCache[imageURL] = notifyImageCacheEntry{
		errText:   err.Error(),
		expiresAt: time.Now().Add(5 * time.Minute),
	}
}

func cacheNotifyImageSuccess(imageURL string, data []byte) {
	if len(data) == 0 {
		return
	}
	notifyImageCacheMu.Lock()
	defer notifyImageCacheMu.Unlock()
	notifyImageCache[imageURL] = notifyImageCacheEntry{
		data:      append([]byte(nil), data...),
		expiresAt: time.Now().Add(60 * time.Second),
	}
}

func (f *Flowpan) telegramHTTPClient() (*http.Client, error) {
	return f.telegramHTTPClientForTimeout(35 * time.Second)
}

func (f *Flowpan) telegramHTTPClientForTimeout(timeout time.Duration) (*http.Client, error) {
	cfg := f.Config()
	if timeout <= 0 {
		timeout = 35 * time.Second
	}
	proxy := strings.TrimSpace(cfg.HTTPProxy)
	key := proxy + "\x00" + timeout.String()
	telegramHTTPClientsMu.Lock()
	defer telegramHTTPClientsMu.Unlock()
	if client := telegramHTTPClients[key]; client != nil {
		return client, nil
	}
	client, _, err := newHTTPClientWithOptionalProxy(proxy, timeout)
	if err != nil {
		return nil, err
	}
	telegramHTTPClients[key] = client
	return client, nil
}

func telegramPollHTTPTimeout(pollSeconds int) time.Duration {
	timeout := time.Duration(pollSeconds)*time.Second + 30*time.Second
	if timeout < 35*time.Second {
		return 35 * time.Second
	}
	return timeout
}

func telegramBotEndpoint(token string, method string) string {
	return strings.TrimRight(strings.TrimSpace(telegramAPIBaseURL), "/") + "/bot" + strings.TrimSpace(token) + "/" + strings.TrimLeft(strings.TrimSpace(method), "/")
}

func telegramRequestError(err error, token string) error {
	if err == nil {
		return nil
	}
	return telegramTransportError{err: err, token: token}
}
