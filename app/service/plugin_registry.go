package service

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"flowpan/app/core"
	plugincontracts "flowpan/app/plugins"
)

const pluginRegistryVersion = "2026.07.29.plugin-framework.7"
const pluginRegistryContractID = "flowpan-builtin-plugin-v1"

type PluginRegistry struct {
	Version     string                 `json:"version"`
	GeneratedAt string                 `json:"generated_at"`
	Contract    PluginRegistryContract `json:"contract"`
	Summary     PluginRegistrySummary  `json:"summary"`
	Plugins     []PluginDescriptor     `json:"plugins"`
}

type PluginRegistryContract struct {
	ID            string              `json:"id"`
	Capabilities  []string            `json:"capabilities"`
	Hooks         []PluginCatalogItem `json:"hooks"`
	ActionKinds   []PluginCatalogItem `json:"action_kinds"`
	StatusStates  []PluginCatalogItem `json:"status_states"`
	EventTriggers []PluginCatalogItem `json:"event_triggers"`
	EventLevels   []PluginCatalogItem `json:"event_levels"`
}

type PluginCatalogItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type PluginRegistrySummary struct {
	Total      int `json:"total"`
	Enabled    int `json:"enabled"`
	Scheduled  int `json:"scheduled"`
	NeedConfig int `json:"need_config"`
	Actions    int `json:"actions"`
}

type PluginDescriptor struct {
	ID             string               `json:"id"`
	Order          int                  `json:"order,omitempty"`
	Name           string               `json:"name"`
	Category       string               `json:"category"`
	Description    string               `json:"description"`
	Enabled        bool                 `json:"enabled"`
	Configured     bool                 `json:"configured"`
	ConfigEndpoint string               `json:"config_endpoint,omitempty"`
	ConfigUIAction string               `json:"config_ui_action,omitempty"`
	Hooks          []string             `json:"hooks,omitempty"`
	Status         PluginRuntimeStatus  `json:"status"`
	Schedule       *PluginScheduleState `json:"schedule,omitempty"`
	Runtime        PluginRuntimeMeta    `json:"runtime"`
	Actions        []PluginAction       `json:"actions,omitempty"`
	Events         []PluginEvent        `json:"events,omitempty"`
	ConfigSchema   []PluginConfigField  `json:"config_schema,omitempty"`
	Metrics        []PluginMetric       `json:"metrics,omitempty"`
}

type PluginRuntimeStatus struct {
	State  string `json:"state"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
}

type PluginScheduleState struct {
	Enabled bool     `json:"enabled"`
	Cron    string   `json:"cron,omitempty"`
	Label   string   `json:"label,omitempty"`
	Targets []string `json:"targets,omitempty"`
}

type PluginRuntimeMeta struct {
	Version          string          `json:"version"`
	DataDir          string          `json:"data_dir"`
	ConfigVersion    int             `json:"config_version"`
	MigrationVersion int             `json:"migration_version"`
	Lifecycle        []string        `json:"lifecycle"`
	Services         []PluginService `json:"services,omitempty"`
}

type PluginService struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Enabled  bool   `json:"enabled"`
	Schedule string `json:"schedule,omitempty"`
}

type PluginAction struct {
	ID               string `json:"id"`
	Label            string `json:"label"`
	Kind             string `json:"kind,omitempty"`
	Method           string `json:"method,omitempty"`
	Endpoint         string `json:"endpoint,omitempty"`
	UIAction         string `json:"ui_action,omitempty"`
	BusyKey          string `json:"busy_key,omitempty"`
	RequiresEnabled  bool   `json:"requires_enabled,omitempty"`
	RegistryRunnable bool   `json:"registry_runnable,omitempty"`
	Danger           bool   `json:"danger,omitempty"`
}

type PluginMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type PluginEvent struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Trigger string `json:"trigger,omitempty"`
	Level   string `json:"level,omitempty"`
}

type PluginConfigField struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Required bool     `json:"required,omitempty"`
	Options  []string `json:"options,omitempty"`
}

type PluginRegistryHealth struct {
	Version     string                      `json:"version"`
	GeneratedAt string                      `json:"generated_at"`
	OK          bool                        `json:"ok"`
	Summary     PluginRegistryHealthSummary `json:"summary"`
	Checks      []PluginRegistryCheck       `json:"checks"`
}

type PluginRegistryHealthSummary struct {
	Total    int `json:"total"`
	Passed   int `json:"passed"`
	Warnings int `json:"warnings"`
	Failed   int `json:"failed"`
}

type PluginRegistryCheck struct {
	PluginID string `json:"plugin_id,omitempty"`
	Scope    string `json:"scope"`
	State    string `json:"state"`
	Message  string `json:"message"`
}

func (f *Flowpan) PluginRegistry() PluginRegistry {
	cfg := f.Config()
	schedule := f.GetPluginScheduleConfig()
	folderCleanItems := schedule.FolderClean
	recycleAccountsReady := f.plugin115AccountsReady(schedule.Recycle.Accounts)
	signAccountsReady := f.plugin115AccountsReady(schedule.Sign.Accounts)
	re0 := f.RE0Config()

	plugins := []PluginDescriptor{
		{
			ID: "re0", Name: "RE0", Category: "resources", Description: "账号授权、资源查询与解锁、定时签到。",
			Order: 90, Enabled: re0.Enabled, Configured: re0.Authorized,
			ConfigEndpoint: "/api/plugins/re0/config",
			Hooks:          []string{"schedule", "notification"},
			Status:         pluginStatus(re0.Enabled, re0.Authorized, "账号已授权", "请先授权 RE0 账号"),
			Schedule:       &PluginScheduleState{Enabled: re0.Scheduled, Cron: re0.Cron, Label: "定时签到"},
			Actions:        []PluginAction{{ID: "checkin", Label: "立即签到", Kind: "run", Method: "POST", Endpoint: "/api/plugins/re0/checkin", RequiresEnabled: true}},
			Events:         []PluginEvent{{ID: "scheduled.done", Label: "签到完成", Trigger: "schedule", Level: "info"}, {ID: "scheduled.failed", Label: "签到失败", Trigger: "schedule", Level: "error"}},
		},
		{
			ID:             "115-recycle",
			Order:          10,
			Name:           "115 回收站清理",
			Category:       "115",
			Description:    "清理 115 回收站，支持多账号和定时执行。",
			Enabled:        cfg.Plugin115RecycleEnabled,
			Configured:     recycleAccountsReady,
			ConfigEndpoint: "/api/plugins/115/schedule",
			ConfigUIAction: "open115RecycleConfig",
			Hooks:          []string{"schedule", "notification"},
			Status:         pluginStatus(cfg.Plugin115RecycleEnabled, recycleAccountsReady, "账号规则已配置", "请先登录所选账号或调整账号规则"),
			Schedule: &PluginScheduleState{
				Enabled: schedule.Recycle.Enabled,
				Cron:    schedule.Recycle.Cron,
				Label:   "定时清理",
				Targets: schedule.Recycle.Accounts,
			},
			Actions: []PluginAction{
				{ID: "configure", Label: "配置规则", Kind: "config", UIAction: "open115RecycleConfig"},
				{ID: "run", Label: "立即运行", Kind: "run", Method: "POST", Endpoint: "/api/plugins/115/recycle/clean", UIAction: "clean115Recycle", BusyKey: "115Recycle", RequiresEnabled: true, Danger: true},
			},
			Events: []PluginEvent{
				{ID: "clean.done", Label: "清理完成", Trigger: "manual", Level: "info"},
				{ID: "clean.failed", Label: "清理失败", Trigger: "manual", Level: "error"},
				{ID: "scheduled.done", Label: "定时清理完成", Trigger: "schedule", Level: "info"},
				{ID: "scheduled.failed", Label: "定时清理失败", Trigger: "schedule", Level: "error"},
			},
			Metrics: []PluginMetric{
				{Label: "账号", Value: pluginCountLabel(len(schedule.Recycle.Accounts))},
				{Label: "保留天数", Value: intLabel(schedule.Recycle.Days)},
			},
		},
		{
			ID:             "115-sign",
			Order:          20,
			Name:           "115 签到",
			Category:       "115",
			Description:    "按配置账号执行签到，完成后推送积分和累计天数。",
			Enabled:        cfg.Plugin115SignEnabled,
			Configured:     signAccountsReady,
			ConfigEndpoint: "/api/plugins/115/schedule",
			ConfigUIAction: "open115SignConfig",
			Hooks:          []string{"schedule", "notification"},
			Status:         pluginStatus(cfg.Plugin115SignEnabled, signAccountsReady, "签到账号已配置", "请先登录所选账号或调整账号规则"),
			Schedule: &PluginScheduleState{
				Enabled: schedule.Sign.Enabled,
				Cron:    schedule.Sign.Cron,
				Label:   "定时签到",
				Targets: schedule.Sign.Accounts,
			},
			Actions: []PluginAction{
				{ID: "configure", Label: "配置", Kind: "config", UIAction: "open115SignConfig"},
				{ID: "run", Label: "立即运行", Kind: "run", Method: "POST", Endpoint: "/api/plugins/115/sign", UIAction: "sign115ConfiguredAccounts", BusyKey: "115Sign", RequiresEnabled: true},
			},
			Events: []PluginEvent{
				{ID: "sign.done", Label: "签到完成", Trigger: "manual", Level: "info"},
				{ID: "sign.failed", Label: "签到失败", Trigger: "manual", Level: "error"},
				{ID: "scheduled.done", Label: "定时签到完成", Trigger: "schedule", Level: "info"},
				{ID: "scheduled.failed", Label: "定时签到失败", Trigger: "schedule", Level: "error"},
			},
			Metrics: []PluginMetric{{Label: "账号", Value: pluginCountLabel(len(schedule.Sign.Accounts))}},
		},
		{
			ID:             "login-wallpaper",
			Order:          30,
			Name:           "登录壁纸",
			Category:       "界面",
			Description:    "轮换 TMDB 与 Bing 登录壁纸，并统一走核心 HTTP 代理。",
			Enabled:        cfg.PluginWallpaperEnabled,
			Configured:     true,
			ConfigEndpoint: "/api/plugins/115/schedule",
			ConfigUIAction: "openWallpaperConfig",
			Hooks:          []string{"ui"},
			Status:         pluginStatus(cfg.PluginWallpaperEnabled, true, "壁纸轮换可用", ""),
			Actions: []PluginAction{
				{ID: "configure", Label: "配置轮换", Kind: "config", UIAction: "openWallpaperConfig"},
				{ID: "refresh", Label: "立即换图", Kind: "run", UIAction: "refreshAuthBackground", RequiresEnabled: true},
			},
			Events: []PluginEvent{
				{ID: "refresh.done", Label: "换图完成", Trigger: "ui", Level: "info"},
			},
			Metrics: []PluginMetric{
				{Label: "来源", Value: normalizePluginWallpaperSource(cfg.PluginWallpaperSource)},
				{Label: "间隔", Value: intLabel(normalizePluginWallpaperInterval(cfg.PluginWallpaperIntervalSeconds)) + " 秒"},
			},
		},
		{
			ID:             "115-folder-clean",
			Order:          40,
			Name:           "115 文件夹清理",
			Category:       "115",
			Description:    "只清理配置目录里的文件，保留目录本身。",
			Enabled:        cfg.Plugin115FolderCleanEnabled,
			Configured:     len(folderCleanItems) > 0,
			ConfigEndpoint: "/api/plugins/115/schedule",
			ConfigUIAction: "open115FolderCleanConfig",
			Hooks:          []string{"manual", "notification"},
			Status:         pluginStatus(cfg.Plugin115FolderCleanEnabled, len(folderCleanItems) > 0, "清理目录已配置", "请先添加需要清理的目录"),
			Actions: []PluginAction{
				{ID: "configure", Label: "配置目录", Kind: "config", UIAction: "open115FolderCleanConfig"},
				{ID: "run", Label: "立即运行", Kind: "run", Method: "POST", Endpoint: "/api/plugins/115/folder-clean", UIAction: "clean115Folders", BusyKey: "folderClean", RequiresEnabled: true, Danger: true},
			},
			Events: []PluginEvent{
				{ID: "clean.done", Label: "目录清理完成", Trigger: "manual", Level: "info"},
				{ID: "clean.failed", Label: "目录清理失败", Trigger: "manual", Level: "error"},
			},
			Metrics: []PluginMetric{{Label: "目录", Value: pluginCountLabel(len(folderCleanItems))}},
		},
		{
			ID:          "strm-url",
			Order:       70,
			Name:        "STRM 地址检查",
			Category:    "媒体",
			Description: "检测并修复已生成 STRM 文件里的旧播放地址。",
			Enabled:     true,
			Configured:  true,
			Hooks:       []string{"manual"},
			Status:      PluginRuntimeStatus{State: "ready", Label: "可用", Detail: "可随时检测 STRM 地址"},
			Actions: []PluginAction{
				{ID: "inspect", Label: "检测", Kind: "probe", Method: "GET", Endpoint: "/api/plugins/strm-url", UIAction: "inspectPluginStrmURLs", BusyKey: "strmURLCheck", RegistryRunnable: true},
				{ID: "repair", Label: "修复", Kind: "run", Method: "POST", Endpoint: "/api/plugins/strm-url", UIAction: "inspectPluginStrmURLs", BusyKey: "strmURLRepair", Danger: true},
			},
			Events: []PluginEvent{
				{ID: "inspect.done", Label: "检测完成", Trigger: "manual", Level: "info"},
				{ID: "repair.done", Label: "修复完成", Trigger: "manual", Level: "info"},
				{ID: "repair.failed", Label: "修复失败", Trigger: "manual", Level: "error"},
			},
		},
		{
			ID:          "local-orphan",
			Order:       80,
			Name:        "本地孤儿检测",
			Category:    "媒体",
			Description: "使用最近一次 STRM 同步索引检测本地孤儿媒体，不访问 115 网盘。",
			Enabled:     true,
			Configured:  strings.TrimSpace(cfg.StrmLocalPath) != "" && strings.TrimSpace(cfg.StrmPanPath) != "",
			Hooks:       []string{"manual"},
			Status:      pluginStatus(true, strings.TrimSpace(cfg.StrmLocalPath) != "" && strings.TrimSpace(cfg.StrmPanPath) != "", "STRM 目录已配置", "请先配置 STRM 本地目录和网盘目录"),
			Actions: []PluginAction{
				{ID: "scan", Label: "检测", Kind: "probe", Method: "POST", Endpoint: "/api/plugins/orphan/scan", UIAction: "scanPluginOrphans", BusyKey: "orphanScan"},
				{ID: "delete", Label: "删除所选", Kind: "run", Method: "POST", Endpoint: "/api/plugins/orphan/delete", UIAction: "deletePluginOrphans", BusyKey: "orphanDelete", Danger: true},
			},
			Events: []PluginEvent{
				{ID: "scan.done", Label: "检测完成", Trigger: "manual", Level: "info"},
				{ID: "delete.done", Label: "删除完成", Trigger: "manual", Level: "info"},
				{ID: "delete.failed", Label: "删除失败", Trigger: "manual", Level: "error"},
			},
		},
	}

	applyPluginConfigSchemas(plugins)
	f.applyPluginRuntimeMetadata(plugins)
	return PluginRegistry{
		Version:     pluginRegistryVersion,
		GeneratedAt: time.Now().Format(time.RFC3339),
		Contract:    pluginRegistryContract(),
		Summary:     summarizePlugins(plugins),
		Plugins:     plugins,
	}
}

func (f *Flowpan) applyPluginRuntimeMetadata(plugins []PluginDescriptor) {
	for index := range plugins {
		plugin := &plugins[index]
		plugin.Runtime = PluginRuntimeMeta{
			Version:          pluginRegistryVersion,
			DataDir:          filepath.ToSlash(filepath.Join(f.paths.ConfigDir, "plugins", plugin.ID)),
			ConfigVersion:    1,
			MigrationVersion: 1,
			Lifecycle:        []string{"load", "configure", "start", "run", "stop"},
			Services:         pluginRuntimeServices(*plugin),
		}
	}
}

func pluginRuntimeServices(plugin PluginDescriptor) []PluginService {
	services := make([]PluginService, 0, 1)
	if plugin.Schedule != nil {
		services = append(services, PluginService{
			ID:       "schedule",
			Label:    firstNonEmpty(plugin.Schedule.Label, "schedule"),
			Kind:     "schedule",
			Enabled:  plugin.Schedule.Enabled,
			Schedule: plugin.Schedule.Cron,
		})
	}
	for _, hook := range plugin.Hooks {
		switch hook {
		case "interaction":
			services = append(services, PluginService{ID: "interaction", Label: "interaction", Kind: "interaction", Enabled: plugin.Enabled})
		}
	}
	return services
}

func applyPluginConfigSchemas(plugins []PluginDescriptor) {
	for index := range plugins {
		switch plugins[index].ID {
		case "re0":
			plugins[index].ConfigSchema = []PluginConfigField{
				{Key: "enabled", Label: "启用", Type: "boolean"},
				{Key: "scheduled", Label: "定时签到", Type: "boolean"},
				{Key: "cron", Label: "签到时间", Type: "cron"},
				{Key: "method", Label: "签到模式", Type: "select", Options: []string{"daily", "bet"}},
			}
		case "115-recycle":
			plugins[index].ConfigSchema = []PluginConfigField{
				{Key: "enabled", Label: "enabled", Type: "boolean"},
				{Key: "accounts", Label: "accounts", Type: "account-list", Required: true},
				{Key: "days", Label: "keep days", Type: "number"},
				{Key: "cron", Label: "cron", Type: "cron"},
			}
		case "115-sign", "strm-url":
			for _, definition := range plugincontracts.BuiltinDefinitions() {
				if definition.ID != plugins[index].ID {
					continue
				}
				plugins[index].Name = definition.Name
				plugins[index].Description = definition.Description
				for _, field := range definition.Fields {
					plugins[index].ConfigSchema = append(plugins[index].ConfigSchema, PluginConfigField{Key: field.Key, Label: field.Label, Type: field.Type, Required: field.Required})
				}
			}
		case "login-wallpaper":
			plugins[index].ConfigSchema = []PluginConfigField{
				{Key: "enabled", Label: "enabled", Type: "boolean"},
				{Key: "source", Label: "source", Type: "select", Options: []string{"rotate", "tmdb", "bing"}},
				{Key: "interval_seconds", Label: "interval seconds", Type: "number"},
			}
		case "115-folder-clean":
			plugins[index].ConfigSchema = []PluginConfigField{
				{Key: "enabled", Label: "enabled", Type: "boolean"},
				{Key: "folders", Label: "folders", Type: "folder-list", Required: true},
			}
		case "local-orphan":
			plugins[index].ConfigSchema = []PluginConfigField{
				{Key: "local_path", Label: "local path", Type: "path", Required: true},
				{Key: "cloud_index", Label: "cloud index", Type: "text", Required: true},
			}
		}
	}
}

func (f *Flowpan) PluginRegistryHealth() PluginRegistryHealth {
	return ValidatePluginRegistry(f.PluginRegistry())
}

func ValidatePluginRegistry(registry PluginRegistry) PluginRegistryHealth {
	health := PluginRegistryHealth{
		Version:     registry.Version,
		GeneratedAt: time.Now().Format(time.RFC3339),
		OK:          true,
	}
	add := func(pluginID string, scope string, state string, message string) {
		health.Checks = append(health.Checks, PluginRegistryCheck{
			PluginID: pluginID,
			Scope:    scope,
			State:    state,
			Message:  message,
		})
		health.Summary.Total++
		switch state {
		case "pass":
			health.Summary.Passed++
		case "warning":
			health.Summary.Warnings++
		default:
			health.Summary.Failed++
			health.OK = false
		}
	}

	if strings.TrimSpace(registry.Version) == "" {
		add("", "registry", "fail", "registry version is empty")
	} else {
		add("", "registry", "pass", "registry version is set")
	}
	if _, err := time.Parse(time.RFC3339, registry.GeneratedAt); err != nil {
		add("", "registry", "fail", "generated_at must be RFC3339")
	} else {
		add("", "registry", "pass", "generated_at is valid")
	}
	if registry.Contract.ID != pluginRegistryContractID {
		add("", "contract", "fail", "contract id is not supported")
	} else {
		add("", "contract", "pass", "contract id is supported")
	}

	hookIDs := pluginCatalogIDs(pluginRegistryContract().Hooks)
	actionKindIDs := pluginCatalogIDs(pluginRegistryContract().ActionKinds)
	statusIDs := pluginCatalogIDs(pluginRegistryContract().StatusStates)
	eventTriggerIDs := pluginCatalogIDs(pluginRegistryContract().EventTriggers)
	eventLevelIDs := pluginCatalogIDs(pluginRegistryContract().EventLevels)
	methodIDs := map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true}
	fieldTypes := map[string]bool{
		"account-list": true,
		"boolean":      true,
		"cron":         true,
		"folder-list":  true,
		"number":       true,
		"path":         true,
		"secret":       true,
		"select":       true,
		"text":         true,
		"textarea":     true,
		"url":          true,
	}
	pluginIDs := map[string]bool{}
	pluginOrders := map[int]string{}

	for _, plugin := range registry.Plugins {
		pluginID := strings.TrimSpace(plugin.ID)
		if !validPluginKey(pluginID) {
			add(pluginID, "plugin", "fail", "plugin id must use lowercase letters, digits and dashes")
		} else if pluginIDs[pluginID] {
			add(pluginID, "plugin", "fail", "plugin id is duplicated")
		} else {
			pluginIDs[pluginID] = true
			add(pluginID, "plugin", "pass", "plugin id is unique")
		}
		if strings.TrimSpace(plugin.Name) == "" || strings.TrimSpace(plugin.Category) == "" {
			add(pluginID, "plugin", "fail", "plugin name and category are required")
		} else {
			add(pluginID, "plugin", "pass", "plugin metadata is complete")
		}
		if strings.TrimSpace(plugin.Runtime.Version) == "" ||
			strings.TrimSpace(plugin.Runtime.DataDir) == "" ||
			plugin.Runtime.ConfigVersion <= 0 ||
			plugin.Runtime.MigrationVersion <= 0 ||
			len(plugin.Runtime.Lifecycle) == 0 {
			add(pluginID, "runtime", "fail", "plugin runtime metadata is incomplete")
		} else {
			add(pluginID, "runtime", "pass", "plugin runtime metadata is complete")
		}
		for _, service := range plugin.Runtime.Services {
			scope := "runtime_service:" + strings.TrimSpace(service.ID)
			if !validPluginKey(service.ID) {
				add(pluginID, scope, "fail", "runtime service id must use lowercase letters, digits and dashes")
			} else if strings.TrimSpace(service.Kind) == "" || strings.TrimSpace(service.Label) == "" {
				add(pluginID, scope, "fail", "runtime service kind and label are required")
			} else {
				add(pluginID, scope, "pass", "runtime service metadata is complete")
			}
		}
		if plugin.Order <= 0 {
			add(pluginID, "order", "fail", "plugin order must be positive")
		} else if previous, exists := pluginOrders[plugin.Order]; exists {
			add(pluginID, "order", "fail", "plugin order is duplicated with "+previous)
		} else {
			pluginOrders[plugin.Order] = pluginID
			add(pluginID, "order", "pass", "plugin order is unique")
		}
		state := strings.TrimSpace(plugin.Status.State)
		if !statusIDs[state] {
			add(pluginID, "status", "fail", "runtime status state is not registered")
		} else {
			add(pluginID, "status", "pass", "runtime status state is registered")
		}
		for _, hook := range plugin.Hooks {
			if !hookIDs[strings.TrimSpace(hook)] {
				add(pluginID, "hook", "fail", "plugin hook is not registered: "+hook)
			}
		}
		if len(plugin.Hooks) > 0 {
			add(pluginID, "hook", "pass", "plugin hooks are registered")
		}
		if plugin.Schedule != nil && plugin.Schedule.Enabled && strings.TrimSpace(plugin.Schedule.Cron) == "" {
			add(pluginID, "schedule", "fail", "enabled schedule must define cron")
		} else if plugin.Schedule != nil {
			add(pluginID, "schedule", "pass", "schedule contract is complete")
		}
		if endpoint := strings.TrimSpace(plugin.ConfigEndpoint); endpoint != "" && !strings.HasPrefix(endpoint, "/api/") {
			add(pluginID, "config", "fail", "config endpoint must start with /api/")
		} else if endpoint != "" || strings.TrimSpace(plugin.ConfigUIAction) != "" {
			add(pluginID, "config", "pass", "config entry is complete")
		}

		actionIDs := map[string]bool{}
		for _, action := range plugin.Actions {
			actionID := strings.TrimSpace(action.ID)
			scope := "action:" + actionID
			if !validPluginKey(actionID) {
				add(pluginID, scope, "fail", "action id must use lowercase letters, digits and dashes")
			} else if actionIDs[actionID] {
				add(pluginID, scope, "fail", "action id is duplicated")
			} else {
				actionIDs[actionID] = true
				add(pluginID, scope, "pass", "action id is unique")
			}
			if strings.TrimSpace(action.Label) == "" {
				add(pluginID, scope, "fail", "action label is required")
			}
			if kind := strings.TrimSpace(action.Kind); kind != "" && !actionKindIDs[kind] {
				add(pluginID, scope, "fail", "action kind is not registered")
			}
			if method := strings.TrimSpace(action.Method); method != "" && !methodIDs[strings.ToUpper(method)] {
				add(pluginID, scope, "fail", "action method is not supported")
			}
			if endpoint := strings.TrimSpace(action.Endpoint); endpoint != "" {
				if !strings.HasPrefix(endpoint, "/api/") {
					add(pluginID, scope, "fail", "action endpoint must start with /api/")
				}
				if strings.TrimSpace(action.Method) == "" {
					add(pluginID, scope, "warning", "action endpoint should declare an HTTP method")
				}
			}
			if strings.TrimSpace(action.Endpoint) == "" && strings.TrimSpace(action.UIAction) == "" {
				add(pluginID, scope, "fail", "action must define endpoint or ui_action")
			}
			if action.RegistryRunnable {
				if action.Danger {
					add(pluginID, scope, "fail", "registry runnable actions must not be dangerous")
				}
				if strings.TrimSpace(action.Endpoint) == "" || strings.TrimSpace(action.Method) == "" {
					add(pluginID, scope, "fail", "registry runnable actions must define endpoint and method")
				}
			}
		}
		if len(plugin.Actions) == 0 {
			add(pluginID, "actions", "warning", "plugin has no registered actions")
		}
		eventIDs := map[string]bool{}
		for _, event := range plugin.Events {
			eventID := strings.TrimSpace(event.ID)
			scope := "event:" + eventID
			if !validPluginEventKey(eventID) {
				add(pluginID, scope, "fail", "event id must use lowercase letters, digits, dashes and dots")
			} else if eventIDs[eventID] {
				add(pluginID, scope, "fail", "event id is duplicated")
			} else {
				eventIDs[eventID] = true
				add(pluginID, scope, "pass", "event id is unique")
			}
			if strings.TrimSpace(event.Label) == "" {
				add(pluginID, scope, "fail", "event label is required")
			}
			if trigger := strings.TrimSpace(event.Trigger); trigger != "" && !eventTriggerIDs[trigger] {
				add(pluginID, scope, "fail", "event trigger is not registered")
			}
			if level := strings.TrimSpace(event.Level); level != "" && !eventLevelIDs[level] {
				add(pluginID, scope, "fail", "event level is not registered")
			}
		}
		if len(plugin.Events) == 0 {
			add(pluginID, "events", "warning", "plugin has no registered events")
		}
		fieldKeys := map[string]bool{}
		for _, field := range plugin.ConfigSchema {
			key := strings.TrimSpace(field.Key)
			scope := "config_schema:" + key
			if key == "" {
				add(pluginID, scope, "fail", "config field key is required")
				continue
			}
			if fieldKeys[key] {
				add(pluginID, scope, "fail", "config field key is duplicated")
			} else {
				fieldKeys[key] = true
				add(pluginID, scope, "pass", "config field key is unique")
			}
			if !fieldTypes[strings.TrimSpace(field.Type)] {
				add(pluginID, scope, "fail", "config field type is not registered")
			}
		}
		if len(plugin.ConfigSchema) == 0 && strings.TrimSpace(plugin.ConfigEndpoint) != "" {
			add(pluginID, "config_schema", "warning", "config endpoint has no schema")
		}
	}
	if registry.Summary.Total != len(registry.Plugins) {
		add("", "summary", "fail", "summary total does not match plugin count")
	} else {
		add("", "summary", "pass", "summary total matches plugin count")
	}
	return health
}

func pluginRegistryContract() PluginRegistryContract {
	return PluginRegistryContract{
		ID:           pluginRegistryContractID,
		Capabilities: []string{"metadata", "status", "schedule", "actions", "events", "metrics", "health", "config_schema", "runtime", "data_dir", "migration_state", "task_history", "persistent_tasks", "action_lock", "action_queue"},
		Hooks: []PluginCatalogItem{
			{ID: "manual", Label: "手动"},
			{ID: "schedule", Label: "定时"},
			{ID: "interaction", Label: "交互"},
			{ID: "notification", Label: "通知"},
			{ID: "ui", Label: "界面"},
			{ID: "transfer", Label: "转存"},
		},
		ActionKinds: []PluginCatalogItem{
			{ID: "config", Label: "配置"},
			{ID: "run", Label: "执行"},
			{ID: "probe", Label: "检测"},
			{ID: "login", Label: "登录"},
		},
		StatusStates: []PluginCatalogItem{
			{ID: "ready", Label: "可用"},
			{ID: "disabled", Label: "已停用"},
			{ID: "needs_config", Label: "需配置"},
			{ID: "warning", Label: "警告"},
			{ID: "error", Label: "错误"},
		},
		EventTriggers: []PluginCatalogItem{
			{ID: "manual", Label: "手动"},
			{ID: "schedule", Label: "定时"},
			{ID: "interaction", Label: "交互"},
			{ID: "ui", Label: "界面"},
		},
		EventLevels: []PluginCatalogItem{
			{ID: "info", Label: "信息"},
			{ID: "warning", Label: "警告"},
			{ID: "error", Label: "错误"},
		},
	}
}

func pluginCatalogIDs(items []PluginCatalogItem) map[string]bool {
	result := make(map[string]bool, len(items))
	for _, item := range items {
		result[item.ID] = true
	}
	return result
}

func validPluginKey(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' {
			continue
		}
		if r >= '0' && r <= '9' {
			continue
		}
		if r == '-' {
			continue
		}
		return false
	}
	return true
}

func validPluginEventKey(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' {
			continue
		}
		if r >= '0' && r <= '9' {
			continue
		}
		if r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func pluginStatus(enabled bool, configured bool, readyDetail string, needConfigDetail string) PluginRuntimeStatus {
	if !enabled {
		return PluginRuntimeStatus{State: "disabled", Label: "已停用", Detail: "插件未启用"}
	}
	if !configured {
		if strings.TrimSpace(needConfigDetail) == "" {
			needConfigDetail = "请先完成插件配置"
		}
		return PluginRuntimeStatus{State: "needs_config", Label: "需配置", Detail: needConfigDetail}
	}
	return PluginRuntimeStatus{State: "ready", Label: "可用", Detail: readyDetail}
}

func (f *Flowpan) plugin115AccountsReady(accounts []string) bool {
	if len(accounts) == 0 {
		return false
	}
	cfg := f.Config()
	for _, account := range normalizeRecycleAccounts(accounts) {
		if !f.plugin115AccountReady(account, cfg) {
			return false
		}
	}
	return true
}

func (f *Flowpan) plugin115AccountReady(account string, cfg core.Config) bool {
	account = normalizeRecycleAccount(account)
	if account == recycleAccountMain {
		return main115Configured(cfg)
	}
	if isRecyclePoolAccount(account) {
		poolAccount, ok := f.sub115PoolAccountByID(recyclePoolAccountID(account))
		return ok && poolAccount.Enabled && strings.TrimSpace(poolAccount.CookieString) != ""
	}
	if strings.TrimSpace(cfg.Sub115CookieString) != "" {
		return true
	}
	poolAccount, ok := f.sub115PoolAccountByID(legacySub115PoolAccountID)
	return ok && poolAccount.Enabled && strings.TrimSpace(poolAccount.CookieString) != ""
}

func summarizePlugins(plugins []PluginDescriptor) PluginRegistrySummary {
	summary := PluginRegistrySummary{Total: len(plugins)}
	for _, plugin := range plugins {
		if plugin.Enabled {
			summary.Enabled++
		}
		if plugin.Schedule != nil && plugin.Schedule.Enabled {
			summary.Scheduled++
		}
		if plugin.Status.State == "needs_config" || plugin.Status.State == "warning" {
			summary.NeedConfig++
		}
		summary.Actions += len(plugin.Actions)
	}
	return summary
}

func pluginCountLabel(count int) string {
	if count <= 0 {
		return "0"
	}
	return intLabel(count)
}

func intLabel(value int) string {
	return strconv.Itoa(value)
}

func boolText(value bool) string {
	if value {
		return "是"
	}
	return "否"
}
