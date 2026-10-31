package p115

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var AvailableDevices = map[string]string{
	"alipaymini": "115生活_支付宝小程序",
	"android":    "115生活_安卓端",
	"harmony":    "115生活_鸿蒙端",
	"ios":        "115生活_苹果端",
	"ipad":       "115生活_苹果平板端",
	"os_linux":   "115生活_Linux端",
	"os_mac":     "115生活_macOS端",
	"os_windows": "115生活_Windows端",
}

var loginDeviceAliases = map[string]string{
	"115android": "android",
	"115ios":     "ios",
	"115ipad":    "ipad",
	"apple_tv":   "ipad",
	"desktop":    "os_windows",
	"linux":      "os_linux",
	"mac":        "os_mac",
	"qandroid":   "android",
	"qios":       "ios",
	"qipad":      "ipad",
	"tv":         "android",
	"web":        "alipaymini",
	"wechatmini": "alipaymini",
	"win":        "os_windows",
	"windows":    "os_windows",
}

var unsupportedQRCodeLoginDevices = map[string]struct{}{
	"os_linux":   {},
	"os_mac":     {},
	"os_windows": {},
}

func NormalizeLoginDevice(device string) string {
	device = strings.TrimSpace(device)
	if device == "" {
		return ""
	}
	if _, ok := AvailableDevices[device]; ok {
		return device
	}
	return loginDeviceAliases[device]
}

func SupportsQRCodeLoginDevice(device string) bool {
	device = NormalizeLoginDevice(device)
	if device == "" {
		return false
	}
	if _, ok := AvailableDevices[device]; !ok {
		return false
	}
	_, unsupported := unsupportedQRCodeLoginDevices[device]
	return !unsupported
}

var pickcodeToIDTables = map[string]string{
	"a":  "fuln1ytpj3smg8d5a094qh7cxkbi62zvewro",
	"b":  "sk721n9a0emlfpcrzbqdw3gjh6ty5xui48vo",
	"c":  "ywcz3hite6f1j0guoakvdb2ns7p8qr9ml5x4",
	"d":  "rq2vl5o7wsken9u8tp4jg3zbyc6xmhifd01a",
	"e":  "ljm9eqbcfhw7ktv3x1dgp5ua8y6s4znr2io0",
	"fa": "fumk0ytpj3sng8d5a194qh7cxlbi62zvewro",
	"fb": "sk732o9a1enmfpcrzbqdw4gjh6ty5xui08vl",
	"fc": "ywcz6hite9f4j3gup2kvdb5osal0qr1nm8x7",
	"fd": "on6vl0r2wpkeq9u3ts8jg7zbyc1xmhifd45a",
	"fe": "ljm0es2cfhwakqv6x4dgp8r1by9u7znt5io3",
}

var lifeBehaviorNames = map[int]string{
	1:  "upload_image_file",
	2:  "upload_file",
	3:  "star_image",
	4:  "star_file",
	5:  "move_image_file",
	6:  "move_file",
	7:  "browse_image",
	8:  "browse_video",
	9:  "browse_audio",
	10: "browse_document",
	14: "receive_files",
	17: "new_folder",
	18: "copy_folder",
	19: "folder_label",
	20: "folder_rename",
	22: "delete_file",
	23: "copy_file",
	24: "file_rename",
}

var (
	webAPIThrottle      apiThrottle
	sharedHTTPTransport = newHTTPTransport()
	fallbackDNSResolver = newFallbackDNSResolver()
)

type apiThrottle struct {
	mu   sync.Mutex
	last time.Time
}

const (
	qrCodeBaseURL                      = "https://qrcodeapi.115.com"
	passportAPIBaseURL                 = "https://passportapi.115.com"
	webAPIBaseURL                      = "https://webapi.115.com"
	openAPIBaseURL                     = "https://proapi.115.com"
	webDownloadFilesURL                = webAPIBaseURL + "/files/downfiles"
	webDownloadFoldersURL              = webAPIBaseURL + "/files/downfolders"
	cookieDownloadURL                  = openAPIBaseURL + "/android/2.0/ufile/download"
	defaultListLimit                   = 1150
	webFileSkimBatchSize               = 1000
	webFileSkimMinSplitBatchSize       = 32
	p115DefaultDNSLookupTimeout        = 4 * time.Second
	p115ResolvedDialTimeout            = 12 * time.Second
	p115FallbackDNSTimeout             = 8 * time.Second
	p115FallbackDNSServerTimeout       = 3 * time.Second
	openFileListLimit                  = 150
	openListCacheTTL                   = 5 * time.Minute
	openSearchWindowLimit              = 10000
	defaultCodeVerifier                = "0000000000000000000000000000000000000000000000000000000000000000"
	p115JSONResponseLimit        int64 = 8 << 20
	p115XMLResponseLimit         int64 = 1 << 20
)

type Client struct {
	metadataInitMu             sync.Mutex
	metadata                   *metadataRequests
	httpClient                 *http.Client
	requestMu                  sync.Mutex
	lastRequest                time.Time
	apiWaitTime                time.Duration
	logf                       func(string, ...any)
	statsLabel                 string
	skipThrottle               bool
	uploadTokenMu              sync.Mutex
	uploadToken                openUploadToken
	uploadTokenExpiresAt       time.Time
	openUploadTokenMu          sync.Mutex
	openUploadTokenCache       openUploadToken
	openUploadAccessToken      string
	openUploadTokenCacheExpiry time.Time
	openListCacheInitMu        sync.Mutex
	openListCache              *openListCacheStore
	openInfoCacheInitMu        sync.Mutex
	openInfoCache              *openInfoCacheStore
	cookieListCacheInitMu      sync.Mutex
	cookieListCache            *openListCacheStore
	cookieDirIDCacheInitMu     sync.Mutex
	cookieDirIDCache           *cookieDirIDCacheStore
	bridgeUploadTokenMu        sync.Mutex
	bridgeUploadTokens         map[string]cookieBridgeUploadToken
	openBridgeUploadMu         sync.Mutex
	openBridgeUploadTokens     map[string]openBridgeUploadToken
	bridgeSessionMu            sync.Mutex
	cookieBridgeSessions       map[string]cookieBridgeUploadSession
	openBridgeSessions         map[string]openBridgeUploadSession
}

type cookieBridgeUploadToken struct {
	token     openUploadToken
	expiresAt time.Time
}

type openBridgeUploadToken struct {
	token     openUploadToken
	expiresAt time.Time
}

type cookieBridgeUploadSession struct {
	session   CookieUploadBridgeSession
	expiresAt time.Time
}

type openBridgeUploadSession struct {
	session   OpenUploadBridgeSession
	expiresAt time.Time
}

type QRToken struct {
	UID    string
	Time   int64
	Sign   string
	QRCode string
}

type OpenToken struct {
	AppID        int64
	AccessToken  string
	RefreshToken string
}

type APIError struct {
	Code     int64
	Message  string
	Response map[string]any
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code != 0 && e.Message != "" {
		return fmt.Sprintf("code=%d: %s", e.Code, e.Message)
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Code != 0 {
		return fmt.Sprintf("code=%d", e.Code)
	}
	return fmt.Sprintf("接口返回失败：%v", e.Response)
}

type LoginInfo struct {
	UserID    int64
	UserName  string
	SizeUsed  string
	SizeTotal string
}

type LifeEvent struct {
	ID           int64
	Type         int
	EventName    string
	FileID       int64
	ParentID     int64
	FileName     string
	Pickcode     string
	SHA1         string
	Size         int64
	UpdateTime   int64
	FileCategory int
}

type Entry struct {
	ID         int64  `json:"id"`
	ParentID   int64  `json:"parent_id"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	IsDir      bool   `json:"is_dir"`
	Star       bool   `json:"star,omitempty"`
	Pickcode   string `json:"pickcode"`
	Size       int64  `json:"size"`
	SHA1       string `json:"sha1"`
	UpdateTime int64  `json:"update_time,omitempty"`
	PlayLong   int64  `json:"play_long,omitempty"`
}

type listResult struct {
	Items []Entry
	Count int
}

type openListCacheEntry struct {
	items     []Entry
	expiresAt time.Time
}

type openListCacheStore struct {
	sync.Mutex
	values map[string]openListCacheEntry
}

type openInfoCacheEntry struct {
	entry     Entry
	expiresAt time.Time
}

type openInfoCacheStore struct {
	sync.Mutex
	values map[string]openInfoCacheEntry
}

type cookieDirIDCacheEntry struct {
	id        int64
	expiresAt time.Time
}

type cookieDirIDCacheStore struct {
	sync.Mutex
	values map[string]cookieDirIDCacheEntry
}

func NewClient() (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &Client{
		httpClient:      newHTTPClient(jar),
		apiWaitTime:     time.Second,
		statsLabel:      defaultAPIStatsAccount,
		openListCache:   &openListCacheStore{values: map[string]openListCacheEntry{}},
		openInfoCache:   &openInfoCacheStore{values: map[string]openInfoCacheEntry{}},
		cookieListCache: &openListCacheStore{values: map[string]openListCacheEntry{}},
		cookieDirIDCache: &cookieDirIDCacheStore{
			values: map[string]cookieDirIDCacheEntry{},
		},
	}, nil
}

func newHTTPClient(jar http.CookieJar) *http.Client {
	return &http.Client{
		Jar:       jar,
		Timeout:   30 * time.Second,
		Transport: sharedHTTPTransport,
	}
}

func newHTTPTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialContextWithDNSFallback,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       30 * time.Minute,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
}

func dialContextWithDNSFallback(ctx context.Context, network string, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || shouldUseDefaultDialerOnly(host) {
		return defaultNetworkDialer().DialContext(ctx, network, address)
	}

	addrs, err := lookupIPAddrsWithTimeout(ctx, net.DefaultResolver, host, p115DefaultDNSLookupTimeout)
	if err != nil && shouldRetryDNSWithFallback(err) && ctx.Err() == nil {
		fallbackAddrs, fallbackErr := lookupIPAddrsWithTimeout(ctx, fallbackDNSResolver, host, p115FallbackDNSTimeout)
		if fallbackErr == nil {
			addrs = fallbackAddrs
			err = nil
		} else {
			return nil, fmt.Errorf("DNS 解析失败 default=%v fallback=%w", err, fallbackErr)
		}
	}
	if err != nil {
		return nil, err
	}
	return dialResolvedIPAddrs(ctx, network, addrs, port)
}

func defaultNetworkDialer() *net.Dialer {
	return &net.Dialer{
		Timeout:   p115ResolvedDialTimeout,
		KeepAlive: 30 * time.Second,
	}
}

func lookupIPAddrsWithTimeout(ctx context.Context, resolver *net.Resolver, host string, timeout time.Duration) ([]net.IPAddr, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	addrs, err := resolver.LookupIPAddr(lookupCtx, host)
	if err != nil {
		return nil, err
	}
	return preferIPv4Addrs(addrs), nil
}

func dialResolvedIPAddrs(ctx context.Context, network string, addrs []net.IPAddr, port string) (net.Conn, error) {
	if len(addrs) == 0 {
		return nil, errors.New("DNS 解析结果为空")
	}
	dialer := defaultNetworkDialer()
	var lastErr error
	for _, addr := range addrs {
		target := net.JoinHostPort(addr.IP.String(), port)
		conn, err := dialer.DialContext(ctx, network, target)
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	if lastErr == nil {
		lastErr = ctx.Err()
	}
	if lastErr == nil {
		lastErr = errors.New("连接失败")
	}
	return nil, lastErr
}

func newFallbackDNSResolver() *net.Resolver {
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network string, _ string) (net.Conn, error) {
			var lastErr error
			for _, server := range []string{"223.5.5.5:53", "119.29.29.29:53", "114.114.114.114:53", "1.1.1.1:53"} {
				dialCtx, cancel := context.WithTimeout(ctx, p115FallbackDNSServerTimeout)
				conn, err := (&net.Dialer{}).DialContext(dialCtx, network, server)
				cancel()
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			if lastErr == nil {
				lastErr = errors.New("DNS 服务器不可用")
			}
			return nil, lastErr
		},
	}
}

func preferIPv4Addrs(addrs []net.IPAddr) []net.IPAddr {
	out := append([]net.IPAddr(nil), addrs...)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].IP.To4() != nil && out[j].IP.To4() == nil
	})
	return out
}

func shouldUseDefaultDialerOnly(host string) bool {
	if host == "" {
		return true
	}
	if net.ParseIP(strings.Trim(host, "[]")) != nil {
		return true
	}
	lower := strings.ToLower(strings.Trim(host, "[]"))
	return lower == "localhost" || strings.HasSuffix(lower, ".local")
}

func shouldRetryDNSWithFallback(err error) bool {
	if err == nil {
		return false
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "lookup") ||
		strings.Contains(text, ":53") ||
		strings.Contains(text, "no such host") ||
		strings.Contains(text, "server misbehaving") ||
		strings.Contains(text, "temporary failure in name resolution")
}

func (c *Client) LoginQRCodeToken(ctx context.Context, device string) (QRToken, error) {
	app, _, err := normalizeLoginApp(device)
	if err != nil {
		return QRToken{}, err
	}
	return c.loginQRCodeTokenApp(ctx, app)
}

func (c *Client) loginQRCodeTokenApp(ctx context.Context, app string) (QRToken, error) {
	app = strings.TrimSpace(app)
	if app == "" {
		return QRToken{}, errors.New("登录设备不能为空")
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, qrCodeBaseURL+"/api/1.0/"+app+"/1.0/token/", nil, nil, nil)
	if err != nil {
		return QRToken{}, err
	}
	if err := checkResponse(resp); err != nil {
		return QRToken{}, err
	}
	data, err := getMap(resp, "data")
	if err != nil {
		return QRToken{}, err
	}
	token := QRToken{
		UID:    stringValue(data, "uid"),
		Time:   int64Value(data, "time"),
		Sign:   stringValue(data, "sign"),
		QRCode: stringValue(data, "qrcode"),
	}
	if token.QRCode == "" && token.UID != "" {
		token.QRCode = "https://115.com/scan/dg-" + token.UID
	}
	return token, nil
}

func (c *Client) OpenQRCodeToken(ctx context.Context, appID int64) (QRToken, error) {
	return c.OpenQRCodeTokenWithBaseURL(ctx, appID, passportAPIBaseURL)
}

func (c *Client) OpenQRCodeTokenWithBaseURL(ctx context.Context, appID int64, baseURL string) (QRToken, error) {
	form := url.Values{
		"client_id":             {strconv.FormatInt(appID, 10)},
		"code_challenge":        {openCodeChallenge(defaultCodeVerifier)},
		"code_challenge_method": {"sha256"},
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, baseURL+"/open/authDeviceCode", nil, form, nil)
	if err != nil {
		return QRToken{}, err
	}
	if err := checkResponse(resp); err != nil {
		return QRToken{}, err
	}
	data, err := getMap(resp, "data")
	if err != nil {
		return QRToken{}, err
	}
	token := QRToken{
		UID:    stringValue(data, "uid"),
		Time:   int64Value(data, "time"),
		Sign:   stringValue(data, "sign"),
		QRCode: stringValue(data, "qrcode"),
	}
	if token.QRCode == "" && token.UID != "" {
		token.QRCode = "https://115.com/scan/dg-" + token.UID
	}
	return token, nil
}

func (c *Client) LoginQRCodeScan(ctx context.Context, uid string) (map[string]any, error) {
	return c.LoginQRCodeScanWithBaseURL(ctx, uid, qrCodeBaseURL)
}

func (c *Client) LoginQRCodeScanWithBaseURL(ctx context.Context, uid string, baseURL string) (map[string]any, error) {
	query := url.Values{"uid": {uid}}
	return c.requestJSON(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/2.0/prompt.php", query, nil, nil)
}

func (c *Client) LoginQRCodeScanConfirm(ctx context.Context, uid string, key string) error {
	return c.LoginQRCodeScanConfirmWithBaseURL(ctx, uid, key, qrCodeBaseURL)
}

func (c *Client) LoginQRCodeScanConfirmWithBaseURL(ctx context.Context, uid string, key string, baseURL string) error {
	query := url.Values{"uid": {uid}, "key": {key}, "client": {"0"}}
	resp, err := c.requestJSON(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/2.0/slogin.php", query, nil, nil)
	if err != nil {
		return err
	}
	return checkResponse(resp)
}

func (c *Client) LoginQRCodeAccessTokenOpen(ctx context.Context, uid string) (OpenToken, error) {
	return c.LoginQRCodeAccessTokenOpenWithBaseURL(ctx, uid, passportAPIBaseURL)
}

func (c *Client) LoginQRCodeAccessTokenOpenWithBaseURL(ctx context.Context, uid string, baseURL string) (OpenToken, error) {
	form := url.Values{
		"uid":           {uid},
		"code_verifier": {defaultCodeVerifier},
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/open/deviceCodeToToken", nil, form, nil)
	if err != nil {
		return OpenToken{}, err
	}
	if err := checkResponse(resp); err != nil {
		return OpenToken{}, err
	}
	data, err := getMap(resp, "data")
	if err != nil {
		return OpenToken{}, err
	}
	return OpenToken{
		AccessToken:  stringValue(data, "access_token"),
		RefreshToken: stringValue(data, "refresh_token"),
	}, nil
}

func (c *Client) CheckQRCodeStatus(ctx context.Context, token QRToken) (int, string, error) {
	query := url.Values{
		"uid":  {token.UID},
		"time": {strconv.FormatInt(token.Time, 10)},
		"sign": {token.Sign},
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, qrCodeBaseURL+"/get/status/", query, nil, nil)
	if err != nil {
		return 0, "", err
	}
	data, err := getMap(resp, "data")
	if err != nil {
		return 0, "", err
	}
	return int(int64Value(data, "status")), FirstString(data, "msg", "message"), nil
}

func (c *Client) PollQRCodeStatus(ctx context.Context, token QRToken, onStatus func(int)) error {
	lastStatus := 9999
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		status, _, err := c.CheckQRCodeStatus(ctx, token)
		if err == nil {
			if status != lastStatus && onStatus != nil {
				onStatus(status)
				lastStatus = status
			}
			switch status {
			case 2:
				return nil
			case -1:
				return errors.New("二维码已过期")
			case -2:
				return errors.New("二维码已取消")
			}
		}
		time.Sleep(2 * time.Second)
	}
}

func (c *Client) CompleteDeviceLogin(ctx context.Context, uid string, device string) (string, error) {
	app, userAgent, err := normalizeLoginApp(device)
	if err != nil {
		return "", err
	}
	form := url.Values{"account": {uid}}
	headers := map[string]string{}
	if userAgent != "" {
		headers["User-Agent"] = userAgent
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, qrCodeBaseURL+"/app/1.0/"+app+"/1.0/login/qrcode/", nil, form, headers)
	if err != nil {
		return "", err
	}
	if err := checkResponse(resp); err != nil {
		return "", err
	}
	data, err := getMap(resp, "data")
	if err != nil {
		return "", err
	}
	cookieText := cookieTextFromValue(data["cookie"])
	if cookieText == "" {
		return "", errors.New("登录成功，但未返回 cookies")
	}
	if err := c.LoadCookieString(cookieText); err != nil {
		return "", err
	}
	return c.SaveCookieString(), nil
}

func (c *Client) CompleteOpenLogin(ctx context.Context, appID int64, uid string) (OpenToken, error) {
	form := url.Values{
		"uid":           {uid},
		"code_verifier": {defaultCodeVerifier},
	}
	resp, err := c.requestJSON(ctx, http.MethodPost, passportAPIBaseURL+"/open/deviceCodeToToken", nil, form, nil)
	if err != nil {
		return OpenToken{}, err
	}
	if err := checkResponse(resp); err != nil {
		return OpenToken{}, err
	}
	data, err := getMap(resp, "data")
	if err != nil {
		return OpenToken{}, err
	}
	return OpenToken{
		AppID:        appID,
		AccessToken:  stringValue(data, "access_token"),
		RefreshToken: stringValue(data, "refresh_token"),
	}, nil
}

func (c *Client) RefreshOpenToken(ctx context.Context, appID int64, refreshToken string) (OpenToken, error) {
	form := url.Values{"refresh_token": {refreshToken}}
	resp, err := c.requestJSON(ctx, http.MethodPost, passportAPIBaseURL+"/open/refreshToken", nil, form, nil)
	if err != nil {
		return OpenToken{}, err
	}
	if err := checkResponse(resp); err != nil {
		return OpenToken{}, err
	}
	data, err := getMap(resp, "data")
	if err != nil {
		return OpenToken{}, err
	}
	return OpenToken{
		AppID:        appID,
		AccessToken:  stringValue(data, "access_token"),
		RefreshToken: stringValue(data, "refresh_token"),
	}, nil
}

func openCodeChallenge(codeVerifier string) string {
	sum := sha256.Sum256([]byte(codeVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (c *Client) LoginInfo(ctx context.Context) (LoginInfo, error) {
	type loginInfoSizeResult struct {
		used  string
		total string
	}
	sizeCh := make(chan loginInfoSizeResult, 1)
	go func() {
		var result loginInfoSizeResult
		spaceResp, err := c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/files/index_info", url.Values{"count_space_nums": {"0"}}, nil, nil)
		if err == nil {
			result.used, result.total = loginInfoSpaceUsage(spaceResp)
		}
		sizeCh <- result
	}()

	query := url.Values{
		"ct": {"ajax"},
		"ac": {"nav"},
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, "https://my.115.com/", query, nil, nil)
	if err != nil {
		return LoginInfo{}, err
	}
	data := loginInfoData(resp)

	var sizeUsed, sizeTotal string
	select {
	case size := <-sizeCh:
		sizeUsed, sizeTotal = size.used, size.total
	case <-time.After(350 * time.Millisecond):
	}

	return LoginInfo{
		UserID: firstInt64(data, "user_id", "uid", "id"),
		UserName: FirstString(
			data,
			"user_name",
			"nick_name",
			"nickname",
		),
		SizeUsed:  sizeUsed,
		SizeTotal: sizeTotal,
	}, nil
}

func (c *Client) LifeEventsSince(ctx context.Context, fromID int64, fromTime int64) ([]LifeEvent, int64, int64, error) {
	offset := 0
	limit := 1000
	seenEventIDs := map[int64]bool{}
	events := make([]LifeEvent, 0, 64)
	lastEventID := fromID
	lastEventTime := fromTime
	for {
		page, count, err := c.RecentLifeOperations(ctx, limit, offset)
		if err != nil {
			return nil, lastEventID, lastEventTime, err
		}
		if len(page) == 0 {
			break
		}
		stop := false
		for _, event := range page {
			// The event ID is the primary cursor. A delayed event can have an
			// older timestamp, so do not let the secondary time cursor hide it.
			if fromID > 0 && event.ID > 0 {
				if event.ID <= fromID {
					stop = true
					break
				}
			} else if fromTime > 0 && event.UpdateTime > 0 && event.UpdateTime < fromTime {
				stop = true
				break
			}
			if event.ID == 0 || seenEventIDs[event.ID] {
				continue
			}
			seenEventIDs[event.ID] = true
			events = append(events, event)
			if event.ID > lastEventID {
				lastEventID = event.ID
			}
			if event.UpdateTime > lastEventTime {
				lastEventTime = event.UpdateTime
			}
		}
		if stop {
			break
		}
		offset += len(page)
		if count > 0 && offset >= count {
			break
		}
	}
	return events, lastEventID, lastEventTime, nil
}

// RecentLifeOperations exposes the paged operation feed used by incremental
// sync, so diagnostics can inspect the same source without a second parser.
func (c *Client) RecentLifeOperations(ctx context.Context, limit int, offset int) ([]LifeEvent, int, error) {
	return c.lifeBehaviorDetailPage(ctx, limit, offset)
}

func (c *Client) LatestLifeEvent(ctx context.Context) (LifeEvent, bool, error) {
	events, _, err := c.lifeBehaviorDetailPage(ctx, 1, 0)
	if err != nil {
		return LifeEvent{}, false, err
	}
	if len(events) == 0 {
		return LifeEvent{}, false, nil
	}
	return events[0], true, nil
}

func (c *Client) WebDirID(ctx context.Context, targetPath string) (int64, error) {
	normalized := normalize115Path(targetPath)
	if id, ok := c.cachedCookieDirID("web", normalized); ok {
		return id, nil
	}
	query := url.Values{"path": {normalized}}
	resp, err := c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/files/getid", query, nil, nil)
	if err != nil {
		return 0, apiCallError(http.MethodGet, webAPIBaseURL+"/files/getid", query, nil, err)
	}
	if err := checkResponse(resp); err != nil {
		return 0, apiCallError(http.MethodGet, webAPIBaseURL+"/files/getid", query, nil, err)
	}
	id := int64Value(resp, "id")
	if id == 0 {
		return 0, fmt.Errorf("未找到目录：%s", targetPath)
	}
	c.cacheCookieDirID("web", normalized, id)
	return id, nil
}

func (c *Client) AppDirID(ctx context.Context, device string, targetPath string) (int64, error) {
	endpoints, err := appAPIEndpointCandidatesForDevice(device)
	if err != nil {
		return 0, err
	}
	normalized := normalize115Path(targetPath)
	cacheScope := "app:" + NormalizeLoginDevice(device)
	if cacheScope == "app:" {
		cacheScope = "app:" + strings.TrimSpace(device)
	}
	if id, ok := c.cachedCookieDirID(cacheScope, normalized); ok {
		return id, nil
	}
	query := url.Values{"path": {normalized}}
	var lastErr error
	for index, endpoint := range endpoints {
		resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/"+endpoint.App+"/files/getid", query, nil, endpoint.Headers)
		if err == nil {
			if err = checkResponse(resp); err == nil {
				id := int64Value(resp, "id")
				if id == 0 {
					return 0, fmt.Errorf("未找到目录：%s", targetPath)
				}
				c.cacheCookieDirID(cacheScope, normalized, id)
				return id, nil
			}
		}
		lastErr = err
		if !shouldRetryAppAPIEndpoint(err, index, len(endpoints)) {
			return 0, err
		}
		c.log("[115][app-api] getid failed device=%s app=%s err=%v; retry app=%s", NormalizeLoginDevice(device), endpoint.App, err, endpoints[index+1].App)
	}
	return 0, lastErr
}

func (c *Client) loadLifeBehaviorDetailPage(ctx context.Context, limit int, offset int) ([]LifeEvent, int, error) {
	query := url.Values{
		"limit":  {strconv.Itoa(limit)},
		"offset": {strconv.Itoa(offset)},
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/ios/behavior/detail", query, nil, nil)
	if err != nil {
		resp, err = c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/behavior/detail", query, nil, nil)
	}
	if err != nil {
		return nil, 0, err
	}
	if err := checkResponse(resp); err != nil {
		return nil, 0, err
	}
	data, err := getMap(resp, "data")
	if err != nil {
		return nil, 0, err
	}
	list, err := getList(data, "list")
	if err != nil {
		return nil, 0, err
	}
	events := make([]LifeEvent, 0, len(list))
	for _, item := range list {
		events = append(events, normalizeLifeEvent(item))
	}
	return events, int(firstInt64(data, "count", "total")), nil
}

func (c *Client) WebInfoByID(ctx context.Context, id int64) (Entry, error) {
	query := url.Values{"cid": {strconv.FormatInt(id, 10)}}
	resp, err := c.requestJSON(ctx, http.MethodGet, webAPIBaseURL+"/category/get", query, nil, nil)
	if err != nil {
		return Entry{}, apiCallError(http.MethodGet, webAPIBaseURL+"/category/get", query, nil, err)
	}
	if err := checkResponse(resp); err != nil {
		return Entry{}, apiCallError(http.MethodGet, webAPIBaseURL+"/category/get", query, nil, err)
	}
	entry, err := normalizeInfoEnvelope(resp)
	if err != nil {
		return Entry{}, err
	}
	if entry.ID == 0 {
		entry.ID = id
	}
	return entry, nil
}

func (c *Client) OpenInfo(ctx context.Context, token string, target string, fileID int64) (Entry, error) {
	query := url.Values{}
	normalizedTarget := ""
	if target != "" {
		normalizedTarget = normalize115Path(target)
		if entry, ok := c.cachedOpenInfo(token, normalizedTarget, 0); ok {
			return entry, nil
		}
		query.Set("path", normalizedTarget)
	} else {
		if entry, ok := c.cachedOpenInfo(token, "", fileID); ok {
			return entry, nil
		}
		query.Set("file_id", strconv.FormatInt(fileID, 10))
	}
	headers := map[string]string{"Authorization": "Bearer " + token}
	resp, err := c.requestJSON(ctx, http.MethodGet, openAPIBaseURL+"/open/folder/get_info", query, nil, headers)
	if err != nil {
		return Entry{}, err
	}
	if err := checkResponse(resp); err != nil {
		return Entry{}, err
	}
	entry, err := normalizeInfoEnvelope(resp)
	if err != nil {
		return Entry{}, err
	}
	if entry.ID == 0 {
		if fileID > 0 && (entry.Name != "" || entry.Pickcode != "") {
			entry.ID = fileID
		} else if fileID > 0 {
			return Entry{}, fmt.Errorf("OpenAPI 未找到目标：%d", fileID)
		} else {
			return Entry{}, fmt.Errorf("OpenAPI 未找到目标：%s", target)
		}
	}
	c.cacheOpenInfo(token, normalizedTarget, fileID, entry)
	return entry, nil
}

func (c *Client) WebListAll(ctx context.Context, cid int64) ([]Entry, error) {
	if items, ok := c.cachedCookieListAll("web", cid); ok {
		return items, nil
	}
	items, err := c.listAll(ctx, webAPIBaseURL+"/files", cid, nil)
	if err != nil {
		return nil, err
	}
	c.cacheCookieListAll("web", cid, items)
	return items, nil
}

func (c *Client) AppListAll(ctx context.Context, device string, cid int64) ([]Entry, error) {
	endpoints, err := appAPIEndpointCandidatesForDevice(device)
	if err != nil {
		return nil, err
	}
	cacheScope := "app:" + NormalizeLoginDevice(device)
	if cacheScope == "app:" {
		cacheScope = "app:" + strings.TrimSpace(device)
	}
	if items, ok := c.cachedCookieListAll(cacheScope, cid); ok {
		return items, nil
	}
	var lastErr error
	for index, endpoint := range endpoints {
		items, err := c.listAll(ctx, openAPIBaseURL+"/"+endpoint.App+"/files", cid, endpoint.Headers)
		if err == nil {
			c.cacheCookieListAll(cacheScope, cid, items)
			return items, nil
		}
		lastErr = err
		if !shouldRetryAppAPIEndpoint(err, index, len(endpoints)) {
			return nil, err
		}
		c.log("[115][app-api] list failed device=%s app=%s cid=%d err=%v; retry app=%s", NormalizeLoginDevice(device), endpoint.App, cid, err, endpoints[index+1].App)
	}
	return nil, lastErr
}

func (c *Client) WebListPage(ctx context.Context, cid int64, limit int, offset int) ([]Entry, int, error) {
	if limit <= 0 || limit > defaultListLimit {
		limit = defaultListLimit
	}
	if offset < 0 {
		offset = 0
	}
	result, err := c.listPage(ctx, webAPIBaseURL+"/files", cid, limit, offset, nil)
	if err != nil {
		return nil, 0, err
	}
	return result.Items, result.Count, nil
}

func (c *Client) OpenListAll(ctx context.Context, token string, cid int64) ([]Entry, error) {
	if items, ok := c.cachedOpenListAll(token, cid); ok {
		return items, nil
	}
	offset := 0
	var items []Entry
	for {
		page, err := c.OpenListPage(ctx, token, cid, offset, openFileListLimit)
		if err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
		offset += len(page.Items)
		if len(page.Items) == 0 || len(page.Items) < openFileListLimit {
			break
		}
		if page.Total > 0 && offset >= page.Total {
			break
		}
	}
	c.cacheOpenListAll(token, cid, items)
	return items, nil
}

func (c *Client) cachedOpenListAll(token string, cid int64) ([]Entry, bool) {
	if c == nil {
		return nil, false
	}
	store := c.ensureOpenListCache()
	key := openListCacheKey(token, cid)
	now := time.Now()
	store.Lock()
	defer store.Unlock()
	entry, ok := store.values[key]
	if !ok {
		return nil, false
	}
	if !now.Before(entry.expiresAt) {
		delete(store.values, key)
		return nil, false
	}
	return append([]Entry(nil), entry.items...), true
}

func (c *Client) cacheOpenListAll(token string, cid int64, items []Entry) {
	if c == nil {
		return
	}
	store := c.ensureOpenListCache()
	key := openListCacheKey(token, cid)
	store.Lock()
	store.values[key] = openListCacheEntry{
		items:     append([]Entry(nil), items...),
		expiresAt: time.Now().Add(openListCacheTTL),
	}
	store.Unlock()
}

func (c *Client) clearOpenListCache() {
	if c == nil {
		return
	}
	store := c.ensureOpenListCache()
	store.Lock()
	store.values = map[string]openListCacheEntry{}
	store.Unlock()
	c.clearOpenInfoCache()
}

func (c *Client) clearOpenListCacheCID(cid int64) {
	if c == nil {
		return
	}
	store := c.ensureOpenListCache()
	suffix := "\x00" + strconv.FormatInt(cid, 10)
	store.Lock()
	for key := range store.values {
		if strings.HasSuffix(key, suffix) {
			delete(store.values, key)
		}
	}
	store.Unlock()
}

func (c *Client) ensureOpenListCache() *openListCacheStore {
	if c.openListCache != nil {
		return c.openListCache
	}
	c.openListCacheInitMu.Lock()
	defer c.openListCacheInitMu.Unlock()
	if c.openListCache != nil {
		return c.openListCache
	}
	c.openListCache = &openListCacheStore{values: map[string]openListCacheEntry{}}
	return c.openListCache
}

func openListCacheKey(token string, cid int64) string {
	return openRedirectCacheScope(token) + "\x00" + strconv.FormatInt(cid, 10)
}

func (c *Client) cachedOpenInfo(token string, target string, fileID int64) (Entry, bool) {
	if c == nil {
		return Entry{}, false
	}
	store := c.ensureOpenInfoCache()
	key := openInfoCacheKey(token, target, fileID)
	now := time.Now()
	store.Lock()
	defer store.Unlock()
	entry, ok := store.values[key]
	if !ok {
		return Entry{}, false
	}
	if !now.Before(entry.expiresAt) {
		delete(store.values, key)
		return Entry{}, false
	}
	return entry.entry, true
}

func (c *Client) cacheOpenInfo(token string, target string, fileID int64, entry Entry) {
	if c == nil || entry.ID == 0 {
		return
	}
	store := c.ensureOpenInfoCache()
	key := openInfoCacheKey(token, target, fileID)
	store.Lock()
	store.values[key] = openInfoCacheEntry{
		entry:     entry,
		expiresAt: time.Now().Add(openListCacheTTL),
	}
	store.Unlock()
}

func (c *Client) clearOpenInfoCache() {
	if c == nil {
		return
	}
	store := c.ensureOpenInfoCache()
	store.Lock()
	store.values = map[string]openInfoCacheEntry{}
	store.Unlock()
}

func (c *Client) ensureOpenInfoCache() *openInfoCacheStore {
	if c.openInfoCache != nil {
		return c.openInfoCache
	}
	c.openInfoCacheInitMu.Lock()
	defer c.openInfoCacheInitMu.Unlock()
	if c.openInfoCache != nil {
		return c.openInfoCache
	}
	c.openInfoCache = &openInfoCacheStore{values: map[string]openInfoCacheEntry{}}
	return c.openInfoCache
}

func openInfoCacheKey(token string, target string, fileID int64) string {
	if strings.TrimSpace(target) != "" {
		return openRedirectCacheScope(token) + "\x00path\x00" + normalize115Path(target)
	}
	return openRedirectCacheScope(token) + "\x00id\x00" + strconv.FormatInt(fileID, 10)
}

func (c *Client) cachedCookieListAll(scope string, cid int64) ([]Entry, bool) {
	if c == nil {
		return nil, false
	}
	store := c.ensureCookieListCache()
	key := c.cookieListCacheKey(scope, cid)
	now := time.Now()
	store.Lock()
	defer store.Unlock()
	entry, ok := store.values[key]
	if !ok {
		return nil, false
	}
	if !now.Before(entry.expiresAt) {
		delete(store.values, key)
		return nil, false
	}
	return append([]Entry(nil), entry.items...), true
}

func (c *Client) cacheCookieListAll(scope string, cid int64, items []Entry) {
	if c == nil {
		return
	}
	store := c.ensureCookieListCache()
	key := c.cookieListCacheKey(scope, cid)
	store.Lock()
	store.values[key] = openListCacheEntry{
		items:     append([]Entry(nil), items...),
		expiresAt: time.Now().Add(openListCacheTTL),
	}
	store.Unlock()
}

func (c *Client) clearCookieListCache() {
	if c == nil {
		return
	}
	store := c.ensureCookieListCache()
	store.Lock()
	store.values = map[string]openListCacheEntry{}
	store.Unlock()
}

func (c *Client) clearCookieListCacheCID(cid int64) {
	if c == nil {
		return
	}
	suffix := "\x00" + strconv.FormatInt(cid, 10)
	store := c.ensureCookieListCache()
	store.Lock()
	for key := range store.values {
		if strings.HasSuffix(key, suffix) {
			delete(store.values, key)
		}
	}
	store.Unlock()
}

func (c *Client) ensureCookieListCache() *openListCacheStore {
	if c.cookieListCache != nil {
		return c.cookieListCache
	}
	c.cookieListCacheInitMu.Lock()
	defer c.cookieListCacheInitMu.Unlock()
	if c.cookieListCache != nil {
		return c.cookieListCache
	}
	c.cookieListCache = &openListCacheStore{values: map[string]openListCacheEntry{}}
	return c.cookieListCache
}

func (c *Client) cookieListCacheKey(scope string, cid int64) string {
	scope = strings.TrimSpace(scope)
	if scope == "" {
		scope = "web"
	}
	return c.cookieListCredentialScope() + "\x00" + scope + "\x00" + strconv.FormatInt(cid, 10)
}

func (c *Client) cookieListCredentialScope() string {
	if c == nil || c.httpClient == nil || c.httpClient.Jar == nil {
		return "cookie:anonymous"
	}
	return redirectCredentialCacheScope("cookie", c.SaveCookieString())
}

func (c *Client) cachedCookieDirID(scope string, targetPath string) (int64, bool) {
	if c == nil {
		return 0, false
	}
	store := c.ensureCookieDirIDCache()
	key := c.cookieDirIDCacheKey(scope, targetPath)
	now := time.Now()
	store.Lock()
	defer store.Unlock()
	entry, ok := store.values[key]
	if !ok {
		return 0, false
	}
	if !now.Before(entry.expiresAt) {
		delete(store.values, key)
		return 0, false
	}
	return entry.id, true
}

func (c *Client) cacheCookieDirID(scope string, targetPath string, id int64) {
	if c == nil || id <= 0 {
		return
	}
	store := c.ensureCookieDirIDCache()
	key := c.cookieDirIDCacheKey(scope, targetPath)
	store.Lock()
	store.values[key] = cookieDirIDCacheEntry{
		id:        id,
		expiresAt: time.Now().Add(openListCacheTTL),
	}
	store.Unlock()
}

func (c *Client) clearCookieDirIDCache() {
	if c == nil {
		return
	}
	store := c.ensureCookieDirIDCache()
	store.Lock()
	store.values = map[string]cookieDirIDCacheEntry{}
	store.Unlock()
}

func (c *Client) ensureCookieDirIDCache() *cookieDirIDCacheStore {
	if c.cookieDirIDCache != nil {
		return c.cookieDirIDCache
	}
	c.cookieDirIDCacheInitMu.Lock()
	defer c.cookieDirIDCacheInitMu.Unlock()
	if c.cookieDirIDCache != nil {
		return c.cookieDirIDCache
	}
	c.cookieDirIDCache = &cookieDirIDCacheStore{values: map[string]cookieDirIDCacheEntry{}}
	return c.cookieDirIDCache
}

func (c *Client) cookieDirIDCacheKey(scope string, targetPath string) string {
	scope = strings.TrimSpace(scope)
	if scope == "" {
		scope = "web"
	}
	normalized := normalize115Path(targetPath)
	if normalized == "" {
		normalized = "/"
	}
	return c.cookieListCredentialScope() + "\x00" + scope + "\x00" + normalized
}

func (c *Client) webDownloadTree(ctx context.Context, root Entry) ([]Entry, []Entry, error) {
	if !root.IsDir {
		return nil, nil, errors.New("目标不是目录")
	}
	if root.ID == 0 {
		return nil, nil, errors.New("根目录不支持快扫")
	}
	if root.Path == "" {
		root.Path = "/"
	}
	if root.Pickcode == "" {
		info, err := c.WebInfoByID(ctx, root.ID)
		if err != nil {
			return nil, nil, err
		}
		if info.Name != "" {
			root.Name = info.Name
		}
		if info.Pickcode != "" {
			root.Pickcode = info.Pickcode
		}
		if info.ParentID != 0 {
			root.ParentID = info.ParentID
		}
	}
	if root.Pickcode == "" {
		return nil, nil, errors.New("目录缺少 pickcode，无法快扫")
	}
	dirs, err := c.webDownloadFoldersAll(ctx, root.Pickcode)
	if err != nil {
		return nil, nil, err
	}
	files, err := c.webDownloadFilesAll(ctx, root.Pickcode)
	if err != nil {
		return nil, nil, err
	}
	if err := bindDownloadTreePaths(root, dirs, files); err != nil {
		return nil, nil, err
	}
	return dirs, files, nil
}

func (c *Client) OpenDownloadURL(ctx context.Context, token string, pickcode string, userAgent string) (string, error) {
	scope := openRedirectCacheScope(token)
	rawURL, inflight, cached, owner := beginRedirectRequest(scope, pickcode, userAgent)
	if cached {
		c.logDirect("redirect-cache", "cache=hit", pickcode, userAgent)
		return rawURL, nil
	} else if !owner {
		return c.waitRedirectRequest(ctx, "openapi", pickcode, inflight)
	}
	var resultURL string
	var resultErr error
	var started time.Time
	var requested bool
	defer func() {
		if requested {
			c.logDirectResult("openapi", pickcode, started, resultErr)
		}
		finishRedirectRequest(scope, pickcode, userAgent, inflight, resultURL, resultErr)
	}()
	form := url.Values{"pick_code": {pickcode}}
	headers := map[string]string{"Authorization": "Bearer " + token, "User-Agent": userAgent}
	started = time.Now()
	requested = true
	c.logDirect("openapi", "request", pickcode, userAgent)
	resp, err := c.requestJSONMaybeEncrypted(ctx, http.MethodPost, openAPIBaseURL+"/open/ufile/downurl", nil, form, headers)
	if err != nil {
		resultErr = err
		return "", err
	}
	if err := checkResponse(resp); err != nil {
		resultErr = err
		return "", err
	}
	data, err := getMap(resp, "data")
	if err != nil {
		resultErr = err
		return "", err
	}
	for _, value := range data {
		item, ok := value.(map[string]any)
		if !ok {
			continue
		}
		urlData, ok := item["url"].(map[string]any)
		if !ok {
			continue
		}
		if rawURL := FirstString(urlData, "url"); rawURL != "" {
			resultURL = rawURL
			return rawURL, nil
		}
	}
	resultErr = errors.New("未获取到下载地址")
	return "", resultErr
}

func (c *Client) CookieDownloadURL(ctx context.Context, pickcode string, userAgent string) (string, error) {
	return c.cookieDownloadURL(ctx, pickcode, userAgent, false)
}

// CookieDownloadURLFresh skips the short-lived redirect cache so callers that
// can repair a missing file get an authoritative 115 existence check.
func (c *Client) CookieDownloadURLFresh(ctx context.Context, pickcode string, userAgent string) (string, error) {
	return c.cookieDownloadURL(ctx, pickcode, userAgent, true)
}

func (c *Client) cookieDownloadURL(ctx context.Context, pickcode string, userAgent string, forceRefresh bool) (string, error) {
	scope := c.cookieRedirectCacheScope()
	rawURL, inflight, cached, owner := beginRedirectRequestWithOptions(scope, pickcode, userAgent, forceRefresh)
	if cached {
		c.logDirect("redirect-cache", "cache=hit", pickcode, userAgent)
		return rawURL, nil
	} else if !owner {
		return c.waitRedirectRequest(ctx, "cookie", pickcode, inflight)
	}
	var resultURL string
	var resultErr error
	var started time.Time
	var requested bool
	defer func() {
		if requested {
			c.logDirectResult("cookie", pickcode, started, resultErr)
		}
		finishRedirectRequest(scope, pickcode, userAgent, inflight, resultURL, resultErr)
	}()
	started = time.Now()
	requested = true
	c.logDirect("cookie-os_windows", "request", pickcode, userAgent)
	resultURL, resultErr = c.cookieDownloadURLWindows(ctx, pickcode, userAgent)
	if resultErr == nil {
		return resultURL, nil
	}
	if !shouldFallbackCookieDownload(ctx, resultErr) {
		return "", resultErr
	}
	primaryErr := resultErr
	c.log("[115][direct] fallback source=cookie-os_windows target=cookie-android pickcode=%s err=%v", strings.ToLower(strings.TrimSpace(pickcode)), primaryErr)
	c.logDirect("cookie-android", "request", pickcode, userAgent)
	resultURL, resultErr = c.cookieDownloadURLAndroid(ctx, pickcode, userAgent)
	if resultErr == nil {
		return resultURL, nil
	}
	// Android can report a false 50015 for an os_windows session. Keep the
	// primary error authoritative when the two routes disagree.
	resultErr = fmt.Errorf("os_windows 下载接口失败：%w；Android 回退失败：%v", primaryErr, resultErr)
	return "", resultErr
}

func (c *Client) WarmDownloadConnection(ctx context.Context, useOpenAPI bool) error {
	rawURL := cookieDownloadWindowsURL
	if useOpenAPI {
		rawURL = openAPIBaseURL + "/open/ufile/downurl"
	}
	return c.warmHTTPConnection(ctx, rawURL)
}

func (c *Client) warmHTTPConnection(ctx context.Context, rawURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Connection", "keep-alive")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if parsed, parseErr := url.Parse(rawURL); parseErr == nil {
		req.Header.Set("Referer", parsed.Scheme+"://"+parsed.Host)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= http.StatusInternalServerError {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func downloadURLFromPayload(source map[string]any) string {
	for _, key := range []string{"file_url", "url", "download_url", "file_url_302", "pick_code_url"} {
		if rawURL := stringValue(source, key); isHTTPDownloadURL(rawURL) {
			return rawURL
		}
	}
	for _, value := range source {
		switch typed := value.(type) {
		case map[string]any:
			if rawURL := downloadURLFromPayload(typed); rawURL != "" {
				return rawURL
			}
		case []any:
			for _, item := range typed {
				child, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if rawURL := downloadURLFromPayload(child); rawURL != "" {
					return rawURL
				}
			}
		}
	}
	return ""
}

func (c *Client) FindByName(ctx context.Context, cid int64, name string, useOpen bool, accessToken string) (Entry, error) {
	var (
		items []Entry
		err   error
	)
	if useOpen {
		items, err = c.OpenListAll(ctx, accessToken, cid)
	} else {
		items, err = c.WebListAll(ctx, cid)
	}
	if err != nil {
		return Entry{}, err
	}
	for _, item := range items {
		if item.Name == name {
			return item, nil
		}
	}
	return Entry{}, fmt.Errorf("未找到目标：%s", name)
}

func (c *Client) WebFileSkim(ctx context.Context, ids []int64) (map[int64]Entry, error) {
	ids = uniquePositiveIDs(ids)
	if len(ids) == 0 {
		return map[int64]Entry{}, nil
	}
	entries := map[int64]Entry{}
	for start := 0; start < len(ids); start += webFileSkimBatchSize {
		end := start + webFileSkimBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		batch, err := c.webFileSkimBatch(ctx, ids[start:end])
		if err != nil {
			return nil, err
		}
		for id, entry := range batch {
			entries[id] = entry
		}
	}
	return entries, nil
}

func (c *Client) webFileSkimBatch(ctx context.Context, ids []int64) (map[int64]Entry, error) {
	entries, err := c.webFileSkimRequest(ctx, ids)
	if err == nil || len(ids) <= webFileSkimMinSplitBatchSize || !shouldSplitWebFileSkimError(err) {
		return entries, err
	}
	mid := len(ids) / 2
	left, leftErr := c.webFileSkimBatch(ctx, ids[:mid])
	if leftErr != nil {
		return nil, leftErr
	}
	right, rightErr := c.webFileSkimBatch(ctx, ids[mid:])
	if rightErr != nil {
		return nil, rightErr
	}
	for id, entry := range right {
		left[id] = entry
	}
	return left, nil
}

func (c *Client) webFileSkimRequest(ctx context.Context, ids []int64) (map[int64]Entry, error) {
	form := url.Values{"file_id": {joinInt64(ids)}}
	resp, err := c.requestJSON(
		ctx,
		http.MethodPost,
		webAPIBaseURL+"/files/file",
		nil,
		form,
		nil,
	)
	if err != nil {
		return nil, apiCallError(http.MethodPost, webAPIBaseURL+"/files/file", nil, form, err)
	}
	if err := checkResponse(resp); err != nil {
		return nil, apiCallError(http.MethodPost, webAPIBaseURL+"/files/file", nil, form, err)
	}
	entries := map[int64]Entry{}
	switch data := resp["data"].(type) {
	case []any:
		for _, item := range data {
			raw, ok := item.(map[string]any)
			if !ok {
				continue
			}
			entry := normalizeSkimEntry(raw)
			if entry.ID != 0 {
				entries[entry.ID] = entry
			}
		}
	case map[string]any:
		entry := normalizeSkimEntry(data)
		if entry.ID != 0 {
			entries[entry.ID] = entry
		}
	}
	return entries, nil
}

func shouldSplitWebFileSkimError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(strings.TrimSpace(err.Error()))
	return strings.Contains(text, "参数错误") || strings.Contains(text, "parameter")
}

func (c *Client) listAll(ctx context.Context, endpoint string, cid int64, headers map[string]string) ([]Entry, error) {
	offset := 0
	var items []Entry
	for {
		result, err := c.listPage(ctx, endpoint, cid, defaultListLimit, offset, headers)
		if err != nil {
			return nil, err
		}
		items = append(items, result.Items...)
		offset += len(result.Items)
		if len(result.Items) == 0 || len(result.Items) < defaultListLimit {
			break
		}
		if result.Count > 0 && offset >= result.Count {
			break
		}
	}
	return items, nil
}

func (c *Client) webDownloadFilesAll(ctx context.Context, pickcode string) ([]Entry, error) {
	var items []Entry
	for page := 1; ; page++ {
		pageItems, hasNext, err := c.webDownloadFilesPage(ctx, pickcode, page, 5000)
		if err != nil {
			return nil, err
		}
		if len(pageItems) != 0 {
			skimmed, err := c.WebFileSkim(ctx, collectEntryIDs(pageItems))
			if err != nil {
				return nil, err
			}
			for index := range pageItems {
				if info, ok := skimmed[pageItems[index].ID]; ok {
					if info.Name != "" {
						pageItems[index].Name = info.Name
					}
					if info.SHA1 != "" {
						pageItems[index].SHA1 = info.SHA1
					}
					if info.UpdateTime > 0 {
						pageItems[index].UpdateTime = info.UpdateTime
					}
				}
			}
			items = append(items, pageItems...)
		}
		if !hasNext {
			return items, nil
		}
	}
}

func (c *Client) webDownloadFoldersAll(ctx context.Context, pickcode string) ([]Entry, error) {
	var items []Entry
	for page := 1; ; page++ {
		pageItems, hasNext, err := c.webDownloadFoldersPage(ctx, pickcode, page, 5000)
		if err != nil {
			return nil, err
		}
		items = append(items, pageItems...)
		if !hasNext {
			return items, nil
		}
	}
}

func (c *Client) webDownloadFilesPage(ctx context.Context, pickcode string, page int, perPage int) ([]Entry, bool, error) {
	data, err := c.webDownloadPage(ctx, webDownloadFilesURL, pickcode, page, perPage)
	if err != nil {
		return nil, false, err
	}
	items, err := getList(data, "list")
	if err != nil {
		return nil, false, err
	}
	entries := make([]Entry, 0, len(items))
	for _, item := range items {
		entry := Entry{
			ID:       pickcodeToID(FirstString(item, "pc", "pickcode", "pick_code")),
			ParentID: firstInt64(item, "pid", "parent_id", "cid"),
			Name:     decode115CharRefs(FirstString(item, "fn", "n", "name", "file_name")),
			Pickcode: FirstString(item, "pc", "pickcode", "pick_code"),
			Size:     firstInt64(item, "fs", "size", "file_size"),
			SHA1:     FirstString(item, "sha1", "sha"),
		}
		if entry.ID == 0 || entry.Pickcode == "" {
			return nil, false, errors.New("downfiles 返回缺少有效文件标识")
		}
		entries = append(entries, entry)
	}
	return entries, boolValue(data, "has_next_page"), nil
}

func (c *Client) webDownloadFoldersPage(ctx context.Context, pickcode string, page int, perPage int) ([]Entry, bool, error) {
	data, err := c.webDownloadPage(ctx, webDownloadFoldersURL, pickcode, page, perPage)
	if err != nil {
		return nil, false, err
	}
	items, err := getList(data, "list")
	if err != nil {
		return nil, false, err
	}
	entries := make([]Entry, 0, len(items))
	for _, item := range items {
		entry := Entry{
			ID:       firstInt64(item, "fid", "id", "cid", "file_id"),
			ParentID: firstInt64(item, "pid", "parent_id", "cid"),
			Name:     decode115CharRefs(FirstString(item, "fn", "name", "file_name", "n")),
			IsDir:    true,
		}
		if entry.ID == 0 || entry.Name == "" {
			return nil, false, errors.New("downfolders 返回缺少有效目录信息")
		}
		entries = append(entries, entry)
	}
	return entries, boolValue(data, "has_next_page"), nil
}

func (c *Client) webDownloadPage(ctx context.Context, endpoint string, pickcode string, page int, perPage int) (map[string]any, error) {
	query := url.Values{
		"pickcode": {strings.TrimSpace(pickcode)},
		"page":     {strconv.Itoa(page)},
		"per_page": {strconv.Itoa(perPage)},
	}
	resp, err := c.requestJSON(
		ctx,
		http.MethodGet,
		endpoint,
		query,
		nil,
		nil,
	)
	if err != nil {
		return nil, apiCallError(http.MethodGet, endpoint, query, nil, err)
	}
	if err := checkResponse(resp); err != nil {
		return nil, apiCallError(http.MethodGet, endpoint, query, nil, err)
	}
	return getMap(resp, "data")
}

func (c *Client) listPage(ctx context.Context, endpoint string, cid int64, limit int, offset int, headers map[string]string) (listResult, error) {
	query := url.Values{
		"aid":              {"1"},
		"count_folders":    {"1"},
		"cur":              {"1"},
		"fc_mix":           {"1"},
		"limit":            {strconv.Itoa(limit)},
		"offset":           {strconv.Itoa(offset)},
		"record_open_time": {"1"},
		"show_dir":         {"1"},
		"cid":              {strconv.FormatInt(cid, 10)},
	}
	resp, err := c.requestJSON(ctx, http.MethodGet, endpoint, query, nil, headers)
	if err != nil {
		return listResult{}, err
	}
	if err := checkResponse(resp); err != nil {
		return listResult{}, err
	}
	data, ok := resp["data"].([]any)
	if !ok {
		return listResult{}, errors.New("目录列表响应格式不正确")
	}
	items := make([]Entry, 0, len(data))
	for _, item := range data {
		raw, ok := item.(map[string]any)
		if !ok {
			continue
		}
		items = append(items, normalizeRawEntry(raw))
	}
	return listResult{Items: items, Count: int(int64Value(resp, "count"))}, nil
}

func (c *Client) requestJSON(ctx context.Context, method string, rawURL string, query url.Values, form url.Values, headers map[string]string) (map[string]any, error) {
	return c.requestJSONWithMode(ctx, method, rawURL, query, form, headers, false)
}

func (c *Client) requestJSONMaybeEncrypted(ctx context.Context, method string, rawURL string, query url.Values, form url.Values, headers map[string]string) (map[string]any, error) {
	return c.requestJSONWithMode(ctx, method, rawURL, query, form, headers, true)
}

func (c *Client) requestJSONWithMode(ctx context.Context, method string, rawURL string, query url.Values, form url.Values, headers map[string]string, maybeEncrypted bool) (map[string]any, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if query != nil {
		values := parsed.Query()
		for key, list := range query {
			for _, value := range list {
				values.Set(key, value)
			}
		}
		parsed.RawQuery = values.Encode()
	}
	var bodyReader strings.Reader
	if form != nil {
		bodyReader = *strings.NewReader(form.Encode())
	} else {
		bodyReader = *strings.NewReader("")
	}
	req, err := http.NewRequestWithContext(ctx, method, parsed.String(), &bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Connection", "keep-alive")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", parsed.Scheme+"://"+parsed.Host)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	release, err := c.acquireRequestSlot(ctx, parsed)
	if err != nil {
		return nil, err
	}
	defer release()
	recordAPIRequest(c.statsLabel, method, parsed.String())
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &HTTPStatusError{StatusCode: resp.StatusCode, Message: compactHTTPErrorBody(body)}
	}
	if maybeEncrypted {
		body, err := readP115ResponseBody(resp.Body, p115JSONResponseLimit)
		if err != nil {
			return nil, err
		}
		return decodeMaybeEncryptedJSON(body)
	}
	var payload map[string]any
	decoder := json.NewDecoder(resp.Body)
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return nil, fmt.Errorf("JSON decode error: %w", err)
	}
	return payload, nil
}

func (c *Client) acquireRequestSlot(ctx context.Context, parsed *url.URL) (func(), error) {
	if c.skipThrottle {
		return func() {}, nil
	}
	if useGlobalWebAPIThrottle(parsed) {
		return webAPIThrottle.acquire(ctx, c.requestWaitTime())
	}
	c.requestMu.Lock()
	if !c.lastRequest.IsZero() {
		elapsed := time.Since(c.lastRequest)
		if elapsed < c.apiWaitTime {
			if err := sleepContext(ctx, c.apiWaitTime-elapsed); err != nil {
				c.requestMu.Unlock()
				return func() {}, err
			}
		}
	}
	c.lastRequest = time.Now()
	return func() {
		c.lastRequest = time.Now()
		c.requestMu.Unlock()
	}, nil
}

func (c *Client) requestWaitTime() time.Duration {
	c.requestMu.Lock()
	defer c.requestMu.Unlock()
	return c.apiWaitTime
}

func useGlobalWebAPIThrottle(parsed *url.URL) bool {
	if parsed == nil {
		return false
	}
	if !strings.EqualFold(parsed.Hostname(), "webapi.115.com") {
		return false
	}
	return parsed.Path != "/files/download"
}

func (t *apiThrottle) acquire(ctx context.Context, wait time.Duration) (func(), error) {
	t.mu.Lock()
	if wait <= 0 {
		wait = time.Second
	}
	if !t.last.IsZero() {
		elapsed := time.Since(t.last)
		if elapsed < wait {
			if err := sleepContext(ctx, wait-elapsed); err != nil {
				t.mu.Unlock()
				return nil, err
			}
		}
	}
	return func() {
		t.last = time.Now()
		t.mu.Unlock()
	}, nil
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func compactHTTPErrorBody(body []byte) string {
	text := strings.TrimSpace(string(body))
	if text == "" {
		return "empty response"
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "<!doctype") || strings.Contains(lower, "<html") {
		return "upstream returned html error page"
	}
	if len(text) > 200 {
		return text[:200] + "..."
	}
	return text
}

func readP115ResponseBody(reader io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = p115JSONResponseLimit
	}
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("115 response body exceeds %d bytes", limit)
	}
	return body, nil
}

func getList(source map[string]any, key string) ([]map[string]any, error) {
	value, ok := source[key]
	if !ok {
		return nil, fmt.Errorf("响应缺少 %s", key)
	}
	list, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("%s 不是列表", key)
	}
	items := make([]map[string]any, 0, len(list))
	for _, item := range list {
		raw, ok := item.(map[string]any)
		if ok {
			items = append(items, raw)
		}
	}
	return items, nil
}

func normalizeSkimEntry(raw map[string]any) Entry {
	entry := normalizeRawEntry(raw)
	if entry.ID == 0 && entry.Pickcode != "" {
		entry.ID = pickcodeToID(entry.Pickcode)
	}
	if entry.Name == "" {
		entry.Name = decode115CharRefs(FirstString(raw, "file_name", "fn", "n", "name", "category_name"))
	}
	if entry.ParentID == 0 {
		entry.ParentID = firstInt64(raw, "parent_id", "pid", "cid")
	}
	if !entry.IsDir {
		entry.IsDir = !boolValue(raw, "is_dir") && firstExistingKey(raw, "fid", "file_id", "sha1", "sha") == ""
	}
	return entry
}

func collectEntryIDs(entries []Entry) []int64 {
	ids := make([]int64, 0, len(entries))
	for _, entry := range entries {
		if entry.ID > 0 {
			ids = append(ids, entry.ID)
		}
	}
	return uniquePositiveIDs(ids)
}

func uniquePositiveIDs(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	result := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		result = append(result, id)
	}
	return result
}

func joinInt64(ids []int64) string {
	if len(ids) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, ",")
}

func bindDownloadTreePaths(root Entry, dirs []Entry, files []Entry) error {
	dirIndex := make(map[int64]*Entry, len(dirs)+1)
	pathCache := map[int64]string{root.ID: CleanPath(root.Path)}
	dirIndex[root.ID] = &root
	for index := range dirs {
		dirIndex[dirs[index].ID] = &dirs[index]
	}
	visiting := map[int64]bool{}
	var resolveDirPath func(int64) (string, error)
	resolveDirPath = func(id int64) (string, error) {
		if pathText, ok := pathCache[id]; ok {
			return pathText, nil
		}
		entry, ok := dirIndex[id]
		if !ok {
			return "", fmt.Errorf("目录链缺少父目录：%d", id)
		}
		if visiting[id] {
			return "", fmt.Errorf("目录链出现循环：%d", id)
		}
		visiting[id] = true
		defer delete(visiting, id)
		parentPath, err := resolveDirPath(entry.ParentID)
		if err != nil {
			return "", err
		}
		entry.Path = joinCloudPath(parentPath, entry.Name)
		pathCache[id] = entry.Path
		return entry.Path, nil
	}
	for index := range dirs {
		if _, err := resolveDirPath(dirs[index].ID); err != nil {
			return err
		}
	}
	for index := range files {
		parentPath, err := resolveDirPath(files[index].ParentID)
		if err != nil {
			return err
		}
		if files[index].Name == "" {
			return fmt.Errorf("文件缺少名称：%s", files[index].Pickcode)
		}
		files[index].Path = joinCloudPath(parentPath, files[index].Name)
	}
	return nil
}

func joinCloudPath(parentPath string, name string) string {
	parentPath = CleanPath(parentPath)
	name = strings.TrimSpace(name)
	if parentPath == "/" {
		return "/" + name
	}
	return parentPath + "/" + name
}

func pickcodeToID(pickcode string) int64 {
	pickcode = strings.ToLower(strings.TrimSpace(pickcode))
	if pickcode == "" {
		return 0
	}
	var prefix string
	var cipher string
	if strings.HasPrefix(pickcode, "f") && len(pickcode) >= 6 {
		prefix = pickcode[:2]
		cipher = pickcode[2 : len(pickcode)-4]
	} else if len(pickcode) >= 5 {
		prefix = pickcode[:1]
		cipher = pickcode[1 : len(pickcode)-4]
	} else {
		return 0
	}
	table, ok := pickcodeToIDTables[prefix]
	if !ok {
		return 0
	}
	var decoded strings.Builder
	decoded.Grow(len(cipher))
	for index := 0; index < len(cipher); index++ {
		offset := strings.IndexByte("0123456789abcdefghijklmnopqrstuvwxyz", cipher[index])
		if offset < 0 {
			return 0
		}
		decoded.WriteByte(table[offset])
	}
	return base36Decode(decoded.String())
}

func FileIDFromPickcode(pickcode string) int64 {
	return pickcodeToID(pickcode)
}

func base36Decode(text string) int64 {
	var total int64
	for index := 0; index < len(text); index++ {
		total *= 36
		switch {
		case text[index] >= '0' && text[index] <= '9':
			total += int64(text[index] - '0')
		case text[index] >= 'a' && text[index] <= 'z':
			total += int64(text[index]-'a') + 10
		case text[index] >= 'A' && text[index] <= 'Z':
			total += int64(text[index]-'A') + 10
		default:
			return 0
		}
	}
	return total
}

func normalizeLifeEvent(raw map[string]any) LifeEvent {
	eventType := int(firstInt64(raw, "type"))
	return LifeEvent{
		ID:           firstInt64(raw, "id"),
		Type:         eventType,
		EventName:    lifeBehaviorNames[eventType],
		FileID:       firstInt64(raw, "file_id", "fid", "id"),
		ParentID:     firstInt64(raw, "parent_id", "pid", "cid"),
		FileName:     decode115CharRefs(FirstString(raw, "file_name", "fn", "n", "name")),
		Pickcode:     FirstString(raw, "pick_code", "pickcode", "pc"),
		SHA1:         FirstString(raw, "sha1", "sha"),
		Size:         firstInt64(raw, "file_size", "size", "fs", "s"),
		UpdateTime:   firstInt64(raw, "update_time", "mtime", "tu"),
		FileCategory: int(firstInt64(raw, "file_category", "fc")),
	}
}

func normalizeInfoEnvelope(resp map[string]any) (Entry, error) {
	if data, err := getMap(resp, "data"); err == nil {
		return normalizeRawEntry(data), nil
	}
	if data, ok := resp["data"].([]any); ok && len(data) > 0 {
		if raw, ok := data[0].(map[string]any); ok {
			return normalizeRawEntry(raw), nil
		}
	}
	if item, ok := resp["file_info"].(map[string]any); ok {
		return normalizeRawEntry(item), nil
	}
	if item, ok := resp["info"].(map[string]any); ok {
		return normalizeRawEntry(item), nil
	}
	return normalizeRawEntry(resp), nil
}

func normalizeRawEntry(raw map[string]any) Entry {
	isDir := true
	idKey := "cid"
	parentKey := "pid"
	nameKey := "n"
	switch {
	case hasKey(raw, "n"):
		isDir = !hasKey(raw, "fid")
		if !isDir {
			idKey = "fid"
			parentKey = "cid"
		}
	case hasKey(raw, "fn"):
		isDir = stringValue(raw, "fc") == "0"
		idKey = "fid"
		parentKey = "pid"
		nameKey = "fn"
	case hasKey(raw, "file_category"):
		isDir = int64Value(raw, "file_category") == 0
		if hasKey(raw, "file_id") && hasKey(raw, "parent_id") {
			idKey = "file_id"
			parentKey = "parent_id"
			nameKey = "file_name"
		} else if isDir {
			idKey = "category_id"
			parentKey = "parent_id"
			nameKey = "category_name"
		} else {
			idKey = "file_id"
			parentKey = "category_id"
			nameKey = "file_name"
		}
	case hasKey(raw, "is_dir"):
		isDir = boolValue(raw, "is_dir")
	case hasKey(raw, "fc"):
		isDir = stringValue(raw, "fc") == "0"
	case hasKey(raw, "file_name") && (hasKey(raw, "sha1") || hasKey(raw, "file_sha1")):
		isDir = FirstString(raw, "sha1", "file_sha1") == ""
		idKey = firstExistingKey(raw, "file_id", "category_id", "id")
		parentKey = firstExistingKey(raw, "parent_id", "category_id", "pid", "cid")
		nameKey = "file_name"
	case hasKey(raw, "fid"), hasKey(raw, "file_id"), hasKey(raw, "sha"), hasKey(raw, "sha1"), hasKey(raw, "file_sha1"):
		isDir = false
	}
	if !isDir {
		idKey = firstExistingKey(raw, "fid", "file_id", "id")
		parentKey = firstExistingKey(raw, "cid", "pid", "parent_id")
	} else if hasKey(raw, "id") {
		idKey = "id"
		parentKey = firstExistingKey(raw, "parent_id", "pid", "cid")
	}
	if idKey == "" {
		idKey = "id"
	}
	if parentKey == "" {
		parentKey = "parent_id"
	}
	entry := Entry{
		ID:         int64Value(raw, idKey),
		ParentID:   int64Value(raw, parentKey),
		Name:       FirstString(raw, "name", nameKey, "n", "file_name", "fn", "category_name"),
		IsDir:      isDir,
		Star:       boolValue(raw, "star") || boolValue(raw, "ism") || boolValue(raw, "is_mark"),
		Pickcode:   FirstString(raw, "pickcode", "pick_code", "pc"),
		Size:       firstInt64(raw, "size_byte", "file_size", "size", "s", "fs"),
		SHA1:       FirstString(raw, "sha1", "sha", "file_sha1"),
		Path:       FirstString(raw, "path", "dir_path"),
		UpdateTime: firstInt64(raw, "update_time", "mtime", "te", "user_utime", "utime", "time", "last_utime", "add_time", "ctime"),
		PlayLong:   firstInt64(raw, "play_long"),
	}
	entry.Name = decode115CharRefs(entry.Name)
	entry.Path = decode115CharRefs(entry.Path)
	if entry.ID == 0 && entry.Pickcode != "" {
		entry.ID = pickcodeToID(entry.Pickcode)
	}
	if entry.ParentID == 0 {
		entry.ParentID = openInfoPathParentID(raw)
	}
	return entry
}

func openInfoPathParentID(raw map[string]any) int64 {
	paths, ok := raw["paths"].([]any)
	if !ok {
		return 0
	}
	for index := len(paths) - 1; index >= 0; index-- {
		item, ok := paths[index].(map[string]any)
		if !ok {
			continue
		}
		return firstInt64(item, "file_id", "category_id", "id", "cid")
	}
	return 0
}

func normalize115Path(target string) string {
	target = strings.TrimSpace(target)
	if target == "" {
		return "/"
	}
	if strings.HasPrefix(target, "/") || strings.HasPrefix(target, ">") {
		return target
	}
	return "/" + strings.TrimLeft(target, "/")
}

func normalizeLoginApp(device string) (string, string, error) {
	device = NormalizeLoginDevice(device)
	switch device {
	case "ios":
		return "ios", loginDeviceUserAgent(device), nil
	case "ipad":
		return "ios", loginDeviceUserAgent(device), nil
	}
	if _, ok := AvailableDevices[device]; ok {
		return device, loginDeviceUserAgent(device), nil
	}
	return "", "", fmt.Errorf("不支持的设备：%s", device)
}

type appAPIEndpoint struct {
	App     string
	Headers map[string]string
}

func appAPIEndpointForDevice(device string) (string, map[string]string, error) {
	endpoints, err := appAPIEndpointCandidatesForDevice(device)
	if err != nil {
		return "", nil, err
	}
	return endpoints[0].App, endpoints[0].Headers, nil
}

func appAPIEndpointCandidatesForDevice(device string) ([]appAPIEndpoint, error) {
	device = NormalizeLoginDevice(device)
	userAgent := loginDeviceUserAgent(device)
	headers := appAPIHeaders(userAgent)
	switch device {
	case "ipad":
		return []appAPIEndpoint{
			{App: "115ipad", Headers: headers},
			{App: "ios", Headers: headers},
		}, nil
	case "ios", "android", "harmony", "os_windows", "os_mac", "os_linux":
		return []appAPIEndpoint{{App: device, Headers: headers}}, nil
	case "alipaymini":
		return []appAPIEndpoint{{App: "android", Headers: headers}}, nil
	default:
		return nil, fmt.Errorf("不支持的设备：%s", device)
	}
}

func appAPIHeaders(userAgent string) map[string]string {
	if userAgent == "" {
		return nil
	}
	headers := map[string]string{}
	if userAgent != "" {
		headers["User-Agent"] = userAgent
	}
	return headers
}

func shouldRetryAppAPIEndpoint(err error, index int, total int) bool {
	if err == nil || index+1 >= total {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		if apiErr.Code == 99 || apiErr.Code == 990001 {
			return true
		}
	}
	text := err.Error()
	return strings.Contains(text, "990001") ||
		strings.Contains(text, "登录超时") ||
		strings.Contains(text, "请重新登录")
}

func checkResponse(resp map[string]any) error {
	if hasKey(resp, "state") && !boolValue(resp, "state") {
		return responseError(resp)
	}
	if code := int64Value(resp, "code"); hasKey(resp, "code") && code != 0 {
		return responseError(resp)
	}
	if errno := int64Value(resp, "errno"); hasKey(resp, "errno") && errno != 0 {
		return responseError(resp)
	}
	return nil
}

func responseError(resp map[string]any) error {
	apiErr := &APIError{
		Code:     firstInt64(resp, "code", "errno"),
		Response: resp,
	}
	for _, key := range []string{"error", "message", "msg", "error_msg"} {
		if text := stringValue(resp, key); text != "" {
			apiErr.Message = text
			return apiErr
		}
	}
	return apiErr
}

func apiCallError(method string, rawURL string, query url.Values, form url.Values, err error) error {
	if err == nil {
		return nil
	}
	endpoint := strings.TrimSpace(rawURL)
	if parsed, parseErr := url.Parse(rawURL); parseErr == nil && parsed.Host != "" {
		endpoint = parsed.Host + parsed.Path
	}
	detail := []string{}
	if text := formatAPIValues(query); text != "" {
		detail = append(detail, "query="+text)
	}
	if text := formatAPIValues(form); text != "" {
		detail = append(detail, "form="+text)
	}
	if len(detail) > 0 {
		return fmt.Errorf("115接口失败 method=%s endpoint=%s %s: %w", method, endpoint, strings.Join(detail, " "), err)
	}
	return fmt.Errorf("115接口失败 method=%s endpoint=%s: %w", method, endpoint, err)
}

func formatAPIValues(values url.Values) string {
	if len(values) == 0 {
		return ""
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		list := values[key]
		if len(list) == 0 {
			parts = append(parts, key+"=")
			continue
		}
		formatted := make([]string, 0, len(list))
		for _, value := range list {
			formatted = append(formatted, formatAPIValue(key, value))
		}
		parts = append(parts, key+"="+strings.Join(formatted, ","))
	}
	return strings.Join(parts, "&")
}

func formatAPIValue(key string, value string) string {
	lower := strings.ToLower(strings.TrimSpace(key))
	value = strings.TrimSpace(value)
	switch {
	case lower == "file_id" || lower == "file_ids" || lower == "fid" || lower == "fids":
		return summarizeIDList(value)
	case lower == "pickcode" || lower == "pick_code":
		return maskTail(value, 4)
	case strings.Contains(lower, "token") ||
		strings.Contains(lower, "cookie") ||
		strings.Contains(lower, "password") ||
		strings.Contains(lower, "passwd") ||
		lower == "pwd" ||
		lower == "pass" ||
		strings.Contains(lower, "authorization") ||
		lower == "sign":
		return "***"
	}
	if len([]rune(value)) > 160 {
		runes := []rune(value)
		return string(runes[:160]) + "..."
	}
	return value
}

func summarizeIDList(value string) string {
	parts := strings.Split(value, ",")
	count := 0
	first := ""
	last := ""
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if first == "" {
			first = part
		}
		last = part
		count++
	}
	if count == 0 {
		return ""
	}
	if count == 1 {
		return first
	}
	return fmt.Sprintf("count:%d,first:%s,last:%s", count, first, last)
}

func maskTail(value string, keep int) string {
	if value == "" {
		return ""
	}
	runes := []rune(value)
	if keep <= 0 || len(runes) <= keep {
		return "***"
	}
	return strings.Repeat("*", len(runes)-keep) + string(runes[len(runes)-keep:])
}

func IsOpenAccessTokenError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		if apiErr.Code >= 40140123 && apiErr.Code <= 40140126 {
			return true
		}
		if isOpenAccessTokenText(apiErr.Message) {
			return true
		}
	}
	return isOpenAccessTokenText(err.Error())
}

func isOpenAccessTokenText(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return false
	}
	return strings.Contains(text, "40140125") ||
		strings.Contains(text, "40140126") ||
		strings.Contains(text, "access_token") ||
		strings.Contains(text, "access token") ||
		strings.Contains(text, "invalid token") ||
		strings.Contains(text, "token invalid")
}

func IsOpenRefreshTokenError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		if isOpenRefreshTokenCode(apiErr.Code) {
			return true
		}
		if isOpenRefreshTokenText(apiErr.Message) {
			return true
		}
	}
	return isOpenRefreshTokenText(err.Error())
}

func isOpenRefreshTokenCode(code int64) bool {
	switch code {
	case 40140114, 40140115, 40140116, 40140119, 40140120, 40140137:
		return true
	default:
		return false
	}
}

func isOpenRefreshTokenText(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return false
	}
	if strings.Contains(text, "40140114") ||
		strings.Contains(text, "40140115") ||
		strings.Contains(text, "40140116") ||
		strings.Contains(text, "40140119") ||
		strings.Contains(text, "40140120") ||
		strings.Contains(text, "40140137") {
		return true
	}
	return (strings.Contains(text, "refresh_token") || strings.Contains(text, "refresh token")) &&
		(strings.Contains(text, "invalid") ||
			strings.Contains(text, "expired") ||
			strings.Contains(text, "revoked") ||
			strings.Contains(text, "signature") ||
			strings.Contains(text, "verify") ||
			strings.Contains(text, "sign") ||
			strings.Contains(text, "校验") ||
			strings.Contains(text, "签名") ||
			strings.Contains(text, "失效") ||
			strings.Contains(text, "无效") ||
			strings.Contains(text, "过期") ||
			strings.Contains(text, "解除"))
}

func getMap(source map[string]any, key string) (map[string]any, error) {
	value, ok := source[key]
	if !ok {
		return nil, fmt.Errorf("缺少字段：%s", key)
	}
	result, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("字段 %s 不是对象", key)
	}
	return result, nil
}

func loginInfoData(resp map[string]any) map[string]any {
	for _, key := range []string{"data", "user_info", "userinfo", "user"} {
		if value, ok := resp[key].(map[string]any); ok {
			return value
		}
	}
	if list, ok := resp["data"].([]any); ok && len(list) > 0 {
		if value, ok := list[0].(map[string]any); ok {
			return value
		}
	}
	return map[string]any{}
}

func loginInfoSpaceUsage(resp map[string]any) (string, string) {
	for _, candidate := range loginInfoSpaceCandidates(resp) {
		if used, total, ok := spaceUsageFromMap(candidate); ok {
			return used, total
		}
	}
	return "", ""
}

func loginInfoSpaceCandidates(resp map[string]any) []map[string]any {
	candidates := make([]map[string]any, 0, 4)
	appendMap := func(value any) {
		if mapped, ok := value.(map[string]any); ok && len(mapped) > 0 {
			candidates = append(candidates, mapped)
		}
	}
	appendMap(resp)
	appendMap(resp["data"])
	if list, ok := resp["data"].([]any); ok && len(list) > 0 {
		appendMap(list[0])
	}
	appendMap(resp["rt_space_info"])
	appendMap(resp["space_info"])
	return candidates
}

func spaceUsageFromMap(source map[string]any) (string, string, bool) {
	if len(source) == 0 {
		return "", "", false
	}
	containers := []map[string]any{source}
	if nested, ok := source["rt_space_info"].(map[string]any); ok && len(nested) > 0 {
		containers = append([]map[string]any{nested}, containers...)
	}
	if nested, ok := source["space_info"].(map[string]any); ok && len(nested) > 0 {
		containers = append([]map[string]any{nested}, containers...)
	}
	for _, container := range containers {
		used, total := spaceUsageStrings(container)
		if used != "" || total != "" {
			return used, total, true
		}
	}
	return "", "", false
}

func spaceUsageStrings(source map[string]any) (string, string) {
	var used string
	var total string
	if allUse, ok := source["all_use"].(map[string]any); ok {
		used = FirstString(allUse, "size_format", "size", "format")
	}
	if allTotal, ok := source["all_total"].(map[string]any); ok {
		total = FirstString(allTotal, "size_format", "size", "format")
	}
	if used != "" || total != "" {
		return used, total
	}
	return FirstString(source, "size_used", "used_size", "used"), FirstString(source, "size_total", "total_size", "total")
}

func cookieTextFromValue(value any) string {
	switch typed := value.(type) {
	case string:
		return NormalizeCookieString(typed)
	case map[string]any:
		return cookieMapAnyString(typed)
	case map[string]string:
		return cookieMapString(typed)
	default:
		return ""
	}
}

func hasKey(source map[string]any, key string) bool {
	_, ok := source[key]
	return ok
}

func boolValue(source map[string]any, key string) bool {
	switch value := source[key].(type) {
	case bool:
		return value
	case string:
		return value == "1" || strings.EqualFold(value, "true")
	case json.Number:
		return value.String() != "0"
	case float64:
		return value != 0
	case int64:
		return value != 0
	}
	return false
}

func int64Value(source map[string]any, key string) int64 {
	value, ok := source[key]
	if !ok {
		return 0
	}
	switch typed := value.(type) {
	case int:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	case json.Number:
		v, _ := typed.Int64()
		return v
	case string:
		v, _ := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		return v
	}
	return 0
}

func firstInt64(source map[string]any, keys ...string) int64 {
	for _, key := range keys {
		if value := int64Value(source, key); value != 0 || hasKey(source, key) {
			return value
		}
	}
	return 0
}

func stringValue(source map[string]any, key string) string {
	value, ok := source[key]
	if !ok {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatInt(int64(typed), 10)
	case int64:
		return strconv.FormatInt(typed, 10)
	default:
		return fmt.Sprintf("%v", typed)
	}
}

func FirstString(source map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := stringValue(source, key); value != "" {
			return value
		}
	}
	return ""
}

func decode115CharRefs(value string) string {
	const prefix = "[\x02"
	if !strings.Contains(value, prefix) {
		return value
	}
	var decoded strings.Builder
	decoded.Grow(len(value))
	for value != "" {
		start := strings.Index(value, prefix)
		if start < 0 {
			decoded.WriteString(value)
			break
		}
		decoded.WriteString(value[:start])
		remainder := value[start+len(prefix):]
		end := strings.IndexByte(remainder, ']')
		if end < 0 {
			decoded.WriteString(value[start:])
			break
		}
		codePoint, err := strconv.ParseInt(remainder[:end], 10, 32)
		if err != nil || !utf8.ValidRune(rune(codePoint)) {
			decoded.WriteString(value[start : start+len(prefix)+end+1])
		} else {
			decoded.WriteRune(rune(codePoint))
		}
		value = remainder[end+1:]
	}
	return decoded.String()
}

func firstExistingKey(source map[string]any, keys ...string) string {
	for _, key := range keys {
		if hasKey(source, key) {
			return key
		}
	}
	return ""
}

func IsLikelyPickcode(target string) bool {
	target = strings.TrimSpace(target)
	if target == "" || strings.Contains(target, "/") || strings.Contains(target, "\\") {
		return false
	}
	for _, r := range target {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return !isNumeric(target)
}

func isNumeric(target string) bool {
	if target == "" {
		return false
	}
	for _, r := range target {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func CleanPath(target string) string {
	cleaned := path.Clean("/" + strings.TrimSpace(target))
	if cleaned == "." {
		return "/"
	}
	return cleaned
}

func UserIDFromCookieString(raw string) int64 {
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "UID=") {
			value := strings.TrimPrefix(part, "UID=")
			if left, _, ok := strings.Cut(value, "_"); ok {
				value = left
			}
			id, _ := strconv.ParseInt(value, 10, 64)
			return id
		}
	}
	return 0
}

func OpenQRCodePage(uid string) string {
	return qrCodeBaseURL + "/api/1.0/web/1.0/qrcode?uid=" + url.QueryEscape(uid)
}

func RuntimeGOOS() string {
	return runtime.GOOS
}
