package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"flowpan/app/audiobook"
	"flowpan/app/core"
)

const (
	audiobookshelfBasePath       = "/audiobookshelf"
	audiobookshelfServerVersion  = "2.37.2"
	audiobookshelfTokenVersion   = "abs-v1"
	audiobookshelfAccessPurpose  = "access"
	audiobookshelfRefreshPurpose = "refresh"
	audiobookshelfAccessTTL      = time.Hour
	audiobookshelfRefreshTTL     = 30 * 24 * time.Hour
	audiobookshelfConfigCacheTTL = 30 * time.Second
)

var (
	errAudiobookshelfTokenInvalid = errors.New("invalid token")
	errAudiobookshelfTokenExpired = errors.New("expired token")
	errAudiobookshelfTokenPurpose = errors.New("invalid token purpose")
)

type audiobookshelfAuth struct {
	paths         core.Paths
	now           func() time.Time
	configMu      sync.Mutex
	cachedConfig  core.Config
	configExpires time.Time
}

type audiobookshelfCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type audiobookshelfInitRequest struct {
	NewRoot audiobookshelfCredentials `json:"newRoot"`
}

type audiobookshelfError struct {
	Error string `json:"error"`
}

func newAudiobookshelfAuth(paths core.Paths) *audiobookshelfAuth {
	return &audiobookshelfAuth{
		paths: paths,
		now:   time.Now,
	}
}

func (a *audiobookshelfAuth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch audiobookshelfRoutePath(r.URL.Path) {
	case "/status":
		a.handleStatus(w, r)
	case "/init":
		a.handleInit(w, r)
	case "/ping":
		a.handlePing(w, r)
	case "/login":
		a.handleLogin(w, r)
	case "/auth/refresh":
		a.handleRefresh(w, r)
	case "/api/authorize":
		a.handleAuthorize(w, r)
	default:
		writeJSON(w, http.StatusNotFound, audiobookshelfError{Error: "Not found"})
	}
}

// handleInit mirrors the official first-run contract while reusing Flowpan's
// existing administrator account store.
func (a *audiobookshelfAuth) handleInit(w http.ResponseWriter, r *http.Request) {
	if !a.allowMethod(w, r, http.MethodPost) {
		return
	}
	var request audiobookshelfInitRequest
	if !decodeAudiobookshelfJSON(w, r, &request) {
		return
	}
	username := strings.TrimSpace(request.NewRoot.Username)
	if username == "" || strings.TrimSpace(request.NewRoot.Password) == "" {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Username and password are required"})
		return
	}
	cfg, ok := a.loadConfig(w)
	if !ok {
		return
	}
	if authConfigured(cfg) {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Server is already initialized"})
		return
	}
	hash, err := hashPassword(request.NewRoot.Password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	cfg.AuthUsername = username
	cfg.AuthPasswordHash = hash
	if err := core.SaveConfig(a.paths, cfg); err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	a.cacheConfig(cfg)
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}

// requireAccessToken is shared by auth and any later Audiobookshelf API routes.
func (a *audiobookshelfAuth) requireAccessToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := a.authenticateAccess(w, r); !ok {
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *audiobookshelfAuth) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !a.allowMethod(w, r, http.MethodGet) {
		return
	}
	cfg, ok := a.loadConfig(w)
	if !ok {
		return
	}
	initialized := authConfigured(cfg)
	payload := map[string]any{
		"app":           "audiobookshelf",
		"serverVersion": audiobookshelfServerVersion,
		"isInit":        initialized,
		"language":      "en-us",
		"authMethods":   []string{"local"},
		"authFormData":  map[string]any{},
	}
	if !initialized {
		payload["ConfigPath"] = a.paths.ConfigDir
		payload["MetadataPath"] = a.paths.MediaDir
	}
	writeJSON(w, http.StatusOK, payload)
}

func (a *audiobookshelfAuth) handlePing(w http.ResponseWriter, r *http.Request) {
	if !a.allowMethod(w, r, http.MethodGet) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"success": true})
}

func (a *audiobookshelfAuth) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !a.allowMethod(w, r, http.MethodPost) {
		return
	}
	var credentials audiobookshelfCredentials
	if !decodeAudiobookshelfJSON(w, r, &credentials) {
		return
	}
	cfg, ok := a.loadConfig(w)
	if !ok {
		return
	}
	if !authConfigured(cfg) || !strings.EqualFold(strings.TrimSpace(credentials.Username), cfg.AuthUsername) || !verifyPassword(cfg.AuthPasswordHash, credentials.Password) {
		writeJSON(w, http.StatusUnauthorized, audiobookshelfError{Error: "Unauthorized"})
		return
	}

	now := a.now()
	accessToken := a.issueToken(cfg, audiobookshelfAccessPurpose, now.Add(audiobookshelfAccessTTL))
	refreshExpires := now.Add(audiobookshelfRefreshTTL)
	refreshToken := a.issueToken(cfg, audiobookshelfRefreshPurpose, refreshExpires)
	if err := audiobook.RegisterRefreshToken(r.Context(), a.paths.ConfigDir, refreshToken, audiobookshelfUserID(cfg.AuthUsername), now, refreshExpires); err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}

	returnTokens := strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Return-Tokens")), "true")
	if !returnTokens {
		a.setRefreshCookie(w, r, refreshToken, refreshExpires)
	}
	payload, err := a.loginPayload(r.Context(), cfg, accessToken, refreshToken, returnTokens, true)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (a *audiobookshelfAuth) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if !a.allowMethod(w, r, http.MethodPost) {
		return
	}
	refreshToken, returnToken := audiobookshelfRefreshToken(r)
	if refreshToken == "" {
		writeJSON(w, http.StatusUnauthorized, audiobookshelfError{Error: "No refresh token provided"})
		return
	}
	cfg, ok := a.loadConfig(w)
	if !ok {
		return
	}
	if !authConfigured(cfg) {
		writeJSON(w, http.StatusUnauthorized, audiobookshelfError{Error: "Invalid refresh token"})
		return
	}
	if err := a.validateToken(cfg, refreshToken, audiobookshelfRefreshPurpose); err != nil {
		message := "Invalid refresh token"
		if errors.Is(err, errAudiobookshelfTokenExpired) {
			message = "Refresh token expired"
		} else if errors.Is(err, errAudiobookshelfTokenPurpose) {
			message = "Invalid token type"
		}
		writeJSON(w, http.StatusUnauthorized, audiobookshelfError{Error: message})
		return
	}

	now := a.now()
	accessToken := a.issueToken(cfg, audiobookshelfAccessPurpose, now.Add(audiobookshelfAccessTTL))
	refreshExpires := now.Add(audiobookshelfRefreshTTL)
	rotatedRefreshToken := a.issueToken(cfg, audiobookshelfRefreshPurpose, refreshExpires)
	rotated, err := audiobook.RotateRefreshToken(r.Context(), a.paths.ConfigDir, refreshToken, rotatedRefreshToken, audiobookshelfUserID(cfg.AuthUsername), now, refreshExpires)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	if !rotated {
		writeJSON(w, http.StatusUnauthorized, audiobookshelfError{Error: "Invalid refresh token"})
		return
	}

	payload, err := a.loginPayload(r.Context(), cfg, accessToken, rotatedRefreshToken, returnToken, true)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	a.setRefreshCookie(w, r, rotatedRefreshToken, refreshExpires)
	writeJSON(w, http.StatusOK, payload)
}

func (a *audiobookshelfAuth) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	if !a.allowMethod(w, r, http.MethodPost) {
		return
	}
	cfg, token, ok := a.authenticateAccess(w, r)
	if !ok {
		return
	}
	payload, err := a.loginPayload(r.Context(), cfg, token, "", false, false)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (a *audiobookshelfAuth) authenticateAccess(w http.ResponseWriter, r *http.Request) (core.Config, string, bool) {
	cfg, ok := a.loadConfig(w)
	if !ok {
		return core.Config{}, "", false
	}
	token := audiobookshelfRequestToken(r)
	if !authConfigured(cfg) || token == "" || a.validateToken(cfg, token, audiobookshelfAccessPurpose) != nil {
		writeJSON(w, http.StatusUnauthorized, audiobookshelfError{Error: "Unauthorized"})
		return core.Config{}, "", false
	}
	return cfg, token, true
}

func (a *audiobookshelfAuth) loginPayload(ctx context.Context, cfg core.Config, token string, refreshToken string, returnRefreshToken bool, includeSessionTokens bool) (map[string]any, error) {
	nowMillis := a.now().UnixMilli()
	userID := audiobookshelfUserID(cfg.AuthUsername)
	mediaProgress, bookmarks, err := a.loadUserState(ctx, userID)
	if err != nil {
		return nil, err
	}
	user := map[string]any{
		"id":                              userID,
		"username":                        cfg.AuthUsername,
		"email":                           nil,
		"type":                            "root",
		"token":                           nil,
		"mediaProgress":                   mediaProgress,
		"seriesHideFromContinueListening": []string{},
		"bookmarks":                       bookmarks,
		"isActive":                        true,
		"isLocked":                        false,
		"lastSeen":                        nowMillis,
		"createdAt":                       nowMillis,
		"permissions": map[string]any{
			"download":                  true,
			"update":                    true,
			"delete":                    true,
			"upload":                    true,
			"createEreader":             true,
			"accessAllLibraries":        true,
			"accessAllTags":             true,
			"accessExplicitContent":     true,
			"selectedTagsNotAccessible": false,
		},
		"librariesAccessible": []string{audiobookLibraryID},
		"itemTagsAccessible":  []string{},
		"itemTagsSelected":    []string{},
		"hasOpenIDLink":       false,
	}
	if includeSessionTokens {
		// Keep the legacy alias only on login/refresh, never on authorize.
		user["token"] = token
		user["accessToken"] = token
		if returnRefreshToken {
			user["refreshToken"] = refreshToken
		} else {
			user["refreshToken"] = nil
		}
	}
	return map[string]any{
		"user":                 user,
		"userDefaultLibraryId": audiobookLibraryID,
		"serverSettings":       audiobookshelfServerSettings(),
		"ereaderDevices":       []any{},
		"Source":               "docker",
	}, nil
}

func audiobookshelfServerSettings() map[string]any {
	return map[string]any{
		"version":               audiobookshelfServerVersion,
		"language":              "en-us",
		"authActiveAuthMethods": []string{"local"},
	}
}

func (a *audiobookshelfAuth) loadUserState(ctx context.Context, userID string) ([]any, []any, error) {
	store, err := audiobook.Open(a.paths.ConfigDir)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = store.Close() }()

	progress, err := store.ListProgress(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	mediaProgress := make([]any, 0, len(progress))
	for _, item := range progress {
		mediaProgress = append(mediaProgress, audiobookshelfProgressPayload(item))
	}
	storedBookmarks, err := store.ListUserBookmarks(ctx, userID, audiobook.MaxPageSize)
	if err != nil {
		return nil, nil, err
	}
	bookmarks := make([]any, 0, len(storedBookmarks))
	for _, item := range storedBookmarks {
		bookmarks = append(bookmarks, audiobookshelfBookmarkPayload(item))
	}
	return mediaProgress, bookmarks, nil
}

func (a *audiobookshelfAuth) issueToken(cfg core.Config, purpose string, expires time.Time) string {
	payload := strings.Join([]string{
		audiobookshelfTokenVersion,
		purpose,
		strconv.FormatInt(expires.Unix(), 10),
		randomToken(18),
	}, ".")
	mac := hmac.New(sha256.New, []byte(cfg.AuthPasswordHash))
	_, _ = mac.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *audiobookshelfAuth) validateToken(cfg core.Config, token string, purpose string) error {
	if len(token) > 2048 {
		return errAudiobookshelfTokenInvalid
	}
	parts := strings.Split(token, ".")
	if len(parts) != 5 || parts[0] != audiobookshelfTokenVersion {
		return errAudiobookshelfTokenInvalid
	}
	expires, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return errAudiobookshelfTokenInvalid
	}
	payload := strings.Join(parts[:4], ".")
	mac := hmac.New(sha256.New, []byte(cfg.AuthPasswordHash))
	_, _ = mac.Write([]byte(payload))
	signature, err := base64.RawURLEncoding.DecodeString(parts[4])
	if err != nil || !hmac.Equal(signature, mac.Sum(nil)) {
		return errAudiobookshelfTokenInvalid
	}
	if parts[1] != purpose {
		return errAudiobookshelfTokenPurpose
	}
	if expires <= a.now().Unix() {
		return errAudiobookshelfTokenExpired
	}
	return nil
}

func (a *audiobookshelfAuth) setRefreshCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	secure := r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     "refresh_token",
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(audiobookshelfRefreshTTL.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (a *audiobookshelfAuth) loadConfig(w http.ResponseWriter) (core.Config, bool) {
	now := time.Now()
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if now.Before(a.configExpires) {
		return a.cachedConfig, true
	}
	cfg, err := core.LoadConfig(a.paths)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, audiobookshelfError{Error: "Internal server error"})
		return core.Config{}, false
	}
	a.cachedConfig = cfg
	a.configExpires = now.Add(audiobookshelfConfigCacheTTL)
	return cfg, true
}

func (a *audiobookshelfAuth) cacheConfig(cfg core.Config) {
	a.configMu.Lock()
	a.cachedConfig = cfg
	a.configExpires = time.Now().Add(audiobookshelfConfigCacheTTL)
	a.configMu.Unlock()
}
func (a *audiobookshelfAuth) allowMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	writeJSON(w, http.StatusMethodNotAllowed, audiobookshelfError{Error: "Method not allowed"})
	return false
}

func audiobookshelfRoutePath(requestPath string) string {
	if requestPath == audiobookshelfBasePath {
		return "/"
	}
	if strings.HasPrefix(requestPath, audiobookshelfBasePath+"/") {
		return strings.TrimPrefix(requestPath, audiobookshelfBasePath)
	}
	return requestPath
}

func audiobookshelfRequestToken(r *http.Request) string {
	fields := strings.Fields(r.Header.Get("Authorization"))
	if len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") {
		return fields[1]
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func audiobookshelfRefreshToken(r *http.Request) (string, bool) {
	if token := strings.TrimSpace(r.Header.Get("X-Refresh-Token")); token != "" {
		return token, true
	}
	cookie, err := r.Cookie("refresh_token")
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(cookie.Value), false
}

func decodeAudiobookshelfJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := decoder.Decode(target); err != nil {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid request body"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, audiobookshelfError{Error: "Invalid request body"})
		return false
	}
	return true
}

func audiobookshelfUserID(username string) string {
	sum := sha256.Sum256([]byte("flowpan-audiobookshelf:" + username))
	sum[6] = (sum[6] & 0x0f) | 0x50
	sum[8] = (sum[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}
