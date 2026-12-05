# 媒体库刮削插件

在插件清单中声明刮削源及支持的媒体类型。以下片段与常规清单字段一起使用。

```json
{
  "requires": {"api_version": "1", "features": {"manifest.requirements": 1, "media.scrape-provider": 1}},
  "definition": {
    "media_scrape": {
      "providers": [{"id": "catalog", "name": "短剧资料", "kinds": ["Series"]}]
    }
  }
}
```

管理员安装并启用插件后，可在「媒体管理 → 媒体库 → 编辑媒体库」勾选来源。来源键由宿主从插件 ID 和清单中的来源 ID 拼接。可声明 `Movie`、`Series`、`Season`、`Episode`，宿主只发送已声明的类型。

使用 `pluginwasm.Handlers.MediaScrape` 接收独立调用。通过 `pluginwasm.MediaScrapeContext` 读取来源、类型、标题、年份和季集号。已绑定同一来源时，`id` 携带项目的来源 ID，`series_id` 携带父电视剧的来源 ID。调用上下文不包含宿主文件路径、文件内容或网盘账号。

`pluginwasm.MediaScrapeReply` 支持三种结果。

- `matched` 携带 `metadata`，至少包含稳定的 `id` 和 `title`。也可返回简介、原始标题、发行日期、年份、时长、评分、别名、类型和演职员。发行日期使用 YYYY-MM-DD，评分使用 0 到 10。
- `not_found` 表示当前来源已确认查无匹配，按媒体库配置尝试下一源。
- `ambiguous` 表示现有输入不能唯一匹配，由媒体库记录为待核对。

查询错误返回错误，由宿主按重试机制处理。自动刮削的入库、显示和图片验证由宿主执行，沿用手动资料和封面的优先级。图片可返回清单 `http_hosts` 中声明的 HTTPS 地址，或返回内联图片字节。同一张图仅接受一种形式。内联图片每张最大 384 KiB，合计 512 KiB。远程图片最大 16 MiB，宿主复用插件的 `http.fetch` 权限、代理规则及重定向范围检查。剧集缩略图可通过 `poster` 或 `poster_url` 返回。

刮削调用可使用已声明并开启的 HTTP GET、运行时密钥、私有 KV 和日志工具。插件自行决定缓存策略，宿主按实际出站 HTTP 请求计数。文件管理、账号、整理及其他插件能力均须通过各自独立接口。

开发包可使用包含 `media.scrape-provider` 的本地宿主测试。固定发布基线随宿主镜像验收更新。
