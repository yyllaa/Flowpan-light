# OpenList 网盘插件 0.1.1

安装 ZIP 并启用后，在账号中心选择 OpenList，填写服务地址、认证方式和根目录。多个 OpenList 实例、多个用户和同名 Flowpan 账号各自保存凭据与引用。根目录相对于 OpenList 用户的 base_path；服务地址保留反代路径前缀。

账号根目录设为 `/` 时，可浏览该用户有权访问的多个挂载目录。数据索引可按已授权目录扫描。支持多目录挂载的宿主可在“挂载配置”中选择同一账号，通过“新增目录”添加多个 FUSE 挂载；各目录独立保存配置、索引、缓存和上传暂存，共用原账号登录。重复选择相同目录会切换到已有配置，各挂载可独立启停，停用一个目录不停止其他目录。旧的单目录配置继续使用原配置和缓存。

支持：账号密码（含登录时两步验证码）或 Token；分页浏览、文件详情、目录密码；通过 OpenList 下载入口的 Range 读取和播放；有声书及 FUSE；建目录、改名、移动、复制、删除；流式上传及进度。权限以 OpenList 账号实际权限为准。单次批量改动最多 8 项，目录浏览每页最多 500 项，按上游目录排序显示；暂未接入搜索索引、分享转存和外部事件流。

要求包含 `storage.account-endpoint: 1` 和 `storage.path-refs: 1` 的 Flowpan 宿主。旧版宿主会在安装检查时提示更新。账号密码登录在服务明确返回 401 时尝试一次重新登录，校验身份后继续；Token 过期需更新 Token。两步验证会限制无人值守续期。

下载和播放使用 OpenList `/d` 入口，由 OpenList 按存储配置选择直链或代理；保留文件签名，不把账号 Token、密码放到播放 URL。未开启代理的存储无需额外开启代理。本版保留反代路径前缀和用户根目录，支持 Range 读取。外部存储驱动各自的限速、可写与复制能力由 OpenList 决定。

文件引用会跟随本插件发起的改名、移动和目录迁移并保存在 SQLite。通过其他客户端直接改名的文件需重新扫描。异步复制、移动按任务 ID 核验；未知写回执继续核验，避免重复操作。上传完整响应成功且大小核对后报告完成；恢复缺失回执时仅在服务提供匹配 SHA256 时自动确认，否则保留检查点等待核验，不重新上传。

构建：

```powershell
python plugins/storage/openlist/build.py --out output/storage-openlist-0.1.1.zip --go C:/Users/zztt/tools/go/bin/go.exe
npm run check:plugin-contract
```

真实容器验收使用 `FLOWPAN_OPENLIST_URL` 和本地私密夹具文件 `FLOWPAN_OPENLIST_SECRETS`，运行 `go test -v -run ^TestOpenListRealWASMContainer$ ./app/pluginstorage`。夹具文件保存 password/token，测试输出只记录结果，不输出凭据。完整宿主与 SDK 接入合同见项目 `docs/网盘插件接入.md`。
