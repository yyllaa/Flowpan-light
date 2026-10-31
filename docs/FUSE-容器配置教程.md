# FUSE 容器配置教程（即时应用版 · 2026-10-26）

## 固定约定

- 镜像标签：`flowpan-light-core:fuse-apply-2026.10.26`（Linux amd64）。
- 容器内 FUSE 挂载点固定：`/mnt/cloud`。网页显示为只读；容器启动会将旧配置中的其他挂载点统一到该路径。
- 宿主机父目录由你自选，以下用 `HOST_FUSE_DIR` 表示一个已存在的绝对目录，不是固定盘符或固定 NAS 路径。
- 宿主机实际网盘入口：`HOST_FUSE_DIR/cloud`。
- 云盘目录仍由网页选择。当前测试使用 `/音乐`，不是改成 `/test` 或根目录。

## 1. 1Panel 手动配置（不要求使用编排）

编辑 Flowpan 容器的目录映射。左侧均为宿主机路径，右侧均为容器路径：

```text
你选择的配置目录:/config
你选择的日志目录:/logs
你选择的媒体目录:/media
HOST_FUSE_DIR::rshared
```

1Panel 若分成多个字段：宿主机目录填真实绝对路径，容器目录填 `/mnt`，读写选“读写”，传播选 `rshared`。`rshared` 是传播选项，不是容器目录的一部分。不同版本界面的字段不同；界面未提供传播配置时，检查实际 Docker 挂载参数，不要将 `/mnt:rshared` 整段填进“容器目录”。

设备映射应是：

```text
/dev/fuse:/dev/fuse:rwm
```

它属于设备权限，不是云盘存放目录。选择设备映射、添加 `SYS_ADMIN`；AppArmor 阻止 FUSE 时再配置 `apparmor:unconfined`。已经使用“特权模式”的现有容器可保留原设置；特权模式权限更广，且不能代替目录传播设置。

端口保持你原来的映射，例如宿主机 `8088` 对应容器 `8080`，无需为了 FUSE 改端口。

更新目录绑定或设备参数之后，使用 1Panel 的更新/重建容器操作。仅重启程序不改变 Docker 绑定参数。

## 2. Flowpan 网页

打开 `http://服务器IP:你的端口/fuse`：

```text
115 网盘目录：/音乐（或你实际要挂载的目录）
本地挂载路径：/mnt/cloud（容器内固定）
启用 FUSE：开启
允许其他用户访问：供宿主机/其他容器使用时开启
允许写入：按需选择
```

点击“保存并应用”后立即启用、更换或关闭 FUSE，无需重启 Flowpan。变更挂载参数时仅重新挂载 FUSE；正在播放或有待提交上传时保留原挂载，请结束操作后重试。相同配置再次保存不重新挂载。非 root 挂载还需确保 `/etc/fuse.conf` 的 `user_allow_other` 已配置。

不要将宿主机目录直接覆盖到 `/mnt/cloud`。映射的是父目录 `/mnt`，FUSE 在其中的 `cloud` 子目录挂载。

## 3. 从旧版迁移（包括旧 `/cloud/cloud` 配置）

1. 备份已有 `/config` 并记下旧镜像标签。
2. 停止旧容器，确认旧 FUSE 已卸载；避免两个实例同时写相同配置。
3. 将父目录绑定的容器目标从旧 `/cloud` 改为 `/mnt`，传播设 `rshared`。
4. 导入新版镜像，选择本教程标签，保留原 `/config`、日志、媒体目录和端口，然后重建容器。
5. 新版自动统一容器内挂载点为 `/mnt/cloud`，云盘目录 `/音乐` 不变；旧版本快照仅在第一次升级时重新建立基线。
6. 宿主机入口仍是原父目录下的 `cloud`，不需要搬动云盘文件。

若宿主机提示 `Transport endpoint is not connected`，先确认挂载类型是 `fuse.flowpan`、旧进程已停止且该目标确实失效，再卸载那个精确的旧挂载点。不要删除整个宿主机父目录，也不要在有效挂载上递归清空。

## 4. 全量、增量、基线状态

- **全量同步**：只扫描当前选定的云盘目录，重新建立独立 FUSE 元数据基线，不下载媒体内容、不生成 STRM；成功后在原挂载中切换索引，无需重启。正在上传或存在待提交文件时先处理上传。
- **增量同步**：手动触发项目已有共享事件链路，复用事件解析、去重、定向增删及待处理队列；不触发 STRM 输出生成。STRM 消费需要的事件仍保留给它。
- **自动跟随**：仍使用项目现有事件增量调度；这里不增加第二个定时器。现有调度停用时可手动点“增量同步”。
- **基线已验证**：扫描结果通过根节点、ID、路径、父子关系及文件标识校验后，与完成版本、事件检查点在同一 SQL 事务提交。
- **旧快照**：升级第一次核验/重建；正常重启、打开页面、浏览目录不发起云盘扫描。
- **合法空目录**：快扫为空时仅用该目录的一次定向列表确认，真正为空也可建立有效基线，不会每次启动扫描空目录。
- **失败**：保留旧快照及恢复标记；显示“保留快照，待恢复”，不会把失败当作成功。可点全量重新恢复；挂载启动失败时也可通过全量尝试建立基线并挂载。

配置应用失败时恢复原配置并尝试恢复原挂载；页面显示实际错误，不把“只保存”当作成功。全量/增量仅在保存配置与活动挂载一致时执行。

## 5. 让其他容器读取

推荐将同一个宿主机父目录绑定给播放器等消费容器：

```text
HOST_FUSE_DIR:/flowpan:ro,rslave
```

播放器内网盘目录填：

```text
/flowpan/cloud
```

需要上传、改名、移动、删除等操作时，将消费容器绑定改为 `rw,rslave`，并在 Flowpan 开启“允许写入”。不要在消费容器再次启动一套 FUSE。

使用父目录 + `rslave`，可接收宿主机后续的挂载和卸载传播。直接绑定已挂载的 `cloud` 子目录只适合当前挂载，重挂后需要检查消费容器是否仍指向旧挂载。

## 6. 宿主机检查

将 `HOST_FUSE_DIR` 替换成你自己选择的真实绝对路径：

```sh
findmnt -T HOST_FUSE_DIR -o TARGET,FSTYPE,PROPAGATION
findmnt -T HOST_FUSE_DIR/cloud -o TARGET,FSTYPE,PROPAGATION
ls -lah HOST_FUSE_DIR/cloud
```

父目录所在挂载需支持 shared 传播。Flowpan 的 `/mnt` 绑定需为 `rshared`；实际子挂载应显示 `fuse.flowpan`。`private/rprivate` 不会把新的容器 FUSE 挂载传给宿主机。

如需将专用父目录设为独立共享挂载，由管理员先核实实际目录，再执行（不要操作磁盘根目录）：

```sh
HOST_FUSE_DIR="你选择的真实绝对目录"
mkdir -p "$HOST_FUSE_DIR"
mountpoint -q "$HOST_FUSE_DIR" || mount --bind "$HOST_FUSE_DIR" "$HOST_FUSE_DIR"
mount --make-rshared "$HOST_FUSE_DIR"
```

这类宿主机挂载设置的重启持久化由 NAS/Linux 自身配置负责。Docker Desktop 的 Windows 文件夹不等同于 NAS Linux FUSE 共享挂载。

## 7. `mkdir /mnt/cloud: file exists` 排查

新版在创建前区分普通文件、符号链接、有效挂载与失效挂载；不删除、不清空原路径。普通文件或非空目录会明确报错并保留原内容。有效挂载不会被重复覆盖。只有该精确挂载点出现 `ENOTCONN`，且 mountinfo 同时证明类型为 `fuse.flowpan`、来源为 `Flowpan-FUSE`、没有叠加挂载时，才尝试普通卸载并重新挂载；其他文件系统或上层路径不自动处理，卸载失败也不强制/懒卸载。

## 8. 配置包与回退

本目录的 compose.yaml 是可选的完整参考；手动使用 1Panel 时按第 1 节配置即可。没有 Cookie、Token、账号数据库、上传暂存或播放缓存。

回退：停止新版，使用保留的旧镜像；若需要恢复旧挂载点，恢复更新前 fuse.json 与对应 Docker 目录映射。新版数据库使用现有表，无破坏性表结构迁移；完成标记在 FUSE 自己的索引中，不写 STRM 库。

参考：[Docker 绑定传播](https://docs.docker.com/engine/storage/bind-mounts/#configure-bind-propagation)、[Docker 设备与能力](https://docs.docker.com/engine/containers/run/#runtime-privilege-and-linux-capabilities)。
