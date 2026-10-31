package server

import (
	"net/http"

	"flowpan/app/service"
)

func (s *server) handleAudiobookConfig(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeAPIOK(w, flowpan.AudiobookConfig())
	case http.MethodPost:
		var payload service.AudiobookConfigPayload
		if !decodeRequestJSON(w, r, &payload) {
			return
		}
		config, err := flowpan.SaveAudiobookConfig(payload)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, config, "有声书配置已保存")
	default:
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}
