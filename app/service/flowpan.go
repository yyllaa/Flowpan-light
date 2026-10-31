package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
)

type LoginResult struct {
	Message     string
	UserID      int64
	Device      string
	DeviceName  string
	CookiesPath string
	OpenAuth    *OpenAuthResult
}

type OpenAuthResult struct {
	Message string
	AppID   int64
}

type CloudLoginInfo struct {
	UserID     int64  `json:"user_id"`
	UserName   string `json:"user_name"`
	SizeUsed   string `json:"size_used"`
	SizeTotal  string `json:"size_total"`
	Configured bool   `json:"configured"`
	Verified   bool   `json:"verified"`
	Error      string `json:"error,omitempty"`
}

type AccountSelfCheckItem struct {
	Name     string
	Status   string
	UserID   int64
	Account  string
	Verified bool
	Error    string
}

type BasicConfigPayload struct {
	COOKIEFILEPATH     string  `json:"COOKIE_FILE_PATH"`
	DEVICETYPE         string  `json:"DEVICE_TYPE"`
	APIWAITTIME        float64 `json:"API_WAIT_TIME"`
	HTTPPROXY          string  `json:"HTTP_PROXY"`
	USEOPENAPI         bool    `json:"USE_OPEN_API"`
	M115APPID          int64   `json:"M115_APP_ID"`
	ExternalAPIEnabled *bool   `json:"EXTERNAL_API_ENABLED,omitempty"`
	ExternalAPIToken   *string `json:"EXTERNAL_API_TOKEN,omitempty"`
	ExternalAPIScopes  *string `json:"EXTERNAL_API_SCOPES,omitempty"`
}

type Flowpan struct {
	audiobookCloudMu       sync.Mutex
	audiobookCloudStatusMu sync.RWMutex
	audiobookCloudState    AudiobookCloudStatus

	paths               core.Paths
	config              core.Config
	configMu            sync.RWMutex
	re0Mu               sync.Mutex
	re0Endpoint         string
	re0HTTPMu           sync.Mutex
	re0HTTP             *http.Client
	re0HTTPProxy        string
	pluginHTTPMu        sync.Mutex
	pluginHTTP          *http.Client
	pluginHTTPProxy     string
	sub115PoolMu        sync.Mutex
	strmURLRewriteMu    sync.Mutex
	client              *p115.Client
	sharedEventsMu      sync.Mutex
	fileBrowserRevision atomic.Uint64
	fuseFollowersMu     sync.Mutex
	fuseFollowers       map[*FuseVolume]struct{}
	logf                func(string, ...any)
}

const openAccessTokenRefreshBefore = 110 * time.Minute
const openAccessTokenRefreshThrottle = 5 * time.Minute
const openAPIBootstrapStepTimeout = 24 * time.Second
const openAPIBootstrapStepAttempts = 2
const openAPIBootstrapTokenAttempts = 3
const openAPIBootstrapTokenRetryDelay = 700 * time.Millisecond

var (
	openTokenRefreshMu            sync.Mutex
	openTokenRefreshThrottleMu    sync.Mutex
	openTokenRefreshThrottleUntil time.Time
	webFilesystemMu               sync.Mutex
)

func New(home string) (*Flowpan, error) {
	paths, err := core.NewPaths(home)
	if err != nil {
		return nil, err
	}
	cfg, err := core.LoadConfig(paths)
	if err != nil {
		return nil, err
	}
	if cfg.CookieFilePath == "" {
		cfg.CookieFilePath = paths.CookiesFile
	} else if _, err := os.Stat(cfg.CookieFilePath); errors.Is(err, os.ErrNotExist) {
		if _, defaultErr := os.Stat(paths.CookiesFile); defaultErr == nil {
			cfg.CookieFilePath = paths.CookiesFile
			_ = core.SaveConfig(paths, cfg)
		}
	}
	if migrateLegacyCookieFile(&cfg.CookieString, cfg.CookieFilePath) || migrateLegacyCookieFile(&cfg.Sub115CookieString, cfg.Sub115CookieFilePath) {
		_ = core.SaveConfig(paths, cfg)
	}
	if normalized := p115.NormalizeCookieString(cfg.CookieString); normalized != strings.TrimSpace(cfg.CookieString) {
		cfg.CookieString = normalized
		_ = core.SaveConfig(paths, cfg)
	}
	if normalized := p115.NormalizeCookieString(cfg.Sub115CookieString); normalized != strings.TrimSpace(cfg.Sub115CookieString) {
		cfg.Sub115CookieString = normalized
		_ = core.SaveConfig(paths, cfg)
	}
	if cfg.UseOpenAPI && !openAPIAuthConfigured(cfg) {
		cfg.UseOpenAPI = false
		_ = core.SaveConfig(paths, cfg)
	}
	client, err := p115.NewClient()
	if err != nil {
		return nil, err
	}
	client.SetStatsLabel("115大号")
	if err := client.LoadCookieString(cfg.CookieString); err != nil {
		return nil, err
	}
	client.SetAPIWaitTime(cfg.APIWaitTime)
	return &Flowpan{
		paths:  paths,
		config: cfg,
		client: client,
	}, nil
}

func migrateLegacyCookieFile(target *string, filename string) bool {
	if strings.TrimSpace(*target) != "" || strings.TrimSpace(filename) == "" {
		return false
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		return false
	}
	value := strings.TrimSpace(string(data))
	if value == "" {
		return false
	}
	*target = value
	return true
}

func (f *Flowpan) Config() core.Config {
	f.configMu.RLock()
	defer f.configMu.RUnlock()
	return f.config
}

func (f *Flowpan) updateConfig(update func(*core.Config)) error {
	f.configMu.Lock()
	defer f.configMu.Unlock()
	next := f.config
	update(&next)
	if err := core.SaveConfig(f.paths, next); err != nil {
		return err
	}
	f.config = next
	return nil
}

func (f *Flowpan) SetLogger(logf func(string, ...any)) {
	if f == nil {
		return
	}
	f.logf = logf
	if f.client != nil {
		f.client.SetLogger(logf)
	}
}

func (f *Flowpan) log(format string, args ...any) {
	if f != nil && f.logf != nil {
		f.logf(format, args...)
	}
}

func (f *Flowpan) Paths() core.Paths {
	return f.paths
}

func (f *Flowpan) AvailableDevices() map[string]string {
	return p115.AvailableDevices
}

func (f *Flowpan) BasicConfig() BasicConfigPayload {
	cfg := f.Config()
	externalAPIEnabled := cfg.ExternalAPIEnabled
	externalAPIToken := cfg.ExternalAPIToken
	externalAPIScopes := cfg.ExternalAPIScopes
	return BasicConfigPayload{
		COOKIEFILEPATH:     cfg.CookieFilePath,
		DEVICETYPE:         cfg.Device,
		APIWAITTIME:        cfg.APIWaitTime,
		HTTPPROXY:          cfg.HTTPProxy,
		USEOPENAPI:         cfg.UseOpenAPI,
		M115APPID:          cfg.OpenAppID,
		ExternalAPIEnabled: &externalAPIEnabled,
		ExternalAPIToken:   &externalAPIToken,
		ExternalAPIScopes:  &externalAPIScopes,
	}
}

func (f *Flowpan) Main115Configured() bool {
	return main115Configured(f.Config())
}

func (f *Flowpan) Main115CookieConfigured() bool {
	return f.main115CookieAvailable()
}

func main115Configured(cfg core.Config) bool {
	if strings.TrimSpace(p115.NormalizeCookieString(cfg.CookieString)) != "" {
		return true
	}
	return openAPIEnabled(cfg)
}

func openAPIEnabled(cfg core.Config) bool {
	return cfg.UseOpenAPI && openAPIAuthConfigured(cfg)
}

func openAPIAuthConfigured(cfg core.Config) bool {
	if cfg.OpenAppID <= 0 {
		return false
	}
	return strings.TrimSpace(cfg.OpenAccessToken) != "" || strings.TrimSpace(cfg.OpenRefreshToken) != ""
}

func (f *Flowpan) main115CookieAvailable() bool {
	if f == nil {
		return false
	}
	cookieText := p115.NormalizeCookieString(f.Config().CookieString)
	if cookieText == "" && f.client != nil {
		cookieText = p115.NormalizeCookieString(f.client.SaveCookieString())
	}
	return p115.UserIDFromCookieString(cookieText) > 0
}

func (f *Flowpan) OpenAccessTokenExpiresAt() int64 {
	cfg := f.Config()
	if !openAPIEnabled(cfg) || strings.TrimSpace(cfg.OpenAccessToken) == "" || cfg.OpenTokenUpdatedAt <= 0 {
		return 0
	}
	return time.Unix(cfg.OpenTokenUpdatedAt, 0).Add(openAccessTokenRefreshBefore).Unix()
}

func (f *Flowpan) OpenAPIEnabled() bool {
	return openAPIEnabled(f.Config())
}

func (f *Flowpan) SaveBasicConfig(payload BasicConfigPayload) error {
	device, err := f.resolveDevice(payload.DEVICETYPE)
	if err != nil {
		return err
	}
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.Device = device
		if payload.COOKIEFILEPATH != "" {
			cfg.CookieFilePath = payload.COOKIEFILEPATH
		}
		if payload.APIWAITTIME > 0 {
			cfg.APIWaitTime = payload.APIWAITTIME
		}
		cfg.HTTPProxy = core.NormalizeHTTPProxy(payload.HTTPPROXY)
		if payload.M115APPID > 0 && payload.M115APPID != cfg.OpenAppID {
			cfg.OpenAccessToken = ""
			cfg.OpenRefreshToken = ""
			cfg.OpenTokenUpdatedAt = 0
		}
		if payload.M115APPID > 0 {
			cfg.OpenAppID = payload.M115APPID
		}
		if payload.ExternalAPIEnabled != nil {
			cfg.ExternalAPIEnabled = *payload.ExternalAPIEnabled
		}
		if payload.ExternalAPIToken != nil {
			cfg.ExternalAPIToken = *payload.ExternalAPIToken
		}
		if payload.ExternalAPIScopes != nil {
			cfg.ExternalAPIScopes = *payload.ExternalAPIScopes
		}
		if !payload.USEOPENAPI {
			cfg.UseOpenAPI = false
			cfg.OpenAccessToken = ""
			cfg.OpenRefreshToken = ""
			cfg.OpenTokenUpdatedAt = 0
			return
		}
		cfg.UseOpenAPI = openAPIAuthConfigured(*cfg)
	}); err != nil {
		return err
	}
	if payload.APIWAITTIME > 0 {
		f.client.SetAPIWaitTime(payload.APIWAITTIME)
	}
	return nil
}

func (f *Flowpan) GetLoginInfo(ctx context.Context) (CloudLoginInfo, error) {
	return f.GetLoginInfoCached(ctx, false)
}

func (f *Flowpan) GetLoginInfoCached(ctx context.Context, refresh bool) (CloudLoginInfo, error) {
	cfg := f.Config()
	cacheKey := main115LoginInfoCacheKey(cfg)
	if !refresh {
		if cached, ok := cachedAccountLoginInfo(cacheKey); ok {
			return cached, nil
		}
	}
	return accountLoginInfoGroup.do(ctx, cacheKey, func() (CloudLoginInfo, error) {
		if !refresh {
			if cached, ok := cachedAccountLoginInfo(cacheKey); ok {
				return cached, nil
			}
		}
		return f.fetchLoginInfo(ctx, cacheKey)
	})
}

func (f *Flowpan) fetchLoginInfo(ctx context.Context, cacheKey string) (CloudLoginInfo, error) {
	info, err := f.client.LoginInfo(ctx)
	if err != nil {
		if fallback, ok := accountLoginInfoFallback(cacheKey, f.savedLoginInfo(err)); ok {
			return fallback, nil
		}
		return CloudLoginInfo{}, err
	}
	if info.UserID == 0 {
		info.UserID = p115.UserIDFromCookieString(f.Config().CookieString)
	}
	result := CloudLoginInfo{
		UserID:     info.UserID,
		UserName:   info.UserName,
		SizeUsed:   info.SizeUsed,
		SizeTotal:  info.SizeTotal,
		Configured: true,
		Verified:   true,
	}
	saveAccountLoginInfo(cacheKey, result)
	return result, nil
}

func (f *Flowpan) savedLoginInfo(err error) CloudLoginInfo {
	cookieText := p115.NormalizeCookieString(f.Config().CookieString)
	if cookieText == "" {
		cookieText = p115.NormalizeCookieString(f.client.SaveCookieString())
	}
	if cookieText == "" {
		return CloudLoginInfo{}
	}
	return CloudLoginInfo{
		UserID:     p115.UserIDFromCookieString(cookieText),
		UserName:   "\u5df2\u4fdd\u5b58",
		Configured: true,
		Verified:   false,
		Error:      err.Error(),
	}
}

func (f *Flowpan) StartupAccountSelfCheck(ctx context.Context) []AccountSelfCheckItem {
	checks := []func(context.Context) AccountSelfCheckItem{
		f.selfCheckMain115,
		f.selfCheckSub115,
	}
	items := make([]AccountSelfCheckItem, len(checks))
	var wg sync.WaitGroup
	for index, check := range checks {
		wg.Add(1)
		go func(index int, check func(context.Context) AccountSelfCheckItem) {
			defer wg.Done()
			checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			items[index] = check(checkCtx)
		}(index, check)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		f.prewarmSub115PoolUploadInfo(ctx)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		f.prewarmMain115PlaybackConnection(ctx)
	}()
	wg.Wait()
	return items
}

func (f *Flowpan) prewarmMain115PlaybackConnection(ctx context.Context) {
	duration, configured, err := f.WarmMain115PlaybackConnection(ctx)
	if !configured {
		return
	}
	if err != nil {
		f.log("[115][direct] connection warm failed duration=%s err=%v", duration.Round(time.Millisecond), err)
		return
	}
	f.log("[115][direct] connection warm ready duration=%s", duration.Round(time.Millisecond))
}

func (f *Flowpan) WarmMain115PlaybackConnection(ctx context.Context) (time.Duration, bool, error) {
	cfg := f.Config()
	if !main115Configured(cfg) {
		return 0, false, nil
	}
	useOpenAPI := openAPIEnabled(cfg) && strings.TrimSpace(cfg.OpenAccessToken) != ""
	started := time.Now()
	err := f.client.WarmDownloadConnection(ctx, useOpenAPI)
	return time.Since(started), true, err
}

func (f *Flowpan) selfCheckMain115(ctx context.Context) AccountSelfCheckItem {
	item := AccountSelfCheckItem{Name: "115大号", Status: "未登录"}
	cfg := f.Config()
	cookieText := strings.TrimSpace(p115.NormalizeCookieString(cfg.CookieString))
	if !main115Configured(cfg) {
		return item
	}
	if cookieText == "" {
		if openAccessTokenFresh(cfg, time.Now()) {
			item.Status = "正常"
			item.Verified = true
			return item
		}
		item.Status = "已保存未验证"
		return item
	}
	info, err := f.GetLoginInfo(ctx)
	if err != nil {
		item.Status = "异常"
		item.Error = err.Error()
		item.UserID = p115.UserIDFromCookieString(cookieText)
		return item
	}
	item.UserID = info.UserID
	item.Verified = info.Verified
	if info.Verified {
		item.Status = "正常"
		return item
	}
	item.Status = "已保存未验证"
	item.Error = info.Error
	return item
}

func (f *Flowpan) selfCheckSub115(ctx context.Context) AccountSelfCheckItem {
	item := AccountSelfCheckItem{Name: "115小号", Status: "未登录"}
	cfg := f.Config()
	if strings.TrimSpace(p115.NormalizeCookieString(cfg.Sub115CookieString)) == "" {
		return item
	}
	info, err := f.GetSub115LoginInfo(ctx)
	if err != nil {
		item.Status = "异常"
		item.Error = err.Error()
		item.UserID = p115.UserIDFromCookieString(cfg.Sub115CookieString)
		return item
	}
	item.UserID = info.UserID
	item.Verified = info.Verified
	if info.Verified {
		item.Status = "正常"
		return item
	}
	item.Status = "已保存未验证"
	item.Error = info.Error
	return item
}

func (f *Flowpan) RequestLoginQRCode(ctx context.Context, device string) (p115.QRToken, error) {
	device, err := f.resolveQRCodeLoginDevice(device)
	if err != nil {
		return p115.QRToken{}, err
	}
	token, err := f.client.LoginQRCodeToken(ctx, device)
	if err != nil {
		return p115.QRToken{}, err
	}
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.Device = device
	}); err != nil {
		return p115.QRToken{}, err
	}
	return token, nil
}

func (f *Flowpan) CheckLoginQRCode(ctx context.Context, token p115.QRToken) (int, string, error) {
	return f.client.CheckQRCodeStatus(ctx, token)
}

func (f *Flowpan) BindDeviceLogin(ctx context.Context, uid string, device string) (*LoginResult, error) {
	device, err := f.resolveQRCodeLoginDevice(device)
	if err != nil {
		return nil, err
	}
	cookieText, err := f.client.CompleteDeviceLogin(ctx, uid, device)
	if err != nil {
		return nil, err
	}
	cookieText = p115.NormalizeCookieString(cookieText)
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.CookieString = cookieText
		cfg.Device = device
	}); err != nil {
		return nil, err
	}
	return &LoginResult{
		Message:     "扫码登录成功",
		UserID:      p115.UserIDFromCookieString(cookieText),
		Device:      device,
		DeviceName:  p115.AvailableDevices[device],
		CookiesPath: f.paths.ConfigFile,
	}, nil
}

func (f *Flowpan) Login(ctx context.Context, device string, browser bool, openAppID int64, status func(string)) (*LoginResult, error) {
	device, err := f.resolveQRCodeLoginDevice(device)
	if err != nil {
		return nil, err
	}
	token, err := f.RequestLoginQRCode(ctx, device)
	if err != nil {
		return nil, err
	}
	if status != nil {
		status("请使用 115 扫码登录：")
		status(token.QRCode)
	}
	if browser {
		_ = openInBrowser(token.QRCode)
	}
	if err := f.client.PollQRCodeStatus(ctx, token, func(code int) {
		if status == nil {
			return
		}
		switch code {
		case 0:
			status("[status=0] 等待扫码")
		case 1:
			status("[status=1] 已扫码，请在手机确认")
		case 2:
			status("[status=2] 已登录")
		}
	}); err != nil {
		return nil, err
	}
	result, err := f.BindDeviceLogin(ctx, token.UID, device)
	if err != nil {
		return nil, err
	}
	if openAppID > 0 {
		if status != nil {
			status("请再次扫码完成 OpenAPI 授权：")
		}
		authResult, err := f.AuthorizeOpen(ctx, openAppID, browser, status)
		if err != nil {
			return nil, err
		}
		result.OpenAuth = authResult
	}
	return result, nil
}

func (f *Flowpan) AuthorizeOpen(ctx context.Context, appID int64, browser bool, status func(string)) (*OpenAuthResult, error) {
	if appID <= 0 {
		appID = f.Config().OpenAppID
		if appID <= 0 {
			return nil, errors.New("请提供 OpenAPI 的 AppID")
		}
	}
	token, err := f.client.OpenQRCodeToken(ctx, appID)
	if err != nil {
		return nil, err
	}
	if status != nil {
		status("请使用 115 扫码授权 OpenAPI：")
		status(token.QRCode)
	}
	if browser {
		_ = openInBrowser(p115.OpenQRCodePage(token.UID))
	}
	if err := f.client.PollQRCodeStatus(ctx, token, func(code int) {
		if status == nil {
			return
		}
		switch code {
		case 0:
			status("[status=0] 等待扫码")
		case 1:
			status("[status=1] 已扫码，请在手机确认")
		case 2:
			status("[status=2] 已授权")
		}
	}); err != nil {
		return nil, err
	}
	openToken, err := f.client.CompleteOpenLogin(ctx, appID, token.UID)
	if err != nil {
		return nil, err
	}
	if err := f.saveOpenToken(appID, openToken); err != nil {
		return nil, err
	}
	return &OpenAuthResult{
		Message: "OpenAPI 授权已保存",
		AppID:   appID,
	}, nil
}

func (f *Flowpan) BootstrapOpenAPIFromCookies(ctx context.Context, appID int64) (*OpenAuthResult, error) {
	return f.bootstrapOpenAPIFromCookies(ctx, appID, true)
}

func (f *Flowpan) bootstrapOpenAPIFromCookies(ctx context.Context, appID int64, enableOpenAPI bool) (*OpenAuthResult, error) {
	if appID <= 0 {
		appID = f.Config().OpenAppID
	}
	if appID <= 0 {
		return nil, errors.New("请提供 OpenAPI 的 AppID")
	}
	cookieStr, err := f.bootstrapCookieString()
	if err != nil {
		return nil, err
	}
	if cookieStr == "" {
		return nil, errors.New("未检测到登录状态，请先完成二维码登录")
	}
	// Device-code/token endpoints are available on the OpenAPI hosts, while
	// scan/confirm endpoints belong to the QR-code host. Do not reuse the
	// token host for scan polling: passportapi returns 404 for those paths.
	type openAPIHost struct {
		tokenBase string
		scanBase  string
	}
	hosts := []openAPIHost{
		{tokenBase: "https://passportapi.115.com", scanBase: "https://qrcodeapi.115.com"},
		{tokenBase: "https://qrcodeapi.115.com", scanBase: "https://qrcodeapi.115.com"},
		{tokenBase: "https://hnqrcodeapi.115.com", scanBase: "https://hnqrcodeapi.115.com"},
	}
	var lastErr error
	attempts := make([]string, 0, len(hosts))
	recordAttempt := func(baseURL string, step string, err error) {
		if err != nil {
			attempts = append(attempts, fmt.Sprintf("%s %s: %v", baseURL, step, err))
		}
	}
	for _, host := range hosts {
		if err := ctx.Err(); err != nil {
			lastErr = err
			break
		}
		token, err := f.openQRCodeTokenForBootstrap(ctx, appID, host.tokenBase)
		if err != nil {
			recordAttempt(host.tokenBase, "token", err)
			lastErr = err
			continue
		}
		// OpenAPI device-code authorization still uses 115's generic QR
		// scan/confirm endpoints. These calls only confirm the OpenAPI device
		// code with the saved cookies; they do not start a cookie-login QR flow.
		if err := f.openAPIBootstrapStep(ctx, appID, host.scanBase, "scan", func(stepCtx context.Context) error {
			_, err := f.client.LoginQRCodeScanWithBaseURL(stepCtx, token.UID, host.scanBase)
			return err
		}); err != nil {
			recordAttempt(host.scanBase, "scan", err)
			lastErr = err
			continue
		}
		if err := f.openAPIBootstrapStep(ctx, appID, host.scanBase, "confirm", func(stepCtx context.Context) error {
			return f.client.LoginQRCodeScanConfirmWithBaseURL(stepCtx, token.UID, token.UID, host.scanBase)
		}); err != nil {
			recordAttempt(host.scanBase, "confirm", err)
			lastErr = err
			continue
		}
		var openToken p115.OpenToken
		err = f.openAPIBootstrapStep(ctx, appID, host.tokenBase, "token_exchange", func(stepCtx context.Context) error {
			var exchangeErr error
			openToken, exchangeErr = f.client.LoginQRCodeAccessTokenOpenWithBaseURL(stepCtx, token.UID, host.tokenBase)
			return exchangeErr
		})
		if err != nil {
			recordAttempt(host.tokenBase, "token_exchange", err)
			lastErr = err
			continue
		}
		if openToken.AccessToken == "" || openToken.RefreshToken == "" {
			lastErr = errors.New("未获取到有效的 OpenAPI token")
			continue
		}
		if err := f.saveOpenTokenWithMode(appID, openToken, enableOpenAPI); err != nil {
			return nil, err
		}
		if len(attempts) > 0 {
			f.log("[openapi] bootstrap fallback success app_id=%d base_url=%s skipped=%d", appID, host.tokenBase, len(attempts))
		}
		return &OpenAuthResult{
			Message: "OpenAPI 授权已保存",
			AppID:   appID,
		}, nil
	}
	if lastErr != nil {
		if len(attempts) > 0 {
			f.log("[openapi] bootstrap failed app_id=%d attempts=%s", appID, strings.Join(attempts, " | "))
		}
		return nil, lastErr
	}
	return nil, errors.New("OPENAPI 授权失败，所有 base_url 都尝试过")
}

func (f *Flowpan) bootstrapCookieString() (string, error) {
	if f == nil || f.client == nil {
		return "", errors.New("115 客户端未初始化")
	}
	cookieStr := p115.NormalizeCookieString(f.client.SaveCookieString())
	if cookieStr != "" {
		return cookieStr, nil
	}
	cookieStr = p115.NormalizeCookieString(f.Config().CookieString)
	if cookieStr == "" {
		return "", nil
	}
	if err := f.client.LoadCookieString(cookieStr); err != nil {
		return "", err
	}
	return p115.NormalizeCookieString(f.client.SaveCookieString()), nil
}

func (f *Flowpan) openQRCodeTokenForBootstrap(ctx context.Context, appID int64, baseURL string) (p115.QRToken, error) {
	var lastErr error
	for attempt := 1; attempt <= openAPIBootstrapTokenAttempts; attempt++ {
		stepCtx, cancel := context.WithTimeout(ctx, openAPIBootstrapStepTimeout)
		token, err := f.client.OpenQRCodeTokenWithBaseURL(stepCtx, appID, baseURL)
		cancel()
		if err == nil {
			return token, nil
		}
		lastErr = err
		if attempt == openAPIBootstrapTokenAttempts || ctx.Err() != nil || !isOpenAPIBootstrapRetryableError(err) {
			break
		}
		delay := time.Duration(attempt) * openAPIBootstrapTokenRetryDelay
		f.log("[openapi] bootstrap token retry app_id=%d base_url=%s attempt=%d/%d wait=%s err=%v", appID, baseURL, attempt+1, openAPIBootstrapTokenAttempts, delay, err)
		select {
		case <-ctx.Done():
			return p115.QRToken{}, ctx.Err()
		case <-time.After(delay):
		}
	}
	if lastErr == nil {
		lastErr = ctx.Err()
	}
	if lastErr == nil {
		lastErr = errors.New("OpenAPI device code request failed")
	}
	return p115.QRToken{}, lastErr
}

func (f *Flowpan) openAPIBootstrapStep(ctx context.Context, appID int64, baseURL string, step string, run func(context.Context) error) error {
	var lastErr error
	for attempt := 1; attempt <= openAPIBootstrapStepAttempts; attempt++ {
		stepCtx, cancel := context.WithTimeout(ctx, openAPIBootstrapStepTimeout)
		err := run(stepCtx)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		if attempt == openAPIBootstrapStepAttempts || ctx.Err() != nil || !isOpenAPIBootstrapRetryableError(err) {
			break
		}
		delay := time.Duration(attempt) * openAPIBootstrapTokenRetryDelay
		f.log("[openapi] bootstrap %s retry app_id=%d base_url=%s attempt=%d/%d wait=%s err=%v", step, appID, baseURL, attempt+1, openAPIBootstrapStepAttempts, delay, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	if lastErr == nil {
		lastErr = ctx.Err()
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("OpenAPI bootstrap %s failed", step)
	}
	return lastErr
}

func isOpenAPIBootstrapRetryableError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *p115.APIError
	if errors.As(err, &apiErr) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	lower := strings.ToLower(err.Error())
	retryableFragments := []string{
		"context canceled",
		"context deadline exceeded",
		"deadline exceeded",
		"client.timeout",
		"timeout awaiting response headers",
		"i/o timeout",
		"connection reset",
		"connection refused",
		"eof",
		"tls handshake timeout",
		"server closed idle connection",
		"http 429",
		"http 500",
		"http 502",
		"http 503",
		"http 504",
	}
	for _, fragment := range retryableFragments {
		if strings.Contains(lower, fragment) {
			return true
		}
	}
	return false
}

func (f *Flowpan) Show(ctx context.Context, target string, useOpen bool) (p115.Entry, error) {
	unlock := lockWebFilesystem(useOpen)
	defer unlock()
	entry, err := f.resolveTarget(ctx, target, useOpen)
	if err != nil {
		return p115.Entry{}, err
	}
	if entry.Path == "" {
		entry.Path = f.displayPath(target, entry)
	}
	return entry, nil
}

func (f *Flowpan) List(ctx context.Context, target string, useOpen bool) ([]p115.Entry, error) {
	_, items, err := f.ListDir(ctx, target, useOpen)
	return items, err
}

func (f *Flowpan) ListDir(ctx context.Context, target string, useOpen bool) (p115.Entry, []p115.Entry, error) {
	return f.ListDirWithCID(ctx, target, 0, 0, useOpen)
}

func (f *Flowpan) ListDirWithCID(ctx context.Context, target string, targetCID int64, parentCID int64, useOpen bool) (p115.Entry, []p115.Entry, error) {
	unlock := lockWebFilesystem(useOpen)
	defer unlock()
	cleaned := p115.CleanPath(target)
	if cleaned == "" {
		cleaned = "/"
	}
	entry := p115.Entry{ID: targetCID, ParentID: parentCID, Path: cleaned, IsDir: true}
	var err error
	if targetCID <= 0 {
		entry, err = f.resolveTarget(ctx, cleaned, useOpen)
		if err != nil {
			return p115.Entry{}, nil, err
		}
	}
	if !entry.IsDir {
		return p115.Entry{}, nil, errors.New("目标不是目录")
	}
	var items []p115.Entry
	if useOpen {
		items, err = f.openListWithRetry(ctx, entry.ID)
	} else {
		items, err = f.client.WebListAll(ctx, entry.ID)
	}
	if err != nil && targetCID > 0 && cleaned != "/" {
		f.log("[cloud-dir] list by cid failed path=%s cid=%d use_open=%t err=%v; retry path resolve", cleaned, targetCID, useOpen, err)
		refreshed, refreshErr := f.resolveTarget(ctx, cleaned, useOpen)
		if refreshErr == nil && refreshed.IsDir {
			entry = refreshed
			if useOpen {
				items, err = f.openListWithRetry(ctx, entry.ID)
			} else {
				items, err = f.client.WebListAll(ctx, entry.ID)
			}
		} else if refreshErr != nil {
			f.log("[cloud-dir] refresh cid failed path=%s old_cid=%d use_open=%t err=%v", cleaned, targetCID, useOpen, refreshErr)
		}
	}
	if err != nil {
		return p115.Entry{}, nil, err
	}
	basePath := entry.Path
	if basePath == "" {
		basePath = f.displayPath(cleaned, entry)
	}
	return entry, attachPaths(basePath, items), nil
}

func (f *Flowpan) DirInfo(ctx context.Context, target string, useOpen bool) (p115.Entry, error) {
	unlock := lockWebFilesystem(useOpen)
	defer unlock()
	entry, err := f.resolveTarget(ctx, target, useOpen)
	if err != nil {
		return p115.Entry{}, err
	}
	if !entry.IsDir {
		return p115.Entry{}, errors.New("目标不是目录")
	}
	return entry, nil
}

func (f *Flowpan) Walk(ctx context.Context, target string, useOpen bool, maxDepth int, visit func(p115.Entry) bool) error {
	root, err := f.DirInfo(ctx, target, useOpen)
	if err != nil {
		return err
	}
	rootPath := root.Path
	if rootPath == "" {
		rootPath = f.displayPath(target, root)
	}
	return f.walkDir(ctx, rootPath, useOpen, maxDepth, 1, visit)
}

func (f *Flowpan) walkDir(ctx context.Context, target string, useOpen bool, maxDepth int, depth int, visit func(p115.Entry) bool) error {
	items, err := f.List(ctx, target, useOpen)
	if err != nil {
		return err
	}
	for _, item := range items {
		if !visit(item) {
			return nil
		}
		if item.IsDir && (maxDepth < 0 || depth < maxDepth) {
			if err := f.walkDir(ctx, item.Path, useOpen, maxDepth, depth+1, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

func lockWebFilesystem(useOpen bool) func() {
	if useOpen {
		return func() {}
	}
	webFilesystemMu.Lock()
	return webFilesystemMu.Unlock
}

func (f *Flowpan) resolveTarget(ctx context.Context, target string, useOpen bool) (p115.Entry, error) {
	target = strings.TrimSpace(target)
	if target == "" || target == "/" || target == "0" {
		return p115.Entry{ID: 0, Name: "", Path: "/", IsDir: true}, nil
	}
	if p115.IsLikelyPickcode(target) {
		return p115.Entry{}, errors.New("当前版本暂不支持 pickcode 直查，请先使用路径或 id")
	}
	if _, err := strconv.ParseInt(target, 10, 64); err == nil {
		id, _ := strconv.ParseInt(target, 10, 64)
		if useOpen {
			return f.openInfoWithRetry(ctx, "", id)
		}
		return f.client.WebInfoByID(ctx, id)
	}
	cleaned := p115.CleanPath(target)
	if useOpen {
		return f.openInfoWithRetry(ctx, cleaned, 0)
	}
	if id, err := f.client.WebDirID(ctx, cleaned); err == nil {
		return p115.Entry{ID: id, Name: path.Base(cleaned), Path: cleaned, IsDir: true}, nil
	}
	parentPath := path.Dir(cleaned)
	if parentPath == "." {
		parentPath = "/"
	}
	parentID := int64(0)
	if parentPath != "/" {
		var err error
		parentID, err = f.client.WebDirID(ctx, parentPath)
		if err != nil {
			return p115.Entry{}, err
		}
	}
	entry, err := f.client.FindByName(ctx, parentID, path.Base(cleaned), false, "")
	if err != nil {
		return p115.Entry{}, err
	}
	entry.Path = cleaned
	return entry, nil
}

func (f *Flowpan) openInfoWithRetry(ctx context.Context, target string, fileID int64) (p115.Entry, error) {
	return retryOpenAction(
		func(forceRefresh bool) (string, error) {
			return f.ensureOpenToken(ctx, forceRefresh)
		},
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (p115.Entry, error) {
			entry, err := f.client.OpenInfo(ctx, token, target, fileID)
			if err != nil {
				return p115.Entry{}, err
			}
			if target != "" {
				entry.Path = target
			}
			return entry, nil
		},
	)
}

func (f *Flowpan) openListWithRetry(ctx context.Context, cid int64) ([]p115.Entry, error) {
	return retryOpenAction(
		func(forceRefresh bool) (string, error) {
			return f.ensureOpenToken(ctx, forceRefresh)
		},
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) ([]p115.Entry, error) {
			return f.client.OpenListAll(ctx, token, cid)
		},
	)
}

func (f *Flowpan) openDownloadURLWithRetry(ctx context.Context, pickcode string, userAgent string) (string, error) {
	return retryOpenAction(
		func(forceRefresh bool) (string, error) {
			return f.ensureOpenToken(ctx, forceRefresh)
		},
		f.clearOpenAccessToken,
		isOpenAccessTokenError,
		func(token string) (string, error) {
			return f.client.OpenDownloadURL(ctx, token, pickcode, userAgent)
		},
	)
}

func (f *Flowpan) ensureOpenToken(ctx context.Context, forceRefresh bool) (string, error) {
	now := time.Now()
	cfg := f.Config()
	currentAccessToken := strings.TrimSpace(cfg.OpenAccessToken)
	if currentAccessToken != "" && openTokenRefreshThrottled(now) {
		return currentAccessToken, nil
	}
	if !forceRefresh && openAccessTokenFresh(cfg, now) {
		return currentAccessToken, nil
	}

	openTokenRefreshMu.Lock()
	defer openTokenRefreshMu.Unlock()

	if latest, err := core.LoadConfig(f.paths); err == nil {
		f.copyOpenTokenConfig(latest)
		cfg = f.Config()
		if !forceRefresh && openAccessTokenFresh(cfg, now) {
			return strings.TrimSpace(cfg.OpenAccessToken), nil
		}
	}

	currentAccessToken = strings.TrimSpace(cfg.OpenAccessToken)
	if currentAccessToken != "" && openTokenRefreshThrottled(now) {
		return currentAccessToken, nil
	}
	if cfg.OpenRefreshToken == "" || cfg.OpenAppID == 0 {
		if fallback, ok := savedOpenAccessTokenFallback(forceRefresh, currentAccessToken); ok {
			f.log("[openapi] refresh skipped: incomplete refresh config, using saved access token")
			return fallback, nil
		}
		return "", errors.New("请先执行 openapi 命令完成授权")
	}
	token, err := f.client.RefreshOpenToken(ctx, cfg.OpenAppID, cfg.OpenRefreshToken)
	if err != nil {
		if isOpenRefreshTooFrequentError(err) {
			noteOpenTokenRefreshThrottle(time.Now())
			if currentAccessToken != "" {
				f.log("[openapi] refresh throttled: using saved access token err=%v", err)
				return currentAccessToken, nil
			}
			return "", errors.New("OpenAPI 刷新过于频繁，请稍后再试；Cookie 登录不受影响")
		}
		if p115.IsOpenRefreshTokenError(err) {
			f.disableOpenAPIAfterRefreshFailure(err)
			return "", errors.New("OpenAPI 授权已失效，请重新开启 OpenAPI；Cookie 登录不受影响")
		}
		if fallback, ok := savedOpenAccessTokenFallback(forceRefresh, currentAccessToken); ok {
			f.log("[openapi] refresh failed: using saved access token err=%v", err)
			return fallback, nil
		}
		return "", err
	}
	if err := f.saveOpenTokenWithMode(cfg.OpenAppID, token, false); err != nil {
		return "", err
	}
	return token.AccessToken, nil
}

func (f *Flowpan) disableOpenAPIAfterRefreshFailure(refreshErr error) {
	if f == nil {
		return
	}
	if err := f.clearOpenAuthorization(); err != nil {
		f.log("[openapi] disable after refresh failure failed err=%v original=%v", err, refreshErr)
		return
	}
	f.log("[openapi] disabled after refresh token failure; Cookie mode remains available err=%v", refreshErr)
}

func savedOpenAccessTokenFallback(forceRefresh bool, currentAccessToken string) (string, bool) {
	currentAccessToken = strings.TrimSpace(currentAccessToken)
	if forceRefresh || currentAccessToken == "" {
		return "", false
	}
	return currentAccessToken, true
}

func openTokenRefreshThrottled(now time.Time) bool {
	openTokenRefreshThrottleMu.Lock()
	defer openTokenRefreshThrottleMu.Unlock()
	return !openTokenRefreshThrottleUntil.IsZero() && now.Before(openTokenRefreshThrottleUntil)
}

func noteOpenTokenRefreshThrottle(now time.Time) {
	openTokenRefreshThrottleMu.Lock()
	openTokenRefreshThrottleUntil = now.Add(openAccessTokenRefreshThrottle)
	openTokenRefreshThrottleMu.Unlock()
}

func clearOpenTokenRefreshThrottle() {
	openTokenRefreshThrottleMu.Lock()
	openTokenRefreshThrottleUntil = time.Time{}
	openTokenRefreshThrottleMu.Unlock()
}

func isOpenRefreshTooFrequentError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *p115.APIError
	if errors.As(err, &apiErr) && apiErr != nil && apiErr.Code == 40140117 {
		return true
	}
	text := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(text, "40140117") ||
		(strings.Contains(text, "refresh") && strings.Contains(text, "frequent")) ||
		strings.Contains(text, "刷新过于频繁")
}

func (f *Flowpan) saveOpenToken(appID int64, token p115.OpenToken) error {
	return f.saveOpenTokenWithMode(appID, token, true)
}

func (f *Flowpan) saveOpenTokenWithMode(appID int64, token p115.OpenToken, enableOpenAPI bool) error {
	if token.AppID != 0 {
		appID = token.AppID
	}
	current := f.Config()
	if f.client != nil && (current.OpenAppID != appID || strings.TrimSpace(current.OpenRefreshToken) != strings.TrimSpace(token.RefreshToken)) {
		f.client.ClearOpenUploadBridgeSessions()
	}
	if err := f.updateConfig(func(cfg *core.Config) {
		if enableOpenAPI || cfg.OpenAppID != appID {
			cfg.FileBrowserOpenScope = fileBrowserOpenScope(core.Config{OpenAppID: appID, OpenAccessToken: token.AccessToken, OpenRefreshToken: token.RefreshToken})
		} else if cfg.FileBrowserOpenScope == "" {
			cfg.FileBrowserOpenScope = fileBrowserOpenScope(*cfg)
		}
		cfg.OpenAppID = appID
		cfg.OpenAccessToken = token.AccessToken
		cfg.OpenRefreshToken = token.RefreshToken
		cfg.OpenTokenUpdatedAt = time.Now().Unix()
		if enableOpenAPI {
			cfg.UseOpenAPI = true
		}
	}); err != nil {
		return err
	}
	clearOpenTokenRefreshThrottle()
	return nil
}

func (f *Flowpan) clearOpenAuthorization() error {
	if err := f.updateConfig(func(cfg *core.Config) {
		cfg.UseOpenAPI = false
		cfg.OpenAccessToken = ""
		cfg.OpenRefreshToken = ""
		cfg.OpenTokenUpdatedAt = 0
	}); err != nil {
		return err
	}
	clearOpenTokenRefreshThrottle()
	return nil
}

func (f *Flowpan) clearOpenAccessToken(staleToken string) bool {
	staleToken = strings.TrimSpace(staleToken)
	if staleToken == "" {
		return true
	}

	openTokenRefreshMu.Lock()
	defer openTokenRefreshMu.Unlock()

	if latest, err := core.LoadConfig(f.paths); err == nil {
		f.copyOpenTokenConfig(latest)
		accessToken := strings.TrimSpace(f.Config().OpenAccessToken)
		if accessToken != "" && accessToken != staleToken {
			return false
		}
	}
	return strings.TrimSpace(f.Config().OpenAccessToken) == staleToken
}

func (f *Flowpan) copyOpenTokenConfig(cfg core.Config) {
	f.configMu.Lock()
	defer f.configMu.Unlock()
	f.config.UseOpenAPI = cfg.UseOpenAPI
	f.config.FileBrowserOpenScope = cfg.FileBrowserOpenScope
	f.config.OpenAppID = cfg.OpenAppID
	f.config.OpenAccessToken = cfg.OpenAccessToken
	f.config.OpenRefreshToken = cfg.OpenRefreshToken
	f.config.OpenTokenUpdatedAt = cfg.OpenTokenUpdatedAt
}

func openAccessTokenFresh(cfg core.Config, now time.Time) bool {
	if strings.TrimSpace(cfg.OpenAccessToken) == "" || cfg.OpenTokenUpdatedAt <= 0 {
		return false
	}
	updatedAt := time.Unix(cfg.OpenTokenUpdatedAt, 0)
	return !updatedAt.After(now) && now.Sub(updatedAt) < openAccessTokenRefreshBefore
}

func isOpenAccessTokenError(err error) bool {
	return p115.IsOpenAccessTokenError(err)
}

func retryOpenAction[T any](getToken func(forceRefresh bool) (string, error), clearToken func(string) bool, shouldRetry func(error) bool, action func(token string) (T, error)) (T, error) {
	var zero T
	token, err := getToken(false)
	if err != nil {
		return zero, err
	}
	result, err := action(token)
	if err == nil {
		return result, nil
	}
	if !shouldRetry(err) {
		return zero, err
	}
	forceRefresh := true
	if clearToken != nil {
		forceRefresh = clearToken(token)
	}
	token, err = getToken(forceRefresh)
	if err != nil {
		return zero, err
	}
	return action(token)
}

func (f *Flowpan) resolveDevice(device string) (string, error) {
	device = strings.TrimSpace(device)
	if device == "" {
		device = f.Config().Device
	}
	if device == "" {
		device = core.DefaultDevice
	}
	originalDevice := device
	device = p115.NormalizeLoginDevice(device)
	if _, ok := p115.AvailableDevices[device]; !ok {
		return "", fmt.Errorf("不支持的设备：%s", originalDevice)
	}
	return device, nil
}

func (f *Flowpan) resolveQRCodeLoginDevice(device string) (string, error) {
	device, err := f.resolveDevice(device)
	if err != nil {
		return "", err
	}
	if !p115.SupportsQRCodeLoginDevice(device) {
		name := p115.AvailableDevices[device]
		if name == "" {
			name = device
		}
		return "", fmt.Errorf("115 已不支持 %s 扫码登录，请选择小程序、安卓、鸿蒙、iOS 或 iPad", name)
	}
	return device, nil
}

func (f *Flowpan) displayPath(target string, entry p115.Entry) string {
	target = strings.TrimSpace(target)
	if target == "" || target == "0" {
		return "/"
	}
	if strings.HasPrefix(target, "/") {
		return p115.CleanPath(target)
	}
	if _, err := strconv.ParseInt(target, 10, 64); err == nil && entry.Name != "" {
		return "/" + entry.Name
	}
	return target
}

func attachPaths(basePath string, items []p115.Entry) []p115.Entry {
	basePath = p115.CleanPath(basePath)
	for index := range items {
		if basePath == "/" {
			items[index].Path = "/" + items[index].Name
		} else {
			items[index].Path = basePath + "/" + items[index].Name
		}
	}
	return items
}

func openInBrowser(rawURL string) error {
	var cmd *exec.Cmd
	switch p115.RuntimeGOOS() {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	case "darwin":
		cmd = exec.Command("open", rawURL)
	default:
		cmd = exec.Command("xdg-open", rawURL)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Start()
}
