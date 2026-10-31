package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

const (
	accountLoginDiagnosticInfoTimeout   = 2500 * time.Millisecond
	accountLoginDiagnosticStatusTimeout = 1800 * time.Millisecond
)

type CloudLoginDiagnosticError struct {
	Step  string `json:"step"`
	Error string `json:"error"`
}

type CloudLoginDiagnostics struct {
	Info           CloudLoginInfo              `json:"info"`
	App            string                      `json:"app,omitempty"`
	StatusVerified bool                        `json:"status_verified"`
	Devices        map[string]any              `json:"devices,omitempty"`
	Online         map[string]any              `json:"online,omitempty"`
	Logs           map[string]any              `json:"logs,omitempty"`
	Errors         []CloudLoginDiagnosticError `json:"errors,omitempty"`
	Warnings       []CloudLoginDiagnosticError `json:"warnings,omitempty"`
}

func (f *Flowpan) GetMain115LoginDiagnostics(ctx context.Context, refresh bool) (CloudLoginDiagnostics, error) {
	cfg := f.Config()
	cookieText := p115.NormalizeCookieString(cfg.CookieString)
	if cookieText == "" && f.client != nil {
		cookieText = p115.NormalizeCookieString(f.client.SaveCookieString())
	}
	openToken := strings.TrimSpace(cfg.OpenAccessToken)
	if openToken == "" {
		openToken = strings.TrimSpace(cfg.OpenRefreshToken)
	}
	if strings.TrimSpace(cookieText) == "" && openAPIEnabled(cfg) && openToken != "" {
		diag := CloudLoginDiagnostics{
			App: cfg.Device,
			Info: CloudLoginInfo{
				UserName:   "OpenAPI",
				Configured: true,
			},
		}
		token, err := f.ensureOpenToken(ctx, refresh)
		if err != nil {
			diag.addError("openapi", err)
			return diag, nil
		}
		if strings.TrimSpace(token) != "" {
			diag.StatusVerified = true
			diag.Info.Verified = true
		}
		return diag, nil
	}
	infoCtx, cancelInfo := context.WithTimeout(ctx, accountLoginDiagnosticInfoTimeout)
	info, infoErr := f.GetLoginInfoCached(infoCtx, refresh)
	cancelInfo()
	diag := CloudLoginDiagnostics{Info: info, App: cfg.Device}
	if infoErr != nil {
		if fallback, ok := accountLoginInfoFallback(main115LoginInfoCacheKey(cfg), f.savedLoginInfo(infoErr)); ok {
			diag.Info = fallback
		}
	}
	if strings.TrimSpace(cookieText) == "" {
		diag.addError("cookie", errors.New("115 Cookie 未配置，网页登录诊断不可用"))
		return diag, nil
	}
	diag = f.collect115LoginDiagnostics(ctx, f.client, cfg.Device, diag)
	diag.addLoginInfoIssue("login_info", infoErr)
	return diag, nil
}

func (f *Flowpan) GetSub115LoginDiagnostics(ctx context.Context, refresh bool) (CloudLoginDiagnostics, error) {
	cfg := f.Config()
	infoCtx, cancelInfo := context.WithTimeout(ctx, accountLoginDiagnosticInfoTimeout)
	info, infoErr := f.GetSub115LoginInfoCached(infoCtx, refresh)
	cancelInfo()
	diag := CloudLoginDiagnostics{Info: info, App: cfg.Sub115Device}
	if infoErr != nil {
		if fallback, ok := accountLoginInfoFallback(sub115LoginInfoCacheKey(cfg), f.savedSub115LoginInfo(cfg, infoErr)); ok {
			diag.Info = fallback
		}
	}
	client, err := f.sub115DiagnosticClientWithConfig(cfg)
	if err != nil {
		diag.addError("client", err)
		return diag, nil
	}
	diag = f.collect115LoginDiagnostics(ctx, client, cfg.Sub115Device, diag)
	diag.addLoginInfoIssue("login_info", infoErr)
	return diag, nil
}

func (f *Flowpan) GetSub115PoolLoginDiagnostics(ctx context.Context, accountID string, refresh bool) (CloudLoginDiagnostics, error) {
	account, ok := f.sub115PoolAccountByID(accountID)
	if !ok {
		return CloudLoginDiagnostics{}, errors.New("小号不存在")
	}
	infoCtx, cancelInfo := context.WithTimeout(ctx, accountLoginDiagnosticInfoTimeout)
	info, infoErr := f.GetSub115PoolLoginInfoCached(infoCtx, accountID, refresh)
	cancelInfo()
	diag := CloudLoginDiagnostics{Info: info, App: account.Device}
	if infoErr != nil {
		if fallback, ok := accountLoginInfoFallback(sub115PoolLoginInfoCacheKey(account), savedSub115PoolLoginInfo(account, infoErr)); ok {
			diag.Info = fallback
		}
	}
	client, err := f.sub115PoolDiagnosticClient(account)
	if err != nil {
		diag.addError("client", err)
		return diag, nil
	}
	diag = f.collect115LoginDiagnostics(ctx, client, account.Device, diag)
	diag.addLoginInfoIssue("login_info", infoErr)
	return diag, nil
}

func (f *Flowpan) collect115LoginDiagnostics(ctx context.Context, client *p115.Client, app string, diag CloudLoginDiagnostics) CloudLoginDiagnostics {
	if client == nil {
		diag.addError("client", errors.New("115 客户端未初始化"))
		return diag
	}
	statusCtx, cancelStatus := context.WithTimeout(ctx, accountLoginDiagnosticStatusTimeout)
	defer cancelStatus()
	if ok, err := client.LoginStatus(statusCtx); err != nil {
		if diag.Info.Verified || diag.Info.Configured || diag.Info.UserID != 0 {
			diag.addWarning("login_status", err)
		} else {
			diag.addError("login_status", err)
		}
	} else {
		diag.StatusVerified = ok
		if ok {
			diag.Info.Configured = true
			diag.Info.Verified = true
			if diag.Info.UserID == 0 {
				diag.Info.UserID = p115.UserIDFromCookieString(client.SaveCookieString())
			}
		}
	}
	return diag
}

func (f *Flowpan) sub115DiagnosticClientWithConfig(cfg core.Config) (*p115.Client, error) {
	client, err := p115.NewClient()
	if err != nil {
		return nil, err
	}
	client.SetStatsLabel("115小号:诊断")
	client.SetAPIWaitTime(cfg.APIWaitTime)
	client.SetLogger(f.logf)
	cookieText := p115.NormalizeCookieString(cfg.Sub115CookieString)
	if cookieText == "" {
		return nil, errors.New("小号未登录")
	}
	if err := client.LoadCookieString(cookieText); err != nil {
		return nil, err
	}
	return client, nil
}

func (f *Flowpan) sub115PoolDiagnosticClient(account Sub115PoolAccount) (*p115.Client, error) {
	client, err := p115.NewClient()
	if err != nil {
		return nil, err
	}
	label := strings.TrimSpace(account.Name)
	if label == "" {
		label = strings.TrimSpace(account.ID)
	}
	client.SetStatsLabel("115小号:" + label + ":诊断")
	client.SetAPIWaitTime(f.Config().APIWaitTime)
	client.SetLogger(f.logf)
	cookieText := p115.NormalizeCookieString(account.CookieString)
	if cookieText == "" {
		return nil, errors.New("小号未登录")
	}
	if err := client.LoadCookieString(cookieText); err != nil {
		return nil, err
	}
	return client, nil
}

func (diag *CloudLoginDiagnostics) addError(step string, err error) {
	diag.addIssue(&diag.Errors, step, err)
}

func (diag *CloudLoginDiagnostics) addWarning(step string, err error) {
	diag.addIssue(&diag.Warnings, step, err)
}

func (diag *CloudLoginDiagnostics) addLoginInfoIssue(step string, err error) {
	if err == nil {
		return
	}
	if diag.StatusVerified || diag.Info.Verified || diag.Info.Configured || diag.Info.UserID != 0 {
		diag.addWarning(step, err)
		return
	}
	diag.addError(step, err)
}

func (diag *CloudLoginDiagnostics) addIssue(target *[]CloudLoginDiagnosticError, step string, err error) {
	if err == nil {
		return
	}
	message := strings.TrimSpace(err.Error())
	if message == "" {
		message = "unknown error"
	}
	if len(message) > 240 {
		message = message[:240]
	}
	*target = append(*target, CloudLoginDiagnosticError{
		Step:  strings.TrimSpace(step),
		Error: message,
	})
}
