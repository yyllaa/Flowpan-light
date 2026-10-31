package server

import (
	"net/http"

	"flowpan/app/service"
)

func handleFlowpanConfig[T any](
	s *server,
	w http.ResponseWriter,
	r *http.Request,
	load func(*service.Flowpan) any,
	save func(*service.Flowpan, T) (any, error),
	savedMessage string,
) {
	handleFlowpanConfigWithAfter(s, w, r, load, save, nil, savedMessage)
}

func handleFlowpanConfigWithAfter[T any](
	s *server,
	w http.ResponseWriter,
	r *http.Request,
	load func(*service.Flowpan) any,
	save func(*service.Flowpan, T) (any, error),
	afterSave func(*service.Flowpan, any) (any, error),
	savedMessage string,
) {
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeAPIOK(w, load(flowpan))
	case http.MethodPost:
		var payload T
		if !decodeRequestJSON(w, r, &payload) {
			return
		}
		result, err := save(flowpan, payload)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		if afterSave != nil {
			result, err = afterSave(flowpan, result)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, cloudResponse{Code: 500, Data: map[string]any{}, Msg: err.Error()})
				return
			}
		}
		writeAPIOK(w, result, savedMessage)
	default:
		writeAPIMethodNotAllowed(w, http.MethodGet, http.MethodPost)
	}
}
