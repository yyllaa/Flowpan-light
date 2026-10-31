# Flowpan-light-core 商业授权设计（单机绑定 + 心跳租约）

## 结论

“绝对不被破解”不存在。只要客户拿到并控制可执行文件，就能通过调试、补丁或替换调用点绕过纯客户端校验。可落地的商业方案是：**服务端做最终裁决，客户端只持有不可伪造的设备私钥和服务端公钥；核心高价值能力通过短期租约（lease）开放**。离线宽限越长，双机互踢越不及时；要求严格互踢时必须在线。

Flowpan 当前已经有 Go HTTP 服务和登录中间件。授权应作为独立的 license-control-plane 接入，不把管理端密钥、对称签名密钥或“万能激活码”编译进 `flowpan.exe`。

## 推荐落地路线

### 方案 A：先用成熟托管服务（首发推荐）

- Cryptlex Hosted Floating：按 `per-machine` 租约，服务端按 lease 到期回收席位；客户端 SDK 负责 HTTPS、响应签名、加密本地存储、设备指纹、时钟篡改检测和周期同步。
- Keygen：机器关系（machine relationship）+ heartbeat policy；服务端可把没有心跳的设备判为 dead。
- LicenseSpring：在线 activation、浮动授权、设备转移和自建/托管控制面。

购买前确认：Go/Linux 支持、并发席位的“抢占/踢出”语义、数据驻留、价格、SDK 是否允许服务端自托管。不要把第三方 API 密钥放入客户端；客户端只嵌入供应商公钥或 SDK 的公开产品标识。

### 方案 B：自建授权服务（长期可控）

组件拆成两个独立部署单元：

1. `license-api`：公网 HTTPS，负责激活、续租、撤销、转移、后台管理和审计。
2. Flowpan 客户端：保存设备密钥，调用授权 API；业务服务每次敏感操作前检查当前 lease。

服务端推荐 PostgreSQL（单实例也可先用 SQLite，但要用事务和唯一约束），Redis 只做可丢失缓存，不作为授权真相源。所有“占用/踢出”操作在数据库事务内完成。

## 数据模型

```sql
licenses(
  id uuid primary key,
  key_hash bytea unique not null,       -- 只存 HMAC-SHA256，不存明文激活码
  product text not null,
  status text not null,                 -- active/suspended/revoked/expired
  expires_at timestamptz,
  max_devices int not null default 1,
  lease_ttl_seconds int not null default 90,
  policy_epoch bigint not null default 1,
  features jsonb not null default '{}'
);

activations(
  id uuid primary key,
  license_id uuid references licenses(id),
  device_pubkey bytea not null,
  device_key_hash bytea not null,
  fingerprint_hash bytea,               -- 仅风控信号，不作为唯一身份
  first_seen_at timestamptz not null,
  last_seen_at timestamptz not null,
  revoked_at timestamptz,
  unique(license_id, device_key_hash)
);

leases(
  id uuid primary key,
  license_id uuid references licenses(id),
  activation_id uuid references activations(id),
  generation bigint not null,
  status text not null,                 -- active/revoked/expired
  issued_at timestamptz not null,
  expires_at timestamptz not null,
  last_heartbeat_at timestamptz not null,
  client_version text,
  ip inet
);
create unique index one_active_lease_per_license
  on leases(license_id) where status = 'active';
```

单机一码使用 `max_devices=1`。如果需要“新设备登录后踢掉旧设备”，激活事务中锁定 license 行，撤销旧 activation/lease，递增 `policy_epoch`，再插入新 activation/lease；如果不允许转移，则返回 `409 DEVICE_BOUND`。

## 协议

### 激活

`POST /v1/activate`

```json
{
  "license_key": "FP-XXXX-XXXX-XXXX",
  "product": "flowpan-light-core",
  "client_version": "2026.10.22",
  "device_public_key": "base64url(ed25519 public key)",
  "fingerprint": "base64url(sha256(normalized signals))",
  "nonce": "random-32-bytes",
  "request_id": "uuid"
}
```

服务端只在 TLS 上接受请求；激活码先做格式校验，再计算 `HMAC-SHA256(server_secret, normalized_key)` 查库。成功后返回：`license_id`、`activation_id`、`lease_id`、`lease_expires_at`、feature entitlements，以及由服务端 Ed25519 私钥签名的 grant。客户端只内置 Ed25519 公钥并验证签名。

### 心跳

`POST /v1/heartbeat`，建议每 30 秒一次；租约 TTL 90 秒，客户端在 TTL 剩余 30 秒前续租。请求使用设备私钥签名：`method || path || timestamp || nonce || body_sha256`。服务端检查：时间窗（±90 秒）、nonce 未使用、签名、公钥对应 activation、lease 仍为当前 generation、license 未暂停/过期。

返回 `200` 时更新 `expires_at`；返回 `409 LEASE_REVOKED`、`410 LICENSE_EXPIRED` 或 `401 DEVICE_KEY_INVALID` 时，客户端立即停止新增任务并在 15 秒内让受保护 API 返回“授权已失效”。旧客户端即使保存了旧 grant，也无法通过 generation/lease_id 检查。

### 双机互踢

- 设备 A 激活并持有 lease A。
- 设备 B 使用同一激活码请求激活；事务撤销 lease A，递增 generation，签发 lease B。
- A 的下一次心跳返回 `LEASE_REVOKED`，客户端清理本地 lease 并锁住受保护功能。
- 若 B 没有完成激活（网络中断），事务必须回滚，A 不被误踢。
- 管理后台提供“撤销全部设备”“转移设备”“冻结授权”；所有操作写审计日志。

## 客户端密钥与本地存储

首次运行生成 Ed25519 密钥对。私钥使用 Windows DPAPI、macOS Keychain、Linux Secret Service/libsecret（或安装目录权限受控的 root-owned 文件）保存；不要把私钥、激活码明文写日志。机器指纹只用于异常检测和人工风控，不能用 MAC 地址、硬盘序列号等单一值做硬绑定，因为它们可变、可克隆且会误伤换硬件用户。

本地缓存只保存短期 grant 和最近一次服务端时间。启动先做本地签名/过期检查，再在线调用 heartbeat；严格互踢模式不提供长期离线宽限。若必须容忍断网，宽限建议不超过 10 分钟，并明确这段时间无法保证“立即踢出”。

## Flowpan 接入点（Go）

1. 新建 `app/license` 包：`Client.Activate`、`Client.Heartbeat`、`Client.Status`、`Client.RevokeLocal`，所有请求使用固定超时、重试上限和 request-id。
2. 在 `app/server/server.go` 的 `Serve` 启动阶段创建 license client；在 `handler()` 中把授权中间件放在业务路由前，但保留 `/api/license/status`、`/api/license/activate` 和健康检查为专用入口。
3. 给敏感路由加 `RequireEntitlement("core")`；不要只在前端隐藏按钮。
4. 心跳 goroutine 使用 `context.Context`，停止时取消；收到 `LEASE_REVOKED` 时通过内存状态机广播 `authorized=false`，所有写任务在入口再次检查。
5. 授权 API 的 URL、产品标识、服务端公钥作为构建配置注入；**私钥只在 license-api 部署环境存在**。
6. 测试覆盖：重复激活、并发激活、心跳续租、踢出旧设备、过期、撤销、系统休眠、时钟回拨、断网、数据库故障、重放 nonce 和错误签名。

## 不能依赖的“防破解”手段

- 把判断写成 `if licenseOK {}`、前端按钮隐藏、混淆、UPX、硬编码密钥：都能被补丁绕过。
- 仅用机器码或 MAC 地址：克隆、换硬件和虚拟机都会击穿或误伤。
- 只在启动时校验：运行中可杀掉校验线程或断网继续用。
- 把服务端签名私钥放进 exe：一旦提取，攻击者可以签发任意永久授权。

真正有效的组合是：服务端权威状态 + 短租约 + 每次敏感操作重新检查 + 设备私钥签名 + 签名响应 + 最小化离线窗口 + 审计与人工转移流程。这样不能保证“绝对不被破解”，但能把破解从改一个分支提升为持续对抗在线服务，并能在发现滥用后立即吊销。
