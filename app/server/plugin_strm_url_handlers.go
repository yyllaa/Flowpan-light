package server

import (
	"net/http"
)

func (s *server) handlePluginStrmURL(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	rewrite := false
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		rewrite = true
	default:
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.InspectStrmInternalURLs(rewrite)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	message := "STRM 地址检测完成"
	if rewrite {
		message = "STRM 地址修复完成"
	}
	writeAPIOK(w, result, message)
}
