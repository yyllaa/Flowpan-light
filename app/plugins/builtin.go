package plugins

// BuiltinIndex is a catalog mirror for the existing compiled Flowpan plugins.
// Migrated entries share their definitions with the host; legacy entries keep
// their existing routes and configuration during the incremental migration.
func BuiltinIndex() PluginIndex {
	builtin := func(id string, name string, category string, description string, permissions []string, actions []PluginAction) PluginManifest {
		return PluginManifest{
			SchemaVersion: ManifestSchemaVersion,
			ID:            id,
			Version:       "builtin-v1",
			Name:          name,
			Category:      category,
			Description:   description,
			Runtime:       PluginRuntime{Kind: RuntimeKindBuiltin},
			Permissions:   permissions,
			Actions:       actions,
		}
	}
	definitions := map[string]PluginManifest{}
	for _, definition := range BuiltinDefinitions() {
		definitions[definition.ID] = LegacyManifest(definition)
	}
	index := PluginIndex{
		SchemaVersion: ManifestSchemaVersion,
		Name:          "Flowpan built-in plugins",
		Plugins: []PluginManifest{
			builtin("re0", "RE0", "resources", "账号授权、资源查询与解锁、定时签到。", []string{"schedule", "notification.send"}, []PluginAction{{ID: "checkin", Label: "立即签到", Kind: "run"}}),
			builtin("sub115-pool-rules", "115小号池规则", "115", "配置 Emby 用户与 115 小号池的绑定规则。", nil, []PluginAction{{ID: "inspect", Label: "查看绑定", Kind: "probe"}}),
			builtin("115-recycle", "115 回收站清理", "115", "清理 115 回收站，支持多账号和定时执行。", []string{"storage.115.recycle.clean", "schedule", "notification.send"}, []PluginAction{
				{ID: "run", Label: "立即运行", Kind: "run", Danger: true},
			}),
			definitions["115-sign"],
			builtin("login-wallpaper", "登录壁纸", "界面", "轮换 TMDB 与 Bing 登录壁纸，并统一走核心 HTTP 代理。", []string{"http.fetch"}, []PluginAction{
				{ID: "refresh", Label: "立即换图", Kind: "run"},
			}),
			builtin("115-folder-clean", "115 文件夹清理", "115", "只清理配置目录里的文件，保留目录本身。", []string{"storage.115.delete", "notification.send"}, []PluginAction{
				{ID: "run", Label: "立即运行", Kind: "run", Danger: true},
			}),
			definitions["strm-url"],
			builtin("local-orphan", "本地孤儿检测", "媒体", "使用最近一次 STRM 同步索引检测本地孤儿媒体，不访问 115 网盘。", []string{"strm.inspect", "storage.local.delete"}, []PluginAction{
				{ID: "scan", Label: "检测", Kind: "probe"},
				{ID: "delete", Label: "删除所选", Kind: "run", Danger: true},
			}),
		},
	}
	listed := map[string]bool{}
	for _, manifest := range index.Plugins {
		listed[manifest.ID] = true
	}
	for _, definition := range BuiltinDefinitions() {
		if !listed[definition.ID] {
			index.Plugins = append(index.Plugins, LegacyManifest(definition))
		}
	}
	return index
}
