package server

import (
	"context"
	"encoding/json"
	"flowpan/app/core"
	"flowpan/app/pluginapi"
	"flowpan/app/pluginhost"
	"flowpan/app/pluginjobs"
	"flowpan/app/pluginruntime"
	"flowpan/app/plugins"
	"flowpan/app/service"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (s *server) pluginQueue() (*pluginjobs.Queue, error) {
	s.pluginQueueMu.Lock()
	defer s.pluginQueueMu.Unlock()
	if s.pluginJobs != nil {
		return s.pluginJobs, nil
	}
	q, e := pluginjobs.Open(s.runtime.context(), filepath.Join(s.paths.ConfigDir, "plugin_tasks.db"), func(ctx context.Context, r pluginapi.Request) (pluginapi.Result, error) {
		h, e := s.pluginFramework()
		if e != nil {
			return pluginapi.Result{}, e
		}
		snap, e := h.Snapshot(ctx, r.PluginID)
		if e != nil {
			return pluginapi.Result{}, e
		}
		if snap.Definition.Version != r.Version {
			return pluginapi.Result{}, fmt.Errorf("插件版本已变化，请核验后重新提交")
		}
		s.enrichPluginSnapshot(ctx, &snap)
		return h.Execute(ctx, r.PluginID, r.ActionID, r.Confirmed)
	})
	if e != nil {
		return nil, e
	}
	s.pluginJobs = q
	return q, nil
}
func (s *server) submitPlugin(ctx context.Context, id, action string, input map[string]any, confirmed bool, key string, event *pluginapi.Event) (pluginjobs.Job, error) {
	h, e := s.pluginFramework()
	if e != nil {
		return pluginjobs.Job{}, e
	}
	snap, e := h.Snapshot(ctx, id)
	if e != nil {
		return pluginjobs.Job{}, e
	}
	s.enrichPluginSnapshot(ctx, &snap)
	var a *pluginapi.Action
	for _, v := range snap.Definition.Actions {
		if v.ID == action {
			v := v
			a = &v
			break
		}
	}
	if a == nil {
		return pluginjobs.Job{}, fmt.Errorf("插件动作不存在")
	}
	if a.Danger && !confirmed {
		return pluginjobs.Job{}, fmt.Errorf("请先确认插件操作")
	}
	if (a.RequiresEnabled || snap.Definition.Runtime == "wasm") && !snap.State.Enabled {
		return pluginjobs.Job{}, fmt.Errorf("插件未启用")
	}
	if c := a.RequiresResult; c != nil {
		if snap.Result == nil {
			return pluginjobs.Job{}, fmt.Errorf("请先检测后再操作")
		}
		b, _ := json.Marshal(snap.Result.Data[c.Field])
		var value float64
		_ = json.Unmarshal(b, &value)
		if value <= c.GreaterThan {
			return pluginjobs.Job{}, fmt.Errorf("没有需要处理的项目")
		}
	}
	if input == nil {
		input = map[string]any{}
	}
	scope := pluginapi.Scope{}
	if snap.Definition.Runtime == "wasm" {
		st, e := s.pluginMarketStore()
		if e != nil {
			return pluginjobs.Job{}, e
		}
		scope, e = st.Grants(ctx, id)
		if e != nil {
			return pluginjobs.Job{}, e
		}
	} else {
		f, e := s.flowpanService()
		if e != nil {
			return pluginjobs.Job{}, e
		}
		cfg := f.GetPluginScheduleConfig()
		if id == "115-folder-clean" && input["items"] == nil && input["targets"] == nil {
			input["items"] = cfg.FolderClean
		}
		if id == "115-recycle" && len(input) == 0 {
			input = map[string]any{"days": cfg.Recycle.Days, "accounts": cfg.Recycle.Accounts, "confirm": "清空回收站", "main_password": cfg.Recycle.MainPassword, "sub_password": cfg.Recycle.SubPassword}
		}
	}
	// JSON roundtrip detaches request values from callers and freezes the submitted scope.
	r := pluginapi.Request{PluginID: id, Version: snap.Definition.Version, ActionID: action, Input: input, Config: snap.Config, Scope: scope, Confirmed: confirmed, Event: event}
	b, e := json.Marshal(r)
	if e != nil || len(b) > 1<<20 {
		return pluginjobs.Job{}, fmt.Errorf("插件输入过大或无效")
	}
	_ = json.Unmarshal(b, &r)
	q, e := s.pluginQueue()
	if e != nil {
		return pluginjobs.Job{}, e
	}
	return q.Submit(ctx, r, *a, key)
}
func (s *server) enrichPluginSnapshot(ctx context.Context, snap *pluginapi.Snapshot) {
	q, e := s.pluginQueue()
	if e != nil {
		return
	}
	jobs, _, e := q.List(ctx, snap.Definition.ID, 50, 0)
	if e != nil {
		return
	}
	for _, j := range jobs {
		if j.Status == "queued" || j.Status == "running" || j.Status == "cancelling" {
			snap.Running = true
		}
		if snap.Result == nil && j.Result != nil {
			res := *j.Result
			snap.Result = &res
			if h, e := s.pluginFramework(); e == nil {
				h.RestoreResult(snap.Definition.ID, res)
			}
		}
	}
}
func (s *server) legacyPluginAdapters(f *service.Flowpan) []pluginhost.Adapter {
	out := []pluginhost.Adapter{}
	for _, descriptor := range f.PluginRegistry().Plugins {
		if descriptor.ID == "115-sign" || descriptor.ID == "strm-url" {
			continue
		}
		id := descriptor.ID
		d := pluginapi.Definition{SchemaVersion: 2, APIVersion: "1", ID: id, Version: "builtin-v2", Name: descriptor.Name, Description: descriptor.Description, Category: descriptor.Category, Icon: "settings", Runtime: "builtin", ConfigVersion: 1, LegacyUI: true}
		actions := map[string]service.PluginAction{}
		for _, action := range descriptor.Actions {
			if action.Kind != "run" && action.Kind != "probe" {
				continue
			}
			if action.Endpoint == "" && id != "login-wallpaper" {
				continue
			}
			a := pluginapi.Action{ID: action.ID, Label: action.Label, Kind: action.Kind, RequiresEnabled: action.RequiresEnabled, Danger: action.Danger, Cancellable: !action.Danger, Idempotent: action.Kind == "probe", TimeoutSeconds: 600}
			if a.Danger {
				a.Confirmation = "确认执行此操作？"
			}
			d.Actions = append(d.Actions, a)
			actions[a.ID] = action
		}
		if len(d.Actions) == 0 {
			continue
		}
		out = append(out, pluginhost.Adapter{Definition: d, Read: func(ctx context.Context) (pluginapi.Snapshot, error) {
			for _, p := range f.PluginRegistry().Plugins {
				if p.ID == id {
					return pluginapi.Snapshot{Config: map[string]any{}, State: pluginapi.State{Enabled: p.Enabled, Configured: p.Configured, Label: p.Status.Label, Detail: p.Status.Detail}}, nil
				}
			}
			return pluginapi.Snapshot{}, fmt.Errorf("插件不存在")
		}, Execute: func(ctx context.Context, action string) (pluginapi.Result, error) {
			if id == "login-wallpaper" {
				return s.executeWallpaperPlugin(ctx)
			}
			r, _ := pluginapi.CurrentRequest(ctx)
			raw, _ := json.Marshal(r.Input)
			source := httptest.NewRequest("POST", "/", nil).WithContext(ctx)
			code, _, body := s.dispatchPluginRegistryAction(source, actions[action], raw)
			var response struct {
				Code int             `json:"code"`
				Msg  string          `json:"msg"`
				Data json.RawMessage `json:"data"`
			}
			if e := json.Unmarshal(body, &response); e != nil {
				return pluginapi.Result{}, e
			}
			res := pluginapi.Result{Message: response.Msg, Failed: code >= 400 || response.Code != 200}
			if len(response.Data) > 0 {
				if json.Unmarshal(response.Data, &res.Data) != nil {
					var value any
					_ = json.Unmarshal(response.Data, &value)
					res.Data = map[string]any{"items": value}
				}
			}
			return res, nil
		}})
	}
	out = append(out, pluginhost.Adapter{
		Definition: pluginapi.Definition{SchemaVersion: 2, APIVersion: "1", ID: "sub115-pool-rules", Version: "builtin-v2", Name: "115小号池规则", Runtime: "builtin", ConfigVersion: 1, LegacyUI: true, Actions: []pluginapi.Action{{ID: "inspect", Label: "查看绑定", Kind: "probe", Idempotent: true, Cancellable: true}}},
		Read: func(ctx context.Context) (pluginapi.Snapshot, error) {
			cfg := f.Sub115PoolConfig()
			return pluginapi.Snapshot{Config: map[string]any{}, State: pluginapi.State{Enabled: true, Configured: true, Label: fmt.Sprintf("%d 个绑定", len(cfg.Rules))}}, nil
		},
		Execute: func(ctx context.Context, action string) (pluginapi.Result, error) {
			cfg := f.Sub115PoolConfig()
			return pluginapi.Result{Message: fmt.Sprintf("%d 个绑定", len(cfg.Rules)), Data: map[string]any{"rules": cfg.Rules, "accounts": len(cfg.Accounts)}}, ctx.Err()
		},
	})
	return out
}
func (s *server) externalPluginAdapters() ([]pluginhost.Adapter, error) {
	st, e := s.pluginMarketStore()
	if e != nil {
		return nil, e
	}
	installed, e := st.ListInstallations(context.Background())
	if e != nil {
		return nil, e
	}
	out := []pluginhost.Adapter{}
	for _, i := range installed {
		if i.Manifest.Runtime.Kind != "wasm" || i.State != plugins.InstallStateInstalled || i.Manifest.Definition == nil {
			continue
		}
		id := i.PluginID
		d := *i.Manifest.Definition
		out = append(out, pluginhost.Adapter{Definition: d, Read: func(ctx context.Context) (pluginapi.Snapshot, error) {
			current, e := st.GetInstallation(ctx, id)
			if e != nil {
				return pluginapi.Snapshot{}, e
			}
			cfg, secrets, e := st.ConfigValues(ctx, id)
			if e != nil {
				return pluginapi.Snapshot{}, e
			}
			opts := map[string][]pluginapi.Option{}
			f, e := s.flowpanService()
			if e != nil {
				return pluginapi.Snapshot{}, e
			}
			opts["accounts"] = []pluginapi.Option{{Value: "main", Label: "大号"}}
			for _, a := range f.Sub115PoolConfig().Accounts {
				if a.Enabled && a.CookieConfigured {
					opts["accounts"] = append(opts["accounts"], pluginapi.Option{Value: "pool:" + a.ID, Label: a.Name})
				}
			}
			for _, field := range d.Fields {
				if field.Type == "account-list" {
					opts[field.Key] = opts["accounts"]
				}
			}
			label := "已停用"
			if current.Enabled {
				label = "已启用"
			}
			return pluginapi.Snapshot{Config: cfg, Secrets: secrets, Options: opts, State: pluginapi.State{Enabled: current.Enabled, Configured: true, Label: label}}, nil
		}, Save: func(ctx context.Context, values map[string]any) error { return st.SaveValues(ctx, id, values) }, Execute: func(ctx context.Context, action string) (pluginapi.Result, error) {
			current, e := st.GetInstallation(ctx, id)
			if e != nil {
				return pluginapi.Result{}, e
			}
			if !current.Enabled {
				return pluginapi.Result{}, fmt.Errorf("插件未启用")
			}
			request, ok := pluginapi.CurrentRequest(ctx)
			if !ok {
				return pluginapi.Result{}, fmt.Errorf("缺少后台任务上下文")
			}
			runner, e := s.pluginWASMRunner(st)
			if e != nil {
				return pluginapi.Result{}, e
			}
			return runner.Run(ctx, current, request, "run")
		}})
	}
	return out, nil
}
func (s *server) pluginHTTPClient() (*http.Client, error) {
	f, e := s.flowpanService()
	if e != nil {
		return nil, e
	}
	return f.PluginHTTPClient()
}
func (s *server) pluginWASMRunner(st *plugins.Store) (*pluginruntime.Runner, error) {
	client, e := s.pluginHTTPClient()
	if e != nil {
		return nil, e
	}
	return &pluginruntime.Runner{Store: st, Client: client, Capabilities: map[string]pluginruntime.Capability{"files.copy": s.pluginCopyCapability, "files.upload": s.pluginUploadCapability,
		"log": func(ctx context.Context, r pluginapi.Request, b json.RawMessage) (any, error) {
			var p struct {
				Message string `json:"message"`
			}
			if e := json.Unmarshal(b, &p); e != nil {
				return nil, e
			}
			if len(p.Message) > 4096 {
				p.Message = p.Message[:4096]
			}
			s.appendRuntimeLog("[plugin][%s] %s", r.PluginID, p.Message)
			return nil, st.AppendLog(ctx, r.PluginID, p.Message)
		},
		"notify": func(ctx context.Context, r pluginapi.Request, b json.RawMessage) (any, error) {
			var p struct {
				Message string `json:"message"`
			}
			if e := json.Unmarshal(b, &p); e != nil {
				return nil, e
			}
			if len(p.Message) > 4096 {
				return nil, fmt.Errorf("通知内容过长")
			}
			s.notifyInteractionEvent(service.NotifyPluginStatus(r.PluginID, "完成", p.Message))
			return nil, nil
		},
		"files.list": func(ctx context.Context, r pluginapi.Request, b json.RawMessage) (any, error) {
			var p struct {
				Account string `json:"account"`
				Root    string `json:"root"`
				Path    string `json:"path"`
			}
			if e := json.Unmarshal(b, &p); e != nil {
				return nil, e
			}
			if !scopeAllows(r.Scope, p.Account, p.Path) {
				return nil, fmt.Errorf("账号或目录未授权")
			}
			if p.Account != "main" {
				return nil, fmt.Errorf("该账号尚无宿主索引")
			}
			entries, e := core.ListCloudIndexEntriesByPrefix(s.paths, p.Root, p.Path)
			if len(entries) > 1000 {
				entries = entries[:1000]
			}
			return entries, e
		},
	}}, nil
}
func scopeAllows(scope pluginapi.Scope, account, p string) bool {
	match := false
	for _, a := range scope.Accounts {
		if a == account {
			match = true
		}
	}
	if !match {
		return false
	}
	p = filepath.ToSlash(filepath.Clean(p))
	for _, root := range scope.Directories {
		root = strings.TrimSuffix(filepath.ToSlash(filepath.Clean(root)), "/")
		if p == root || strings.HasPrefix(p, root+"/") {
			return true
		}
	}
	return false
}
func (s *server) pluginHealth(st *plugins.Store) func(plugins.Installation, string) error {
	return func(i plugins.Installation, old string) error {
		if i.Manifest.Definition == nil {
			return fmt.Errorf("插件缺少运行合同")
		}
		if i.Manifest.MinHostVersion != "" && i.Manifest.MinHostVersion != "1" {
			return fmt.Errorf("插件宿主版本不兼容")
		}
		request := pluginapi.Request{PluginID: i.PluginID, Version: i.Version, Input: map[string]any{"previous_version": old, "config_version": i.ConfigSchemaVersion, "data_version": i.DataSchemaVersion}}
		runner, e := s.pluginWASMRunner(st)
		if e != nil {
			return e
		}
		if old != "" && old != i.Version {
			res, e := runner.Run(s.runtime.context(), i, request, "migrate")
			if e != nil {
				return e
			}
			if res.Failed {
				return fmt.Errorf("插件数据迁移失败")
			}
		}
		res, e := runner.Run(s.runtime.context(), i, request, "health")
		if e != nil {
			return e
		}
		if res.Failed {
			return fmt.Errorf("插件健康检查失败")
		}
		return nil
	}
}
func (s *server) invalidatePluginHost() {
	s.pluginHostMu.Lock()
	s.pluginHost = nil
	s.pluginHostMu.Unlock()
}
func (s *server) startPluginEventRelay() {
	s.runtime.goRun(func(ctx context.Context) {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			files := []string{core.CloudIndexDBPath(s.paths), filepath.Join(s.paths.ConfigDir, "plugin_tasks.db"), filepath.Join(s.paths.ConfigDir, "audiobook.db"), filepath.Join(s.paths.ConfigDir, "organize.db")}
			for _, filename := range files {
				if _, e := os.Stat(filename); e != nil {
					continue
				}
				e := core.RelayPluginEvents(ctx, filename, s.deliverPluginEvent)
				if e != nil && ctx.Err() == nil {
					s.appendRuntimeLog("[plugin][events] relay failed: %v", e)
				}
			}
		}
	})
}
func (s *server) deliverPluginEvent(event pluginapi.Event) error {
	st, e := s.pluginMarketStore()
	if e != nil {
		return e
	}
	all, e := st.ListInstallations(s.runtime.context())
	if e != nil {
		return e
	}
	for _, i := range all {
		if !i.Enabled || i.State != plugins.InstallStateInstalled || i.Manifest.Definition == nil {
			continue
		}
		for _, sub := range i.Manifest.Definition.Subscriptions {
			if sub.Type != event.Type {
				continue
			}
			// A scoped event is delivered only within the user's granted accounts/directories.
			scope, e := st.Grants(s.runtime.context(), i.PluginID)
			if e != nil {
				return e
			}
			if len(event.Scope.Directories) > 0 {
				match := false
				for _, a := range event.Scope.Accounts {
					for _, p := range event.Scope.Directories {
						if scopeAllows(scope, a, p) {
							match = true
						}
					}
				}
				if !match {
					continue
				}
			}
			if _, e = s.submitPlugin(s.runtime.context(), i.PluginID, sub.Action, map[string]any{}, true, "event:"+event.ID+":"+i.PluginID+":"+sub.Action, &event); e != nil {
				return e
			}
		}
	}
	return nil
}
func (s *server) handlePluginJobAPI(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 2 || parts[1] != "tasks" {
		return false
	}
	q, e := s.pluginQueue()
	if e != nil {
		writeAPIBadRequestErr(w, e)
		return true
	}
	if len(parts) == 2 && r.Method == "GET" {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		jobs, total, e := q.List(r.Context(), r.URL.Query().Get("plugin_id"), limit, offset)
		if e != nil {
			writeAPIBadRequestErr(w, e)
		} else {
			writeAPIOK(w, map[string]any{"items": jobs, "total": total})
		}
		return true
	}
	if len(parts) == 3 && parts[2] == "clear" && r.Method == "POST" {
		e = q.Clear(r.Context(), r.URL.Query().Get("plugin_id"))
		if e != nil {
			writeAPIBadRequestErr(w, e)
		} else {
			writeAPIOK(w, nil, "记录已清理")
		}
		return true
	}
	if len(parts) == 3 && r.Method == "GET" {
		j, e := q.Get(r.Context(), parts[2])
		if e != nil {
			writeAPIBadRequestErr(w, e)
		} else {
			writeAPIOK(w, j)
		}
		return true
	}
	if len(parts) == 4 && r.Method == "POST" {
		id := parts[2]
		switch parts[3] {
		case "cancel":
			e = q.Cancel(r.Context(), id)
		case "delete":
			e = q.Delete(r.Context(), id)
		case "retry":
			var j pluginjobs.Job
			j, e = q.Retry(r.Context(), id)
			if e == nil {
				writeAPIOK(w, j)
				return true
			}
		default:
			e = fmt.Errorf("任务操作不存在")
		}
		if e != nil {
			writeAPIBadRequestErr(w, e)
		} else {
			writeAPIOK(w, nil)
		}
		return true
	}
	writeAPIMethodNotAllowed(w, http.MethodPost)
	return true
}
