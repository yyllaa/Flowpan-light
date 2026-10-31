package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"flowpan/app/p115"
	"flowpan/app/service"
)

func (s *server) handleSub115Config(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	handleFlowpanConfigWithAfter[service.Sub115ConfigPayload](s, w, r,
		func(flowpan *service.Flowpan) any { return flowpan.Sub115Config() },
		func(flowpan *service.Flowpan, payload service.Sub115ConfigPayload) (any, error) {
			return flowpan.SaveSub115Config(payload)
		},
		func(flowpan *service.Flowpan, result any) (any, error) {
			if saved, ok := result.(service.Sub115ConfigPayload); ok {
				s.appendRuntimeLog("[115-sub] config saved enabled=%t target=%s", saved.Enabled, saved.ReceivePath)
			}
			s.resetEmbyProxyRuntime()
			return result, nil
		},
		"小号配置已保存",
	)
}

func (s *server) handleSub115LoginInfo(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1"
	info, err := flowpan.GetSub115LoginInfoCached(r.Context(), refresh)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, info)
}

func (s *server) handleSub115LoginDiag(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	refresh := r.URL.Query().Get("refresh") == "1"
	info, err := flowpan.GetSub115LoginDiagnostics(ctx, refresh)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, info)
}

func (s *server) handleSub115LoginQRCode(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	device := r.URL.Query().Get("device")
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	token, err := flowpan.RequestSub115LoginQRCode(ctx, device)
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

func (s *server) handleSub115CheckQRCode(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	var payload map[string]any
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	uid, _ := payload["uid"].(string)
	timeVal, _ := payload["time"].(float64)
	sign, _ := payload["sign"].(string)
	token := p115.QRToken{UID: uid, Time: int64(timeVal), Sign: sign}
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
	status, msg, err := flowpan.CheckSub115QRCode(ctx, token)
	if err != nil {
		writeJSON(w, http.StatusOK, cloudResponse{
			Code: 200,
			Data: map[string]any{"status": 0, "msg": err.Error()},
			Msg:  err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, cloudResponse{
		Code: 200,
		Data: map[string]any{"status": status, "msg": msg},
		Msg:  "\u83b7\u53d6\u4e8c\u7ef4\u7801\u72b6\u6001\u6210\u529f",
	})
}

func (s *server) handleSub115BindDevice(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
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
	result, err := flowpan.BindSub115DeviceLogin(ctx, uid, app)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	s.appendRuntimeLog("[115-sub] login ok user_id=%d device=%s cookie=%s", result.UserID, result.Device, result.CookiesPath)
	writeAPIOK(w, map[string]any{
		"user_id":      result.UserID,
		"device":       result.Device,
		"device_name":  result.DeviceName,
		"cookies_path": result.CookiesPath,
	}, "\u5c0f\u53f7\u767b\u5f55\u6210\u529f")
}

func (s *server) handleSub115Dirs(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	data, err := flowpan.ListSub115DirsWithCID(
		ctx,
		r.URL.Query().Get("path"),
		queryInt64(r.URL.Query().Get("cid")),
		queryInt64(r.URL.Query().Get("parent_cid")),
		r.URL.Query().Get("only_dirs") == "1",
	)
	if err != nil {
		writeAPIBadRequest(w, sub115DirError(err))
		return
	}
	writeAPIOK(w, data)
}

func (s *server) handleSub115PoolConfig(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeAPIOK(w, flowpan.Sub115PoolConfig())
	case http.MethodPost:
		var payload service.Sub115PoolConfigPayload
		if !decodeRequestJSON(w, r, &payload) {
			return
		}
		saved, err := flowpan.SaveSub115PoolConfig(payload)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		s.resetEmbyProxyRuntime()
		writeAPIOK(w, saved, "号池规则已保存")
	default:
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}

func (s *server) handleSub115PoolLoginInfo(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	refresh := r.URL.Query().Get("refresh") == "1"
	info, err := flowpan.GetSub115PoolLoginInfoCached(ctx, r.URL.Query().Get("account_id"), refresh)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, info)
}

func (s *server) handleSub115PoolLoginDiag(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	refresh := r.URL.Query().Get("refresh") == "1"
	info, err := flowpan.GetSub115PoolLoginDiagnostics(ctx, r.URL.Query().Get("account_id"), refresh)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, info)
}

func (s *server) handleSub115PoolLoginQRCode(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	accountID := r.URL.Query().Get("account_id")
	device := r.URL.Query().Get("device")
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	token, err := flowpan.RequestSub115PoolLoginQRCode(ctx, accountID, device)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{
		"uid":    token.UID,
		"time":   token.Time,
		"sign":   token.Sign,
		"qrcode": token.QRCode,
	}, "获取二维码成功")
}

func (s *server) handleSub115PoolCheckQRCode(w http.ResponseWriter, r *http.Request) {
	s.handleSub115CheckQRCode(w, r)
}

func (s *server) handleSub115PoolBindDevice(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	var payload map[string]any
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	accountID, _ := payload["account_id"].(string)
	uid, _ := payload["uid"].(string)
	app, _ := payload["app"].(string)
	if accountID == "" {
		writeAPIBadRequest(w, "account_id 不能为空")
		return
	}
	if uid == "" {
		writeAPIBadRequest(w, "uid 不能为空")
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	result, err := flowpan.BindSub115PoolDeviceLogin(ctx, accountID, uid, app)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	s.resetEmbyProxyRuntime()
	s.appendRuntimeLog("[115-sub] pool login ok account=%s user_id=%d device=%s", accountID, result.UserID, result.Device)
	writeAPIOK(w, map[string]any{
		"user_id":      result.UserID,
		"device":       result.Device,
		"device_name":  result.DeviceName,
		"cookies_path": result.CookiesPath,
	}, "号池小号登录成功")
}

func (s *server) handleSub115PoolDirs(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	data, err := flowpan.ListSub115PoolDirsWithCID(
		ctx,
		r.URL.Query().Get("account_id"),
		r.URL.Query().Get("path"),
		queryInt64(r.URL.Query().Get("cid")),
		queryInt64(r.URL.Query().Get("parent_cid")),
		r.URL.Query().Get("only_dirs") == "1",
	)
	if err != nil {
		writeAPIBadRequest(w, sub115DirError(err))
		return
	}
	writeAPIOK(w, data)
}

func sub115DirError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return "读取小号目录失败"
	}
	if len(msg) > 200 || strings.Contains(strings.ToLower(msg), "<!doctype") || strings.Contains(strings.ToLower(msg), "<html") {
		return "读取小号目录失败，请确认小号已登录"
	}
	return msg
}
