package service

import (
	"fmt"
	"net/url"
	"strings"

	"flowpan/app/core"
)

const FNTVProxyPort = 8082

type FNTVConfigPayload struct {
	Enabled   bool   `json:"enabled"`
	TargetURL string `json:"target_url"`
	Port      int    `json:"port"`
}

func (f *Flowpan) FNTVConfig() FNTVConfigPayload {
	cfg := f.Config()
	port := cfg.FNTVPort
	if port == 0 {
		port = FNTVProxyPort
	}
	return FNTVConfigPayload{Enabled: cfg.FNTVEnabled, TargetURL: cfg.FNTVTargetURL, Port: port}
}

func (f *Flowpan) SaveFNTVConfig(payload FNTVConfigPayload) error {
	target := strings.TrimRight(strings.TrimSpace(payload.TargetURL), "/")
	if target != "" {
		u, err := url.Parse(target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("飞牛地址应为 HTTP 或 HTTPS 服务地址，不带路径和账号")
		}
	}
	port := payload.Port
	if port == 0 {
		port = FNTVProxyPort
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("代理端口应在 1～65535 之间")
	}
	cfg := f.Config()
	if payload.Enabled {
		if target == "" {
			return fmt.Errorf("请填写飞牛影视地址")
		}
		if cfg.EmbyEnabled && port == cfg.EmbyPort {
			return fmt.Errorf("飞牛代理端口不能与 Emby 代理端口相同")
		}
	}
	return f.updateConfig(func(cfg *core.Config) {
		cfg.FNTVEnabled, cfg.FNTVTargetURL, cfg.FNTVPort = payload.Enabled, target, port
	})
}
