# MokkiNote（默栖）Phase 1 质量审计与测试规划报告（QA Report）

- **文档版本**：v1.0.0（Phase 1 审计基线）
- **编制角色**：测试工程师（`@qa`）
- **审计范围**：`old/mymemos`（第一优先级兼容基线）、`old/chouchou`（演进差异与历史测试证据对照）、`mokkinote`（全新独立架构质量与迁移验收规划）
- **核心原则**：**绝对只读隔离（Zero-Write on `old/`）**、**实事求是（严禁将推测或跳过项虚报为已验证）**、**数据零丢失优先（Migration Integrity First）**

---

## 1. 审计执行回执与核心红线声明

### 1.1 只读隔离核查命令与执行记录

本次审计全程严格遵守只读红线，未在 `old/mymemos` 或 `old/chouchou` 中运行任何会产生编译缓存、临时数据库、锁文件或格式化变更的命令。所有核查均通过只读目录枚举与静态文件读取完成：

| 序号 | 核查目的 | 实际执行的只读命令 | 结果摘要 |
| :--- | :--- | :--- | :--- |
| 1 | 核查 `old/` 顶层结构 | `Get-ChildItem -Path "old" -Depth 2 \| Select-Object FullName, Mode` | 确认存在 `old/mymemos` 与 `old/chouchou` 两套独立源码树 |
| 2 | 枚举 `old/mymemos` 后端测试与迁移 SQL | `Get-ChildItem -Path "old\mymemos" -Recurse -File \| Where-Object { $_.FullName -notmatch "\\node_modules\\" -and ($_.Name -match "(_test\.go\|\.test\.\|\.spec\.\|\.sql\|\.db\|\.sqlite)$") }` | 检出 **95 个 Go 测试文件**、**55 个 SQLite SQL 脚本**（54 个增量 + `LATEST.sql`）+ 1 个 Seed SQL |
| 3 | 枚举 `old/chouchou` 测试、SQL 与 QA 文档 | `Get-ChildItem -Path "old\chouchou" -Recurse -File \| Where-Object { $_.FullName -notmatch "\\node_modules\\" -and ($_.Name -match "(_test\.go\|\.test\.\|\.spec\.\|Tests?\.cs\|\.sql\|\.db\|\.sqlite\|\.md)$") }` | 检出 **134 个 Go 测试文件**、**4 个 C# 桌面测试文件**、**64 个 SQLite SQL 脚本**（含 5 份 `BASELINE_*.sql`）及 10 份 `docs/qa/*.md` 历史验收文档 |
| 4 | 枚举两套项目前端 Vitest 测试文件 | `Get-ChildItem -Path "old\mymemos\web\src", "old\mymemos\web\tests", "old\chouchou\web\src", "old\chouchou\web\tests" -Recurse -File \| Where-Object { $_.Name -match "(\.test\.\|\.spec\.)" }` | `old/mymemos/web/tests` 共 **26 个**测试文件；`old/chouchou/web/tests` 共 **56 个**测试文件 |
| 5 | 核查 `old/` 内是否存在真实 `.db`/`.sqlite` 文件 | `Get-ChildItem -Path "old\mymemos", "old\chouchou" -Depth 3 -File \| Where-Object { $_.Extension -in @(".db", ".sqlite", ".sqlite3", ".db-wal", ".db-shm") }` | **输出为空（0 个文件）**，确认 `old/` 内无任何现存真实数据库文件 |

### 1.2 当前“未验证范围”诚实标记（Unverified Scope & Evidence Boundary）

> [!IMPORTANT]
> 根据质量诚实红线，以下范围在 Phase 1 仅完成**静态源码与历史契约审计**，尚未获得运行态或真实数据验证，严禁在任何后续报告中将其标记为“已验证通过”：

1. **真实生产/历史 `mymemos` 数据库样本未验证**：
   - `old/mymemos` 与 `old/chouchou` 仓库内均只有 `.sql` 迁移脚本与测试代码，**没有任何真实 `.db` / `.sqlite` / `.db-wal` / `.db-shm` 样例文件**，也没有真实本地附件目录（`assets/`）。
   - `old/chouchou/docs/operations/sqlite-upgrade.md` 第 9 行及 `old/chouchou/docs/qa/development-evidence-summary.md` 第 48 行亦明确承认：*“The owner's deployed Claude-modified database and its attachment files have not been inspected or tested. 真实现网 SQLite schema、迁移记录、WAL、附件/配置均未读取；从未证明实际部署兼容。”*
2. **旧项目测试套件未在原目录直接动态执行**：
   - 为严格保护 `old/` 目录零写入（防止测试过程在 `old/` 生成临时文件或修改依赖缓存），Phase 1 采取静态源码审计，未对 `old/` 执行 `go test` 或 `pnpm test`。
3. **跨版本容器升级测试（Testcontainers）未执行**：
   - `old/mymemos/store/test/migrator_test.go`（`TestMigrationFromStableVersion`）与 `migrator_upgrade_test.go`（`TestMigrationFromV0262PreservesLegacyData`）依赖 Docker 容器拉取旧版镜像，在沙箱/无容器环境下默认 Skip。
4. **CGO / SQLCipher / `-race` 并发竞态与 Windows 原生边界未验证**：
   - 旧项目使用纯 Go `modernc.org/sqlite`（无静态加密），且历史记录显示因 Windows 环境未配置 CGO 编译器，`go test -race` 曾返回 `exit 2`（见 `old/chouchou/docs/qa/development-evidence-summary.md#L47`）。MokkiNote 引入 SQLCipher 后，其编译工具链、跨平台驱动绑定与 `-race` 竞态验证属于 Phase 2/3 必须落地的实测门禁。

---

## 2. 旧项目（`old/mymemos` 与 `old/chouchou`）测试资产与源码边界审计

### 2.1 现有测试资产全景对比

| 测试层级 / 目录 | `old/mymemos` 测试资产（文件数与覆盖重点） | `old/chouchou` 测试资产（新增/变更覆盖重点） | 审计评估与对 MokkiNote 的启示 |
| :--- | :--- | :--- | :--- |
| **存储层测试**<br>(`store/test/` & `store/`) | **18 个文件**：覆盖 `memo`、`memo_filter`、`memo_relation`、`attachment`、`attachment_filter`、`reaction`、`user`、`user_setting`、`user_identity`、`user_delete`、`idp`、`inbox`、`instance_setting`、`database_size`、`migrator`、`migrator_upgrade`。 | **31 个文件**（`store/test/` 28 个 + `store/` 3 个）：新增 `sqlite_preflight_test.go`、`sqlite_migration_test.go`、`sqlite_fixture_roundtrip_test.go`、`crypto_key_test.go`、`crypto_rotation_test.go`、`ai_credential_test.go`、`niannian_test.go`、`ledger_test.go`、`ledger_backup_test.go`、`user_theme_test.go`、`theme_lock_test.go`、`instance_timezone_test.go`。 | `old/chouchou` 建立的**写前只读预检（`mode=ro`）**、**DDL 与版本号同事务原子提交**、**合成旧库备份-迁移-校验-独立恢复闭环（Roundtrip）**是极佳的质量实践，MokkiNote 应继承其测试方法论，但需克服其“死板 DDL 匹配”缺陷。 |
| **API 与服务层测试**<br>(`server/router/api/v1/`) | **37 个文件**（`v1/` 10 个 + `v1/test/` 27 个）：覆盖 ACL 公开/受保护方法表（`acl_config_test.go`）、认证与 2FA 登录（`auth_service_test.go`、`user_twofactor_test.go`）、首用户并发注册防抢注（`user_service_registration_test.go`）、Memo/Attachment/Relation/Share/Reaction/User/IdP/SSE/AI 助手（`ai_assist_handler_test.go`、`ai_service_test.go`）、图片 EXIF 剥离（`attachment_exif_test.go`）。 | **51 个文件**（`v1/` 13 个 + `v1/test/` 38 个）：新增 `ai_assist_provider_test.go`、`ai_setting_test.go`、`niannian_*_test.go`（6 个文件）、`ledger_service_test.go`、`ledger_backup_handler_test.go`、`ledger_backup_internal_test.go`、`theme_service_test.go`、`theme_fix_test.go`、`instance_timezone_handler_test.go`。 | 两套项目在 API 层具有较扎实的单元/集成测试，尤其是**首用户并发抢注测试（12 协程并发仅产生 1 个 Admin）**、**TOTP 2FA 状态流转**、**分享 Token 越权访问评论附件拒绝**值得 MokkiNote 直接转化为验收基线。 |
| **文件服务与其它路由**<br>(`server/router/` & `server/`) | **5 个文件**：`cors_test.go`、`auth/token_test.go`、`fileserver/fileserver_test.go`（覆盖 `share_token`、HTTP Range、Live/Motion Photo、SVG CSP 头、HDR/ICC 敏感元数据缩略图回退）、`frontend_test.go`、`rss_test.go`。 | **9 个文件**：新增 `server/missing_key_test.go`、`server/private_cache_test.go`、`fileserver/private_cache_test.go`（强制私有附件/API `Cache-Control: no-store`）、`fileserver/theme_asset_test.go`。 | `fileserver_test.go` 对 SVG 注入防护（`Content-Security-Policy: default-src 'none'` + `X-Content-Type-Options: nosniff`）和 `private_cache_test.go` 对私有附件禁止缓存的断言必须纳入 MokkiNote 安全基线。 |
| **内部工具包测试**<br>(`internal/` & `cmd/`) | **35 个文件**：覆盖 `twofactor`（AES-GCM 加密/防重放/恢复码）、`netguard`（HTTPS 强制与私网/环回/云元数据 SSRF 拦截）、`filter`（CEL 过滤引擎）、`markdown`（解析/标签/渲染）、`motionphoto`、`ai`（OpenAI/Gemini/WebM）、`idp/oauth2`、`webhook`、`email`、`cron`、`scheduler`。 | **43 个文件**：新增 `cmd/memos/database_check_test.go`、`cmd/memos/keys_test.go`、`internal/securedata/protector_test.go`（Master Key / Scoped DEK / AAD 绑定）、`internal/ledger/summary_test.go`、`internal/ledgerbackup/crypto_test.go` & `format_test.go`、`internal/ai/chat/anthropic/anthropic_test.go`。 | `internal/twofactor`、`internal/netguard` 与 `internal/securedata` 的加密与边界测试设计清晰，为 MokkiNote 的 SQLCipher + 附件加密 + 2FA 测试提供了直接对照参考。 |
| **前端 Vitest 测试**<br>(`web/tests/`) | **26 个文件**：覆盖 Markdown 渲染安全与 XSS 净化（`memo-content-security.test.tsx`）、开放重定向防护（`redirect-safety.test.ts`、`auth-redirect.test.ts`）、路由守卫（`guards.test.tsx`）、编辑器本地缓存与粘贴上传（`memo-editor-cache.test.ts`、`memo-editor-paste.test.tsx`）、任务列表交互、Mermaid、日历与统计。 | **56 个文件**：新增 30 个测试文件，覆盖 AI 设置与权限、念念（`Niannian*.test.tsx` 6 个）、账本与加密备份（`Ledger*.test.tsx` 5 个）、背景主题与毛玻璃材质（`BackgroundTheme.test.tsx`、`material-theme.test.tsx`）、全局时区（`timezone*.test.tsx` 4 个）、桌面端边界与禁止离线草稿（`Desktop*.test.tsx` 7 个）。 | 现有前端测试均为基于 Vitest + `renderToStaticMarkup`/Testing Library 的组件/工具测试，**缺乏真实浏览器级 E2E 测试（如 Playwright）**，且 `old/chouchou` 记录了 `About`/`PrivateSession`/`BackgroundTheme` 存在历史 5000ms 超时未解问题。 |
| **Windows 桌面测试**<br>(`desktop/windows.tests/`) | 无（`old/mymemos` 无桌面端目录）。 | **4 个 C# MSTest 文件**：`LoginNavigationTests.cs`、`NavigationPolicyTests.cs`、`ProfileLifecycleTests.cs`、`WebViewCachePolicyTests.cs`。 | MokkiNote 首阶段聚焦 Web 端（预留未来多端统一 API），无需迁移桌面 WebView2 宿主，但其中“同源跳转白名单”与“私有数据不落地缓存”思想适用于 Web 安全测试。 |

---

### 2.2 SQLite 迁移版本清单与 Schema 演进边界

#### 2.2.1 `old/mymemos` SQLite 迁移历史（v0.2 ~ v0.28.1）

通过审计 [migrator.go](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/mymemos/store/migrator.go) 与 [LATEST.sql](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/mymemos/store/migration/sqlite/LATEST.sql)，`old/mymemos` 的版本推导规则为：`目录名(major.minor) + "." + (文件名序号 NN + 1)`。其最高迁移脚本为 `store/migration/sqlite/0.28/00__user_identity.sql`，对应 Schema 版本号为 **`0.28.1`**。

| 版本阶段 | 迁移脚本路径（`old/mymemos/store/migration/sqlite/`） | 核心结构变更与兼容关键点 |
| :--- | :--- | :--- |
| **v0.2 ~ v0.21** | `0.2/*` ~ `0.21/*`（共 33 个脚本） | 早期表结构演进：引入 `migration_history`（`0.8`）、`memo_relation`（`0.13`）、`inbox`（`0.17`）、`webhook`（`0.18`）、`reaction`（`0.20`），并在 `0.21/01__rename_uid.sql` 将 `resource_name` 统一重命名为 `uid`。**注意**：`< 0.22.0` 的数据库使用 `migration_history` 表记录版本，被 `checkMinimumUpgradeVersion` 阻断直接升级（要求先升至 `v0.25.3`）。 |
| **v0.22.x** (`0.22.1`~`0.22.4`) | `0.22/00__resource_storage_type.sql`<br>`0.22/01__memo_tags.sql`<br>`0.22/02__memo_payload.sql`<br>`0.22/03__drop_tag.sql` | 版本号迁入 `system_setting (name='BASIC')` 的 `schemaVersion` JSON 字段；`resource` 表增加 `storage_type`、`reference`、`payload`；`memo` 表引入 JSON `payload`（含 `tags`、`property`、`location`）并废弃独立 `tag` 表。 |
| **v0.23.x ~ v0.25.x** | `0.23/00__reactions.sql`<br>`0.24/00__memo.sql`、`01__memo_pinned.sql`<br>`0.25/00__remove_webhook.sql` | 清理失效 reaction；`memo` 表直接内联 `pinned INTEGER` 列；移除独立 `webhook` 表（迁入 `user_setting.key='WEBHOOKS'`）。 |
| **v0.26.x** (`0.26.1`~`0.26.5`) | `0.26/00__rename_resource_to_attachment.sql`<br>`0.26/01__drop_memo_organizer.sql`<br>`0.26/02__drop_indexes.sql`<br>`0.26/03__alter_user_role.sql`<br>`0.26/04__migrate_host_to_admin.sql` | **重大破坏性变更**：① `resource` 表重命名为 `attachment`；② 删除 `memo_organizer` 表；③ `user.role` 移除 `'HOST'` 枚举并将存量 `'HOST'` 全部更新为 `'ADMIN'`。 |
| **v0.27.x** (`0.27.1`~`0.27.5`) | `0.27/00__migrate_storage_setting.sql`<br>`0.27/01__add_idp_uid.sql`<br>`0.27/02__migrate_inbox_message_payload.sql`<br>`0.27/03__drop_activity.sql`<br>`0.27/04__memo_share.sql` | ① 存储设置迁移；② `idp` 表重建并新增 `uid TEXT NOT NULL UNIQUE`（将旧 `id` 格式化为 8 位十六进制）；③ 将 `activity` 表中的评论载荷内联迁移至 `inbox.message` JSON（`activityId` -> `memoComment{memoId, relatedMemoId}`）随后删除 `activity` 表；④ 新增 `memo_share` 表（含 `FOREIGN KEY (memo_id) REFERENCES memo(id) ON DELETE CASCADE`）。 |
| **v0.28.1**（`old/mymemos` 最新） | `0.28/00__user_identity.sql` | 新增 `user_identity` 表（`user_id`, `provider`, `extern_uid`），将 SSO 外部身份绑定从 `user.email` 剥离为显式关联表。 |

**`old/mymemos` 最终 11 张核心表清单**（据 [LATEST.sql](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/mymemos/store/migration/sqlite/LATEST.sql)）：
1. `system_setting` (`name` UNIQUE, `value` JSON/protojson, `description`) —— 承载 `BASIC`、`GENERAL`、`STORAGE`、`MEMO_RELATED`、`TAGS`（含正则标签背景色与 `blur_content` 模糊属性）、`NOTIFICATION`、`AI`（含 `providers`、`transcription`、`assistant`）。
2. `user` (`id`, `created_ts`, `updated_ts`, `row_status` ['NORMAL'|'ARCHIVED'], `username` UNIQUE, `role` ['ADMIN'|'USER'], `email`, `nickname`, `password_hash` bcrypt, `avatar_url`, `description`)。
3. `user_setting` (`user_id`, `key`, `value` JSON/protojson, UNIQUE(`user_id`, `key`)) —— 承载 `GENERAL`（含 `locale`、`memo_visibility`、6 套自定义 `theme`）、`SHORTCUTS`、`WEBHOOKS`、`REFRESH_TOKENS`、`PERSONAL_ACCESS_TOKENS`、`TWO_FACTOR`（TOTP 密文、Nonce、`last_used_time_step`、10 个恢复码 SHA-256 哈希）。
4. `memo` (`id`, `uid` UNIQUE, `creator_id`, `created_ts`, `updated_ts`, `row_status`, `content`, `visibility` ['PUBLIC'|'PROTECTED'|'PRIVATE'], `pinned` [0|1], `payload` JSON：`property{has_link,has_task_list,has_code,has_incomplete_tasks,title}`, `location{placeholder,latitude,longitude}`, `tags[]`)。
5. `memo_relation` (`memo_id`, `related_memo_id`, `type` ['REFERENCE'|'COMMENT'], UNIQUE(`memo_id`, `related_memo_id`, `type`)) —— **注意**：在 Memos 中，**评论（Comment）本质上也是一条 `memo` 记录**，通过 `memo_relation (type='COMMENT')` 关联到父 `memo`！
6. `attachment` (`id`, `uid` UNIQUE, `creator_id`, `created_ts`, `updated_ts`, `filename`, `blob` BLOB, `type` MIME, `size`, `memo_id` 可空, `storage_type` [''|'LOCAL'|'S3'|'EXTERNAL'，空或 `DATABASE` 表示存 `blob`], `reference`, `payload` JSON：`s3_object`、`motion_media`)。
7. `idp` (`id`, `uid` UNIQUE, `name`, `type`, `identifier_filter`, `config` JSON)。
8. `inbox` (`id`, `created_ts`, `sender_id`, `receiver_id`, `status`, `message` JSON)。
9. `reaction` (`id`, `created_ts`, `creator_id`, `content_id` 如 `"memos/{uid}"`, `reaction_type`, UNIQUE(`creator_id`, `content_id`, `reaction_type`))。
10. `memo_share` (`id`, `uid` UNIQUE, `memo_id`, `creator_id`, `created_ts`, `expires_ts` 可空)。
11. `user_identity` (`id`, `user_id`, `provider`, `extern_uid`, `created_ts`, `updated_ts`)。

#### 2.2.2 `old/chouchou` SQLite 增量表结构（v0.28.2 ~ v0.28.5）

[old/chouchou/store/migration/sqlite/LATEST.sql](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/chouchou/store/migration/sqlite/LATEST.sql) 在 `old/mymemos` (`0.28.1`) 全部 11 张表基础上，通过 `0.28/01` ~ `0.28/04` 新增了 **15 张表**（版本号推进至 **`0.28.5`**）：
- `0.28/01__crypto_keys.sql`（`0.28.2`）：`crypto_key`、`crypto_key_slot`、`ai_credential`
- `0.28/02__niannian.sql`（`0.28.3`）：`niannian_session`、`niannian_message`、`niannian_draft`、`niannian_session_image`、`niannian_confirmation`、`niannian_confirmation_image`
- `0.28/03__ledger.sql`（`0.28.4`）：`ledger_record`、`ledger_tag`、`ledger_request`、`ledger_tombstone`
- `0.28/04__theme_assets.sql`（`0.28.5`）：`user_theme`、`theme_asset`

---

### 2.3 旧项目核心路径已知脆弱点与质量隐患（Must-Fix in MokkiNote）

通过代码级走查，识别出两套旧项目在数据完整性、迁移可靠性与安全边界上的 **7 大脆弱点**，MokkiNote 必须在架构设计与测试矩阵中予以根治：

1. **【高危数据隐患】SQLite 外键约束长期被显式关闭（`_pragma=foreign_keys(0)`）**
   - **源码证据**：[old/mymemos/store/db/sqlite/sqlite.go#L49](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/mymemos/store/db/sqlite/sqlite.go#L49) 与 [old/chouchou/store/db/sqlite/sqlite.go#L50](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/chouchou/store/db/sqlite/sqlite.go#L50) 均硬编码了 `_pragma=foreign_keys(0)`。
   - **风险影响**：尽管 `LATEST.sql` 在 `memo_share` 等表声明了 `FOREIGN KEY (...) ON DELETE CASCADE`，但 SQLite 运行时根本未执行级联删除或引用校验。在用户真实长期使用的 `mymemos` 数据库中，**必然存在指向已物理删除笔记或已删除用户的孤儿记录**（如孤儿 `attachment.memo_id`、孤儿 `memo_relation`、孤儿 `reaction`、孤儿 `memo_share`、孤儿 `user_setting`）。
   - **QA 强制要求**：MokkiNote 自身数据库必须开启 `PRAGMA foreign_keys = ON` 保证强一致性；但在**导入 `mymemos` 旧库时**，迁移器必须具备**孤儿记录拓扑清洗与降级挂载机制**（例如：指向不存在 `memo_id` 的附件自动降级为“未关联笔记的独立附件 `memo_id = NULL`”，孤儿 `memo_relation`/`reaction` 记录到迁移报告并安全归档/跳过，绝不能因外键异常导致整个迁移事务崩溃）。

2. **【中危迁移隐患】`old/mymemos` 迁移 DDL 与版本号更新跨事务非原子 & 文件路径 URI 注入**
   - **源码证据**：[old/mymemos/store/migrator.go#L196-L205](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/mymemos/store/migrator.go#L196-L205) 先执行 `tx.Commit()` 提交 DDL，再在事务外调用 `s.updateCurrentSchemaVersion`；且 `sqlite.go#L49` 直接使用 `profile.DSN+"?_pragma=..."` 拼接查询串。
   - **风险影响**：若在 DDL 提交后、版本号写入前发生进程崩溃或断电，旧库将处于“表已变更但 `schemaVersion` 仍为旧值”的半迁移损坏态；若文件路径包含 `#`、`%`、`?` 或空格，直接拼接会导致 SQLite 打开被截断的错误路径。

3. **【高危兼容隐患】`old/chouchou` 写前预检（Exact DDL Match）过于死板，无法兼容增量演进的真实 `mymemos` 库**
   - **源码证据**：[old/chouchou/store/sqlite_preflight_test.go#L92-L123](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/chouchou/store/sqlite_preflight_test.go#L92-L123) 及 [old/chouchou/docs/operations/sqlite-upgrade.md#L7](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/chouchou/docs/operations/sqlite-upgrade.md#L7) 表明，`chouchou` 要求 `sqlite_master` 中的 DDL 文本归一化后与固定 `BASELINE_*.sql` 100% 相等，多一列、少一个索引、或存在历史遗留的 `migration_history` 表均直接报错拒绝。
   - **风险影响**：真实的 `mymemos` 数据库如果从 `0.18`、`0.21` 或 `0.24` 一路增量升级到 `0.28.1`，其 `ALTER TABLE` 产生的列物理顺序、约束格式或遗留的 `migration_history` 表往往与全新安装的 `LATEST.sql` 存在细微差异。
   - **QA 强制要求**：MokkiNote 的 `mymemos` 迁移器必须采用**基于 `PRAGMA table_info()` 的列级自省（Column Introspection）+ 宽容读取**，允许列顺序不同、允许存在 `migration_history` 历史表、允许存在未知扩展列（将其无损转存至扩展元数据并记入报告），仅在核心必选列缺失或 `PRAGMA integrity_check` 失败时阻断。

4. **【高危安全隐患】TOTP 2FA 密钥与 `system_setting.BASIC.secretKey` 强耦合，且 AI API Key 在 `mymemos` 中明文存放**
   - **源码证据**：[old/mymemos/internal/twofactor/twofactor_test.go#L11-L35](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/mymemos/internal/twofactor/twofactor_test.go#L11-L35) 与 [old/mymemos/proto/store/instance_setting.proto#L166-L168](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/mymemos/proto/store/instance_setting.proto#L166-L168)。
   - **风险影响**：`old/mymemos` 中用户的 `TWO_FACTOR.secret_ciphertext` 是用 `system_setting.BASIC.secretKey` 经 HKDF-SHA256 派生密钥加密的；而 `system_setting.AI` 中的 `providers[].api_key` 直接以 JSON 明文存放在 `system_setting` 表中。
   - **QA 强制要求**：迁移 `mymemos` 时，若管理员选择保留旧 2FA 绑定，迁移器必须在只读读取旧库 `BASIC.secretKey` 后，在内存中解密旧 `secret_ciphertext` 并立即使用 MokkiNote 的新密钥体系重新加密落盘（或提供安全的“迁移后强制重新绑定 2FA”选项）；对于旧库中的明文 AI API Key 或 OAuth `clientSecret`，必须加密转存或脱敏剥离，绝不在迁移报告或日志中回显明文。

5. **【中危安全隐患】2FA 暴力破解限流仅驻留内存 & 缺乏持久化锁定**
   - **源码证据**：[old/mymemos/docs/superpowers/specs/2026-06-06-2fa-and-ai-writing-assistant-design.md#L117-L122](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/mymemos/docs/superpowers/specs/2026-06-06-2fa-and-ai-writing-assistant-design.md#L117-L122) 明确写明 *“in-memory sliding-window limiter... acceptable to reset on restart”*。
   - **风险影响**：若攻击者触发容器/服务重启或利用多实例负载均衡，内存限流计数器即被绕过。MokkiNote 应将登录与 2FA 失败计数/冷却锁定状态持久化或绑定可靠防刷机制。

6. **【中危业务隐患】评论（Comment）与普通笔记（Memo）共用同一张 `memo` 表**
   - **源码证据**：`memo_relation` 表中 `type = 'COMMENT'` 的记录，其 `related_memo_id`（或 `memo_id`）指向的评论本身也存储在 `memo` 表中。
   - **风险影响**：如果 MokkiNote 采用全新的独立表结构（如将 `notes` 与 `note_comments` 或 `note_relations` 分离），迁移器在遍历 `memo` 表时若未先区分主笔记与评论笔记，会导致**所有评论被错误当作顶层独立笔记展示在时间流中**！这必须在迁移测试矩阵中设立专门用例（`MIG-01-04`）重点核验。

7. **【中危文件隐患】附件混合存储模式与本地路径跨平台兼容性**
   - **源码证据**：[old/mymemos/proto/store/attachment.proto#L10-L56](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/old/mymemos/proto/store/attachment.proto#L10-L56) 与 `store/attachment.go`。
   - **风险影响**：同一套 `mymemos` 数据库中，早期附件可能是 `storage_type=''` 或 `'DATABASE'`（二进制在 `attachment.blob`），中期改为 `'LOCAL'`（二进制在文件系统 `assets/{timestamp}_{filename}`，路径存于 `attachment.reference`），后期可能含 `'S3'` 或 `'EXTERNAL'`，且可能包含 Apple Live Photo / Android Motion Photo（`payload.motion_media` 成对出现）。迁移测试必须同时覆盖这 4 种模式及“数据库有记录但本地磁盘缺失文件”的优雅降级。

---

## 3. Phase 1 功能覆盖矩阵（Functional Coverage Matrix）

本矩阵完整梳理 `old/mymemos` 既有功能、`old/chouchou` 扩展功能与 **MokkiNote（默栖）** 核心需求，明确继承/重构策略与多层级自动化验证要求。

### 3.1 核心笔记与编辑器模块（`FM-NOTE`）

| 功能编号 | 功能名称 | 来源映射 (`mymemos` / `chouchou` / `MokkiNote`) | 兼容与实现要求 | 优先级 | 验证层级 (Unit/Int/E2E) | 核心验收准则（Acceptance Criteria） |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `FM-NOTE-01` | 笔记生命周期管理 (CRUD / 置顶 / 归档 / 回收) | `mymemos` (`memo` 表: `row_status`, `pinned`) | 完整兼容旧笔记 UID、创建/更新时间、置顶状态与 NORMAL/ARCHIVED 状态；支持软删除/归档与恢复 | P0 | Unit + Int + E2E | 创建、读取、更新、置顶、归档、彻底删除全链路状态一致；时间戳精度无损 |
| `FM-NOTE-02` | 现代化 Markdown 编辑器 | `mymemos` 基础编辑器 -> **MokkiNote 核心增强** | 支持 GFM（表格、任务列表 `- [ ]`/`- [x]`、删除线、脚注）、代码块语法高亮、数学公式 KaTeX、Mermaid 图表、工具栏快捷操作、大纲目录提取（Outline）、拖拽/粘贴上传附件、草稿防丢 | P0 | Unit + E2E | 勾选/取消任务列表项实时持久化；XSS 恶意载荷 100% 净化；大文档（>100KB）输入无明显卡顿 |
| `FM-NOTE-03` | 多级标签系统 (`#tag/subtag`) 与标签特殊属性 | `mymemos` (`memo.payload.tags` + `system_setting.TAGS`) | 支持正文 `#tag` 自动解析与独立标签管理、多级嵌套标签树、标签重命名/删除；兼容 `mymemos` 标签颜色与 **`blur_content`（内容防窥模糊遮罩）** 属性 | P0 | Unit + Int + E2E | 含中日韩字符、斜杠层级、数字下划线的标签解析准确；带 `blur_content` 的笔记默认模糊，点击后显式展开 |
| `FM-NOTE-04` | 笔记双链引用与评论 (`memo_relation`) | `mymemos` (`memo_relation`: `REFERENCE`, `COMMENT`) | 支持笔记间双向引用（Backlinks）与笔记下评论列表；正确区分顶层笔记与评论记录 | P0 | Unit + Int + E2E | 引用笔记删除或归档时反向链接优雅降级；旧库评论不会混入主笔记列表 |
| `FM-NOTE-05` | 笔记可见性、公开分享链接与表情反应 | `mymemos` (`visibility`, `memo_share`, `reaction`) | 支持 `PRIVATE` / `PROTECTED` / `PUBLIC`；支持生成带可选过期时间 (`expires_ts`) 的分享链接；支持 Emoji 反应 (`reaction`) | P1 | Unit + Int + E2E | 过期分享链接立刻返回 404/403；分享链接仅能访问目标笔记及其直接附件，严禁越权访问评论附件或其他私有笔记 |
| `FM-NOTE-06` | 全文检索、多维过滤与活动热力图 | `mymemos` (`internal/filter`, 日历热力图, 统计) + `chouchou` (全局 IANA 时区) | 支持关键词全文搜索、按标签/日期范围/置顶/是否有附件/是否有未完成任务组合过滤；支持按配置时区渲染年度/月度活动日历热力图并点击某日补记笔记 | P0 | Unit + Int + E2E | 特殊字符（`%`, `_`, `'`, `"`）搜索不报错且零 SQL 注入；跨时区（如 UTC+8 零点前后）日历计数与筛选完全一致 |
| `FM-NOTE-07` | 位置信息与快捷过滤器 (`location` & `shortcuts`) | `mymemos` (`memo.payload.location`, `user_setting.SHORTCUTS`) | 兼容旧笔记经纬度与地点名称展示/编辑；支持用户自定义常用过滤条件（Shortcuts） | P2 | Unit + Int | 旧库含 `location` 载荷与 `SHORTCUTS` 设置迁移后可正常读取与筛选 |

### 3.2 传统层级思维导图模块（`FM-MINDMAP` —— MokkiNote 新增核心需求）

| 功能编号 | 功能名称 | 来源映射 | 兼容与实现要求 | 优先级 | 验证层级 | 核心验收准则（Acceptance Criteria） |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `FM-MINDMAP-01` | 传统层级思维导图数据模型与 CRUD | **MokkiNote 新增** | 采用严格的**传统树形层级结构**（单一根节点 + 递归有序子节点 `id`, `parent_id`, `title/text`, `note/remark`, `collapsed`, `sort_order`, `style/tag`），禁止退化为仅 Mermaid 静态预览；支持独立导图文档或与 Markdown 笔记双向关联 | P0 | Unit + Int + E2E | 创建、读取、重命名、删除思维导图；树形结构序列化/反序列化（JSON）100% 无损，严禁产生环路（Cycle Detection） |
| `FM-MINDMAP-02` | 层级节点交互（增删改、折叠展开、拖拽重排） | **MokkiNote 新增** | 支持键盘快捷键（`Tab` 新增子节点、`Enter` 新增同级节点、`Delete/Backspace` 删除子树、`Space/双击` 编辑节点文本）；支持节点折叠/展开、跨父节点拖拽移动与同级排序、画布平移与缩放（Zoom/Pan/Fit） | P0 | Unit + E2E | 拖拽父节点到其自身的后代节点时必须被阻断（防环路）；删除父节点时子孙节点同步清理；1000+ 节点导图渲染与缩放流畅 |
| `FM-MINDMAP-03` | 思维导图与 Markdown 大纲双向转换及导出 | **MokkiNote 新增** | 支持将 Markdown 标题/列表大纲一键转化为层级思维导图，或将思维导图导出为标准层级 Markdown / JSON / 高清图片（PNG/SVG） | P1 | Unit + E2E | `H1~H6` 及多级列表转导图再转回 Markdown 层级语义保持一致；节点内特殊字符（HTML 标签、引号、换行）转义安全无 XSS |
| `FM-MINDMAP-04` | 思维导图版本控制与多设备同步 | **MokkiNote 新增** | 导图修改纳入统一的 Revision 版本号与多设备同步保护机制 | P0 | Int + E2E | 双端同时编辑同一导图时触发 `base_revision` 冲突保护，绝不静默丢弃任一端节点变更 |

### 3.3 附件管理与可选附件静态加密模块（`FM-ATTACH`）

| 功能编号 | 功能名称 | 来源映射 | 兼容与实现要求 | 优先级 | 验证层级 | 核心验收准则（Acceptance Criteria） |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `FM-ATTACH-01` | 多类型附件上传、EXIF 隐私剥离与多媒体预览 | `mymemos` (`attachment`, `attachment_exif_test.go`, `motionphoto`) | 支持图片/音视频/PDF/普通文件上传、大小限制校验、图片上传自动剥离敏感 GPS/EXIF 元数据（保留色彩 ICC/HDR chunk）、图片缩略图生成、音视频 HTTP Range 分段播放、兼容旧库 Apple Live Photo / Android Motion Photo | P0 | Unit + Int + E2E | 上传含 GPS EXIF 的 JPEG/PNG/WebP 后下载验证 GPS 标签已清除；HTTP `Range: bytes=0-1023` 返回 `206 Partial Content`；SVG 附件强制 CSP 防脚本执行 |
| `FM-ATTACH-02` | 可选附件静态加密（Optional Attachment Encryption at Rest） | **MokkiNote 新增核心安全需求** | 管理员可在设置中开启/关闭附件静态加密；开启后新附件落盘采用流式/分块认证加密（如 AES-256-GCM / ChaCha20-Poly1305 分块 AEAD，每文件独立 DEK 或唯一 Nonce + AAD 绑定 `attachment_uid`）；磁盘文件不得暴露原始 MIME 魔数 | P0 | Unit + Int + E2E | 开启加密后直接读取磁盘附件文件，文件头无 PNG/JPEG/PDF 魔数且熵值检验通过；通过授权 API 下载/预览/Range 播放时透明解密且 SHA-256 与原文件 100% 一致 |
| `FM-ATTACH-03` | 附件加密开关动态切换的原子迁移与回滚 | **MokkiNote 新增核心安全需求** | 当管理员将附件加密从「关闭 -> 开启」或「开启 -> 关闭」时，提供受控批处理转换（先写临时加密/解密文件 -> 校验 SHA-256/AEAD Tag -> 原子重命名替换 + 更新数据库单行加密状态）；中途失败可安全回滚或断点续跑，且支持新旧状态混合期间的透明读取 | P0 | Unit + Int | 注入磁盘满或中途杀死进程：已转换附件与未转换附件均可按各自元数据 `is_encrypted` 标志正常读取，0 字节损坏率为 0% |

### 3.4 数据库 SQLCipher 静态加密、认证与安全模块（`FM-SEC`）

| 功能编号 | 功能名称 | 来源映射 | 兼容与实现要求 | 优先级 | 验证层级 | 核心验收准则（Acceptance Criteria） |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `FM-SEC-01` | SQLCipher 全库静态加密与密钥管理 | **MokkiNote 新增核心安全需求**（对照 `chouchou` 的表级 DEK 升级为全库级 SQLCipher） | 全项目唯一数据库为 **SQLite + SQLCipher 静态加密**；主密钥（或 Passphrase 派生密钥）严禁硬编码或存入数据库自身，必须通过受保护外部配置/环境变量/密钥文件加载；支持离线密钥轮换（`PRAGMA rekey`）与加密备份恢复验证 | P0 | Unit + Int | 未提供密钥或提供错误密钥时，标准 `sqlite3` CLI 及应用程序均无法读取任何表结构或数据（文件头非 `SQLite format 3\000`）；`rekey` 轮换后新密钥可读、旧密钥拒绝 |
| `FM-SEC-02` | 首次管理员初始化与防并发抢注 | `mymemos` (`user_service_registration_test.go`) -> **MokkiNote 核心强化** | 全新空库首次访问强制进入管理员初始化向导；初始化接口具备数据库级唯一约束与互斥锁；初始化完成后自动关闭公开初始化通道 | P0 | Unit + Int + E2E | 20 个并发请求同时调用首次管理员初始化 API，严格只有 1 个返回成功并成为 Admin，其余 19 个返回 `AlreadyExists`/`Forbidden`，数据库中 Admin 数量恒为 1 |
| `FM-SEC-03` | TOTP 2FA 双因素认证与一次性恢复码 | `mymemos` (`internal/twofactor`, `user_twofactor_test.go`) | 支持生成 TOTP 密钥与 `otpauth://` 二维码、验证 TOTP 码后激活并一次性发放 10 个高熵恢复码（仅存 SHA-256/Argon2 哈希，常量时间比对）；记录 `last_used_time_step` 防止同一 30s 窗口内 TOTP 重放；持久化防爆破限流 | P0 | Unit + Int + E2E | 已开启 2FA 的账号仅凭密码登录必须返回 `2fa_required` 且不签发任何 Token；同一 TOTP 码二次提交必须被防重放拦截；连续 5 次错误触发锁定（重启服务不重置锁定） |
| `FM-SEC-04` | 会话管理、RefreshToken、PAT 与缓存隔离 | `mymemos` (`server/auth`) + `chouchou` (`private_cache_test.go`) | 支持设备会话列表查看与踢下线、Personal Access Token (PAT) 创建与吊销；所有私有 API、SSE 流、私有/受保护附件响应强制携带 `Cache-Control: private, no-store` | P0 | Unit + Int + E2E | 修改密码或禁用账号后，该用户所有存量 RefreshToken 与活跃会话立即失效；私有附件响应头含 `no-store` |

### 3.5 多设备同步与冲突保护模块（`FM-SYNC` —— MokkiNote 新增核心需求）

| 功能编号 | 功能名称 | 来源映射 | 兼容与实现要求 | 优先级 | 验证层级 | 核心验收准则（Acceptance Criteria） |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `FM-SYNC-01` | 服务端优先（Server-First）版本化 API 与增量同步协议 | `mymemos` (`sse_hub.go`) -> **MokkiNote 独立版本化 API (`/api/v1/...`)** | 为笔记、思维导图、标签、附件建立单调递增版本号（`revision` / `updated_ts` + 墓碑记录 `tombstone`）；提供基于游标 `since_revision` 的增量变更拉取 API 与 SSE/WebSocket 实时推送通知，预留未来桌面端/移动端接入契约 | P0 | Unit + Int + E2E | 设备 A 创建/修改/删除笔记或思维导图，设备 B 通过增量拉取与实时流在 <2s 内同步更新，且删除操作通过墓碑准确传达 |
| `FM-SYNC-02` | 多设备并发编辑冲突检测与保护 (`base_revision` CAS) | **MokkiNote 新增核心需求** | 客户端提交更新时必须携带 `base_revision`（或 `If-Match` ETag）；若服务端当前 `revision > base_revision`，拒绝静默覆盖（返回 `409 Conflict` 及服务端最新快照 + 差异对比），支持用户选择“保留我的版本 / 采用服务端版本 / 另存为冲突副本笔记” | P0 | Unit + Int + E2E | 模拟设备 A 与设备 B 基于同一 `revision=5` 并发修改：先提交者成功升至 `revision=6`，后提交者收到 `409 Conflict`，且支持一键保存冲突副本，**任何情况下零字数丢失** |
| `FM-SYNC-03` | 断线状态感知、防陈旧缓存回写与重连对账 | `chouchou` (`DesktopOnlineBoundary.test.tsx`) -> **MokkiNote Web 同步增强** | 网络断开时明确提示离线/未同步状态；网络恢复后先拉取服务端最新 `revision` 对账，禁止后台盲目重放过期写请求覆盖其他设备在断网期间提交的新数据 | P1 | Unit + E2E | 断网期间设备 B 已在服务端更新笔记，设备 A 恢复网络后检测到远端版本前进，弹出冲突保护提示而非静默覆盖 |

### 3.6 Web 数据迁移与完整性报告模块（`FM-MIG` —— 最高优先级）

| 功能编号 | 功能名称 | 来源映射 | 兼容与实现要求 | 优先级 | 验证层级 | 核心验收准则（Acceptance Criteria） |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `FM-MIG-01` | Web 端 `mymemos` 数据库上传/路径指定与只读快照预检 | **MokkiNote 最高优先级需求** | 管理员可在 Web 界面上传 `mymemos` SQLite 文件（支持同时上传 `.db`、`.db-wal`、`.db-shm` 及 `assets.zip` 附件包，或指定服务端本地只读目录）；系统先在隔离临时目录生成一致快照并以 `mode=ro` 执行结构自省与 Dry-Run 预览，**源库文件字节级 100% 不变** | P0 | Unit + Int + E2E | 迁移前后对源库文件计算 SHA-256 必须完全一致；Dry-Run 准确展示识别到的旧库版本、用户数、笔记数、评论数、标签数、附件数及潜在告警项 |
| `FM-MIG-02` | `mymemos` 全量数据无损迁移与幂等执行引擎 | **MokkiNote 最高优先级需求** | 将 `old/mymemos` 全部核心业务数据（笔记、标签、双链、评论、反应、分享、附件、用户设置、扩展 JSON 载荷）无损映射至 MokkiNote 独立表结构（SQLCipher 加密库）与可选加密附件存储；支持重复导入幂等去重与中途失败原子回滚 | P0 | Unit + Int + E2E | 详见第 4 节《`mymemos` 数据库兼容与迁移测试矩阵》（`MIG-01` ~ `MIG-12`） |
| `FM-MIG-03` | 迁移完整性对账报告生成与导出 | **MokkiNote 最高优先级需求** | 每次迁移（含 Dry-Run 与正式执行）自动生成结构化《数据迁移完整性对账报告》（支持 Web 查看与 JSON/Markdown 下载），包含：源库指纹、逐表源计数 vs 成功导入计数 vs 跳过/幂等计数 vs 降级/孤儿计数、附件字节校验结果、未知扩展字段保留明细 | P0 | Unit + Int + E2E | 对账报告中 `SourceCount == ImportedCount + SkippedIdempotentCount + QuarantinedOrphanCount` 恒等式 100% 成立；报告绝不泄露密码哈希、密钥或隐私正文 |

### 3.7 响应式布局、主题与旧版差异功能模块（`FM-UI` & `FM-LEGACY`）

| 功能编号 | 功能名称 | 来源映射 | 兼容与实现要求 | 优先级 | 验证层级 | 核心验收准则（Acceptance Criteria） |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `FM-UI-01` | 桌面/平板/移动端响应式布局与主题适配 | `mymemos` (6 套主题) + `chouchou` (360px/1012px/1280px 矩阵) -> **MokkiNote 响应式规范** | 覆盖 Mobile (`360x800`, `390x844`)、Tablet (`768x1024`)、Desktop (`1280x800`, `1920x1080`) 断点；侧边栏在移动端自动转为抽屉（Sheet/Drawer）；思维导图与 Markdown 编辑器在小屏下支持手势缩放与模式切换；支持深浅色主题及官方应用图标 `mokkinote/app.png` | P0 | Unit + E2E | 各断点下无水平滚动条溢出、无按钮遮挡、触控目标 `>= 40x40px`；首屏加载无白屏闪烁 |
| `FM-LEGACY-01` | 旧版选配扩展功能兼容边界（AI 助手 / 语音转写 / 念念 / 账本 / SSO / Webhook） | `mymemos` (AI 助手、STT、SSO、Webhook) / `chouchou` (念念、加密账本、自定义背景图) | **待阶段末用户决策项**：① 若用户选择在 MokkiNote 首期保留或暂缓 AI 助手/念念/账本/SSO，迁移器对旧库中相关表（`idp`、`user_identity`、`niannian_*`、`ledger_*`、`system_setting.AI`）的数据必须**至少做到安全识别、不报错阻断，并按决策导入或归档至保留快照** | P1 | Unit + Int | 即使旧库包含 `mymemos` 的 AI 设置或 `chouchou` 的 `0.28.5` 扩展表，迁移器也能精准识别并无损提取核心笔记与附件，绝不因扩展表存在而拒绝迁移 |

---

## 4. `mymemos` 数据库兼容与迁移测试矩阵（最高优先级）

> [!CAUTION]
> **`mymemos` 旧数据库 100% 兼容与零数据丢失是 MokkiNote 的第一生命线。**
> 所有迁移测试必须严格验证：**① 源文件只读零修改（前/后 SHA-256 校验）；② 数据内容、时间戳、关系链、附件二进制逐字节对账；③ 异常/孤儿/未知字段优雅容错且有据可查。**

### 4.1 十二大迁移测试维度与用例详表（`MIG-01` ~ `MIG-12`）

| 用例编号 | 测试场景类别 | 输入数据库与附件夹具构造（Input Fixture） | 核心测试步骤与被测行为 | 硬性断言指标（Pass Criteria） | 阻塞级别 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`MIG-01-01`** | **正常库：基础笔记与 Markdown 载荷** | `v0.28.1` 标准 SQLite 库：含 500 条笔记（覆盖 `NORMAL`/`ARCHIVED`、`PUBLIC`/`PROTECTED`/`PRIVATE`、`pinned=0/1`、含 GFM 任务列表/代码块/数学公式/Mermaid/Emoji/中日韩特殊字符、`payload` 含 `tags`、`property`、`location`） | 执行完整 Web 迁移导入至 MokkiNote SQLCipher 数据库 | 1. 500 条笔记计数、UID、正文 UTF-8 字节、`created_ts`/`updated_ts`、`pinned`、可见性、归档状态 100% 匹配；<br>2. `payload.tags` 全部准确建立标签索引；<br>3. `payload.location` 与 `payload.property` 无损保留 | **P0 Blocker** |
| **`MIG-01-02`** | **正常库：双链引用与评论分离** | 含 50 条 `memo_relation (type='REFERENCE')` 双链关系 + 30 条 `memo_relation (type='COMMENT')` 评论（评论本身在旧库 `memo` 表中） | 执行迁移并在 MokkiNote 中分别查询主笔记列表、笔记详情页双链面板与评论区 | 1. 50 条双链引用正反向跳转准确；<br>2. 30 条评论准确挂载在对应父笔记评论区，**且不会作为独立主笔记污染顶层笔记流**；<br>3. 评论上的 `reaction` 表情反应与评论附件保持绑定 | **P0 Blocker** |
| **`MIG-01-03`** | **正常库：附件全类型与 Live/Motion Photo** | 含 20 个 `DATABASE` 附件（`blob` 非空）、20 个 `LOCAL` 附件（位于 `assets/` 目录）、5 个 `S3` 附件、5 个 `EXTERNAL` 外链附件、2 组 Apple Live Photo / Android Motion Photo（`payload.motion_media`） | 导入数据库与 `assets/` 目录；测试开启/关闭“可选附件静态加密”两种目标配置 | 1. `DATABASE` 的 `blob` 与 `LOCAL` 的磁盘文件全部成功迁入 MokkiNote 附件存储，解密后 SHA-256 与源文件 100% 一致；<br>2. `S3` 与 `EXTERNAL` 元数据（`reference`、`s3_object`）及 `motion_media` 编组信息无损保留 | **P0 Blocker** |
| **`MIG-01-04`** | **正常库：系统设置、用户设置、分享与反应** | 含 `system_setting`（`TAGS` 颜色与 `blur_content`、`MEMO_RELATED`）、`user_setting`（`GENERAL`、`SHORTCUTS`、`WEBHOOKS`）、`memo_share`（含未过期与已过期）、`reaction`、`inbox` | 执行迁移并核验配置与关联实体 | 1. 标签颜色与 `blur_content` 模糊规则完整生效；<br>2. `SHORTCUTS`、`reaction`、`memo_share`（含 `expires_ts`）精确还原 | **P0 Blocker** |
| **`MIG-02-01`** | **多版本 Schema：`v0.26.x` & `v0.27.x` 旧库** | 分别构造 `v0.26.2`（无 `STORAGE` 设置、无 `idp.uid`、`activity` 表未删、无 `memo_share`、无 `user_identity`）和 `v0.27.5`（无 `user_identity`）的 SQLite 库 | 直接将 `v0.26.2` 和 `v0.27.5` 数据库交给 MokkiNote 迁移器导入 | 迁移器通过列级自省自动识别 `0.26.x` / `0.27.x` 结构，自动从 `activity` 表提取评论消息或平滑跳过缺失的新表，无需用户手动先找旧版 Memos 容器升级，数据 100% 迁入 | **P0 Blocker** |
| **`MIG-02-02`** | **多版本 Schema：`v0.22`~`v0.25` 早期表名库** | 构造 `v0.25.x` SQLite 库：表名仍为 `resource`（未改名 `attachment`）、仍存在 `memo_organizer` 表（`pinned` 在该表中）、`user.role` 存在 `'HOST'` | 交给 MokkiNote 迁移器导入 | 迁移器自动检测 `resource` 表并映射为附件、从 `memo_organizer` 提取 `pinned` 状态、将 `'HOST'` 角色映射为 `'ADMIN'`；并在报告中记录版本桥接日志 | **P1 High** |
| **`MIG-02-03`** | **多版本 Schema：`< v0.22` 远古库与 `chouchou` `v0.28.5` 库** | ① `< v0.22` 库（仅含 `migration_history` 表，无 `memo.payload`）；<br>② `chouchou` `v0.28.5` 库（含 `niannian_*`, `ledger_*`, `crypto_key*`, `user_theme`） | 交给 MokkiNote 迁移器执行预检与导入 | ① 对 `< v0.22` 库：若支持桥接则从 `tag`/`memo_resource` 提取，若超出支持下限则在预检阶段给出清晰的图文升级指引且零写入失败；<br>② 对 `chouchou` `v0.28.5` 库：绝不因多出 15 张表而拒绝，核心 11 张表数据 100% 导入，扩展表数据按用户策略归档保留 | **P0 Blocker** |
| **`MIG-03-01`** | **空库与极端边界数据库** | ① 0 字节空文件；② 非 SQLite 文件（如伪装成 `.db` 的文本/图片）；③ 刚执行完 `LATEST.sql` 但有 0 个用户、0 条笔记的空表库；④ 单条笔记正文 5MB + 单个附件 200MB | 依次提交给 Web 迁移接口 | ①② 在只读预检阶段立即拦截，返回明确的 `INVALID_SQLITE_FILE` 错误码；<br>③ 正常完成空导入，报告显示 `0 imported`，不报错崩溃；<br>④ 流式处理大字段与大附件，内存峰值受控（无 OOM） | **P0 Blocker** |
| **`MIG-04-01`** | **缺失附件资源与路径分隔符差异** | 构造含 10 个 `LOCAL` 附件的旧库：① 其中 3 个附件在 `assets/` 磁盘上文件丢失；② 1 个附件磁盘文件大小为 0（与 DB `size=4096` 不符）；③ `reference` 包含混用的 `assets\17000_a.png`（Windows `\`）与 `assets/17000_b.png`（Linux `/`）和相对前缀 `./assets/...` | 执行迁移并审查目标库与迁移完整性报告 | 1. **迁移整体不得因个别缺失附件而中断**，笔记正文与其余 6 个正常附件 100% 成功导入；<br>2. Windows `\` 与 Linux `/` 路径全部被正确归一化解析；<br>3. 3 个缺失文件与 1 个大小不符文件的元数据仍保留并标记 `status='MISSING_BLOB'`，在对账报告的「缺失/异常附件清单」中精确列出其 `uid`、`filename`、`reference` 与关联笔记 `uid` | **P0 Blocker** |
| **`MIG-05-01`** | **异常与损坏记录容错（孤儿记录与坏 JSON）** | 构造因旧库 `foreign_keys(0)` 产生的脏数据：① `attachment.memo_id = 9999`（该 memo 已删）；② `memo_relation` 指向已删 `memo_id`；③ `memo.creator_id = 8888`（该 user 已删）；④ 某条 `memo.payload` 为截断的非法 JSON `"{bad"`；⑤ 某条 `memo.created_ts = -1` 或 `0` | 执行迁移并检查目标库外键完整性与对账报告 | 1. 孤儿附件自动解除无效 `memo_id`（设为 `NULL` 独立附件）并挂载到管理员名下，附件文件零丢失；<br>2. 孤儿 `creator_id` 的笔记自动重映射至目标管理员账号并在报告中标注；<br>3. 非法 JSON `payload` 降级为空对象 `{}` 同时将原始坏字符串存入 `legacy_raw_payload`，笔记正文 `content` 正常导入；<br>4. 迁移后目标库执行 `PRAGMA integrity_check` 为 `ok` 且 `PRAGMA foreign_key_check` 为 0 行 | **P0 Blocker** |
| **`MIG-05-02`** | **SQLite 物理页损坏写前阻断** | 构造页级损坏的 `.db` 文件（`PRAGMA integrity_check` 返回非 `ok`） | 提交给迁移预检与导入接口 | 预检阶段执行 `PRAGMA quick_check` / `integrity_check` 发现物理损坏，立即阻断或提示“物理损坏仅允许强制挽救模式”，绝不污染当前 MokkiNote 主库 | **P0 Blocker** |
| **`MIG-06-01`** | **未知自定义字段、未知表与扩展 JSON 键值无损保留** | 在 `v0.28.1` 库中人为增加：① `memo` 表新增自定义列 `custom_mood TEXT DEFAULT 'calm'`、`word_count INTEGER`；② 新增自定义表 `custom_plugin_data(id INT, val TEXT)`；③ `memo.payload` JSON 中包含未定义的键 `{"customAiSummary":"...","weather":"rainy"}`；④ `user_setting` 包含未知 `key='CUSTOM_PREF'` | 执行迁移，检查目标库扩展元数据表/列及导出的迁移报告 | 1. **严禁像 `old/chouchou` 那样因存在未知列/表而拒绝迁移**；<br>2. `memo` 表未知列 `custom_mood`、`word_count` 及 `payload` 中的未知 JSON 键 `"customAiSummary"`、`"weather"` 100% 无损归档至该笔记的 `legacy_extensions` JSON 字段；<br>3. 未知表 `custom_plugin_data` 与未知 `user_setting` 记录被完整转储至 `migration_preserved_records` 表并在报告中列出 | **P0 Blocker** |
| **`MIG-07-01`** | **SQLite WAL/SHM 一致性与只读快照零副作用验证** | 构造处于 WAL 模式的源数据库 `memos_prod.db`，先写入 20 条新笔记但**不执行 `PRAGMA wal_checkpoint`**（使最新 20 条笔记仅存在于 `memos_prod.db-wal` 中），且文件名含特殊字符 `my memos #backup%25 (2026).db` | 1. 记录源目录下 `.db`、`.db-wal`、`.db-shm` 的 SHA-256 与 `mtime`；<br>2. 传入三文件进行迁移；<br>3. 迁移后再次校验源目录文件哈希与导入结果 | 1. 迁移器必须先将 `.db` + `.db-wal` + `.db-shm` 完整复制到受管隔离临时目录进行一致性快照合并/只读打开，**源目录所有文件 SHA-256 100% 不变，且源目录未产生任何残留文件**；<br>2. 仅存在于 `.db-wal` 中的最新 20 条笔记 100% 被成功读取并导入；<br>3. 若检测到 `.db` 处于 WAL 状态但用户未提供配套 `.db-wal` 文件，预检必须发出高危告警 | **P0 Blocker** |
| **`MIG-08-01`** | **重复导入幂等检测（Idempotency）** | 使用同一份 `mymemos` 数据库包：① 连续完整导入第 1 次和第 2 次；② 在第 1 次导入后，在 MokkiNote 中新增了 5 条原生笔记并修改了 2 条已导入旧笔记，随后再次导入同一旧库（或包含 3 条新增旧笔记的增量旧库） | 检查目标库记录总数、笔记内容与对账报告 | 1. 连续导入 2 次后，笔记总数、附件总数、标签总数、评论总数与第 1 次导入后完全相同（**0 重复创建**）；<br>2. 第 2 次导入对账报告显示 `SkippedIdempotentCount == SourceCount`；<br>3. 默认“安全合并/保留本地修改（Keep Newer / Do Not Overwrite）”策略下，已在 MokkiNote 中修改的 2 条笔记与新增的 5 条原生笔记**绝不被旧库旧版本回滚覆盖**；源库新增的 3 条旧笔记则被精准增量导入 | **P0 Blocker** |
| **`MIG-09-01`** | **中途失败原子回滚与临时文件清理** | 构造含 200 条笔记 + 50 个附件的旧库；在迁移进度达 60%（如写入第 30 个附件或更新数据库时）通过 Fault Injection 注入：① 磁盘空间不足 / IO Error；② Context 取消（用户点击取消迁移）；③ 数据库触发器/约束异常 | 检查失败后的 MokkiNote 数据库状态与附件磁盘目录 | 1. 数据库事务完整回滚（或仅保留已确认提交的安全批次检查点，不出现“数据库有附件记录但磁盘无文件”或“磁盘有孤儿临时文件但数据库无记录”的不一致状态）；<br>2. 本次失败产生的全部临时快照文件与半写入加密附件被 100% 清理；<br>3. 修复故障后重新发起迁移可 100% 成功 | **P0 Blocker** |
| **`MIG-10-01`** | **旧账号与新管理员映射安全** | 构造含 3 个用户的旧库：User 1 (`role='ADMIN'`, 启用 2FA, 含 3 个 RefreshToken 和 2 个 PAT)、User 2 (`role='USER'`, 含 50 条 PRIVATE 笔记)、User 3 (`row_status='ARCHIVED'`)；以及 `system_setting.AI` 中含明文 OpenAI `api_key` | 在已完成首次管理员初始化（Admin M）的 MokkiNote 实例中执行迁移（测试“单管理员归集模式”与“多用户保留模式”） | 1. **旧库中的 `REFRESH_TOKENS`、`PERSONAL_ACCESS_TOKENS` 及 `BASIC.secretKey` 必须 100% 作废，严禁直接迁入生效**（防止旧泄漏 Token 直接接管新系统）；<br>2. 当前已登录的 MokkiNote 管理员 Admin M 的密码、会话与 2FA 状态绝不被旧库覆盖锁定；<br>3. 若选择“归集至当前管理员”，所有笔记/附件所有权平滑映射至 Admin M，同时在扩展元数据记录原始 `legacy_creator_username`；若保留多用户，旧用户须经管理员激活或重置密码/2FA 后方可登录；<br>4. 旧库明文 AI `api_key` 与 IdP `clientSecret` 绝不在日志、API 或迁移报告中明文回显 | **P0 Blocker** |
| **`MIG-11-01`** | **迁移后端到端（E2E）读写搜与多设备同步闭环** | 完成 `MIG-01` ~ `MIG-10` 迁移后的 MokkiNote 实例 | 1. Web 端登录浏览迁移来的旧笔记、展开 `blur_content` 标签笔记、查看双链与评论；<br>2. 全文搜索旧笔记关键词与 `#标签`；<br>3. 打开一条旧笔记进行 Markdown 二次编辑并保存，关联新建一张层级思维导图；<br>4. 预览/下载旧附件（含图片缩略图与音视频 Range 拖动）；<br>5. 切换“可选附件静态加密”开关；<br>6. 模拟第二台设备通过同步 API 全量/增量拉取 | 1~6 步全链路 HTTP 200 / 功能 100% 正常；旧笔记二次编辑后 `revision` 正常递增并实时推送到第二台设备；旧附件在加密切换前后均可正常预览下载 | **P0 Blocker** |
| **`MIG-12-01`** | **迁移完整性对账报告准确性与脱敏审计** | 汇总上述正常、缺失附件、孤儿记录、未知字段、重复导入各场景生成的 JSON 与 Markdown 对账报告 | 自动化脚本解析报告 JSON Schema 并扫描敏感词 | 1. 报告计数恒等式 100% 闭合；<br>2. 抽样/全量内容 SHA-256 校验值与源库一致；<br>3. 正则扫描报告全文：**0 处出现 `password_hash`、`secretKey`、`secretCiphertext`、`api_key`、`clientSecret`、`token_hash` 或笔记私有正文** | **P0 Blocker** |

---

### 4.2 测试夹具（Fixtures）隔离构造方案与真库验证准入条件

#### 4.2.1 自动化合成测试夹具集（Synthetic Fixture Suite `F1` ~ `F10`）

由于 `old/` 目录内无任何现存 `.db` 文件且严禁向 `old/` 写入，QA 将在 `mokkinote/tests/fixtures/mymemos-generator/` 下编写**纯独立、可重复构建的 Go/SQL Fixture 生成器**，在测试运行期的 `t.TempDir()` 中动态生成以下 10 套标准化 SQLite 夹具：

| 夹具代号 | 对应 Schema 版本 | 构造方式与包含特征 | 服务的测试用例 |
| :--- | :--- | :--- | :--- |
| `F1-v0281-full` | `mymemos 0.28.1` | 基于 `old/mymemos/store/migration/sqlite/LATEST.sql` 结构，注入全覆盖测试数据（多用户、500 笔记、双链、评论、反应、分享、4 类附件、2FA、标签模糊、SSO Identity） | `MIG-01-*`, `MIG-08-01`, `MIG-10-01`, `MIG-11-01`, `MIG-12-01` |
| `F2-v0275-legacy` | `mymemos 0.27.5` | 不含 `user_identity` 表的 `0.27.5` 结构 + 标准业务数据 | `MIG-02-01` |
| `F3-v0262-legacy` | `mymemos 0.26.2` | 含 `activity` 表、未迁移 `inbox.message`、无 `idp.uid`、无 `memo_share`、无 `STORAGE` 设置 | `MIG-02-01` |
| `F4-v0250-pre-rename` | `mymemos 0.25.x` | 表名为 `resource`、含 `memo_organizer` 表、`user.role='HOST'` | `MIG-02-02` |
| `F5-chouchou-v0285` | `chouchou 0.28.5` | 含 `old/chouchou` 全部 26 张表（含 `crypto_key`、`niannian_*`、`ledger_*`、`user_theme`） | `MIG-02-03`, `FM-LEGACY-01` |
| `F6-empty-and-edge` | `0.28.1` / 非法文件 | 0 字节文件、随机二进制垃圾文件、仅 DDL 空表库、含 5MB 超长 Markdown 笔记库 | `MIG-03-01` |
| `F7-missing-assets` | `0.28.1` + 残缺 `assets/` | 含 `LOCAL` 附件但配套 `assets/` 目录故意缺失文件、0 字节文件、混用 `\` 与 `/` 路径 | `MIG-04-01` |
| `F8-dirty-orphans` | `0.28.1` (`foreign_keys=0`) | 注入孤儿 `attachment.memo_id`、孤儿 `memo_relation`、孤儿 `creator_id`、损坏 JSON `payload`、非法负数时间戳、以及篡改字节破坏 SQLite B-tree 页的副本 | `MIG-05-01`, `MIG-05-02` |
| `F9-custom-extended` | `0.28.1` + 自定义扩展 | `ALTER TABLE memo ADD COLUMN ...` 新增未知列、新增未知自定义表、`payload` 注入未知 JSON 属性 | `MIG-06-01` |
| `F10-wal-uncheckpointed` | `0.28.1` (WAL active) | 开启 `PRAGMA journal_mode=WAL`，写入数据并保持 `.db-wal` 未 checkpoint 合并，文件名含空格、`#`、`%` 与中文字符 | `MIG-07-01` |

#### 4.2.2 真实 `mymemos` 数据库验证准入条件（Real-DB Verification Gate）

> [!WARNING]
> **合成夹具（`F1`~`F10`）100% 通过仅代表“代码逻辑验收通过”，不等于“用户真实生产库迁移已验证”。**
> 要在最终交付报告中将「真实 `mymemos` 数据库迁移」从“未验证”升级为“已验证”，必须满足以下准入与执行条件：

1. **需用户提供的真实样例材料（或脱敏生产副本）**：
   - 用户实际使用的 `mymemos` SQLite 数据库文件**只读副本**（若原库开启了 WAL，**必须同时提供同时间点的 `.db`、`.db-wal`、`.db-shm`**，或停服/执行 `PRAGMA wal_checkpoint(FULL)` 后的一致性备份文件）。
   - 若使用了本地文件存储（`storage_type='LOCAL'`），需提供对应的 `assets/` 附件目录只读副本（或代表性抽样副本）。
2. **真库验证安全隔离规程**：
   - 真库样本不得放入 Git 跟踪目录，仅置于受保护的本地外部临时路径（并通过 `.gitignore` 严格拦截 `*.db`、`*.sqlite*`、`*.db-wal`、`*.db-shm`）。
   - 验证前先计算真库源文件 SHA-256；仅对**一次性拷贝副本**运行 MokkiNote Web 迁移与对账，验证完成后立即核对源文件 SHA-256 不变，并在测试报告中仅记录**脱敏后的结构版本、表行数对账结果与哈希校验结论**（严禁将用户真实笔记正文、用户名或密钥写入报告或提交 Git）。

---

## 5. 安全测试框架与阶段验收基线（Security Testing & Quality Gates）

### 5.1 十二大安全测试用例矩阵（`SEC-01` ~ `SEC-12`）

| 安全编号 | 威胁类别 | 攻击向量与测试载荷（Attack Vectors & Payloads） | 防御设计要求与预期安全行为 | 自动化测试类型 |
| :--- | :--- | :--- | :--- | :--- |
| **`SEC-01`** | **SQL 注入 (SQLi)** | 在全文搜索 `q`、标签过滤 `tag`、排序字段 `order_by`、分页游标 `cursor`、以及 `mymemos` 迁移器自省旧表名/列名时注入：`'; DROP TABLE notes; --`、`1' OR '1'='1`、`UNION SELECT sql FROM sqlite_master`、含反引号/双引号的恶意列名 | 1. 全量业务查询 100% 使用参数化预编译绑定（Prepared Statements）；<br>2. 动态排序字段严格限制在枚举白名单；<br>3. 迁移器动态读取旧库未知表名/列名时，标识符必须严格转义且仅通过只读连接查询，恶意载荷不得触发语法错误或越权数据回显 | Unit + Int |
| **`SEC-02`** | **跨站脚本攻击 (XSS)** | 在 Markdown 笔记正文、评论、标签名、思维导图节点标题/备注、用户昵称、文件名中注入：<br>① `<script>alert(1)</script>`、`"><img src=x onerror=alert(1)>`；<br>② `<span style="position:fixed;inset:0;z-index:99999">overlay</span>`（UI 遮挡攻击，参考 `old/mymemos/web/tests/memo-content-security.test.tsx#L40`）；<br>③ `[click](javascript:alert(1))`、`[click](data:text/html;base64,...)`；<br>④ `<iframe src="https://evil.example">`；<br>⑤ 上传内嵌 `<script>` / `onload` 的 `.svg` 或 `.html` 附件并直接访问 `/file/...` URL | 1. Markdown 渲染强制经过严格 `rehype-sanitize` 白名单：剥离 `<script>`、`on*` 事件、内联 `style`、`javascript:`/`vbscript:`/`data:text/html` 协议；<br>2. `iframe` 仅允许经过严格校验的受信任白名单域名或默认禁用；<br>3. 思维导图节点渲染采用纯文本 DOM 绑定（禁止 `dangerouslySetInnerHTML`）；<br>4. 附件直链服务对 SVG/HTML/未知 MIME 强制设置 `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline';` 与 `X-Content-Type-Options: nosniff`（或强制 `Content-Disposition: attachment`） | Unit + Int + E2E |
| **`SEC-03`** | **CSRF、CORS 与开放重定向** | ① 恶意第三方站点发起跨站 POST/PUT/DELETE 请求调用写接口或迁移接口；<br>② 携带 `Origin: https://evil.example` 请求 API 检查 `Access-Control-Allow-Origin`；<br>③ 登录跳转参数注入 `/auth?redirect=//evil.example`、`/auth?redirect=https://evil.example`、`/auth?redirect=javascript:alert(1)`、`/auth?redirect=/auth/callback`（参考 `old/mymemos/web/tests/redirect-safety.test.ts`） | 1. 状态修改 API 强制校验 `Authorization: Bearer` 头或双重 CSRF Token + Cookie `SameSite=Lax/Strict`；<br>2. CORS 严禁在 `Allow-Credentials: true` 时反射任意 `Origin`；<br>3. 登录 `redirect` 参数仅接受同源内部安全相对路径（以单斜杠 `/` 开头且非 `/auth*`） | Unit + Int + E2E |
| **`SEC-04`** | **越权访问 (IDOR / BOLA / BFLA)** | ① 未登录匿名用户访问 `PRIVATE` 或 `PROTECTED` 笔记、思维导图、附件、搜索接口；<br>② 普通用户 B 尝试读取/修改/删除用户 A 的 `PRIVATE` 笔记、思维导图、私有附件或用户设置；<br>③ 持有父笔记 `share_token` 的匿名访客尝试通过 `/file/{comment_attachment}?share_token=...` 访问该笔记下他人评论的附件（参考 `fileserver_test.go#L128`）或已过期分享链接；<br>④ 普通用户调用管理员专属 API（系统设置、附件加密切换、Web 数据迁移、用户管理）；<br>⑤ 已被归档/禁用（`ARCHIVED`）的用户持未过期 JWT 继续调用读写 API | 1. 所有资源查询与修改在 Storage/Service 层强制绑定 `owner_id` / `creator_id` 与可见性检查；<br>2. `share_token` 严格限定仅能访问被分享主笔记及其直接绑定的附件，且校验 `expires_ts > now`；<br>3. 管理员接口通过统一中间件强制校验 `role == ADMIN`；<br>4. 认证中间件实时或通过高频失效缓存校验用户 `row_status == NORMAL`，归档用户立即返回 `401/403` | Unit + Int |
| **`SEC-05`** | **路径穿越与文件逃逸 (Path Traversal / Zip Slip)** | ① 上传附件 `filename` 为 `../../etc/passwd`、`..\..\Windows\win.ini`、`a/../../b.png`、含空字节 `file.txt\x00.png`；<br>② 迁移旧库时篡改 `attachment.reference` 为 `../../../secret.key`、`C:\Windows\System32\cmd.exe`、`\\evil-server\share\file`（UNC 路径）；<br>③ Web 迁移上传的 `assets.zip` 压缩包内包含 `../../outside.sh` 条目（Zip Slip）或软链接（Symlink/Reparse Point） | 1. 所有文件名强制 `filepath.Base` 清洗并使用服务端生成的 UUID/安全路径存储，绝不信任客户端路径；<br>2. 迁移器读取 `LOCAL` 附件与解压 ZIP 时，强制校验解析后的规范化绝对路径（`filepath.EvalSymlinks` + `filepath.Clean`）严格位于受管 `assets` 根目录内部（拒绝 `..`、拒绝 UNC 路径、拒绝符号链接/Junction 越界） | Unit + Int |
| **`SEC-06`** | **暴力破解、TOTP 重放与 DoS 防护** | ① 对管理员账号高频并发尝试错误密码登录；<br>② 通过密码校验后，对 6 位 TOTP 验证码或恢复码发起高频穷举；<br>③ 触发限流锁定后尝试重启服务或换 IP 继续穷举；<br>④ 抓包截取刚刚成功登录的合法 TOTP 验证码，在同一 30 秒时间窗口内二次重放登录；<br>⑤ 使用同一个恢复码第二次登录；<br>⑥ 发送 100MB 超大 JSON 请求体或嵌套 500 层的恶意思维导图树结构 | 1. 登录与 2FA 验证实施持久化（或写库记录）的滑动窗口速率限制与指数退避锁定（如 15 分钟内连续 5 次失败锁定账号 15 分钟，重启服务不丢失锁定状态）；<br>2. 验证 TOTP 时强制校验 `time_step > last_used_time_step` 并原子更新，同一时间步二次提交 100% 拒绝；<br>3. 恢复码使用常量时间比对（`subtle.ConstantTimeCompare`）且一旦消费立即原子标记 `used=true`；<br>4. 强制限制请求 Body 大小、附件大小上限与思维导图最大节点数/最大树深（如深度 `<= 50`） | Unit + Int |
| **`SEC-07`** | **会话劫持与私有缓存泄漏** | ① 检查登录 Cookie 属性是否缺失 `HttpOnly`、`SameSite`、`Secure`（HTTPS 下）；<br>② 用户修改密码、开启/重置 2FA 或管理员禁用该用户后，使用修改前签发的旧 AccessToken / RefreshToken 请求 API；<br>③ 检查私有笔记 API、思维导图 API、私有附件下载（含原图、缩略图、`206 Range` 响应）的 HTTP 响应头是否允许浏览器或代理服务器缓存 | 1. RefreshToken Cookie 强制 `HttpOnly; SameSite=Lax/Strict`；<br>2. 修改密码/重置 2FA 时原子递增用户 `token_version` 或清空 `refresh_tokens`，旧令牌立即失效；<br>3. 所有非 `PUBLIC` 资源及所有认证 API 响应头强制包含 `Cache-Control: private, no-store`（参考 `old/chouchou/server/router/fileserver/private_cache_test.go`） | Unit + Int |
| **`SEC-08`** | **SQLCipher 密钥分离、防泄漏与轮换** | ① 直接用十六进制/文本工具读取 MokkiNote 的 `.db`、`.db-wal` 文件，搜索明文笔记关键字或 `SQLite format 3` 头；<br>② 检查 SQLCipher 密钥是否被写入数据库表、前端打包产物、Git 仓库或日志输出；<br>③ 使用错误密钥或空密钥启动服务；<br>④ 执行 SQLCipher 密钥轮换（`rekey`）并在轮换前后用新旧密钥分别尝试打开数据库 | 1. 数据库文件前 16 字节为高熵随机盐而非 `SQLite format 3\000`，全文件搜索不到任何业务明文字符串；<br>2. 密钥与数据库物理分离存储，启动时校验密钥文件权限；<br>3. 错误密钥启动立即 Fail-Closed 退出且不破坏原加密库；<br>4. 轮换完成后仅新密钥可解锁，所有日志与报错信息零密钥字节泄漏 | Unit + Int |
| **`SEC-09`** | **可选附件静态加密与防篡改 (AEAD)** | ① 开启附件加密后，在磁盘上直接读取附件文件；<br>② 在磁盘上篡改加密附件密文的任意 1 个字节，或将用户 A 的附件密文文件与用户 B 的附件密文文件在磁盘上互换文件名（Cross-Attachment Swap Attack）；<br>③ 在附件加密「开启 <-> 关闭」批量转换过程中注入 I/O 失败 | 1. 磁盘密文无原始文件魔数；<br>2. 解密时严格校验 AEAD Auth Tag 及绑定的 AAD（含 `attachment_uid`、`owner_id`、`chunk_index`），篡改字节或互换文件立即触发认证失败（Fail-Closed 返回错误，绝不输出损坏明文）；<br>3. 加密状态切换具备单文件原子替换与失败回滚保护 | Unit + Int |
| **`SEC-10`** | **首次管理员初始化防并发抢注** | 在全新未初始化的 MokkiNote 实例上，使用 `sync.WaitGroup` 启动 20 个并发协程/HTTP 客户端同时提交不同用户名的首次管理员注册请求 | 数据库事务锁与唯一约束确保**严格只有 1 个请求成功创建 ADMIN 角色账号**，其余 19 个请求全部失败；初始化完成后系统状态永久锁定为 `initialized=true`，后续任何匿名调用初始化接口均返回 `403 Forbidden` | Unit + Int |
| **`SEC-11`** | **多设备同步防篡改与防跨租户订阅** | ① 客户端伪造极高的 `base_revision=999999` 或篡改 `owner_id` 企图强制覆盖服务端数据；<br>② 用户 B 连接 SSE/WebSocket 同步流企图订阅用户 A 的笔记或思维导图变更事件 | 1. 服务端版本号完全由服务端事务单调生成，不信任客户端传入的目标版本号，`base_revision != current_revision` 一律返回 `409 Conflict`；<br>2. 实时同步流严格按当前认证会话的 `user_id` 隔离推送通道 | Unit + Int |
| **`SEC-12`** | **SSRF 服务端请求伪造防护** | 在链接元数据预览（`GetLinkMetadata`）、Webhook URL 或可选 AI Provider Endpoint 中输入：`http://127.0.0.1:8080`、`https://localhost/admin`、`https://169.254.169.254/latest/meta-data/`、`https://10.0.0.1`、`https://192.168.1.1`、`https://[::1]/`、`file:///etc/passwd`、以及指向 `127.0.0.1` 的 DNS Rebinding 域名 | 继承并强化 `internal/netguard`：强制校验协议白名单，并在自定义 `net.Dialer.Control` 连接建立阶段对实际解析出的目标 IP 执行环回（Loopback）、私网（RFC1918）、链路本地（Link-Local / 云元数据 `169.254.0.0/16`）、IPv6 ULA 拦截，彻底阻断 DNS Rebinding | Unit + Int |

---

### 5.2 Phase 1 ~ Phase 6 阶段质量门禁与验收基线（Stage Acceptance Baselines）

为确保 MokkiNote “先审计、后设计、再开发、最后验收”，制定以下各阶段硬性准出标准（Exit Criteria）：

| 阶段 | 核心质量交付物 | 硬性准出条件（Exit Criteria —— 未达标禁止进入下一阶段） |
| :--- | :--- | :--- |
| **Phase 1：现状审计与测试规划**（当前阶段） | `architect-report.md`、`backend-report.md`、`frontend-report.md`、`devops-report.md`、`qa-report.md`、`claude-advisor-report.md` | 1. `old/mymemos` 与 `old/chouchou` 100% 只读零修改；<br>2. 旧库全部 11+15 张表、迁移历史、脆弱点、功能矩阵、迁移测试矩阵与安全测试框架全部落盘；<br>3. 明确列出未验证范围（如缺失真库 `.db`）与待用户决策项 |
| **Phase 2：架构设计与契约冻结** | 数据库 Schema 设计（含 SQLCipher）、API 契约（OpenAPI/Proto）、`mymemos` 字段级迁移映射表、测试计划文档（`TEST_PLAN.md`） | 1. 架构、后端、前端、QA 四方交叉评审通过；<br>2. `mymemos` 全部 11 张表、所有 JSON/Protobuf 载荷字段与 4 类附件在设计文档中均有 1:1 映射或无损归档字段，0 遗漏；<br>3. SQLCipher 密钥方案、附件加密 AEAD 方案、防并发抢注方案通过安全评审 |
| **Phase 3：核心后端与数据迁移引擎开发** | SQLCipher 存储层、认证/2FA、笔记/思维导图/附件/同步 API、`mymemos` 迁移引擎、合成夹具生成器（`F1`~`F10`）及 Go 单元/集成测试 | 1. 后端单元测试与集成测试 100% 通过（0 Failed）；<br>2. **合成迁移夹具 `F1`~`F10` 对应测试（`MIG-01` ~ `MIG-10`, `MIG-12`）100% 实测通过**；<br>3. 安全测试 `SEC-01`、`SEC-04` ~ `SEC-12` 后端自动化用例 100% 通过；<br>4. 源库文件迁移前后 SHA-256 只读不变断言 100% 通过 |
| **Phase 4：前端开发与前后端联调** | 现代化 Markdown 编辑器、传统层级思维导图组件、Web 迁移向导与对账报告 UI、响应式布局、多设备同步前端及 Vitest 测试 | 1. TypeScript 类型检查（`tsc --noEmit`）、Linter、前端构建（`build`）0 错误；<br>2. 前端 Vitest 组件与安全测试（含 `SEC-02` XSS、`SEC-03` 重定向、`FM-MINDMAP-*` 思维导图树操作）100% 通过 |
| **Phase 5：全链路集成、安全与迁移专项验收** | E2E 自动化测试套件、全量测试报告（`TEST_REPORT.md`）、安全审计报告（`SECURITY_AUDIT.md`）、迁移验收报告 | 1. 端到端闭环 `MIG-11-01`（迁移后读/写/搜/思维导图/附件/加密切换/跨设备同步）100% 实测通过；<br>2. Desktop/Tablet/Mobile 响应式断点与官方图标 `app.png` 核验通过；<br>3. 若用户已提供真实/脱敏 `mymemos` `.db` 样本，完成真库副本迁移与对账验证；若用户未提供，在报告中如实维持“合成夹具 100% 验证通过，真库待用户提供后执行生产门禁” |
| **Phase 6：交付打包与文档收口** | 16 份规定核心文档、构建产物与 SHA-256 清单、发布说明（`RELEASE_NOTES.md`） | 1. Git 工作树干净，`.gitignore` 严格排除所有 `.db`/`.key`/`.env`/测试临时产物，0 敏感信息入库；<br>2. `old/mymemos` 与 `old/chouchou` 最终复核仍保持 100% 原始未修改状态 |

---

## 6. 关键质量风险登记册与需向用户确认的决策项

### 6.1 最高优先级质量风险登记册（Top Quality Risks）

| 风险编号 | 风险描述 | 严重度 | 触发根因 | 缓解与验证对策 |
| :--- | :--- | :--- | :--- | :--- |
| **QR-01** | **缺失真实 `mymemos` `.db` 生产样本导致的隐性 Schema 差异风险** | **高 (High)** | `old/` 目录内仅有源码与 `.sql` 脚本，无真实 `.db` 文件；用户实际运行的数据库可能经历过跨版本增量升级或手工修改 | 1. 迁移器禁止采用 `chouchou` 式的死板 DDL 文本比对，必须采用 `PRAGMA table_info()` 列级自省 + 未知列/表无损归档；<br>2. 通过 `F1`~`F10` 覆盖 `0.25`~`0.28.5` 及脏数据场景；<br>3. 提请用户提供脱敏或只读 `.db` 样本进行真库预演 |
| **QR-02** | **旧库 `_pragma=foreign_keys(0)` 遗留孤儿记录引发新库外键冲突** | **高 (High)** | `old/mymemos` 长期关闭外键约束，真实库极可能含指向已删笔记的附件、评论或关联关系 | 迁移引擎在导入阶段按拓扑顺序（`user` -> `memo` -> `memo_relation` -> `attachment` -> `reaction`/`memo_share`）导入，对悬空外键执行自动降级（如孤儿附件 `memo_id` 置空保留文件）并记入对账报告 |
| **QR-03** | **Windows 下 SQLCipher (CGO) 编译与文件句柄释放竞态** | **中 (Medium)** | SQLCipher 依赖 C 编译链（CGO）或特定加密驱动；Windows 下 SQLite 文件若未关闭全部连接池句柄（含 `-wal`/`-shm`），重命名或清理临时快照会报 `EBUSY` / `Access Denied` | 1. 在 Phase 2 优先验证 Windows/Linux 下 SQLCipher 驱动编译与 `-race` 测试；<br>2. 迁移快照与附件原子替换必须显式 `db.Close()` 并校验证明句柄释放后再操作文件系统 |
| **QR-04** | **附件加密开关切换期间的大体积附件 I/O 中断风险** | **中 (Medium)** | 当附件总量达数 GB 时，全量开启/关闭附件静态加密耗时较长，若中途断电或磁盘满可能留下半加密状态 | 每个附件表记录必须拥有独立的 `encryption_state` 与 `key_id`/`nonce` 字段；转换采用“单文件写临时文件 -> 校验 -> 原子替换 -> 单行事务更新”流水线，支持任意时刻中断与断点续跑 |

### 6.2 需在 Phase 1 末向用户确认的 QA 相关问题

1. **真实 `mymemos` 数据库样本可用性**：
   - 您手头是否有一份正在使用或历史备份的 `mymemos` `.db`（及配套 `.db-wal` / `assets/`）文件，可在 Phase 3/5 放入受保护的本地非 Git 临时目录供我们进行只读迁移实测？如果暂时没有，我们是否以 `F1`~`F10` 十大合成夹具（覆盖 `v0.25`~`v0.28.1`、WAL、孤儿记录、缺失附件、未知字段）作为自动化验收基线？
2. **旧版特定扩展功能的迁移取舍**：
   - `old/mymemos` 中的 **AI 写作助手 / 语音转写（STT） / OAuth2 SSO / Webhook**，以及 `old/chouchou` 中的 **念念（AI 日记会话） / 个人加密账本（Ledger） / 自定义背景图主题**，在 MokkiNote 首阶段是否需要作为活跃业务功能实现？还是仅要求迁移器在遇到这些表/设置时做到“安全识别并无损归档保留，不阻塞核心笔记与附件迁移”？
3. **多用户旧库向 MokkiNote 迁移时的账号归属策略**：
   - 如果导入的 `mymemos` 旧库包含多个用户账号，您希望默认将所有旧笔记与附件**统一归集到当前 MokkiNote 管理员名下**（同时在元数据中保留原创建者标识），还是在 MokkiNote 中**按原用户名创建对应普通用户账号**？


---

## 7. Phase 2 总体测试规划更新记录（T2-05 执行摘要）

- **更新日期**：2026-11-22（Phase 2 总体设计阶段）
- **决策依据**：用户已正式批准 `DECISIONS.md` DEC-009（Q1–Q8），确认现网运行 `mymemos`、采纳三层迁移验证（`F1`~`F10` 合成夹具 + 无正文 `.schema` 采样 + 真库副本演练）、SQLCipher 标准 CGO 静态加密、附件默认不加密（可选开启 + 64KB 分块 AEAD 支持 HTTP `206 Range`，禁明文缩略图落盘）、首次初始化数据库级防并发抢注 + 一次性 `Setup Token`、移除高危 `additionalScript` 任意 JS 注入。
- **核心交付文件**：已正式撰写并落盘 [mokkinote/docs/TEST_PLAN.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/TEST_PLAN.md)（v1.0 Draft）。

### 7.1 `TEST_PLAN.md` 核心设计要点摘要

1. **十层测试验证金字塔（L0 ~ L10）**：
   - 确立从 `L0 纯逻辑单元测试` → `L1 存储层与 SQLCipher 页级加密集成测试` → `L2 REST API (/api/v1) 与 SSE 契约测试` → `L3 mymemos 迁移闭环测试 (F1~F10)` → `L4 安全红线专项测试 (S1~S17 & SEC-01~12)` → `L5 Go -race 并发竞态测试` → `L6 故障注入与崩溃恢复测试` → `L7 Vitest 前端组件与状态机测试` → `L8 Playwright 浏览器 E2E 测试` → `L9 六大视口响应式与四类无障碍媒体查询测试` → `L10 裸机恢复与 L3 真库副本演练` 的完整体系。
2. **八大 CI 硬性质量门禁（`GATE-01` ~ `GATE-08`）**：
   - 强制在每次提交与阶段准出校验：`old/*` 只读零改动检查（`GATE-01`）、`mokkinote/app.png` SHA-256 锁定校验（`GATE-02`）、Git 敏感文件（`.db`/`.key`/`.env`）零泄漏扫描（`GATE-03`）、SQLCipher CGO 编译与 `-race -count=1` 零竞态测试（`GATE-04`/`05`）、前端 TypeScript/Lint/Build/Vitest/Playwright E2E 零超时测试（`GATE-06`~`08`）。
   - 明确 **0-Flake 与禁止假跳过（No Silent Skip）** 规则：所有 P0 安全与迁移用例严禁 `t.Skip()`，时间相关测试（TOTP 30s 窗口、15m 限流、分享过期）强制通过可注入 `Clock` 接口确定性推进。
3. **`SECURITY.md` S1–S17 与 `SEC-01`~`SEC-12` 1:1 可追踪测试映射**：
   - 为全部 17 条安全红线（含 9 项 ★ 一票否决项）分配唯一测试 ID（`TC-SEC-S01-A` ~ `TC-SEC-S17-A`），重点覆盖：
     - **SQLCipher**：页头非 `SQLite format 3\000` 校验（`TC-SEC-S02-A`）、错密钥/缺密钥 Fail-Closed 且原库 SHA-256 不变（`TC-SEC-S03-A/B/C`）、`PRAGMA rekey` 轮换与中断恢复（`TC-SEC-S04-A/B`）、裸机凭恢复密钥恢复演练（`TC-SEC-S06-B`）、加密态 WAL 与 `temp_store=MEMORY`（`TC-SEC-S07-A`）。
     - **可选附件静态加密**：默认 `plain` 关闭态验证（`TC-SEC-S08-A`）、单文件 7 步状态机每一步注入 `ENOSPC`/哈希不匹配/进程 `kill` 的崩溃恢复与混合过渡期透明读取（`TC-SEC-S09-A/B/C`）、64KB 分块 AEAD 跨块 HTTP `206 Range` 读取与块重排/截断/跨附件互换/单比特翻转攻击拦截（`TC-SEC-S10-A/B/C/D`）、禁明文缩略图落盘与 Service Worker 禁缓存私有资源（`TC-SEC-S11-A/B`）。
     - **认证与 2FA**：20 并发协程抢注管理员 + 一次性 `Setup Token` 校验（`TC-SEC-S12-A/B/C`）、10 并发协程同码重放 TOTP 的数据库 `WHERE last_used_step < ?` CAS 拦截（`TC-SEC-S14-B`）、持久化 `auth_rate_limits` 表确保**重启服务不重置 2FA/登录锁定状态**（`TC-SEC-S14-D`）、服务器本地离线 CLI 锁死恢复兜底（`TC-SEC-S15-B`）。
4. **`mymemos` 迁移 `F1`~`F10` 夹具生成器与 `TC-MIG-01`~`12` 细化**：
   - 吸收 `@backend` 与 `@planner-advisor` 在 Phase 1 发现的细节：在 `F7` 中增加对 `mymemos` 历史 `attachment_service.go:458-470` 绝对路径缺陷（`/var/opt/memos/assets/...` 与 `D:\memos\data\assets\...`）的安全后缀回退匹配测试；在 `F5` 中增加对 `chouchou 0.28.5` 主题背景图与未确认念念会话图片的过滤与扩展表无损归档测试；在 `F10` 中增加“先复制 `.db`+`-wal`+`-shm` 三件套到隔离目录再打开”以及“文件头偏移 18-19 为 WAL (`0x02`) 但缺失 `-wal` 文件时阻断告警”的专项断言。
5. **性能与可靠性量化 SLA 基线（`PERF-01` ~ `PERF-05`）**：
   - 万条笔记 SQLCipher 游标分页 P95 `≤ 50ms`、全文检索+标签过滤 P95 `≤ 150ms`；500 节点思维导图首次布局 `≤ 300ms`、节点折叠重布局 `≤ 50ms`；200MB 视频分块 AEAD 流式上传/Range 播放堆内存增量峰值 `≤ 32MB`。


---

## 8. Phase 3 全员设计交叉评审记录（T3-01 QA 终审）

- **评审日期**：2026-11-22
- **受审文档**：`ARCHITECTURE.md`、`DATABASE_SPEC.md`、`API_SPEC.md`、`MIGRATION_SPEC.md`、`SECURITY.md`、`UI_DESIGN_SPEC.md`、`frontend-report.md`（第 7 节）
- **同步修订文档**：[mokkinote/docs/TEST_PLAN.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/TEST_PLAN.md) 已升级至 **v1.0 Cross-Reviewed**。

### 8.1 交叉评审核心核查与补强结果

1. **`media-ticket` 流式媒体票据安全边界补强（`TC-SEC-S13-C`）**：
   - 核验 `POST /api/v1/attachments/{attachmentId}/media-ticket`（120s TTL）：在 `TEST_PLAN.md` 新增四重安全断言：① 跨用户越权签发拦截（`403/404`）；② 跨附件串用拦截（`401/403`）；③ 绑定 `session_id` 登出/吊销或 `token_version` 递增时**未满 120s 亦立即失效**；④ `/content` 响应强制 `Cache-Control: private, no-store` + `Referrer-Policy: no-referrer`，且服务端日志自动脱敏 `?media_ticket=[REDACTED]`。
2. **本机 Windows CGO / `-race` 与 `npm` 工具链门禁落地（`GATE-00` & `GATE-06`~`08`）**：
   - 针对本机 Windows 当前缺少 `gcc`/C 编译器而仅预装 `npm 11.20.0` 的实测现状：
     - 将 `TEST_PLAN.md` 前端 CI 门禁命令统一更新为 **`npm run ...`**；
     - 新增 **`GATE-00`（Phase 4 M1 前置工具链与 SQLCipher CGO 就绪门禁）**，强制在业务开发前验证 C 编译器（MSYS2 UCRT64 `mingw-w64-ucrt-x86_64-gcc`）、`PRAGMA cipher_version`、落地 `.db` 页级真加密文件头以及 `CGO_ENABLED=1 go test -race`，严禁静默降级为明文 SQLite 或跳过 `-race`。
3. **跨文档枚举、容量与状态流对齐**：
   - 补齐 `TC-SYNC-05`（`410 SYNC_CURSOR_EXPIRED` 同步游标过期全量基线重置测试）；
   - 将 `TC-SEC-06-MINDMAP-DEPTH` 容量上限精确对齐至 `MAX_DEPTH = 32`、`MAX_NODES = 2000`、`<= 2 MiB`；
   - 对齐 `attachments.blob_status`（`'ready' | 'missing_blob' | 'external'`）、`import_jobs.status` 10 态枚举、全局 `camelCase` JSON 响应信封、`web/public/icons/` 衍生路径与 PWA Maskable `66%` 安全区；
   - 新增 `TEST_PLAN.md` 第 5.5 节《前端自动化测试稳定钩子规范（`data-testid` Contract）》。
4. **QA 最终评审结论**：**PASS（无阻塞性架构或安全缺陷，具备提交用户审批并进入 Phase 4 的完整条件）**。

---

## 9. Phase 4 里程碑 M1 QA 自动化验证报告（T4-M1-QA）

- **执行日期**：2026-11-22
- **测试工具链**：Go `1.27.0 windows/amd64` + MinGW-w64 GCC `16.2.0`（UCRT POSIX，`CGO_ENABLED=1`）+ SQLCipher `4.4.2 community` + Python `3.15.2`（`sqlite3 3.53.4`，用于 `F10` 未 checkpoint 的 `-wal`/`-shm` 夹具生成）
- **复现命令**：
  ```powershell
  $env:PATH = "C:\Users\auzasr\AppData\Local\Microsoft\WinGet\Packages\BrechtSanders.WinLibs.POSIX.UCRT_Microsoft.Winget.Source_8wekyb3d8bbwe\mingw64\bin;$env:PATH"
  $env:CGO_ENABLED = "1"
  $env:CGO_CFLAGS = "-DSQLITE_ENABLE_FTS5 -DSQLITE_ENABLE_JSON1"
  Set-Location "mokkinote"
  go test -race -tags "sqlite_fts5" -count=1 -v ./tests/fixtures/mymemosgen ./tests/gate00 ./tests/m1_security
  ```

### 9.1 已落地的 M1 自动化测试套件与实测结果

| 测试包 / 文件 | 核心测试用例 | 覆盖门禁 / 安全红线 | 实测耗时 (`-race -count=1`) | 结果 |
| :--- | :--- | :--- | :--- | :--- |
| `tests/fixtures/mymemosgen` (`schema_sql.go`, `generator.go`, `generator_test.go`) | `TestGenerateAllFixturesAndVerifyIntegrity` | 动态在 `t.TempDir()` 内构造 `F1`~`F10` 共 10 套旧库合成夹具（含 `F1` v0.28.1 全量、`F2` v0.18.0、`F3` v0.22.0、`F4` v0.26.0、`F5` chouchou v0.28.5 26 表、`F6` 空库、`F7` 缺失附件与绝对路径异常、`F8` 坏 JSON/孤儿外键/NUL 字节、`F9` 未知自定义列/表/触发器、`F10` 未 checkpoint 的 `.db`+`-wal`+`-shm` 三件套与缺失 `-wal` 损坏变体） | `14.65s` | **PASS** |
| `tests/gate00/compliance_test.go` | `TestGate01_OldRepositoriesStrictlyReadOnly`<br>`TestGate02_AppPngIntegrityAndDerivedIcons`<br>`TestGate03_ZeroSensitiveFilesTrackedOrUnignored` | `GATE-01`（`old/mymemos` 与 `old/chouchou` `git --no-optional-locks status --porcelain` 为空）<br>`GATE-02`（`mokkinote/app.png` SHA-256 = `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A` 且衍生图标完整）<br>`GATE-03`（零 `.db`/`.sqlite*`/`.key`/`.env` 泄漏） | `1.60s`<br>`0.07s`<br>`0.65s` | **PASS** |
| `tests/gate00/sqlcipher_gate00_test.go` | `TestGate00_SQLCipherCGOAndFormatVerification` | `GATE-00`、`TC-SEC-S02-A`、`TC-SEC-S03-A/B`、`TC-SEC-S07-A`、`TC-SEC-S16-A`：验证 `PRAGMA cipher_version` (`4.4.2 community`)、`0001_init.sql` 迁移（含 FTS5 虚拟表）、`PRAGMA temp_store = 2 (MEMORY)`、落地 `.db` 与 `.db-wal` 零明文 Canary 且文件头非 `"SQLite format 3\x00"`、错密钥/零密钥 Fail-Closed (`ErrDatabaseLockedOrWrongKey`) 且文件 SHA-256 零改动、同进程 `OpenLegacyReadOnly` 只读打开 `F1` 明文旧库且原文件 SHA-256 零改动 | `1.51s` | **PASS** |
| `tests/m1_security/m1_security_test.go` | `TestM1_S01_S04_S05_S06_KeySeparation_Backup_Rekey_And_RecoveryAfterRekey` | `TC-SEC-S01-A`（`ErrMasterKeyCoLocated` 密钥与数据目录物理分离）、`TC-SEC-S05-A`（`BackupEncrypted` 密文备份校验）、`TC-SEC-S04-A` & `TC-SEC-S06-AFTER-REKEY`（B1：默认生成新 `RecoveryKey` 并重置 `recovery_key_confirmed=0` 模式 + `--preserve-recovery-key` 保留模式下的 `RekeyDatabase` 后裸机 `RecoverManifest` 恢复闭环） | `4.81s` | **PASS** |
| `tests/m1_security/m1_security_test.go` | `TestM1_S10_ChunkedAEAD_StreamingRange_And_TamperResistance` | `TC-SEC-S10-A/B/C/D`：64 KiB 分块 AES-256-GCM 流式加解密 (`MOKKIENC`)、跨块 HTTP 206 `DecryptRange [60000..140000]`、块重排/尾块截断/跨附件与跨用户 AAD 替换/单比特翻转攻击 Fail-Closed 拦截 | `0.05s` | **PASS** |
| `tests/m1_security/m1_security_test.go` | `TestM1_S12_ConcurrentBootstrapRace_And_SetupToken` | `TC-SEC-S12-A/B/C` & `M4`：错 `Setup Token` 拦截、非 HTTPS 非 Loopback 远端明文传输 `ErrInsecureTransport` 拦截、20 并发 Goroutine 抢注 `InitAdmin`（`-race` 下严格 1 成功 19 拒绝且 `users` 表仅 1 名 ADMIN）、二次调用返回 `ErrBootstrapLocked` | `31.10s` | **PASS** |
| `tests/m1_security/m1_security_test.go` | `TestM1_S13_S14_S15_TOTPConcurrentReplay_PersistentRateLimit_MediaTicket_And_OfflineCLI` | `TC-SEC-S13-A/C`、`TC-SEC-S14-A/B/C/D/E`、`TC-SEC-S15-B`：Argon2id PHC 哈希校验、2FA 登录返回 `TwoFactorChallengeError`、M8 单次输错 TOTP 不销毁 `challengeToken`、10 并发 Goroutine 同码重放 TOTP 数据库 CAS 严格 1 成功 9 拒绝、15m `media-ticket` 跨附件 `ErrForbidden` 与会话登出即时失效、恢复码单次消费、未配置 `TRUSTED_PROXIES` 时忽略伪造 `X-Forwarded-For`、`(IP, account)` 隔离限流且服务重启后持久化保持锁定、`OfflineResetTwoFactor` 本地 CLI 应急重置并吊销 PAT | `25.66s` | **PASS** |
| `tests/m1_security/m1_security_test.go` | `TestM1_HTTPAPI_CSRF_PATPrivilege_And_ErrorEnvelope` | `TC-SEC-S13-B`、`TC-SEC-S18`、`TC-SEC-S21-A/B`、`B3`：HTTP 层安全响应头、`RedactQuerySecrets` URL 敏感参数脱敏、`POST /api/v1/bootstrap/init` `201` -> 二次调用 `410 BOOTSTRAP_LOCKED`、Cookie 刷新缺失 `X-Requested-With: MokkiNote` 或跨域 `Origin` 返回 `403 FORBIDDEN`、PAT 调用交互式 JWT 专属接口（`POST /api/v1/auth/tokens`）返回 `403 FORBIDDEN` | `6.31s` | **PASS** |

---

## 10. Phase 4 里程碑 M2 QA 独立集成、安全与故障注入报告（T4-M2-QA）

- **执行日期**：2026-11-22
- **复现命令**：
  ```powershell
  $env:PATH = "C:\Users\auzasr\AppData\Local\Microsoft\WinGet\Packages\BrechtSanders.WinLibs.POSIX.UCRT_Microsoft.Winget.Source_8wekyb3d8bbwe\mingw64\bin;$env:PATH"
  $env:CGO_ENABLED = "1"
  $env:CGO_CFLAGS = "-DSQLITE_ENABLE_FTS5 -DSQLITE_ENABLE_JSON1"
  Set-Location "mokkinote"
  go test -tags "sqlite_fts5" -race -count=1 -v ./tests/m2_integration ./tests/gate00
  ```

### 10.1 M2 独立集成测试矩阵与实测结果

| 测试包 / 文件 | 核心测试用例 | 覆盖功能与安全/故障注入断言 | 实测耗时 (`-race -count=1`) | 结果 |
| :--- | :--- | :--- | :--- | :--- |
| `tests/m2_integration/m2_integration_test.go` | `TestM2_Notes_Comments_Backlinks_TagBlur_FTS5SQLi_Shares_And_Calendar` | ① 笔记 CRUD、`Idempotency-Key` 幂等重放与载荷冲突拦截 (`409`)、代码块内 `#tag` 排除；<br>② 独立评论 (`note_comments`) 不污染主笔记列表；<br>③ 双向反链 (`note_links`) 在目标笔记 `Backlinks` 呈现；<br>④ `tag_styles` 防窥模糊 (`blurContent=true`) 与配色传播；<br>⑤ FTS5 全文检索与 SQLi / FTS5 语法注入载荷 (`'); DROP TABLE notes; --`、`NEAR(a b) OR * : ^ "`) 零报错零删表 (`SEC-01`)；<br>⑥ 实例 IANA 时区日历热力图（`Asia/Shanghai` `2026-11-23` vs `America/New_York` `2026-11-22`）；<br>⑦ 公开分享链接无 `ownerId` 泄露、直接附件可读而**评论附件严禁越权访问 (`403 FORBIDDEN`, `SEC-04`)**、过期分享链接与附件下载同步失效 | `1.21s` | **PASS** |
| `tests/m2_integration/m2_integration_test.go` | `TestM2_Mindmaps_Validation_Cycle_Depth32_Nodes2000_Conflict_And_NoteLinkDegradation` | ① `MindmapDocumentV1` 层级树 CRUD；<br>② 重复 `nodeId` 环路/DAG 阻断；<br>③ `depth > 32` (33 层) 与 `nodes > 2000` (2001 节点) DoS 载荷阻断 (`TC-SEC-06-MINDMAP-DEPTH`)；<br>④ 乐观锁 `409 REVISION_CONFLICT` 返回 `serverRevision` 与 `serverSnapshot`；<br>⑤ 关联笔记归档 (`archived`) 与软删除 (`deleted`) 后思维导图优雅降级不报错 | `0.66s` | **PASS** |
| `tests/m2_integration/m2_integration_test.go` | `TestM2_Attachments_DefaultPlain_SVGCSP_PathTraversal_ChunkedRange_And_S9FaultInjection` | ① 默认上传附件为 `encryptionState='plain'` (`TC-SEC-S08-A`)；<br>② 路径穿越文件名 (`../../etc/passwd`、`..\windows\win.ini`) 拦截 (`SEC-05`)；<br>③ SVG 下载强制 `Content-Security-Policy: default-src 'none'; sandbox` + `X-Content-Type-Options: nosniff` (`SEC-02`)；<br>④ S9 加密切换在 `FaultAfterRename` 注入磁盘故障 -> 任务进入 `paused` 态 (`failedFiles=1`)，明文缩略图立即清除 (`TC-SEC-S11-A`)，且**处于 `encrypting` 过渡态的大文件仍可无损流式读取 (`SHA-256` 100% 一致)** (`TC-SEC-S09-A/B`)；<br>⑤ 清除故障后 `POST .../retry` 断点续跑完成 100% 加密 (`TC-SEC-S09-C`)，磁盘 `.mokkienc` 具 `MOKKIENC` 魔数且无明文泄漏；<br>⑥ 跨分块 HTTP `206 Range` (`bytes=50000-150000`) 流式解密与原明文切片 `SHA-256` 100% 一致；<br>⑦ `import_jobs(running)` 期间切换加密开关返回 `409 OPERATION_IN_PROGRESS` (`TC-SEC-S09-D`) | `0.84s` | **PASS** |
| `tests/m2_integration/m2_integration_test.go` | `TestM2_MultiDeviceSync_ConflictSnapshot_Tombstone_CursorExpired410_And_SSETenantIsolation` | ① `sync_seq` 增量拉取；<br>② 双设备并发编辑 `409 REVISION_CONFLICT` 返回 `serverRevision=2` + `serverSnapshot` (`TC-SYNC-02`)；<br>③ 软删除墓碑 (`op="delete"`) 同步；<br>④ `PruneBefore` 游标过期返回 `410 SYNC_CURSOR_EXPIRED` (`TC-SYNC-05`)；<br>⑤ 多用户 SSE Hub 与 `/api/v1/sync/changes` 严格租户隔离 (`SEC-11`) | `0.79s` | **PASS** |
| `tests/gate00/compliance_test.go` | `TestGate03_ZeroSensitiveFilesTrackedOrUnignored` (含 `.env.example` 模板白名单放行) | `GATE-00` ~ `GATE-03` 全量复核 (`4/4 PASS`) | `5.07s` | **PASS** |

---

## 11. Phase 4 里程碑 M3 QA 独立迁移专项验收报告（`T4-M3-QA`：`MIG-01` ~ `MIG-12` × `F1` ~ `F10`）

- **执行日期**：2026-11-23
- **诚实分级声明**：本阶段在 `t.TempDir()` 隔离目录内对 **`F1` ~ `F10` 全部 10 套合成旧库夹具** 完成了 `L1/L2` 级 100% 自动化实测并通过（`Exit Code 0`）；由于仓库 `old/` 中未提供真实生产 `.db`/`.sqlite` 样本，**`L3` 级真实用户生产库副本演练仍保持“待用户提供脱敏真库样本后执行”的诚实声明**。
- **复现命令**：
  ```powershell
  $env:PATH = "C:\Users\auzasr\AppData\Local\Microsoft\WinGet\Packages\BrechtSanders.WinLibs.POSIX.UCRT_Microsoft.Winget.Source_8wekyb3d8bbwe\mingw64\bin;$env:PATH"
  $env:CGO_ENABLED = "1"
  $env:CGO_CFLAGS = "-DSQLITE_ENABLE_FTS5 -DSQLITE_ENABLE_JSON1"
  Set-Location "mokkinote"
  go test -tags "sqlite_fts5" -race -count=1 -v ./tests/m3_migration ./tests/gate00
  ```

### 11.1 `MIG-01` ~ `MIG-12` × `F1` ~ `F10` 实测矩阵与结果

| 迁移用例编号 | 对应测试函数 (`tests/m3_migration/m3_migration_test.go`) | 覆盖夹具 | 核心实测断言与结果 | 耗时 (`-race -count=1`) | 状态 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`MIG-01` & `MIG-10` & `MIG-11` & `MIG-12`** | `TestMIG01_F1_V0281Full_And_MIG10_MIG11_MIG12_EndToEnd_Security_Sync_And_Report` | `F1-v0281-full` | ① **无损迁移 (`MIG-01`)**：20 条顶层笔记与 5 条评论严格分离（评论不污染主笔记列表）、双向引用、标签、表情反应、防窥样式、4 类附件（`DATABASE`/`LOCAL`/`S3` 脱敏/`EXTERNAL` + Live Photo）100% 映射且字节 SHA-256 一致；<br>② **凭据与分享安全 (`MIG-10`)**：旧 `REFRESH_TOKENS`/`PAT`/`BASIC.secretKey`/`password_hash`/`TWO_FACTOR`/AI·S3·SMTP 密钥与 `additionalScript` 100% 剥离，管理员凭据不被覆盖，旧 `memo_share` 默认禁用 (`enabled=0`)，并实测 `create_locked_users` 模式创建锁定态普通用户；<br>③ **迁移后 E2E 闭环 (`MIG-11`)**：通过 HTTP API 实测列表阅读、FTS5 搜索 (`?q=mymemos`)、Markdown 二次编辑、新建思维导图关联旧笔记、附件下载、**开启 S9 附件静态加密后继续无损下载**、以及多设备 `/api/v1/sync/changes` 增量拉取；<br>④ **对账报告与脱敏审计 (`MIG-12`)**：全部实体 `SourceCount == Imported + Skipped + Quarantined + SkippedByPolicy` 恒等式闭合，JSON 与 Markdown 报告全文正则扫描 **0 处泄露** bcrypt 哈希、S3/AI 密钥、PAT 或 TOTP 种子 | `3.28s` | **PASS** |
| **`MIG-02`** | `TestMIG02_MultiVersion_F2_F3_F4_And_F5_Chouchou26Tables` | `F2` (`0.27.5`)<br>`F3` (`0.26.2`)<br>`F4` (`0.25.0`)<br>`F5` (`chouchou 0.28.5`) | 多版本列级自省全部无报错完成；`F4` 旧 `resource` 表迁入 `attachments` 且 `memo_organizer.pinned=1` 迁入 `notes.pinned=1`；`F5` (`chouchou 0.28.5` 26 表) 准确识别为 `chouchou`，15 张扩展表无损归档至 `legacy_import_extensions`，且 `theme_image` 与未确认 `niannian_session_id` 附件按策略归档 (`Breakdown[archivedByPolicy]=2`) 绝不混入普通笔记附件 (`activeF5Attachments=1`) | `3.64s` | **PASS** |
| **`MIG-03`** | `TestMIG03_F6_Empty_ZeroByte_NotSQLite_And_LargePayload` | `F6` (4 子集) | 0 字节文件与非 SQLite 文件在预检阶段准确阻断并返回 `ErrInvalidSQLiteFile` (`INVALID_SQLITE_FILE`)；空表库正常 0 导入完成；超长 Markdown 笔记库正常导入完成 | `3.53s` | **PASS** |
| **`MIG-04`** | `TestMIG04_F7_MissingAssets_And_LegacyPathNormalization` | `F7-missing-assets` | 缺失本地附件不中断迁移，标记为 `blob_status='missing_blob'` 并记入报告告警；Windows 反斜杠路径与历史 `/var/opt/memos/data/assets/...`、`D:\MemosData\assets\...` 绝对路径安全回退匹配成功 (`ready >= 4`)，越界 `../outside_secret.txt` 严格阻断 | `1.10s` | **PASS** |
| **`MIG-05`** | `TestMIG05_F8_DirtyOrphans_MalformedJSON_And_CorruptedBTree` | `F8` (2 子集) | 物理 B-tree 页损坏库在预检阶段阻断 (`ErrCorruptSQLite`)；逻辑脏数据（孤儿 `memo_relation`、孤儿附件、坏 JSON `payload`、正文 NUL 字节）零崩溃完成迁移，迁移后目标 SQLCipher 库 `PRAGMA integrity_check=ok` 且 `PRAGMA foreign_key_check` 为 0 行 | `0.98s` | **PASS** |
| **`MIG-06`** | `TestMIG06_F9_UnknownColumns_Tables_Triggers_And_JSONKeys` | `F9-custom-extended` | 未知自定义列 (`memo.custom_mood_score`、`user.custom_ldap_dn`)、未知自定义表 (`custom_plugin_kv`) 与未知 JSON 键 (`ai_embedding_vec`) 100% 无损归档至 `legacy_import_extensions` 并在报告 `ExtensionsArchived` 完整呈现 | `0.83s` | **PASS** |
| **`MIG-07`** | `TestMIG07_F10_UncheckpointedWALTriplet_ReadOnlyInvariance_And_MissingWALWarning` | `F10` (2 子集) | ① 缺失 `-wal` 变体：预检准确检测文件头偏移 18–19 WAL 标志 (`0x02`) 并发出 `WalMissingWarning=true` (`WAL_SIDECAR_MISSING_WARNING`)，未确认时阻断执行 (`ErrWALAcknowledgement`)，确认后放行；<br>② 完整未 checkpoint 三件套：仅存在于 `.db-wal` 中的 5 条最新笔记 100% 导入，且迁移前后源 `.db`/`.db-wal`/`.db-shm` 三文件 **SHA-256 100% 字节级不变** | `2.19s` | **PASS** |
| **`MIG-08`** | `TestMIG08_IdempotentReimport_And_TargetModificationProtection` | `F2-v0275-legacy` | 同一旧库连续导入两次：第二次 0 新增 (`SkippedIdempotentCount == SourceCount`)；首次导入后在 MokkiNote 内二次编辑过的笔记在重导时被识别为 `ModifiedInTargetCount >= 1`，**本地修改内容 100% 保留绝不被旧库覆写** | `1.20s` | **PASS** |
| **`MIG-09`** | `TestMIG09_FaultInjectionRollback_StagingCleanup_And_EncryptionJobMutex` | `F1-v0281-full` | 通过 `FaultHook` 在 `StageAfterFilePublish`（DB 写入与附件发布后、事务提交前）注入崩溃故障：验证事务原子回滚至 `StatusRolledBack`（目标库 `notes=0`、`attachments=0`）并清理临时发布文件；清除故障后重试 100% 成功；同时验证 `attachment_encryption_jobs(running)` 期间触发迁移执行返回 `409 OPERATION_IN_PROGRESS` | `2.57s` | **PASS** |

---

## 12. Phase 5 最终全链路集成、安全与裸机灾难恢复验收结论（`T5-QA`）

- **执行日期**：2026-11-23
- **版本基线**：`MokkiNote 1.0.0`（SQLite 3 + SQLCipher `4.4.2 community`，Go `1.27` + MinGW-w64 GCC `16.2.0` `CGO_ENABLED=1`）
- **复现命令**：
  ```powershell
  $env:PATH = "C:\Users\auzasr\AppData\Local\Microsoft\WinGet\Packages\BrechtSanders.WinLibs.POSIX.UCRT_Microsoft.Winget.Source_8wekyb3d8bbwe\mingw64\bin;$env:PATH"
  $env:CGO_ENABLED = "1"
  $env:CGO_CFLAGS = "-DSQLITE_ENABLE_FTS5 -DSQLITE_ENABLE_JSON1"
  Set-Location "mokkinote"
  go vet -tags "sqlite_fts5" ./...
  go test -tags "sqlite_fts5" -race -count=1 ./...
  npm --prefix web run typecheck
  npm --prefix web run test
  npm --prefix web run build
  ```

### 12.1 Phase 5 全链路 HTTP E2E 与裸机灾难恢复演练（`tests/phase5_e2e/phase5_e2e_test.go`）

`TestPhase5_FullLifecycle_HTTP_E2E_And_BareMetalDisasterRecovery`（实测耗时 `3.04s`，全仓无缓存并发执行耗时 `9.25s`，**PASS**）在真实 `httptest.Server` + `http.Client` 全栈协议链路上串联并验证了 7 大核心生命周期闭环：

1. **探活、SPA 静态托管与首次管理员初始化防抢注**：
   - `GET /healthz`（`200 OK`）→ `GET /`（SPA `index.html` 静态托管）→ `GET /api/v1/bootstrap/status`（`initialized: false`）→ 凭一次性 `Setup Token` 完成 `POST /api/v1/bootstrap/init`（`201 Created`）→ `POST /api/v1/bootstrap/acknowledge-recovery` 校验离线 256-bit `RecoveryKey`（`recoveryKeyConfirmed: true`）→ 二次调用 `/api/v1/bootstrap/init` 返回 `410 Gone`（`BOOTSTRAP_LOCKED`）。
2. **TOTP 2FA 绑定与挑战登录闭环**：
   - `POST /api/v1/auth/2fa/setup` → `POST /api/v1/auth/2fa/enable` 绑定 TOTP 并生成 10 枚一次性恢复码 → `POST /api/v1/auth/logout` 登出 → 重新登录触发 `428 Precondition Required`（`TWO_FACTOR_REQUIRED`）→ `POST /api/v1/auth/2fa/verify` 提交 6 位 TOTP 验证码获取正式会话。
3. **原生笔记、防窥标签、独立评论、双向反链与公开分享安全（`SEC-04`）**：
   - 创建含 `#vault/secret`、围栏代码块与任务列表的置顶笔记 → `PUT /api/v1/tag-styles` 开启 `blurContent: true` → 创建关联笔记与独立评论 → 创建公开分享链接并校验 `/api/v1/public/shares/{shareToken}` 零 `ownerId` 泄露。
4. **传统层级式思维导图工作区与冲突保护**：
   - `POST /api/v1/mindmaps` 创建绑定笔记的层级树（`MindmapDocumentV1`）→ `POST /api/v1/mindmaps/{id}/export` 验证 Markdown 与 JSON 导出 → 更新版本后以旧 `expectedRevision=1` 提交触发 `409 REVISION_CONFLICT`。
5. **可选附件静态加密状态机与跨分块 `media-ticket` HTTP `206 Range` 流式播放**：
   - 上传 `200 KiB`（4 × 64 KiB 分块）视频附件 → 验证默认落盘为 `encryptionState='plain'`（`TC-SEC-S08-A`）→ 签发 15 分钟 `media-ticket` 并执行跨分块 `Range: bytes=40000-140000` 流式读取（`206 Partial Content`）→ 管理员调用 `POST /api/v1/admin/storage/encryption/toggle` 开启静态加密并等待后台作业完成 → 校验磁盘 `.mokkienc` 文件头为 `MOKKIENC` 且无明文泄漏 → 再次通过 `media-ticket` 发起 `Range: bytes=40000-140000` 请求，流式解密字节 `SHA-256` 与原明文切片 **100% 一致**。
6. **Web 端 5 步流 `mymemos`（`F1-v0281-full`）全量迁移与多设备增量同步**：
   - 通过 `/api/v1/admin/migrations/jobs*` 完整导入 `F1` 旧库 → 校验对账报告 `status: "completed"` → 实测迁移后笔记 FTS5 全文检索（`GET /api/v1/search?q=mymemos`）与多设备增量拉取（`GET /api/v1/sync/changes?since_seq=0`）。
7. **裸机灾难恢复演练（`S6` / `L10` 最终一票否决验收项）**：
   - 调用 `store.BackupEncrypted`（`VACUUM INTO`）生成在线一致性 SQLCipher 加密备份并校验无明文 SQLite 头；
   - 关闭原服务并清零销毁原 `master.key`（模拟宿主机损毁且原主密钥彻底丢失，仅保留离线 256-bit `RecoveryKey` + 加密数据库备份 + `key-manifest.json` + `attachments/` 目录）；
   - 在全新隔离目录生成新 `newKekMaster`，调用 `crypto.RecoverManifest` 仅凭 `RecoveryKey` 解封 `DEK_db` 与 `KEK_attach`，打开恢复后的 SQLCipher 数据库（`IntegrityCheck = ok`）并启动新 HTTP 服务；
   - 在裸机恢复实例上实测：**管理员 2FA 登录成功**（证实从 `KEK_attach` 派生的 `TOTPKey` 在裸机恢复后完全保持一致）、原生笔记与 `F1` 迁移笔记 100% 完好可搜、层级思维导图完整可读、`200 KiB` 加密附件跨分块 HTTP `206 Range` 流式解密 `SHA-256` **100% 一致**。

### 12.2 全仓无缓存最终回归统计（Go `-race -count=1` + 前端 Vitest / Build + 合规门禁）

| 验证维度 | 实测范围 / 包列表 | 结果统计 | 状态 |
| :--- | :--- | :--- | :--- |
| **Go 静态检查 (`GATE-04`)** | `CGO_ENABLED=1 go vet -tags "sqlite_fts5" ./...` | 0 警告、0 错误（`Exit Code 0`） | **PASS** |
| **Go 全仓无缓存竞态回归 (`GATE-05`)** | `CGO_ENABLED=1 go test -tags "sqlite_fts5" -race -count=1 ./...`<br>覆盖全部 **16 个测试包**：<br>• 后端 10 包：`internal/{attachments,auth,config,crypto,db,httpapi,migration,mindmaps,notes,sync}`<br>• QA 6 包：`tests/{fixtures/mymemosgen,gate00,m1_security,m2_integration,m3_migration,phase5_e2e}` | **16 / 16 测试包 100% PASS**，零数据竞争（0 Data Races） | **PASS** |
| **前端类型、单测与生产构建 (`GATE-06`~`07`)** | `npm --prefix mokkinote/web run typecheck` (`tsc --noEmit`)<br>`npm --prefix mokkinote/web run test` (`vitest run`)<br>`npm --prefix mokkinote/web run build` (`vite build`) | TypeScript 0 错误；**11 个测试文件 / 31 项单测 100% PASS**；`web/dist` 生产构建成功 | **PASS** |
| **三大硬性合规门禁 (`GATE-01`~`03`)** | • `GATE-01`：`old/mymemos` 与 `old/chouchou` `git status --porcelain` 均为空<br>• `GATE-02`：`mokkinote/app.png` SHA-256 = `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A` 且 `web/public/icons/*` 11 枚衍生图标完整<br>• `GATE-03`：Git 状态零 `.db`/`.sqlite*`/`-wal`/`-shm`/`.key`/`.pem`/`key-manifest*.json`/`.env` 敏感文件泄漏 | 4 / 4 门禁测试全部 PASS | **PASS** |

### 12.3 诚实分级声明与未验证外部环境边界（Final Honesty Statement）

1. **已 100% 实测通过范围（`L1/L2` 级合成夹具与全栈集成）**：
   - SQLCipher `4.4.2 community` 页级真加密、错密钥 Fail-Closed、同进程明文旧库只读打开、KEK/DEK 双路径与裸机 `RecoveryKey` 恢复、64 KiB 分块 AEAD 附件加密与 S9 故障注入恢复、首次管理员防并发抢注、TOTP 2FA 防并发重放与持久化限流、`mymemos` / `chouchou` `F1`~`F10` 共 10 套合成旧库夹具 `MIG-01`~`MIG-12` 全量迁移与回滚、多设备 `sync_seq` + `409 Conflict` 冲突保护、前后端全量自动化测试。
2. **受当前宿主环境限制尚未执行的外部验证项（绝不虚报为已验证）**：
   - **`L3` 级真实用户生产 `mymemos` 数据库副本演练**：由于当前工作区 `old/` 仅含源码与 SQL 迁移文件、未包含真实用户生产 `.db` 与 `assets/` 样本，待用户提供脱敏真实旧库副本后按第 3.3 节准入规程执行 `L3` 演练；
   - **Docker 容器镜像构建与 Linux 容器内烟测**：当前 Windows 机器未安装 `docker` CLI / Docker Engine，`Dockerfile` 与 `docker-compose.yml` 已通过静态结构、权限与路径对齐校验，实际 `docker compose up --build` 容器烟测需在安装有 Docker Engine 的宿主机或 CI 环境中执行。

- **QA 最终签核结论**：**APPROVED FOR RELEASE（MokkiNote v1.0.0 全仓质量门禁、安全红线 S1–S17、合成夹具迁移矩阵 F1–F10 与裸机灾难恢复演练 100% 验收通过）**。

---

## 13. 真实 `old/mymemos` 二进制真库演练与最终迁移签核（`T5-REAL-DRILL`）

- **执行日期**：2026-11-23
- **隔离演练二进制**：`C:\Users\auzasr\.gemini\antigravity\brain\9acca627-93f0-43b2-8ac3-60448fd25d32\scratch\mymemos-bin\memos-windows-amd64.exe`（由 `@coordinator` 编译至隔离目录；严禁直接执行或修改只读目录 `old/mymemos` / `old/chouchou`）
- **新增测试文件**：`mokkinote/tests/m3_migration/real_mymemos_binary_drill_test.go`（`TestRealMymemosBinaryDrill_StartGenerateMigrateAndVerify`）
- **复现命令**：
  ```powershell
  Set-Location "mokkinote"
  $env:PATH = "C:\Users\auzasr\AppData\Local\Microsoft\WinGet\Packages\BrechtSanders.WinLibs.POSIX.UCRT_Microsoft.Winget.Source_8wekyb3d8bbwe\mingw64\bin;$env:PATH"
  $env:CGO_ENABLED = "1"
  $env:CGO_CFLAGS = "-DSQLITE_ENABLE_FTS5 -DSQLITE_ENABLE_JSON1"
  go test -tags "sqlite_fts5" -race -count=1 -v ./tests/m3_migration ./tests/gate00
  ```
  - 沙盒环境下因隔离目录读取与本地回环端口受限，`TestRealMymemosBinaryDrill_StartGenerateMigrateAndVerify` 会自动安全 `t.Skip`（其余 `9/9` `MIG` 测试与 `4/4` `GATE` 测试全部 PASS，耗时 `35.005s` + `3.714s`）；
  - 非沙盒本地实测（`task-795`，`Exit Code 0`）**未跳过任何用例**：`TestRealMymemosBinaryDrill_StartGenerateMigrateAndVerify` 实测耗时 `2.20s` **PASS**，`./tests/m3_migration` **10/10 PASS**（`23.020s`），`./tests/gate00` **4/4 PASS**（`4.722s`，`GATE-00 active SQLCipher version: 4.4.2 community`）。

### 13.1 真实 `memos-windows-amd64.exe` 生成的源数据快照与校验和

演练用例真实启动 `memos-windows-amd64.exe --addr 127.0.0.1 --port <freePort> --data <mymemos-data> --driver sqlite`，通过 `old/mymemos` 官方 HTTP API（`/api/v1/users`、`UpdateUserSetting`、PAT、TOTP 2FA、Instance `SHORTCUTS`/`STORAGE`/`TAGS`/`AI`、`/api/v1/memos`、`PATCH /api/v1/{name}?updateMask=pinned`、`SetMemoRelations`、`CreateMemoComment`、`UpsertMemoReaction`、`CreateMemoShare`、`CreateAttachment` 及 `/file/attachments/...?thumbnail=true`）造数后优雅停机。在不触碰源目录的前提下，通过独立复制 `inspect_copy.db` 检查得到：

- **源库表行数统计**：
  - `user: 2`、`user_setting: 6`、`system_setting: 4`、`memo: 5`（4 条顶层备忘录 + 1 条 `COMMENT`）、`memo_relation: 2`（1 条 `REFERENCE` + 1 条 `COMMENT`）、`attachment: 3`、`reaction: 1`、`memo_share: 1`
- **迁移前源数据目录文件与 SHA-256（共 5 个文件）**：

| 相对路径 | 字节数 | SHA-256 |
| :--- | ---: | :--- |
| `memos_prod.db` | 114,688 | `f0f1a40a0f4baedf2fdd25a7ebc455238606e24dedf06801eab7bba83461a7af` |
| `assets/1795432584_7dea861f-0165-4448-bff2-ae509f43a239_real_photo.png` | 6,988 | `36a3851b6730e826be7a4183db2ea1ec4ad4f377172a06acb5cf6e5959d334d4` |
| `assets/1795432584_0515d7aa-bd6e-4167-bd3a-1b68cf8165ae_real_doc.txt` | 59 | `a3dba0ec5db71a1ca302e0f8d9870235913a83d35cd00bfaaab8437436392dde` |
| `assets/1795432584_77e2af18-3bce-48c3-9829-11409aed633e_standalone_real.txt` | 41 | `397c847e41215e3b554f659e5c39ece73958d4d1201fb3f28b78973b99ee1d7c` |
| `.thumbnail_cache/AhoQXQ955wd3bXphZNL7Kf.v2.jpeg` | 14,753 | `15277a806ba14909f324ea941504607a7959dc70252babdf760fd8c77cf6e1fe` |

- **真实 `LOCAL` 附件路径兼容性验证**：`old/mymemos` 在 Windows 下实际将绝对路径（如 `C:/Users/.../mymemos-data/assets/...`）写入 `attachment.reference`，MokkiNote 迁移器正确归一化解析全部 3 枚附件（`localReady: 3`），并完整跳过 `.thumbnail_cache/*.jpeg` 缓存文件。

### 13.2 5 步流迁移对账、安全脱敏与迁移后全链路实测结论

1. **只读隔离零污染**：Preflight 识别 `product=mymemos`、`schema=0.28.1`、`walMissingWarning=true`；迁移前与迁移后源 `mymemos-data` 目录全部 5 个文件的路径集合、字节数与 SHA-256 **100% 一致**，零 `-wal`/`-shm` 或临时产物残留。
2. **实体无损对账汇总（Migration Summary）**：
   - `notes`: `SourceCount=4, ImportedCount=4, SkippedIdempotentCount=0, QuarantinedOrphanCount=0, SkippedByPolicy=0, ModifiedInTargetCount=0, ImportedDisabled=0`
   - `comments`: `SourceCount=1, ImportedCount=1`
   - `links`: `SourceCount=1, ImportedCount=1`
   - `attachments`: `SourceCount=3, ImportedCount=3, Breakdown={localReady: 3}`
   - `reactions`: `SourceCount=1, ImportedCount=1`
   - `shares`: `SourceCount=1, ImportedCount=1, ImportedDisabled=1`
   - `savedFilters`: `SourceCount=1, ImportedCount=1`
3. **安全红线清洗**：
   - 迁移 JSON / Markdown 报告正则扫描零 `$2[aby]$` bcrypt 哈希、零明文 AI `apiKey`、零 PAT、零 TOTP Secret 泄露；
   - 目标 `users` 表 `password_hash LIKE '$2%'` 计数为 `0`，`note_shares` 表 `enabled = 1` 计数为 `0`。
4. **语义保真与附件逐字节一致**：
   - `GET /api/v1/notes?status=active` 返回 3 条顶层笔记，`GET /api/v1/notes?status=archived` 返回 1 条归档笔记（`Archived Real Drill Note 3`），评论已独立剥离（`CommentCount == 1`）；
   - Memo 1 `IsPinned == true`、`BlurContent == true`、详情含 `real_photo.png` 与 `👍` reaction；`/api/v1/saved-filters` 包含 `Real Work Todos`；
   - 3 枚迁移附件全部为 `ready`，下载字节与源 `real_photo.png`（SHA-256）、`real_doc.txt`、`standalone_real.txt` **100% 一致**。
5. **迁移后 E2E、S9 静态加密、幂等复导与库完整性**：
   - 完成迁移后 FTS5 检索（`GET /api/v1/search?q=SQLCipher`）、笔记二次编辑（`PATCH /api/v1/notes/{id}`）、绑定层级思维导图（`POST /api/v1/mindmaps`）、开启 S9 附件静态加密（`POST /api/v1/admin/storage/encryption/toggle`）并验证加密后下载 `real_photo.png` SHA-256 一致、增量同步 `/api/v1/sync/changes?since_seq=0&limit=500` 非空；
   - 同源二次幂等重导返回 `notes: ImportedCount=0, SkippedIdempotentCount=4, ModifiedInTargetCount>=1`，且本地已二次编辑的 Memo 1 内容未被覆盖；最终 `store.IntegrityCheck(ctx)` 通过。
6. **诚实边界说明**：本次演练验证了真实编译运行的 `old/mymemos 0.28.1`（`memos-windows-amd64.exe`）二进制所生成的真实 SQLite 数据库与 `LOCAL` 附件资产的端到端无缝迁移；外部用户脱敏生产库副本仍未随工作区提供，若需对特定历史生产库做上线前预检，可使用 MokkiNote Web 迁移向导 Step 2（只读 Preflight）直接检查。

- **QA 最终签核结论（含真实二进制演练）**：**APPROVED FOR RELEASE（MokkiNote v1.0.0 全仓基线 + 真实 `old/mymemos 0.28.1` 二进制端到端迁移演练 + `GATE-00`~`03` 全部实测验收通过）**。

---

## 14. MokkiNote v1.1.0「念念」独立安全与全仓回归验收报告（`T-NN-QA`）

- **执行日期**：2026-11-24
- **版本基线**：`MokkiNote 1.1.0`（`internal/config/config.go` `AppVersion = "1.1.0"`，SQLite 3 + SQLCipher `4.4.2 community`，MinGW-w64 GCC `16.2.0` `CGO_ENABLED=1`）
- **新增独立验收测试套件**：`mokkinote/tests/v11_niannian/v11_niannian_test.go`（6 大安全、隐私与全生命周期集成测试函数）
- **复现命令**：
  ```powershell
  Set-Location "mokkinote"
  $env:PATH = "C:\Users\auzasr\AppData\Local\Microsoft\WinGet\Packages\BrechtSanders.WinLibs.POSIX.UCRT_Microsoft.Winget.Source_8wekyb3d8bbwe\mingw64\bin;$env:PATH"
  $env:CGO_ENABLED = "1"
  $env:CGO_CFLAGS = "-DSQLITE_ENABLE_FTS5 -DSQLITE_ENABLE_JSON1"
  go vet -tags "sqlite_fts5" ./...
  go test -tags "sqlite_fts5" -race -count=1 -v ./tests/v11_niannian
  go test -tags "sqlite_fts5" -race -count=1 ./...
  npm --prefix web run typecheck
  npm --prefix web run test
  npm --prefix web run build
  ```

### 14.1 v1.1.0「念念」独立安全、隐私与功能验收明细（`./tests/v11_niannian`）

独立运行 `go test -tags "sqlite_fts5" -race -count=1 -v ./tests/v11_niannian`（`task-945`，耗时 `9.049s`；全仓并发执行 `task-959` 耗时 `13.583s`）**6 / 6 全部 PASS（零数据竞争）**：

| 用例函数 | 覆盖需求与安全红线 | 实测耗时 (`task-945`) | 关键实测断言与结果 | 状态 |
| :--- | :--- | ---: | :--- | :--- |
| `TestV11_RBAC_And_PAT_Isolation_On_AdminAIProviders` | RBAC 与 `RequireJWTOnly` PAT 拦截 | `0.85s` | 覆盖全部 5 条 `/api/v1/admin/ai/providers*`（`GET`、`POST`、`PATCH /{id}`、`POST /{id}/test`、`DELETE /{id}`）：未认证返回 `401`；普通用户 JWT、普通用户 PAT 及**管理员全权限 PAT（`scopes=["*"]`）**一律返回 `403 FORBIDDEN`。 | **PASS** |
| `TestV11_Production_SSRF_Netguard_ZeroOutbound` | 生产模式 SSRF `netguard`（`allowLoopbackForTest=false`）双层纵深防御 | `0.86s` | 对 `http://127.0.0.1:8080`、`https://169.254.169.254`、`https://10.0.0.1`、`https://[::1]`、本地金丝雀端口、`http://localhost:11434/v1` 及明文 `http://api.openai.com/v1` 执行创建（`POST`）、修改（`PATCH`）与**直接篡改 DB `base_url` 后的 `/test` 拨号探测**，一律返回 `400 SSRF_BLOCKED`，本地金丝雀命中计数严格为 `0`。 | **PASS** |
| `TestV11_APIKey_Encryption_AAD_Tamper_FailClosed_And_ZeroLeak` | BYOK AI API Key 静态双重加密、AAD 防篡改与流式脱敏 | `0.90s` | 1) 直查 SQLCipher `ai_providers` 确认 12B Nonce + AES-256-GCM 密文存储且原库 `.db` 字节零明文泄露；HTTP `POST/GET/PATCH` 仅回显 `apiKeyHint`（`sk-...8899`）。<br>2) **跨分块流式脱敏**：模拟上游将明文 Key 拆成两帧 SSE `delta` 回显，`streamRedactor` 成功拦截并替换为 `[redacted]`。<br>3) **AAD Fail-Closed**：直接将 `api_key_version` 从 `1` 篡改为 `2` 后，`/test` 与 `/chat` 均在解密阶段立即失败（`502 AI_UPSTREAM_ERROR`），上游请求命中数为 `0`。 | **PASS** |
| `TestV11_Strict_PerUser_Privacy_Against_Other_Admins_And_CacheControl` | 严格每用户私有隔离（含防其他管理员越权）与 `no-store` 响应头 | `1.14s` | 创建 `admin1`（`ADMIN`）、**第二管理员 `admin2`（`ADMIN`）** 与普通用户 `alice`（`USER`）：`admin1` 与 `admin2` 访问 `alice` 的 `moments`（含详情/更新/对话/生成日记/存笔记/软硬删除）、`memories`（列表/删除）及跨用户伪造 `attachmentId`/`sourceMomentId` 全部被拦截（`404 NOT_FOUND` 或空集）；全量成功与错误响应均携带 `Cache-Control: private, no-store`。 | **PASS** |
| `TestV11_PhotoGreeting_Plaintext_And_S9_ChunkedAEAD_Encrypted_Attachments` | 多模态照片主动搭话（明文多块附件 + S9 64KiB 分块 AEAD 加密附件透明解密） | `1.45s` | 1) 默认明文模式下上传 `>128 KiB` 多分块 PNG 并触发 `photo_greeting`，校验视觉模型收到的解码图片 `SHA-256` 与 EXIF 清洗后 `PlainSHA256` 一致；<br>2) 开启 S9 附件静态加密（确认磁盘 `.mokkienc` `MOKKIENC` 魔数头）后，新上传加密多块 PNG 创建时刻触发 `photo_greeting`，以及对后台已转为 `.mokkienc` 的原时刻执行 `diary:generate`，均透明流式解密并将 100% 一致的 PNG 字节送达 `gpt-4o-vision`。 | **PASS** |
| `TestV11_EndToEnd_STT_SSEChat_TraceableMemories_Diary_ConcurrentIdempotentSave_And_Sync` | 方案 A 语音转写、SSE 对话、可溯源长期记忆生命周期、并发幂等落库私密笔记与多设备同步 | `1.39s` | 1) **方案 A 语音转写**：未配置 `sttModel` 时 `/niannian/transcribe` 返回 `503 STT_NOT_CONFIGURED`（供前端无缝回退 Web Speech API）；配置 `whisper-large-v3` 后转发 `language=zh` 正常返回转写文本；<br>2) **SSE 对话与长期记忆**：验证 `/chat` 推送 `delta`/`memory_extracted`/`done`、`clientMessageId` 幂等重放、`GET /memories` 返回 `sourceMomentId`/`sourceMomentTitle`/`sourceQuote` 溯源字段、手动录入记忆注入后续对话 System Context、以及 `DELETE /memories/{id}`（「遗忘」）后立即停止注入；<br>3) **日记与并发幂等存笔记**：`/diary:generate` SSE 流式产出第一人称日记 → **8 协程并发 + 顺序重试**携带同一 `Idempotency-Key` 调用 `/diary:save-note`，严格仅创建 **1 条** `PRIVATE` 默栖笔记（含 `#念念` 标签与原照片附件关联，跨时刻复用同 Key 返回 `409 Conflict`），第二台设备通过 `GET /api/v1/sync/changes?since_seq=0` 成功拉取 `note` `UPSERT` 变更，最终 `store.IntegrityCheck` 通过。 | **PASS** |

### 14.2 MokkiNote v1.1.0 全仓无缓存最终回归统计（19 Go 包 + 15 前端测试文件）

| 验证维度 | 实测命令 / 覆盖范围 | 实测结果 | 状态 |
| :--- | :--- | :--- | :--- |
| **Go 静态检查 (`GATE-04`)** | `CGO_ENABLED=1 go vet -tags "sqlite_fts5" ./...`（`task-936`） | 0 警告、0 错误（`Exit Code 0`） | **PASS** |
| **Go 全仓 19 包无缓存竞态回归 (`GATE-05`)** | `CGO_ENABLED=1 go test -tags "sqlite_fts5" -race -count=1 ./...`（非沙盒完整回环与真二进制实测 `task-959`，**0 跳过**）：<br>• `internal/ai` (`3.634s`)、`internal/attachments` (`6.062s`)、`internal/auth` (`25.600s`)、`internal/config` (`1.782s`)、`internal/crypto` (`2.755s`)、`internal/db` (`11.169s`)、`internal/httpapi` (`18.984s`)、`internal/migration` (`51.552s`)、`internal/mindmaps` (`3.026s`)、`internal/niannian` (`6.371s`)、`internal/notes` (`4.740s`)、`internal/sync` (`6.343s`)<br>• `tests/fixtures/mymemosgen` (`13.522s`)、`tests/gate00` (`6.333s`)、`tests/m1_security` (`28.705s`)、`tests/m2_integration` (`10.751s`)、`tests/m3_migration` (`35.415s`，含真实 `old/mymemos` 二进制演练)、`tests/phase5_e2e` (`8.688s`，含裸机恢复)、`tests/v11_niannian` (`13.583s`) | **19 / 19 Go 测试包 100% PASS**，0 失败、0 跳过、0 数据竞争（`Exit Code 0`）<br>*(注：受限沙盒环境因拦截本地 `127.0.0.1` 套接字，回环 mock AI 测试需在正常本地网络栈运行)* | **PASS** |
| **前端类型、Vitest 单测与生产构建 (`GATE-06`~`07`)** | `npm --prefix mokkinote/web run typecheck` (`tsc --noEmit`)<br>`npm --prefix mokkinote/web run test` (`vitest run`)<br>`npm --prefix mokkinote/web run build` (`vite build`)（`task-887`） | TypeScript 0 错误；**15 个测试文件 / 38 项单测 100% PASS**（含新增 `NiannianGallery`、`MemoryModal`、`VoiceWaveformComposer`、`AIProvidersPanel`）；生产构建 `3827 modules transformed` 成功（`34.32s`，`Exit Code 0`） | **PASS** |
| **只读隔离、图标哈希与零敏感跟踪 (`GATE-01`~`03`)** | • `old/mymemos` 与 `old/chouchou` `git status --porcelain` 严格为空<br>• `mokkinote/app.png` SHA-256 = `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A`<br>• `tests/gate00` 四项门禁全绿，工作区零临时 `.db`/`.exe`/`.key` 残留 | 全部门禁校验 **100% PASS** | **PASS** |

### 14.3 诚实边界说明与最终签核结论

- **已验证边界**：`v1.1.0「念念」` 后端数据库迁移（`0002_niannian.sql`）、管理员 BYOK 加密密钥存储与 AAD 完整性、生产模式 SSRF `netguard`、跨管理员级每用户绝对隐私隔离、S9 加密照片透明多模态读取、SSE 流式对话与跨块密钥脱敏、可溯源记忆增删与「遗忘」即时生效、8 协程并发幂等落库私密笔记、多设备增量同步、Whisper/WebSpeech 语音回退链路及前后端全仓回归均已 **100% 实测通过**。
- **外部运行环境说明**：多模态大模型与 Whisper 转写端到端链路通过本地真实 HTTP/SSE 协议级 Mock 上游完成闭环验证；真实公网云厂商 API（OpenAI / Anthropic / Gemini）连通性取决于部署后管理员填入的自有 BYOK API Key，另有前序记录的外部用户脱敏生产旧库与宿主机 Docker Engine 烟测边界保持不变。

- **QA v1.1.0 最终签核结论**：**APPROVED FOR RELEASE（MokkiNote v1.1.0「念念」独立安全隐私验收 + 全仓 19 Go 包 `-race` 无缓存回归 + 前端 15 文件/38 单测与生产构建 + `GATE-00`~`03` 100% 验收通过）**。






