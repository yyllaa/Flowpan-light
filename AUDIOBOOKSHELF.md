# 有声书多来源入库

## 网盘直接入库（不生成 STRM）

1. 「有声书 → 服务」启用服务与「网盘直接入库」，选择具体的主号网盘目录并保存。
2. 第一次点击「全量同步」建立音频基线。之后使用「事件增量」或已有项目事件调度；没有基线时不会自动反复全量扫描。
3. 本地音频 / 本地 STRM 入口保留，可以只使用一种来源，也可以与网盘来源同时入库。同名的不同来源不会自动合并。
4. 云端目录索引放在 `config/audiobook-cloud/account-<UID>/<目录摘要>/index.db`；与影视 STRM 的 `cloud_index.db`、FUSE 快照分离。书籍、音频探测结果、章节和收听进度继续复用 `config/audiobook.db`。
5. 同账号重新登录复用原基线，切换账号使用不同命名空间；失效/同步失败保留旧书库。播放时校验对应账号，临时直链不写入数据库。

### 请求规则

- 共用原项目的事件获取、调度、队列与合并机制；没有新增有声书事件轮询器。两种来源都启用时，一次共用获取结果分发给各自索引。
- 信息完整的增删改名/移动事件直接更新本地索引；不完整事件按父目录合并一次定向查询。新复制进来的子目录才定向读取该子树，事件处理没有全根扫描回退。
- 第一遍和内容变化时才按需 ffprobe 探测。账号 + 文件 ID + SHA1 + 大小用于识别内容；缺 SHA1 时增加修改时间作保守判断。改名、同内容触碰时间和重启后的重复扫描复用元数据。
- 列表、简介、封面和客户端目录接口读取本地数据库/缓存；播放、拖动、下载才按需解析直链与读取音频。首次探测本身也会读取音频数据，并不是零 CDN 请求。
- 网盘入库不创建 STRM 或假音频文件、不启动 FUSE、不修改或删除网盘源文件。当前远程音频按 Range 经本地代理转发，沿用固定独立 UA；客户端外部 302 模式和转码不属于本次实现。
- 「扫描间隔」同时用于本地书库扫描及已有项目事件调度的间隔选择；共用调度取已启用消费者的较短间隔。网盘全量只由用户明确点击触发。

### 格式与元数据

支持 MP3、M4A、M4B、AAC、FLAC、OGG/OGA、OPUS、WAV、AIFF/AIF、WMA、MKA、CAF、WEBM 入库；具体播放能力仍取决于客户端解码器，本次没有新增转码器。

沿用一书一目录及 CD/Disc 章节分组规则。保存音频标签、时长和编码；识别 `metadata.json`、`desc.txt`、`reader.txt`、OPF、NFO，以及一张优先匹配 `cover.*` 的封面。JSON 优先于 XML/TXT，支持 ABS 的 authors/narrators/publishedYear 字段。本机编辑另存 `metadata.json`，同步的云端元数据另存 `cloud-metadata.json`，云端更新不覆盖本机编辑。

只缓存选用的封面和已识别元数据，每份最大 8 MiB；不把全部音频保存到磁盘。任意名称的 JSON/TXT 不会直接当作书籍属性解析。

官方参考：[目录结构](https://www.audiobookshelf.org/docs/documentation/libraries/book-library/directory-structure/)、[书籍元数据](https://github.com/audiobookshelf/audiobookshelf-docs/blob/master/docs/documentation/libraries/book-library/2.book-metadata.md)。

配置字段沿用已有配置系统，新增 `audiobook_cloud_enabled` 与 `audiobook_cloud_path`；本地来源继续用 `audiobook_root`。

## 本地来源（保留）

## 使用

1. 打开侧栏「有声书」→「服务」。
2. 启用服务，选择本地有声书目录，保存后点击「扫描本地书库」。目录可以使用已有音频 STRM 的目录，不经过 FUSE。
3. 每本书放在独立文件夹中，章节放在书籍文件夹内。保留原有 MP3、FLAC、M4A、M4B、AAC 支持，并增加 `.strm`，扩展名不区分大小写。
4. Audiobookshelf 客户端填写当前 Flowpan 的地址和 Flowpan 登录账号；连接地址与网页共用端口，无需新增容器端口。

容器使用已有媒体目录映射即可。把宿主机存放 STRM 的目录映射到容器可见的目录，在「书库目录」选择该**容器路径**。不要填写宿主机路径，也无需映射 `/dev/fuse`。

STRM 示例：每个文件只放一个 HTTP(S) 音频地址，支持 UTF-8 BOM 和结尾换行。

```text
http://FLOWPAN_HOST:8080/d/PICKCODE.m4b
```

使用项目生成的稳定 STRM 地址，不要把临时 CDN 签名直链当作长期索引地址。

## 扫描与请求

- 首次或指针内容变化时，ffprobe 读取远程音频信息，提取时长、编码、容器、音频大小与标签；远程探测最多并行 2 个，单次超时 20 秒。
- 指针内容指纹、元数据、章节、收听进度保存在配置目录的 `audiobook.db`。每次扫描只在本地读取并校验小型 STRM 文件；指针不变时不重新探测。改名、只改修改时间、服务重启后都复用已有结果。
- 指针地址变化时重新探测；探测失败不提交新快照，保留上一份书库。
- 本地 STRM 指针大小与远程音频大小分别保存，客户端不会把百余字节的指针误当作音频文件大小。
- 播放、下载、拖动进度才发出对应音频读取请求；Range、条件请求和响应状态由后端转发。下载整本 ZIP 时输出真实音频，不输出指针文本；STRM 整本 ZIP 采用顺序下载。
- 不建立音频整文件磁盘缓存，不复用 FUSE 内容缓存，也不复用其他播放器 UA 的签名直链。ffprobe 和播放请求统一使用 `Flowpan-Audiobookshelf/1.0`；浏览器登录 Cookie、Authorization 不会转发到音频源。

镜像运行层安装 `ffmpeg` 包以提供 ffprobe；这不是恢复原先独立的 FFmpeg 管理页面。

## 版本与验证边界

- 复用来源：相邻早期 `Flowpan-light` 的有声书包、服务配置、Audiobookshelf 接口及网页模块。原来源目录保持原样。
- 原兼容接口版本为 `2.35.1`，本次更新为 `2.37.2`。
- 官方版本依据：[v2.37.2 发布记录](https://github.com/advplyr/audiobookshelf/releases/tag/v2.37.2)、[该标签 package.json](https://github.com/advplyr/audiobookshelf/blob/v2.37.2/package.json)。
- 这里恢复的是 Flowpan 内的 Audiobookshelf **兼容接口**，不是安装完整官方 Node.js 服务。已验证接口、真实 ffprobe、本地 HTTP 音频、网页播放与断点读取；官方客户端设备和真实 115 音频端到端验证另行进行。

## 回归命令

在干净源码副本运行，避免把项目目录内历史打包副本纳入 Go 包枚举：

```powershell
go test ./...
go vet ./...
go build -buildvcs=false ./...
node --test tests/frontend/*.test.js
go test ./app/audiobook ./app/server -run 'STRM|RestoredVersion|CloseWaits' -count=1 -v
```

本次源码副本、哈希清单、差异、验证日志及回滚脚本在 `audiobookshelf-strm-20261029`，不包含运行账号配置。
