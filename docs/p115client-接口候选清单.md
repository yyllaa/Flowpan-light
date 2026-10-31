> 以下为从原版复制的历史记录；精简版当前功能范围以 README.md 为准。

# p115client 可复用接口候选清单

这份清单只收录两类接口：

1. **Flowpan 现阶段已经在用，但适合继续复用/封装的能力**
2. **p115client 里已经有、但本项目还没显式接入的高价值能力**

目标不是把 115 的所有接口都搬进来，而是把**最能减少重复请求、提升状态可见性、补齐账号/整理/媒体能力**的部分先筛出来。

## 1. 当前项目已经用到的核心能力

这些接口已经有业务入口，后续优先做的是统一封装、减少重复查询，而不是重复造新接口。

| 接口 | 现状 | 适合的模块 |
| --- | --- | --- |
| `login_info` | 已用于账号中心 / 登录态展示 | `accounts` |
| `fs_file_skim` | 已用于 pickcode 简略信息、批量信息快查 | `transfer` / `organize` / `sub115` |
| `fs_files` / `fs_files_app2` | 已用于目录树遍历 | `transfer` / `organize` / `strm` |
| `download_url_web` / `download_url_web2` | 已用于直链 / 302 / 本地代理路径 | `emby` / `strm` |
| `recyclebin_clean2` | 已用于回收站清理兼容路径 | `plugin` |
| `webDownloadTree` | 已用于 STRM / 整理遍历 | `strm` / `organize` |
| `WebMkdir` / `WebMove` / `WebDelete` / `WebRename` | 已用于整理与转存 | `organize` / `transfer` |
| `LatestLifeEvent` / `LifeEventsSince` | 已用于增量同步 | `strm` |

## 2. 值得优先补齐的接口

下面这些接口和当前项目贴合度高，优先级也高。

### 2.1 账号中心 / 登录态诊断

| 接口 | 作用 | 为什么值得补 |
| --- | --- | --- |
| `login_status` | 快速判断是否登录 | 比完整信息查询更轻，适合做前置探测 |
| `login_devices` | 查看所有已登录设备 | 账号页可以展示设备列表、定位掉线原因 |
| `login_log` | 查看登录日志 | 适合排查二维码失效、重复登录、异地登录 |
| `login_online` | 当前在线设备与最近登录设备摘要 | 适合账号首页做状态概览 |

### 2.2 文件整理 / 冲突 / 去重

| 接口 | 作用 | 为什么值得补 |
| --- | --- | --- |
| `fs_move_check_conflict` | 预检查移动/整理冲突 | 可以在真正移动前先提示重名/冲突 |
| `fs_repeat_sha1` | 查重复文件 | 适合整理、去重、异常文件定位 |
| `fs_search` | 全盘搜索文件/目录 | 比单目录扫描更适合搜索型入口 |
| `tool_clear_empty_folder` | 删除空目录 | 适合整理后清理云盘空壳目录 |

### 2.3 音乐 / 视频扩展能力

| 接口 | 作用 | 为什么值得补 |
| --- | --- | --- |
| `fs_music_info` | 音乐封面、元信息 | 可补音乐中心的封面/元数据能力 |
| `fs_video_subtitle` | 视频字幕列表 | 可补影视字幕/外挂字幕联动能力 |

### 2.4 分享 / 下载链路

| 接口 | 作用 | 为什么值得补 |
| --- | --- | --- |
| `share_download_url_web` | 分享文件下载链接 | 适合分享链路与下载器适配 |
| `share_skip_login_download_url_web` | 免登录分享下载 | 可作为特殊分享链路兜底 |
| `download_url_web` / `download_url_web2` | 网页版下载链接 | 适合需要模拟网页客户端的场景 |

### 2.5 用户设置 / 行为辅助

| 接口 | 作用 | 为什么值得补 |
| --- | --- | --- |
| `user_setting_web` | 读取网页端设置 | 可用于页面状态诊断或配置同步 |
| `user_setting_web_set` | 修改网页端设置 | 适合做少量自动化设置 |

## 3. 适合先接，不适合乱扩的接口

下面这些接口本身有价值，但不建议一口气全接，容易把项目复杂度拉高。

- `clouddownload_*`：离线下载任务中心，适合后续单独模块化。
- `upload_*`：上传链路，和现有秒传/转存链路不是一回事，先不要混。
- `fs_music_*`：115 原生音乐体系能力，除非要做 115 音乐专用页，否则先保持薄封装。
- `share_*` 全家桶：适合后面专门做“分享输入 -> 转存/播放”链路时再收口。

## 4. 对 Flowpan 当前最有用的结论

如果只挑少量接口先补，建议按这个顺序：

1. `login_status` / `login_devices` / `login_log`
2. `fs_move_check_conflict`
3. `fs_repeat_sha1`
4. `fs_search`
5. `tool_clear_empty_folder`
6. `fs_music_info`
7. `fs_video_subtitle`
8. `share_download_url_web`

这几个补完后，账号页、整理页、音乐/视频页和分享下载链路都会更完整。

