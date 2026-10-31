# OpenAPI 能力索引

此目录用于维护索引。实际 `.go` 源码仍位于 `D:\桌面\115\Flowpan-light\app\p115` 根包，原因见上级 `README.md`。

## 当前 OpenAPI 文件

- `D:\桌面\115\Flowpan-light\app\p115\open_storage.go`
  - OpenAPI 账号信息、列表、搜索、复制、移动、改名、删除。
- `D:\桌面\115\Flowpan-light\app\p115\open_upload.go`
  - OpenAPI 上传：秒传、OSS 上传、回调完成。
- `D:\桌面\115\Flowpan-light\app\p115\open_storage_test.go`
  - OpenAPI 存储能力测试。
- `D:\桌面\115\Flowpan-light\app\p115\open_upload_test.go`
  - OpenAPI 上传回调解析测试。

## 边界

- OpenAPI 能力必须显式传入 access token。
- OpenAPI 失败不自动回退 Cookie；需要 Cookie 时请切回 Cookie 模式。
- 新增 OpenAPI 能力优先放到 `open_*.go`，不要混到 `cookie_*.go`。

## 当前与 Cookie 的差异

OpenAPI 已补基础存储能力：

- 用户信息
- 列表
- 搜索
- 复制
- 移动
- 改名
- 删除
- 上传

Cookie 仍覆盖更多 115 WebAPI 能力：

- 分享管理
- 视频信息 / 字幕 / 音轨 / 转码
- 音乐信息 / 听单
- Cookie 上传桥接
