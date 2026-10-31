package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"flowpan/app/core"
)

const re0Broker = "https://authx.771885.xyz/api/hdhive"
const re0Authorize = "https://re0.me/openapi/authorize"

type RE0Config struct {
	Enabled      bool   `json:"enabled"`
	Scheduled    bool   `json:"scheduled"`
	Cron         string `json:"cron"`
	Method       string `json:"method"`
	Authorized   bool   `json:"authorized"`
	AccessToken  string `json:"access_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	RedirectURI  string `json:"redirect_uri,omitempty"`
	State        string `json:"state,omitempty"`
	StateExpires int64  `json:"state_expires,omitempty"`
}

func (f *Flowpan) re0Config() RE0Config {
	var c RE0Config
	_ = json.Unmarshal([]byte(f.Config().PluginRE0Config), &c)
	if c.Cron == "" {
		c.Cron = "0 0 8 * * *"
	}
	if c.Method == "" {
		c.Method = "daily"
	}
	c.Authorized = c.AccessToken != ""
	return c
}

func (f *Flowpan) RE0Config() RE0Config {
	c := f.re0Config()
	c.AccessToken, c.RefreshToken, c.State, c.RedirectURI = "", "", "", ""
	c.StateExpires = 0
	return c
}

func (f *Flowpan) saveRE0(c RE0Config) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return f.updateConfig(func(cfg *core.Config) { cfg.PluginRE0Config = string(b) })
}

func (f *Flowpan) SaveRE0Config(input RE0Config) (RE0Config, error) {
	f.re0Mu.Lock()
	defer f.re0Mu.Unlock()
	if input.Method != "daily" && input.Method != "bet" {
		return RE0Config{}, fmt.Errorf("签到模式必须为 daily 或 bet")
	}
	if err := ValidateScheduleCron(input.Cron); err != nil {
		return RE0Config{}, err
	}
	c := f.re0Config()
	c.Enabled, c.Scheduled, c.Cron, c.Method = input.Enabled, input.Scheduled, input.Cron, input.Method
	if err := f.saveRE0(c); err != nil {
		return RE0Config{}, err
	}
	return f.RE0Config(), nil
}

func (f *Flowpan) RE0AuthorizeURL(redirect string) (string, error) {
	f.re0Mu.Lock()
	defer f.re0Mu.Unlock()
	u, err := url.Parse(redirect)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return "", fmt.Errorf("授权回调地址必须是 HTTP/HTTPS 地址")
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	c := f.re0Config()
	c.State, c.RedirectURI, c.StateExpires = hex.EncodeToString(b), redirect, time.Now().Add(10*time.Minute).Unix()
	if err := f.saveRE0(c); err != nil {
		return "", err
	}
	q := url.Values{"client_id": {"app_6e3ea0f056ec3ef20b9ccdf1"}, "redirect_uri": {redirect}, "scope": {"meta query unlock write vip"}, "state": {c.State}, "response_mode": {"redirect"}}
	return re0Authorize + "?" + q.Encode(), nil
}

func (f *Flowpan) RE0Exchange(ctx context.Context, code, state string) error {
	f.re0Mu.Lock()
	defer f.re0Mu.Unlock()
	c := f.re0Config()
	if strings.TrimSpace(code) == "" || c.State == "" || time.Now().Unix() > c.StateExpires || subtle.ConstantTimeCompare([]byte(state), []byte(c.State)) != 1 {
		return fmt.Errorf("授权回调无效或已过期，请重新授权")
	}
	d, _, err := f.re0Post(ctx, "/oauth/token", map[string]any{"code": code, "redirect_uri": c.RedirectURI})
	if err != nil {
		return err
	}
	c.RefreshToken = ""
	if err := re0Tokens(&c, d); err != nil {
		return err
	}
	c.State, c.RedirectURI, c.StateExpires = "", "", 0
	return f.saveRE0(c)
}

func re0Tokens(c *RE0Config, d json.RawMessage) error {
	var t struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(d, &t); err != nil {
		return err
	}
	if t.AccessToken == "" {
		return fmt.Errorf("RE0 授权响应缺少 access_token")
	}
	c.AccessToken = t.AccessToken
	if t.RefreshToken != "" {
		c.RefreshToken = t.RefreshToken
	}
	return nil
}

func (f *Flowpan) re0Post(ctx context.Context, path string, payload map[string]any) (json.RawMessage, string, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	resp, raw, err := f.re0Request(ctx, path, b)
	if err != nil {
		return nil, "", err
	}
	var envelope struct {
		Success *bool           `json:"success"`
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return nil, "", fmt.Errorf("RE0 %s 返回非 JSON：HTTP %d", path, resp.StatusCode)
	}
	code := strings.Trim(string(envelope.Code), "\"")
	if resp.StatusCode >= 400 || (envelope.Success != nil && !*envelope.Success) || code == "OPENAPI_REFRESH_REQUIRED" {
		// Do not include upstream text: it may echo access tokens or authorization codes.
		return nil, code, fmt.Errorf("RE0 %s 失败：HTTP %d code=%s", path, resp.StatusCode, code)
	}
	if len(envelope.Data) == 0 {
		return raw, "", nil
	}
	return envelope.Data, "", nil
}

func (f *Flowpan) RE0Action(ctx context.Context, action, mediaType, tmdbID, slug string) (json.RawMessage, error) {
	f.re0Mu.Lock()
	defer f.re0Mu.Unlock()
	c := f.re0Config()
	if c.AccessToken == "" {
		return nil, fmt.Errorf("请先授权 RE0 账号")
	}
	if action != "me" && !c.Enabled {
		return nil, fmt.Errorf("请先启用 RE0 插件")
	}
	payload := map[string]any{"access_token": c.AccessToken}
	path := ""
	switch action {
	case "me":
		path = "/me"
	case "checkin":
		path = "/checkin"
		payload["is_gambler"] = c.Method == "bet"
	case "resources":
		id, err := strconv.ParseInt(strings.TrimSpace(tmdbID), 10, 64)
		if (mediaType != "movie" && mediaType != "tv") || err != nil || id <= 0 {
			return nil, fmt.Errorf("请选择电影/剧集并填写 TMDB ID")
		}
		path = "/resources"
		payload["resource_type"], payload["tmdb_id"] = mediaType, tmdbID
	case "unlock":
		if strings.TrimSpace(slug) == "" {
			return nil, fmt.Errorf("资源 slug 不能为空")
		}
		path = "/resources/unlock"
		payload["slug"] = slug
	default:
		return nil, fmt.Errorf("未知 RE0 操作")
	}
	d, code, err := f.re0Post(ctx, path, payload)
	if code == "OPENAPI_REFRESH_REQUIRED" && c.RefreshToken != "" {
		var tokens json.RawMessage
		tokens, _, err = f.re0Post(ctx, "/oauth/refresh", map[string]any{"refresh_token": c.RefreshToken})
		if err == nil {
			err = re0Tokens(&c, tokens)
		}
		if err == nil {
			err = f.saveRE0(c)
		}
		if err == nil {
			payload["access_token"] = c.AccessToken
			d, _, err = f.re0Post(ctx, path, payload)
		}
	}
	f.log("[plugin][re0] action=%s success=%t", action, err == nil)
	return d, err
}
