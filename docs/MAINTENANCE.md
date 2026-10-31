# 维护入口

## 检查和回归

安装 Go 1.25、Node.js 22 或更新版和 C 编译器。首次运行：

```powershell
npm ci
# Windows 默认使用本机 Edge；Linux 默认使用 Playwright Chromium。
node node_modules/playwright/cli.js install chromium
.\scripts\check.ps1
```

`check.ps1` 按顺序执行源码范围内的 gofmt、go mod tidy -diff、Go build/vet/test、全部前端 JS 语法检查、`tests/frontend/*.test.js` 和浏览器回归。找不到前端测试直接失败。Go 文件按相对路径分批检查，不递归进入 output、历史副本或运行目录。

```powershell
npm run check:frontend
npm run check:browser
# 仅排查非浏览器检查时使用，发行检查默认包含浏览器。
.\scripts\check.ps1 -SkipBrowser
```

`release.ps1` 调用同一检查入口。GitHub Actions 在 Linux 上执行完整入口；Windows 本次已本地执行。浏览器脚本使用独立的临时端口和合成账号/目录/音频响应，检查真实页面交互、二维码 DOM、删除取消/失败重试、跨盘目标切换、插件弹窗和音频字节播放。它不访问真实账号或网盘，结果位于 `output/browser-smoke/`。外部服务集成仍由后端测试和部署后实际操作核验。

`FLOWPAN_SMOKE_BROWSER` 可指定 Chromium 通道，例如 `msedge` 或 `chrome`；Linux 留空使用已安装的 Chromium。`FLOWPAN_SMOKE_SOURCE` 和 `FLOWPAN_SMOKE_OUTPUT` 可指定待验证源码与证据目录，供基线/回滚对照使用。

## 前端职责

- `web/assets/app.js`：应用装配、路由、登录会话、跨模块加载与共享配置。
- `features/accounts/center.js`：账号窗口、主号扫码和账号窗口操作状态；`sub115-pool.js` 继续负责号池配置、扫码与删除。
- `ui/directory-picker.js`：目录选择、缓存、请求代次、新建/改名、选择状态和组件模板。
- `ui/global-feedback.js`：消息提示、API 明细、登录配置和重启确认弹层。
- `ui/view-bindings.js`：视图只绑定声明的字段和命令，保留替换状态的响应性。二维码挂载引用由账号组件持有。

控制器通过已有的 `mergePanelOptions` 装配，保留现有功能调用入口；新增逻辑先写在所属控制器，避免继续扩大根文件。跨模块的保存、请求与目录选择结果应用由原接口转接。后续若调整边界，先修改浏览器回归和明确的视图字段列表，不向组件传整个根实例。

## 样式

`app.css` 只按顺序导入样式源文件：shell、controls、features、accounts、directory-picker、responsive、global-feedback、compatibility。账号和公共组件规则有独立维护位置；加载顺序保持原有层叠行为。compatibility 保存跨模块的历史覆盖规则，尚未全部消除，迁移时逐项对照浏览器尺寸/截图。

新增账号控件使用明确的类，例如 `account-openapi-field`，不使用 `:last-child` 推断业务身份。不再向 app.css 尾部追加补丁；公共样式在所属源文件维护。禁止浏览器原生业务弹窗，保留现有页面组件交互。

历史覆盖清理只移除被相同条件、相同目标选择器的后续声明覆盖的属性；不同媒体条件、优先级更高的旧声明和 `100vh`/`100dvh` 等兼容回退保留。账号开关尺寸在 `features/accounts/center.css` 维护。调整规则归属前后，除标准检查外，应比较真实页面的计算样式及截图；源码测试应检查最终生效的规则，避免只验证已被覆盖的旧值。

## 版本和归档

Git 基线标签为 `baseline-before-maintenance-20261031`。源码、测试、文档和检查脚本纳入版本控制；config、日志、媒体、数据库、node_modules 和 output 不纳入。

2026-10-31 的历史任务副本和发行包移到项目相邻的 `Flowpan-light-core-archive/20261031/`，按 tasks/releases/records 分类。原路径、归档路径及每个文件 SHA-256 记录在 `output/maintenance-foundation-20261031/archive-manifest.json`；归档只移动并校验，不删除文件。运行中的 output、config、logs、media 保留原位置。

```powershell
python -X utf8 output/maintenance-foundation-20261031/archive.py verify
# 原位置为空且哈希一致时，恢复此次归档的全部原路径：
python -X utf8 output/maintenance-foundation-20261031/archive.py restore
```

新的任务证据统一放 output，发行包统一放 output/releases，不再放源码根目录。Docker 上下文采用白名单，只包含构建依赖。
