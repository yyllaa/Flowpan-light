package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"flowpan/app/core"
	"flowpan/app/p115"
	"flowpan/app/service"
)

const externalStorage115Prefix = "/api/v1/storage/115/"

type externalStorageScope string

const (
	externalStorageScopeRead   externalStorageScope = "read"
	externalStorageScopeWrite  externalStorageScope = "write"
	externalStorageScopeUpload externalStorageScope = "upload"
	externalStorageScopeDelete externalStorageScope = "delete"
)

type externalStorageDriver string

const (
	externalStorageDriverAuto   externalStorageDriver = "auto"
	externalStorageDriverCookie externalStorageDriver = "cookie"
	externalStorageDriverOpen   externalStorageDriver = "open"
)

type externalStorageData struct {
	Driver string `json:"driver"`
	Result any    `json:"result"`
}

type externalStorage115LogWriter struct {
	http.ResponseWriter
	status int
}

func (w *externalStorage115LogWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *externalStorage115LogWriter) Write(payload []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(payload)
}

type mp115SessionRequest struct {
	Session service.MP115UploadSession `json:"session"`
}

func (s *server) handleExternalStorage115(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	driverLabel, actionLabel := externalStorage115LogRoute(r.URL.Path)
	logWriter := &externalStorage115LogWriter{ResponseWriter: w}
	w = logWriter
	defer func() {
		status := logWriter.status
		if status == 0 {
			status = http.StatusOK
		}
		s.appendRuntimeLog(
			"[external-api][115] method=%s driver=%s action=%s status=%d 耗时=%s remote=%s ua=%s",
			externalStorage115LogField(r.Method),
			externalStorage115LogField(driverLabel),
			externalStorage115LogField(actionLabel),
			status,
			time.Since(started).Round(time.Millisecond),
			externalStorage115LogField(externalStorage115Remote(r)),
			externalStorage115LogField(r.UserAgent()),
		)
	}()
	defer recoverJSON(w)
	cfg, err := core.LoadConfig(s.paths)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	driver, action, ok := externalStorage115Route(r.URL.Path, cfg)
	if !ok {
		writeJSON(w, http.StatusNotFound, cloudResponse{Code: 404, Data: map[string]any{}, Msg: "外部 115 存储接口不存在"})
		return
	}
	driverLabel = string(driver)
	actionLabel = action
	scope, ok := externalStorage115Scope(action)
	if !ok {
		writeJSON(w, http.StatusNotFound, cloudResponse{Code: 404, Data: map[string]any{}, Msg: "外部 115 存储接口不存在"})
		return
	}
	if !externalStorage115Authorized(w, r, cfg, scope) {
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := dispatchExternalStorage115(r, flowpan, driver, action)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, externalStorageData{Driver: string(driver), Result: result})
}

func externalStorage115LogRoute(requestPath string) (string, string) {
	rest := strings.Trim(strings.TrimPrefix(requestPath, externalStorage115Prefix), "/")
	if rest == "" {
		return "", ""
	}
	parts := strings.Split(rest, "/")
	driver := strings.TrimSpace(parts[0])
	action := ""
	if len(parts) > 1 {
		action = strings.Join(parts[1:], "/")
	}
	return driver, action
}

func externalStorage115Remote(r *http.Request) string {
	if value := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); value != "" {
		if first, _, ok := strings.Cut(value, ","); ok {
			return strings.TrimSpace(first)
		}
		return value
	}
	if value := strings.TrimSpace(r.Header.Get("X-Real-IP")); value != "" {
		return value
	}
	return r.RemoteAddr
}

func externalStorage115LogField(value string) string {
	value = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(value))
	if value == "" {
		return "-"
	}
	runes := []rune(value)
	if len(runes) > 160 {
		return string(runes[:160]) + "..."
	}
	return value
}

func externalStorage115Route(requestPath string, cfg core.Config) (externalStorageDriver, string, bool) {
	rest := strings.Trim(strings.TrimPrefix(requestPath, externalStorage115Prefix), "/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[0] == "" {
		return "", "", false
	}
	driver := externalStorageDriver(strings.ToLower(strings.TrimSpace(parts[0])))
	switch driver {
	case externalStorageDriverAuto:
		driver = externalStorageDriverCookie
		if cfg.UseOpenAPI && (strings.TrimSpace(cfg.OpenAccessToken) != "" || strings.TrimSpace(cfg.OpenRefreshToken) != "") {
			driver = externalStorageDriverOpen
		}
	case externalStorageDriverCookie, externalStorageDriverOpen:
	default:
		return "", "", false
	}
	return driver, strings.Join(parts[1:], "/"), true
}

func externalStorage115Scope(action string) (externalStorageScope, bool) {
	switch action {
	case "dir/list", "dir/list-page", "search", "item", "usage", "download-url":
		return externalStorageScopeRead, true
	case "dir/ensure", "move/check-conflict", "move", "copy", "paste", "rename", "star":
		return externalStorageScopeWrite, true
	case "delete":
		return externalStorageScopeDelete, true
	case "upload/file", "upload/init", "upload/start", "upload/resume", "upload/list-parts", "upload/part-url", "upload/complete":
		return externalStorageScopeUpload, true
	default:
		return "", false
	}
}

func externalStorage115Authorized(w http.ResponseWriter, r *http.Request, cfg core.Config, scope externalStorageScope) bool {
	if !cfg.ExternalAPIEnabled || strings.TrimSpace(cfg.ExternalAPIToken) == "" {
		writeJSON(w, http.StatusForbidden, cloudResponse{Code: 403, Data: map[string]any{}, Msg: "外部 115 存储 API 未启用"})
		return false
	}
	token := externalStorage115RequestToken(r)
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(cfg.ExternalAPIToken)) != 1 {
		writeJSON(w, http.StatusUnauthorized, cloudResponse{Code: 401, Data: map[string]any{}, Msg: "外部 115 存储 API 密钥不匹配"})
		return false
	}
	if !externalStorage115ScopeAllowed(cfg.ExternalAPIScopes, scope) {
		writeJSON(w, http.StatusForbidden, cloudResponse{Code: 403, Data: map[string]any{}, Msg: "外部 115 存储 API 权限不足: " + string(scope)})
		return false
	}
	return true
}

func externalStorage115RequestToken(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		if value := strings.TrimSpace(auth[7:]); value != "" {
			return value
		}
	}
	for _, header := range []string{"X-Flowpan-External-Token", "X-Flowpan-Token"} {
		if value := strings.TrimSpace(r.Header.Get(header)); value != "" {
			return value
		}
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func externalStorage115ScopeAllowed(scopes string, required externalStorageScope) bool {
	normalized := core.NormalizeExternalAPIScopes(scopes)
	if normalized == "admin" {
		return true
	}
	for _, part := range strings.Split(normalized, ",") {
		if strings.TrimSpace(part) == string(required) {
			return true
		}
	}
	return false
}

func dispatchExternalStorage115(r *http.Request, flowpan *service.Flowpan, driver externalStorageDriver, action string) (any, error) {
	switch action {
	case "dir/ensure":
		var payload mp115DirRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenEnsureDirUnder(r.Context(), payload.cid(), payload.Path)
		}
		return flowpan.MP115EnsureDirUnder(r.Context(), payload.cid(), payload.Path)
	case "dir/list":
		var payload mp115DirRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenListDir(r.Context(), payload.Path, payload.cid(), payload.Storage)
		}
		return flowpan.MP115ListDir(r.Context(), payload.Path, payload.cid(), payload.Storage)
	case "dir/list-page":
		if driver == externalStorageDriverOpen {
			var payload mp115OpenStorageListRequest
			if err := decodeExternalStorage115JSON(r, &payload); err != nil {
				return nil, err
			}
			payload = payload.applyCIDText()
			return flowpan.MP115OpenListPageItems(r.Context(), payload.MP115OpenListOptions)
		}
		var payload mp115StorageListRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		payload = payload.applyCIDText()
		return flowpan.MP115ListPageItems(r.Context(), payload.MP115WebListOptions, payload.Storage)
	case "search":
		if driver == externalStorageDriverOpen {
			var payload mp115OpenStorageSearchRequest
			if err := decodeExternalStorage115JSON(r, &payload); err != nil {
				return nil, err
			}
			payload = payload.applyCIDText()
			return flowpan.MP115OpenSearchItems(r.Context(), payload.MP115OpenSearchOptions)
		}
		var payload mp115StorageSearchRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		payload = payload.applyCIDText()
		return flowpan.MP115SearchItems(r.Context(), payload.MP115WebSearchOptions, payload.Storage)
	case "item":
		var payload mp115DirRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenItem(r.Context(), payload.Path, payload.cid(), payload.Type, payload.Storage)
		}
		return flowpan.MP115Item(r.Context(), payload.Path, payload.cid(), payload.Type, payload.Storage)
	case "move/check-conflict":
		if driver == externalStorageDriverOpen {
			return nil, errors.New("OpenAPI 暂无移动冲突检查接口")
		}
		var payload mp115StorageIDsRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		return flowpan.MP115MoveCheckConflict(r.Context(), payload.ids(), payload.parentID())
	case "move":
		var payload mp115StorageIDsRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenMove(r.Context(), payload.ids(), payload.parentID())
		}
		return flowpan.MP115Move(r.Context(), payload.ids(), payload.parentID())
	case "copy":
		var payload mp115StorageIDsRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenCopy(r.Context(), payload.ids(), payload.parentID())
		}
		return flowpan.MP115Copy(r.Context(), payload.ids(), payload.parentID())
	case "paste":
		var payload mp115StoragePasteRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenPaste(r.Context(), payload.action(), payload.ids(), payload.parentID())
		}
		return flowpan.MP115Paste(r.Context(), payload.action(), payload.ids(), payload.parentID())
	case "rename":
		var payload mp115StorageRenameRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenRename(r.Context(), payload.id(), payload.Name)
		}
		return flowpan.MP115Rename(r.Context(), payload.id(), payload.Name)
	case "star":
		var payload mp115StorageIDsRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenStarSet(r.Context(), payload.ids(), payload.Starred)
		}
		return flowpan.MP115StarSet(r.Context(), payload.ids(), payload.Starred)
	case "delete":
		var payload mp115StorageIDsRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenDelete(r.Context(), payload.ids())
		}
		return flowpan.MP115Delete(r.Context(), payload.ids())
	case "usage":
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenUsage(r.Context())
		}
		return flowpan.MP115Usage(r.Context())
	case "download-url":
		var payload mp115OpenDownloadURLRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		pickcode := mp115OpenVideoPickcodeRequest{Pickcode: payload.Pickcode, PickCode: payload.PickCode}.pickcode()
		if driver == externalStorageDriverOpen {
			return flowpan.MP115OpenDownloadURL(r.Context(), pickcode, mp115OpenUserAgent(r, payload.UserAgent))
		}
		return flowpan.MP115DownloadURL(r.Context(), pickcode, mp115OpenUserAgent(r, payload.UserAgent))
	case "upload/file":
		if driver != externalStorageDriverOpen {
			return nil, errors.New("upload/file 仅支持 OpenAPI，Cookie 请使用分片上传桥接")
		}
		var payload mp115OpenUploadFileRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		return flowpan.MP115OpenUploadFile(r.Context(), p115.OpenUploadOptions{
			LocalPath: payload.LocalPath,
			Name:      payload.Name,
			TargetCID: payload.targetCID(),
			PartSize:  payload.PartSize,
		})
	case "upload/init":
		if driver == externalStorageDriverOpen {
			var payload service.MP115OpenUploadInitRequest
			if err := decodeExternalStorage115JSON(r, &payload); err != nil {
				return nil, err
			}
			return flowpan.MP115OpenUploadInit(r.Context(), payload)
		}
		var payload service.MP115UploadInitRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		return flowpan.MP115UploadInit(r.Context(), payload)
	case "upload/start":
		if driver == externalStorageDriverOpen {
			session, err := decodeExternalStorage115OpenUploadSession(r)
			if err != nil {
				return nil, err
			}
			return flowpan.MP115OpenUploadStart(r.Context(), session)
		}
		session, err := decodeExternalStorage115UploadSession(r)
		if err != nil {
			return nil, err
		}
		return flowpan.MP115UploadStart(r.Context(), session)
	case "upload/resume":
		if driver == externalStorageDriverOpen {
			session, err := decodeExternalStorage115OpenUploadSession(r)
			if err != nil {
				return nil, err
			}
			return flowpan.MP115OpenUploadResume(r.Context(), session)
		}
		session, err := decodeExternalStorage115UploadSession(r)
		if err != nil {
			return nil, err
		}
		return flowpan.MP115UploadResume(r.Context(), session)
	case "upload/list-parts":
		if driver == externalStorageDriverOpen {
			session, err := decodeExternalStorage115OpenUploadSession(r)
			if err != nil {
				return nil, err
			}
			return flowpan.MP115OpenUploadListParts(r.Context(), session)
		}
		session, err := decodeExternalStorage115UploadSession(r)
		if err != nil {
			return nil, err
		}
		return flowpan.MP115UploadListParts(r.Context(), session)
	case "upload/part-url":
		if driver == externalStorageDriverOpen {
			var payload mp115OpenPartURLRequest
			if err := decodeExternalStorage115JSON(r, &payload); err != nil {
				return nil, err
			}
			return flowpan.MP115OpenUploadPartURL(r.Context(), payload.Session, payload.PartNumber)
		}
		var payload mp115PartURLRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		return flowpan.MP115UploadPartURL(r.Context(), payload.Session, payload.PartNumber)
	case "upload/complete":
		if driver == externalStorageDriverOpen {
			var payload mp115OpenCompleteRequest
			if err := decodeExternalStorage115JSON(r, &payload); err != nil {
				return nil, err
			}
			return flowpan.MP115OpenUploadComplete(r.Context(), payload.Session, payload.Parts)
		}
		var payload mp115CompleteRequest
		if err := decodeExternalStorage115JSON(r, &payload); err != nil {
			return nil, err
		}
		return flowpan.MP115UploadComplete(r.Context(), payload.Session, payload.Parts)
	default:
		return nil, errors.New("外部 115 存储接口不存在")
	}
}

func decodeExternalStorage115JSON(r *http.Request, out any) error {
	if err := json.NewDecoder(r.Body).Decode(out); err != nil {
		return errors.New("请求体格式错误")
	}
	return nil
}

func decodeExternalStorage115UploadSession(r *http.Request) (service.MP115UploadSession, error) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return service.MP115UploadSession{}, errors.New("请求体读取失败")
	}
	var wrapped mp115SessionRequest
	if err := json.Unmarshal(data, &wrapped); err == nil && hasExternalStorage115UploadSession(wrapped.Session) {
		return wrapped.Session, nil
	}
	var session service.MP115UploadSession
	if err := json.Unmarshal(data, &session); err != nil {
		return service.MP115UploadSession{}, errors.New("请求体格式错误")
	}
	return session, nil
}

func decodeExternalStorage115OpenUploadSession(r *http.Request) (service.MP115OpenUploadSession, error) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return service.MP115OpenUploadSession{}, errors.New("请求体读取失败")
	}
	var wrapped mp115OpenSessionRequest
	if err := json.Unmarshal(data, &wrapped); err == nil && hasMP115OpenUploadSession(wrapped.Session) {
		return wrapped.Session, nil
	}
	var session service.MP115OpenUploadSession
	if err := json.Unmarshal(data, &session); err != nil {
		return service.MP115OpenUploadSession{}, errors.New("请求体格式错误")
	}
	return session, nil
}

func hasExternalStorage115UploadSession(session service.MP115UploadSession) bool {
	return strings.TrimSpace(session.Name) != "" ||
		strings.TrimSpace(session.Pickcode) != "" ||
		strings.TrimSpace(session.UploadID) != "" ||
		strings.TrimSpace(session.Bucket) != "" ||
		strings.TrimSpace(session.Object) != "" ||
		session.FileID != 0 ||
		session.Size != 0
}
