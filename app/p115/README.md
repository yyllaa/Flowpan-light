# p115 模块维护说明

本目录是 `flowpan/app/p115` 根包，所有 `.go` 文件目前必须留在同一个目录下编译。

原因：

- Go 的 package 不能跨目录拆分。
- 当前项目大量调用方式是 `p115.Client` 的方法，例如 `client.WebListAll`、`client.CookieUploadBridgeInit`、`client.OpenUploadFile`。
- 如果把 `cookie_*.go` 或 `open_*.go` 直接移动到子目录，会变成新的 import path，现有方法接收者和未导出工具函数都会断开。

因此当前采用“根包源码 + 子目录索引”的维护方式：

- Cookie 能力索引：`D:\桌面\115\Flowpan-light\app\p115\cookie\README.md`
- OpenAPI 能力索引：`D:\桌面\115\Flowpan-light\app\p115\open\README.md`

## 文件命名规则

- `cookie_*.go`：115 Cookie / WebAPI / Cookie 上传 / MoviePilot Cookie 上传桥接。
- `open_*.go`：115 OpenAPI 上传、列表、搜索、复制、移动、改名、删除。
- 其他文件：共用 Client、登录、下载、分享接收、回收站、工具、测试辅助等。

## 后续如需真正物理拆包

需要先做一次较大的包结构重构：

1. 抽出公共 `Client`、`Entry`、`requestJSON`、`checkResponse`、限速、编码解析等到内部公共包。
2. 将 Cookie 能力改成 `app/p115/cookie` 包。
3. 将 OpenAPI 能力改成 `app/p115/open` 包。
4. 根包 `app/p115` 只保留兼容 facade，避免一次性改坏现有调用。
5. 全仓跑 `go test ./...` 和 `go build -buildvcs=false ./...`。
