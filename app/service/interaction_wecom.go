package service

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (f *Flowpan) VerifyWeComURL(msgSignature string, timestamp string, nonce string, echostr string) (string, error) {
	plain, err := f.decryptWeComEcho(msgSignature, timestamp, nonce, echostr)
	if err != nil {
		return "", err
	}
	return plain, nil
}

func (f *Flowpan) ParseWeComCallback(msgSignature string, timestamp string, nonce string, body []byte) (InteractionInboundMessage, error) {
	var encrypted struct {
		XMLName xml.Name `xml:"xml"`
		Encrypt string   `xml:"Encrypt"`
	}
	if err := xml.Unmarshal(body, &encrypted); err != nil {
		return InteractionInboundMessage{}, err
	}
	plain, err := f.decryptWeComEcho(msgSignature, timestamp, nonce, encrypted.Encrypt)
	if err != nil {
		return InteractionInboundMessage{}, err
	}
	var message struct {
		XMLName  xml.Name `xml:"xml"`
		From     string   `xml:"FromUserName"`
		Content  string   `xml:"Content"`
		MsgType  string   `xml:"MsgType"`
		Event    string   `xml:"Event"`
		EventKey string   `xml:"EventKey"`
	}
	if err := xml.Unmarshal([]byte(plain), &message); err != nil {
		return InteractionInboundMessage{}, err
	}
	text := strings.TrimSpace(message.Content)
	if strings.EqualFold(strings.TrimSpace(message.MsgType), "event") && strings.EqualFold(strings.TrimSpace(message.Event), "click") {
		text = wecomMenuCommand(message.EventKey)
	}
	return InteractionInboundMessage{Channel: "wecom", Sender: message.From, Text: text}, nil
}

func wecomMenuCommand(eventKey string) string {
	switch strings.TrimSpace(eventKey) {
	case "flowpan_status":
		return "状态"
	case "flowpan_incremental":
		return "增量同步"
	case "flowpan_full_sync":
		return "全量同步"
	case "flowpan_recycle_clean":
		return interactionRecyclePreviewCommand
	default:
		return ""
	}
}

func (f *Flowpan) SyncWeComMenu(ctx context.Context) error {
	if err := f.validateWeComMenuConfig(true); err != nil {
		return err
	}
	token, err := f.wecomAccessToken(ctx)
	if err != nil {
		return err
	}
	cfg := f.Config()
	return updateWeComMenu(ctx, token, cfg.InteractionWeComAgentID, "menu/create", wecomMenuDefinition())
}

func (f *Flowpan) WeComMenuReady() bool {
	cfg := f.Config()
	return cfg.InteractionWeComEnabled &&
		strings.TrimSpace(cfg.InteractionWeComCorpID) != "" &&
		strings.TrimSpace(cfg.InteractionWeComAgentID) != "" &&
		strings.TrimSpace(cfg.InteractionWeComSecret) != "" &&
		strings.TrimSpace(cfg.InteractionWeComToken) != "" &&
		strings.TrimSpace(cfg.InteractionWeComEncodingAESKey) != "" &&
		strings.TrimSpace(cfg.InteractionCallbackBaseURL) != ""
}

func (f *Flowpan) DeleteWeComMenu(ctx context.Context) error {
	if err := f.validateWeComMenuConfig(false); err != nil {
		return err
	}
	token, err := f.wecomAccessToken(ctx)
	if err != nil {
		return err
	}
	return updateWeComMenu(ctx, token, f.Config().InteractionWeComAgentID, "menu/delete", nil)
}

func (f *Flowpan) validateWeComMenuConfig(requireCallback bool) error {
	cfg := f.Config()
	if strings.TrimSpace(cfg.InteractionWeComCorpID) == "" ||
		strings.TrimSpace(cfg.InteractionWeComAgentID) == "" ||
		strings.TrimSpace(cfg.InteractionWeComSecret) == "" {
		return errors.New("请先保存企业微信 CorpID、AgentID 和 Secret")
	}
	if requireCallback {
		if !f.WeComMenuReady() {
			return errors.New("请先启用企业微信并保存外网基础地址、Token 和 EncodingAESKey")
		}
	}
	return nil
}

func wecomMenuDefinition() map[string]any {
	return map[string]any{"button": []map[string]any{
		{"name": "运行", "sub_button": []map[string]string{
			{"type": "click", "name": "运行状态", "key": "flowpan_status"},
			{"type": "click", "name": "增量同步", "key": "flowpan_incremental"},
			{"type": "click", "name": "全量同步", "key": "flowpan_full_sync"},
		}},
		{"name": "工具", "sub_button": []map[string]string{
			{"type": "click", "name": "回收站清理", "key": "flowpan_recycle_clean"},
			{"type": "click", "name": "115 签到", "key": "flowpan_115_checkin"},
		}},
	}}
}

func updateWeComMenu(ctx context.Context, token string, agentID string, endpoint string, payload any) error {
	endpoint = strings.TrimSpace(endpoint)
	agentID = strings.TrimSpace(agentID)
	if strings.TrimSpace(token) == "" || agentID == "" || endpoint == "" {
		return errors.New("企业微信菜单参数为空")
	}
	var body io.Reader
	if payload != nil {
		body = strings.NewReader(jsonCompact(payload))
	}
	values := url.Values{}
	values.Set("access_token", token)
	values.Set("agentid", agentID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://qyapi.weixin.qq.com/cgi-bin/"+endpoint+"?"+values.Encode(), body)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return doWeComRequestChecked(req)
}

func doWeComRequestChecked(req *http.Request) error {
	resp, err := doWeComRequest(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return err
	}
	if result.ErrCode != 0 {
		return fmt.Errorf("%d %s", result.ErrCode, result.ErrMsg)
	}
	return nil
}

func doWeComRequest(req *http.Request) (*http.Response, error) {
	resp, err := interactionHTTP.Do(req)
	if err != nil {
		return nil, sanitizeWeComHTTPError(err)
	}
	return resp, nil
}

func sanitizeWeComHTTPError(err error) error {
	if err == nil {
		return nil
	}
	var urlErr *url.Error
	if !errors.As(err, &urlErr) || urlErr == nil {
		return err
	}
	clone := *urlErr
	clone.URL = redactWeComErrorURL(clone.URL)
	return &clone
}

func redactWeComErrorURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		if index := strings.Index(raw, "?"); index >= 0 {
			return raw[:index] + "?redacted=***"
		}
		return raw
	}
	values := parsed.Query()
	if len(values) == 0 {
		return parsed.String()
	}
	for key := range values {
		values[key] = []string{"***"}
	}
	parsed.RawQuery = values.Encode()
	return parsed.String()
}

func (f *Flowpan) decryptWeComEcho(msgSignature string, timestamp string, nonce string, encrypted string) (string, error) {
	cfg := f.Config()
	token := strings.TrimSpace(cfg.InteractionWeComToken)
	aesKey := strings.TrimSpace(cfg.InteractionWeComEncodingAESKey)
	corpID := strings.TrimSpace(cfg.InteractionWeComCorpID)
	if token == "" || aesKey == "" {
		return "", errors.New("企业微信 Token 或 EncodingAESKey 未配置")
	}
	if !wecomSignatureOK(token, timestamp, nonce, encrypted, msgSignature) {
		return "", errors.New("企业微信签名校验失败")
	}
	key, err := base64.StdEncoding.DecodeString(aesKey + "=")
	if err != nil || len(key) != 32 {
		return "", errors.New("企业微信 EncodingAESKey 无效")
	}
	cipherText, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	if len(cipherText)%block.BlockSize() != 0 || len(cipherText) < block.BlockSize() {
		return "", errors.New("企业微信密文长度无效")
	}
	mode := cipher.NewCBCDecrypter(block, key[:block.BlockSize()])
	plain := make([]byte, len(cipherText))
	mode.CryptBlocks(plain, cipherText)
	plain, err = pkcs7Unpad(plain, wecomPKCS7BlockSize)
	if err != nil {
		return "", err
	}
	if len(plain) < 20 {
		return "", errors.New("企业微信明文长度无效")
	}
	msgLen := int(binary.BigEndian.Uint32(plain[16:20]))
	if len(plain) < 20+msgLen {
		return "", errors.New("企业微信消息长度无效")
	}
	msg := string(plain[20 : 20+msgLen])
	fromCorp := string(plain[20+msgLen:])
	if corpID != "" && fromCorp != corpID {
		return "", errors.New("企业微信 CorpID 不匹配")
	}
	return msg, nil
}

func wecomSignatureOK(token string, timestamp string, nonce string, encrypted string, want string) bool {
	parts := []string{token, timestamp, nonce, encrypted}
	sort.Strings(parts)
	sum := sha1.Sum([]byte(strings.Join(parts, "")))
	got := hex.EncodeToString(sum[:])
	return strings.EqualFold(got, strings.TrimSpace(want))
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, errors.New("PKCS7 数据长度无效")
	}
	padding := int(data[len(data)-1])
	if padding == 0 || padding > blockSize || padding > len(data) {
		return nil, errors.New("PKCS7 填充无效")
	}
	for _, value := range data[len(data)-padding:] {
		if int(value) != padding {
			return nil, errors.New("PKCS7 填充不一致")
		}
	}
	return data[:len(data)-padding], nil
}

func (f *Flowpan) sendWeComNotify(ctx context.Context, event InteractionNotifyEvent) error {
	cfg := f.Config()
	return f.sendWeComNotifyTo(ctx, cfg.InteractionWeComNotifyTo, event)
}

func (f *Flowpan) sendWeComNotifyTo(ctx context.Context, toUser string, event InteractionNotifyEvent) error {
	if strings.TrimSpace(event.ImageURL) != "" {
		if event.ImageMode == "raw" {
			textErr := f.sendWeComMessageTo(ctx, toUser, formatNotifyMessage(event))
			if err := f.sendWeComRawImageTo(ctx, toUser, event); err == nil {
				if textErr != nil {
					f.log("[notify][wecom] raw image text failed: %v", textErr)
				}
				return nil
			} else {
				f.log("[notify][wecom] raw image failed, fallback text url: %v", err)
				message := formatNotifyMessage(event) + "\n图片：" + strings.TrimSpace(event.ImageURL)
				if textErr != nil {
					return err
				}
				return f.sendWeComMessageTo(ctx, toUser, message)
			}
		}
		// Keep MoviePilot-compatible news cards while storing the thumbnail in
		// WeCom, so clients outside the LAN never need the internal image URL.
		if err := f.sendWeComHostedNewsTo(ctx, toUser, event); err == nil {
			return nil
		} else {
			f.log("[notify][wecom] hosted news failed, fallback mpnews: %v", err)
		}
		if err := f.sendWeComMPNewsTo(ctx, toUser, event); err == nil {
			return nil
		} else {
			f.log("[notify][wecom] mpnews failed, fallback text: %v", err)
		}
	}
	return f.sendWeComMessageTo(ctx, toUser, formatNotifyMessage(event))
}

func (f *Flowpan) sendWeComRawImageTo(ctx context.Context, toUser string, event InteractionNotifyEvent) error {
	cfg := f.Config()
	if strings.TrimSpace(cfg.InteractionWeComCorpID) == "" ||
		strings.TrimSpace(cfg.InteractionWeComSecret) == "" ||
		strings.TrimSpace(cfg.InteractionWeComAgentID) == "" ||
		strings.TrimSpace(toUser) == "" ||
		strings.TrimSpace(event.ImageURL) == "" {
		return nil
	}
	token, err := f.wecomAccessToken(ctx)
	if err != nil {
		return err
	}
	image, err := fetchNotifyImage(ctx, notifyImageFetchURL(event))
	if err != nil {
		return err
	}
	mediaID, err := uploadWeComRawImage(ctx, token, image)
	if err != nil {
		return err
	}
	agentID, _ := strconv.Atoi(strings.TrimSpace(cfg.InteractionWeComAgentID))
	payload := map[string]any{
		"touser":  strings.TrimSpace(toUser),
		"msgtype": "image",
		"agentid": agentID,
		"image": map[string]string{
			"media_id": mediaID,
		},
		"safe": 0,
	}
	body := strings.NewReader(jsonCompact(payload))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://qyapi.weixin.qq.com/cgi-bin/message/send?access_token="+url.QueryEscape(token), body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return doWeComRequestChecked(req)
}

func (f *Flowpan) sendWeComMessageTo(ctx context.Context, toUser string, text string) error {
	cfg := f.Config()
	if strings.TrimSpace(cfg.InteractionWeComCorpID) == "" ||
		strings.TrimSpace(cfg.InteractionWeComSecret) == "" ||
		strings.TrimSpace(cfg.InteractionWeComAgentID) == "" ||
		strings.TrimSpace(toUser) == "" {
		return nil
	}
	token, err := f.wecomAccessToken(ctx)
	if err != nil {
		return err
	}
	agentID, _ := strconv.Atoi(strings.TrimSpace(cfg.InteractionWeComAgentID))
	payload := map[string]any{
		"touser":  strings.TrimSpace(toUser),
		"msgtype": "text",
		"agentid": agentID,
		"text": map[string]string{
			"content": text,
		},
		"safe": 0,
	}
	body := strings.NewReader(jsonCompact(payload))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://qyapi.weixin.qq.com/cgi-bin/message/send?access_token="+url.QueryEscape(token), body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return doWeComRequestChecked(req)
}

func (f *Flowpan) sendWeComNewsTo(ctx context.Context, toUser string, event InteractionNotifyEvent) error {
	cfg := f.Config()
	if strings.TrimSpace(cfg.InteractionWeComCorpID) == "" ||
		strings.TrimSpace(cfg.InteractionWeComSecret) == "" ||
		strings.TrimSpace(cfg.InteractionWeComAgentID) == "" ||
		strings.TrimSpace(toUser) == "" {
		return nil
	}
	token, err := f.wecomAccessToken(ctx)
	if err != nil {
		return err
	}
	agentID, _ := strconv.Atoi(strings.TrimSpace(cfg.InteractionWeComAgentID))
	payload := map[string]any{
		"touser":  strings.TrimSpace(toUser),
		"msgtype": "news",
		"agentid": agentID,
		"news": map[string]any{
			"articles": []map[string]string{
				{
					"title":       formatWeComNewsTitle(event),
					"description": formatWeComNewsDescription(event),
					"url":         firstNonEmpty(strings.TrimSpace(event.LinkURL), strings.TrimSpace(event.ImageURL)),
					"picurl":      strings.TrimSpace(event.ImageURL),
				},
			},
		},
	}
	body := strings.NewReader(jsonCompact(payload))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://qyapi.weixin.qq.com/cgi-bin/message/send?access_token="+url.QueryEscape(token), body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return doWeComRequestChecked(req)
}

func (f *Flowpan) sendWeComHostedNewsTo(ctx context.Context, toUser string, event InteractionNotifyEvent) error {
	cfg := f.Config()
	if strings.TrimSpace(cfg.InteractionWeComCorpID) == "" ||
		strings.TrimSpace(cfg.InteractionWeComSecret) == "" ||
		strings.TrimSpace(cfg.InteractionWeComAgentID) == "" ||
		strings.TrimSpace(toUser) == "" ||
		strings.TrimSpace(event.ImageURL) == "" {
		return nil
	}
	token, err := f.wecomAccessToken(ctx)
	if err != nil {
		return err
	}
	imageURL := notifyImageFetchURL(event)
	cacheKey := strings.TrimSpace(cfg.InteractionWeComCorpID) + "\x00" + imageURL
	hostedImageURL, ok := cachedWeComNewsImage(cacheKey)
	if !ok {
		image, err := fetchNotifyImage(ctx, imageURL)
		if err != nil {
			return err
		}
		hostedImageURL, err = uploadWeComNewsImage(ctx, token, image)
		if err != nil {
			return err
		}
		cacheWeComNewsImage(cacheKey, hostedImageURL)
	}
	agentID, _ := strconv.Atoi(strings.TrimSpace(cfg.InteractionWeComAgentID))
	sourceURL := strings.TrimSpace(event.LinkURL)
	if sourceURL == imageURL {
		sourceURL = ""
	}
	payload := map[string]any{
		"touser":  strings.TrimSpace(toUser),
		"msgtype": "news",
		"agentid": agentID,
		"news": map[string]any{
			"articles": []map[string]string{
				{
					"title":       formatWeComNewsTitle(event),
					"description": formatWeComNewsDescription(event),
					"url":         firstNonEmpty(sourceURL, hostedImageURL),
					"picurl":      hostedImageURL,
				},
			},
		},
	}
	body := strings.NewReader(jsonCompact(payload))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://qyapi.weixin.qq.com/cgi-bin/message/send?access_token="+url.QueryEscape(token), body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return doWeComRequestChecked(req)
}

func (f *Flowpan) sendWeComMPNewsTo(ctx context.Context, toUser string, event InteractionNotifyEvent) error {
	cfg := f.Config()
	if strings.TrimSpace(cfg.InteractionWeComCorpID) == "" ||
		strings.TrimSpace(cfg.InteractionWeComSecret) == "" ||
		strings.TrimSpace(cfg.InteractionWeComAgentID) == "" ||
		strings.TrimSpace(toUser) == "" ||
		strings.TrimSpace(event.ImageURL) == "" {
		return nil
	}
	token, err := f.wecomAccessToken(ctx)
	if err != nil {
		return err
	}
	image, err := fetchNotifyImage(ctx, notifyImageFetchURL(event))
	if err != nil {
		return err
	}
	thumbMediaID, err := uploadWeComImage(ctx, token, image)
	if err != nil {
		return err
	}
	agentID, _ := strconv.Atoi(strings.TrimSpace(cfg.InteractionWeComAgentID))
	sourceURL := strings.TrimSpace(event.LinkURL)
	if sourceURL == strings.TrimSpace(event.ImageURL) {
		sourceURL = ""
	}
	payload := map[string]any{
		"touser":  strings.TrimSpace(toUser),
		"msgtype": "mpnews",
		"agentid": agentID,
		"mpnews": map[string]any{
			"articles": []map[string]string{
				{
					"title":              formatWeComNewsTitle(event),
					"thumb_media_id":     thumbMediaID,
					"author":             "Flowpan",
					"content_source_url": sourceURL,
					"content":            formatWeComMPNewsContent(event),
					"digest":             formatWeComNewsDescription(event),
				},
			},
		},
		"safe": 0,
	}
	body := strings.NewReader(jsonCompact(payload))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://qyapi.weixin.qq.com/cgi-bin/message/send?access_token="+url.QueryEscape(token), body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return doWeComRequestChecked(req)
}

func uploadWeComImage(ctx context.Context, token string, image []byte) (string, error) {
	if strings.TrimSpace(token) == "" || len(image) == 0 {
		return "", errors.New("企业微信图片上传参数为空")
	}
	body, contentType, err := newWeComImageMultipart(image)
	if err != nil {
		return "", err
	}
	endpoint := "https://qyapi.weixin.qq.com/cgi-bin/media/upload?access_token=" + url.QueryEscape(token) + "&type=image"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := doWeComRequest(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
		MediaID string `json:"media_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}
	if result.ErrCode != 0 || strings.TrimSpace(result.MediaID) == "" {
		return "", fmt.Errorf("%d %s", result.ErrCode, result.ErrMsg)
	}
	return strings.TrimSpace(result.MediaID), nil
}

func uploadWeComRawImage(ctx context.Context, token string, image []byte) (string, error) {
	if strings.TrimSpace(token) == "" || len(image) == 0 {
		return "", errors.New("企业微信图片上传参数为空")
	}
	body, contentType, err := newWeComRawImageMultipart(image)
	if err != nil {
		return "", err
	}
	endpoint := "https://qyapi.weixin.qq.com/cgi-bin/media/upload?access_token=" + url.QueryEscape(token) + "&type=image"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := doWeComRequest(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
		MediaID string `json:"media_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}
	if result.ErrCode != 0 || strings.TrimSpace(result.MediaID) == "" {
		return "", fmt.Errorf("%d %s", result.ErrCode, result.ErrMsg)
	}
	return strings.TrimSpace(result.MediaID), nil
}

func uploadWeComNewsImage(ctx context.Context, token string, image []byte) (string, error) {
	if strings.TrimSpace(token) == "" || len(image) == 0 {
		return "", errors.New("企业微信图文图片上传参数为空")
	}
	body, contentType, err := newWeComImageMultipart(image)
	if err != nil {
		return "", err
	}
	endpoint := "https://qyapi.weixin.qq.com/cgi-bin/media/uploadimg?access_token=" + url.QueryEscape(token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := doWeComRequest(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
		URL     string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}
	if result.ErrCode != 0 || strings.TrimSpace(result.URL) == "" {
		return "", fmt.Errorf("%d %s", result.ErrCode, result.ErrMsg)
	}
	return strings.TrimSpace(result.URL), nil
}

func cachedWeComNewsImage(key string) (string, bool) {
	now := time.Now()
	wecomNewsImageCacheMu.Lock()
	defer wecomNewsImageCacheMu.Unlock()
	for cachedKey, cached := range wecomNewsImageCache {
		if cached.URL == "" || now.After(cached.ExpiresAt) {
			delete(wecomNewsImageCache, cachedKey)
		}
	}
	cached, ok := wecomNewsImageCache[key]
	if !ok || cached.URL == "" || now.After(cached.ExpiresAt) {
		delete(wecomNewsImageCache, key)
		return "", false
	}
	return cached.URL, true
}

func cacheWeComNewsImage(key string, imageURL string) {
	key = strings.TrimSpace(key)
	imageURL = strings.TrimSpace(imageURL)
	if key == "" || imageURL == "" {
		return
	}
	now := time.Now()
	wecomNewsImageCacheMu.Lock()
	defer wecomNewsImageCacheMu.Unlock()
	for cachedKey, cached := range wecomNewsImageCache {
		if cached.URL == "" || now.After(cached.ExpiresAt) {
			delete(wecomNewsImageCache, cachedKey)
		}
	}
	for len(wecomNewsImageCache) >= wecomNewsImageMaxCache {
		for cachedKey := range wecomNewsImageCache {
			delete(wecomNewsImageCache, cachedKey)
			break
		}
	}
	wecomNewsImageCache[key] = wecomNewsImageCacheEntry{
		URL:       imageURL,
		ExpiresAt: now.Add(wecomNewsImageCacheTTL),
	}
}

func newWeComImageMultipart(image []byte) (*bytes.Buffer, string, error) {
	image = normalizeWeComUploadImage(image)
	return newWeComImageMultipartBody(image)
}

func newWeComRawImageMultipart(image []byte) (*bytes.Buffer, string, error) {
	return newWeComImageMultipartBody(image)
}

func newWeComImageMultipartBody(image []byte) (*bytes.Buffer, string, error) {
	if len(image) > 2*1024*1024 {
		return nil, "", fmt.Errorf("企业微信图片超过 2MB: %d bytes", len(image))
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	fileName, contentType := notifyImageUploadMeta(image)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="media"; filename="`+fileName+`"; filelength=`+strconv.Itoa(len(image)))
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(image); err != nil {
		return nil, "", err
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return &body, writer.FormDataContentType(), nil
}

func normalizeWeComUploadImage(data []byte) []byte {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	img = wecomCoverImage(img)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 88}); err != nil || out.Len() == 0 {
		return data
	}
	return out.Bytes()
}

func wecomCoverImage(src image.Image) image.Image {
	bounds := src.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()
	if sw <= 0 || sh <= 0 {
		return src
	}
	const dw, dh = 1068, 455
	scale := math.Max(float64(dw)/float64(sw), float64(dh)/float64(sh))
	srcW := float64(dw) / scale
	srcH := float64(dh) / scale
	srcX0 := float64(bounds.Min.X) + (float64(sw)-srcW)/2
	srcY0 := float64(bounds.Min.Y) + (float64(sh)-srcH)/2
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := int(srcY0 + (float64(y)+0.5)/scale)
		if sy < bounds.Min.Y {
			sy = bounds.Min.Y
		}
		if sy >= bounds.Max.Y {
			sy = bounds.Max.Y - 1
		}
		for x := 0; x < dw; x++ {
			sx := int(srcX0 + (float64(x)+0.5)/scale)
			if sx < bounds.Min.X {
				sx = bounds.Min.X
			}
			if sx >= bounds.Max.X {
				sx = bounds.Max.X - 1
			}
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

func notifyImageUploadMeta(image []byte) (string, string) {
	switch http.DetectContentType(image) {
	case "image/png":
		return "notify.png", "image/png"
	case "image/gif":
		return "notify.gif", "image/gif"
	case "image/jpeg":
		return "notify.jpg", "image/jpeg"
	default:
		return "notify.jpg", "image/jpeg"
	}
}

func formatWeComNewsTitle(event InteractionNotifyEvent) string {
	return trimNotifyUTF8Bytes(formatNotifyTitle(event), 128)
}

func formatWeComNewsDescription(event InteractionNotifyEvent) string {
	return trimNotifyUTF8Bytes(formatNotifyDescription(event), 512)
}

func trimNotifyUTF8Bytes(text string, limit int) string {
	text = cleanNotifyUTF8(text)
	if limit <= 0 || len([]byte(text)) <= limit {
		return text
	}
	suffix := "..."
	target := limit - len([]byte(suffix))
	if target <= 0 {
		return string([]byte(text)[:limit])
	}
	var builder strings.Builder
	for _, r := range text {
		if builder.Len()+len(string(r)) > target {
			break
		}
		builder.WriteRune(r)
	}
	return strings.TrimSpace(builder.String()) + suffix
}

func formatWeComMPNewsContent(event InteractionNotifyEvent) string {
	lines := normalizeNotifyLines(event.Message)
	if len(lines) == 0 {
		lines = []string{formatNotifyTitle(event)}
	}
	var builder strings.Builder
	builder.WriteString("<p>")
	builder.WriteString(html.EscapeString(formatNotifyTitle(event)))
	builder.WriteString("</p>")
	for _, line := range lines {
		builder.WriteString("<p>")
		builder.WriteString(html.EscapeString(line))
		builder.WriteString("</p>")
	}
	return builder.String()
}

func (f *Flowpan) wecomAccessToken(ctx context.Context) (string, error) {
	cfg := f.Config()
	corpID := strings.TrimSpace(cfg.InteractionWeComCorpID)
	secret := strings.TrimSpace(cfg.InteractionWeComSecret)
	cacheKey := corpID + "\x00" + secret
	now := time.Now()
	wecomTokenCacheMu.Lock()
	if cached := wecomTokenCache[cacheKey]; cached.Token != "" && now.Before(cached.ExpiresAt) {
		wecomTokenCacheMu.Unlock()
		return cached.Token, nil
	}
	wecomTokenCacheMu.Unlock()

	values := url.Values{}
	values.Set("corpid", corpID)
	values.Set("corpsecret", secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://qyapi.weixin.qq.com/cgi-bin/gettoken?"+values.Encode(), nil)
	if err != nil {
		return "", err
	}
	resp, err := doWeComRequest(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		ErrCode     int    `json:"errcode"`
		ErrMsg      string `json:"errmsg"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}
	if result.ErrCode != 0 || result.AccessToken == "" {
		return "", fmt.Errorf("%d %s", result.ErrCode, result.ErrMsg)
	}
	expiresIn := result.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 7200
	}
	expiresAt := time.Now().Add(time.Duration(expiresIn)*time.Second - 5*time.Minute)
	if expiresAt.Before(time.Now().Add(time.Minute)) {
		expiresAt = time.Now().Add(time.Minute)
	}
	wecomTokenCacheMu.Lock()
	wecomTokenCache[cacheKey] = wecomTokenCacheEntry{Token: result.AccessToken, ExpiresAt: expiresAt}
	wecomTokenCacheMu.Unlock()
	return result.AccessToken, nil
}

func (f *Flowpan) wecomUserDeptIDs(ctx context.Context, userID string) []string {
	cfg := f.Config()
	userID = strings.TrimSpace(userID)
	if userID == "" ||
		strings.TrimSpace(cfg.InteractionWeComCorpID) == "" ||
		strings.TrimSpace(cfg.InteractionWeComSecret) == "" {
		return nil
	}
	token, err := f.wecomAccessToken(ctx)
	if err != nil {
		f.log("[interaction][wecom] department lookup failed user=%s err=%v", userID, err)
		return nil
	}
	values := url.Values{}
	values.Set("access_token", token)
	values.Set("userid", userID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://qyapi.weixin.qq.com/cgi-bin/user/get?"+values.Encode(), nil)
	if err != nil {
		return nil
	}
	resp, err := doWeComRequest(req)
	if err != nil {
		f.log("[interaction][wecom] department lookup failed user=%s err=%v", userID, err)
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		ErrCode    int     `json:"errcode"`
		ErrMsg     string  `json:"errmsg"`
		Department []int64 `json:"department"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		f.log("[interaction][wecom] department lookup failed user=%s err=%v", userID, err)
		return nil
	}
	if result.ErrCode != 0 {
		f.log("[interaction][wecom] department lookup failed user=%s err=%d %s", userID, result.ErrCode, result.ErrMsg)
		return nil
	}
	var depts []string
	for _, dept := range result.Department {
		depts = append(depts, strconv.FormatInt(dept, 10))
	}
	return depts
}
