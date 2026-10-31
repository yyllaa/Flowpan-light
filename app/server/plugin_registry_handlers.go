package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"flowpan/app/service"
)

type pluginRegistryActionRequest struct {
	PluginID string          `json:"plugin_id"`
	ActionID string          `json:"action_id"`
	Payload  json.RawMessage `json:"payload,omitempty"`
}

func (s *server) handlePluginRegistry(w http.ResponseWriter, r *http.Request) {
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
	writeAPIOK(w, flowpan.PluginRegistry())
}

func (s *server) handlePluginRegistryHealth(w http.ResponseWriter, r *http.Request) {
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
	registry := flowpan.PluginRegistry()
	health := service.ValidatePluginRegistry(registry)
	s.appendPluginRegistryHTTPHealth(&health, registry)
	writeAPIOK(w, health)
}

func (s *server) handlePluginRegistryAction(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	if r.Method != http.MethodPost {
		writeAPIMethodNotAllowed(w, http.MethodPost)
		return
	}
	var payload pluginRegistryActionRequest
	if !decodeRequestJSON(w, r, &payload) {
		return
	}
	flowpan, err := s.flowpanService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	plugin, action, ok := pluginRegistryFindAction(flowpan.PluginRegistry(), payload.PluginID, payload.ActionID)
	if !ok {
		writeAPIBadRequest(w, "插件动作不存在")
		return
	}
	if action.RequiresEnabled && !plugin.Enabled {
		writeAPIBadRequest(w, "插件未启用")
		return
	}
	if plugin.Status.State == "needs_config" && action.Kind != "config" && action.Kind != "login" {
		writeAPIBadRequest(w, "插件未完成配置")
		return
	}
	if !action.RegistryRunnable {
		writeAPIBadRequest(w, "插件动作未开放统一执行")
		return
	}
	if strings.TrimSpace(action.Endpoint) == "" || strings.TrimSpace(action.Method) == "" {
		writeAPIBadRequest(w, "插件动作缺少后端入口")
		return
	}

	s.pluginTaskMu.Lock()
	held := s.pluginActionRunning[plugin.ID+":"+action.ID] != ""
	s.pluginTaskMu.Unlock()
	if held {
		writeAPIBadRequest(w, "插件动作正在执行，请稍后再试")
		return
	}
	var input map[string]any
	if len(payload.Payload) > 0 {
		if err := json.Unmarshal(payload.Payload, &input); err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
	}
	job, err := s.submitPlugin(r.Context(), plugin.ID, action.ID, input, !action.Danger, "", nil)
	if err != nil {
		writeAPIBadRequestErr(w, err)
		return
	}
	queue, _ := s.pluginQueue()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
		current, e := queue.Get(r.Context(), job.ID)
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		if current.Status == "queued" || current.Status == "running" || current.Status == "cancelling" {
			continue
		}
		if current.Status != "success" {
			writeAPIBadRequest(w, current.Message)
			return
		}
		var data any
		if current.Result != nil {
			data = current.Result.Data
		}
		writeAPIOK(w, data, current.Message)
		return
	}

}

func (s *server) appendPluginRegistryHTTPHealth(health *service.PluginRegistryHealth, registry service.PluginRegistry) {
	if health == nil {
		return
	}
	for _, plugin := range registry.Plugins {
		if endpoint := strings.TrimSpace(plugin.ConfigEndpoint); endpoint != "" {
			s.appendPluginRegistryEndpointHealth(health, plugin.ID, "config", "GET", endpoint)
		}
		for _, action := range plugin.Actions {
			if endpoint := strings.TrimSpace(action.Endpoint); endpoint != "" {
				method := strings.TrimSpace(action.Method)
				if method == "" {
					method = http.MethodGet
				}
				s.appendPluginRegistryEndpointHealth(health, plugin.ID, "action:"+strings.TrimSpace(action.ID), method, endpoint)
			}
		}
	}
}

func pluginRegistryFindAction(registry service.PluginRegistry, pluginID string, actionID string) (service.PluginDescriptor, service.PluginAction, bool) {
	pluginID = strings.TrimSpace(pluginID)
	actionID = strings.TrimSpace(actionID)
	for _, plugin := range registry.Plugins {
		if plugin.ID != pluginID {
			continue
		}
		for _, action := range plugin.Actions {
			if action.ID == actionID {
				return plugin, action, true
			}
		}
		return plugin, service.PluginAction{}, false
	}
	return service.PluginDescriptor{}, service.PluginAction{}, false
}

func (s *server) dispatchPluginRegistryAction(source *http.Request, action service.PluginAction, payload json.RawMessage) (int, http.Header, []byte) {
	method := strings.ToUpper(strings.TrimSpace(action.Method))
	endpoint := strings.TrimSpace(action.Endpoint)
	body := bytes.NewReader(nil)
	if method != http.MethodGet {
		if len(bytes.TrimSpace(payload)) == 0 {
			payload = []byte(`{}`)
		}
		body = bytes.NewReader(payload)
	}
	request := httptest.NewRequest(method, endpoint, body)
	request = request.WithContext(source.Context())
	request.Host = source.Host
	request.RemoteAddr = source.RemoteAddr
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Plugin-Inline", "1")
	if value := source.Header.Get("X-Forwarded-Proto"); value != "" {
		request.Header.Set("X-Forwarded-Proto", value)
	}
	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, request)
	status := recorder.Code
	if status == 0 {
		status = http.StatusOK
	}
	return status, recorder.Header(), recorder.Body.Bytes()
}

func (s *server) appendPluginRegistryEndpointHealth(health *service.PluginRegistryHealth, pluginID string, scope string, method string, endpoint string) {
	request := &http.Request{Method: strings.ToUpper(strings.TrimSpace(method)), URL: &url.URL{Path: endpoint}}
	_, pattern := s.mux.Handler(request)
	state := "pass"
	message := "endpoint is registered: " + endpoint
	if pattern != endpoint {
		state = "fail"
		message = "endpoint is not registered: " + endpoint
	}
	appendPluginRegistryHealthCheck(health, service.PluginRegistryCheck{
		PluginID: pluginID,
		Scope:    scope,
		State:    state,
		Message:  message,
	})
}

func appendPluginRegistryHealthCheck(health *service.PluginRegistryHealth, check service.PluginRegistryCheck) {
	health.Checks = append(health.Checks, check)
	health.Summary.Total++
	switch check.State {
	case "pass":
		health.Summary.Passed++
	case "warning":
		health.Summary.Warnings++
	default:
		health.Summary.Failed++
		health.OK = false
	}
}
