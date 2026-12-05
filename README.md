# Flowpan-light

Flowpan-light 是网盘文件与媒体管理服务。支持 115 网盘、中国移动云盘（139）和插件网盘，提供多账号文件浏览、转存下载、自动整理、数据索引、媒体预览、内置 Emby 兼容服务、云盘挂载与有声书。

## 快速入口

| 想做什么 | 去哪里 |
| --- | --- |
| 在 Docker 或 NAS 上部署 | [部署指南](docs/deployment.md) |
| 配置账号、数据索引、媒体库、挂载与有声书 | [使用指南](docs/使用指南.md) |
| 在 MoviePilot 整理后刷新 Flowpan 媒体库 | [MoviePilot 变更通知](docs/使用指南.md#moviepilot-变更通知) |
| 更新主程序、备份数据或回退镜像 | [升级与维护](docs/maintenance.md) |
| 更新或回退后台 Web 界面 | [Web 更新指南](docs/web-update.md) |
| 安装、更新和管理插件 | [插件使用](docs/plugins.md) · [插件目录](plugins/README.md) |
| 查看外部 API、插件开发合同和 SDK | [文档目录](docs/README.md) |
| 下载 Web 更新包、插件与开发包 | [GitHub Releases](https://github.com/yyllaa/Flowpan-light/releases) |

主程序通过预构建的离线镜像交付。部署配置在 [deploy/](deploy/)，重建容器时沿用原来的 `/config` 映射。

## 仓库目录

- [docs/](docs/) — 用户指南、开发合同与历史记录。
- [deploy/](deploy/) — Compose 配置与环境变量示例。
- [plugins/](plugins/) — 插件市场目录、插件源码与示例。
- [sdk/plugins/](sdk/plugins/) — 可独立使用的插件 SDK 与合同。
- [tools/](tools/) — 插件模板导出与发布检查工具。
