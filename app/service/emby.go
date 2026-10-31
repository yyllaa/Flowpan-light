package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"flowpan/app/core"
)

type EmbyConfigPayload struct {
	Enabled            bool                        `json:"enabled"`
	TargetURL          string                      `json:"target_url"`
	APIKey             string                      `json:"api_key"`
	PlaybackMode       string                      `json:"playback_mode"`
	UserPlaybackRules  []core.EmbyUserPlaybackRule `json:"user_playback_rules"`
	BypassLavfProbe    bool                        `json:"bypass_lavf_probe"`
	Port               int                         `json:"port"`
	NotifyToken        string                      `json:"notify_token"`
	NotifyURL          string                      `json:"notify_url,omitempty"`
	RecentWatchedLimit int                         `json:"recent_watched_limit"`
	RecentlyAddedLimit int                         `json:"recently_added_limit"`
}

type EmbyUser struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled,omitempty"`
}

func (f *Flowpan) EmbyConfig(baseURL ...string) EmbyConfigPayload {
	cfg := f.Config()
	notifyURL := ""
	if len(baseURL) > 0 {
		notifyURL = strings.TrimRight(strings.TrimSpace(baseURL[0]), "/")
		if notifyURL != "" {
			notifyURL += "/api/emby/notify"
			if token := strings.TrimSpace(cfg.EmbyNotifyToken); token != "" {
				notifyURL += "?token=" + url.QueryEscape(token)
			}
		}
	}
	return EmbyConfigPayload{
		Enabled:            cfg.EmbyEnabled,
		TargetURL:          cfg.EmbyTargetURL,
		APIKey:             cfg.EmbyAPIKey,
		PlaybackMode:       cfg.EmbyPlaybackMode,
		UserPlaybackRules:  core.NormalizeEmbyUserPlaybackRules(cfg.EmbyUserPlaybackRules),
		BypassLavfProbe:    cfg.EmbyBypassLavfProbe,
		Port:               cfg.EmbyPort,
		NotifyToken:        cfg.EmbyNotifyToken,
		NotifyURL:          notifyURL,
		RecentWatchedLimit: core.NormalizeEmbyDashboardItemLimit(cfg.EmbyDashboardRecentWatchedLimit),
		RecentlyAddedLimit: core.NormalizeEmbyDashboardItemLimit(cfg.EmbyDashboardRecentlyAddedLimit),
	}
}

func (f *Flowpan) SaveEmbyConfig(payload EmbyConfigPayload) error {
	targetURL := strings.TrimSpace(payload.TargetURL)
	apiKey := strings.TrimSpace(payload.APIKey)
	notifyToken := strings.TrimSpace(payload.NotifyToken)
	playbackMode := core.EmbyModeRedirect
	switch strings.ToLower(strings.TrimSpace(payload.PlaybackMode)) {
	case core.EmbyModeProxy:
		playbackMode = core.EmbyModeProxy
	}
	port := core.EmbyProxyPort
	if payload.Port > 0 {
		port = payload.Port
	}
	return f.updateConfig(func(cfg *core.Config) {
		cfg.EmbyEnabled = payload.Enabled
		if targetURL != "" {
			cfg.EmbyTargetURL = targetURL
		} else {
			cfg.EmbyTargetURL = strings.TrimSpace(cfg.EmbyTargetURL)
		}
		if apiKey != "" {
			cfg.EmbyAPIKey = apiKey
		} else {
			cfg.EmbyAPIKey = strings.TrimSpace(cfg.EmbyAPIKey)
		}
		if notifyToken != "" {
			cfg.EmbyNotifyToken = notifyToken
		} else {
			cfg.EmbyNotifyToken = strings.TrimSpace(cfg.EmbyNotifyToken)
		}
		cfg.EmbyPlaybackMode = playbackMode
		cfg.EmbyUserPlaybackRules = core.NormalizeEmbyUserPlaybackRules(payload.UserPlaybackRules)
		cfg.EmbyBypassLavfProbe = payload.BypassLavfProbe
		cfg.EmbyPort = port
		cfg.EmbyDashboardRecentWatchedLimit = core.NormalizeEmbyDashboardItemLimit(payload.RecentWatchedLimit)
		cfg.EmbyDashboardRecentlyAddedLimit = core.NormalizeEmbyDashboardItemLimit(payload.RecentlyAddedLimit)
	})
}

func (f *Flowpan) ListEmbyUsers(ctx context.Context) ([]EmbyUser, error) {
	cfg := f.Config()
	base := strings.TrimRight(strings.TrimSpace(cfg.EmbyTargetURL), "/")
	apiKey := strings.TrimSpace(cfg.EmbyAPIKey)
	if base == "" || apiKey == "" {
		return nil, fmt.Errorf("请先在 Emby配置 填写 Emby 地址和 API Key")
	}
	client, _, err := newHTTPClientWithOptionalProxy(cfg.HTTPProxy, 15*time.Second)
	if err != nil {
		client = newHTTPClientWithoutProxy(15 * time.Second)
	}
	values := url.Values{}
	values.Set("api_key", apiKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/Users?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Emby-Token", apiKey)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Emby HTTP %d", resp.StatusCode)
	}
	var raw []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	users := make([]EmbyUser, 0, len(raw))
	for _, item := range raw {
		id := strings.TrimSpace(stringFromAny(item["Id"]))
		if id == "" {
			id = strings.TrimSpace(stringFromAny(item["ID"]))
		}
		if id == "" {
			continue
		}
		disabled := false
		if policy, ok := item["Policy"].(map[string]any); ok {
			disabled, _ = policy["IsDisabled"].(bool)
		}
		users = append(users, EmbyUser{
			ID:       id,
			Name:     strings.TrimSpace(firstNonEmpty(stringFromAny(item["Name"]), id)),
			Disabled: disabled,
		})
	}
	return users, nil
}
