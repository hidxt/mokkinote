# MokkiNote（默栖）Phase 1 后端与数据兼容审计报告

- **编写角色**：后端工程师（Backend Engineer）
- **审计阶段**：Phase 1（只读审计与兼容规划，未编写业务代码）
- **审计范围**：
  - 只读参考目录 1：`old/mymemos`（Git HEAD：`dd55dba477ba8130e508a34d601dbab7fc83635c`，上游基线 Memos `v0.29.1` / `5f194da7`）
  - 只读参考目录 2：`old/chouchou`（Git HEAD：`94404d061f1c3a0f64db5ea2e9bd514a1b437d49`）
- **隔离声明**：本报告全部结论均来自对 `old/mymemos` 与 `old/chouchou` 的只读源码与只读 Git 历史检查，未对任何旧目录执行写入、修改、构建或迁移命令。

---

## 1. 核查基线、现状与执行命令证据

### 1.1 关键现状声明（实事求是）

1. **无真实 `.db` / `.sqlite` 数据库文件**：经对 `old/mymemos` 与 `old/chouchou` 全目录（排除 `.git` 与 `web/node_modules`）递归检索，**未发现任何 `.db`、`.sqlite`、`.sqlite3`、`.db-wal`、`.db-shm` 文件**。目前可验证的材料仅限于 Go 源码、Protobuf 定义、SQL 迁移脚本与项目文档。
2. **线上真库尚未经过核验**：`old/chouchou/docs/operations/sqlite-upgrade.md`（L9、L11–L19）亦明确记录：本地仅验证了基于固定 DDL 的合成往返夹具，*"The owner's deployed Claude-modified database and its attachment files have not been inspected or tested."* 因此，**生产环境的真实 `mymemos` 数据库是否存在手工/额外表列差异，仍属于待验证的头号数据兼容风险**。
3. **两套旧项目的真实谱系**：`old/chouchou` 并非独立分叉，而是 `old/mymemos` HEAD（`dd55dba4`）的**直系后代**。后端层面上，`old/chouchou` 在 `old/mymemos` 之上共发生 `174` 个文件变更（`+28,272 / -267` 行），新增 4 个 SQLite `0.28.x` 迁移脚本（schema 版本从 `0.28.1` 演进到 `0.28.5`）及 15 张业务/安全表。

### 1.2 实际执行的只读核查命令清单

```powershell
# 1. 目录结构检查
Get-ChildItem -LiteralPath "c:\Users\auzasr\Documents\Projects\MokkiNote Project" -Force
Get-ChildItem -LiteralPath "c:\Users\auzasr\Documents\Projects\MokkiNote Project\old" -Force

# 2. 核查是否存在真实 SQLite 数据库文件（排除 .git / web）
# 结果：old/mymemos 与 old/chouchou 均返回 0 个匹配文件
$roots = @("...\old\mymemos", "...\old\chouchou")
foreach ($r in $roots) {
  Get-ChildItem -LiteralPath $r -Force | Where-Object { $_.Name -notin @('.git','web') } | ...
  # 过滤后缀: .db, .sqlite, .sqlite3, .db-wal, .db-shm, .sqlite-wal, .sqlite-shm
}

# 3. Git 历史与谱系核查
git -C "...\old\mymemos" rev-parse HEAD        # dd55dba477ba8130e508a34d601dbab7fc83635c
git -C "...\old\chouchou" rev-parse HEAD       # 94404d061f1c3a0f64db5ea2e9bd514a1b437d49
git -C "...\old\mymemos" log --oneline -n 30
git -C "...\old\chouchou" log --oneline -n 70

# 4. mymemos 与 chouchou 后端差异统计与精准 diff
git -C "...\old\chouchou" diff --stat dd55dba4..HEAD -- cmd internal proto server store go.mod
git -C "...\old\chouchou" diff dd55dba4..HEAD -- proto/store/user_setting.proto proto/store/instance_setting.proto store/db/sqlite/sqlite.go server/server.go server/router/api/v1/acl_config.go
git -C "...\old\chouchou" diff dd55dba4..HEAD -- server/router/api/v1/v1.go store/migrator.go server/router/fileserver/fileserver.go
git -C "...\old\chouchou" diff dd55dba4..HEAD -- go.mod

# 5. 迁移脚本清单枚举
Get-ChildItem -LiteralPath "...\old\mymemos\store\migration\sqlite" -Recurse -File | Sort-Object
```

---

## 2. `old/mymemos` 后端与数据库兼容深度审计（最高优先级）

### 2.1 运行时架构、启动参数与 SQLite PRAGMA 配置

| 维度 | 真实实现细节 | 源码路径证据 |
| :--- | :--- | :--- |
| **Go / 框架栈** | Go `1.26.2`，HTTP 路由采用 Echo v5，API 采用 gRPC-Gateway（`/api/v1/*`）+ ConnectRPC（`/memos.api.v1.*`）双协议暴露，辅以原生 Echo HTTP 路由（`/file/*`、`/api/v1/sse`、`/api/v1/ai/assist`、`/explore/rss.xml`、`/u/:username/rss.xml`、`/healthz`）。 | `old/mymemos/go.mod` L3, L18；`old/mymemos/server/server.go` L49–L90；`old/mymemos/server/router/api/v1/v1.go` L69–L155 |
| **启动配置与默认库名** | 通过 Cobra + Viper，环境变量前缀 `MEMOS_*`。默认 `driver=sqlite`，`port=8081`。当 `--dsn` 为空时，自动拼装 `<data>/memos_prod.db`（或 demo 模式 `memos_demo.db`）。Windows 默认数据目录为 `%ProgramData%\memos`，Linux 优先检测 `/var/opt/memos` 可写性否则回退当前目录。 | `old/mymemos/cmd/memos/main.go` L37–L49, L116–L165；`old/mymemos/internal/profile/profile.go` L59–L107 |
| **SQLite 驱动与 PRAGMA** | 使用纯 Go 驱动 `modernc.org/sqlite v1.50.0`。连接 DSN 显式拼接：`_pragma=foreign_keys(0)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=mmap_size(0)`。 | `old/mymemos/store/db/sqlite/sqlite.go` L49；`old/mymemos/go.mod` L42 |
| **自定义 SQL 函数** | 全局注册标量函数 `memos_unicode_lower`，基于 `golang.org/x/text/cases.Fold()` 实现 Unicode 大小写折叠搜索（弥补无 ICU 扩展的不足）。 | `old/mymemos/store/db/sqlite/functions.go` L27–L44 |
| **JSON 反序列化行为** | `protojsonUnmarshaler = protojson.UnmarshalOptions{DiscardUnknown: true}`。读取 `memo.payload`、`attachment.payload`、`inbox.message`、`user_setting.value`、`system_setting.value` 时**静默丢弃未知字段**。 | `old/mymemos/store/db/sqlite/common.go` L5–L9；`old/mymemos/store/user_setting.go` L458–L497 |
| **Schema 版本追踪与迁移** | 通过 `system_setting(name='BASIC')` 的 JSON 字段 `schemaVersion` 追踪版本；`0.28/00__user_identity.sql` 对应版本号 `0.28.1`（规则为 `minorVersion.(patch+1)`）。低于 `0.22.0` 或空版本的旧库（使用 `migration_history` 表）被拒绝直接升级。增量迁移在单个事务中执行，但 `updateCurrentSchemaVersion` 在 `tx.Commit()` 之后单独写入（存在崩溃后 DDL 已提交但版本号未更新的窗口）。 | `old/mymemos/store/migrator.go` L100–L208, L324–L342, L373–L413 |

> **关键兼容警示（PRAGMA 与数据脏状态）**：
> 1. **`foreign_keys(0)` 导致孤儿记录常态化**：虽然 `memo_share` 在 DDL 中声明了 `FOREIGN KEY (memo_id) REFERENCES memo(id) ON DELETE CASCADE`（`LATEST.sql` L109），但运行时 `foreign_keys(0)` 使其完全不生效。删除笔记或历史异常中断后，真实库中极可能存在指向不存在 `creator_id` / `memo_id` 的孤儿 `memo_relation`、`attachment`、`reaction`、`memo_share`、`inbox`、`user_setting`。`memo_service.go` L326–L333 与 `reaction_service.go` L173–L179 甚至专门写了跳过缺失创建者的容错逻辑。
> 2. **`journal_mode(WAL)` 导致三文件一致性依赖**：如果用户直接从运行中或异常退出的旧实例拷贝 `.db` 文件而遗漏 `-wal` / `-shm`，将丢失尚未 checkpoint 的最新提交甚至读出不一致状态。

---

### 2.2 `old/mymemos` 完整业务实体、SQL 与自定义功能清点

`old/mymemos/store/migration/sqlite/LATEST.sql` 共包含 **11 张表**，全部业务能力与存储逻辑核查如下：

#### (1) 笔记 `memo` 与标签
- **表结构**（`LATEST.sql` L33–L44）：`id` (PK), `uid` (UNIQUE), `creator_id`, `created_ts`, `updated_ts`, `row_status` (`NORMAL`/`ARCHIVED`), `content` (TEXT), `visibility` (`PUBLIC`/`PROTECTED`/`PRIVATE`), `pinned` (0/1), `payload` (protojson TEXT)。
- **载荷 `MemoPayload`**（`proto/store/memo.proto` L7–L29）：
  - `property`: `has_link`, `has_task_list`, `has_code`, `has_incomplete_tasks`, `title`（由 Goldmark 从首个 H1 提取）。
  - `location`: `placeholder`, `latitude`, `longitude`。
  - `tags`: `repeated string`。**注意：自 v0.22（`0.22/03__drop_tag.sql`）起已无独立 `tag` 表**，标签完全通过 `server/runner/memopayload/runner.go` 从 Markdown 内容解析后冗余写入 `memo.payload.tags`，并在 `ListMemos` 时由 `internal/filter` 编译 CEL 表达式为 SQLite JSON 查询执行。
- **查询与并发特征**：
  - `ListMemos`（`store/db/sqlite/memo.go` L54–L193）通过 `LEFT JOIN memo_relation (type='COMMENT')` 推导 `parent_uid`，默认 `ExcludeComments=true` 过滤评论；排序支持 `pinned DESC`、`updated_ts`/`created_ts`、`id DESC`。
  - **无版本控制/无乐观锁**：`UpdateMemo`（`server/router/api/v1/memo_service.go` L452–L567）直接 `UPDATE memo SET ... WHERE id = ?`，多端并发编辑表现为纯 Last-Write-Wins（LWW）静默覆盖。
  - **删除逻辑**：`store/memo.go` L140–L159 仅在应用层依次删 `memo_relation`、删关联 `attachment`（含文件）、再删 `memo`；**未包在单一 SQL 事务中**，且未清理指向该 `memo` 的 `reaction`、`inbox`、`memo_share`（仅 `DeleteUser` 在 `store/db/sqlite/user_delete.go` 中做了递归 CTE 清理）。

#### (2) 笔记关联与评论 `memo_relation`
- **表结构**（`LATEST.sql` L47–L52）：`memo_id`, `related_memo_id`, `type`, `UNIQUE(memo_id, related_memo_id, type)`。
- **语义**（`store/memo_relation.go` L9–L14；`store/db/sqlite/user_delete.go` L133–L147）：
  - `REFERENCE`：双向/单向引用关联（`memo_id` 引用 `related_memo_id`）。
  - `COMMENT`：评论本身也是一条 `memo` 记录，通过 `memo_relation(memo_id = comment_id, related_memo_id = parent_id, type = 'COMMENT')` 挂接，支持多层递归评论树。评论可见性随父笔记同步（`memo_service.go` L505–L514）。

#### (3) 反应 `reaction` 与分享 `memo_share`
- **`reaction`**（`LATEST.sql` L92–L99；`reaction_service.go` L60–L164）：`creator_id`, `content_id`, `reaction_type`，唯一约束 `(creator_id, content_id, reaction_type)`。关键格式：`content_id` 并非整型 ID，而是资源名字符串 **`"memos/" + memo.uid`**（见 `memo_service.go` L280、`user_delete.go` L518）。
- **`memo_share`**（`LATEST.sql` L102–L112；`memo_share_service.go` L23–L208）：使用 22 字符 base57 `shortuuid` 作为免登录分享 `uid`，可选 `expires_ts`；公开接口 `GetMemoByShare` 与文件服务的 `?share_token=<uid>` 均校验未过期且非归档。

#### (4) 附件/资源 `attachment`（存储策略与路径规则——迁移高危区）
- **表结构**（`LATEST.sql` L55–L69）：`id`, `uid` (UNIQUE), `creator_id`, `created_ts`, `updated_ts`, `filename`, `blob` (BLOB), `type` (MIME), `size`, `memo_id` (可空，独立附件为 NULL), `storage_type`, `reference`, `payload` (protojson)。
- **四种存储类型与真实读取/保存逻辑**（`proto/store/attachment.proto`；`attachment_service.go` L438–L575；`fileserver.go` L204–L394）：
  1. **Database Blob（`storage_type = ''` 或 `ATTACHMENT_STORAGE_TYPE_UNSPECIFIED`）**：二进制数据直接存于 `attachment.blob` 列。注意 `0.27/00__migrate_storage_setting.sql` 显示 v0.27 之前默认即为数据库存储，v0.27 起新实例默认改为 `LOCAL`，因此老库常出现 **Blob 与 LOCAL 混存**。
  2. **本地文件系统（`storage_type = 'LOCAL'`）**：
     - 默认路径模板：`assets/{timestamp}_{uuid}_{filename}`（`store/instance_setting.go` L244），支持占位符 `{filename}`、`{timestamp}`、`{year}`、`{month}`、`{day}`、`{hour}`、`{minute}`、`{second}`、`{uuid}`（`attachment_service.go` L579–L606）。
     - **已发现的源码路径缺陷/历史差异**（`attachment_service.go` L458–L470）：写入时先将相对路径与 `profile.Data`（通常是绝对路径）拼接为 `osPath`，随后赋值 `internalPath = filepath.ToSlash(osPath)`，再判断 `if !filepath.IsAbs(filepath.FromSlash(internalPath))` 才求相对路径——该分支在 `osPath` 为绝对路径时**永不进入**，导致 `attachment.reference` 可能写入**旧服务器的绝对路径**（如 `/var/opt/memos/assets/...` 或 `C:/ProgramData/memos/assets/...`），而更早版本或相对 `Data` 配置下则写入相对路径 `assets/...`！读取端 `fileserver.go` L327–L333 与 `store/attachment.go` L212–L215 通过 `if !filepath.IsAbs(p) { filepath.Join(Data, p) }` 兼容两者。
     - **衍生缓存文件**（非源数据）：`<data>/.thumbnail_cache/<uid>.v2.jpeg`（`fileserver.go` L454，注意 `store/attachment.go` L286 清理的却是旧命名 `<uid>.jpeg`）与 `<data>/.motion_cache/<uid>.mp4`（Android Motion Photo 提取视频）。
  3. **S3 对象存储（`storage_type = 'S3'`）**：`reference` 存储由后台 Runner（`server/runner/s3presign/runner.go`）定期刷新的预签名 URL；`payload.s3_object` 存储对象 `key`、`last_presigned_time` 以及**完整内嵌的 `s3_config`（含明文 `access_key_id` 和 `access_key_secret`！）**。
  4. **外部链接（`storage_type = 'EXTERNAL'`）**：`reference` 为外部 URL，无本地二进制数据。
- **扩展媒体元数据**：`payload.motion_media` 记录 Apple Live Photo（`STILL`/`VIDEO` + `group_id`）与 Android Motion Photo（`CONTAINER` + `presentation_timestamp_us` + `has_embedded_video`）；上传 JPEG/TIFF/WebP/HEIC/HEIF 时默认剥离 EXIF（Android Motion Photo 容器除外）。

#### (5) 用户、认证、会话、PAT、Webhook、Inbox、IdP 与系统设置
- **`user`**（`LATEST.sql` L10–L22；`user_service.go` L145–L238）：`username` (UNIQUE), `role` (`ADMIN`/`USER`；v0.26 前存在 `HOST`，由 `0.26/04__migrate_host_to_admin.sql` 迁移), `password_hash` (bcrypt `DefaultCost`), `avatar_url`（支持 `data:<mime>;base64,...` 内联 Data URI，由 `/file/users/:identifier/avatar` 解码返回，或外部 URL）。首用户注册仅依赖 `store/user.go` L103–L122 的**进程内 `sync.Mutex`**（`CreateUserIfNoUsers`），无数据库级排他写锁或单例约束。
- **认证与令牌体系**（`server/auth/token.go`、`authenticator.go`、`auth_service.go`）：
  - **Access Token V2**：HS256 JWT，15 分钟有效，`kid="v1"`，签名密钥为 `system_setting.BASIC.secret_key`（demo 模式硬编码 `"usememos"`）。
  - **Refresh Token**：HS256 JWT，30 天滑动窗口轮换，存放在 `HttpOnly; SameSite=Lax` Cookie `memos_refresh`，服务端元数据（`token_id`, `expires_at`, `client_info`）存在 `user_setting(key='REFRESH_TOKENS')`。
  - **PAT（个人访问令牌）**：前缀 `memos_pat_`，SHA-256 哈希存于 `user_setting(key='PERSONAL_ACCESS_TOKENS')`，查询时使用 SQLite `json_each`（`store/db/sqlite/user_setting.go` L88–L125）。
- **`user_setting`**（`proto/store/user_setting.proto`）：支持 6 类 Key：`GENERAL`（`locale`, `memo_visibility`, `theme`）、`SHORTCUTS`（保存的 CEL 筛选视图）、`WEBHOOKS`（v0.25 从独立 `webhook` 表迁入，异步 128 缓冲队列 + 4 worker + 拨号级 SSRF 防护，触发 `memo.created`/`updated`/`deleted`/`comment.created`）、`REFRESH_TOKENS`、`PERSONAL_ACCESS_TOKENS`、`TWO_FACTOR`。
- **`system_setting`**（`proto/store/instance_setting.proto`）：支持 7 类 Key：`BASIC`（`secret_key`, `schema_version`）、`GENERAL`（注册开关、自定义脚本/样式、站点标题描述 Logo、周起始日等）、`STORAGE`（含明文 S3 凭证）、`MEMO_RELATED`（字数限制默认 8KB、双击编辑、默认 Reaction 列表）、`TAGS`（正则模式→标签背景色与内容模糊标记）、`NOTIFICATION`（SMTP 配置，含明文密码）、`AI`（Provider 列表含明文 `api_key`、语音转写配置、写作助手配置）。
- **`inbox` / `idp` / `user_identity`**：
  - `inbox` 存站内通知（`UNREAD`/`ARCHIVED`），`message` JSON 存 `MEMO_COMMENT` 或 `MEMO_MENTION`，**内部直接引用整型 `memo_id` 和 `related_memo_id`**（迁移时必须按新旧 ID 映射表重写！）。
  - `idp` 与 `user_identity` 支持 OAuth2 SSO（含 PKCE）与外部账号绑定（`(provider, extern_uid)` 与 `(user_id, provider)` 双唯一索引）。

#### (6) `old/mymemos` 定制功能（相对上游 Memos v0.29.1）
1. **TOTP 双因素认证 + 恢复码**（提交 `a9c4a7c4` ~ `9ca7c0e1`）：
   - 源码：`internal/twofactor/twofactor.go`、`server/router/api/v1/user_twofactor_service.go`、`user_twofactor_ratelimit.go`、`auth_service.go` L95–L127。
   - 机制：RFC 6238 TOTP（SHA1 / 6 位 / 30 秒 / Skew=1），持久化 `last_used_time_step` 防重放；启用时生成 10 个 80-bit 随机恢复码（格式 `xxxxx-xxxxx-xxxxx-xxxxx`），仅存 SHA-256 十六进制哈希与 `used` 标记。
   - **密钥耦合点**：TOTP secret 以 AES-256-GCM 密文存于 `user_setting(key='TWO_FACTOR')`，加密密钥由 **`HKDF-SHA256(ikm=system_setting.BASIC.secret_key, salt=nil, info="memos-2fa-totp-v1")`** 派生。若旧库缺少 `BASIC.secret_key`（或来自 demo 模式），密文无法解密。
   - **安全薄弱点**：失败限流（5 次 / 15 分钟）仅存于进程内存 map，重启即清空；`SignIn` 在密码校验通过但缺少 2FA 码时返回 `codes.FailedPrecondition("2fa_required")`（避免前端误触发 refresh）；2FA 仅在密码登录时校验，未在修改密码/注销会话/敏感导出时二次确认。
2. **AI 写作助手**（提交 `5bcc1105` ~ `58194232`）：
   - 源码：`server/router/api/v1/ai_assist_handler.go`、`ai_service.go`、`internal/netguard/netguard.go`、`internal/ai/chat/openai/openai.go`。
   - 机制：原生 Echo 路由 `POST /api/v1/ai/assist` 输出 SSE 流（`data: {"delta":...}` / `{"done":true}`），支持 OpenAI 兼容协议。严格不查笔记库，仅转发前端传入的 `messages`（上限 30 条、单条 8000 字符）与当前 `draft`（上限 20000 字符），拼接内置安全提示词 `assistGuardPrompt` 与管理员 `system_prompt`（非管理员读设置时脱敏），每用户并发限制 2 个，超时 60s。使用 `netguard` 强制 HTTPS 并在 `net.Dialer.Control` 拨号阶段阻断私网/回环/链路本地 IP（防 DNS Rebinding SSRF）。
   - **安全薄弱点**：Provider `api_key` 明文存储在 `system_setting(name='AI')` 的 JSON 文本中。
3. **6 套内置配色主题与品牌图标替换**（提交 `6598c2a6`、`dd55dba4`）：主题名写入 `user_setting(key='GENERAL').theme`（如 `ocean`、`forest` 等），后端仅透传字符串。

---

### 2.3 `mymemos` SQLite → MokkiNote 独立模型迁移兼容设计要点

> 遵循独立架构原则：MokkiNote 拥有独立设计的规范化模型（不使用 Memos 表名与 protojson 耦合结构），通过**专用只读导入器（Importer）**完成从 `mymemos`（兼容 v0.22–v0.28.x 及 `chouchou` 0.28.5 中的标准表）到 MokkiNote 加密 SQLite（SQLCipher）的无损迁移。

#### 2.3.1 完整表与核心字段映射草案

| 旧库实体 / 表（含历史变体） | MokkiNote 独立目标模型（规划） | 核心字段映射与转换规则 | 兼容性与边界处理 |
| :--- | :--- | :--- | :--- |
| `memo` | `notes` + `note_tags` + `legacy_extensions` | `uid`→`legacy_uid`（保留可检索外键）；`content`→`content_md`；`row_status`(`NORMAL`/`ARCHIVED`)→`status`(`active`/`archived`)；`visibility`(`PUBLIC`/`PROTECTED`/`PRIVATE`)→`visibility`（默认安全映射为 `private`，按需保留旧值元信息）；`pinned`(0/1)→`is_pinned`；`created_ts`/`updated_ts`→UTC 毫秒/秒时间戳；`payload.property.title`→`title`（可重算）；`payload.location`→`location_*` 或结构化扩展；`payload.tags`→规范化写入 `tags` 与 `note_tags` 关联表；`version` 初始置 `1`。 | 1) v0.24 前 `pinned` 在 `memo_organizer` 表，需检测并合并。<br>2) `payload` 中未知 JSON 键原样写入 `legacy_extensions`。<br>3) Markdown 内容原样保留，不破坏原始文本；若 `payload.tags` 为空但正文含 `#tag`，可提供可选重建标记但不静默覆盖原标签。 |
| `memo_relation` | `note_links` + `note_comments`（或 `notes.parent_note_id`） | `type='REFERENCE'`→`note_links(source_note_id, target_note_id, kind='reference')`；`type='COMMENT'`→按产品设计映射为独立评论实体或层级父子关联（`child_note_id → parent_note_id`）。 | 因旧库 `foreign_keys(0)`，导入前须过滤/隔离悬挂边（一端 `memo` 不存在），计入完整性报告的 `orphaned_relations` 而不中断导入，原始记录可归档至 `legacy_orphans` 供审计。 |
| `attachment`（v0.26 前为 `resource`） | `attachments` + `note_attachments` + 托管存储文件 | `uid`→`legacy_uid`；`filename`（执行安全清洗，保留原名展示字段）；`type`→`mime_type`；`size`→`byte_size`（按实际字节重算并比对差异）；`memo_id`→`note_attachments`（`memo_id IS NULL` 保留为独立媒体库资产）；`payload.motion_media`→`media_meta_json`；`created_ts`/`updated_ts` 完整保留。 | 1) **DB Blob**：直接从 `blob` 列读取写入 MokkiNote 托管存储（若开启附件静态加密则直接以加密态落盘）。<br>2) **LOCAL**：按用户提供的旧数据目录解析相对路径；对绝对路径实施安全前缀剥离/后缀回退匹配（禁止 `..` 与符号链接逃逸）；文件缺失时记录 `missing_files` 清单并将元数据标记为 `missing_blob` 而非静默丢弃。<br>3) **S3**：默认保留 `external_s3_ref` 元数据（**脱敏不导入旧明文 S3 Secret**），可选由管理员在确认后配置离线拉取或重新绑定。<br>4) **EXTERNAL**：保留外链元数据。 |
| `reaction` | `note_reactions` | 解析 `content_id` 前缀 `"memos/"` 定位目标笔记；映射 `creator_id`→目标用户 ID；保留 `reaction_type`（emoji）与 `created_ts`。 | 对非 `"memos/"` 格式或指向已删笔记的反应，记入孤儿报告并归档。 |
| `memo_share` | `note_shares`（或按安全策略默认禁用态导入） | 保留 `uid`（原分享 token）、`memo_id`、`created_ts`、`expires_ts`。 | **安全建议**：默认导入为 `revoked/disabled` 状态或由用户在向导中显式勾选“保持原分享链接有效”，避免迁移后意外公开私密笔记。 |
| `user` | `users`（通过**账号映射表**，不直接照搬密码） | 仅映射业务归属关系与可选展示资料（`nickname`、`description`、`avatar` 转为托管头像文件）。历史 `HOST` 角色等价识别为 `ADMIN`。 | 详见 **2.3.5 账号安全映射方案**。 |
| `user_setting` | `user_preferences` / `saved_filters` / `legacy_extensions` | `GENERAL`（`locale`, `theme` 映射或保留）；`SHORTCUTS`→`saved_filters`（保留原 CEL 表达式与标题）；`WEBHOOKS`→默认禁用态导入（需管理员复核启用）。 | **严禁迁移**：`REFRESH_TOKENS`、`PERSONAL_ACCESS_TOKENS`、`TWO_FACTOR`（旧会话、旧 PAT、绑定旧 `secret_key` 的 2FA 密文均不可直接生效）。 |
| `system_setting` | `instance_settings` / `tag_styles` / `legacy_extensions` | `TAGS`（正则→背景色/模糊标记）→映射至标签样式设置；`GENERAL.custom_profile` / `week_start_day_offset` / `MEMO_RELATED` 可选导入；`BASIC` 仅读取 `schemaVersion` 用于版本探测。 | **严禁直接迁入明文密钥**：`BASIC.secret_key`、`STORAGE.s3_config.access_key_secret`、`NOTIFICATION.email.smtp_password`、`AI.providers[].api_key` 一律脱敏跳过，仅在报告中提示存在需重配的外部集成。 |
| `inbox` | `notifications`（可选）或 `legacy_extensions` | 映射 `sender_id`、`receiver_id`、`status`、`created_ts`；解析 `message` JSON 中的整型 `memo_id` / `related_memo_id` 并重写为新笔记 ID。 | 若为单用户迁移，可归档至历史通知或扩展存档表，避免丢数据。 |
| `idp` / `user_identity` | `legacy_extensions`（审计存档，不自动激活） | 脱敏记录 provider 名称与映射关系（剥离 `client_secret`）。 | MokkiNote 首阶段聚焦账号密码 + TOTP 2FA，旧 OAuth2 配置不自动生效。 |
| 历史旧表（`tag`, `memo_organizer`, `webhook`, `activity`, `migration_history`）及未知自定义表 | 动态探测 + `legacy_extensions` | 若存在 `memo_organizer` 补齐置顶态；若存在 `webhook`（<0.25）补齐禁用态 Webhook；其余未知表/列序列化至 `legacy_extensions`。 | 保证即使用户真库被 Claude/手工改过表结构，也能无损保底留存并明确呈现在迁移报告中。 |

#### 2.3.2 未知字段与扩展数据无损保留方案
- **痛点**：`old/mymemos` 使用 `protojson.UnmarshalOptions{DiscardUnknown: true}`，且用户生产库可能包含未见过的自定义列、自定义表或 JSON 扩展字段。
- **方案**：
  1. **动态元数据扫描**：导入器在解析前先查 `sqlite_master` 与 `PRAGMA table_xinfo(table)`，将所有实际表与列与已知映射白名单比对，识别出**未知表**与**已知表中的未知列**。
  2. **JSON 差集保留**：解析 `memo.payload`、`attachment.payload`、`inbox.message`、`user_setting.value`、`system_setting.value` 时，先解入 `map[string]json.RawMessage`，提取已知字段后，将**所有未消费的未知键原样保留**。
  3. **独立保底存储表 `legacy_import_extensions`**：记录 `(import_job_id, source_table, source_pk, target_entity_type, target_entity_id, raw_extra_columns_json, raw_extra_payload_json, created_at)`。任何未知表/列/JSON 扩展均随目标实体关联持久化，不丢失、不阻塞主流程，并在迁移完整性报告中逐项汇总展示。

#### 2.3.3 只读快照与 WAL / SHM 一致性读取要求
- **核心风险**：正如 `old/chouchou/docs/operations/sqlite-upgrade.md` L19 指出，即使以 SQLite `mode=ro` 打开一个 WAL 模式数据库，SQLite 仍可能因需要建立共享内存索引而在原目录创建/触碰 `-shm` 文件，且在目标服务仍在写入时读取会读到撕裂页。
- **强制规范**：
  1. **绝不直接打开用户原库路径**：导入器第一步必须将源数据库作为整体复制到 MokkiNote 受控的隔离临时快照目录（如 `<mokkinote_data>/tmp/import_<job_id>/snapshot/`）：
     - 若通过**服务器本地路径导入**：校验源文件存在后，原子检查同目录是否存在 `<db>-wal` 与 `<db>-shm`；若存在且 `-wal` 非空，必须连同 `.db` + `-wal` + `-shm` **三件套按顺序完整复制**到隔离快照目录（并在 UI/文档强烈提醒先停止旧 `mymemos` 服务，或提供离线停机核验提示）。
     - 若通过 **Web 向导上传导入**：前端支持上传 `.db` 主文件以及可选配套的 `-wal` / `-shm` 文件（以及可选的附件目录压缩包 `.zip`/`.tar.gz`）；服务端检测主文件头偏移 18–19 字节（SQLite Header File format write/read version == `2` 表示处于 WAL 模式），若检测到处于 WAL 模式但未上传 `-wal`，必须弹出显著风险警告（提示“原库为 WAL 模式且未提供 `-wal` 文件，可能缺少近期未 checkpoint 的写入”），由用户确认或补充上传后再继续。
  2. **快照完整性校验**：在隔离快照目录中打开副本，先执行 `PRAGMA quick_check` / `PRAGMA integrity_check`（要求返回 `ok`）与只读 schema 探测；若为三件套快照，允许在**隔离副本**上执行只读查询（SQLite 透明合并 WAL 帧），严禁把任何改动写回用户源路径；任务结束或取消后安全清除临时快照目录。

#### 2.3.4 重复导入幂等检测与断点/回滚机制
1. **源库指纹与记录级幂等键**：
   - 计算源库逻辑指纹（例如规范化导出关键元数据摘要或文件 SHA-256 + `import_source_id`）。
   - 维护导入台账表 `import_jobs`（记录状态 `pending` / `analyzing` / `running` / `completed` / `failed` / `rolled_back`、源库 schema 版本、统计摘要、完整性报告 JSON）与 `import_entity_map(source_fingerprint, entity_type, source_key, target_id, content_hash, import_job_id)`，其中 `UNIQUE(source_fingerprint, entity_type, source_key)`。
   - **源键选取**：`memo` 优先使用 `uid`（若为空回退 `id`）；`attachment` 优先 `uid`；`reaction` 使用 `(creator_id, content_id, reaction_type)`；`memo_relation` 使用 `(memo_id, related_memo_id, type)`。
2. **重复导入策略**：
   - 预检阶段（Dry-Run / Preview）比对 `import_entity_map` 与目标库中已有 `legacy_uid`，向用户清晰汇报：`新增数`、`已存在将跳过数`、`内容已变更冲突数`。
   - 默认策略为 **`skip-existing`（幂等跳过已导入记录）**，绝不静默产生重复笔记或静默覆盖用户在 MokkiNote 中已修改过的数据。
3. **原子事务与失败回滚**：
   - **SQLite 数据库写入**：在单次导入作业中采用全量事务或受控分批 + 补偿事务（基于 `import_job_id` 标记）：推荐元数据写入在单个 `BEGIN IMMEDIATE` 事务中完成（万级笔记在 SQLite 中通常在数秒内完成），附件大文件先落盘至 `<attachments_staging>/<job_id>/`，待 DB 事务提交成功后再原子移动至正式附件目录；若中途失败或取消，DB 事务完整回滚并清理 `<attachments_staging>/<job_id>/`，保证目标库零残留脏数据。

#### 2.3.5 旧用户与新管理员账号安全映射方案
1. **初始化先于迁移**：MokkiNote 首次启动强制完成全新管理员账号注册（强密码 + 可选/引导启用 TOTP 2FA）并建立 SQLCipher 加密库，**禁止用旧 `mymemos` 数据库直接替代或绕过初始化流程**。
2. **凭证隔离红线**：
   - **不迁移旧登录态**：`REFRESH_TOKENS`、`PERSONAL_ACCESS_TOKENS`、`BASIC.secret_key` 全部丢弃。
   - **不直接复用旧密码哈希与 2FA 密文**：旧 `user.password_hash` 与依赖旧 `BASIC.secret_key` 加密的 `TWO_FACTOR` 均不激活为新系统登录凭证，避免旧弱密码或已泄露主密钥带入新系统。
3. **显式所有权映射**：
   - **单用户旧库（最常见个人场景）**：导入向导预览旧库用户列表（ID、username、nickname、role、笔记数、附件数），默认将旧用户数据归属映射至当前执行导入的 MokkiNote 管理员账号，同时在 `notes.legacy_author_meta` 保留原始作者信息。
   - **多用户旧库**：提供两种受控模式由管理员显式选择：
     - *合并归档模式*：将指定旧用户的笔记/附件全部归属到当前管理员，并打上来源标签/保留原始作者标注；
     - *创建受限账号模式*：为选定旧用户创建新用户记录（默认 `locked / password_reset_required` 禁用态，强制由管理员下发一次性激活链接或重置密码后方可登录，且非旧 `ADMIN` 绝不提权）。
4. **外联密钥脱敏**：S3 Secret、SMTP 密码、AI Provider API Key、OAuth2 Client Secret 在导入阶段一律**默认脱敏不入库**，在迁移报告中列出清单，由管理员在 MokkiNote 加密配置页手动重新录入。

---

## 3. `old/chouchou` 后端差异审计（相对 `old/mymemos`）

基于 `git diff dd55dba4..HEAD` 对 `old/chouchou` 全量后端变更的源码核查，其增量集中在 **6 大模块**，schema 从 `0.28.1` 推进到 `0.28.5`，共新增 **15 张表**：

### 3.1 新增数据库表与 Migration 差异

| 迁移文件 | Schema 版本 | 新增表清单 | 核心用途与结构特征 |
| :--- | :--- | :--- | :--- |
| `store/migration/sqlite/0.28/01__crypto_keys.sql` | `0.28.2` | `crypto_key`, `crypto_key_slot` | 分用途（`purpose`）、分用户（`owner_id`）的 DEK 信封密钥表与活跃密钥槽位表，外键指向主密钥包装后的密文 DEK。 |
| `store/migration/sqlite/0.28/02__niannian.sql` | `0.28.3` | `ai_credential`, `niannian_session`, `niannian_message`, `niannian_draft`, `niannian_session_image`, `niannian_confirmation`, `niannian_confirmation_image` | AI 凭证独立密文表（替代 `system_setting.AI` 中的明文 `api_key`）；“念念”多模态日记对话会话、消息、草稿（含 `revision` 乐观锁）、会话图片引用、以及草稿转私密笔记的幂等确认事务表。 |
| `store/migration/sqlite/0.28/03__ledger.sql` | `0.28.4` | `ledger_record`, `ledger_tag`, `ledger_request`, `ledger_tombstone` | 加密个人账本记录表与标签表（`payload` 为加密 BLOB，带整型 `revision` 乐观锁）、请求幂等去重表 `ledger_request`、删除墓碑表 `ledger_tombstone`。 |
| `store/migration/sqlite/0.28/04__theme_assets.sql` | `0.28.5` | `user_theme`, `theme_asset` | 个人背景图偏好（`fit`, `focal_x/y`, `overlay`, `revision`）与私有数据库背景资产配额/过期清理表（单文件 ≤ 10MB）。 |

### 3.2 新增/修改的后端 API 与业务能力对比

| 模块 | 新增 API / 路由 / CLI | 关键后端逻辑与源码路径 |
| :--- | :--- | :--- |
| **加密账本（Ledger）与安全恢复** | gRPC/Connect/REST `LedgerService`（`/api/v1/ledger/entries*`, `/tags*`, `/summary`, `/preferences`, `/encryption-status`）；原生 REST：`/api/v1/ledger/display-preferences`、`POST /api/v1/ledger/backup/{export,preview,restore}`、`GET /api/v1/ledger/backup/restore-operations/:requestId` | 1) 严格限定登录本人（`owner_id`），**管理员亦不可跨权读取他人账本**（`acl_config.go` L16–L17）。<br>2) 金额以整型 `amount_minor`（人民币分）计算，拒绝浮点误差（`internal/ledger/money.go`、`ledger_service.proto` L65）。<br>3) 所有更新/删除均带 `expected_revision` 乐观锁与 `request_id` 幂等保护。<br>4) **独立口令加密备份与安全恢复**（`internal/ledgerbackup/crypto.go` & `format.go`、`ledger_backup_handler.go`）：采用 `PBKDF2-HMAC-SHA256`（600,000 轮）+ `AES-256-GCM` + 头部规范化 AAD + 严格 JSON 解码（禁止重复键/缺失字段）；恢复采用 `merge-preserve` 预览→HMAC 确认令牌→幂等提交收据机制。 |
| **念念（Niannian）多模态 AI 日记** | `NiannianService`（`/api/v1/sessions*`, `/messages`, `/draft`, `/images:{upload,attach,detach}`, `:confirmDraft`）；流式路由 `POST /api/v1/niannian/sessions/*:stream` | 1) 支持 OpenAI 与新增的 **Anthropic** Provider（`internal/ai/chat/anthropic/anthropic.go`、`instance_setting.proto` `ANTHROPIC=3`）。<br>2) 支持会话图片上传（`AttachmentPayload` 新增 `niannian_session_id` / `niannian_delete_claimed` 标记），最多单次携带 3 张图片。<br>3) 草稿带 `revision` 乐观锁，`ConfirmDraft` 通过 `niannian_confirmation` 将草稿与图片原子、幂等地转化为私密笔记。 |
| **私有主题背景资产** | `ThemeService`（`/api/v1/theme`, `/theme/images:upload`, `/theme:reset`, `DELETE /theme/images/{attachment_id}`） | 背景图以 `AttachmentPayload.theme_image=true` 存放在 DB 附件中，由 `fileserver.go` 强制返回 `Cache-Control: private, no-store`，严格隔离其他用户与公共缓存。 |
| **实例时区接口 & 私有缓存中间件** | `GET/PUT /api/v1/instance/timezone`；全局 `privateCacheMiddleware` | 公开读时区策略、管理员写；对所有 `/api/v1/*` 与 `/memos.api.v1.*` 响应强制注入 `Cache-Control: private, no-store`、`Pragma: no-cache`、`Expires: 0`（`server/private_cache.go`），防止共享代理或浏览器缓存私密数据。 |
| **信封加密与离线密钥轮换** | `cmd/memos keys rewrap --file ... --from ... --to ... [--check-only]` | `internal/securedata`（`keyring.go`, `protector.go`, `rotation.go`）从外部文件 `CHOUCHOU_MASTER_KEY_FILE` 加载主密钥字典，不自动生成替换密钥（fail-closed）；对 DEK 与载荷均采用带 `(domain, version, purpose, owner_id, record_id, field, key_id)` 长度前缀编码 AAD 的 AES-256-GCM；`server/security/ai_credential.go` 自动将旧明文 AI Key CAS 迁入 `ai_credential` 表并清空 JSON 明文。 |
| **SQLite 兼容性预检与原子版本标记** | `cmd/memos db check --file ...`；`store/sqlite_preflight.go`；`store/migrator.go` 改进 | 1) 启动与维护前先构造安全 `file://` URI（拒绝 UNC 与注入查询参数），通过 `mode=ro` 对比 `sqlite_master`、`table_xinfo`、`foreign_key_list`、`index_list`、`index_xinfo` 与固定基准快照（`BASELINE_0_27_5` ~ `BASELINE_0_28_4` + `LATEST`）。<br>2) 修复了 `mymemos` 的缺陷：SQLite 下将 `system_setting.BASIC.schemaVersion` 的更新放入 DDL 同一事务（`updateSchemaVersionTx`）。 |
| **桌面端目录** | `desktop/`（在线 Windows 宿主） | 非本次后端主责，但确认其要求服务端具备严格的私有缓存头（`private, no-store`）与安全会话隔离。 |

### 3.3 `old/chouchou` 差异对 MokkiNote 的参考与兼容评估

- **高度值得借鉴的设计理念（独立重写，不复制代码）**：
  1. `privateCacheMiddleware` 全局禁缓存头策略，避免私密笔记/附件被浏览器或反代缓存。
  2. `expected_revision` 乐观锁 + `request_id` 幂等键模式（非常适合 MokkiNote 多设备同步冲突保护）。
  3. 外部主密钥配置 + fail-closed 启动（绝不在丢失密钥时静默生成新密钥覆盖数据）+ 独立离线密钥维护/轮换 CLI。
  4. `merge-preserve` 预览→确认令牌→带收据回执的导入/恢复流设计（可直接启发 MokkiNote Web 数据迁移向导）。
  5. SQLite DDL 与 schema version 标记在同一事务内原子提交。
- **需与用户确认取舍的 `chouchou` 增量业务**：
  - 加密账本（Ledger）、念念（Niannian）多模态 AI 日记、自定义个人背景图、Anthropic/OpenAI AI 写作助手、语音转写、SSO/OAuth2 —— 这些是否纳入 MokkiNote 首期范围，抑或作为后续版本/仅在导入 `chouchou` 库时归档保留？
  - **若未来需要兼容 `chouchou` 数据库导入**：除上述 `mymemos` 11 张表外，需注意 `ledger_record`/`ledger_tag`/`ai_credential` 为 `CHOUCHOU_MASTER_KEY_FILE` 加密密文，没有主密钥文件将无法解密还原明文（只能原样归档或跳过，并提示用户提供旧主密钥或改用 `ledgerbackup` 加密备份文件导入）。

---

## 4. MokkiNote 后端核心技术难点与风险评估

### 难点 1：SQLCipher 静态加密、密钥分离与明文旧库共存读取

1. **驱动选型与构建约束（高风险）**：
   - `old/mymemos` 使用纯 Go 的 `modernc.org/sqlite`（无 CGO），但**纯 Go `modernc.org/sqlite` 原生不含 SQLCipher 加密页引擎**。
   - 在 Go 生态中使用真 SQLCipher（全库页级 AES-256-CBC + HMAC-SHA512 加密），通常需选用 CGO 绑定（如 `github.com/mutecomm/go-sqlcipher/v4` 或基于官方 SQLCipher amalgamations 的 `mattn/go-sqlite3` 封装），或采用经充分验证的 WASM/CGO 方案（如 `ncruces/go-sqlite3` + SQLCipher VFS/构建）。**Windows 与 Linux 跨平台静态/交叉编译及 CI 工具链必须在 Phase 2 架构选型中实测拍板**。
   - **同进程双形态访问挑战**：MokkiNote 主库是 SQLCipher 加密库，而待导入的 `mymemos` 源库是**未加密的标准 SQLite 文件**。所选驱动必须能稳定支持在同一进程内通过不同连接参数分别打开加密目标库（设置 `PRAGMA key`）与明文只读快照库（不设 key / 兼容标准 SQLite 3 格式）。
2. **密钥分离与生命周期安全**：
   - **密钥绝不与数据库文件同目录/同备份存放**：支持通过环境变量、独立只读密钥文件（POSIX `0600` / Windows ACL 受限）或操作系统凭据库注入主密钥（KEK）。
   - **Fail-Closed 与首启探测**：对已存在的非空加密库，若未提供密钥或 `PRAGMA key` 后校验表（如 `SELECT count(*) FROM sqlite_master`）失败，必须**立即报错退出**，严禁重建/覆盖原库文件。
   - **密钥轮换（Rekey）与灾难恢复**：SQLCipher `PRAGMA rekey` 属于全库页重写操作，必须在停写维护模式或独占锁下执行，并在操作前强制完成加密校验备份；丢失主密钥意味着数据库永久不可解密，必须提供明确的“恢复密钥（Recovery Key）”导出提示与校验机制（类似 KEK 包装 DB Key，允许通过恢复密钥解包 DB Key 而无需重写全库，或提供离线 `rekey` CLI）。

### 难点 2：可选附件静态加密开关的迁移一致性与流式读取

1. **状态机与在线/切换一致性（高风险）**：
   - 用户可在系统设置中切换“附件静态加密（开/关）”。切换过程涉及大量文件重写，不能在单次 HTTP 请求中同步完成，也不能让系统停留在不可恢复的半加密状态。
   - **建议机制**：
     - **文件级自描述状态**：在 `attachments` 表中为每个附件独立记录 `encryption_state`（`plain` / `encrypted`）、`cipher_suite`、`wrapped_dek`、`nonce_prefix`、`chunk_size`、`content_sha256`（明文哈希），同时在系统配置中记录全局策略（`plain` / `migrating_to_encrypted` / `encrypted` / `migrating_to_plain`）。
     - **新写入立即遵循目标态**：切换为“加密”后，新上传附件立即按加密态写入，后台受控迁移任务分批转换历史 `plain` 附件。
     - **单文件原子切换**：读源文件校验 `content_sha256` → 写入 `<file>.enc.tmp` → `fsync` → 原子 `rename` 覆盖/切换路径 → 在数据库事务中更新该行 `encryption_state` 与密钥元数据 → 删除旧文件。任一步骤中断后重启任务可幂等继续，单个文件绝不损坏。
     - **锁与并发控制**：迁移单文件时对该 `attachment_id` 加细粒度行/内存互斥锁，避免并发删除或重复迁移；读取端始终依据该行自身的 `encryption_state` 解码，天然支持迁移过渡期的混合态无感访问。
2. **大媒体文件 HTTP Range 流式加密设计**：
   - 若整文件做单块 AES-GCM，视频/音频拖拽（HTTP `Range` 请求）将被迫每次把整个几十 MB 文件读入内存解密，造成 OOM 与高延迟。
   - **建议方案**：采用**分块认证加密（Chunked AEAD，例如每块 64KB AES-256-GCM，每块独立派生 Nonce 并在 AAD 中绑定 `attachment_uid || chunk_index || is_final_chunk`）**，支持 O(1) 随机偏移定位与原生 HTTP `206 Partial Content` 流式响应，同时防范块重排与截断攻击。
   - **缩略图与缓存泄密防护**：开启附件静态加密时，派生缩略图/预览缓存同样必须加密存储或仅在内存中按需生成，绝不能将明文缩略图静默落盘到 `.thumbnail_cache`。

### 难点 3：首次管理员初始化防并发抢注

1. **`old/mymemos` 的缺陷**：`store/user.go` L103–L122 仅使用进程内 `sync.Mutex`，且 `CreateUser` 公开接口在 `admin` 尚未创建时完全敞开，公网部署后刚启动的空实例存在被外部扫描器抢先注册为管理员的风险。
2. **MokkiNote 纵深防御方案**：
   - **数据库级强原子防并发**：使用 SQLite **`BEGIN IMMEDIATE`** 写事务，在独立单例表 `instance_bootstrap(singleton INTEGER PRIMARY KEY CHECK (singleton = 1), initialized_at INTEGER NOT NULL, admin_user_id TEXT NOT NULL)` 中执行插入（利用 `PRIMARY KEY` + `CHECK (singleton = 1)` 硬约束，即使多进程并发也绝对只可能成功一次），同事务写入首个管理员用户并关闭初始化标记。
   - **防公网启动窗口抢注**：建议支持首启自动生成高熵一次性 **`Setup Token`**（打印到服务端控制台日志或写入本地受限临时文件，亦可通过环境变量预设），Web 首次初始化页面提交管理员注册时必须携带该 Setup Token，成功初始化后立即作废并永久关闭公开初始化端点（返回 `403`/`410`）。

### 难点 4：TOTP 2FA 防重放、防爆破与锁死恢复

1. **并发重放漏洞**：`old/mymemos` 的 `verifyTwoFactorCode` 先读 `user_setting` 再内存比对 `step <= lastUsedStep` 后写回，**非原子 CAS**——同一 30 秒窗口内并发发起两个登录请求可能同时通过校验。MokkiNote 必须在数据库事务中使用条件更新（`UPDATE user_totp SET last_used_step = ? WHERE user_id = ? AND last_used_step < ?` 检查 `RowsAffected == 1`），恢复码消费同理使用 `UPDATE user_recovery_codes SET used_at = ? WHERE id = ? AND used_at IS NULL`。
2. **持久化限流**：放弃 `mymemos` 重启即清空的内存 map；采用持久化失败计数 + 指数退避锁定（同时覆盖密码阶段与 2FA 阶段，并对账号 + IP 维度分别限流）。
3. **两步登录态隔离**：密码通过但尚未完成 2FA 时，签发极短效（如 5 分钟）、单用途（`scope=2fa_challenge`）、绑定客户端上下文的一次性挑战令牌（Challenge Token），严禁下发正式会话 Cookie 或 Access Token。
4. **密钥与锁死兜底**：TOTP 密钥使用独立于 JWT 签名密钥的数据加密密钥（AES-256-GCM + AAD 绑定 `user_id`）存储；当个人自托管管理员同时丢失手机与恢复码时，提供**仅限本机运维执行的离线 CLI 命令**（如 `mokkinote admin reset-2fa --username ...`）作为受控兜底。

### 难点 5：多设备服务端优先同步与版本冲突保护

1. **`old/mymemos` 现状缺口**：完全没有实体版本号、`If-Match` / ETag 校验或同步变更日志，只有内存态 SSE 广播（断线即丢事件）和无条件覆写的 `UpdateMemo`。
2. **MokkiNote 后端设计要点**：
   - **单调变更序列 `sync_seq`**：在 SQLite 中维护单调递增的变更日志表 `change_log(seq INTEGER PRIMARY KEY AUTOINCREMENT, entity_type, entity_id, op, version, updated_at, actor_device_id)`，每次写操作在同事务追加一条日志。多端客户端通过 `GET /api/v1/sync/changes?since_seq=...` 做权威增量拉取；SSE/WebSocket 仅作为“有新 `seq`”的即时唤醒信号，彻底消除断线丢消息问题。
   - **严格乐观锁与冲突保护**：所有写接口（笔记编辑、思维导图更新、删除/归档、元数据修改）强制携带 `expected_version`（或 HTTP `If-Match`）。SQL 执行 `UPDATE notes SET ..., version = version + 1 WHERE id = ? AND version = ?`，`RowsAffected == 0` 时返回 **`409 Conflict`**，并在响应体返回服务端当前最新版本、内容与更新时间，由前端触发“保留我的/采用服务端/另存冲突副本”三选一解决流。
   - **删除墓碑（Tombstone）**：采用软删除 `deleted_at` + `change_log(op='delete')`，避免离线设备重新上线时错误复活已删除笔记或丢失删除同步。
   - **思维导图持久化并发粒度**：传统层级思维导图（树形 JSON/规范化节点表）天然具有结构整体性，首期推荐以**文档级快照 + 严格 `version` 乐观锁 + 历史版本/冲突副本**为主，避免细粒度局部节点合并导致的环路或孤儿节点损坏；同时在数据模型中为每个节点分配稳定 UUID（`node_id`），为后续精细化三方合并预留演进空间。

---

## 5. 待确认事项清单（供 Phase 1 汇总决策）

| 编号 | 待确认项 | 影响范围 | 后端建议 |
| :--- | :--- | :--- | :--- |
| **B1** | **真实 `mymemos` 生产库结构采样** | `mymemos` 迁移器 schema 适配与验收真实性 | 请用户提供真实生产库脱敏后的 `.schema` 导出、`system_setting` 中 `BASIC` 的 `schemaVersion`、`attachment.storage_type` 分布统计（不含任何笔记内容与凭证），用于提前验证是否存在未记录的自定义表/列。 |
| **B2** | **`old/chouchou` 增量功能取舍**（加密账本、念念 AI 日记、AI 写作助手、语音转写、私有背景图、SSO/OAuth2） | 后端表结构、API 范围、以及是否需要导入 `chouchou` 扩展表 | 建议 MokkiNote v1 聚焦核心笔记（Markdown + 传统层级思维导图 + 附件媒体库 + 标签/搜索 + 安全加密 + TOTP 2FA + 多设备同步 + `mymemos` 无损迁移）；`chouchou` 专属扩展功能待用户明确是否纳入 v1 或列为后续模块。 |
| **B3** | **多用户 vs 单用户定位与旧分享链接策略** | `users` 权限模型、首次初始化与 `memo_share` 迁移默认行为 | 默认按“个人/少量受邀用户自托管”设计（禁止开放注册），迁移旧 `memo_share` 默认置为禁用态并允许用户在导入向导勾选保留。 |
| **B4** | **旧附件 S3 / 绝对路径处理策略** | `mymemos` 迁移器附件导入体验 | 对 `LOCAL` 绝对路径提供旧数据目录根路径映射 + 安全前缀回退匹配；对 `S3` 默认保留元数据且脱敏跳过 Secret，是否需要支持迁移时输入 S3 凭证自动拉取回本地需确认。 |
| **B5** | **SQLCipher 驱动与构建链路选型** | Phase 2 后端技术栈（Go CGO SQLCipher vs 其他语言/驱动）与 Windows/Linux 打包 | 需与 `@architect` 在 Phase 2 联合验证真 SQLCipher + 同进程读取明文 SQLite 旧库在 Windows 与 Linux 下的构建、测试与性能表现。 |
| **B6** | **首启防抢注 Setup Token 机制** | 首次管理员初始化 UX 与部署运维 | 推荐启用首启一次性 Setup Token（控制台日志打印 / 环境变量可配），兼顾本地一键体验与公网部署防抢注安全。 |


---

## 6. Phase 2 总体设计交付摘要（T2-02，2026-11-22）

依据用户批准的 `DECISIONS.md`（DEC-009 Q1–Q8）及架构师定稿的 `ARCHITECTURE.md`、`DATABASE_SPEC.md`（29 表 + `notes_fts`），后端已完成 Phase 2 全部 3 份核心设计文档的 v1.0 Draft 撰写与全链路对齐：

1. **`mokkinote/docs/API_SPEC.md`（v1.0 Draft）**：
   - 冻结面向 Web/PWA 及未来 Windows/macOS/Android/iOS 客户端的统一版本化 REST `/api/v1` + SSE（`/api/v1/sync/events`、迁移与加密作业 SSE）契约。
   - 统一响应信封、`REVISION_CONFLICT`（`409` + `serverRevision` + `serverSnapshot`）、`SYNC_CURSOR_EXPIRED`（`410`）、`TWO_FACTOR_REQUIRED`（`428` + 5 分钟单用途 `challengeToken`）、`BOOTSTRAP_LOCKED`（`410`）、`Idempotency-Key` 写幂等键、`Cache-Control: private, no-store` 全局禁缓存头。
   - 完整覆盖 7 大业务域端点，并与 `@frontend`/`@ui-ux`/`@architect` 同步对齐：`data-material`（`material: glass|solid`）、`4 MiB` + `X-Chunk-SHA256` 分片上传、思维导图树校验上限（`depth <= 32`、`nodes <= 2000`、`<= 2 MiB`）、以及供 `<video>/<audio>` 原生 `206 Range` 播放而不 OOM 的短期单附件流式票据 `POST /api/v1/attachments/{attachmentId}/media-ticket`。
2. **`mokkinote/docs/MIGRATION_SPEC.md`（v1.0 Draft）**：
   - 补全 `old/mymemos`（`0.28.1` 11 表 + 全量 `proto/store/*.proto` 载荷字段）、历史 `<0.28` 兼容表（`resource`/`memo_organizer`/`webhook`/`tag`/`activity`/`migration_history`）以及 `old/chouchou`（`0.28.5` 15 张扩展表 + 3 个附件标记）到 `DATABASE_SPEC.md` 29 张目标表的**逐表逐字段 0 遗漏映射**。
   - 细化三件套（`.db`+`-wal`+`-shm`）先复制再只读打开、SQLite 字节 18–19 WAL 强检测与缺 WAL 警告、`PRAGMA table_xinfo()` 列级动态自省、评论与主笔记递归分离、`LOCAL` 绝对路径缺陷（`attachment_service.go:458-470`）安全后缀回退与 `EvalSymlinks`/Zip Slip 防护、`legacy_import_extensions` 无损保底归档、`import_entity_map` 幂等防重、staging + `BEGIN IMMEDIATE` 原子回滚，以及脱敏完整性对账报告 JSON Schema 与计数恒等式。
3. **`mokkinote/docs/SECURITY.md`（v1.0 Draft）**：
   - 将 S1–S17 强制安全红线全部落地为可实现、可测试的技术参数并与 `SEC-01` ~ `SEC-12` / `MIG-07` ~ `MIG-12` 建立 1:1 追踪矩阵。
   - 冻结 SQLCipher 4 参数与 KEK/DEK 双路径恢复信封、64 KiB 分块 AEAD（32B `MOKKIENC` 头 + `NoncePrefix(8B)||uint32(chunk_idx)` + 严格 AAD + `206 Range` 精确偏移计算）与 7 步单文件原子切换崩溃自愈状态机、Argon2id（`t=3, m=64MiB, p=4`）、`BEGIN IMMEDIATE` + `instance_bootstrap(singleton=1)` + 一次性 `Setup Token`、TOTP 事务级 CAS 防重放 + `auth_rate_limits` 持久化双维度限流 + 本地离线 CLI `mokkinote admin reset-2fa` 兜底，以及 SSRF `netguard` / CSP / XSS（永久移除 `additionalScript`）/ Path Traversal 规范。

### 提请 Phase 3 交叉评审重点核对项
1. **`DATABASE_SPEC.md` `attachments` 表缺失文件字段**：目前 `MIGRATION_SPEC.md` 约定缺失本地文件时写入 `storage_path=''` + `external_meta_json={"blobStatus":"missing_blob"}`，可在 Phase 3 与 `@architect` 确认是否提升为 `attachments.blob_status` 显式列（`'ready' | 'missing_blob' | 'external'`）以便媒体库列表直接索引筛选。
2. **`import_jobs.status` 枚举对齐**：`API_SPEC.md` 列出了 `uploading / snapshotted / preflight_failed / cancelled`，`DATABASE_SPEC.md` 当前 CHECK 约束为 `uploaded / dry_run_ready / running / completed / failed / rolled_back`，Phase 3 需与 `@architect` & `@frontend` 统一为完全一致的状态枚举。
3. **JSON 字段命名风格（`camelCase` vs `snake_case`）**：`API_SPEC.md` 统一响应/请求 JSON 使用 `camelCase`（如 `serverRevision`, `serverSnapshot`），`ARCHITECTURE.md` 示例中曾出现 `server_revision`/`server_snapshot`，Phase 3 需与 `@architect` & `@frontend` 锁定唯一命名规范并写入 `openapi.yaml`。


---

## 7. Phase 4–6 后端工程实现、实测验收与发布收口记录（2026-11-23）

### 7.1 独立后端模块总览（零复制旧代码、纯 SQLite + SQLCipher 4）

| 里程碑 | 交付包与文件 | 核心能力与安全红线落地 |
| :--- | :--- | :--- |
| **M1** | `go.mod` / `go.sum`、`internal/config/`、`internal/crypto/`、`internal/db/`、`internal/auth/`、`internal/httpapi/`、`cmd/mokkinote/` | SQLCipher 4.4.2 CGO 双池（`WritePool` `BEGIN IMMEDIATE` + `ReadPool` `query_only=ON`）与 Fail-Closed（S2/S3/S5）；KEK/DEK 双路径 `key-manifest.json`（S1/S4/S6/B1，`TOTPKey` 由 `KEKAttach` 派生跨轮换稳定）；Argon2id（`t=3, m=64MiB, p=4`）；64 KiB `MOKKIENC` 分块 AEAD 与 O(1) `DecryptRange`（S10）；单例 `instance_bootstrap` 防抢注 + `Setup Token` + M4 传输门禁（S12）；TOTP SQL 原子 CAS 防重放 + M8 挑战容错 + 持久化 `auth_rate_limits`（S13/S14/S15）；`media-ticket` 15m 单附件票据 + URL 日志脱敏（B3）；Cookie CSRF（`X-Requested-With: MokkiNote` + 同源校验）与 JWT-only 隔离。 |
| **M2** | `internal/sync/`、`internal/notes/`、`internal/attachments/`、`internal/mindmaps/`、`internal/auth/{settings,admin_users}.go`、`internal/httpapi/handlers_m2_*.go` | `sync_change_log` 增量拉取（`410 SYNC_CURSOR_EXPIRED`）与按 `ownerID` 隔离 SSE Hub（`SEC-11`）+ `Idempotency-Key`；笔记/评论分离/双向反链/标签与防窥 `tag_styles`/表情反应/收藏筛选/公开分享隔离（`SEC-04`）/参数化 FTS5（`SEC-01`）/实例 IANA 时区日历热力图；附件默认明文 `plain`（DEC-008）、EXIF 剥离、SVG `CSP: default-src 'none'`（`SEC-02`）、HTTP `206 Range`、S9 可选静态加密开关原子状态机（含 `FaultHook` 与全局 `409 OPERATION_IN_PROGRESS` 互斥）；独立层级思维导图 `MindmapDocumentV1`（环路/`depth<=32`/`nodes<=2000`/`<=2MiB`/样式白名单/`409 REVISION_CONFLICT`/关联笔记优雅降级）；SPA 静态目录托管与 `/api/v1/admin/settings`（永久拒 `additionalScript` DEC-009）。 |
| **M3** | `internal/migration/`（审查与异步/Windows 兼容加固）、`internal/httpapi/handlers_m3_migration.go`、`internal/httpapi/m3_migration_api_test.go`、`cmd/mokkinote/main.go` | 完成 `internal/migration/` 契约审查与 `StartExecute`/`Wait()` 拆分、`safeRename`/`safeLink` Windows AppContainer 兼容加固；打通 `attachments/blobs` 共享落盘根路径与启动前 `migSvc.Recover(ctx)` 崩溃自愈；完整挂载管理员 JWT-only 5 步迁移 API（兼容前端 `/uploads` 3 步分片、`/chunks` 直传、`/source-path`、`/preflight`、`/execute` 字符串/整数 `legacyUserId`、`/events` SSE、`/report` JSON/Markdown、`/cancel`、`/staging`）。 |
| **Phase 6** | `internal/config/config.go`（`AppVersion = "1.0.0"`）、`docs/DEPLOYMENT.md`、`docs/BACKUP_RESTORE.md` | 升级发布版本号至 `1.0.0`；补齐 Windows 原生 MinGW-w64 与 Linux/Docker 自托管部署手册、HTTPS 反代（Caddy/Nginx SSE+Range）配置、加密热备/密钥轮换（`rewrap-kek`/`rekey-db`）/裸机恢复（`keys recover`）/2FA 锁死离线重置（`admin reset-2fa`）操作手册及 SSD/CoW 诚实声明。 |

### 7.2 最终实测与红线复核

- **编译与版本验证**：使用 WinLibs MinGW-w64 `gcc 16.2.0` + `Go 1.27.4` + `CGO_ENABLED=1`：
  - `go vet -tags "sqlite_fts5" ./...`：**Exit Code 0**
  - `go build -tags "sqlite_fts5" ./cmd/mokkinote`：**Exit Code 0**，`./mokkinote.exe version` 输出 **`mokkinote 1.0.0`**（临时测试二进制已清理，工作区无残留 `.exe`）。
- **并发与全量测试**：`CGO_ENABLED=1 go test -tags "sqlite_fts5" -race -count=1 ./internal/...` **10/10 包全部 PASS**（零数据竞争）。
- **绝对只读红线**：`git -C old/mymemos status --short` 与 `git -C old/chouchou status --short` 均为空；`mokkinote/app.png` 全程零改动。
- **诚实边界声明**：所有自动化兼容测试均基于 `F1`~`F10` 合成旧库夹具实测 100% 通过；针对用户真实生产 `mymemos` 数据库副本的 L3 实库演练待用户提供副本后即可按 `DEPLOYMENT.md` 迁移向导直接执行。
