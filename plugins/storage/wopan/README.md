# 联通云盘原生网盘插件

- 插件 ID 为 `storage-wopan`，网盘提供者为 `wopan`。版本与能力以 [manifest.json](manifest.json) 为准，变更见[更新日志](CHANGELOG.md)。
- 清单声明 `definition.network.proxy="direct"`，接口与宿主处理的文件传输均直连，不使用项目 HTTP 代理。
- 独立 WASM ZIP，不需要独立进程或镜像，不注册为默认插件源，也不自动启用。
- 安装并启用后，通过项目原生账号中心添加联通云盘账号；文件浏览、数据索引、有声书和上传任务使用同一来源及能力目录。

## 已实现的能力

| 能力 | 实现 |
| --- | --- |
| 登录 | 仅联通云盘扫码；PNG 二维码由宿主原生账号中心展示，凭据自动保存，无需手填 |
| 账号 | 远端稳定 UID、多账号隔离、加密保存、字段脱敏 |
| 续期 | 服务端登录失效后续期一次；新凭据持久保存，不改变原来源授权版本 |
| 文件 | 个人空间分页、文件信息、Range 读取、原始签名直链、建目录、重命名、删除至回收站、复制、移动 |
| FUSE | 可写挂载所需的删除、复制与移动能力均已接入；主程序需包含移动后引用与 inode 同步修复 |
| 分享 | 转存下载和智能助手共用短链、H5 两条规则。支持指定账号和目录，接收成功后同步返回回执 |
| 上传 | 宿主计算 SHA256；先秒传、未命中再按 8 MiB 分片流式上传；宿主进度和检查点 |

复制调用联通云盘个人空间的原生批量复制接口，目标为同一联通云盘账号下的目录，源文件和目录会保留。跨网盘复制仍由 Flowpan 的文件传输链路读取源文件并写入目标网盘，不会把联通云盘的原生复制接口当成跨网盘能力。家庭空间、CAS 和批量清理未开放。

## 智能助手转存

助手按 `storage.share_links` 将 `pan.wo.cn/s/…/` 短链和 `panservice.mail.wo.cn/h5/wocloudshare/` 的 H5 分享归到 `wopan`。只询问链接归属时，宿主在本地匹配规则。分享是否有效、提取码是否正确，要到插件查询分享详情时才能确认。

例如，粘贴分享后附上“只保存到联通云盘主号的 /测试，跳过整理”。助手核对账号与目录，经确认后调用 `share.resolve` 和 `share.save`，再查询宿主任务记录。联通的保存接口同步返回结果，回执不明确时先核对原任务和目录。

联通已实现建目录和移动。需要自动整理时，先完成该账号的整理配置，并将转存目录设在整理输出目录之外。磁力、ED2K 等离线任务需另选支持 `offline` 的网盘。接入细节见[插件分享接管与防护](../../../docs/插件分享接管与防护.md#联通云盘实例)。

## 安装

1. 使用包含本版网盘宿主扩展的 Flowpan（`StorageUploadStep.hash_algorithm/save_checkpoint`、multipart 上传及业务续期持久化）。旧版主程序需先更新。
2. 在插件管理导入与清单版本对应的 `storage-wopan-<版本>.zip` 并启用。
3. 在原生账号中心选择“联通云盘”，添加账号后点击“生成二维码”扫码登录。账号名称仅为显示名，可单独保存，无需填写 Token。
4. 在文件浏览选择该账号；数据索引和上传任务按该来源选择目录。

## 请求和上传行为

- 每页列表只读取该目录的一页，最多 500 条，不在插件中递归遍历或聚合全部页面。501 条文件的两页用 2 次正常列表请求。
- 文件 ID 保留列表 ID、FID 和父目录链，已有 FID 的取链不先重扫目录。签名查询字符串保持原样。
- 读取接口遇到 `9999` 最多退避重试一次；写入接口不因 `9999` 自动重放。写操作保留 800 ms 节奏。
- SHA256 由宿主读取本地文件计算；文件字节不会进入 JSON/WASM。分片表单由宿主生成 boundary 和 Content-Length。
- 秒传请求前先持久化检查点；分片请求前同样持久化。未知回执、保存检查点失败不自动改走全量上传，也不盲目重发。
- 秒传返回 `1009` 且回执未包含命中信号或文件标识时，间隔两秒完整核对两次目标目录。只有两次清单一致且都没有同名项目，才改用普通分片上传。请求超时、回执冲突、鉴权失败、配额不足及其他错误不触发该流程。恢复旧秒传检查点时不自动重发。
- 当前所给协议没有查询已接收分片的接口。回执丢失后的重试会要求核对远端，而不是声称已支持可靠断点续传。
- 秒传命中或末片上传成功后，先保存回执，核对目标目录、文件标识、名称和大小。目录暂未同步时最多追加三次只读核对。恢复这份检查点时只复查目录，不重发上传。目录仍未确认时保留错误。
- 插件更新或重新安装后仍可恢复旧版检查点。旧版 16 MiB 分片检查点继续按原分片边界续传，新任务使用 8 MiB 分片。

## 构建和测试

在 Flowpan 项目根目录运行：

```powershell
go test ./plugins/storage/wopan/... -count=1
go test ./app/service -run TestInteractionProviderShareUsesWopanManifestRules -count=1
go test ./app/pluginstorage -run TestWopanRealWASMShareResolveAndSave -count=1 -timeout=4m -v
go test ./app/server -run TestAgentDirectTransferPluginProviderContract -count=1
python tools/plugin_release.py check --plugin plugins/storage/wopan
$wopanVersion = (Get-Content -Raw -Encoding utf8 plugins/storage/wopan/manifest.json | ConvertFrom-Json).version
python plugins/storage/wopan/build.py --out "storage-wopan-$wopanVersion.zip"
```

构建前按[插件发布说明](../../../docs/plugin-release.md)准备与 SDK 对应的固定宿主镜像。`build.py` 临时构建 WASM，运行包仅包含 `manifest.json` 与 `plugin.wasm`。

## 协议来源和验证

`internal/wopan` 从用户提供的 `wopan-go-src/wopan` 机械复制，原文件哈希见 `upstream-sha256.json`。适配 Token 续期回调、扫码参数编码、只读重试；建目录和重命名保留错误且不重放未知结果，追加单页/账号/上传元数据桥接；原目录保持不变。

链接规则测试直接读取联通清单，覆盖短链、H5 参数筛选和停用后的处理。联通分享测试使用真实 WASM 和本地 TLS 模拟服务，校验分享详情与接收各一次、双账号隔离及未声明域名拦截。助手通用测试使用模拟网盘，覆盖插件发现、目标选择、确认、保存及回查。真实账号的线上验收需单独记录。历史联网分享查询记录见 `output/plugin-share-protection-20261112/VERIFICATION.txt`。
