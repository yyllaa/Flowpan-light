package server

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"flowpan/app/service"
)

type recycleCleanRequest struct {
	Days         int                           `json:"days"`
	Password     string                        `json:"password"`
	MainPassword string                        `json:"main_password"`
	SubPassword  string                        `json:"sub_password"`
	Passwords    service.RecycleCleanPasswords `json:"passwords"`
	Confirm      string                        `json:"confirm"`
	Account      string                        `json:"account"`
	Accounts     []string                      `json:"accounts"`
}

type sign115Request struct {
	Account string `json:"account"`
}

type folderCleanRequest struct {
	Items   []service.Plugin115FolderCleanTarget `json:"items"`
	Targets []service.Plugin115FolderCleanTarget `json:"targets"`
}

func (s *server) handlePlugin115Schedule(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	handleFlowpanConfigWithAfter[service.PluginScheduleConfig](s, w, r,
		func(flowpan *service.Flowpan) any { return flowpan.GetPluginScheduleConfig() },
		func(flowpan *service.Flowpan, payload service.PluginScheduleConfig) (any, error) {
			return flowpan.SavePluginScheduleConfig(payload)
		},
		func(flowpan *service.Flowpan, result any) (any, error) {
			if saved, ok := result.(service.PluginScheduleConfig); ok {
				s.appendRuntimeLog("[plugin] schedule saved recycle_enabled=%t recycle_cron=%s sign_enabled=%t sign_cron=%s", saved.Recycle.Enabled, saved.Recycle.Cron, saved.Sign.Enabled, saved.Sign.Cron)
			}
			return result, nil
		},
		"定时配置已保存",
	)
}

func (s *server) handlePlugin115RecyclePreview(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodGet {
		writeAPIMethodNotAllowed(w, http.MethodGet)
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	result, err := flowpan.Preview115Recycle(ctx, days, r.URL.Query().Get("account"))
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	writeAPIOK(w, result)
}

func (s *server) handlePlugin115RecycleClean(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload recycleCleanRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	if err := service.ValidateRecycleCleanConfirm(payload.Confirm); err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	accounts := payload.Accounts
	if len(accounts) == 0 && payload.Account != "" {
		accounts = []string{payload.Account}
	}
	passwords := payload.Passwords
	if passwords.Main == "" {
		passwords.Main = payload.MainPassword
	}
	if passwords.Sub == "" {
		passwords.Sub = payload.SubPassword
	}
	if payload.Password != "" {
		if passwords.Main == "" {
			passwords.Main = payload.Password
		}
		if passwords.Sub == "" {
			passwords.Sub = payload.Password
		}
	}
	result, err := flowpan.Clean115RecycleAccountsWithPasswords(ctx, payload.Days, passwords, accounts)
	if err != nil {
		s.notifyInteractionEvent(service.Notify115RecycleFailed(false, err))
		writeAPIBadRequestErr(w, err)
		return
	}
	s.notifyInteractionEvent(service.Notify115RecycleDone(false, result))
	writeAPIOK(w, result, service.RecycleCleanMessage(result))
}

func (s *server) handlePlugin115Sign(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload sign115Request
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
	defer cancel()
	result, err := flowpan.Sign115(ctx, payload.Account)
	if err != nil {
		s.notifyInteractionEvent(service.Notify115SignFailed(false, payload.Account, err))
		writeAPIBadRequestErr(w, err)
		return
	}
	message := service.Sign115Message(result)
	s.notifyInteractionEvent(service.Notify115SignSuccess(result))
	writeAPIOK(w, result, message)
}

func (s *server) handlePlugin115FolderClean(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload folderCleanRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	targets := payload.Items
	if len(targets) == 0 {
		targets = payload.Targets
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(targets) == 0 {
		targets = flowpan.GetPluginScheduleConfig().FolderClean
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	result, err := flowpan.Clean115Folders(ctx, targets)
	if err != nil {
		s.notifyInteractionEvent(service.Notify115FolderCleanFailed(err))
		writeAPIBadRequestErr(w, err)
		return
	}
	status := "完成"
	if result.Failed > 0 {
		status = "失败"
	}
	message := service.FolderCleanMessage(result)
	s.notifyInteractionEvent(service.Notify115FolderCleanDone(status, message))
	writeAPIOK(w, result, message)
}
