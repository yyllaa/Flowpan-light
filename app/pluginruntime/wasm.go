// Package pluginruntime runs command-style WASI modules with explicit host calls.
// No host filesystem, environment variables or sockets are mounted into WASI.
package pluginruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"flowpan/app/pluginapi"
	"flowpan/app/plugins"
	"fmt"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const MaxResponse = 1 << 20

type Capability func(context.Context, pluginapi.Request, json.RawMessage) (any, error)
type Runner struct {
	Store        *plugins.Store
	Client       *http.Client
	Capabilities map[string]Capability
}
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > MaxResponse {
		return 0, fmt.Errorf("插件输出超过上限")
	}
	return b.Buffer.Write(p)
}

type call struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (r *Runner) Run(ctx context.Context, i plugins.Installation, request pluginapi.Request, mode string) (pluginapi.Result, error) {
	if i.Manifest.Definition == nil {
		return pluginapi.Result{}, fmt.Errorf("插件缺少运行合同")
	}
	d := *i.Manifest.Definition
	if e := d.Validate(); e != nil {
		return pluginapi.Result{}, e
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	modulePath := filepath.Join(i.PackageDir, filepath.FromSlash(i.Manifest.Runtime.Module))
	wasm, e := os.ReadFile(modulePath)
	if e != nil {
		return pluginapi.Result{}, e
	}
	if len(wasm) > 16<<20 {
		return pluginapi.Result{}, fmt.Errorf("插件模块过大")
	}
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(1024).WithCloseOnContextDone(true))
	defer rt.Close(context.Background())
	if _, e = wasi_snapshot_preview1.Instantiate(ctx, rt); e != nil {
		return pluginapi.Result{}, e
	}
	calls := 0
	_, e = rt.NewHostModuleBuilder("flowpan").NewFunctionBuilder().WithFunc(func(ctx context.Context, m api.Module, p, n, out, cap uint32) uint32 {
		calls++
		if calls > 128 || n > 64<<10 || cap > MaxResponse {
			return 0
		}
		raw, ok := m.Memory().Read(p, n)
		if !ok {
			return 0
		}
		var req call
		err := json.Unmarshal(raw, &req)
		var data any
		if err == nil {
			data, err = r.call(ctx, i, request, req, mode)
		}
		response := map[string]any{"data": data}
		if err != nil {
			response = map[string]any{"error": err.Error()}
		}
		b, _ := json.Marshal(response)
		if len(b) > int(cap) || len(b) > MaxResponse {
			return 0
		}
		if !m.Memory().Write(out, b) {
			return 0
		}
		return uint32(len(b))
	}).Export("host_call").Instantiate(ctx)
	if e != nil {
		return pluginapi.Result{}, e
	}
	input, _ := json.Marshal(map[string]any{"abi_version": "1", "mode": mode, "request": request})
	var out, stderr limitedBuffer
	_, e = rt.InstantiateWithConfig(ctx, wasm, wazero.NewModuleConfig().WithStdin(bytes.NewReader(input)).WithStdout(&out).WithStderr(&stderr).WithName(""))
	if exit, ok := e.(*sys.ExitError); ok && exit.ExitCode() == 0 {
		e = nil
	}
	if e != nil {
		return pluginapi.Result{}, fmt.Errorf("插件运行失败：%w", e)
	}
	var result pluginapi.Result
	if e = json.Unmarshal(out.Bytes(), &result); e != nil {
		return result, fmt.Errorf("插件返回结果格式错误")
	}
	if len(result.Items) > 1000 {
		return result, fmt.Errorf("插件结果条目过多")
	}
	return result, nil
}
func has(d pluginapi.Definition, p string) bool {
	for _, v := range d.Permissions {
		if v == p {
			return true
		}
	}
	return false
}
func (r *Runner) call(ctx context.Context, i plugins.Installation, request pluginapi.Request, c call, mode string) (any, error) {
	d := *i.Manifest.Definition
	permissions := map[string]string{"kv.get": "data.read", "kv.list": "data.read", "kv.set": "data.write", "log": "log.write", "notify": "notification.send", "http.fetch": "http.fetch", "files.list": "files.read", "files.copy": "files.copy", "files.upload": "files.upload", "task.progress": "task.progress"}
	permission, ok := permissions[c.Method]
	if !ok || !has(d, permission) {
		return nil, fmt.Errorf("插件未获准调用此能力")
	}
	// Migration/health can touch only plugin-private data; never replay business writes.
	if mode != "run" && c.Method != "kv.get" && c.Method != "kv.list" && c.Method != "kv.set" && c.Method != "log" {
		return nil, fmt.Errorf("生命周期检查只允许访问插件私有数据")
	}
	readOnly := false
	for _, action := range d.Actions {
		if action.ID == request.ActionID && action.Kind == "probe" {
			readOnly = true
			break
		}
	}
	if readOnly {
		switch c.Method {
		case "kv.set", "files.copy", "files.upload", "notify":
			return nil, fmt.Errorf("检测动作只允许读取业务数据")
		}
	}
	var p struct {
		Key     string          `json:"key"`
		Value   json.RawMessage `json:"value"`
		Message string          `json:"message"`
	}
	if len(c.Params) > 0 {
		if e := json.Unmarshal(c.Params, &p); e != nil {
			return nil, e
		}
	}
	switch c.Method {
	case "kv.get", "kv.list":
		state, e := r.Store.PluginState(ctx, i.PluginID, time.Now())
		if e != nil {
			return nil, e
		}
		if c.Method == "kv.list" {
			return state, nil
		}
		return state[p.Key], nil
	case "kv.set":
		if strings.HasPrefix(p.Key, "_host") || len(p.Key) > 128 {
			return nil, fmt.Errorf("无效的数据键")
		}
		return nil, r.Store.PutPluginState(ctx, i.PluginID, p.Key, p.Value, time.Time{})
	case "task.progress":
		var progress pluginapi.Progress
		if e := json.Unmarshal(c.Params, &progress); e != nil {
			return nil, e
		}
		return nil, pluginapi.ReportProgress(ctx, progress)
	case "http.fetch":
		return r.fetch(ctx, i, c.Params, readOnly)
	default:
		if f := r.Capabilities[c.Method]; f != nil {
			return f(ctx, request, c.Params)
		}
	}
	return nil, fmt.Errorf("宿主能力未注册")
}
func (r *Runner) fetch(ctx context.Context, i plugins.Installation, raw json.RawMessage, readOnly bool) (any, error) {
	var p struct {
		URL    string `json:"url"`
		Method string `json:"method"`
		Body   string `json:"body"`
		Secret string `json:"auth_secret"`
	}
	if e := json.Unmarshal(raw, &p); e != nil {
		return nil, e
	}
	if p.Method == "" {
		p.Method = "GET"
	}
	if readOnly && p.Method != "GET" {
		return nil, fmt.Errorf("检测动作只允许 GET 请求")
	}
	if p.Method != "GET" && p.Method != "POST" {
		return nil, fmt.Errorf("HTTP 方法未开放")
	}
	allowed := func(u *url.URL) bool {
		if u.Scheme != "https" || u.User != nil {
			return false
		}
		for _, h := range i.Manifest.Definition.HTTPHosts {
			if strings.EqualFold(u.Host, h) {
				return true
			}
		}
		return false
	}
	u, e := url.Parse(p.URL)
	if e != nil || !allowed(u) {
		return nil, fmt.Errorf("HTTP 目标未授权")
	}
	if len(p.Body) > 64<<10 {
		return nil, fmt.Errorf("HTTP 请求过大")
	}
	client := http.Client{Timeout: 15 * time.Second}
	if r.Client != nil {
		client = *r.Client
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !allowed(req.URL) {
			return fmt.Errorf("HTTP 重定向未授权")
		}
		return nil
	}
	req, e := http.NewRequestWithContext(ctx, p.Method, p.URL, strings.NewReader(p.Body))
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "Flowpan-Plugin/1")
	if p.Secret != "" {
		value, e := r.Store.Secret(ctx, i.PluginID, p.Secret)
		if e != nil {
			return nil, e
		}
		req.Header.Set("Authorization", "Bearer "+value)
	}
	res, e := client.Do(req)
	if e != nil {
		return nil, fmt.Errorf("插件 HTTP 请求失败")
	}
	defer res.Body.Close()
	b, e := io.ReadAll(io.LimitReader(res.Body, MaxResponse+1))
	if e != nil || len(b) > MaxResponse {
		return nil, fmt.Errorf("HTTP 响应超出上限")
	}
	return map[string]any{"status": res.StatusCode, "body": string(b)}, nil
}
