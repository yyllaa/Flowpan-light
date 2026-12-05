# 红果短剧刮削

在「插件中心」导入本插件 ZIP。启用后到「媒体管理 → 媒体库 → 编辑媒体库 → 刮削源」勾选「红果短剧」。短剧库可以只选红果，也可以把红果放在 TMDB 之前。需要支持 `media.scrape-provider: 1` 的新版宿主。

来源面向剧集和合并为单文件的短剧。它使用红果官网公开的两份榜单和真人短剧分类首页，按剧名精确匹配后读取官方详情，返回稳定剧 ID、标题、简介、类型、海报，以及官网公开的评分和演职员。相同片名匹配到多个 ID 会交由人工核对。目录和最近读取的详情缓存于插件私有状态，20 分钟后重新读取。

官网公开目录覆盖有限。可从本地 `hongguo-go` 目录离线导出剧名和红果 ID。

```powershell
python -X utf8 export-nfo-catalog.py /path/to/hongguo-go
```

传入项目目录时，脚本读取 `downloads` 下的 `tvshow.nfo` 和 `movie.nfo`，再合并 `cache`、`cache2` 和 `cache-smoke` 中搜索与推荐缓存的剧名和 ID。也可以直接传入 `downloads` 目录，仅从 NFO 导出。相同剧名和 ID 只保留一条，同名的不同 ID 都保留，由插件判定是否需要人工核对。脚本只输出映射，缓存中的搜索词、链接和其他内容留在原目录。

将输出粘贴到插件设置的「标题／红果 ID 目录」并保存。也可以手动添加 `标题|红果ID`，多条用英文分号分隔。配置映射优先于在线目录，已经保存红果 ID 的条目直接读取对应详情。实际海报由宿主通过域名限制下载。

可在手工配置时补上已核实的首播日期，格式为 `标题|红果ID|YYYY-MM-DD`。`hongguo-go` 在 NFO 的 `premiered` 中保存记录创建日期，导出时省略该字段。官网的 `first_visible_time` 是站内公开上线时间，插件也省略该字段。

官方公开数据缺少完整的每集元数据，此版本面向整部剧的资料和主海报。

源码目录包含本版使用的插件 SDK。进入本目录后，用 Go 1.26 执行 go test ./...，或以 GOOS=wasip1、GOARCH=wasm 构建 plugin.wasm。正式包使用 Flowpan 2026.12.06-hongguo-scrape 执行 plugin pack --release 和 plugin check --release。
