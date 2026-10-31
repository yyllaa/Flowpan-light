package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"flowpan/app/service"
)

func (s *server) handlePluginRE0(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	f, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	action := strings.TrimPrefix(r.URL.Path, "/api/plugins/re0/")
	if action == "config" {
		switch r.Method {
		case http.MethodGet:
			writeAPIOK(w, f.RE0Config())
		case http.MethodPost:
			var c service.RE0Config
			if !decodeRequestJSON(w, r, &c) {
				return
			}
			result, err := f.SaveRE0Config(c)
			if err != nil {
				writeAPIBadRequestErr(w, err)
				return
			}
			writeAPIOK(w, result, "RE0 配置已保存")
		default:
			writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
		}
		return
	}
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var p struct {
		RedirectURI string `json:"redirect_uri"`
		Code        string `json:"code"`
		State       string `json:"state"`
		MediaType   string `json:"media_type"`
		TMDBID      string `json:"tmdb_id"`
		Slug        string `json:"slug"`
	}
	if !decodeRequestJSON(w, r, &p) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	switch action {
	case "auth-url":
		link, err := f.RE0AuthorizeURL(p.RedirectURI)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, map[string]string{"url": link})
	case "auth":
		if err := f.RE0Exchange(ctx, p.Code, p.State); err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, f.RE0Config(), "RE0 授权成功")
	default:
		result, err := f.RE0Action(ctx, action, p.MediaType, p.TMDBID, p.Slug)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, result)
	}
}

func (s *server) runScheduledRE0() {
	f, err := s.flowpanService()
	if err != nil {
		s.appendRuntimeLog("[plugin][re0] scheduled init failed: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(s.runtime.context(), 90*time.Second)
	defer cancel()
	result, err := f.RE0Action(ctx, "checkin", "", "", "")
	if err != nil {
		s.notifyInteractionEvent(service.NotifyPluginStatus("RE0 定时签到", "失败", err.Error()))
		return
	}
	s.notifyInteractionEvent(service.NotifyPluginStatus("RE0 定时签到", "完成", string(result)))
}
