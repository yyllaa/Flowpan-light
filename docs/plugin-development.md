# 外部插件开发与接入

外部插件使用 Go/WASI，在 Flowpan 内调用共用宿主工具。安装包包含清单和 WASM；插件页面、配置、后台任务、授权及交互资源入口由项目提供。ABI 保持 v1，旧插件继续运行。

## 独立开发包

从本项目根目录导出一个新目录：

```sh
python tools/plugin-kit.py --out ../my-plugin --id my-plugin --name 我的插件
```

导出目录含标准库依赖的 SDK、合同、示例源码、清单和构建脚本，可移出项目独立使用；不依赖本项目 go.mod 中的云盘或服务端依赖。

准备 Go 1.25 和 Python 3（仓库 CI 使用 3.12）。默认构建流程还需要运行 Linux 容器的 Docker，以及已导入本机的固定验收镜像。开发包中的 `plugins/host-baseline.json` 记录镜像 ID 和平台。参见 [固定宿主发布验收](../sdk/plugins/RELEASE.md#在独立开发包中构建和发布)。

先修改导出目录中的 `plugin/main.go`、`manifest.json` 和 `CHANGELOG.md`，然后运行以下命令。

```sh
cd ../my-plugin
go test ./...
python tools/plugin_release.py check --plugin .
python build.py
```

`build.py` 编译 WASI 并使用固定宿主打包和静态校验，生成候选包 `plugin.zip` 和构建回执 `plugin.zip.build.json`。本地调试可直接导入 ZIP。工作流验收和发布索引的步骤见开发包中的 `RELEASE.md`。

在「辅助插件 → 插件管理 → 插件市场」的「本地插件包」选择 ZIP，点击「导入插件」。支持自动启用的宿主会在首次安装校验和健康检查通过后启用插件。必需的插件能力缺失或提供者待选择时，补齐依赖或在「已安装 → 授权范围」选择提供者，再启用。旧宿主在「已安装」手动启用。更新保留原有启停状态。按插件用途配置账号、目录和工具授权，再运行插件并查看运行记录。

## 账号与目录授权

普通资源／动作插件勾选账号后，自动授权覆盖该账号整个网盘，只对当前插件生效；无需先绑定 STRM、FUSE 或整理目录。用户明确选择目录时保留该范围与保存模式。默认主号、新增主号、小号、号池和同名账号按真实身份分别校验。

网盘提供者插件只使用自身账号与绑定目录，本机目录继续使用已配置的本地范围。任务受提交时与当前授权共同限制，扩大授权不扩大旧任务，撤权会阻止后续访问。插件管理操作不得改写主程序配置、任务或其他插件授权，原生功能继续按自己的配置执行。

开发及验收遵循 [通用接入合同的授权边界](../sdk/plugins/INTEGRATION.md#授权边界) 和 [请求预算与错误处理](../sdk/plugins/INTEGRATION.md#请求预算与错误处理)。导出开发包包含同一合同的 `INTEGRATION.md`，发布前按 [固定宿主发布验收](../sdk/plugins/RELEASE.md) 检查管理接口前后的配置。

## 通用执行入口

```go
func main() {
    pluginwasm.Serve(pluginwasm.Handlers{Run: run})
}

func run(call pluginwasm.Invocation) (pluginapi.Result, error) {
    if err := pluginwasm.ReportProgress(pluginapi.Progress{
        Done: 1, Total: 2, Message: "读取资源",
    }); err != nil { return pluginapi.Result{}, err }
    return pluginapi.Result{Message: "已完成"}, nil
}
```

`Serve` 统一处理 ABI、JSON 输入输出及异常，health/migrate 默认返回 ready，且不会调用 Run。插件需要数据迁移时显式填写 `Migrate`；有额外自检时填写 `Health`。处理函数返回 error 会转换为失败结果。原有 Read/Return/Call 用法继续支持。

运行记录显示每次动作结果，进度进入任务及插件日志。开发者只需报告关键步骤，避免逐文件打印大批日志。执行过程按原后台队列持久保存，插件无需自行维护重试按钮或轮询页面。

## Agent 能力声明与分段执行

需要被 Agent 主动发现和调用的 V2 插件，必须在 `definition.extensions["flowpan.agent"]` 中声明真实能力。尚未迁移的 V1 内置清单使用顶层 `extensions["flowpan.agent"]` 表达同一合同。能力只绑定清单中存在的动作、媒体刮削 provider、资源合同或网盘 provider，不把凭据、Cookie、Token、密码或 API Key 放进扩展数据。

动作能力使用 `entry_tool: "plugin_execute"`，`action_id` 必须对应 `definition.actions[].id`。`read_only` 由动作类型决定，`probe` 才能声明为只读。`requires_confirmation`、`requires_enabled`、`continuable` 和 `cancellable` 必须与动作合同一致。后台动作设置 `supports_task_status: true`，让宿主按返回的 `task_id` 回查进度和最终结果。

多账号动作需要声明 `requires_account_selection: true` 和 `account_field`。账号字段应是本次动作的输入字段，宿主按用户本轮指定的账号校验和冻结请求，不能用保存配置中的全部账号扩大执行范围。签到类动作尤其要支持“只执行大号，小号不执行”这种单次范围。

媒体刮削 provider 使用 `kind: "media_scrape"`、`provider_id` 和 `entry_tool: "plugin_scrape_probe"`。测试刮削时直接调用 provider 的 `media_scrape` 合同，不启用媒体库来源、不修改媒体库配置、不通过媒体搜索间接判断。

资源插件分别声明 `resource_search` 和 `resource_transfer` 能力。搜索能力只读取候选，转存能力绑定真实解锁动作并保留确认要求。网盘插件按真实 `storage.id` 声明 `cloud_storage`、`cloud_file_stats`、`cloud_files`、`cloud_file_action` 等已实现的入口，读写范围由账号和目录授权继续约束。

网盘插件接入智能助手时，`definition.extensions["flowpan.agent"].capabilities` 至少保留一个真实入口，`provider_id` 填写 `definition.storage.id`。支持分享转存时在 `definition.storage.capabilities` 加入 `share`，同时配置 `storage.share_links` 和 `definition.http_hosts`。离线下载由支持 `offline` 的宿主和驱动处理。本仓库配套 SDK 提供分享接口，缺少 `Params.Offline` 的版本请仅声明已实现的分享能力。宿主按启用状态和网盘能力自动生成 `direct_transfer`。清单示例见[网盘插件接入](网盘插件接入.md#最小清单)，处理器与联通示例见[插件分享接管与防护](插件分享接管与防护.md)。独立开发包可直接查阅 `INTEGRATION.md` 的“网盘分享与智能助手”。

每项能力可列出 `stages`，推荐使用 `discover`、`inspect`、`prepare`、`execute`、`monitor`、`verify`、`diagnose`、`repair`、`recheck`、`deliver`。宿主按阶段保存回执，提交成功不等同于业务完成，后台任务必须经过 `monitor` 和 `verify` 才能交付结果。新插件若未声明能力，只能在目录中展示，Agent 不会猜测不存在的执行入口。

## 查询宿主能力

清单两层权限均声明 `host.read` 后，插件可查询当前执行的能力：

```go
host, err := pluginwasm.Capabilities()
if err != nil { return pluginapi.Result{}, err }
for _, tool := range host.Tools {
    if tool.Name == "browser.open" && !tool.Available {
        return pluginapi.Result{Message: "浏览器调用尚未就绪", Failed: true}, nil
    }
}
```

返回 API 版本、合同版本、请求响应上限及调用预算，并按本插件权限、提交时和当前工具开关、动作类型、确认状态和宿主实现给出 available/reason。能力可用表示可以尝试调用；具体账号、目录、凭据、浏览器安装状态仍由相应工具逐次核对。授权变化后重新查询，不持久缓存可用状态。此查询不执行工具，不增加云盘请求。

项目管理员也可运行 `flowpan plugin capabilities`，或在「插件管理 → 宿主能力」查看完整目录；管理目录本身不表示某个插件已获得授权。

## SDK 工具

SDK 为注册的宿主能力提供调用入口，结果类型仍可按业务使用结构体或 map 解码。

| 用途 | SDK |
| --- | --- |
| 能力 | Capabilities |
| 私有数据 | Get、Set、ListState |
| 进度与输出 | ReportProgress、TaskStatus、Log、Notify |
| HTTP 和服务 | Fetch、ServiceCall |
| 浏览器 | OpenBrowser、Browser.Evaluate、Browser.Close |
| 账号及只读文件 | Accounts、ListFiles、StatFile |
| 媒体 | MediaStatus、SearchMedia、ProbeMedia |
| 项目转存 | ParseTransfer、SubmitTransfer、TransferStatus |
| 项目整理 | RunOrganize、OrganizeStatus |
| 独立文件整理 | IdentifyMedia、PreviewOrganize、ApplyOrganize |
| 文件读写与产物 | ReadFile、MutateFiles、PutArtifact、ReadArtifact、ReleaseArtifact |
| AI 与服务文件流 | AIStatus、CompleteAI、ServiceUpload |
| CAS 与外部 STRM | CreateCAS、InspectCAS、CreateSTRM、InspectSTRM |
| 依赖及下载器 | DependencyStatus、EnsureDependency、Downloaders、DownloadStatus、AddDownload、DownloadAction |
| 限时输出分享 | ShareOutput、RevokeShare |

文件 ID 使用字符串。ListFiles 保留 offset/limit/cursor，以宿主返回的分页字段继续读取；不自行对每个文件重新列目录。浏览器、代理和 FFmpeg 复用项目维护入口，插件只声明需要的能力及站点。账号及目录沿用用户授权，提交项目转存和整理仍使用已确认的 run 动作和稳定业务幂等键。

## 网盘插件作为原生来源

提供网盘来源的插件使用 `definition.storage` 和 `pluginwasm.Handlers.Storage`。支持数据索引的宿主会按插件声明的能力，将来源接入账号、文件浏览、数据索引、整理、有声书、FUSE 和自动上传的选择器。 [外部网盘插件接入](网盘插件接入.md)

快速导出模板：

```powershell
python tools/plugin-kit.py --out ../sample-drive --id sample-drive --name 示例网盘 --provider-id sampledrive --storage
```

该模板只带示例协议转发器，不含真实账号、默认插件源或供应商实现；替换导出目录 `plugin/main.go` 的协议后，先运行 SDK 测试，再用宿主的本地假服务做多账号和生命周期验证。

## 可识别错误

ABI 保留原有 `error` 文字，并附加 `error_code`。SDK 返回 `*pluginapi.HostError`，支持 errors.As，或通过 `pluginwasm.ErrorCode(err)` 判断。旧宿主只返回文字时使用 host_error。

| error_code | 含义及处理 |
| --- | --- |
| unknown_tool | 方法未注册，检查拼写及宿主版本 |
| permission_denied | 未声明权限，检查清单 |
| tool_disabled | 提交时或当前工具停用，调整授权后重新提交 |
| confirmation_required | 项目写入需要用户确认 |
| read_only | probe 动作调用了业务写入 |
| lifecycle | health/migrate 使用了业务工具 |
| unavailable | 当前宿主未挂接工具实现 |
| invalid_request / invalid_arguments | 调用 JSON 或参数格式错误 |
| call_limit / request_limit / response_limit | 调用预算、请求大小或响应大小超过上限 |
| cancelled / timeout | 调用被取消或已超时 |
| host_error | 工具返回的其他业务错误，保留原文字 |

这些错误不自动重放写入。转存和整理结果未知时，通过原幂等键查询回执；调整权限或配置后由用户决定重新提交。

## 本地打包及校验

通常在开发包目录运行 `python build.py`。直接使用 `flowpan plugin pack` 时，先在导出的工程中编译清单 `runtime.module` 指定的 WASM。默认路径是 `bin/plugin.wasm`。下面以 Bash 和可用的 `flowpan` 命令为例，从仓库根目录开始执行。

```bash
cd ../my-plugin
mkdir -p bin
GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 go build -trimpath -o bin/plugin.wasm ./plugin
flowpan plugin pack --release --dir . --out ../my-plugin-1.0.0.zip
flowpan plugin check --release ../my-plugin-1.0.0.zip
```

`pack` 收集 `manifest.json`、已经编译的 WASM 和声明了 `definition.pages` 时的 `ui/` 静态资源。`pack` 与 `check` 复用安装器的校验和 WASM 模块编译检查，输出包含插件 ID、版本、SHA-256 和 `executed: false` 的 JSON。实际导入时，宿主运行健康检查，并在更新失败时回退。

## 资源类插件与交互

通用机器人交互使用可选 `definition.interaction`，提供命令、当前会话回复、多轮输入、按钮和附件。SDK 与模板支持 `tools/plugin-kit.py --interaction`；完整合同见 [插件交互](plugin-interaction.md)。下述资源搜索桥接继续保留。

在 `definition.resources` 指定不同的 `search_action` 和 `unlock_action`。搜索使用只读 `probe`，加密 POST 查询也可使用 `idempotent: true` 的非危险 `run`。按 `media_type` 和 `tmdb_id` 搜索，返回 `data.resources`（`[]pluginapi.Resource`）。解锁输入 `resource_id`，将 `data.links` 和可选的分享提取码 `data.password` 交给项目转存入口。

启用后，MoviePilot 的 Flowpan 资源搜索工具通过 `resources/search` 自动发现插件。`list_providers=true` 读取目录，`all_providers=true` 搜索全部，`providers` 数组限定来源 ID。目录使用插件 ID、显示名和 `kind` 或 `kinds` 声明。资源账号、真实链接和访问码由 Flowpan 管理。

缓存资源列表的插件应在搜索动作的 `input_fields` 声明布尔字段 `refresh`。助手和外部 API 提交选片时会传入 `refresh=true`，插件应直接向来源核对当前报价和解锁状态，查询失败时返回错误。解锁动作仅在能复用成功回执、阻止重复扣费并保留未知结果时声明 `idempotent: true`。

启用的资源插件自动加入项目现有资源工作区和交互搜索，沿用片名候选、序号选择、来源隔离和转存整理交接；无需增加项目专属插件分支。各插件站点登录、签名和解锁实现仍放在插件内。完整参数及权限见 [宿主工具](plugin-host-tools.md)。

### 混合来源与网盘匹配

Go/WASI 和 Python 使用相同的字段。搜索插件说明能返回哪些资源，网盘驱动在 `storage.transfer_kinds` 声明能接收哪些链接。搜索返回所有可见版本，保留当前暂无接收账号的候选。由宿主在选择后核对账号和目录。

纯分享来源省略 `kind` 和 `kinds`。单一离线来源填写 `kind`。混合来源省略 `kind`，用 `kinds` 列出各离线协议，每种协议同时在顶层 `requires.features` 声明对应的 `resources.<协议>` 版本 1。例如同时返回网盘分享、磁力和 ED2K 的插件可合入以下字段。

```json
{
  "requires": {"features": {"resources.bt": 1, "resources.ed2k": 1}},
  "definition": {
    "resources": {"kinds": ["bt", "ed2k"], "search_action": "search", "unlock_action": "unlock"}
  }
}
```

| 上游资源 | 搜索结果 `pan_type` | 解锁后的 `data.links` |
|---|---|---|
| 网盘分享 | `115`、`139` 或实际网盘提供者 ID | 归属该网盘的分享链接，允许另传提取码 |
| 磁力 | `bt` | 含有效 BTIH 的磁力链接 |
| 电驴 | `ed2k` | ED2K 文件链接 |
| 迅雷 | `thunder` | 迅雷链接 |
| 直链 | `url` | HTTP、HTTPS 或 FTP 文件地址 |
| 解锁前协议未知 | `offline` | 实际离线链接，宿主按每条链接再次核对支持情况 |

`resource_kind=cloud` 表示网盘资源分类。分享候选的 `pan_type` 填目标网盘注册时的小写提供者 ID，网盘在转存能力里声明 `share`。宿主将旧数据中的 `guangYa`、`woPan` 等归一为小写，保留账号 ID 和资源 ID 的大小写。选片和实际取链后都核对分享归属，115 的分享只能由对应的 115 账号接收。

每条候选用非负整数 `points` 表示标价，免费资源显式填 `0`。已知解锁状态时返回布尔值 `is_unlocked`，未知时省略，兼容旧字段 `owned`。需要确认的解锁动作必须提供有效报价或已解锁凭据。助手跳过无效报价行，保留其他有效候选。已解锁项及旧版只读免费解析可省略报价。改变报价解析时升级搜索和筛选缓存键，保留原解锁记录。

助手回执中 `list_points` 是标价，`points` 是本次报价，已拥有的资源为 0。MP 提交付费选片需授权 `resource_points` 并提供单次上限 `max_points`。宿主在解锁前复核来源账号、资源和报价，实际扣费以来源的扣款回执为准。

解锁时，已明确失效的分享返回 `{"failed":true,"data":{"code":"share_expired"}}`，可附 `data.http_status`。鉴权、限流、网络故障应保留各自的失败原因。扣费结果未知时保留防重记录，等待核实。

优先读取来源提供的协议字段，例如 `share_kind=offline` 时继续读取 `offline_type`，将 `magnet` 映射为 `bt`。仅在来源确实缺少子类型时使用 `offline`。旧版“离线”按待核实处理。每个版本的 `id` 在该来源内唯一且稳定。搜索只返回元数据和引用，实际链接保留在解锁动作内。下例中的三条记录属于同一作品。

```json
{"data":{"resources":[
  {"id":"v1","title":"示例短片 1080p","pan_type":"115","points":0},
  {"id":"v2","title":"示例短片 2160p","pan_type":"ed2k","points":2},
  {"id":"v3","title":"示例短片 720p","pan_type":"bt","points":0}
]}}
```

分享或混合来源使用带确认的 `run` 解锁。单一离线来源的免费解析可用只读 `probe`。返回真实的 `points` 和 `owned`，扣费操作使用带确认的 `run`。每次解锁返回 1 至 100 条链接，每个数组元素一条，离线链接省略提取码。分享链接所属网盘、实际协议及整组链接必须与选定目标一致。协议映射改动后升级搜索和筛选缓存键，保留原解锁幂等记录。

验收时用同一作品覆盖混合类型和多条分集，核对默认检索、指定协议、无可用账号、多个候选账号、已保存偏好、指定网盘不支持、解锁前后协议不符和重复提交。另用 MP 验证列出来源、只检索本插件、未授权积分、报价变化、失效分享和相同选片重复提交。列出来源时搜索次数应为零，搜索阶段的解锁次数应为零。多个网盘可用时，验证一次选定的目标能覆盖整组链接。

用户限定 ED2K 等具体协议时，旧来源的 `offline` 候选仍可展示。解锁后逐条匹配所选协议，任一条不符就停止整项提交。用户指定目标账号优先，其次使用仍然有效的偏好。若已解锁且目标不再可用，智能助手可在原会话用新返回的 `selection_id` 更换目标，按 0 积分续接。主仓使用 `npm run check:plugin-contract` 验证混合来源、网盘选择和重复解锁保护。

## 运行记录布局

内置插件、专用配置页和外部插件统一使用宿主的 `plugin-jobs` 组件。桌面记录按状态与任务名、时间与耗时、重试或取消、详情、删除固定列对齐；没有对应操作时保留槽位，不把其他操作挤到不同列。手机端将内容与时间操作分层，按钮保留可见文字。

声明式插件自动采用此布局，不需要在插件包内提供运行记录页面。宿主专用配置页接入时使用：

```html
<plugin-jobs v-if="tab==='records'"
  :plugin-id="definition.id" :request-json="requestJson" />
```

不要另写插件专用的记录列表或重放定时任务来填充页面；历史、计划来源和刷新由宿主队列提供。

## 定时任务注册

定时任务由宿主统一调度并写入持久化队列。插件不需要启动计时器，也不依赖第一个动作；同一个插件最多注册 16 条任务，任务可以绑定不同的动作、规则和开关。清单保存到安装数据库后生效，启用、停用、更新和卸载沿用插件生命周期。

在清单顶层和 `definition.permissions` 同时声明 `schedule`，在 `definition` 中加入：

```json
{
  "fields": [
    {"key": "daily_enabled", "label": "每日签到", "type": "boolean"},
    {"key": "daily_cron", "label": "签到时间", "type": "cron", "required": true,
     "visible_when": {"field": "daily_enabled", "equals": true}}
  ],
  "actions": [
    {"id": "status", "label": "检查连接", "kind": "probe"},
    {"id": "checkin", "label": "立即签到", "kind": "run", "requires_enabled": true}
  ],
  "schedules": [
    {"id": "daily", "label": "每日签到", "action": "checkin",
     "cron_field": "daily_cron", "enabled_field": "daily_enabled", "catch_up": true}
  ]
}
```

插件启用、所需配置完成、任务开关开启且 cron 有效时才执行。规则为六段 `秒 分 时 日 月 周`，秒固定为 0；例如 `0 0 8 * * *` 是每天 08:00，使用项目时区 Asia/Shanghai。支持列表、范围与步长，星期日可用 0 或 7；日期和星期同时限制时必须同时满足。保存配置前校验规则，错误规则不写入。任务 ID 在版本更新间应保持稳定。

`definition.schedules` 是注册入口；添加任务无需修改宿主调度器。开发包可用 `python tools/plugin-kit.py --out ../my-plugin --id my-plugin --schedule` 自动加入可选的每日任务字段和注册。首次安装保持任务关闭，用户配置 cron 后再开启。

宿主启动时检查当前分钟，此后对齐分钟检查，检查发生在第 20 或第 59 秒也会匹配该分钟。普通任务不补跑离线期间的历史分钟；签到类任务可设置 `catch_up: true`，宿主仅在启动时补当天最近一次已到期的任务，不补历史多天。同一次提交使用持久化回执，重复启动和清空运行记录不会重放；启动补执行前，当天使用同一配置手动成功完成的动作也计入回执，账号或配置变化后不复用。任务失败不会因下一次检查而在同一分钟自动重试；下一次 cron 到点仍正常运行。写操作因重启中断后沿用队列的结果待核验规则，不自动重放。

SDK 中可读取触发来源：

```go
func run(call pluginwasm.Invocation) (pluginapi.Result, error) {
    if trigger := call.Request.Schedule; trigger != nil {
        // ID identifies the registered schedule; ScheduledAt is RFC3339.
        pluginwasm.Log("定时任务：" + trigger.ID + "，计划时间：" + trigger.ScheduledAt)
    }
    return pluginapi.Result{Message: "执行完成"}, nil
}
```

手动执行时 `Request.Schedule` 为空。计划入队和执行前都会读取当前配置；关闭任务、停用插件、移除注册或更改 cron 后，未执行的旧任务不会继续调用业务动作。冻结的账号、输入和权限继续遵守现有队列合同。运行中动作沿用取消和超时机制。

`GET /api/plugins/v1/{id}` 返回的 `schedules` 提供任务 ID、动作、规则、是否启用、下次执行时间及规则错误；插件详情显示这些状态。运行记录返回 `schedule` 来源并保留任务日志。插件可继续自行调用 SDK Notify；若希望宿主在定时动作结束后发结果通知，可在注册中设置 `"notify": true` 并声明 `notification.send`，不要同时自行发送同一条结果通知。

兼容旧插件：没有显式 `schedules`，但存在 `scheduled` 布尔字段、`cron` 规则字段时，宿主仅选择明确的 `checkin` 动作，或唯一动作。多动作且没有 `checkin` 时不猜测执行动作。原有癫影安装无需重装；新包已显式注册签到动作。既有 115 签到、re0 和回收站规则继续读取原配置，无需重新登录或授权。

分享链接接管、原生转存协议和独立防护日志见 [插件分享接管与防护](插件分享接管与防护.md)。

## SDK 加密请求与私密配置

只需在 HTTP 请求中附加 Bearer Token 的插件继续使用 `auth_secret`，密钥由宿主注入。SDK 需要在插件内执行加密或签名时，额外声明 `secrets.read` 权限，并在对应的 `secret` 字段声明 `runtime_access: true`：

```json
{
  "permissions": ["http.fetch", "secrets.read"],
  "http_hosts": ["api.example.com"],
  "fields": [
    {"key": "api_key", "label": "API Key", "type": "secret", "runtime_access": true}
  ]
}
```

```go
key, err := pluginwasm.ReadSecret("api_key")
if err != nil { return pluginapi.Result{}, err }
response, err := pluginwasm.Fetch(pluginwasm.HTTPRequest{
    URL: "https://api.example.com/v2/query",
    Method: "POST",
    Headers: map[string]string{"Content-Type": "application/json", "X-API-Key": key},
    Body: encryptedPayload,
})
```

此能力只用于动作运行：health、migrate 和网盘 storage 入口均不开放；插件不能指定其他插件 ID，也不能读取未声明 `runtime_access` 的密码。宿主逐次检查启用状态、权限和工具授权；配置接口始终只返回密钥是否已设置。SDK 的明文密钥只在当前插件内存中使用，插件须避免写入结果、日志、KV 或安装包。

`http.fetch` 支持 `headers`，目标仍限定为 `http_hosts` 中的 HTTPS 站点，网络路径遵循下述声明。Host、代理认证、连接和消息长度等传输控制头不开放；跨站跳转不转发认证头，跨站 POST 跳转被拒绝。`probe` 动作仍只允许 GET；加密查询即使没有业务写入，也应声明为 `run` 并设置 `idempotent: true`，而不是放宽全局检测策略。

## 插件网络代理声明

插件在 `manifest.json` 的 `definition` 中声明网络路径，宿主统一提供连接与代理认证：

```json
"network": { "proxy": "direct" }
```

| proxy | 行为 |
| --- | --- |
| `direct` | 直连，忽略项目 HTTP 代理和系统代理 |
| `project` | 必须使用项目设置中的 HTTP 代理，未配置时提示先配置，不发送直连请求 |
| `inherit` | 兼容已有插件：配置了项目代理就使用，否则直连 |

未声明 `network` 的旧插件沿用 `inherit`；显式声明必须填写有效的 `proxy`，不接受代理 URL。网络策略在导入时校验，插件详情显示声明。新开发包默认声明直连，需要代理时使用 `python tools/plugin-kit.py --out ../my-plugin --id my-plugin --proxy project`。

此规则统一覆盖 `http.fetch`、`sdk.call`、浏览器页面及网盘插件由宿主执行的读写传输。代理地址、用户名和密码仅保存在项目设置，不下发给 WASM。更新项目代理后，新请求读取新配置；在途请求保持原连接。代理连接失败直接报告失败，不切换到直连。`service.call` 连接用户配置的辅助服务仍为直连，该服务自己的出站代理由服务管理。插件安装包和浏览器组件的下载继续使用项目下载配置，不受运行插件的网络声明影响。

## 网盘插件冷启动与播放延迟

支持预热的宿主会在后台读取和编译已启用网盘插件的 WASM，编译缓存保存在 `/config/plugins/cache/wasm`。预热期间的网盘请求数为零。每个已安装的网盘插件在同一进程复用运行时和编译模块，每次调用按当前账号和授权创建独立实例。

播放取链沿用宿主传入的请求上下文。正常原片只请求获取下载地址所需的接口，令牌过期或收到未授权响应时再处理续期和重试。

1. 保留磁盘缓存并重启宿主。在正常播放入口请求一个本次启动尚未取链的原片，记录取链、首字节和播放器首帧耗时。对分段请求核对 HTTP `206`、`Content-Range` 和响应字节。
2. 在同一进程播放其他原片，核对编译模块复用和每次取链的上游请求数。用相同账号、客户端 UA 和播放方式，在直链有效期内复测同一原片，核对直链缓存命中时的上游请求数。
3. 记录宿主及插件版本、样本数量、耗时和失败阶段。样本记录使用脱敏编号、请求次数及状态码。

## 私有协议由宿主执行

项目闭源而插件公开时，优先通过 `sdk.call` 对接宿主已登记的 SDK。仅在公开插件中保留业务代码、字段和 SDKRequest/SDKResponse；私有 SDK 不参与 WASM 链接。具体清单、参数表单和隔离规则见 [宿主 SDK 桥接](plugin-host-tools.md#宿主-sdk-桥接)。插件公开前同时检查源码包、WASM 和 ZIP，不只检查清单。

## 动作选项保存

动作的 `choices` 可用可选 `choice_field` 绑定同一插件已声明的 `select` 配置字段。字段选项值须与动作选项完全一致，字段必须可编辑且无条件隐藏；未保存时使用字段 `default` 或第一项。切换只修改配置草稿，点击保存配置后写入宿主；未绑定的旧动作保持临时选择。

手动运行仍提交实际选中的动作，目标动作的确认规则保持生效。定时注册保持稳定动作 ID；插件可在 `Request.Schedule` 非空时按冻结的 `Request.Config` 读取已保存方式，沿用定时任务确认及回执。

配置页将绑定动作放在该字段旁，顶部不重复渲染同一选项；其他标签保留快捷选项。两处共用草稿，切换标签不丢失未保存内容。手机端标签支持横向滑动，动作与选项保持同排和同高。

## 浏览器、媒体和网盘事件接入

导出的 app/pluginapi 与 sdk/pluginwasm 已包含结构化媒体任务类型、SubmitMedia、MediaTask、MediaResult、CancelMedia 以及 StorageChange/StorageChanges。通过 `python tools/plugin-kit.py` 重新导出可获得新合同；旧插件不声明新权限时行为保持不变。浏览器和 FFmpeg 复用项目的按需依赖，插件不携带运行时或私有 SDK。

开发时可使用以下任务说明，替换其中的提供者和实际能力：

```text
为 PROVIDER 实现独立 Go/WASI 插件。使用导出的 pluginapi/pluginwasm，
先查询 host.capabilities 与 media.status。只声明实际需要的工具权限；
通过宿主浏览器或 HTTP 访问清单声明的站点，不自带浏览器/FFmpeg。
媒体处理调用 SubmitMedia，保存任务 ID，后续用 MediaTask/MediaResult 查询，
不传命令行、网络媒体地址或输出路径。账号与本机范围由宿主已有配置决定。
订阅 file.changed 时按 Event.ID 去重，核对 source.provider 与 kind，
使用宿主结构化工具衔接转存、整理和文件操作；所有账号与本机目录都须处于本次有效授权。独立文件清单使用 organize.preview/apply，已有项目任务继续使用 organize.run/status，不替换原任务配置。
只有供应商存在真实增量 API 才实现 changes，空 cursor 建立当前基线，
每页不超过宿主 limit，游标和事件 ID 保持不透明，不回退为递归扫描。
测试账号隔离、权限撤销、取消、重启、重复事件、错误退避和旧载荷兼容。
```

方法、参数和生命周期限制见 [插件宿主工具](plugin-host-tools.md)，网盘 changes 协议见 [网盘插件接入](网盘插件接入.md#增量事件与游标)。新合同需更新后的宿主；插件应检查工具清单并展示具体未就绪原因，不持续自动重试失败能力。

## 导航与独立前端

插件可通过 definition.pages 在侧栏增加独立入口，使用宿主原生工作区或自带 ui/ 前端，配置与运行记录仍由项目管理。

开发合同、页面 SDK 和音乐封装示例见 [插件独立页面](plugin-pages.md)。可用 python tools/plugin-kit.py --out ../music-plugin --id music-service --name 音乐服务 --page 导出完整模板。

## 插件更新日志与仪表盘

插件包发布至 GitHub Release 后，应填写该版本的发布标题、更新内容及需要的主程序版本。辅助插件页面按插件目录中的安装包 URL 定位对应 Release，点击“更新日志”在应用内读取纯文本正文。读取失败可重试或在 GitHub 查看。检查新版只刷新已启用插件源，不自动安装。

网盘插件通过现有 storage/http.fetch 合同自动接入 API 调用仪表盘；宿主按真实提供者和账号统计，普通动作插件单独分组。新增插件无需为仪表盘编写业务动作、额外网络轮询或品牌前端。字段和计数口径见 [网盘插件接入](网盘插件接入.md#仪表盘与-fuse-日志合同)。

新插件按 [插件通用接入合同](../sdk/plugins/INTEGRATION.md) 随包填写 release.notes，支持本地 ZIP 与不同发布站点。导出模板自带更新日志和发布校验。旧 GitHub 发布说明读取继续兼容；SDK 与服务请求和 HTTP 请求一样由宿主自动统计。


## 云盘媒体处理插件

使用 `tools/plugin-kit.py --files` 导出可独立构建的云盘文件处理示例。宿主提供暂存、媒体处理、校验回写、恢复与清理任务；依赖仍通过项目设置按需安装，元数据匹配由插件实现。完整 SDK 与策略见 [云盘文件处理合同](plugin-file-pipeline.md)。


Emby 宿主工具与实例授权见 [plugin-emby.md](plugin-emby.md)；`tools/plugin-kit.py --emby` 导出独立只读合同骨架，后续写入复用同一 SDK 与持久回执。


## 新识别来源

插件通过 definition.recognition 与独立 Recognition 生命周期注册来源；关键词自动认领、插件分类绑定、独立媒体身份和待确认处理见 [插件识别来源合同](plugin-recognition.md)。使用 tools/plugin-kit.py --recognition 导出独立骨架。


### 任务中心的待处理提示

任务只在实际提交后进入任务中心，动作声明本身不产生待办。`probe` 动作，以及声明 `history_only: true` 的查询动作，在结束或中断后保留到最近记录，不升级为待处理。正在运行时仍显示真实进度。

`history_only` 仅控制提示，不改变动作的 `kind`、SDK 权限、确认要求、幂等性或重启恢复方式。需要调用宿主 SDK 的用量、状态、搜索等读取动作可以保留 `kind: "run"` 并声明该字段；业务执行动作沿用默认值。幂等写入同样需要核验未知结果，因此宿主不会根据 `idempotent` 自动推断只读查询。

```json
{"id":"usage","label":"查询用量","kind":"run","history_only":true,"idempotent":true}
```

宿主在提交时冻结 `history_only`，任务 API 同名返回；旧任务从已存动作读取，未声明时保留原核验提示。插件升级不回写既有任务的冻结声明。历史失败、主动暂停和已被重试替代的旧任务均不按失败次数堆积待处理角标。可操作的识别项、结果待核验的业务任务和当前下载异常继续提示。

## ED2K 结果与批量文件扩展

通过 `ed2k.*` 和 `pluginwasm.GenerateED2K/ListED2K/ED2KTask` 使用宿主计算与结果库；声明式动态多选可让发布插件筛选已生成记录。通用文件勾选入口和 `placement: "context"` 见 [ED2K 合同](plugin-ed2k.md)。

## 固定主程序与独立发布

插件依赖检查、SDK.lock.json、独立 Go 模块测试和最终 ZIP 验收统一使用 [插件独立发布流程](../sdk/plugins/RELEASE.md)。模板自动列出所用工具与界面功能；构建候选包不等于业务验收，发布索引从通过固定主程序工作流测试的最终 ZIP 生成。
