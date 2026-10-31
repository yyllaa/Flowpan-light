package server

import (
	"context"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"flowpan/app/p115"
	"flowpan/app/service"
)

const cloudDirCacheTTL = 30 * time.Second
const cloudDirOpenOnlyTimeout = 14 * time.Second
const cloudDirCookieTimeout = 11 * time.Second

var cloudDirCache = newDirCache[dirListData]()

func (s *server) handleLoginInfo(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1"
	info, err := flowpan.GetLoginInfoCached(r.Context(), refresh)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, info)
}

func (s *server) handleLoginDiag(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1"
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	info, err := flowpan.GetMain115LoginDiagnostics(ctx, refresh)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, info)
}

func (s *server) handleLoginQRCode(w http.ResponseWriter, r *http.Request) {
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	device := r.URL.Query().Get("device")
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	token, err := flowpan.RequestLoginQRCode(ctx, device)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{
		"uid":    token.UID,
		"time":   token.Time,
		"sign":   token.Sign,
		"qrcode": token.QRCode,
	}, "\u83b7\u53d6\u4e8c\u7ef4\u7801\u6210\u529f")
}

func (s *server) handleCheckQRCode(w http.ResponseWriter, r *http.Request) {
	var payload map[string]any
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	uid, _ := payload["uid"].(string)
	timeVal, _ := payload["time"].(float64)
	sign, _ := payload["sign"].(string)
	token := p115.QRToken{
		UID:  uid,
		Time: int64(timeVal),
		Sign: sign,
	}
	if uid == "" || sign == "" {
		writeAPIBadRequest(w, "uid\u3001time\u3001sign \u4e0d\u80fd\u4e3a\u7a7a")
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	status, msg, err := flowpan.CheckLoginQRCode(ctx, token)
	if err != nil {
		writeJSON(w, http.StatusOK, cloudResponse{
			Code: 200,
			Data: map[string]any{
				"status": 0,
				"msg":    err.Error(),
			},
			Msg: err.Error(),
		})
		return
	}
	writeAPIOK(w, map[string]any{
		"status": status,
		"msg":    msg,
	}, "\u83b7\u53d6\u4e8c\u7ef4\u7801\u72b6\u6001\u6210\u529f")
}

func (s *server) handleBindDevice(w http.ResponseWriter, r *http.Request) {
	var payload map[string]any
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	uid, _ := payload["uid"].(string)
	app, _ := payload["app"].(string)
	if uid == "" {
		writeAPIBadRequest(w, "uid \u4e0d\u80fd\u4e3a\u7a7a")
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	result, err := flowpan.BindDeviceLogin(ctx, uid, app)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{
		"user_id":      result.UserID,
		"device":       result.Device,
		"device_name":  result.DeviceName,
		"cookies_path": result.CookiesPath,
	}, "\u767b\u5f55\u6210\u529f")
}

func (s *server) handleOpenAPIBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload map[string]any
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	appIDVal, _ := payload["app_id"].(float64)
	appID := int64(appIDVal)
	if appID <= 0 {
		writeAPIBadRequest(w, "AppID \u4e0d\u80fd\u4e3a\u7a7a")
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// Keep OpenAPI bootstrap tied to the service lifetime rather than the
	// browser request so a transient fetch abort does not cancel token setup.
	ctx, cancel := context.WithTimeout(s.runtime.context(), 150*time.Second)
	defer cancel()
	result, err := flowpan.BootstrapOpenAPIFromCookies(ctx, appID)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{
		"app_id":  result.AppID,
		"message": result.Message,
		"enabled": true,
	}, result.Message)
}

func (s *server) handleLocalDirs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	data, err := listLocalDirs(r.URL.Query().Get("path"), r.URL.Query().Get("only_dirs") == "1")
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, data)
}

func (s *server) handleCloudDirs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	target := p115.CleanPath(r.URL.Query().Get("path"))
	cfg := flowpan.Config()
	useOpen := flowpan.OpenAPIEnabled()
	cookieConfigured := flowpan.Main115CookieConfigured()
	if useOpen {
		if strings.TrimSpace(cfg.OpenAccessToken) == "" && strings.TrimSpace(cfg.OpenRefreshToken) == "" {
			writeAPIBadRequest(w, "115 OpenAPI 未授权，请先在账号入口完成 115 登录")
			return
		}
	} else if !cookieConfigured {
		writeAPIBadRequest(w, "115 未登录，请先在账号入口完成 115 登录")
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1"
	targetCID := queryInt64(r.URL.Query().Get("cid"))
	parentCID := queryInt64(r.URL.Query().Get("parent_cid"))
	onlyDirs := r.URL.Query().Get("only_dirs") == "1"
	if !useOpen {
		ctx, cancel := context.WithTimeout(r.Context(), cloudDirCookieTimeout)
		defer cancel()
		data, err := loadCloudDirData(ctx, s.home, target, targetCID, parentCID, false, refresh, onlyDirs, flowpan)
		if err != nil {
			writeAPIBadRequest(w, cloudDirError(err, false))
			return
		}
		writeAPIOK(w, data)
		return
	}
	openCtx, openCancel := context.WithTimeout(r.Context(), cloudDirOpenOnlyTimeout)
	data, err := loadCloudDirData(openCtx, s.home, target, targetCID, parentCID, true, refresh, onlyDirs, flowpan)
	openCancel()
	if err != nil {
		writeAPIBadRequest(w, cloudDirError(err, true))
		return
	}
	writeAPIOK(w, data)
}

func loadCloudDirData(ctx context.Context, home string, target string, targetCID int64, parentCID int64, useOpen bool, refresh bool, onlyDirs bool, flowpan *service.Flowpan) (dirListData, error) {
	key := strings.Join([]string{
		home,
		strconv.FormatBool(useOpen),
		strconv.FormatBool(onlyDirs),
		strconv.FormatInt(targetCID, 10),
		strconv.FormatInt(parentCID, 10),
		target,
	}, "\x00")
	return cachedCloudDirData(ctx, key, refresh, func(ctx context.Context) (dirListData, error) {
		current, items, err := flowpan.ListDirWithCID(ctx, target, targetCID, parentCID, useOpen)
		if err != nil {
			return dirListData{}, err
		}
		return buildDirListData(target, current, items, onlyDirs), nil
	})
}

func buildDirListData(target string, current p115.Entry, items []p115.Entry, onlyDirs bool) dirListData {
	var out []dirItem
	for _, item := range items {
		if onlyDirs && !item.IsDir {
			continue
		}
		if item.Path == "" && item.Name != "" {
			item.Path = path.Join(target, item.Name)
			if !strings.HasPrefix(item.Path, "/") {
				item.Path = "/" + item.Path
			}
		}
		out = append(out, dirItemFrom115Entry(item))
	}
	sortDirItems(out)
	parent := ""
	if target != "/" {
		parent = path.Dir(target)
		if parent == "." {
			parent = "/"
		}
	}
	return dirListData{
		Current:       target,
		CurrentID:     current.ID,
		CurrentIDText: strconv.FormatInt(current.ID, 10),
		ParentID:      current.ParentID,
		ParentIDText:  strconv.FormatInt(current.ParentID, 10),
		Parent:        parent,
		Items:         out,
	}
}

func dirItemFrom115Entry(entry p115.Entry) dirItem {
	itemType := "file"
	if entry.IsDir {
		itemType = "dir"
	}
	return dirItem{
		Name:         entry.Name,
		Path:         entry.Path,
		Type:         itemType,
		IsDir:        entry.IsDir,
		ID:           entry.ID,
		IDText:       strconv.FormatInt(entry.ID, 10),
		ParentID:     entry.ParentID,
		ParentIDText: strconv.FormatInt(entry.ParentID, 10),
		Size:         entry.Size,
		SizeText:     formatDirItemSize(entry.Size),
		Pickcode:     entry.Pickcode,
		SHA1:         entry.SHA1,
		UpdateTime:   entry.UpdateTime,
		ModifiedAt:   formatDirItemUnixTime(entry.UpdateTime),
	}
}

func sortDirItems(items []dirItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
}

func formatDirItemSize(size int64) string {
	if size <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	value := float64(size)
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return strconv.FormatInt(size, 10) + " B"
	}
	return strconv.FormatFloat(value, 'f', 2, 64) + " " + units[unit]
}

func formatDirItemUnixTime(value int64) string {
	if value <= 0 {
		return ""
	}
	return time.Unix(value, 0).Format("2006-01-02 15:04:05")
}

func cachedCloudDirData(ctx context.Context, key string, refresh bool, load func(context.Context) (dirListData, error)) (dirListData, error) {
	return cloudDirCache.load(ctx, key, refresh, cloudDirCacheTTL, cloneDirListData, load)
}

func queryInt64(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 0 {
		return 0
	}
	return parsed
}

func cloneDirListData(data dirListData) dirListData {
	data.Items = append([]dirItem(nil), data.Items...)
	return data
}

func cloudDirError(err error, useOpen bool) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return "读取115目录失败"
	}
	lower := strings.ToLower(msg)
	if useOpen && strings.Contains(lower, "40140117") {
		return "读取115目录失败：OpenAPI 刷新过于频繁，请稍后再试；Cookie 登录不受影响"
	}
	if useOpen && (p115.IsOpenRefreshTokenError(err) ||
		strings.Contains(lower, "40140116") ||
		strings.Contains(lower, "refresh_token") ||
		strings.Contains(lower, "refresh token")) {
		return "读取115目录失败：OpenAPI 授权已失效，请重新授权"
	}
	if useOpen && (strings.Contains(lower, "openapi") || strings.Contains(lower, "access_token") || strings.Contains(lower, "authorization")) {
		return "读取115目录失败：请检查 OpenAPI 授权状态"
	}
	if strings.Contains(msg, "HTTP 405") {
		if useOpen {
			return "读取115目录失败：OpenAPI 接口返回 405，请检查授权状态或稍后再试"
		}
		return "读取115目录失败：115 网页接口返回 405，请检查 115 Cookie 登录状态或稍后再试"
	}
	if strings.Contains(lower, "<!doctype") || strings.Contains(lower, "<html") || len(msg) > 200 {
		if useOpen {
			return "读取115目录失败，请检查 OpenAPI 授权状态"
		}
		return "读取115目录失败，请检查 115 Cookie 登录状态"
	}
	return msg
}
