package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"flowpan/app/core"
	"golang.org/x/crypto/argon2"
)

const (
	authCookieName     = "flowpan_session"
	authCSRFCookieName = "flowpan_csrf"
	authCSRFHeaderName = "X-Flowpan-CSRF"
	authHashPrefix     = "sha256:"
	authArgon2Prefix   = "$argon2id$v=19$m=65536,t=3,p=2$"
	authRememberToken  = "remember-v1"
	authSessionTTL     = 7 * 24 * time.Hour
	authRememberTTL    = 30 * 24 * time.Hour
	authArgon2Memory   = 64 * 1024
	authArgon2Time     = 3
	authArgon2Threads  = 2
	authArgon2KeyLen   = 32
)

type authSession struct {
	Username  string
	ExpiresAt time.Time
	CSRFToken string
}

type authCredentialRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

type authPasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	Username        string `json:"username"`
	Password        string `json:"password"`
}

type authBackgroundCandidate struct {
	URL      string `json:"-"`
	Source   string `json:"source,omitempty"`
	Title    string `json:"title,omitempty"`
	Overview string `json:"overview,omitempty"`
}

func (s *server) handler() http.Handler {
	return s.authMiddleware(s.mux)
}

func (s *server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authRequired(r) {
			next.ServeHTTP(w, r)
			return
		}
		if _, ok := s.currentAuth(r); !ok {
			writeJSON(w, http.StatusUnauthorized, cloudResponse{
				Code: http.StatusUnauthorized,
				Data: map[string]any{},
				Msg:  "请先登录",
			})
			return
		}
		csrfToken, ok := s.ensureAuthCSRFToken(w, r)
		if !ok {
			writeError(w, http.StatusInternalServerError, errors.New("无法创建请求校验令牌"))
			return
		}
		if authCSRFRequired(r.Method) && subtle.ConstantTimeCompare([]byte(r.Header.Get(authCSRFHeaderName)), []byte(csrfToken)) != 1 {
			writeJSON(w, http.StatusForbidden, cloudResponse{
				Code: http.StatusForbidden,
				Data: map[string]any{},
				Msg:  "请求校验失败，请刷新页面后重试",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) authRequired(r *http.Request) bool {
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") {
		return false
	}
	if strings.HasPrefix(p, "/api/auth/") {
		switch p {
		case "/api/auth/status", "/api/auth/setup", "/api/auth/login", "/api/auth/background":
			return false
		default:
			return true
		}
	}
	switch {
	case isAudiobookshelfRootAPIPath(p):
		return false
	case strings.HasPrefix(p, "/api/strm/redirect"):
		return false
	case p == "/api/strm/events/notify":
		return false
	case strings.HasPrefix(p, "/api/v1/storage/115/"):
		return false
	case strings.HasPrefix(p, "/api/mp/storage/115/"):
		return false
	case strings.HasPrefix(p, "/api/emby/notify"):
		return false
	case strings.HasPrefix(p, "/api/dashboard/emby/images/") && s.embyImageNotifyTokenOK(r):
		return false
	case strings.HasPrefix(p, "/api/interaction/wecom/callback"):
		return false
	}
	return true
}

func authCSRFRequired(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

func (s *server) embyImageNotifyTokenOK(r *http.Request) bool {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" || strings.TrimSpace(s.paths.ConfigFile) == "" {
		return false
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		return false
	}
	return token == strings.TrimSpace(cfg.EmbyNotifyToken) && strings.TrimSpace(cfg.EmbyNotifyToken) != ""
}

func (s *server) currentAuth(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(authCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return "", false
	}
	token := cookie.Value
	now := time.Now()
	s.authMu.Lock()
	session, ok := s.authSessions[token]
	if ok && !now.After(session.ExpiresAt) {
		s.authMu.Unlock()
		return session.Username, true
	}
	if ok {
		delete(s.authSessions, token)
	}
	s.authMu.Unlock()

	username, expires, ok := s.validateRememberedAuth(token, now)
	if !ok {
		return "", false
	}
	s.authMu.Lock()
	if s.authSessions == nil {
		s.authSessions = map[string]authSession{}
	}
	s.authSessions[token] = authSession{Username: username, ExpiresAt: expires}
	s.authMu.Unlock()
	return username, true
}

func (s *server) ensureAuthCSRFToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	cookie, err := r.Cookie(authCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return "", false
	}
	token := ""
	s.authMu.Lock()
	if session, ok := s.authSessions[cookie.Value]; ok {
		token = session.CSRFToken
		if token == "" {
			token = randomToken(32)
			session.CSRFToken = token
			s.authSessions[cookie.Value] = session
		}
	}
	s.authMu.Unlock()
	if token == "" {
		return "", false
	}
	if csrfCookie, err := r.Cookie(authCSRFCookieName); err != nil || subtle.ConstantTimeCompare([]byte(csrfCookie.Value), []byte(token)) != 1 {
		s.setAuthCSRFCookie(w, token)
	}
	return token, true
}

func (s *server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	username, authenticated := s.currentAuth(r)
	if username == "" {
		username = cfg.AuthUsername
	}
	writeAPIOK(w, map[string]any{
		"configured":    authConfigured(cfg),
		"authenticated": authenticated,
		"username":      username,
		"wallpaper": map[string]any{
			"enabled":          cfg.PluginWallpaperEnabled,
			"source":           normalizeAuthBackgroundSource(cfg.PluginWallpaperSource),
			"interval_seconds": cfg.PluginWallpaperIntervalSeconds,
			"use_proxy":        true,
		},
	})
}

func (s *server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload authCredentialRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	username := strings.TrimSpace(payload.Username)
	if username == "" || strings.TrimSpace(payload.Password) == "" {
		writeAPIBadRequest(w, "账号和密码不能为空")
		return
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if authConfigured(cfg) {
		writeAPIBadRequest(w, "账号已设置，请登录后在其他设置里修改")
		return
	}
	hash, err := hashPassword(payload.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	cfg.AuthUsername = username
	cfg.AuthPasswordHash = hash
	if err := core.SaveConfig(s.paths, cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if s.audiobookshelfAuth != nil {
		s.audiobookshelfAuth.cacheConfig(cfg)
	}
	s.setAuthCookie(w, username, cfg.AuthPasswordHash, payload.Remember)
	writeAPIOK(w, map[string]any{"username": username}, "账号已设置")
}

func (s *server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload authCredentialRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !authConfigured(cfg) {
		writeAPIBadRequest(w, "请先完成首次设置")
		return
	}
	if strings.TrimSpace(payload.Username) != cfg.AuthUsername || !verifyPassword(cfg.AuthPasswordHash, payload.Password) {
		writeJSON(w, http.StatusUnauthorized, cloudResponse{Code: 401, Data: map[string]any{}, Msg: "账号或密码错误"})
		return
	}
	if passwordHashNeedsUpgrade(cfg.AuthPasswordHash) {
		hash, err := hashPassword(payload.Password)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		cfg.AuthPasswordHash = hash
		if err := core.SaveConfig(s.paths, cfg); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	if s.audiobookshelfAuth != nil {
		s.audiobookshelfAuth.cacheConfig(cfg)
	}
	s.setAuthCookie(w, cfg.AuthUsername, cfg.AuthPasswordHash, payload.Remember)
	writeAPIOK(w, map[string]any{"username": cfg.AuthUsername}, "登录成功")
}

func (s *server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	if cookie, err := r.Cookie(authCookieName); err == nil {
		s.authMu.Lock()
		delete(s.authSessions, cookie.Value)
		s.authMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     authCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     authCSRFCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		SameSite: http.SameSiteStrictMode,
	})
	writeAPIOK(w, nil, "已退出")
}

func (s *server) handleAuthPassword(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload authPasswordRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !authConfigured(cfg) {
		writeAPIBadRequest(w, "请先完成首次设置")
		return
	}
	if strings.TrimSpace(payload.CurrentPassword) == "" {
		writeAPIBadRequest(w, "请输入当前密码")
		return
	}
	if !verifyPassword(cfg.AuthPasswordHash, payload.CurrentPassword) {
		writeAPIBadRequest(w, "当前密码错误")
		return
	}
	username := strings.TrimSpace(payload.Username)
	if username == "" {
		username = cfg.AuthUsername
	}
	if password := strings.TrimSpace(payload.Password); password != "" {
		hash, err := hashPassword(password)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		cfg.AuthPasswordHash = hash
	}
	cfg.AuthUsername = username
	if err := core.SaveConfig(s.paths, cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if s.audiobookshelfAuth != nil {
		s.audiobookshelfAuth.cacheConfig(cfg)
	}
	s.setAuthCookie(w, username, cfg.AuthPasswordHash, true)
	writeAPIOK(w, map[string]any{"username": username}, "登录账号已更新")
}

func (s *server) handleAuthBackground(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	cfg, err := core.LoadConfig(s.paths)
	if err != nil || !cfg.PluginWallpaperEnabled {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	maxAge := cfg.PluginWallpaperIntervalSeconds
	if maxAge <= 0 {
		maxAge = 60
	}
	if maxAge > 600 {
		maxAge = 600
	}
	w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(maxAge))
	for _, source := range authBackgroundSources(cfg) {
		if candidate := authBackgroundForSource(cfg, source); candidate.URL != "" {
			setAuthBackgroundMetaHeader(w, candidate)
			if authProxyBackgroundImage(w, r, cfg, candidate.URL) {
				return
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func authConfigured(cfg core.Config) bool {
	return strings.TrimSpace(cfg.AuthUsername) != "" && strings.TrimSpace(cfg.AuthPasswordHash) != ""
}

func authBackgroundSources(cfg core.Config) []string {
	source := normalizeAuthBackgroundSource(cfg.PluginWallpaperSource)
	if source == "tmdb" {
		return []string{"tmdb", "bing"}
	}
	if source == "bing" {
		return []string{"bing", "tmdb"}
	}
	interval := cfg.PluginWallpaperIntervalSeconds
	if interval <= 0 {
		interval = 60
	}
	if (time.Now().Unix()/int64(interval))%2 == 0 {
		return []string{"tmdb", "bing"}
	}
	return []string{"bing", "tmdb"}
}

func normalizeAuthBackgroundSource(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "tmdb", "bing":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return "rotate"
	}
}

func authBackgroundForSource(cfg core.Config, source string) authBackgroundCandidate {
	switch normalizeAuthBackgroundSource(source) {
	case "tmdb":
		return authTMDBBackground(cfg)
	case "bing":
		return authBingBackground(cfg.HTTPProxy)
	default:
		return authBackgroundCandidate{}
	}
}

func setAuthBackgroundMetaHeader(w http.ResponseWriter, candidate authBackgroundCandidate) {
	data, err := json.Marshal(candidate)
	if err != nil {
		return
	}
	w.Header().Set("X-Flowpan-Wallpaper-Meta", base64.RawURLEncoding.EncodeToString(data))
}

func authProxyBackgroundImage(w http.ResponseWriter, r *http.Request, cfg core.Config, rawURL string) bool {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return false
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, rawURL, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/svg+xml,image/*,*/*;q=0.8")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := authHTTPClient(cfg.HTTPProxy, 12*time.Second).Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false
	}
	contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "image/jpeg"
	}
	if !strings.HasPrefix(strings.ToLower(contentType), "image/") {
		return false
	}
	w.Header().Set("Content-Type", contentType)
	if length := strings.TrimSpace(resp.Header.Get("Content-Length")); length != "" {
		w.Header().Set("Content-Length", length)
	}
	_, _ = io.Copy(w, resp.Body)
	return true
}

func authTMDBBackground(cfg core.Config) authBackgroundCandidate {
	apiKey := strings.TrimSpace(cfg.OrganizeTMDBAPIKey)
	if apiKey == "" {
		return authBackgroundCandidate{}
	}
	domain := strings.Trim(strings.TrimSpace(cfg.OrganizeTMDBDomain), "/")
	domain = strings.TrimPrefix(strings.TrimPrefix(domain, "https://"), "http://")
	if domain == "" {
		domain = "api.tmdb.org"
	}
	language := strings.TrimSpace(cfg.OrganizeTMDBLanguage)
	if language == "" {
		language = "zh-CN"
	}
	query := url.Values{}
	query.Set("api_key", apiKey)
	query.Set("language", language)
	query.Set("page", "1")
	endpoint := "https://" + domain + "/3/trending/all/week?" + query.Encode()
	client := authHTTPClient(cfg.HTTPProxy, 3*time.Second)
	req, _ := http.NewRequest(http.MethodGet, endpoint, nil)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := client.Do(req)
	if err != nil {
		return authBackgroundCandidate{}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return authBackgroundCandidate{}
	}
	var payload struct {
		Results []struct {
			BackdropPath string `json:"backdrop_path"`
			Title        string `json:"title"`
			Name         string `json:"name"`
			Overview     string `json:"overview"`
			ReleaseDate  string `json:"release_date"`
			FirstAirDate string `json:"first_air_date"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return authBackgroundCandidate{}
	}
	var candidates []authBackgroundCandidate
	for _, item := range payload.Results {
		if path := strings.TrimSpace(item.BackdropPath); path != "" {
			title := strings.TrimSpace(item.Title)
			if title == "" {
				title = strings.TrimSpace(item.Name)
			}
			date := strings.TrimSpace(item.ReleaseDate)
			if date == "" {
				date = strings.TrimSpace(item.FirstAirDate)
			}
			if title != "" && len(date) >= 4 {
				title += " (" + date[:4] + ")"
			}
			candidates = append(candidates, authBackgroundCandidate{
				URL:      path,
				Source:   "TMDB",
				Title:    title,
				Overview: strings.TrimSpace(item.Overview),
			})
		}
	}
	if len(candidates) == 0 {
		return authBackgroundCandidate{}
	}
	imageDomain := strings.TrimRight(strings.TrimSpace(cfg.OrganizeTMDBImageDomain), "/")
	if imageDomain == "" {
		imageDomain = "https://image.tmdb.org"
	}
	candidate := candidates[int(time.Now().UnixNano()%int64(len(candidates)))]
	candidate.URL = imageDomain + "/t/p/original" + candidate.URL
	return candidate
}

func authBingBackground(proxyRaw string) authBackgroundCandidate {
	client := authHTTPClient(proxyRaw, 3*time.Second)
	req, _ := http.NewRequest(http.MethodGet, "https://cn.bing.com/HPImageArchive.aspx?format=js&idx=0&n=1&mkt=zh-CN", nil)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := client.Do(req)
	if err != nil {
		return authBackgroundCandidate{}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return authBackgroundCandidate{}
	}
	var payload struct {
		Images []struct {
			URL     string `json:"url"`
			URLBase string `json:"urlbase"`
		} `json:"images"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || len(payload.Images) == 0 {
		return authBackgroundCandidate{}
	}
	item := payload.Images[0]
	candidate := authBackgroundCandidate{
		Source:   "Flowpan",
		Title:    "云盘媒体自动化管理",
		Overview: "统一管理资源转存、整理、刮削、STRM 与 Emby 联动。",
	}
	raw := strings.TrimSpace(item.URLBase)
	if raw != "" {
		candidate.URL = "https://cn.bing.com" + raw + "_UHD.jpg"
		return candidate
	}
	raw = strings.TrimSpace(item.URL)
	if raw == "" {
		return authBackgroundCandidate{}
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		candidate.URL = raw
		return candidate
	}
	candidate.URL = "https://cn.bing.com" + raw
	return candidate
}

func authHTTPClient(proxyRaw string, timeout time.Duration) *http.Client {
	transport := &http.Transport{Proxy: nil}
	if proxy := core.NormalizeHTTPProxy(proxyRaw); proxy != "" {
		if proxyURL, err := url.Parse(proxy); err == nil {
			transport.Proxy = http.ProxyURL(proxyURL)
		}
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}

func (s *server) setAuthCookie(w http.ResponseWriter, username string, passwordHash string, remember bool) {
	ttl := authSessionTTL
	if remember {
		ttl = authRememberTTL
	}
	expires := time.Now().Add(ttl)
	token := randomToken(32)
	if remember {
		token = rememberedAuthToken(username, passwordHash, expires)
	}
	s.authMu.Lock()
	if s.authSessions == nil {
		s.authSessions = map[string]authSession{}
	}
	csrfToken := randomToken(32)
	s.authSessions[token] = authSession{Username: username, ExpiresAt: expires, CSRFToken: csrfToken}
	s.authMu.Unlock()
	cookie := &http.Cookie{
		Name:     authCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	if remember {
		cookie.Expires = expires
		cookie.MaxAge = int(ttl.Seconds())
	}
	http.SetCookie(w, cookie)
	s.setAuthCSRFCookie(w, csrfToken)
}

func (s *server) setAuthCSRFCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     authCSRFCookieName,
		Value:    token,
		Path:     "/",
		SameSite: http.SameSiteStrictMode,
	})
}

func rememberedAuthToken(username string, passwordHash string, expires time.Time) string {
	encodedUsername := base64.RawURLEncoding.EncodeToString([]byte(strings.TrimSpace(username)))
	payload := strings.Join([]string{authRememberToken, strconv.FormatInt(expires.Unix(), 10), encodedUsername}, ".")
	mac := hmac.New(sha256.New, []byte(passwordHash))
	_, _ = mac.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *server) validateRememberedAuth(token string, now time.Time) (string, time.Time, bool) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 4 || parts[0] != authRememberToken {
		return "", time.Time{}, false
	}
	expiresUnix, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", time.Time{}, false
	}
	expires := time.Unix(expiresUnix, 0)
	if !expires.After(now) {
		return "", time.Time{}, false
	}
	usernameBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", time.Time{}, false
	}
	username := strings.TrimSpace(string(usernameBytes))
	cfg, err := core.LoadConfig(s.paths)
	if err != nil || username == "" || username != cfg.AuthUsername || strings.TrimSpace(cfg.AuthPasswordHash) == "" {
		return "", time.Time{}, false
	}
	payload := strings.Join(parts[:3], ".")
	mac := hmac.New(sha256.New, []byte(cfg.AuthPasswordHash))
	_, _ = mac.Write([]byte(payload))
	want := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil || !hmac.Equal(got, want) {
		return "", time.Time{}, false
	}
	return username, expires, true
}

func randomToken(size int) string {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return base64.RawURLEncoding.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func hashPassword(password string) (string, error) {
	if strings.TrimSpace(password) == "" {
		return "", errors.New("密码不能为空")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sum := argon2.IDKey([]byte(password), salt, authArgon2Time, authArgon2Memory, authArgon2Threads, authArgon2KeyLen)
	return authArgon2Prefix +
		base64.RawStdEncoding.EncodeToString(salt) + "$" +
		base64.RawStdEncoding.EncodeToString(sum), nil
}

func verifyPassword(encoded string, password string) bool {
	if strings.HasPrefix(encoded, authArgon2Prefix) {
		return verifyArgon2Password(encoded, password)
	}
	return verifyLegacyPassword(encoded, password)
}

func passwordHashNeedsUpgrade(encoded string) bool {
	return strings.HasPrefix(encoded, authHashPrefix)
}

func verifyArgon2Password(encoded string, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" || parts[3] != "m=65536,t=3,p=2" {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 16 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) != authArgon2KeyLen {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, authArgon2Time, authArgon2Memory, authArgon2Threads, authArgon2KeyLen)
	return subtle.ConstantTimeCompare(got, want) == 1
}

func verifyLegacyPassword(encoded string, password string) bool {
	parts := strings.Split(encoded, ":")
	if len(parts) != 3 || parts[0] != strings.TrimSuffix(authHashPrefix, ":") {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	got := passwordSum(salt, password)
	return subtle.ConstantTimeCompare(got[:], want) == 1
}

func passwordSum(salt []byte, password string) [32]byte {
	h := sha256.New()
	_, _ = h.Write(salt)
	_, _ = h.Write([]byte(password))
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func isAudiobookshelfRootAPIPath(path string) bool {
	switch path {
	case "/api/authorize", "/api/libraries", "/api/search", "/api/authors", "/api/series", "/api/me",
		"/api/collections", "/api/playlists", "/api/tags", "/api/genres":
		return true
	}
	for _, prefix := range []string{"/api/libraries/", "/api/authors/", "/api/series/", "/api/items/", "/api/session/", "/api/me/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}
