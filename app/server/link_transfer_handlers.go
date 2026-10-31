package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"flowpan/app/service"
)

type linkTransferRequest struct {
	Text         string   `json:"text"`
	Links        []string `json:"links"`
	TargetPath   string   `json:"target_path"`
	TargetCID    string   `json:"target_cid"`
	RemoveRepeat bool     `json:"remove_repeat"`
	AutoOrganize bool     `json:"auto_organize"`
}

type linkTransferDeleteRequest struct {
	ID int64 `json:"id"`
}

func (s *server) handleLinkTransferConfig(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	handleFlowpanConfig[service.LinkTransferConfigPayload](s, w, r,
		func(flowpan *service.Flowpan) any { return flowpan.LinkTransferConfig() },
		func(flowpan *service.Flowpan, payload service.LinkTransferConfigPayload) (any, error) {
			return flowpan.SaveLinkTransferConfig(payload)
		},
		"转存下载配置已保存",
	)
}

func (s *server) handlePlugin115LinkTransferSubmit(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload linkTransferRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	result, err := flowpan.SubmitLinkTransfer(ctx, service.LinkTransferInput{
		Text:         payload.Text,
		Links:        payload.Links,
		TargetPath:   payload.TargetPath,
		TargetCID:    payload.TargetCID,
		RemoveRepeat: payload.RemoveRepeat,
		AutoOrganize: payload.AutoOrganize,
	})
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	if result.OrganizeQueued && result.OrganizeTask != nil {
		s.runLinkTransferOrganizeTask(result.OrganizeTask.ID, result.OrganizeTask.TargetPath, result.OrganizeWaitOffline)
	}
	writeAPIOK(w, result, "链接转存任务已处理")
}

func (s *server) runLinkTransferOrganizeTask(taskID int64, targetPath string, waitOffline bool) {
	go func() {
		flowpan, err := s.flowpanService()
		if err != nil {
			s.appendRuntimeLog("[transfer][organize] background init failed task=%d target=%s err=%v", taskID, targetPath, err)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		_ = flowpan.RunLinkTransferOrganizeTask(ctx, taskID, targetPath, waitOffline)
	}()
}

func (s *server) handlePlugin115LinkTransferTasks(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	tasks, err := flowpan.ListLinkTransferTasks(page, limit)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, tasks)
}

func (s *server) handlePlugin115LinkTransferDelete(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload linkTransferDeleteRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	if payload.ID <= 0 {
		writeAPIBadRequestErr(w, errors.New("invalid transfer task id"))
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := flowpan.DeleteLinkTransferTask(payload.ID); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, map[string]any{"id": payload.ID}, "transfer task deleted")
}

func (s *server) handlePlugin115LinkTransferClearCompleted(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	result, err := flowpan.ClearCompletedLinkTransferTasks()
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result, "已清理完成的转存记录")
}
