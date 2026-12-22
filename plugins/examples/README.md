# Flowpan WASM 插件示例

两个示例都使用正式宿主 ABI，可以在不改核心代码、不重建镜像的情况下安装和运行。

- `hello`：消息配置、运行、插件日志。
- `event-ledger`：订阅 `task.completed`，按事件 ID 去重，保存私有 KV，报告进度，返回结果列表；提供仪表盘和文件功能菜单入口。取消、重试由宿主持久任务界面处理。

## 构建

在项目根目录执行，替换为自己仓库的真实地址和 40 位 commit：

```powershell
python plugins/examples/build.py --repo https://github.com/OWNER/REPO --commit COMMIT_SHA_40_HEX --go go
```

Go 目标为 `GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0`。产出位于 `plugins/examples/dist`：两个 ZIP 包、两个 WASM 文件和索引 `index.json`。构建脚本计算 ZIP 的 SHA256；修改包后必须重新构建索引。

将两个 ZIP 上传到仓库的 `examples` release，把索引保存为仓库的 `plugins/index.json`。在 Flowpan「插件管理 → 插件源」添加仓库地址并刷新，在插件市场安装。示例安装通过健康检查后自动启用；更新保留原启停状态。`event-ledger` 订阅无资源路径的任务事件；增加有目录范围的订阅时，需要在已安装页授予对应账号和目录。

## 最小模块

```go
package main

import (
    "flowpan/app/pluginapi"
    "flowpan/sdk/pluginwasm"
)

func main() {
    call, err := pluginwasm.Read()
    if err != nil {
        pluginwasm.Return(pluginapi.Result{Failed: true, Message: err.Error()})
        return
    }
    if call.Mode != "run" {
        pluginwasm.Return(pluginapi.Result{Message: "ready"})
        return
    }
    pluginwasm.Return(pluginapi.Result{Message: "已完成"})
}
```

宿主模式为 `health`、`migrate` 和 `run`。迁移接收 `request.input.previous_version`、`config_version`、`data_version`。生命周期只能操作插件私有数据和日志，业务写入由明确动作执行。

`manifest.definition` 使用 Definition v2，外层包清单和市场索引保持 schema v1。声明 `permissions`、`http_hosts`、`fields`、`actions`、`subscriptions` 和 `contributions`；能力必须同时在包和 definition 中声明。检测动作 `kind=probe` 只允许只读业务能力，不能通过自动恢复重放写入。

动作输入和结果只使用 JSON。业务数据通过 `pluginwasm.Call` 调用宿主，不能读取宿主路径、Cookie 或环境变量。配置包含密钥时用 `type=secret`；HTTP 使用 `auth_secret` 引用，模块不接收密钥原文。

详细合同和资源限制见 `docs/插件框架-使用与验收.md`。本次自动化测试包保存在验收目录中，未作为公共插件源发布。
