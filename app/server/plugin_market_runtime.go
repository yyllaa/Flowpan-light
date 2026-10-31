package server

import (
	"context"
	"encoding/json"
	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"fmt"
	"net/http"
	"strconv"
)

func (s *server) handlePluginMarketAPI(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 2 || parts[1] != "market" {
		return false
	}
	st, e := s.pluginMarketStore()
	if e != nil {
		writeAPIBadRequestErr(w, e)
		return true
	}
	if len(parts) == 2 && r.Method == "GET" {
		builtin, e := st.EnsureBuiltinSource(r.Context())
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return true
		}
		data, e := pluginMarketSnapshot(r.Context(), st, builtin)
		if e != nil {
			writeAPIBadRequestErr(w, e)
		} else {
			writeAPIOK(w, data)
		}
		return true
	}
	if len(parts) == 4 && parts[3] == "grants" && r.Method == "GET" {
		scope, e := st.Grants(r.Context(), parts[2])
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return true
		}
		accounts := []pluginapi.Option{{Value: "main", Label: "主号网盘"}, {Value: "local", Label: "本机目录"}}
		f, e := s.flowpanService()
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return true
		}
		for _, a := range f.Sub115PoolConfig().Accounts {
			if a.Enabled {
				accounts = append(accounts, pluginapi.Option{Value: "pool:" + a.ID, Label: a.Name})
			}
		}
		writeAPIOK(w, map[string]any{"scope": scope, "accounts": accounts})
		return true
	}
	if r.Method != "POST" {
		writeAPIMethodNotAllowed(w, "POST")
		return true
	}
	if len(parts) == 3 && parts[2] == "sources" {
		var input plugins.SourceInput
		if !decodeRequestJSON(w, r, &input) {
			return true
		}
		source, e := st.AddSource(r.Context(), input)
		if e != nil {
			writeAPIBadRequestErr(w, e)
		} else {
			writeAPIOK(w, source)
		}
		return true
	}
	if len(parts) == 5 && parts[2] == "sources" {
		id, _ := strconv.ParseInt(parts[3], 10, 64)
		switch parts[4] {
		case "refresh":
			client, clientErr := s.pluginHTTPClient()
			e = clientErr
			if e == nil {
				e = st.RefreshSource(r.Context(), id, client)
			}
			if e != nil {
				_ = st.RecordSourceSyncError(context.WithoutCancel(r.Context()), id, e)
			}
		case "enabled":
			var p struct {
				Enabled bool `json:"enabled"`
			}
			if !decodeRequestJSON(w, r, &p) {
				return true
			}
			e = st.SetSourceEnabled(r.Context(), id, p.Enabled)
		default:
			e = fmt.Errorf("插件源操作不存在")
		}
		if e != nil {
			writeAPIBadRequestErr(w, e)
		} else {
			writeAPIOK(w, nil)
		}
		return true
	}
	if len(parts) == 3 && parts[2] == "install" {
		var p pluginMarketInstallRequest
		if !decodeRequestJSON(w, r, &p) {
			return true
		}
		q, e := s.pluginQueue()
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return true
		}
		var i plugins.Installation
		e = q.Pause(p.PluginID, func() error {
			source, e := st.GetSource(r.Context(), p.SourceID)
			if e != nil {
				return e
			}
			if source.Kind == plugins.SourceKindBuiltin {
				i, e = st.InstallCatalogPlugin(r.Context(), p.SourceID, p.PluginID)
				return e
			}
			client, clientErr := s.pluginHTTPClient()
			if clientErr != nil {
				return clientErr
			}
			i, e = st.Activate(r.Context(), p.SourceID, p.PluginID, plugins.NewGitHubPackageFetcher(client), s.pluginHealth(st))
			return e
		})
		s.invalidatePluginHost()
		if e != nil {
			writeAPIBadRequestErr(w, e)
		} else {
			writeAPIOK(w, i, "插件已安装")
		}
		return true
	}
	if len(parts) == 4 {
		id, op := parts[2], parts[3]
		q, e := s.pluginQueue()
		if e != nil {
			writeAPIBadRequestErr(w, e)
			return true
		}
		if op == "grants" {
			var scope pluginapi.Scope
			if !decodeRequestJSON(w, r, &scope) {
				return true
			}
			e = q.Pause(id, func() error { return st.SaveGrants(r.Context(), id, scope) })
		} else {
			var p struct {
				Enabled bool `json:"enabled"`
				Erase   bool `json:"erase"`
			}
			if op != "rollback" && !decodeRequestJSON(w, r, &p) {
				return true
			}
			if op == "enabled" && !p.Enabled {
				e = q.StopPlugin(r.Context(), id, func() error { return st.SetInstallationEnabled(r.Context(), id, false) })
			} else {
				e = q.Pause(id, func() error {
					switch op {
					case "enabled":
						if e := q.CancelQueued(r.Context(), id); e != nil {
							return e
						}
						return st.SetInstallationEnabled(r.Context(), id, p.Enabled)
					case "rollback":
						return st.Rollback(r.Context(), id, s.pluginHealth(st))
					case "uninstall":
						if e := q.CancelQueued(r.Context(), id); e != nil {
							return e
						}
						return st.Uninstall(r.Context(), id, p.Erase)
					default:
						return fmt.Errorf("插件操作不存在")
					}
				})
			}
		}
		s.invalidatePluginHost()
		if e != nil {
			writeAPIBadRequestErr(w, e)
		} else {
			writeAPIOK(w, nil, "插件状态已更新")
		}
		return true
	}
	writeAPIBadRequest(w, "插件操作不存在")
	return true
}
func (s *server) handlePluginContributions(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) != 2 || parts[1] != "contributions" {
		return false
	}
	if r.Method != "GET" {
		writeAPIMethodNotAllowed(w, "GET")
		return true
	}
	h, e := s.pluginFramework()
	if e != nil {
		writeAPIBadRequestErr(w, e)
		return true
	}
	items := []map[string]any{}
	for _, id := range h.IDs() {
		snapshot, e := h.Snapshot(r.Context(), id)
		if e != nil || !snapshot.State.Enabled {
			continue
		}
		s.enrichPluginSnapshot(r.Context(), &snapshot)
		for _, c := range snapshot.Definition.Contributions {
			item := map[string]any{"plugin_id": id, "plugin_name": snapshot.Definition.Name, "point": c.Point, "label": c.Label, "action": c.Action, "file_types": c.FileTypes, "running": snapshot.Running}
			for _, a := range snapshot.Definition.Actions {
				if a.ID == c.Action {
					item["danger"] = a.Danger
					item["confirmation"] = a.Confirmation
				}
			}
			if c.Point == "dashboard" && snapshot.Result != nil {
				item["message"] = snapshot.Result.Message
				item["data"] = snapshot.Result.Data
			}
			items = append(items, item)
		}
	}
	writeAPIOK(w, map[string]any{"items": items})
	return true
}
func (s *server) executeWallpaperPlugin(ctx context.Context) (pluginapi.Result, error) {
	f, e := s.flowpanService()
	if e != nil {
		return pluginapi.Result{}, e
	}
	cfg := f.Config()
	sources := authBackgroundSources(cfg)
	if len(sources) == 0 {
		return pluginapi.Result{}, fmt.Errorf("请先配置壁纸来源")
	}
	candidate := authBackgroundForSource(cfg, sources[0])
	b, _ := json.Marshal(candidate)
	var data map[string]any
	_ = json.Unmarshal(b, &data)
	if e = ctx.Err(); e != nil {
		return pluginapi.Result{}, e
	}
	return pluginapi.Result{Message: "壁纸已刷新", Data: data}, nil
}
