# Cookie / WebAPI 能力索引

此目录用于维护索引。实际 `.go` 源码仍位于 `D:\桌面\115\Flowpan-light\app\p115` 根包，原因见上级 `README.md`。

## 当前 Cookie 文件

- `D:\桌面\115\Flowpan-light\app\p115\cookie_storage.go`
  - Cookie 存储 facade：列表、分页、搜索、目录、移动、复制、改名、删除、星标、SHA1 重复、容量。
- `D:\桌面\115\Flowpan-light\app\p115\cookie_files.go`
  - WebAPI 文件能力：搜索、复制、扩展列表筛选、星标。
- `D:\桌面\115\Flowpan-light\app\p115\cookie_share.go`
  - WebAPI 分享管理：创建、查询、修改、激活、取消、删除。
- `D:\桌面\115\Flowpan-light\app\p115\cookie_media.go`
  - WebAPI 视频和音乐能力：视频信息、字幕、音轨、转码、音乐信息、听单。
- `D:\桌面\115\Flowpan-light\app\p115\cookie_upload.go`
  - Cookie 原生上传：秒传、分片、断点续传、本地文件上传。
- `D:\桌面\115\Flowpan-light\app\p115\cookie_upload_bridge.go`
  - MoviePilot 上传桥接：只让 MP 传元数据和分片，不把文件先拷进 Flowpan 再上传。
- `D:\桌面\115\Flowpan-light\app\p115\cookie_files_test.go`
  - Cookie 文件、分享、媒体能力测试。
- `D:\桌面\115\Flowpan-light\app\p115\cookie_upload_test.go`
  - Cookie 上传相关测试。

## Service 调用入口

- `D:\桌面\115\Flowpan-light\app\service\mp_115_cookie_capabilities.go`
  - Cookie 分页列表、搜索、移动、复制、改名、删除、星标、分享、视频、音乐能力入口。
- `D:\桌面\115\Flowpan-light\app\service\mp_115_upload.go`
  - MP 115 Cookie 存储/上传桥接入口。

## Server 调用入口

- `D:\桌面\115\Flowpan-light\app\server\mp_115_upload.go`
  - MP 115 Cookie 存储和上传桥接相关 HTTP API。

## 边界

- Cookie 能力不依赖 OpenAPI token。
- OpenAPI 开关关闭时，Cookie 能力不应受影响。
- 新增 Cookie 能力优先放到 `cookie_*.go`，不要混到 `open_*.go`。
