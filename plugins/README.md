# Flowpan First-Party Plugin Market

This directory is the first-party Flowpan plugin market source. Flowpan reads
`index.json` when a user adds this repository as a plugin source.

The repository is a catalog and package distribution surface. It does not run
plugin code in the Flowpan process. Each package is declarative and is checked
by the Flowpan plugin host before it can be installed.

## Layout

```text
plugins/
  index.json
  <package-dir>/
    manifest.json
```

`<package-dir>` 只是仓库内的组织目录，目录名可以包含前缀（例如
`storage/openlist`）；真正的插件 ID 以 `manifest.json` 中的 `id` 为准。

The host pins every install to a Git commit, validates the manifest and stores
the installed package under `/config/plugins/packages`. Plugin configuration
and state are stored separately under `/config/plugins.db` and
`/config/plugins/data`.

Remote WASM packages use a ZIP with this minimum layout:

```text
package.zip
  manifest.json
  bin/plugin.wasm
```

The catalog manifest must set `runtime.kind` to `wasm`, point `runtime.module`
at the module path, and include a same-repository HTTPS package URL, its
SHA-256 and a 40-character commit SHA. The host verifies all three values and
the archive paths before storing the release; it does not execute the module
during installation.

## Local development

Use a local HTTP server to inspect the index during development, then publish
it to GitHub before adding it in Flowpan. The Flowpan host accepts GitHub
repository URLs and `raw.githubusercontent.com` index URLs; arbitrary
third-party hosts are rejected by design.

## Shared host tools

External WASM plugins share the [host tool API](../docs/plugin-host-tools.md). The management screen lists the same catalog used by runtime authorization; individual tools, accounts and directories are managed per plugin. Browser downloads and FFmpeg remain project services.

## Agent 能力声明

每个需要由智能助手发现或执行的插件都必须主动声明 `flowpan.agent` 能力。V2 插件把声明放在 `definition.extensions["flowpan.agent"]`，仍使用 V1 清单的内置插件把声明放在顶层 `extensions["flowpan.agent"]`。每项能力必须绑定真实 `action_id`、provider 或宿主入口，写操作声明 `read_only: false`，危险操作与真实动作的确认要求一致，长任务声明 `supports_task_status`，多账号动作声明 `account_field`。刮削探测使用 `plugin_scrape_probe` 直接调用 media provider。未声明的动作不会由 Agent 猜测执行。发布前按[插件发布说明](../sdk/plugins/RELEASE.md)检查清单并验证实际工作流。

网盘插件将文件入口绑定到 `definition.storage.id`。分享转存同时声明 `share` 和 `share_links`，离线下载需要配套 SDK 和驱动提供 `offline` 能力。宿主自动生成 `direct_transfer`，插件实现对应的存储操作。参见[网盘插件接入](../docs/网盘插件接入.md#智能助手与分享链接)和[联通云盘实例](../docs/插件分享接管与防护.md#联通云盘实例)。

普通资源／动作插件的自动授权覆盖所选账号整个网盘，仅对当前插件生效；明确目录、网盘提供者及本机目录沿用各自范围。插件管理操作不得改写数据索引、FUSE、整理或其他插件配置。完整边界、冻结任务与请求规则见 [通用接入合同](../docs/plugin-integration-contract.md#授权边界)，独立开发包同步提供 `INTEGRATION.md`。

## Standalone development

Use `python tools/plugin-kit.py --out ../my-plugin --id my-plugin` to export a standalone Go/WASI project and the current SDK. Install Go, Python, and Docker on the development machine, import the fixed host image specified in the kit, then run `go test ./sdk/pluginwasm` and `python build.py` from the exported directory. Import the resulting candidate ZIP into Flowpan and test its actions; building does not execute plugin business logic. No GitHub publication is required for a local ZIP. See [the developer guide](../docs/plugin-development.md) and [release workflow](../docs/plugin-release.md).
