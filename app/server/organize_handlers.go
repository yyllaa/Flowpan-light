package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"flowpan/app/service"
)

type organizeLogDeleteRequest struct {
	ID int64 `json:"id"`
}

type organizeLogRetryRequest struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type organizeLogDiscardRequest struct {
	ID int64 `json:"id"`
}

type organizeStopRequest struct {
	Provider string `json:"provider"`
}

func (s *server) handleOrganizeConfig(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	handleFlowpanConfig[service.OrganizeConfigPayload](s, w, r,
		func(flowpan *service.Flowpan) any { return flowpan.OrganizeConfig() },
		func(flowpan *service.Flowpan, payload service.OrganizeConfigPayload) (any, error) {
			return flowpan.SaveOrganizeConfig(payload)
		},
		"整理配置已保存",
	)
}

func (s *server) handleOrganizeLogs(w http.ResponseWriter, r *http.Request) {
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
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	logs, err := flowpan.OrganizeLogsByProvider(r.URL.Query().Get("provider"), limit)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, logs)
}

func (s *server) handleOrganizeLogDelete(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload organizeLogDeleteRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	if payload.ID <= 0 {
		writeAPIBadRequestErr(w, errors.New("invalid organize log id"))
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := flowpan.DeleteOrganizeLog(payload.ID); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{"id": payload.ID}, "整理日志已删除")
}

func (s *server) handleOrganizeLogRetry(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload organizeLogRetryRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	if payload.ID <= 0 {
		writeAPIBadRequestErr(w, errors.New("invalid organize log id"))
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result, err := flowpan.RetryOrganizeLog(ctx, payload.ID, payload.Name)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	message := "重新识别完成"
	if result.Status == "recognition_pending" {
		message = "仍未识别，已保留为待处理记录"
	}
	writeAPIOK(w, result, message)
}

func (s *server) handleOrganizeLogDiscard(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload organizeLogDiscardRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	if payload.ID <= 0 {
		writeAPIBadRequestErr(w, errors.New("invalid organize log id"))
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result, err := flowpan.DiscardOrganizeLog(ctx, payload.ID)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result, "已移入识别失败目录")
}

func (s *server) handleOrganizeRun(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload service.OrganizeConfigPayload
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&payload)
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result, err := flowpan.Run115Organize(ctx, payload)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result, "整理完成")
}

func (s *server) handleOrganizeStatus(w http.ResponseWriter, r *http.Request) {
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
	writeAPIOK(w, flowpan.OrganizeTaskStatus(r.URL.Query().Get("provider")))
}

func (s *server) handleOrganizeStop(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload organizeStopRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&payload)
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	status := flowpan.RequestOrganizeStop(payload.Provider)
	if !status.Running {
		writeAPIOK(w, status, "当前没有运行中的整理任务")
		return
	}
	writeAPIOK(w, status, "已请求停止，当前项目整理完成后会停止")
}
