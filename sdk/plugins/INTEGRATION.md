# 插件通用接入合同

新增插件通过清单和 SDK 接入共用宿主。插件维护供应商协议，宿主负责新版提示、发布说明、仪表盘、账号、权限和 FUSE；新增品牌不增加共享页面分支，也不自行上报调用次数。

网盘账号和任务字段统一由 `FlowpanStorageUI.Form` 渲染，复用主程序的 `provider-settings-field`、标签、输入框、按钮及主题边框。账号表单在桌面排列两列，服务 URL 占整行，手机排列单列；字段声明只决定内容、条件和分组，不决定像素尺寸或颜色。新插件不得附带品牌专用 CSS；样式偏差修复共用组件，并以另一个提供者及原生页面验证。现有文案、授权与任务行为不随样式修改。

机器人入口使用可选 `definition.interaction` 及六项 `interaction.*` 工具，复用现有 Telegram、企业微信配置。命令、会话、按钮、附件、宿主确认和生命周期合同见 [插件交互](https://github.com/yyllaa/Flowpan-light/blob/main/docs/plugin-interaction.md)，独立开发包使用 `--interaction` 导出。

| 声明或调用 | 宿主自动行为 | 固定验证 |
| --- | --- | --- |
| `id`、数字 `version`、已启用的原插件源 | 刷新源并比较版本，显示更新数量与入口 | 两个新插件、不同版本格式、源隔离、失败重试 |
| `release.notes` | 应用内显示随版本保存的说明，本地 ZIP 无需插件源 | 本地无源、不同发布站点、纯文本 |
| `definition.storage.id/name` | 注册网盘，仪表盘使用真实标识和名称，首次请求前显示零 | 不同提供者、普通动作插件、无云盘探测 |
| `http.fetch`、`sdk.call`、`service.call` | 实际发送请求时由宿主计数 | 请求、拒绝、重定向、账号隔离及凭据脱敏 |
| `storage.capabilities` | 原生功能按已声明能力启用；可写 FUSE 检查完整写入能力 | 缺失能力在供应商调用前拒绝 |
| `pluginapi.StorageError` | SDK 保留业务码和 HTTP 状态，FUSE 使用实际提供者标签 | SDK 序列化、宿主恢复、未知提供者、旧适配器 |

## 网盘分享与智能助手

`--storage` 模板在 `definition.extensions["flowpan.agent"].capabilities` 中提供文件浏览、统计和操作入口。发布时至少保留一项已实现的能力，网盘条目使用 `kind: "storage"`，`provider_id` 必须等于 `definition.storage.id`。

支持分享时，将下面的字段合并到现有 `definition` 中。保留已有登录方式、网盘 ID、接口域名和其他能力。示例匹配 `https://share.example.com/s/Ab12/`，其中路径末尾的斜杠由本例规则要求。

```json
{
  "http_hosts": ["share.example.com"],
  "storage": {
    "capabilities": ["list", "stat", "share"],
    "share_links": [
      {"host": "share.example.com", "path_pattern": "^/s/[A-Za-z0-9]+/", "query_keys": ["code"]}
    ]
  }
}
```

每条规则指定确切的小写域名和以 `^/` 开头的 Go 正则表达式。宿主保留匹配的路径和 `query_keys` 列出的查询参数。短链和 H5 链接可分别配置。若资源标识位于查询参数中，务必列出该参数，并在解析时校验取值。

在 `pluginwasm.Handlers.Storage` 中按 `Operation` 分派，通过 `pluginwasm.StorageResult` 返回结果。

| 业务 | 查询 | 保存与回查 |
| --- | --- | --- |
| 分享转存 | `share.resolve` 读取 `Params.Share.URL` 和 `Password`，返回 `StorageShareInfo` | `share.save` 使用 `Params.Share.Info` 和 `Params.ParentID`，返回 `StorageShareReceipt`。异步任务实现 `share.status` |

离线下载由支持 `offline` 的宿主和驱动处理。本仓库配套 SDK 提供分享接口，缺少 `Params.Offline` 的版本请仅声明已实现的分享能力。

同步成功返回 `Done: true`。异步提交返回非空 `TaskID`，查询时使用原任务 ID。写入回执丢失时先核对原任务，避免重复提交。

启用后宿主按上述能力生成 `direct_transfer`，旧清单中同名入口会合并。可用以下步骤验收。

1. 用测试链接询问助手归属。`transfer_links` 应返回对应的网盘 ID、类型和数量。此时供应商请求数为零。
2. 混合两个网盘的链接，只选其中一个账号和测试目录保存。核对分享提取码、账号和目录，确认后只执行一次保存，按回执查询同一任务。
3. 停用插件，重新识别其分享链接。预期结果是未匹配或不可用。仅支持分享的网盘收到指定给它的磁力或 ED2K 时也应返回不可用。

## 授权边界

普通资源／动作插件在管理页勾选网盘账号后，自动目录授权覆盖该账号整个网盘。范围由账号身份确定，默认主号、新增主号、小号及号池分别核对；同名账号不能互换。授权只属于当前插件，不会让其他插件获得访问权，也不要求该账号已配置 STRM、FUSE 或整理目录。

明确保存的目录授权仍只覆盖所选目录；编辑、保存时保留原授权模式，不能把明确目录改回自动整盘模式。网盘提供者插件只接收自身提供者的账号与已绑定目录，本机目录只使用已配置的本地范围；这两类不套用普通插件自动整盘授权。

任务同时受提交时快照和当前授权限制。新增账号或扩大目录不会扩大旧任务的范围，撤权、账号移除或来源身份变化立即阻止后续调用。插件私有任务、产物、状态和授权不得按账号名称或目录名称跨插件复用。

插件配置、授权、安装、更新、启停和卸载不得改写主程序 STRM、FUSE、整理、转存、账号、调度配置或其他插件的授权。插件明确声明且获授权的宿主工具按各自合同操作；独立整理只处理传入的文件清单。原生功能按自己的配置运行。

验收至少覆盖无 STRM/FUSE 绑定的整盘访问、明确目录、默认／新增主号和号池、同名账号、撤权、冻结任务、授权模式保存、新目录事件，以及提供者和本机目录归属。通过真实插件管理接口比较运行配置、持久配置、账号记录、STRM 任务、FUSE 文件及其他插件授权，确认管理操作前后值相同。

## 请求预算与错误处理

授权枚举、能力查询和仪表盘读取使用本地元数据，不为显示页面校验云端账号或扫描文件。列表沿用返回的分页游标；同一批次能复用的目录页只读取一次，不对每个文件重新列目录。

网盘插件返回 `pluginapi.StorageError`，保留供应商业务码和实际 HTTP 状态；解释错误或续期后返回凭据时也不能丢失这些字段，消息继续脱敏。不凭错误文字猜测 HTTP 状态，不把业务码直接填成 HTTP 状态。普通错误仍兼容旧插件。

401、403、429、明确业务拒绝、无效参数和取消停止当前重试；429 不在当前调用内持续追打。仅对明确的临时读取故障做有上限、可取消的退避，避免驱动、宿主和任务各自重试后相乘。缓存和单飞须保留提供者、账号、来源版本及必要的 UA 隔离，不能持久缓存授权结果。

移动、复制、上传创建和发布回执未知时保留原任务或幂等键，通过只读查询确认结果，不重新提交写入。异步任务只提交一次；正常等待有时限，终态立即结束，查询遇到明确错误时保留任务 ID 并返回错误。使用本地协议夹具记录实际出站请求数，再核对成功、临时故障、永久失败、取消和账号变化。

## 发布说明

清单和插件源中的同一版本携带相同的 `release` 内容，安装包摘要继续绑定这些元数据：

```json
{
  "id": "my-storage-plugin",
  "version": "1.2.0",
  "release": {
    "title": "我的网盘 1.2.0",
    "notes": "新增目录移动。\n修复账号失效后的错误提示。",
    "published_at": "2026-11-14T23:00:00+08:00",
    "url": "https://example.com/releases/1.2.0"
  }
}
```

这是清单字段片段；完整清单仍包含运行时、权限和 definition。`notes` 最多 64 KiB，按纯文本显示，不执行 Markdown 内的 HTML；`title` 最多 256 字节，`published_at` 使用 RFC3339，`url` 使用 HTTPS。标题、时间和链接可省略，正文足以支持本地离线阅读。宿主不抓取任意发布页；声明的链接只在用户打开时跳转。

Flowpan 优先显示清单中的 `release.notes`。缺少内嵌说明且插件目录使用 GitHub Release 附件下载地址时，宿主按附件地址定位对应 Release。`CHANGELOG.md` 是源码仓库的开发记录，构建时单独维护 `release.notes`。新版检查按原安装源匹配更高版本，源失效时显示错误。需要换源时，由用户选择来源并重新安装。本地安装的插件通过导入新版 ZIP 更新。

新开发包默认生成 `release`、`CHANGELOG.md` 和 `build.py`。在导出后的开发包目录执行：

```sh
python tools/plugin_release.py check --plugin .
python build.py
```

发布检查要求正文非空及可比较的数字版本，支持 `v1.2.0`、`1.2.0-rc.1`、`2026.11.14`。普通 `pack`/`check` 保留旧包兼容。升级时同步清单两层 `version`、`release.notes` 和 `CHANGELOG.md`，从验收通过的 ZIP 生成插件源索引。构建和工作流验收按 [RELEASE.md](RELEASE.md) 执行。

## 仪表盘和 FUSE

仪表盘先从本地安装目录读取身份，即使零请求也显示插件；更新后的名称在下一次读取时生效。网盘使用 `storage.id` 分组，账号使用 `storage.id + ':' + Account`；普通动作使用 `plugin:{插件ID}`。身份从已安装清单和宿主创建的上下文读取，不接受供应商参数覆盖。

三种网络工具统计宿主实际发出的 HTTP 请求，允许的重定向按实际请求逐跳计数，本地 SDK 身份查询和校验拒绝不计数。统计不包含浏览器页面里的子请求或宿主传输的 CDN 内容；直链缓存命中不会增加元数据 API 计数。计数覆盖当前主程序进程，重启归零。仪表盘读取不执行插件，也不触发账号初始化、凭据校验或文件扫描。

网盘处理函数可返回通用错误，供应商 HTTP 状态和业务码不会丢失：

```go
return pluginapi.Result{}, &pluginapi.StorageError{
    Code: "ACCOUNT_EXPIRED", Status: 401, Message: "请重新登录账号",
}
```

SDK 的 `Serve(Handlers{Storage: ...})` 自动将错误放入 `storage_error`，宿主恢复该类型。业务码限 64 字节，仅允许字母、数字、点、下划线和连字符；状态为 0 或 100–599。旧插件返回普通错误仍保持原行为。

共享 FUSE 读取、同步和上传提示取实际提供者；未知来源显示 `source`，内置适配器保留已有标签。成功日志不输出零状态、空错误码和 `<nil>`。错误日志只读取 `HTTPStatus()` 与 `BusinessCode()`，不输出错误正文、文件名、签名地址或凭据。缓存及单飞语义保持一致。

## 项目回归入口

主程序维护者在主程序工程运行以下检查。独立插件的构建和工作流验收见 [RELEASE.md](RELEASE.md)。

```sh
npm run check:plugin-contract
npm run check:frontend
```

合同检查要求 Go 1.25 及 Node 22，运行后端、SDK、发布门禁和前端行为测试；现有全项目检查同样包含这些测试。CI 可用 `FLOWPAN_GO` 指定 Go 命令，`FLOWPAN_GO_ARGS` 提供 JSON 参数数组以接入已有容器运行环境。

真实浏览器用例 `tests/browser/plugin-adaptive.js` 已加入项目浏览器检查，覆盖 1440、390、320 像素，两种全新插件身份、非 GitHub 说明、无 URL 说明、本地无源说明、零自动安装和 HTML 纯文本。验收时结合原更新用例检查旧 GitHub 插件。

后续开发可直接采用以下要求：

```text
按本合同接入新插件，从公开仓库运行 tools/plugin-kit.py 导出模板。
供应商协议放在插件中；共享宿主、页面、仪表盘和日志不增加品牌或插件 ID 分支。
随版本填写 release.notes，数字版本可比较，使用 pack/check --release。
网盘能力按 storage.capabilities 声明，错误使用 pluginapi.StorageError。
普通资源／动作插件自动授权所选账号整个网盘，明确目录保持原范围；授权只对当前插件生效，提供者及本机范围分别核对。
冻结任务取提交时与当前授权的交集；验证撤权、账号隔离及管理操作不改写主程序配置和其他插件授权。
记录实际出站请求数，永久错误与取消立即停止，临时读取有限退避，未知写入通过原回执查询且不重放。
运行 check:plugin-contract、完整前端检查及对应桌面和手机浏览器用例。
同时验证另一提供者及普通动作插件，保留旧包兼容与来源、账号隔离。
```


## 云盘文件处理

音乐、字幕等插件通过通用 `files.stage`、媒体 `file_task` 输入和 `files.publish` 衔接网盘文件。账号与目录沿用当前授权，上传与恢复使用明确冲突策略，未知回执不自动重放；能力按每个驱动实际支持情况返回。SDK 开发包使用 `--files` 导出示例，字段与恢复流程见 [云盘文件处理合同](https://github.com/yyllaa/Flowpan-light/blob/main/docs/plugin-file-pipeline.md)。

## ED2K 与文件批量扩展

文件浏览的通用 `file-selection` 扩展点、提供者过滤、上下文动作、动态多选及共享结果库见 [ED2K 合同](https://github.com/yyllaa/Flowpan-light/blob/main/docs/plugin-ed2k.md)。宿主、SDK 和选取组件不按插件 ID 分支。


## 账号服务地址与持久路径引用

`storage.endpoint_field` 仅作用于当前提供者账号的网络访问，要求 `storage.account-endpoint: 1`；HTTP/HTTPS、端口及反代路径前缀在元数据和传输链路一致核对，不修改任何普通插件授权。`storage.paths`/`storage.path-refs: 1` 提供按插件、账号、服务身份隔离的 SQLite 路径映射，支持批量 bind、resolve、relocate 和 forget；插件更新快照及卸载清理覆盖此索引。所有异步写入需等待任务成功并核对文件，未知回执禁止盲目重放。
