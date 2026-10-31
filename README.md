# Flowpan Light Core 独立精简版

本目录由 Flowpan-light 的当前源码复制后独立维护。原项目仍在相邻的 Flowpan-light 目录。

保留：115 账号与 Cookie/OpenAPI、转存下载、自动整理及 TMDB 识别、STRM 全量/增量同步及元数据字幕清理、Emby 302/代理/用户策略和小号池、内置插件与 RE0、企业微信/Telegram 交互、设置与日志。有声书支持本地音频、STRM 和网盘直接入库，提供 Audiobookshelf 客户端接口。

删除：分享入库专用模块、媒体刮削模块、音乐中心和独立 FFmpeg 管理页面。音频探测与播放使用的 FFmpeg 运行依赖保留。普通 115 分享链接转存保留；自动整理仍使用 TMDB 识别媒体。

## 本地运行

```powershell
$env:GOFLAGS = '-buildvcs=false'
go build -o flowpan-core.exe .
.\flowpan-core.exe serve -addr 127.0.0.1:18089 -home .\config
```

使用本目录独立的 config、logs、media，不与原版共用数据库。测试预览使用单独的 Flowpan-light-core-test-home。

## 检查与镜像

```powershell
npm ci
.\scripts\check.ps1
docker compose build
docker compose up -d
```

镜像名为 flowpan-light-core:dev，Web 端口为 18089，Emby 端口为 18090。发行脚本使用 flowpan-light-core:release-local，更新包使用 flowpan-core-update-版本.zip。

独立版热更新请使用本目录构建的更新包。本轮维护的回归结果和还原验证见 output/maintenance-foundation-20261031/VERIFICATION.txt；回滚脚本先核验目标文件哈希，再恢复本轮修改。

维护说明、检查范围、前端职责和归档恢复见 [docs/MAINTENANCE.md](docs/MAINTENANCE.md)。
