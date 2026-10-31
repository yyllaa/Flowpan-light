# Flowpan Light Core 独立精简版

本目录由 Flowpan-light 的当前源码复制后独立维护。原项目仍在相邻的 Flowpan-light 目录。

保留：115 账号与 Cookie/OpenAPI、转存下载、自动整理及 TMDB 识别、STRM 全量/增量同步及元数据字幕清理、Emby 302/代理/用户策略和小号池、内置插件与 RE0、企业微信/Telegram 交互、设置与日志。

删除：分享入库专用模块、媒体刮削模块、音乐中心、有声书、FFmpeg 管理和运行链路。普通 115 分享链接转存保留；自动整理仍使用 TMDB 识别媒体。

## 本地运行

```powershell
$env:GOFLAGS = '-buildvcs=false'
go build -o flowpan-core.exe .
.\flowpan-core.exe serve -addr 127.0.0.1:18089 -home .\config
```

使用本目录独立的 config、logs、media，不与原版共用数据库。测试预览使用单独的 Flowpan-light-core-test-home。

## 检查与镜像

```powershell
.\scripts\check.ps1
docker compose build
docker compose up -d
```

镜像名为 flowpan-light-core:dev，Web 端口为 18089，Emby 端口为 18090。发行脚本使用 flowpan-light-core:release-local，更新包使用 flowpan-core-update-版本.zip。

独立版热更新请使用本目录构建的更新包。源码删除记录、回归结果和还原验证见 VERIFICATION.txt；还原脚本仅将原始源码恢复到另一个测试目录。
