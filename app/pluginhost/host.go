// Package pluginhost dispatches registered adapters through pluginapi contracts.
// Scheduling and durable execution continue to belong to the server task host.
package pluginhost

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"flowpan/app/pluginapi"
)

type Adapter struct {
	Definition pluginapi.Definition
	Read       func(context.Context) (pluginapi.Snapshot, error)
	Save       func(context.Context, map[string]any) error
	Execute    func(context.Context, string) (pluginapi.Result, error)
}

type Host struct {
	mu       sync.Mutex
	adapters map[string]Adapter
	running  map[string]bool
	results  map[string]pluginapi.Result
}

func New(adapters ...Adapter) (*Host, error) {
	h := &Host{adapters: map[string]Adapter{}, running: map[string]bool{}, results: map[string]pluginapi.Result{}}
	for _, adapter := range adapters {
		if err := adapter.Definition.Validate(); err != nil {
			return nil, err
		}
		id := adapter.Definition.ID
		if _, exists := h.adapters[id]; exists {
			return nil, fmt.Errorf("插件重复注册：%s", id)
		}
		if adapter.Read == nil || adapter.Execute == nil {
			return nil, fmt.Errorf("插件处理器不完整：%s", id)
		}
		h.adapters[id] = adapter
	}
	return h, nil
}

func (h *Host) IDs() []string {
	ids := make([]string, 0, len(h.adapters))
	for id := range h.adapters {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (h *Host) Snapshot(ctx context.Context, id string) (pluginapi.Snapshot, error) {
	adapter, ok := h.adapters[id]
	if !ok {
		return pluginapi.Snapshot{}, fmt.Errorf("插件不存在")
	}
	snapshot, err := adapter.Read(ctx)
	if err != nil {
		return pluginapi.Snapshot{}, err
	}
	snapshot.Definition = adapter.Definition
	h.mu.Lock()
	snapshot.Running = h.running[id]
	if result, ok := h.results[id]; ok {
		copy := result
		snapshot.Result = &copy
	}
	h.mu.Unlock()
	return snapshot, nil
}

func (h *Host) Save(ctx context.Context, id string, config map[string]any) error {
	adapter, ok := h.adapters[id]
	if !ok || adapter.Save == nil {
		return fmt.Errorf("插件配置为只读")
	}
	if config == nil {
		return fmt.Errorf("插件配置不能为空")
	}
	snapshot, err := adapter.Read(ctx)
	if err != nil {
		return err
	}
	if err = ValidateConfig(adapter.Definition, snapshot.Options, config); err != nil {
		return err
	}
	if !h.claim(id) {
		return fmt.Errorf("插件正在运行，请稍后再试")
	}
	defer h.release(id)
	return adapter.Save(ctx, config)
}

func (h *Host) Execute(ctx context.Context, id, actionID string, confirmed bool) (result pluginapi.Result, err error) {
	defer func() {
		if recover() != nil {
			result = pluginapi.Result{}
			err = fmt.Errorf("插件执行异常")
		}
	}()
	adapter, exists := h.adapters[id]
	if !exists {
		return pluginapi.Result{}, fmt.Errorf("插件不存在")
	}
	var action *pluginapi.Action
	for _, candidate := range adapter.Definition.Actions {
		if candidate.ID == actionID {
			copy := candidate
			action = &copy
			break
		}
	}
	if action == nil {
		return pluginapi.Result{}, fmt.Errorf("插件动作不存在")
	}
	if action.Danger && !confirmed {
		return pluginapi.Result{}, fmt.Errorf("请先确认插件操作")
	}
	if !h.claim(id) {
		return pluginapi.Result{}, fmt.Errorf("插件正在运行，请稍后再试")
	}
	defer h.release(id)
	snapshot, err := h.Snapshot(ctx, id)
	if err != nil {
		return pluginapi.Result{}, err
	}
	if action.RequiresEnabled && !snapshot.State.Enabled {
		return pluginapi.Result{}, fmt.Errorf("插件未启用")
	}
	if c := action.RequiresResult; c != nil {
		if snapshot.Result == nil {
			return pluginapi.Result{}, fmt.Errorf("请先检测后再操作")
		}
		value, _ := json.Marshal(snapshot.Result.Data[c.Field])
		var number float64
		if json.Unmarshal(value, &number) != nil || number <= c.GreaterThan {
			return pluginapi.Result{}, fmt.Errorf("没有需要处理的项目")
		}
	}
	result, err = adapter.Execute(ctx, actionID)
	if err == nil {
		h.mu.Lock()
		h.results[id] = result
		h.mu.Unlock()
	}
	return result, err
}

func (h *Host) RestoreResult(id string, r pluginapi.Result) {
	h.mu.Lock()
	if _, ok := h.results[id]; !ok {
		h.results[id] = r
	}
	h.mu.Unlock()
}
func (h *Host) claim(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running[id] {
		return false
	}
	h.running[id] = true
	return true
}

func (h *Host) release(id string) { h.mu.Lock(); delete(h.running, id); h.mu.Unlock() }

// ValidateConfig rejects unknown and read-only input before any persistence.
// Domain validation, including the existing cron parser, remains in the adapter.
func ValidateConfig(d pluginapi.Definition, options map[string][]pluginapi.Option, config map[string]any) error {
	fields := map[string]pluginapi.Field{}
	for _, field := range d.Fields {
		fields[field.Key] = field
	}
	for key, value := range config {
		field, exists := fields[key]
		if !exists || field.ReadOnly {
			return fmt.Errorf("插件配置字段不可写：%s", key)
		}
		switch field.Type {
		case "secret":
			if value != nil {
				if v, ok := value.(string); !ok || len(v) > 8192 {
					return fmt.Errorf("密钥格式错误")
				}
			}
		case "number":
			switch value.(type) {
			case float64, int, int64:
			default:
				return fmt.Errorf("数值格式错误")
			}
		case "directory-list":
			b, _ := json.Marshal(value)
			var dirs []string
			if json.Unmarshal(b, &dirs) != nil || len(dirs) > 50 || field.Required && len(dirs) == 0 {
				return fmt.Errorf("目录列表格式错误")
			}
			for _, dir := range dirs {
				if strings.TrimSpace(dir) == "" || len(dir) > 4096 {
					return fmt.Errorf("目录列表格式错误")
				}
			}
		case "boolean":
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("%s需要开关值", field.Label)
			}
		case "account-list":
			encoded, _ := json.Marshal(value)
			var values []string
			if value == nil || json.Unmarshal(encoded, &values) != nil {
				return fmt.Errorf("%s需要账号列表", field.Label)
			}
			if field.Required && len(values) == 0 {
				return fmt.Errorf("请选择%s", field.Label)
			}
			available := map[string]bool{}
			for _, option := range options[key] {
				available[option.Value] = true
			}
			seen := map[string]bool{}
			for _, account := range values {
				if !available[account] || seen[account] {
					return fmt.Errorf("%s包含失效或重复账号", field.Label)
				}
				seen[account] = true
			}
		default:
			text, ok := value.(string)
			if !ok || len(text) > 8192 || (field.Required && text == "") {
				return fmt.Errorf("请检查%s", field.Label)
			}
			if field.Type == "select" {
				found := false
				for _, option := range field.Options {
					if option.Value == text {
						found = true
					}
				}
				if !found {
					return fmt.Errorf("%s选项无效", field.Label)
				}
			}
		}
	}
	for _, field := range d.Fields {
		if !field.ReadOnly {
			if _, exists := config[field.Key]; !exists {
				return fmt.Errorf("缺少插件配置：%s", field.Label)
			}
		}
	}
	return nil
}
