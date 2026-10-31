package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"flowpan/app/service"
)

func TestRoutesRegisterExistingPatterns(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)

	groups := map[string][]string{
		"platform": {
			"/api/auth/status",
			"/api/auth/setup",
			"/api/auth/login",
			"/api/auth/logout",
			"/api/auth/password",
			"/api/auth/background",
			"/api/config/core",
			"/api/config/ai",
			"/api/config/core/proxy-probe",
			"/api/config/core/network-test",
			"/api/config/core/ai-recognition-test",
			"/api/update/status",
			"/api/update/install",
			"/api/system/audit",
			"/api/system/restart",
			"/api/dashboard",
			"/api/config/sub115",
			"/api/config/transfer",
			"/api/cloud/login_info",
			"/api/cloud/login_diag",
			"/api/cloud/login_qrcode",
			"/api/cloud/check_qrcode",
			"/api/cloud/bind_device",
			"/api/cloud/dirs",
			"/api/dir-picker/mkdir",
			"/api/dir-picker/rename",
			"/api/sub115/login_info",
			"/api/sub115/login_diag",
			"/api/sub115/login_qrcode",
			"/api/sub115/check_qrcode",
			"/api/sub115/bind_device",
			"/api/sub115/dirs",
			"/api/sub115/pool",
			"/api/sub115/pool/login_info",
			"/api/sub115/pool/login_diag",
			"/api/sub115/pool/login_qrcode",
			"/api/sub115/pool/check_qrcode",
			"/api/sub115/pool/bind_device",
			"/api/sub115/pool/dirs",
			"/api/plugins/registry",
			"/api/plugins/registry/health",
			"/api/plugins/registry/tasks",
			"/api/plugins/registry/action",
			"/api/plugins/market",
			"/api/plugins/market/install",
			"/api/plugins/market/installations/enabled",
			"/api/plugins/115/recycle/preview",
			"/api/plugins/115/recycle/clean",
			"/api/plugins/115/sign",
			"/api/plugins/115/folder-clean",
			"/api/plugins/115/schedule",
			"/api/plugins/115/offline/tasks",
			"/api/plugins/115/offline/quota",
			"/api/plugins/115/offline/torrent",
			"/api/plugins/115/offline/add_task_bt",
			"/api/plugins/115/offline/delete",
			"/api/plugins/115/offline/clear",
			"/api/plugins/115/link-transfer/submit",
			"/api/plugins/115/link-transfer/tasks",
			"/api/plugins/115/link-transfer/delete",
			"/api/plugins/115/link-transfer/clear-completed",
			"/api/interaction/config",
			"/api/interaction/test",
			"/api/interaction/tasks",
			"/api/interaction/wecom/callback",
			"/api/local/dirs",
			"/api/logs",
			"/api/logs/clear",
			"/api/logs/ws",
			"/api/logs/events",
			"/api/openapi/bootstrap",
			"/api/mp/storage/115/open/dir/ensure",
			"/api/mp/storage/115/open/dir/list",
			"/api/mp/storage/115/open/dir/list-page",
			"/api/mp/storage/115/open/search",
			"/api/mp/storage/115/open/item",
			"/api/mp/storage/115/open/move",
			"/api/mp/storage/115/open/copy",
			"/api/mp/storage/115/open/paste",
			"/api/mp/storage/115/open/rename",
			"/api/mp/storage/115/open/star",
			"/api/mp/storage/115/open/delete",
			"/api/mp/storage/115/open/usage",
			"/api/mp/storage/115/open/download-url",
			"/api/mp/storage/115/open/recycle/preview",
			"/api/mp/storage/115/open/recycle/clean",
			"/api/mp/storage/115/open/recycle/revert",
			"/api/mp/storage/115/open/video/play",
			"/api/mp/storage/115/open/video/subtitle",
			"/api/mp/storage/115/open/video/history",
			"/api/mp/storage/115/open/video/history/save",
			"/api/mp/storage/115/open/video/push",
			"/api/mp/storage/115/open/upload/file",
			"/api/mp/storage/115/open/upload/init",
			"/api/mp/storage/115/open/upload/start",
			"/api/mp/storage/115/open/upload/resume",
			"/api/mp/storage/115/open/upload/list-parts",
			"/api/mp/storage/115/open/upload/part-url",
			"/api/mp/storage/115/open/upload/complete",
			"/api/mp/storage/115/dir/ensure",
			"/api/mp/storage/115/dir/list",
			"/api/mp/storage/115/dir/list-page",
			"/api/mp/storage/115/search",
			"/api/mp/storage/115/item",
			"/api/mp/storage/115/move/check-conflict",
			"/api/mp/storage/115/move",
			"/api/mp/storage/115/copy",
			"/api/mp/storage/115/paste",
			"/api/mp/storage/115/rename",
			"/api/mp/storage/115/delete",
			"/api/mp/storage/115/star",
			"/api/mp/storage/115/usage",
			"/api/mp/storage/115/recycle/preview",
			"/api/mp/storage/115/recycle/clean",
			"/api/mp/storage/115/recycle/revert",
			"/api/mp/storage/115/video/history",
			"/api/mp/storage/115/video/history/save",
			"/api/mp/storage/115/upload/init",
			"/api/mp/storage/115/upload/start",
			"/api/mp/storage/115/upload/resume",
			"/api/mp/storage/115/upload/list-parts",
			"/api/mp/storage/115/upload/part-url",
			"/api/mp/storage/115/upload/complete",
			"/",
		},
		"media": {
			"/api/dashboard/emby/images/",
			"/api/config/strm",
			"/api/config/emby",
			"/api/emby/users",
			"/api/emby/notify",
			"/api/strm/generate",
			"/api/strm/incremental",
			"/api/strm/events/notify",
			"/api/strm/download-assets",
			"/api/strm/redirect",
			"/d/",
			"/api/strm/status",
			"/api/plugins/strm-url",
			"/api/plugins/orphan/scan",
			"/api/plugins/orphan/delete",
			"/api/organize/config",
			"/api/organize/run",
			"/api/organize/status",
			"/api/organize/stop",
			"/api/organize/logs",
			"/api/organize/logs/delete",
			"/api/organize/logs/retry",
			"/api/organize/logs/discard",
		},
	}

	for group, patterns := range groups {
		for _, want := range patterns {
			request := httptest.NewRequest(http.MethodGet, want, nil)
			_, got := s.mux.Handler(request)
			if got != want {
				t.Errorf("%s route %q matched pattern %q", group, want, got)
			}
		}
	}
}

func TestSystemAuditEndpointReturnsChecks(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)

	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/system/audit", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	var response struct {
		Code int                 `json:"code"`
		Data systemAuditResponse `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	if response.Code != http.StatusOK || len(response.Data.Checks) == 0 {
		t.Fatalf("unexpected audit response: %+v body=%s", response, recorder.Body.String())
	}
	if !auditHasCheck(response.Data, "plugins.registry") {
		t.Fatalf("missing plugin registry check: %+v", response.Data.Checks)
	}
}

func TestSystemAuditEndpointClassifiesLogFindings(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	s.appendRuntimeLog("[notify][telegram] photo failed, fallback text: EOF")
	s.appendRuntimeLog("[notify][wecom] hosted news failed, fallback text: image HTTP 500")
	s.appendRuntimeLog("[strm] internal URL check failed path=/media/demo.strm err=no such file or directory")

	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/system/audit", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Code int                 `json:"code"`
		Data systemAuditResponse `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	for _, id := range []string{"telegram_photo_failed", "wecom_image_failed", "missing_local_file"} {
		if !auditHasFinding(response.Data, id) {
			t.Fatalf("missing finding %s: %+v", id, response.Data.Findings)
		}
	}
}

func TestSystemAuditEndpointIgnoresPreviousBootFindings(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	s.appendRuntimeLog("[notify][telegram] photo failed, fallback text: EOF")
	s.appendRuntimeLog("[system] Flowpan 服务已启动 addr=:8080")
	s.appendRuntimeLog("[system][selfcheck] plugins 状态=ok version=test checks=1 passed=1 warnings=0 失败=0")

	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/system/audit", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Code int                 `json:"code"`
		Data systemAuditResponse `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	if auditHasFinding(response.Data, "telegram_photo_failed") || auditHasFinding(response.Data, "generic_failures") {
		t.Fatalf("previous boot findings leaked into current audit: %+v", response.Data.Findings)
	}
}

func auditHasCheck(audit systemAuditResponse, scope string) bool {
	for _, check := range audit.Checks {
		if check.Scope == scope {
			return true
		}
	}
	return false
}

func auditHasFinding(audit systemAuditResponse, id string) bool {
	for _, finding := range audit.Findings {
		if finding.ID == id {
			return true
		}
	}
	return false
}

func TestPluginRegistryHTTPContractsAreRegistered(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	flowpan, err := s.flowpanService()
	if err != nil {
		t.Fatal(err)
	}

	registry := flowpan.PluginRegistry()
	assertRoute := func(endpoint string) {
		if endpoint == "" {
			return
		}
		request := httptest.NewRequest(http.MethodGet, endpoint, nil)
		_, got := s.mux.Handler(request)
		if got != endpoint {
			t.Errorf("plugin registry endpoint %q matched pattern %q", endpoint, got)
		}
	}

	for _, plugin := range registry.Plugins {
		assertRoute(plugin.ConfigEndpoint)
		for _, action := range plugin.Actions {
			assertRoute(action.Endpoint)
		}
	}
}

func TestPluginRegistryHealthEndpointIncludesHTTPContracts(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	flowpan, err := s.flowpanService()
	if err != nil {
		t.Fatal(err)
	}
	if err := flowpan.SaveStrmConfig(service.StrmConfigPayload{
		InternalBaseURL: "http://192.168.1.10:8088",
	}); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/plugins/registry/health", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	var response struct {
		Code int                          `json:"code"`
		Data service.PluginRegistryHealth `json:"data"`
		Msg  string                       `json:"msg"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	if response.Code != http.StatusOK || !response.Data.OK || response.Data.Summary.Failed != 0 {
		t.Fatalf("unexpected registry health: %+v body=%s", response.Data, recorder.Body.String())
	}
}

func TestPluginRegistryActionDispatchesRunnableAction(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	flowpan, err := s.flowpanService()
	if err != nil {
		t.Fatal(err)
	}
	if err := flowpan.SaveStrmConfig(service.StrmConfigPayload{
		InternalBaseURL: "http://192.168.1.10:8088",
	}); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, httptest.NewRequest(
		http.MethodPost,
		"/api/plugins/registry/action",
		strings.NewReader(`{"plugin_id":"strm-url","action_id":"inspect"}`),
	))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	var response struct {
		Code int `json:"code"`
		Data struct {
			TargetURL string `json:"target_url"`
			Scanned   int    `json:"scanned"`
		} `json:"data"`
		Msg string `json:"msg"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	if response.Code != http.StatusOK || response.Data.TargetURL != "http://192.168.1.10:8088" || response.Data.Scanned != 0 {
		t.Fatalf("unexpected action response: %+v body=%s", response, recorder.Body.String())
	}
}

func TestPluginRegistryActionRejectsUnrunnableAction(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)

	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, httptest.NewRequest(
		http.MethodPost,
		"/api/plugins/registry/action",
		strings.NewReader(`{"plugin_id":"strm-url","action_id":"repair"}`),
	))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response cloudResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	if response.Code != 400 || !strings.Contains(response.Msg, "未开放统一执行") {
		t.Fatalf("unexpected rejection: %+v body=%s", response, recorder.Body.String())
	}
}

func TestPluginRegistryActionRecordsTask(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	flowpan, err := s.flowpanService()
	if err != nil {
		t.Fatal(err)
	}
	if err := flowpan.SaveStrmConfig(service.StrmConfigPayload{
		InternalBaseURL: "http://192.168.1.10:8088",
	}); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, httptest.NewRequest(
		http.MethodPost,
		"/api/plugins/registry/action",
		strings.NewReader(`{"plugin_id":"strm-url","action_id":"inspect"}`),
	))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/plugins/registry/tasks?plugin_id=strm-url", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Code int `json:"code"`
		Data struct {
			Tasks []pluginTaskRecord `json:"tasks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	if response.Code != http.StatusOK || len(response.Data.Tasks) == 0 {
		t.Fatalf("missing task record: %+v body=%s", response, recorder.Body.String())
	}
	task := response.Data.Tasks[0]
	if task.PluginID != "strm-url" || task.ActionID != "inspect" || task.Status != "success" || task.DurationMS < 0 {
		t.Fatalf("unexpected task record: %+v", task)
	}
}

func TestPluginRegistryActionRejectsConcurrentRun(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	task, ok := s.beginPluginTask("strm-url", "inspect", "inspect")
	if !ok {
		t.Fatal("failed to seed running task")
	}
	defer s.failPluginTask(task.ID, "test cleanup")

	recorder := httptest.NewRecorder()
	s.mux.ServeHTTP(recorder, httptest.NewRequest(
		http.MethodPost,
		"/api/plugins/registry/action",
		strings.NewReader(`{"plugin_id":"strm-url","action_id":"inspect"}`),
	))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response cloudResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, recorder.Body.String())
	}
	if response.Code != 400 {
		t.Fatalf("expected busy rejection: %+v body=%s", response, recorder.Body.String())
	}
}

func TestPluginRegistryTasksPersistAcrossServerRestart(t *testing.T) {
	home := t.TempDir()
	s, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	task, ok := s.beginPluginTask("strm-url", "inspect", "inspect")
	if !ok {
		t.Fatal("failed to create task")
	}
	s.failPluginTask(task.ID, "done")
	s.close()

	next, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(next.close)
	tasks := next.pluginTaskSnapshot("strm-url")
	if len(tasks) == 0 {
		t.Fatal("expected persisted plugin task")
	}
	if tasks[0].ID != task.ID || tasks[0].Status != "failed" {
		t.Fatalf("unexpected persisted task: %+v", tasks[0])
	}
}

func TestPluginTaskQueueCancelMarksFailure(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	task, ok := s.beginPluginTask("strm-url", "inspect", "inspect")
	if !ok {
		t.Fatal("failed to create task")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s.acquirePluginTaskSlot(ctx, task.ID) {
		t.Fatal("canceled context should not acquire plugin task slot")
	}
	tasks := s.pluginTaskSnapshot("strm-url")
	if len(tasks) == 0 || tasks[0].Status != "failed" {
		t.Fatalf("expected failed queued task: %+v", tasks)
	}
}
