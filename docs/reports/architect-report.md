# MokkiNote（默栖）Phase 1 技术架构与旧库兼容审计报告

- **角色**：技术架构师（Technical Architect）
- **审计日期**：2026-11-22
- **只读审计目标**：
  - `c:\Users\auzasr\Documents\Projects\MokkiNote Project\old\mymemos`（最高优先级）
  - `c:\Users\auzasr\Documents\Projects\MokkiNote Project\old\chouchou`
- **架构红线声明**：
  1. 本阶段严格遵守只读隔离，未对 `old/mymemos` 与 `old/chouchou` 执行任何修改、格式化、构建或迁移写入操作。
  2. MokkiNote 为完全独立设计的系统，**不是 Memos 的分支**，严禁沿用 Memos 代码架构或数据库表结构作为新项目底座；全项目唯一允许的数据库为 **SQLite（+ SQLCipher 静态加密）**，不引入 PostgreSQL / MySQL / MongoDB / Redis 等外部数据库服务。

---

## 1. 核查范围、执行命令与真库缺失说明

### 1.1 实际执行的核查命令（只读）

| 核查目的 | 执行命令 / 操作 | 关键观测结果 |
|---|---|---|
| 检查 `old/` 中是否存在真实 SQLite 数据库文件 | `Get-ChildItem -LiteralPath "old" -Directory \| ForEach-Object { Get-ChildItem -LiteralPath $_.FullName -Recurse -File -ErrorAction SilentlyContinue \| Where-Object { $_.FullName -notmatch '\\(\.git\|node_modules)\\' -and $_.Extension -match '^\.(db\|sqlite\|sqlite3\|db3)$' } }` | 退出码 0，**输出为空**（未发现任何 `.db` / `.sqlite` / `.sqlite3` / `.db3` 文件）。 |
| 检查 `mokkinote/` 现状 | `Get-ChildItem -LiteralPath "mokkinote"` | 仅存在 `app.png` 与 `LICENSE`，无源码与数据库文件。 |
| 核查 Git 血缘与工作区状态 | `git -C "old\mymemos" rev-parse HEAD` / `git -C "old\chouchou" rev-parse HEAD` / `git -C "old\chouchou" merge-base dd55dba4 HEAD` / `git status --short` | `mymemos` HEAD=`dd55dba4`（在 Memos `0.29.1` release `5f194da7` 之上）；`chouchou` HEAD=`94404d06`，`merge-base` 恰好为 `dd55dba4`（`chouchou` 是直接基于 `mymemos` HEAD 继续演进的下游分支）；两仓库工作区均干净。 |
| 核查自定义提交与增量变更 | `git -C "old\mymemos" log 5f194da7..HEAD --oneline` / `git -C "old\mymemos" diff --stat 5f194da7..HEAD` / `git -C "old\chouchou" log --oneline -n 60` / `git -C "old\chouchou" diff --stat dd55dba4..HEAD -- store/ server/ proto/ internal/ cmd/ desktop/ go.mod` | 完整识别出 `mymemos` 相对上游 Memos 0.29.1 的全部定制提交，以及 `chouchou` 相对 `mymemos` 新增的 196 个文件改动。 |
| 核查迁移脚本与原型定义 | 列出并读取 `store/migration/sqlite/**/*.sql`、`LATEST.sql`、`proto/store/*.proto`、`proto/api/v1/*.proto`、`store/*.go`、`store/db/sqlite/*.go`、`server/**/*.go`、`desktop/windows/*` | 完成表结构、PRAGMA、序列化载荷、鉴权加密与桌面端宿主机制全量核对。 |

### 1.2 源码已确认 vs. 真库验证缺失清单

- **已从源码确认**：
  - `old/mymemos` 与 `old/chouchou` 的完整 SQLite DDL（`LATEST.sql` 与历史版本递增迁移脚本）、`store` 层 Go 结构体与 `protojson` 序列化规则、SQLite 驱动连接 PRAGMA、附件三模存储（`DATABASE`/`LOCAL`/`S3` 及 `EXTERNAL`）规则、2FA / AI 助手 / 念念 / 加密记账 / 私有主题 / Windows WebView2 客户端架构。
- **缺失的真库验证材料（待用户后续提供或进入导入测试阶段补充）**：
  1. **无真实 `.db` / `.sqlite` 文件**：无法实测用户生产库在 `system_setting.BASIC.schemaVersion` 中的实际版本号（是否可能是 `< 0.22.0` 的旧库或 `0.22.x ~ 0.28.x` 的中间版本）。
  2. **无法核验真实运行态数据脏值与分布**：例如 `memo.payload` / `user_setting.value` / `system_setting.value` 是否存在旧版/非标准 JSON 字段、`attachment` 在生产中实际占用的存储模式比例（`DATABASE` blob vs `LOCAL` 相对/绝对路径 vs `S3`）、是否存在 `foreign_keys(0)` 下遗留的孤儿记录（如孤立 `memo_relation`、`reaction`、`attachment`）。
  3. **无法核验加密密钥现场**：`old/mymemos` 的 2FA 密钥依赖 `system_setting` 中 `BASIC.secretKey`；`old/chouchou` 的加密记账与 AI 凭据依赖外部 `CHOUCHOU_MASTER_KEY_FILE`（JSON 密钥文件）。脱离这些材料仅凭 `.db` 文件无法解密相应密文。

---

## 2. `old/mymemos` 深度审计（最高优先级）

### 2.1 Git 血缘、整体架构与技术依赖

- **基线版本**：上游 `usememos/memos` v0.29.1（commit `5f194da7`），Go module 仍为 `github.com/usememos/memos`（`go 1.26.2`，见 `old/mymemos/go.mod`）。
- **核心后端栈**：
  - HTTP 服务：Echo v5（`github.com/labstack/echo/v5`）统一承载前端静态资源、`/file/*` 文件服务、`/rss`、`/api/v1/*`（`grpc-gateway/v2`）与 `/memos.api.v1.*`（`connectrpc.com/connect`），见 `old/mymemos/server/server.go` 与 `old/mymemos/server/router/api/v1/v1.go`。
  - 存储驱动：虽然保留了 `sqlite` / `mysql` / `postgres` 三套驱动，但 SQLite 使用纯 Go 驱动 `modernc.org/sqlite v1.50.0`。
  - 认证与安全：`github.com/golang-jwt/jwt/v5`（HS256 JWT）、`golang.org/x/crypto`（bcrypt 密码哈希 + HKDF）、`github.com/pquerna/otp`（TOTP 2FA）。
  - 媒体与 Markdown：`github.com/disintegration/imaging`（EXIF 剥离与缩略图）、`github.com/yuin/goldmark`、AWS SDK v2 S3 客户端。
- **前端栈**（`old/mymemos/web/package.json`）：React 19 + TypeScript 6 + Vite 8 + Tailwind CSS v4 + TanStack Query v5 + `@connectrpc/connect-web` + `react-markdown` / `mermaid` / `katex` / `leaflet`。

### 2.2 相对上游 Memos 0.29.1 的全部自定义提交

通过 `git -C "old\mymemos" log 5f194da7..HEAD --oneline` 核实，定制变更集中在以下 6 项：
1. **移除 MCP Server**（`2a4638b3`）：删除 `server/router/mcp/*` 及 `server.go` 中的 MCP 路由挂载。
2. **Markdown 链接内标签修复**（`a50ce09e`）：`internal/markdown/markdown.go` 修复链接文本内 `#tag` 误解析。
3. **双因素认证 2FA（TOTP + 恢复码）**（`a9c4a7c4` ~ `9ca7c0e1`）：
   - 新增 `internal/twofactor/twofactor.go`、`proto/store/user_setting.proto`（`TWO_FACTOR = 8`）、`proto/api/v1/user_service.proto`（5 个 `twoFactor*` RPC）、`proto/api/v1/auth_service.proto`（`PasswordCredentials` 增加 `totp_code` / `recovery_code`）、`server/router/api/v1/user_twofactor_service.go` 及限流器 `user_twofactor_ratelimit.go`。
   - 登录缺少 2FA 时特意返回 `codes.FailedPrecondition`（`"2fa_required"`），避免前端将 `Unauthenticated` 误判为触发 token refresh。
   - **默认关闭**（需用户主动启用，仅对密码登录生效，SSO 登录跳过 2FA）。
4. **AI 写作助手（SSE 流式对话）**（`5bcc1105` ~ `58194232`）：
   - `proto/store/instance_setting.proto` 增加 `AssistantConfig`（`enabled`, `provider_id`, `model`, `system_prompt`）；`proto/api/v1/ai_service.proto` 增加 `GetAssistantConfig`。
   - 新增 `POST /api/v1/ai/assist`（`server/router/api/v1/ai_assist_handler.go`）：内置强隔离提示词 `assistGuardPrompt` 且**不查询 `memo` 存储**，仅接收客户端传来的 `messages`（<=30条、单条<=8000字符）和当前 `draft`（<=20000字符）；单用户并发上限 2，请求超时 60s，通过 `internal/netguard/netguard.go` 做 SSRF 防护与安全 HTTP 客户端，仅支持 OpenAI 兼容流式接口（`internal/ai/chat/openai/`）。
   - 非管理员读取实例 `AI` 设置时隐藏 `system_prompt`（`31590b70`）。
5. **6 套自定义主题**（`6598c2a6`）：`web/src/themes/{ocean,forest,sakura,sunset,lavender,midnight}.css`（5 浅色 + 1 深色 OKLCH token），写入 `user_setting` 的 `GENERAL.theme`。
6. **品牌图标与设计文档**（`dd55dba4`、`docs/plans/2026-06-06-*`）：替换 favicon 与 PWA 图标。

### 2.3 SQLite 迁移体系与历史演进（`store/migration/sqlite/` & `store/migrator.go`）

- **连接与 PRAGMA 配置**（`old/mymemos/store/db/sqlite/sqlite.go`）：
  ```
  ?_pragma=foreign_keys(0)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=mmap_size(0)
  ```
  - **关键事实**：尽管 `memo_share` DDL 中声明了 `FOREIGN KEY`，但连接层**显式关闭了外键约束**（`foreign_keys(0)`），级联删除逻辑由 Go 代码 `store/db/sqlite/user_delete.go` 手工事务完成。
  - 同时注册了自定义标量函数 Unicode `LOWER`（`store/db/sqlite/functions.go`），用于 CEL 过滤器大小写不敏感匹配。
  - 默认 SQLite 文件路径（`internal/profile/profile.go`）：Windows 默认 `%ProgramData%\memos\memos_prod.db`（demo 为 `memos_demo.db`），Linux 默认 `/var/opt/memos` 或当前工作目录 `.`。
- **迁移版本机制**（`store/migrator.go`）：
  - **新库初始化**：`IsInitialized` 检查 `memo` 表是否存在；不存在则执行嵌入的 `migration/sqlite/LATEST.sql`，随后将 `GetCurrentSchemaVersion()` 写入 `system_setting` 表 `name='BASIC'` 的 JSON `schemaVersion` 字段。
  - **版本号计算规则**：按目录 `minorVersion` 与文件前缀 `NN__desc.sql` 计算为 `"{minorVersion}.{patchVersion+1}"`。在 `old/mymemos` 中最高迁移文件为 `0.28/00__user_identity.sql`，因此其 **SchemaVersion 为 `0.28.1`**。
  - **历史最低升级门槛**：`checkMinimumUpgradeVersion` 强制拒绝 `< 0.22.0`（或存在 `migration_history` 但 `system_setting.BASIC.schemaVersion` 为空）的老库直接升级，要求先升级到 `v0.25.3`。
- **关键历史演进轨迹（`0.2` ~ `0.28`）**：
  - `0.8`：引入 `migration_history` 与 `user.username`。
  - `0.22`：`system_setting` 接管 schema 版本；`resource` 增加 `storage_type`/`reference`/`payload` 并删除 `internal_path`/`external_link`；`memo` 增加 `payload` 并删除 `tag` 表（标签迁入 `memo.payload.tags`）。
  - `0.23`：`reaction_type` 枚举名迁移为 Emoji 字符。
  - `0.24`：删除 `memo.tags` 冗余列与旧索引；新增 `memo.pinned` 并从 `memo_organizer` 迁移置顶状态。
  - `0.25`：删除独立 `webhook` 表（迁入 `user_setting` 的 `WEBHOOKS`）。
  - `0.26`：`resource` 重命名为 `attachment`；删除 `memo_organizer` 表；`user.role` 由 `HOST` 迁移为 `ADMIN`。
  - `0.27`：删除 `activity` 表并将评论关联迁入 `inbox.message` JSON；补齐 `idp.uid`；新增 `memo_share` 表。
  - `0.28`：新增 `user_identity` 表（解耦外部 OAuth2 `extern_uid` 与本地 `user.username`）。

### 2.4 `old/mymemos` 全量 SQLite 表结构清单（`store/migration/sqlite/LATEST.sql`）

共 **11 张表**、**2 个显式辅助索引**（不含 `UNIQUE`/`PRIMARY KEY` 自动索引）：

| # | 表名 | 主键 | 字段与 SQLite 类型 / 约束 / 默认值 | 外键与显式索引 | 备注 / 业务语义 |
|---|---|---|---|---|---|
| 1 | `system_setting` | 无显式 PK（`UNIQUE(name)`） | `name TEXT NOT NULL`, `value TEXT NOT NULL`, `description TEXT NOT NULL DEFAULT ''` | 无 | `value` 存 `protojson` 字符串 |
| 2 | `user` | `id INTEGER PRIMARY KEY AUTOINCREMENT` | `created_ts BIGINT NOT NULL DEFAULT (strftime('%s','now'))`, `updated_ts BIGINT NOT NULL DEFAULT (strftime('%s','now'))`, `row_status TEXT NOT NULL CHECK(row_status IN ('NORMAL','ARCHIVED')) DEFAULT 'NORMAL'`, `username TEXT NOT NULL UNIQUE`, `role TEXT NOT NULL DEFAULT 'USER'`（代码枚举 `ADMIN`/`USER`）, `email TEXT NOT NULL DEFAULT ''`, `nickname TEXT NOT NULL DEFAULT ''`, `password_hash TEXT NOT NULL`（bcrypt）, `avatar_url TEXT NOT NULL DEFAULT ''`（多为 `data:image/*;base64,...`）, `description TEXT NOT NULL DEFAULT ''` | 无 | 无 `user` 自建索引 |
| 3 | `user_setting` | 无显式 PK（`UNIQUE(user_id, key)`） | `user_id INTEGER NOT NULL`, `key TEXT NOT NULL`, `value TEXT NOT NULL` | 无 | `value` 存 `protojson` 字符串 |
| 4 | `memo` | `id INTEGER PRIMARY KEY AUTOINCREMENT` | `uid TEXT NOT NULL UNIQUE`, `creator_id INTEGER NOT NULL`, `created_ts BIGINT NOT NULL DEFAULT ...`, `updated_ts BIGINT NOT NULL DEFAULT ...`, `row_status TEXT NOT NULL CHECK(row_status IN ('NORMAL','ARCHIVED')) DEFAULT 'NORMAL'`, `content TEXT NOT NULL DEFAULT ''`, `visibility TEXT NOT NULL CHECK(visibility IN ('PUBLIC','PROTECTED','PRIVATE')) DEFAULT 'PRIVATE'`, `pinned INTEGER NOT NULL CHECK(pinned IN (0,1)) DEFAULT 0`, `payload TEXT NOT NULL DEFAULT '{}'` | 无 | 评论也是 `memo` 行，靠 `memo_relation(type='COMMENT')` 关联父笔记 |
| 5 | `memo_relation` | 无显式 PK（`UNIQUE(memo_id, related_memo_id, type)`） | `memo_id INTEGER NOT NULL`, `related_memo_id INTEGER NOT NULL`, `type TEXT NOT NULL`（`REFERENCE` / `COMMENT`） | 无 | 0.26 之后未保留额外索引 |
| 6 | `attachment` | `id INTEGER PRIMARY KEY AUTOINCREMENT` | `uid TEXT NOT NULL UNIQUE`, `creator_id INTEGER NOT NULL`, `created_ts BIGINT NOT NULL DEFAULT ...`, `updated_ts BIGINT NOT NULL DEFAULT ...`, `filename TEXT NOT NULL DEFAULT ''`, `blob BLOB DEFAULT NULL`, `type TEXT NOT NULL DEFAULT ''`, `size INTEGER NOT NULL DEFAULT 0`, `memo_id INTEGER`（可空）, `storage_type TEXT NOT NULL DEFAULT ''`（`''` / `LOCAL` / `S3` / `EXTERNAL`）, `reference TEXT NOT NULL DEFAULT ''`, `payload TEXT NOT NULL DEFAULT '{}'` | 无 | `DATABASE` 模式下 `storage_type` 为空或未设，二进制存于 `blob`；`LOCAL` 存相对 `profile.Data` 路径 |
| 7 | `idp` | `id INTEGER PRIMARY KEY AUTOINCREMENT` | `uid TEXT NOT NULL UNIQUE`, `name TEXT NOT NULL`, `type TEXT NOT NULL`（`OAUTH2`）, `identifier_filter TEXT NOT NULL DEFAULT ''`, `config TEXT NOT NULL DEFAULT '{}'` | 无 | `config` 存 `IdentityProviderConfig` JSON |
| 8 | `inbox` | `id INTEGER PRIMARY KEY AUTOINCREMENT` | `created_ts BIGINT NOT NULL DEFAULT ...`, `sender_id INTEGER NOT NULL`, `receiver_id INTEGER NOT NULL`, `status TEXT NOT NULL`（`UNREAD` / `ARCHIVED`）, `message TEXT NOT NULL DEFAULT '{}'` | 无 | `message` 存 `InboxMessage` JSON |
| 9 | `reaction` | `id INTEGER PRIMARY KEY AUTOINCREMENT` | `created_ts BIGINT NOT NULL DEFAULT ...`, `creator_id INTEGER NOT NULL`, `content_id TEXT NOT NULL`（格式 `"memos/<uid>"`）, `reaction_type TEXT NOT NULL`（Emoji）, `UNIQUE(creator_id, content_id, reaction_type)` | 无 | — |
| 10 | `memo_share` | `id INTEGER PRIMARY KEY AUTOINCREMENT` | `uid TEXT NOT NULL UNIQUE`, `memo_id INTEGER NOT NULL`, `creator_id INTEGER NOT NULL`, `created_ts BIGINT NOT NULL DEFAULT ...`, `expires_ts BIGINT DEFAULT NULL` | `FOREIGN KEY (memo_id) REFERENCES memo(id) ON DELETE CASCADE`；索引 `idx_memo_share_memo_id(memo_id)` | 因 `foreign_keys(0)`，删除由 `user_delete.go` 等业务代码显式执行 |
| 11 | `user_identity` | `id INTEGER PRIMARY KEY AUTOINCREMENT` | `user_id INTEGER NOT NULL`, `provider TEXT NOT NULL`, `extern_uid TEXT NOT NULL`, `created_ts BIGINT NOT NULL DEFAULT ...`, `updated_ts BIGINT NOT NULL DEFAULT ...`, `UNIQUE(provider, extern_uid)`, `UNIQUE(user_id, provider)` | 索引 `idx_user_identity_user_id(user_id)` | 外部 SSO 身份绑定 |

> **表结构隐患注记**：`system_setting`、`user_setting`、`memo_relation` 在 `LATEST.sql` 中无显式 `PRIMARY KEY`；`memo` / `attachment` / `inbox` 等在 `0.26/02__drop_indexes.sql` 后缺少 `creator_id` / `memo_id` / `updated_ts` / `receiver_id` 索引（大库下需全表扫描）。

### 2.5 JSON / Protobuf 序列化载荷与加密凭证分析

所有 JSON 列均通过 Go `google.golang.org/protobuf/encoding/protojson` 读写（读取配置 `AllowPartial: true, DiscardUnknown: true`），Proto 字段默认序列化为 **camelCase JSON**：

1. **`system_setting.value`**（`proto/store/instance_setting.proto`）：
   - `BASIC`（`InstanceBasicSetting`）：`secretKey`（UUID，用于签发 JWT 以及 **HKDF 派生 2FA TOTP 加密密钥**）、`schemaVersion`。
   - `GENERAL`（`InstanceGeneralSetting`）：注册开关、密码登录开关、自定义脚本/样式、实例 Profile、周起始日等。
   - `STORAGE`（`InstanceStorageSetting`）：`storageType`（`DATABASE`/`LOCAL`/`S3`）、`filepathTemplate`（默认 `assets/{timestamp}_{uuid}_{filename}`）、`uploadSizeLimitMb`（默认 30）、`s3Config`（含明文 `accessKeyId` / `accessKeySecret`）。
   - `MEMO_RELATED`（`InstanceMemoRelatedSetting`）：`contentLengthLimit`（默认 8192）、`enableDoubleClickEdit`、`reactions`。
   - `TAGS`（`InstanceTagsSetting`）：`map<string, InstanceTagMetadata>`（正则 key -> `backgroundColor`, `blurContent`）。
   - `NOTIFICATION`（`InstanceNotificationSetting`）：`email` SMTP 配置（含明文 `smtpPassword`）。
   - `AI`（`InstanceAISetting`）：`providers[]`（`id`, `title`, `type`=`OPENAI`/`GEMINI`, `endpoint`, **明文 `apiKey`**）、`transcription`、`assistant`（`enabled`, `providerId`, `model`, `systemPrompt`）。
2. **`user_setting.value`**（`proto/store/user_setting.proto`）：
   - `GENERAL`：`locale`, `memoVisibility`, `theme`。
   - `SHORTCUTS`：`shortcuts[]`（`id`, `title`, `filter`）。
   - `WEBHOOKS`：`webhooks[]`（`id`, `title`, `url`）。
   - `REFRESH_TOKENS`：`refreshTokens[]`（`tokenId`, `expiresAt`, `createdAt`, `clientInfo`, `description`）。
   - `PERSONAL_ACCESS_TOKENS`：`tokens[]`（`tokenId`, `tokenHash` SHA-256, `description`, `expiresAt`, `createdAt`, `lastUsedAt`；SQLite 查询时使用 `json_each(json_extract(value, '$.tokens'))` 匹配）。
   - `TWO_FACTOR`（**定制新增**）：`enabled`, `secretCiphertext`（base64 字节）, `secretNonce`, `lastUsedTimeStep`, `recoveryCodes[]`（`codeHash` SHA-256, `used`）。
     - **密钥耦合风险**：TOTP `secretCiphertext` 使用 `HKDF-SHA256(ikm=system_setting.BASIC.secretKey, salt=nil, info="memos-2fa-totp-v1")` 派生的 AES-256-GCM 密钥加密。迁移若不连带读取 `BASIC.secretKey`，旧 2FA TOTP 密钥将无法解密。
3. **`memo.payload`**（`proto/store/memo.proto`）：
   - `property`（`hasLink`, `hasTaskList`, `hasCode`, `hasIncompleteTasks`, `title`）、`location`（`placeholder`, `latitude`, `longitude`）、`tags[]`。
4. **`attachment.payload`**（`proto/store/attachment.proto`）：
   - `s3Object`（内嵌一份 `s3Config` 快照、`key`、`lastPresignedTime`）、`motionMedia`（`family`=`APPLE_LIVE_PHOTO`/`ANDROID_MOTION_PHOTO`, `role`, `groupId`, `presentationTimestampUs`, `hasEmbeddedVideo`）。
5. **`idp.config`**（`proto/store/idp.proto`）：`oauth2Config`（含明文 `clientSecret`、`fieldMapping` 等）。
6. **`inbox.message`**（`proto/store/inbox.proto`）：`type`（`MEMO_COMMENT`/`MEMO_MENTION`）及 `memoId`/`relatedMemoId`。

### 2.6 附件存储机制与路径规则（`server/router/api/v1/attachment_service.go` & `server/router/fileserver/fileserver.go`）

- 上传入口会先校验文件名（禁路径穿越与首尾空格/点号）、对非 Android Motion Photo 的 EXIF 图像（JPEG/TIFF/WebP/HEIC/HEIF）通过 `imaging.Decode(..., AutoOrientation)` 重编码剥离 EXIF（PNG 无损重编码，其余重编码为 JPEG Q95），最大像素限制 `50_000_000`。
- 四种存储模式：
  1. `LOCAL`（默认）：按 `filepathTemplate` 展开 `{timestamp}/{year}/{month}/{day}/{hour}/{minute}/{second}/{uuid}/{filename}`，若文件冲突自动追加 `_{uid}`，写入 `profile.Data` 下对应路径，数据库 `reference` 存相对路径（正斜杠），`blob = NULL`。
  2. `DATABASE`（历史升级库常见）：`storage_type` 为空（或 `STORAGE_TYPE_UNSPECIFIED`），二进制直接存于 `attachment.blob`。
  3. `S3`：上传至 S3 并生成预签名 URL 写入 `reference`，对象 key 与配置快照写入 `payload.s3_object`（后台 `s3presign` runner 定期刷新签名）。
  4. `EXTERNAL`：仅存外部 URL 于 `reference`。
- 派生缓存：访问缩略图（`?thumbnail=true`）或动态照片（`?motion=true`）时，会在 `profile.Data/.thumbnail_cache/{uid}.jpeg` 与 `.motion_cache/{uid}.mp4` 生成本地缓存文件；删除附件时会同步清理原文件及派生缓存。

---

## 3. `old/chouchou` 深度审计与差异对比

### 3.1 血缘定位与整体架构

- `old/chouchou` **直接基于 `old/mymemos` HEAD（`dd55dba4`）继续开发**，保留了相同的 Go 1.26.2 + Echo v5 + ConnectRPC + gRPC-Gateway + React 19 / Vite 8 架构与核心 `memo` / `user` / `attachment` 表，但在其上新增了 **企业级/隐私安全强化模块**、**3 个全新业务域（念念日记、加密记账、私人背景主题）** 以及 **`desktop/` Windows 客户端**。
- `store/migration/sqlite/` 在 `0.28/` 目录新增 `01__crypto_keys.sql` ~ `04__theme_assets.sql`，因此 `chouchou` 的 **SQLite SchemaVersion 为 `0.28.5`**（同时额外维护 `BASELINE_0_27_5.sql`、`BASELINE_0_28_1.sql` ~ `BASELINE_0_28_4.sql` 与 `LATEST.sql`）。

### 3.2 `old/chouchou` 新增表结构（15 张表，总计 26 张表）

| 模块 | 新增表名 | 主键 / 约束 / 索引要点 | 数据与安全契约 |
|---|---|---|---|
| **密钥管理** | `crypto_key` | `PK(key_id)`；`UNIQUE(purpose, owner_id, key_id)`；`idx_crypto_key_owner(purpose, owner_id)` | 存储被主密钥（KEK）AES-GCM 包装的数据密钥（DEK）密文 `nonce`/`ciphertext` 及 `master_key_id` |
| **密钥管理** | `crypto_key_slot` | `PK(purpose, owner_id)`；`FK -> crypto_key(purpose, owner_id, active_key_id)` | 记录每个 `(purpose, owner_id)` 当前激活的 `active_key_id` |
| **AI 凭据** | `ai_credential` | `PK(provider_id)` | 替代 `InstanceAISetting` 中的明文 `apiKey`，存 `format_version`, `key_id`, `nonce`, `ciphertext` |
| **念念 (Niannian)** | `niannian_session` | `PK(id)`；`UNIQUE(id, owner_id)`；`idx_niannian_session_owner_time` | 用户私有 AI 日记会话 |
| **念念** | `niannian_message` | `PK(id)`；`UNIQUE(session_id, sequence)`；`UNIQUE(owner_id, session_id, client_message_id)`；`FK -> niannian_session ON DELETE CASCADE`；`idx_niannian_message_order` | `role IN ('user','assistant')`，`attachment_ids TEXT DEFAULT '[]'` |
| **念念** | `niannian_draft` | `PK(session_id)`；`FK ON DELETE CASCADE` | 草稿内容与乐观锁 `revision`、`confirmed_memo_id` |
| **念念** | `niannian_session_image` | `PK(session_id, attachment_id)`；`FK ON DELETE CASCADE` | 绑定到会话的私有图片索引 |
| **念念** | `niannian_confirmation` | `PK(id)`；`memo_id TEXT UNIQUE`；`UNIQUE(owner_id, session_id, draft_revision)` | 将草稿幂等提交为正式私有 `memo` 的状态机（`reserved` / `created`） |
| **念念** | `niannian_confirmation_image` | `PK(confirmation_id, attachment_id)`；`FK ON DELETE RESTRICT` | 确认引用保护 |
| **记账 (Ledger)** | `ledger_record` | `PK(owner_id, id)` | `payload BLOB` 为加密 JSON 信封，`revision INTEGER` 乐观锁 |
| **记账** | `ledger_tag` | `PK(owner_id, id)` | 同上，加密标签 |
| **记账** | `ledger_request` | `PK(owner_id, request_id)` | 写操作幂等请求日志（`kind`, `id`, `payload`, `revision`） |
| **记账** | `ledger_tombstone` | `PK(owner_id, kind, id)` | 墓碑记录，配合恢复/冲突保护 |
| **私有主题** | `user_theme` | `PK(owner_id)`；`CHECK` 约束 `fit` / `focal_x` / `focal_y` / `overlay` / `revision` | 用户个人背景排版参数及 `attachment_id` |
| **私有主题** | `theme_asset` | `PK(attachment_id)`；`size <= 10485760`；`idx_theme_asset_owner_expiry` | 私有主题背景图专用注册表，强约束仅限数据库存储 |

> **关键发现**：`chouchou` 在 `store/db/sqlite/sqlite.go` 中**依然设置 `foreign_keys(0)`**（虽然用 `SQLiteFileURI` 修复了路径特殊字符编码问题）。同时注意 `0.28` 迁移在 `niannian_*` 与 `crypto_key_slot` 中广泛使用了 `FOREIGN KEY ... ON DELETE CASCADE / RESTRICT`，在 SQLite `foreign_keys(0)` 下 DDL 外键仅作元数据存在，实际一致性完全依赖 `store/*.go` 事务代码保证。

### 3.3 `old/chouchou` 相对 `old/mymemos` 逐项功能与架构差异对比

| 维度 | `old/mymemos` | `old/chouchou` |
|---|---|---|
| **Schema 版本** | `0.28.1`（11 张表） | `0.28.5`（26 张表，含 `BASELINE_0_27_5` ~ `0_28_4` 结构基线） |
| **SQLite 启动预检与原子标记** | 无预检；`applyMigrations` 提交 DDL 后再单独写 `system_setting.BASIC` | 新增 `store/sqlite_preflight.go` 与 `cmd/memos db check`：先用 `mode=ro` 只读校验 `sqlite_master`、`table_xinfo`、`foreign_key_list`、`index_list` 与基线一致后再迁移；SQLite 下在同一事务内以 `json_set` 原子写入 `BASIC.schemaVersion` |
| **加密密钥体系与轮换** | 无独立加密体系（仅 2FA 用 `BASIC.secretKey` 派生密钥；AI/S3/SMTP 密钥明文存 JSON） | 新增 `internal/securedata/` + `server/security/`：外部主密钥文件 `CHOUCHOU_MASTER_KEY_FILE`（JSON 32B base64 KEK）封装每 `(purpose, owner_id)` 的 DEK（`crypto_key`/`crypto_key_slot`），AES-256-GCM + 严格二进制 AAD 绑定 `domain/version/purpose/owner_id/record_id/field/key_id`；新增离线命令 `cmd/memos keys rewrap`（`CHOUCHOU_CRYPTO_ROTATION_V1`） |
| **AI 模块与凭据保护** | 仅 `OPENAI`/`GEMINI` 语音转写与写作助手；`apiKey` 明文存于 `system_setting.AI` | 新增 `ANTHROPIC` 提供商；新增 `ai_credential` 表由 `CredentialService` 加密存储并自动 CAS 迁移旧明文 `apiKey`；`InstanceSetting` 暴露只读 `assistant_configured` / `transcription_configured` |
| **念念 (Niannian) 私有日记** | 无 | 新增 `NiannianService`（11 个 RPC）+ `POST /api/v1/niannian/sessions/*:stream`（支持 OpenAI/Anthropic/Gemini 多模态流式生成），图片通过 `AttachmentPayload.niannian_session_id` / `niannian_delete_claimed` 隔离，草稿幂等转为私有 `memo` |
| **加密记账 (Ledger)** | 无 | 新增 `LedgerService`（12 个 RPC）+ 加密备份 REST 接口（`GET/PUT/POST /api/v1/ledger/backup*`）；业务数据按 `owner_id` 使用 `ledger-field` DEK 全字段加密；备份文件采用 `PBKDF2-HMAC-SHA256`（600,000 次）+ AES-256-GCM（`internal/ledgerbackup/`）；金额以整数分 `amount_minor` 计算 |
| **私人背景主题** | 仅 6 套 CSS 主题 | 新增 `ThemeService`（5 个 RPC），支持上传个人背景图（<=10MB，强制存 `attachment.blob`，绝不落盘缩略图缓存），`AttachmentPayload.theme_image` + `theme_asset` 双重隔离，`fileserver` 强制 `Cache-Control: private, no-store` |
| **实例时区策略** | 无 | 新增 `GET/PUT /api/v1/instance/timezone`（`system_setting` `CHOUCHOU_TIMEZONE`，默认 `Asia/Shanghai`） |
| **HTTP 缓存与隐私防泄漏** | 普通附件/API 无统一 `no-store` | 新增 `privateCacheMiddleware` 及 `/api/v1/ledger/`、`/api/v1/theme`、`/api/v1/attachments` 强制 `Cache-Control: private, no-store` |
| **API 风格与认证** | ConnectRPC + gRPC-Gateway + 少量 Echo REST（`/file/*`, `/api/v1/sse`, `/api/v1/ai/assist`）；JWT Access (15m) + HttpOnly Refresh Cookie (`memos_refresh`, 30d) + PAT (`memos_pat_`) | 延续相同三通道混合风格，额外新增 3 个 gRPC/Connect 服务（`LedgerService`/`ThemeService`/`NiannianService`）与 3 组手写 Echo REST/SSE 路由（`niannian stream`、`instance/timezone`、`ledger/backup*`） |
| **桌面端 (`desktop/`)** | 无 | 新增 `desktop/windows`（`.NET 10` `net10.0-windows` WPF + `Microsoft.Web.WebView2 1.0.4191.47`）：**纯在线薄壳客户端**（非离线数据库客户端），Release 强制 HTTPS，禁用系统代理/自动填充/DevTools/HostObjects/ServiceWorker/HTTP 缓存（`WebViewCachePolicy`），每次连接在 `%LOCALAPPDATA%\Chouchou\Sessions\<guid>` 创建严格 ACL 隔离的 `InPrivate` 临时目录并做重解析点（ReparsePoint）检查与退出安全清理 |

---

## 4. 数据兼容策略要点与 MokkiNote 独立架构初评

### 4.1 `mymemos`（优先）与 `chouchou` 数据兼容策略要点

1. **导入总原则（只读快照 + WAL 一致性 + 幂等隔离）**：
   - 导入器只接收用户指定的旧库文件（只读复制快照，**绝不原地打开或写入原 `old/` 目录或用户原生产库**）。若原库处于 WAL 模式，必须提示用户先停止旧服务或连同 `-wal` / `-shm` 一起完整拷贝/先做只读一致快照，否则可能丢失未 checkpoint 的最新笔记。
   - 仅在完成“只读打开 -> 版本识别（区分 `<0.22`、`0.22~0.28.1` mymemos、`0.28.5` chouchou） -> 结构校验”后才进入字段映射，并对源记录 `(source_kind, source_table, source_pk_or_uid)` 建导入映射与幂等去重表，支持增量/重跑不重复导入。
2. **`old/mymemos` 完整数据兼容要点（Phase 1/2 最高优先级）**：
   - **核心实体映射**：将 `user`、`memo`（区分顶层笔记与 `memo_relation.type='COMMENT'` 的评论）、`memo_relation`（`REFERENCE`）、`memo_share`、`reaction`、`attachment`、`inbox`、`idp`、`user_identity` 映射至 MokkiNote 独立领域表。
   - **ProtoJSON 载荷无损提取与未知字段保留**：解析 `memo.payload`（tags、location、property）、`attachment.payload`（motion_media、s3_object）、`user_setting`（shortcuts、refresh_tokens、pats、webhooks、general）、`system_setting`（general/memo_related/tags/storage/ai）；对 MokkiNote 暂不直接使用的历史/未知字段（如旧 `idp`、`inbox` 或未识别 JSON 键）存入专门的 `legacy_import_metadata` / 扩展 JSON 列，做到**无损保留（Lossless）**。
   - **附件三模兼容**：
     - `DATABASE`（`blob != NULL`）：直接读出二进制流导入 MokkiNote 附件存储（落盘或入加密存储并计算 SHA-256 校验和）。
     - `LOCAL`：需用户同时提供旧 `data` 目录路径，解析 `reference`（注意历史遗留绝对路径与相对路径的兼容与路径穿越校验）。
     - `S3` / `EXTERNAL`：保留外部引用与 S3 对象元数据，在未联网/未配置迁移搬迁时标记为外部/待同步资产而非静默丢失。
   - **用户与 2FA 迁移边界（关键风险）**：
     - `user.password_hash`（bcrypt）可直接验证或平滑迁移；旧 `HOST` 角色若在 `<0.26` 库中存在需统一规范为管理员角色，并与 MokkiNote 首次初始化防并发抢注管理员机制明确交互边界（导入合并 vs 首次建库映射）。
     - `user_setting.TWO_FACTOR` 中的 `secretCiphertext` 依赖 `system_setting.BASIC.secretKey`（HKDF 派生解密）。迁移工具必须读取源库的 `BASIC.secretKey` 才能在导入时重加密为 MokkiNote 密钥格式；若源库丢失 `BASIC.secretKey`，须显式降级提示用户重绑 2FA（SHA-256 恢复码仍可保留）。
3. **`old/chouchou` 兼容策略要点**：
   - **核心兼容**：`chouchou` 的 `user`、`memo`、`attachment`（需按 `AttachmentPayload.theme_image` 与 `niannian_session_id` 过滤，避免把未确认的念念临时草稿图片或背景图混入普通笔记附件）、`memo_share`、`reaction`、`user_identity` 与 `mymemos` **完全同构**，可直接复用 `mymemos` 导入管线。
   - **扩展域按需隔离兼容**：`ledger_*`、`niannian_*`、`ai_credential`、`user_theme` 属于 `chouchou` 专有密文/业务表。由于解密依赖外部 `CHOUCHOU_MASTER_KEY_FILE`（或记账加密备份 `.json` + 用户口令），建议作为 **可选阶段性导入插件**：先识别并无损归档/跳过非核心扩展表，待用户确认 MokkiNote 是否纳入念念/记账/主题功能以及是否能提供 `CHOUCHOU_MASTER_KEY_FILE` 后，再决定解密迁移或导出还原。

### 4.2 MokkiNote 独立架构选型评估维度与关键技术风险

MokkiNote 定位为**独立设计、全项目仅 SQLite + SQLCipher、支持统一版本化 API 预留多端、服务端优先多设备同步、可选附件静态加密、Markdown 编辑器 + 传统层级思维导图持久化**的现代知识库系统。以下为架构选型关键评估维度与前置技术风险：

| 架构专题 | 选型评估维度 | 关键技术风险与架构约束 |
|---|---|---|
| **1. SQLite + SQLCipher 静态加密与 Go 驱动选型** | 1) 是否需要全库页级静态加密（SQLCipher 4 vs 仅应用层加密）；<br>2) 跨平台单二进制交付能力（Windows x64 / Linux amd64/arm64）；<br>3) CGO 依赖 vs 纯 Go 编译复杂度；<br>4) WAL 并发读写与 `busy_timeout`。 | **高风险**：`mymemos`/`chouchou` 使用的纯 Go 驱动 `modernc.org/sqlite` **不支持 SQLCipher**。若采用真 SQLCipher（页级 AES-256-CBC + HMAC-SHA512），Go 生态主流方案（如基于 CGO 的 `go-sqlcipher` 或封装官方 SQLCipher C 库）会引入 **CGO 交叉编译复杂度**（Windows 需 MinGW/MSVC 工具链，Linux 容器需静态链接或 glibc 对齐）。必须严格执行**密钥分离**：数据库页密钥（KEK/Passphrase）绝不写入库内；启动解锁/环境变量/密钥文件与内存清零需严谨设计。 |
| **2. 独立领域数据模型（严禁沿用 Memos 表结构）** | 1) 显式主键、外键（启用 `PRAGMA foreign_keys = ON`）与规范化索引；<br>2) 与具体序列化格式解耦的领域模型；<br>3) 单向版本化迁移机制（`schema_migrations` 表 + 校验和 + 备份）。 | 若不从零建模（如将评论、标签、思维导图、同步元数据都塞进 `memo.payload` JSON 大字段），会导致后续无法高效做服务端增量同步、图谱/导图节点检索与细粒度权限校验。建议核心表显式拆分：`users`、`auth_credentials` / `totp_factors`、`sessions`、`notes`、`tags` + `note_tags`、`note_links`、`attachments`、`mindmaps`、`mindmap_nodes`（或受控版本化文档）、`sync_log` / `tombstones`。 |
| **3. 统一版本化 API（预留 Web / Desktop / Mobile 多端）** | 1) **纯 REST/JSON + OpenAPI 3.1** vs **ConnectRPC/gRPC-Gateway 双协议栈**；<br>2) 流式传输（SSE）与大文件分片/断点上传；<br>3) API 版本演进策略（`/api/v1/...`，显式错误码契约）。 | `mymemos` 同时维护 ConnectRPC + gRPC-Gateway + 手写 Echo REST 三套入口，导致 `acl_config.go` 与手写中间件容易产生权限与缓存策略分叉（`chouchou` 在 `v1.go` 和各 handler 里不得不重复写认证和 `no-store`）。独立设计建议**收口为单一版本化 HTTP REST API（`/api/v1`）+ SSE 事件流**，由 OpenAPI 契约驱动多端类型生成，消除多网关分叉漏洞。 |
| **4. 服务端优先（Server-First）多设备同步** | 1) 增量拉取游标（单调递增 `sync_seq` + 软删除 `deleted_at` 墓碑）；<br>2) 乐观并发控制（`version` / `ETag` / `expected_revision`）；<br>3) 离线写队列幂等键（`client_mutation_id`）；<br>4) 客户端本地缓存策略与安全擦除。 | 多端并发编辑同一篇笔记或思维导图时，单纯 Last-Write-Wins（LWW）会导致静默覆盖丢数据。服务端必须对写操作强制 `expected_revision` 校验并返回 `409 Conflict`（返回服务端当前版本供客户端展示 diff/合并或创建冲突副本）；同时要处理**单机 SQLite 单写锁瓶颈**，避免长事务或大附件读写阻塞同步增量接口。 |
| **5. 可选附件静态加密与存储一致性** | 1) 落盘块级/流式 AEAD（如 AES-256-GCM / XChaCha20-Poly1305 分块加密，支持 HTTP `Range` 随机读取音视频）；<br>2) “明文 <-> 加密”开关切换时的存量平滑迁移与状态机；<br>3) 缩略图/媒体缓存泄漏风险。 | **核心风险**：若采用整文件单次 GCM 加密，音视频 `Range` 拖动播放将被迫整文件解密入内存引发 OOM；必须采用**分块 AEAD（带 chunk index AAD 防重排）**或明确限制大文件能力。此外，开启“附件静态加密”后，**绝不能像 `mymemos` 那样在磁盘留存明文 `.thumbnail_cache` / `.motion_cache`**，且需处理开启/关闭加密切换中途宕机时的状态机一致性和断点续迁。 |
| **6. Markdown 编辑器与传统层级思维导图持久化** | 1) **持久化结构**：规范化关系表 `mindmap_nodes(id, map_id, parent_id, sort_order, ...)` vs 单文档版本化树 JSON（含 `schema_version` + `revision`）；<br>2) 与 Markdown 笔记的关联模式（独立导图文档 vs 嵌入笔记引用 vs 大纲双向映射）；<br>3) 前端渲染选型（Canvas/SVG 自研 vs 轻量开源库）。 | **关键风险**：传统层级思维导图包含折叠态、节点样式、图标、备注、手动排序与可选坐标/布局提示，若直接强行“无损双向同步”为纯 Markdown 文本，极易在编辑 Markdown 时丢失导图元数据或破坏树结构。推荐采用**权威层级树 JSON（带 `schema_version` + 节点稳定 UUID + 乐观锁 `revision`）持久化 + 按需单向导入/导出 Markdown 大纲**；协同/多端并发时尽量避免整棵树盲目覆盖。 |
| **7. 首次管理员初始化与认证安全** | 1) 数据库层面防并发抢注（事务内串行锁 + 单例约束/引导令牌）；<br>2) 2FA（TOTP + 恢复码）独立密钥包装，不再与 JWT signing secret 耦合；<br>3) 多端会话撤销与 Token 轮换。 | `mymemos` 的 `CreateUserIfNoUsers` 仅靠进程内 `sync.Mutex`（`store/user.go:103`），依赖单进程假定；新架构应在 SQLite 唯一写事务内结合系统引导标志/单管理员约束，彻底杜绝并发抢注。 |

---

## 5. 待用户确认的架构决策问题（提交 @coordinator 汇总）

在进入 Phase 2 详细架构设计与编码前，以下问题需要与用户明确对齐：

1. **真实历史数据样本确认**：当前 `old/` 仅有源码无真实 `.db` 文件。用户后续是否会提供真实的 `mymemos`（或 `chouchou`）`.db` 数据库文件及对应 `data` 附件目录（以及 `chouchou` 的 `CHOUCHOU_MASTER_KEY_FILE`）用于兼容性实测与导入演练？
2. **SQLCipher 编译与交付约束**：在 Go 后端引入真 SQLCipher 静态加密大概率需要开启 **CGO**（Windows/Linux 交叉编译链路更复杂）。用户更倾向于 **“标准 SQLCipher CGO 构建（页级透明加密）”**，还是对纯 Go 无 CGO 构建有硬性要求？
3. **`old/chouchou` 专有功能取舍**：MokkiNote 首期（MVP）是否需要继承 `chouchou` 的**“念念（AI 日记工作流）”、“加密记账（Ledger）”或“私人背景图主题”**？还是仅将其作为历史数据可选兼容/归档，首期聚焦核心笔记 + 思维导图 + 同步 + 安全？
4. **Markdown 与思维导图的关系定位**：思维导图在产品形态上是作为**独立的文档类型**（可相互引用链接），还是作为**笔记内嵌块 / 同一份 Markdown 大纲的视图切换**？
5. **附件静态加密的默认策略与 Range 支持**：是否要求开启附件静态加密后仍支持大视频的 HTTP `Range` 流式拖动播放（决定是否必须设计分块 AEAD 加密格式）？

---
*本报告所有技术结论均核实自 `old/mymemos` 与 `old/chouchou` 源码与 Git 提交历史，未做未经验证的推断。*


---

## 6. Phase 2 总体设计与本地工具链实测记录（2026-11-22）

### 6.1 本地工具链只读实测命令与输出证据

在 Phase 2 选型前，在工作区根目录执行只读探测命令核实当前 Windows 开发机真实环境：

1. **工具链与编译器探测**：
   - 命令：`go version; go env CGO_ENABLED CC GOOS GOARCH; node -v; pnpm -v; python --version; rustc --version; sqlite3 --version; docker --version; git --version; where.exe gcc clang cl zig 2>$null; Test-Path "C:\msys64"; Test-Path "C:\mingw64"; Test-Path "C:\Program Files\LLVM"; Test-Path "C:\Program Files\Microsoft Visual Studio"`
   - 实测结果：
     - `go version go1.27.4 windows/amd64`（`CGO_ENABLED=0`，`CC=gcc`）
     - `node v26.13.1`、`npm 11.20.0`、`npx` 可用；`pnpm` 与 `corepack` 未安装
     - `Python 3.15.2`（内建 `sqlite3: 3.53.4`）
     - `rustc 1.100.0 (0ef1bc386 2026-11-09)`（`host: x86_64-pc-windows-msvc`）
     - `git version 2.56.1.windows.1`
     - `gcc` / `clang` / `g++` / `cl` / `zig` / `link` / `sqlite3` CLI / `docker` / `wsl` 均未就绪（`C:\Program Files (x86)\Microsoft Visual Studio\2022\BuildTools` 目录存在但未检测到 `cl.exe`）。
2. **结论对构建的影响**：
   - 本机已具备 Go 1.27.4 + Node v26.13.1，完全满足后端与前端设计基线；
   - 因 DEC-009 Q5 选定**标准 SQLCipher 4 CGO 绑定**，在进入 Phase 4 M1 编码编译前，须在本机安装 MSYS2 UCRT64 `mingw-w64-ucrt-x86_64-gcc`（并补齐 `pnpm` 或在前端兼容 `npm`），或在 Linux/Docker CI 环境下执行 CGO 交叉/容器编译。

### 6.2 Phase 2 交付文档与核心定稿摘要

本阶段严格遵循文件所有权完成两份核心设计文档（v1.0 Draft）与本报告追加记录：

1. **[ARCHITECTURE.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/ARCHITECTURE.md)**（v1.0 Draft）：
   - 确立 **Go 1.27 + `chi/v5` + 标准 SQLCipher 4 CGO + React 19 / Vite / Tailwind v4 / CodeMirror 6 / `openapi-typescript`** 独立技术栈，彻底摒弃旧版 ConnectRPC + gRPC-Gateway + Echo 三协议栈，统一收口为 **`/api/v1/*` REST + OpenAPI 3.1 + `/api/v1/sync/events` SSE**。
   - 完成分层架构图与首次初始化/2FA 时序图（`BEGIN IMMEDIATE` + `Setup Token` + `Argon2id` + TOTP 条件更新防重放）。
   - 冻结 **Server-First 多设备同步协议**（同事务写入 `sync_change_log.seq`、`expected_revision`/`If-Match` 触发 `409 Conflict` 返回服务端快照、7 日 `idempotency_records` 去重、90 日墓碑保留与 `410 SYNC_CURSOR_EXPIRED` 重建）。
   - 冻结 **可选附件 64 KiB 分块 AEAD 加密协议**（32B 文件头 `MOKKIENC`、`NoncePrefix(8B)||uint32(chunk_index)`、严格 AAD 绑定防篡改/互换、支持 HTTP `206 Range` 拖动播放，开启后禁磁盘明文缩略图）。
   - 明确 `old/mymemos` 三件套只读快照迁移引擎及 `mokkinote/app.png` 衍生目录规范（`assets/branding/` + `web/public/icons/`）。

2. **[DATABASE_SPEC.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/DATABASE_SPEC.md)**（v1.0 Draft）：
   - 冻结 SQLCipher 4 连接序列（`PRAGMA key`、`cipher_compatibility=4`、`cipher_page_size=4096`、`cipher_plaintext_header_size=0`、`cipher_memory_security=ON`、`SELECT count(*) FROM sqlite_master;` fail-closed 验真、`foreign_keys=ON`、`journal_mode=WAL`、`temp_store=MEMORY`、`mmap_size=0`），以及 `WritePool(MaxOpenConns=1)` + `ReadPool` + 无密钥只读 `LegacyImportPool` 三池分离。
   - 确立库外 `KEK_master` + `DEK_db` + `KEK_attach` + `RecoveryKey` 双路径解封与 `VACUUM INTO` 加密备份 + 离线 `PRAGMA rekey` 流程。
   - 输出完全独立于 Memos 的 **29 张规范化表 + 1 张 `notes_fts` FTS5 虚表 DDL**（包含简报指定的 27 张核心表，以及架构评估新增的 2 张一致性必备表 **`attachment_encryption_jobs`** 与 **`idempotency_records`**）。

### 6.3 面向团队的 Phase 3 交叉对齐提示

- **`@backend`**：`DATABASE_SPEC.md` 已在简报 27 表基础上新增 `attachment_encryption_jobs` 与 `idempotency_records` 及 `notes_fts` 虚表，所有实体主键采用 UUID `TEXT`、时间戳采用 UTC Unix 毫秒整数（`*_ms`），`API_SPEC.md` / `MIGRATION_SPEC.md` / `SECURITY.md` 请直接对齐上述表名与字段契约。
- **`@frontend`**：`ARCHITECTURE.md` 已冻结 `/api/v1` + OpenAPI 3.1 + SSE（`sync_hint`）及 `409 Conflict`（`REVISION_CONFLICT` + `server_revision` + `server_snapshot`）契约、`mindmaps` 独立树表与 `mindmap_note_links` 双向关联模型、以及 `web/public/icons/` 衍生图标路径。
- **`@qa`**：本机工具链实测未见 `gcc`/`pnpm`/`docker`，建议 `TEST_PLAN.md` 的 CI/本地质量门禁明确列出 CGO `gcc`（MSYS2/MinGW-w64 或 Linux CI）前置检查，并覆盖 `MIG-01`~`MIG-12`、`SEC-01`~`SEC-12` 与新表 `idempotency_records` / `attachment_encryption_jobs` 的故障注入验证。


---

## 7. Phase 4 M2 架构合规抽检与容器化基线（2026-11-22）

### 7.1 M1 实现只读合规抽检清单

严格按照只读原则抽查了 M1 后端与前端核心安全/协议实现：
- 后端：`internal/config/config.go`、`internal/crypto/{envelope,chunked_aead,password}.go`、`internal/db/sqlcipher.go`、`internal/auth/{bootstrap,service}.go`、`internal/httpapi/{middleware,router}.go`、`cmd/mokkinote/main.go`、`go.mod`
- 前端：`web/src/api/client.ts`、`web/src/stores/authStore.ts`、`web/src/pages/{LoginPage,BootstrapPage}.tsx`、`web/package.json`

#### 合规核验结论（与 `ARCHITECTURE.md` / `DATABASE_SPEC.md` / `SECURITY.md` 对照）

| 检查域 | 实查代码证据 | 核验状态 |
|---|---|---|
| **S1 物理密钥/数据隔离与权限** | `internal/crypto/envelope.go` (`LoadMasterKey` 校验 `isSubPath(absData, absKey)` 报错 `ErrMasterKeyCoLocated`，POSIX 校验 `0600`)；`internal/config/config.go` 默认 `key-manifest.json` 置于 `DataDir` 同级 `keys/` 目录 | **符合** |
| **S1/S4/S6 密钥信封与子密钥域分离** | `internal/crypto/envelope.go` (`UnlockedKeys`)：`TOTPKey` 由 `KEKAttach` HKDF 派生（`rewrap-kek`/`recover`/`rekey-db` 不破坏既有 2FA 密文）；`JWTSigningKey` 与 `MediaTicketKey` 由 `DEKDB + KeyID` HKDF 派生（`rekey-db` 自动轮换签名密钥）；`UnlockedKeys.Zero()` 内存清零 | **符合** |
| **S3/S5/S16 SQLCipher 双池与 Fail-Closed** | `internal/db/sqlcipher.go`：非空库采用 `mode=rw` 防误新建/截断；`ConnectHook` 首句执行 `SELECT count(*) FROM sqlite_master;` 验真后再配置 WAL/`foreign_keys=ON`/`temp_store=MEMORY`/`mmap_size=0`；`WritePool(MaxOpenConns=1)` + `WithWriteTx` (`BEGIN IMMEDIATE`) + `ReadPool` (`query_only=ON`)；`OpenLegacyReadOnly` 严格 `mode=ro` + `query_only=ON`；`BackupEncrypted` 执行 `VACUUM INTO` 并校验非明文魔数 | **符合** |
| **S10 分块 AEAD** | `internal/crypto/chunked_aead.go`：32B `MOKKIENC` 头、64 KiB 分块、`NoncePrefix(8B)||uint32(idx)`、AAD 绑定 `attachmentId\|ownerId\|keyVer\|chunkIdx\|isFinal`，支持 O(1) `Range` 随机定位解密 | **符合** |
| **S12/M4 防抢注与传输保护** | `internal/auth/bootstrap.go` (`InitAdmin`)：Argon2id（`t=3,m=65536,p=4`）在写锁外计算；`BEGIN IMMEDIATE` + `UPDATE instance_bootstrap SET initialized=1 ... WHERE singleton=1 AND initialized=0` 原子声明；`IsSecureOrLoopback` 阻断非 HTTPS 非 Loopback 远端明文下发 `RecoveryKey` | **符合** |
| **S13/S14/M2/M8 认证与限流** | `internal/config/config.go` (`ResolveClientIP` 仅信任 `TRUSTED_PROXIES` 且右向左解析 XFF)；`internal/httpapi/middleware.go` 强制 `no-store`/`no-referrer`/`X-Frame-Options: DENY`、`RedactQuerySecrets` 日志遮蔽、`RequireCookieCSRF`（`X-Requested-With: MokkiNote` + Origin/Referer）、`RequireJWTOnly` 屏蔽 PAT；`web/src/api/client.ts` 纯内存 Access Token、`BroadcastChannel("mokkinote_auth")`、`privateSessionSignal` 登出强中断、401 单飞刷新与 `428` 免刷新 | **符合** |

#### 抽检发现的跨层契约与架构隐患（已同步通知 `@backend` / `@frontend` / `@coordinator`）

1. **【高优先级契约不一致】`POST /api/v1/auth/2fa/verify` 请求字段不匹配（阻碍真实浏览器 2FA 登录闭环）**：
   - `web/src/pages/LoginPage.tsx`（L117-120）与 `web/src/api/client.ts`（L99-103, L434-439）提交 `{ challengeToken, totpCode }` 或 `{ challengeToken, recoveryCode }`；
   - `internal/httpapi/router.go`（L231-254 `handleVerifyTwoFactor`）仅反序列化 `req.Code`（`json:"code"`），未读取 `totpCode` / `recoveryCode`；
   - **修复建议**：`@backend` 在 `handleVerifyTwoFactor` 兼容接收 `totpCode`/`recoveryCode` 作为 `code` 回退，或 `@frontend` 对齐 `API_SPEC.md` §2.1 与 `openapi.yaml` 契约发送 `{ code, method }` + `Authorization: Bearer <challengeToken>`（推荐后端兼容 + 前端对齐）。
2. **【部署衔接项】HTTP 路由尚未挂载前端静态产物 `web/dist`**：
   - `internal/httpapi/router.go`（`buildRouter` L40-98）当前仅挂载 `/healthz` 与 `/api/v1/*`，尚无 SPA 静态文件或 `embed.FS` 路由；
   - 已在 `Dockerfile` Stage 3 将 `web/dist` 拷贝至 `/app/web/dist`，待 `@backend` 在 M2/M4 增加静态托管（或由 Compose 中 Caddy/Nginx 反代托管 `/app/web/dist`）。
3. **【边缘鲁棒性提示】首次初始化前重启容器会清空内存 `pendingRecoveryKey`**：
   - `cmd/mokkinote/main.go`（L162-184）在服务启动阶段即调用 `BootstrapManifest` 生成 `key-manifest.json` 并将 `RecoveryKey` 暂存内存。若管理员在调用 `/api/v1/bootstrap/init` **之前**重启容器，重启后 `loadOrBootstrapKeys` 会走 `manifestExists` 分支（`pendingRecoveryKey = ""`），导致后续 `/bootstrap/init` 返回 `recoveryKey: ""`（仅有 `recoveryKeyFingerprint`）。建议在 M2/M3 优化为：`initialized=0` 且重启时允许通过 `bootstrap/init` 原子重新生成 `key-manifest.json`（因尚无业务数据）或受控提示重签发恢复密钥。

---

### 7.2 生产自托管容器化与配置基线

已完成以下 3 份独立部署基线文件：
1. **[Dockerfile](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/Dockerfile)**：
   - **Stage 1 (`node:22-bookworm-slim`)**：基于 `web/package-lock.json` 执行 `npm ci --no-audit --no-fund && npm run build` 产出 `/src/web/dist`；
   - **Stage 2 (`golang:1.27-bookworm`)**：`CGO_ENABLED=1 GOOS=linux go build -tags "sqlite_fts5" -trimpath -ldflags="-s -w"` 编译完整 SQLCipher 4 + FTS5 二进制；
   - **Stage 3 (`debian:bookworm-slim`)**：创建非 root 系统用户 `mokki`（`10001:10001`），目录权限 `0700` 严格隔离 `/var/lib/mokkinote/db`、`/var/lib/mokkinote/attachments` 与 `/etc/mokkinote/keys`，内置 `/healthz` `HEALTHCHECK`。
2. **[docker-compose.yml](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docker-compose.yml)**：
   - 物理分离 `./data/db`、`./data/attachments`、`./keys` 与只读 `./secrets/master.key:ro`（满足 S1）；
   - 加固容器运行时（`read_only: true`、`cap_drop: [ALL]`、`no-new-privileges:true`、`tmpfs /tmp`）；
   - 宿主机默认仅绑定 `127.0.0.1:8080:8080`，附带 Caddy 与 Nginx HTTPS 反向代理及 SSE/Range 配置示例。
3. **[.env.example](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/.env.example)**：
   - 完整记录全部 `MOKKINOTE_*` 变量与安全默认值（零真实密钥）。


---

## 8. Phase 5-6 最终独立架构与交付规范签核（2026-11-23）

### 8.1 独立架构与依赖红线复核

对全仓（`mokkinote/go.mod`、`mokkinote/web/package.json`、`mokkinote/internal/`、`mokkinote/cmd/`、`mokkinote/web/src/`、`mokkinote/tests/`）执行静态扫描与只读审计：

1. **数据库引擎单一性**：`mokkinote/go.mod` 仅引入 `github.com/mutecomm/go-sqlcipher/v4 v4.4.2`（SQLite + SQLCipher 4），全仓零 PostgreSQL / MySQL / MongoDB / Redis 依赖。
2. **零上游 Memos 代码复制与零旧栈残留**：Python 正则扫描 `mokkinote/internal`、`mokkinote/cmd`、`mokkinote/web/src`、`mokkinote/tests` 全部 `.go`/`.ts`/`.tsx` 源码，针对 `usememos|connectrpc|modernc\.org|lib/pq|pgx|go-sql-driver|go-redis|mongo-driver|labstack/echo|google\.golang\.org/grpc` 的命中数为 **`[]`（0 命中）**。
3. **只读隔离与品牌资源完整性**：`git -C "old/mymemos" status --short`、`git -C "old/chouchou" status --short` 均为空；`mokkinote/app.png` SHA-256 保持 `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A`。

### 8.2 统一版本化 `/api/v1` REST + SSE 多端扩展就绪度复核

核查 `internal/httpapi/router.go`、`internal/config/config.go` 与 `docs/openapi.yaml`：
- **单协议收口完成**：全部 M1–M3 能力统一收敛在 `/healthz` 与 `/api/v1/*`（含认证/2FA/PAT/会话、笔记/评论/双链/标签/防窥/分享/日历/FTS5 搜索、附件分片上传/`media-ticket`/`206 Range`/静态加密状态机、传统层级思维导图 Schema v1、增量同步 `/sync/changes` + 用户隔离 SSE `/sync/events`、5 步旧库迁移向导），无多网关权限分叉。
- **未来多端（Windows / macOS / Android / iOS / CLI）就绪**：请求响应统一 `camelCase` JSON 信封与 RFC 3339 UTC 毫秒时间戳；`clientType` 与 `X-Client-Type` 显式区分 `web|pwa`（`mokki_refresh` `HttpOnly` Cookie）与原生/CLI（Body `refreshToken` 轮换 + PAT）；所有高危操作（改密、2FA 变更、PAT 创建/吊销、附件加密开关、历史迁移）受 `RequireJWTOnly` 强制隔离；所有可变实体具备 `If-Match`/`expectedRevision`（`409 REVISION_CONFLICT`）与 `Idempotency-Key` 幂等保障。

### 8.3 容器化部署基线与源码路径一致性核查

核查时 `mokkinote/docs/DEPLOYMENT.md` 与 `mokkinote/docs/BACKUP_RESTORE.md` 尚未落盘（由 `@backend` 同步编写中），因此直接以 `cmd/mokkinote/main.go`、`internal/config/config.go`、`internal/attachments/service.go` 源码与 `Dockerfile`、`docker-compose.yml`、`.env.example` 逐项比对：

1. **已对齐项**：
   - `Dockerfile` 设定 `WORKDIR /app` 并将构建产物拷贝至 `/app/web/dist`，与 `cmd/mokkinote/main.go`（L151-156：`MOKKINOTE_STATIC_DIR` 缺省探测 `./web/dist`）及 `internal/httpapi/router.go`（L267-294：`handleSPAStatic`）直接开箱兼容。
   - `MOKKINOTE_MANIFEST_PATH=/etc/mokkinote/keys/key-manifest.json` 与 `MOKKINOTE_MASTER_KEY_FILE=/run/secrets/master.key:ro` 均物理隔离在 `MOKKINOTE_DATA_DIR` 之外，严格满足 S1 要求。
2. **路径对齐完成（依 `#80` 调度已即时修订 `Dockerfile`、`docker-compose.yml` 与 `.env.example`）**：
   - `internal/attachments/service.go`（L115）与 `cmd/mokkinote/main.go`（L145）将附件落盘根目录派生为 `filepath.Join(cfg.DataDir, "attachments")`，将迁移临时目录派生为 `filepath.Join(cfg.DataDir, "tmp")`。
   - 初版抽检时发现 `Dockerfile`/`docker-compose.yml` 将 `MOKKINOTE_DATA_DIR` 设为 `/var/lib/mokkinote/db` 会导致 `./data/attachments` 挂载卷未被使用；已按 `#80` 指示同步修订：
     - `Dockerfile` 与 `docker-compose.yml` 统一设为 `MOKKINOTE_DATA_DIR=/var/lib/mokkinote` + `MOKKINOTE_DB_PATH=/var/lib/mokkinote/db/mokkinote.db` + `MOKKINOTE_STATIC_DIR=/app/web/dist`，并分别挂载 `./data/db:/var/lib/mokkinote/db:rw`、`./data/attachments:/var/lib/mokkinote/attachments:rw`、`./data/tmp:/var/lib/mokkinote/tmp:rw`（适配 `read_only: true` 根文件系统），同时确保 `/etc/mokkinote/keys` 与 `/run/secrets/master.key:ro` 均严格位于 `MOKKINOTE_DATA_DIR` 之外（符合 S1）。
     - `.env.example` 同步更新为 `MOKKINOTE_DATA_DIR=./data`、`MOKKINOTE_DB_PATH=./data/db/mokkinote.db`、`MOKKINOTE_STATIC_DIR=./web/dist`。
3. **未实跑项诚实记录**：当前 Windows 宿主机未安装 `docker` CLI，未在本地执行 `docker build` / `docker compose up` 容器构建实测，需在具备 Docker Engine 的 Linux/CI 环境完成容器镜像构建与启动烟测。

### 8.4 架构师最终签核结论

- **结论**：**通过 Phase 5-6 独立架构、多端扩展性与部署基线签核（Approved；容器构建烟测待 Linux/CI Docker Engine 环境补执行）**。
- MokkiNote 核心数据库模型、密码学信封、SQLCipher 4 页级加密、分块 AEAD、Server-First 多设备同步、统一 `/api/v1` REST + SSE 契约、5 步无损只读迁移设计及自托管容器卷映射基线已全部对齐并符合 `ARCHITECTURE.md`、`DATABASE_SPEC.md`、`API_SPEC.md` 与 `SECURITY.md`。


---

## 9. MokkiNote v1.1.0「念念」架构、SSRF `netguard` 与 `KEK_attach` 加密规范（2026-11-24）

### 9.1 独立数据库扩展（`0002_niannian.sql`）

严格独立于 `old/chouchou`（严禁复制旧库表结构或旧 `HKDF(BASIC.secretKey)` 密钥派生），在 [0002_niannian.sql](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/internal/db/migrations/0002_niannian.sql) 新增 **5 张规范化表**（与 `0001_init.sql` 合并共 **35 张表**），全部采用 UUID `TEXT` 主键、UTC Unix 毫秒 `*_ms`、`snake_case` 列名与 `PRAGMA foreign_keys = ON`：

1. **`ai_providers`**：BYOK 多模态 AI 供应商配置（`provider_type` 限定 `'openai_compatible'|'anthropic'|'gemini'`、`base_url`、`api_key_nonce`、`api_key_ciphertext`、`api_key_version`、`api_key_hint`、`chat_model`、`vision_model`、`stt_model`、`enabled`、`is_default`、`created_by`），并由局部唯一索引 `idx_ai_providers_single_default` 保证全库至多 1 个默认供应商。
2. **`niannian_settings`**：每用户独立设置（`user_id` PK FK `users(id) ON DELETE CASCADE`、`companion_name` 默认 `'小念'`、`persona_prompt`、`auto_extract_memories`、`particle_density` `'low'|'medium'|'high'`）。
3. **`niannian_moments`**：照片/对话时刻主表（`owner_id`、`attachment_id` FK `attachments(id) ON DELETE SET NULL`、`moment_date` `YYYY-MM-DD`、`status` `'chatting'|'diary_ready'|'saved'`、`diary_title`/`diary_content`/`diary_revision`、`saved_note_id` FK `notes(id) ON DELETE SET NULL`、`save_idempotency_key` `UNIQUE`、`revision` 乐观锁、`deleted_at_ms` 软删除）。
4. **`niannian_messages`**：时刻内对话流（`moment_id` FK `CASCADE`、`owner_id` FK `CASCADE`、`seq >= 1`、`role` `'user'|'assistant'`、`input_mode` `'text'|'voice'|'photo_greeting'`、`client_message_id`，显式约束 `UNIQUE(moment_id, seq)` 与 `UNIQUE(owner_id, moment_id, client_message_id)`）。
5. **`niannian_memories`**：«小念记得» 可溯源长期记忆（`owner_id` FK `CASCADE`、`content`、`source_type` `'auto_extracted'|'user_manual'`、`source_moment_id` FK `niannian_moments(id) ON DELETE SET NULL`、`source_quote`、`deleted_at_ms`）。

- **本地迁移脚本实测验证**：使用 Python 3.15.2 内置 `sqlite3`（3.53.4）在 `:memory:` 库开启 `PRAGMA foreign_keys = ON`，依次在独立 `BEGIN IMMEDIATE ... COMMIT` 事务内执行 `0001_init.sql` 与 `0002_niannian.sql`，实测 `total_tables=35`，演练 `ai_providers` 单默认约束、`niannian_moments` 空/非空幂等键、`niannian_messages` 多条 `NULL client_message_id`、`ON DELETE SET NULL` 与 `ON DELETE CASCADE` 后，`PRAGMA foreign_key_check = []`、`PRAGMA integrity_check = [('ok',)]`（`ALL_0002_CHECKS_PASSED`）。

---

### 9.2 SSRF `netguard` 强制安全规范（DEC-014 N1）

针对管理员配置的 BYOK 外部 `baseUrl`（覆盖保存校验、`/api/v1/admin/ai/providers/{providerId}/test`、对话/看图、日记生成与 Whisper `/transcribe` 全链路）：

1. **拨号层强制拦截（防 DNS Rebinding）**：禁止仅在保存时做一次 `net.LookupIP` 了事。所有外发 HTTP 请求必须通过定制 `net.Dialer.Control`（或 `http.Transport.DialContext` 先解析后校验并直接拨号该已验真 IP），在 TCP 连接建立前校验目标 IP：
   - 严格拦截回环地址（`127.0.0.0/8`、`::1/128`）、RFC 1918 私网（`10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`）、ULA 私网（`fc00::/7`）、链路本地与云元数据端点（`169.254.0.0/16`、`fe80::/10`）、未指定地址（`0.0.0.0/8`、`::/128`）、多播地址与非单播 IP（含 IPv4-mapped IPv6 解包后校验 `addr.Unmap()`）。
   - 若未来需要支持自托管本机 Ollama 等受控场景，必须通过管理员显式环境开关（如 `MOKKINOTE_AI_ALLOW_LOCALHOST`）放行环回地址，且**任何情况下均永久阻断 `169.254.169.254` 等云元数据段**。
2. **协议与重定向限制**：仅允许 `https://`（显式本地开发开关外拒绝明文 `http://`）；`http.Client.CheckRedirect` 必须直接拒绝 `3xx` 跨源跳转（返回 `SSRF_BLOCKED`），防止开放重定向绕过。
3. **无配置零外发**：当全库无 `enabled = 1` 供应商时，绝不发起任何外网 DNS 查询或 HTTP 请求。

---

### 9.3 `KEK_attach` 静态加密 API Key 的 AAD 规范（DEC-014 N1）

1. **密钥派生**：复用独立信封体系中的 `UnlockedKeys.KEKAttach`（跨 `rekey-db` / `rewrap-kek` / `recover` 保持稳定，不因数据库页密钥轮换失效），经 `HKDF-SHA256` 派生专用子密钥：
   - `info = "mokkinote:ai-provider-key:v1"`（与 `totp-v1`、`att-key:v1` 域完全隔离）。
2. **AES-256-GCM 封装与严格 AAD**：
   - 每次创建或更新 `apiKey` 生成全新随机 12 字节 `api_key_nonce`；
   - **强制 AAD 绑定**：`AAD = "mokkinote:ai-provider:v1|" + provider_id + "|" + strconv.Itoa(api_key_version)`，阻断跨行密文替换或版本号篡改；
   - 仅在内存中按需解封并在使用后立即 `clear()`，HTTP 响应与日志永不出现完整密钥（仅返回掩码 `apiKeyHint`）。

---

### 9.4 OpenAPI 3.1.0 契约扩展（`openapi.yaml` v1.1.0）

已在 [openapi.yaml](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/openapi.yaml) 新增 12 条路径（`paths_count=90`、`operations_count=122`、`schemas_count=185`、`refs_verified=210`，Python 结构校验 `OPENAPI_V110_CHECKS_PASSED`）：
- **管理员 AI 供应商（JWT-only + `ADMIN`）**：`GET/POST /api/v1/admin/ai/providers`、`PATCH/DELETE /api/v1/admin/ai/providers/{providerId}`、`POST /api/v1/admin/ai/providers/{providerId}/test`；
- **念念工作区（严格 `owner_id == currentUser` + `Cache-Control: private, no-store`）**：
  - `GET/PATCH /api/v1/niannian/settings`（附只读 `aiConfigured`、`sttConfigured`）
  - `GET/POST /api/v1/niannian/moments`（支持 `?view=recent|calendar&date=YYYY-MM-DD` 与带照片首句主动搭话）
  - `GET/PATCH/DELETE /api/v1/niannian/moments/{momentId}`
  - `POST /api/v1/niannian/moments/{momentId}/chat`（SSE `text/event-stream` 输出回复与增量记忆提取）
  - `POST /api/v1/niannian/moments/{momentId}/diary:generate`（SSE 或 JSON 生成第一人称日记）
  - `POST /api/v1/niannian/moments/{momentId}/diary:save-note`（单事务 `BEGIN IMMEDIATE` + `Idempotency-Key` 幂等写入 `notes` / `note_attachments` / `sync_change_log` 并回填 `saved_note_id`）
  - `POST /api/v1/niannian/transcribe`（代理 Whisper 兼容端；未配置时固定返回 `503 STT_NOT_CONFIGURED`，前端无缝回退 Web Speech API）
  - `GET/POST /api/v1/niannian/memories`、`DELETE /api/v1/niannian/memories/{memoryId}`（含 `sourceMomentId` / `sourceMomentTitle` / `sourceQuote` 溯源）。
