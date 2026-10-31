package plugins

import "flowpan/app/pluginapi"

// BuiltinDefinitions is the common contract for migrated built-ins. Legacy
// catalog entries are projected from these definitions without changing IDs.
func BuiltinDefinitions() []pluginapi.Definition {
	return []pluginapi.Definition{
		{
			SchemaVersion: pluginapi.SchemaVersion, APIVersion: pluginapi.APIVersion,
			ID: "115-sign", Version: "1.0.0", Name: "115 签到", Category: "115", Icon: "calendar",
			Description: "按配置账号执行签到，完成后推送积分和累计天数。",
			Runtime:     "builtin", ConfigVersion: 1, ToggleField: "enabled",
			Permissions: []string{"storage.115.sign", "schedule", "notification.send"},
			Fields: []pluginapi.Field{
				{Key: "enabled", Label: "启用插件", Type: "boolean"},
				{Key: "accounts", Label: "签到账号", Type: "account-list", Required: true},
				{Key: "scheduled", Label: "定时签到", Type: "boolean"},
				{Key: "cron", Label: "签到时间", Type: "cron", Required: true, Hint: "秒 分 时 日 月 周，例如每天 08:00：0 0 8 * * *", VisibleWhen: &pluginapi.Condition{Field: "scheduled", Equals: true}},
			},
			Actions:      []pluginapi.Action{{ID: "run", Label: "立即运行", Kind: "run", Icon: "play", RequiresEnabled: true}},
			ResultFields: []pluginapi.ResultField{{Key: "success", Label: "成功"}, {Key: "failed", Label: "失败"}},
		},
		{
			SchemaVersion: pluginapi.SchemaVersion, APIVersion: pluginapi.APIVersion,
			ID: "strm-url", Version: "1.0.0", Name: "STRM 地址检查", Category: "媒体", Icon: "link",
			Description: "检测并修复已生成 STRM 文件里的旧播放地址。",
			Runtime:     "builtin", ConfigVersion: 1,
			Permissions: []string{"strm.inspect", "strm.write"},
			Fields: []pluginapi.Field{
				{Key: "internal_base_url", Label: "播放地址", Type: "url", ReadOnly: true, Hint: "在 STRM 配置中调整"},
				{Key: "local_path", Label: "本地目录", Type: "path", ReadOnly: true},
			},
			Actions: []pluginapi.Action{
				{Idempotent: true, Cancellable: true, ID: "inspect", Label: "检测", Kind: "probe", Icon: "search"},
				{ID: "repair", Label: "修复", Kind: "run", Icon: "repair", Danger: true, Confirmation: "将检测到的 Flowpan STRM 播放地址替换为当前配置的地址。确认修复？", RequiresResult: &pluginapi.ResultCondition{Field: "remaining", GreaterThan: 0}},
			},
			ResultFields: []pluginapi.ResultField{{Key: "scanned", Label: "已扫"}, {Key: "remaining", Label: "待修复"}, {Key: "updated", Label: "已修复"}, {Key: "missing", Label: "缺失"}, {Key: "failed", Label: "失败"}},
		},
	}
}

// LegacyManifest preserves the v1 source/catalog format. The v2 UI contract is
// delivered separately, so existing sources and installed manifests still read.
func LegacyManifest(d pluginapi.Definition) PluginManifest {
	m := PluginManifest{
		SchemaVersion: ManifestSchemaVersion, ID: d.ID, Version: "builtin-v1",
		Name: d.Name, Category: d.Category, Description: d.Description,
		Runtime: PluginRuntime{Kind: RuntimeKindBuiltin}, Permissions: d.Permissions,
	}
	for _, action := range d.Actions {
		m.Actions = append(m.Actions, PluginAction{ID: action.ID, Label: action.Label, Kind: action.Kind, Danger: action.Danger})
	}
	return m
}
