package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flowpan/app/pluginapi"
	"flowpan/app/pluginhost"
	"flowpan/app/service"
)

func TestPluginQueueRestoresInspectionBeforeRecoveredAction(t *testing.T) {
	home := t.TempDir()
	d := pluginapi.Definition{SchemaVersion: 2, APIVersion: "1", ID: "restore-fixture", Name: "Restore fixture", Version: "1.0.0", Runtime: "builtin", ConfigVersion: 1,
		Actions: []pluginapi.Action{{ID: "inspect", Label: "inspect", Kind: "probe", Idempotent: true}, {ID: "repair", Label: "repair", Kind: "run", Danger: true, Confirmation: "Confirm fixture repair?", RequiresResult: &pluginapi.ResultCondition{Field: "remaining", GreaterThan: 0}}}}
	newHost := func() *pluginhost.Host {
		h, err := pluginhost.New(pluginhost.Adapter{Definition: d,
			Read: func(context.Context) (pluginapi.Snapshot, error) {
				return pluginapi.Snapshot{Config: map[string]any{}}, nil
			},
			Execute: func(_ context.Context, action string) (pluginapi.Result, error) {
				return pluginapi.Result{Message: action, Data: map[string]any{"remaining": 1}}, nil
			}})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	s, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	s.pluginHost = newHost()
	j, err := s.submitPlugin(context.Background(), d.ID, "inspect", nil, false, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	waitPluginCompletion(t, s, j.ID)
	s.close()
	s, err = newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	s.pluginHost = newHost()
	// Recovered jobs enter the executor directly, without the HTTP submit path.
	q, err := s.pluginQueue()
	if err != nil {
		t.Fatal(err)
	}
	j, err = q.Submit(context.Background(), pluginapi.Request{PluginID: d.ID, Version: d.Version, ActionID: "repair", Confirmed: true}, d.Actions[1], "")
	if err != nil {
		t.Fatal(err)
	}
	waitPluginCompletion(t, s, j.ID)
	j, err = q.Get(context.Background(), j.ID)
	if err != nil || j.Status != "success" {
		t.Fatalf("cold-host repair: status=%s error=%v detail=%s", j.Status, err, j.Message)
	}
}

func frameworkRequest(t *testing.T, s *server, method, endpoint, body string) (int, json.RawMessage) {
	t.Helper()
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, httptest.NewRequest(method, endpoint, strings.NewReader(body)))
	var response struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
		Msg  string          `json:"msg"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, w.Body.String())
	}
	return response.Code, response.Data
}

func TestPluginFrameworkConfigAndLegacyCompatibility(t *testing.T) {
	home := t.TempDir()
	s, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	f, err := s.flowpanService()
	if err != nil {
		t.Fatal(err)
	}
	legacy := f.GetPluginScheduleConfig()
	legacy.Recycle.Days = 13
	legacy.Wallpaper.Source = "bing"
	if _, err := f.SavePluginScheduleConfig(legacy); err != nil {
		t.Fatal(err)
	}
	code, data := frameworkRequest(t, s, "GET", "/api/plugins/v1", "")
	if code != 200 {
		t.Fatalf("list code=%d", code)
	}
	var list struct {
		Plugins []pluginapi.Snapshot `json:"plugins"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Plugins) != 8 {
		t.Fatalf("plugin count=%d", len(list.Plugins))
	}
	input := `{"config":{"enabled":true,"scheduled":true,"cron":"0 20 9 * * *","accounts":["main"]}}`
	code, _ = frameworkRequest(t, s, "POST", "/api/plugins/v1/115-sign/config", input)
	if code != 200 {
		t.Fatalf("save code=%d", code)
	}
	updated := f.GetPluginScheduleConfig()
	if !updated.Cards.Sign || updated.Sign.Cron != "0 20 9 * * *" || updated.Recycle.Days != 13 || updated.Wallpaper.Source != "bing" {
		t.Fatal("new/legacy config diverged or another plugin changed")
	}
	for _, input := range []string{
		`{"config":{"enabled":true,"scheduled":true,"cron":"0 80 9 * * *","accounts":["main"]}}`,
		`{"config":{"enabled":true,"scheduled":true,"cron":"0 20 9 * * *","accounts":["pool:gone"]}}`,
		`{"config":{"enabled":true,"scheduled":true,"cron":"0 20 9 * * *","accounts":["main"],"other_plugin":false}}`,
	} {
		if code, _ := frameworkRequest(t, s, "POST", "/api/plugins/v1/115-sign/config", input); code != 400 {
			t.Fatalf("accepted invalid config: %s", input)
		}
	}
	if f.PluginSignConfig().Cron != "0 20 9 * * *" {
		t.Fatal("rejected write changed saved cron")
	}
	if code, _ := frameworkRequest(t, s, "POST", "/api/plugins/v1/strm-url/config", `{"config":{"local_path":"/wrong"}}`); code != 400 {
		t.Fatal("STRM read-only config accepted")
	}
	s2, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s2.close()
	code, data = frameworkRequest(t, s2, "GET", "/api/plugins/v1/115-sign", "")
	var reopened pluginapi.Snapshot
	if err := json.Unmarshal(data, &reopened); err != nil {
		t.Fatal(err)
	}
	if code != 200 || reopened.Config["cron"] != "0 20 9 * * *" {
		t.Fatalf("restart config=%s", data)
	}
}

func TestRemovedEmbyHelperCannotBeListedOrExecuted(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	code, data := frameworkRequest(t, s, http.MethodGet, "/api/plugins/v1", "")
	if code != http.StatusOK || strings.Contains(string(data), `"emby-helper"`) {
		t.Fatalf("removed plugin in host list: code=%d data=%s", code, data)
	}
	for _, request := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/plugins/v1/emby-helper", ""},
		{http.MethodPost, "/api/plugins/v1/emby-helper/config", `{"config":{"enabled":true}}`},
		{http.MethodPost, "/api/plugins/v1/emby-helper/actions/refresh", `{}`},
	} {
		if code, _ := frameworkRequest(t, s, request.method, request.path, request.body); code != http.StatusBadRequest {
			t.Fatalf("removed plugin still accepted: %s code=%d", request.path, code)
		}
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/plugins/emby/refresh", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("removed legacy refresh route: status=%d", w.Code)
	}
	if code, _ := frameworkRequest(t, s, http.MethodGet, "/api/config/emby", ""); code != http.StatusOK {
		t.Fatalf("Emby configuration stopped working: code=%d", code)
	}
}

func TestPluginFrameworkBuiltinInspectionAndPersistentHistory(t *testing.T) {
	home := t.TempDir()
	s, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	f, err := s.flowpanService()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.SaveStrmConfig(service.StrmConfigPayload{InternalBaseURL: "http://192.168.1.10:8088"}); err != nil {
		t.Fatal(err)
	}
	code, data := frameworkRequest(t, s, "POST", "/api/plugins/v1/strm-url/actions/inspect", `{}`)
	var response struct {
		Plugin pluginapi.Snapshot `json:"plugin"`
		TaskID string             `json:"task_id"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatal(err)
	}
	if response.TaskID != "" {
		waitPluginCompletion(t, s, response.TaskID)
		h, _ := s.pluginFramework()
		response.Plugin, _ = h.Snapshot(context.Background(), "strm-url")
	}
	if code != 200 || response.TaskID == "" || response.Plugin.Result == nil || response.Plugin.Result.Data["target_url"] != "http://192.168.1.10:8088" {
		t.Fatalf("inspection response=%s", data)
	}
	legacyCode, _ := frameworkRequest(t, s, "GET", "/api/plugins/strm-url", "")
	if legacyCode != 200 {
		t.Fatal("legacy inspection stopped working")
	}
	s2, err := newServer(home, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s2.close()
	history := s2.pluginTaskSnapshot("strm-url")
	if len(history) != 1 || history[0].ID != response.TaskID || history[0].Status != "success" {
		t.Fatalf("restarted history=%+v", history)
	}
}

func TestPluginFrameworkDispatchesNewRegistrationAndRecordsPartialFailure(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	h, err := pluginhost.New(pluginhost.Adapter{
		Definition: pluginapi.Definition{SchemaVersion: 2, APIVersion: "1", ID: "fixture-third", Name: "第三个插件", Version: "1.0.0", Runtime: "builtin", ConfigVersion: 1, Actions: []pluginapi.Action{{ID: "run", Label: "运行", Kind: "run"}}},
		Read: func(context.Context) (pluginapi.Snapshot, error) {
			return pluginapi.Snapshot{Config: map[string]any{}, State: pluginapi.State{Enabled: true}}, nil
		},
		Execute: func(context.Context, string) (pluginapi.Result, error) {
			return pluginapi.Result{Message: "夹具：成功 1，失败 1", Failed: true, Data: map[string]any{"success": 1, "failed": 1}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.pluginHost = h
	code, data := frameworkRequest(t, s, "GET", "/api/plugins/v1", "")
	if code != 200 || !strings.Contains(string(data), "fixture-third") {
		t.Fatal("registered plugin missing from generic list")
	}
	code, data = frameworkRequest(t, s, "POST", "/api/plugins/v1/fixture-third/actions/run", `{}`)
	if code != 200 {
		t.Fatal("registered action did not dispatch")
	}
	var submitted struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(data, &submitted)
	waitPluginCompletion(t, s, submitted.TaskID)
	history := s.pluginTaskSnapshot("fixture-third")
	if len(history) != 1 || history[0].Status != "failed" {
		t.Fatalf("partial failure recorded as success: %+v", history)
	}
	if code, _ := frameworkRequest(t, s, "POST", "/api/plugins/v1/fixture-third/actions/unknown", `{}`); code != 400 {
		t.Fatal("unknown action accepted")
	}
}

func TestPluginFrameworkUsesHostAuthentication(t *testing.T) {
	s, err := newServer(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	for _, route := range []string{"/api/plugins/v1", "/api/plugins/v1/115-sign/config", "/api/plugins/v1/115-sign/actions/run"} {
		request := httptest.NewRequest(http.MethodPost, route, strings.NewReader(`{}`))
		if !s.authRequired(request) {
			t.Fatalf("plugin route bypassed auth: %s", route)
		}
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, request)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated route %s returned %d", route, w.Code)
		}
	}
}

func waitPluginCompletion(t *testing.T, s *server, id string) {
	t.Helper()
	q, e := s.pluginQueue()
	if e != nil {
		t.Fatal(e)
	}
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		j, e := q.Get(context.Background(), id)
		if e == nil && j.Status != "queued" && j.Status != "running" && j.Status != "cancelling" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("plugin task did not complete")
}
