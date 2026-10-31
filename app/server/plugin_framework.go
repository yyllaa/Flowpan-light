package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"flowpan/app/pluginapi"
	"flowpan/app/pluginhost"
	"flowpan/app/plugins"
	"flowpan/app/service"
)

func (s *server) pluginFramework() (*pluginhost.Host, error) {
	s.pluginHostMu.Lock()
	defer s.pluginHostMu.Unlock()
	if s.pluginHost != nil {
		return s.pluginHost, nil
	}
	f, err := s.flowpanService()
	if err != nil {
		return nil, err
	}
	var adapters []pluginhost.Adapter
	for _, definition := range plugins.BuiltinDefinitions() {
		switch definition.ID {
		case "115-sign":
			adapters = append(adapters, pluginhost.Adapter{
				Definition: definition,
				Read: func(context.Context) (pluginapi.Snapshot, error) {
					config := f.PluginSignConfig()
					options := []pluginapi.Option{{Value: "main", Label: "大号"}}
					for _, account := range f.Sub115PoolConfig().Accounts {
						if !account.Enabled || !account.CookieConfigured {
							continue
						}
						value := "pool:" + account.ID
						if account.ID == "legacy-sub115" {
							value = "sub115"
						}
						options = append(options, pluginapi.Option{Value: value, Label: account.Name})
						// Keep an existing explicit legacy pool ID selectable as-is.
						if account.ID == "legacy-sub115" {
							for _, selected := range config.Accounts {
								if selected == "pool:"+account.ID {
									options[len(options)-1].Value = selected
								}
							}
						}
					}
					state := pluginapi.State{Enabled: config.Enabled, Configured: true, Label: "已启用"}
					for _, descriptor := range f.PluginRegistry().Plugins {
						if descriptor.ID == "115-sign" {
							state.Configured = descriptor.Configured
							state.Detail = descriptor.Status.Detail
						}
					}
					if !config.Enabled {
						state.Label = "已停用"
					} else if !state.Configured {
						state.Label = "待配置"
					}
					return pluginapi.Snapshot{Config: map[string]any{"enabled": config.Enabled, "scheduled": config.Scheduled, "cron": config.Cron, "accounts": config.Accounts}, Options: map[string][]pluginapi.Option{"accounts": options}, State: state}, nil
				},
				Save: func(ctx context.Context, data map[string]any) error {
					encoded, _ := json.Marshal(data)
					var config service.PluginSignConfig
					if err := json.Unmarshal(encoded, &config); err != nil {
						return err
					}
					if err := f.SavePluginSignConfig(config); err != nil {
						return err
					}
					// The existing scheduler observes these same fields; no second registration.
					s.appendRuntimeLog("[plugin][115-sign] config saved enabled=%t scheduled=%t cron=%s", config.Enabled, config.Scheduled, config.Cron)
					return nil
				},
				Execute: func(ctx context.Context, action string) (pluginapi.Result, error) {
					config := f.PluginSignConfig()
					if request, ok := pluginapi.CurrentRequest(ctx); ok {
						b, _ := json.Marshal(request.Config)
						_ = json.Unmarshal(b, &config)
					}
					result := pluginapi.Result{Data: map[string]any{"success": 0, "failed": 0}}
					for _, account := range config.Accounts {
						if err := ctx.Err(); err != nil {
							return result, err
						}
						signed, err := f.Sign115(ctx, account)
						item := pluginapi.ResultItem{Label: account, Failed: err != nil}
						if err != nil {
							item.Message = err.Error()
							result.Data["failed"] = result.Data["failed"].(int) + 1
							s.notifyInteractionEvent(service.Notify115SignFailed(false, account, err))
						} else {
							item.Message = service.Sign115Message(signed)
							result.Data["success"] = result.Data["success"].(int) + 1
							s.notifyInteractionEvent(service.Notify115SignSuccess(signed))
						}
						result.Items = append(result.Items, item)
					}
					result.Failed = result.Data["failed"].(int) > 0
					result.Message = fmt.Sprintf("签到完成：成功 %d，失败 %d", result.Data["success"], result.Data["failed"])
					return result, nil
				},
			})
		case "strm-url":
			adapters = append(adapters, pluginhost.Adapter{
				Definition: definition,
				Read: func(context.Context) (pluginapi.Snapshot, error) {
					cfg := f.Config()
					return pluginapi.Snapshot{Config: map[string]any{"internal_base_url": cfg.StrmInternalBaseURL, "local_path": cfg.StrmLocalPath}, State: pluginapi.State{Enabled: true, Configured: cfg.StrmInternalBaseURL != "", Label: "待检测"}}, nil
				},
				Execute: func(ctx context.Context, action string) (pluginapi.Result, error) {
					if err := ctx.Err(); err != nil {
						return pluginapi.Result{}, err
					}
					result, err := f.InspectStrmInternalURLs(action == "repair")
					if err != nil {
						return pluginapi.Result{}, err
					}
					message := "STRM 地址检测完成"
					if action == "repair" {
						message = "STRM 地址修复完成"
					}
					return pluginapi.Result{Message: message, Failed: result.Failed > 0, Data: map[string]any{"scanned": result.Scanned, "remaining": result.Remaining, "updated": result.Updated, "missing": result.Missing, "failed": result.Failed, "target_url": result.TargetURL}}, nil
				},
			})
		}
	}
	adapters = append(adapters, s.legacyPluginAdapters(f)...)
	external, e := s.externalPluginAdapters()
	if e != nil {
		return nil, e
	}
	adapters = append(adapters, external...)
	s.pluginHost, err = pluginhost.New(adapters...)
	return s.pluginHost, err
}

// All versioned routes remain under the normal host authentication/CSRF layer.
func (s *server) handlePluginFramework(w http.ResponseWriter, r *http.Request) {
	defer recoverJSON(w)
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/plugins/v1"), "/")
	if parts[0] != "" {
		http.NotFound(w, r)
		return
	}
	if s.handlePluginJobAPI(w, r, parts) || s.handlePluginMarketAPI(w, r, parts) || s.handlePluginContributions(w, r, parts) {
		return
	}
	host, err := s.pluginFramework()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(parts) == 1 || (len(parts) == 2 && parts[1] == "") {
		if r.Method != http.MethodGet {
			writeAPIMethodNotAllowed(w, http.MethodGet)
			return
		}
		items := []pluginapi.Snapshot{}
		for _, id := range host.IDs() {
			snapshot, err := host.Snapshot(r.Context(), id)
			if err != nil {
				writeAPIBadRequestErr(w, err)
				return
			}
			s.enrichPluginSnapshot(r.Context(), &snapshot)
			items = append(items, snapshot)
		}
		writeAPIOK(w, map[string]any{"api_version": pluginapi.APIVersion, "plugins": items})
		return
	}
	id := parts[1]
	if len(parts) == 3 && parts[2] == "logs" && r.Method == http.MethodGet {
		store, e := s.pluginMarketStore()
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		logs, e := store.Logs(r.Context(), id)
		if e != nil {
			writeAPIBadRequestErr(w, e)
		} else {
			writeAPIOK(w, map[string]any{"items": logs})
		}
		return
	}
	if len(parts) == 2 && r.Method == http.MethodGet {
		snapshot, err := host.Snapshot(r.Context(), id)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		s.enrichPluginSnapshot(r.Context(), &snapshot)
		writeAPIOK(w, snapshot)
		return
	}
	if len(parts) == 3 && parts[2] == "config" {
		if r.Method != http.MethodPost {
			writeAPIMethodNotAllowed(w, http.MethodPost)
			return
		}
		var payload struct {
			Config map[string]any `json:"config"`
		}
		if !decodeRequestJSON(w, r, &payload) {
			return
		}
		queue, e := s.pluginQueue()
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		if err := queue.Pause(id, func() error { return host.Save(r.Context(), id, payload.Config) }); err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		snapshot, err := host.Snapshot(r.Context(), id)
		if err != nil {
			writeAPIBadRequestErr(w, err)
			return
		}
		writeAPIOK(w, snapshot, "配置已保存")
		return
	}
	if len(parts) == 4 && parts[2] == "actions" {
		if r.Method != http.MethodPost {
			writeAPIMethodNotAllowed(w, http.MethodPost)
			return
		}

		var payload struct {
			Confirmed bool           `json:"confirmed"`
			Input     map[string]any `json:"input"`
		}
		if !decodeRequestJSON(w, r, &payload) {
			return
		}
		job, e := s.submitPlugin(r.Context(), id, parts[3], payload.Input, payload.Confirmed, "", nil)
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return
		}
		writeJSON(w, http.StatusAccepted, cloudResponse{Code: 200, Msg: "任务已提交", Data: map[string]any{"task_id": job.ID, "task": job}})
		return
	}

	http.NotFound(w, r)
}
