# MokkiNote（默栖）数据库兼容与迁移规范 (`MIGRATION_SPEC.md`)

> 文档版本：v1.0 Cross-Reviewed（Phase 3 跨角色交叉评审定稿，等待用户审批后冻结为 v1.0）  
> 文档负责人：后端工程师（Backend Engineer），已与技术架构师、前端工程师、测试工程师完成交叉对齐  
> 最高优先级声明：**完整兼容 `old/mymemos/` 实际使用的 SQLite 数据库是不可降低的核心交付要求。**  
> 决策依据：`DECISIONS.md`（DEC-003、DEC-005、DEC-007、DEC-009 Q1/Q2/Q7）、`DATABASE_SPEC.md`（v1.0 Cross-Reviewed）、`API_SPEC.md`（§2.6）、`SECURITY.md`（S16/S17）、`TEST_PLAN.md`（`TC-MIG-01` ~ `TC-MIG-12`）

---

## 1. 验证边界与三层验收准则（诚实声明）

1. **已从源码确认的基线**：
   - `old/mymemos`（HEAD `dd55dba4`）：SQLite Schema `0.28.1`（11 张标准表 + `0.2`~`0.28/00` 共 54 份迁移脚本 + `proto/store/*.proto` 全部载荷定义）。
   - `old/chouchou`（HEAD `94404d06`）：在 `old/mymemos` 之上追加 `0.28/01`~`04` 至 Schema `0.28.5`（+15 张扩展表，总计 26 张表；`AttachmentPayload` +3 标志；`UserSetting` +`LEDGER`；`AIProviderType` +`ANTHROPIC`）。
2. **明确未验证范围**：
   - 经递归扫描确认，`old/mymemos/` 与 `old/chouchou/` 目录内**无任何真实 `.db` / `.sqlite` / `.db-wal` / `.db-shm` 文件及真实 `assets/` 目录**；`old/chouchou/docs/operations/sqlite-upgrade.md` 亦证实用户线上生产库从未检视。
3. **三层验证门禁（DEC-003 & DEC-009 Q1）**：
   - **L1（Phase 3/4 自动化强门禁）**：在隔离 `t.TempDir()` 中构造并运行 `F1`~`F10` 十大合成夹具，覆盖 `MIG-01` ~ `MIG-12` 全部 18 项 P0/P1 用例（零触碰 `old/*`）。
   - **L2（结构校准）**：若用户提供无正文 `.schema` 输出、`BASIC.schemaVersion` 与 `attachment.storage_type` 分布采样，立即校验是否存在未收录表/列并补入回归夹具。
   - **L3（最终真库验收门槛）**：对用户真实生产库三件套副本执行端到端迁移演练与完整性对账；在 L3 完成前，所有交付报告均须诚实标注“L1 合成验证通过，L3 真库待演练”。

---

## 2. 强制只读快照与 WAL/SHM 一致性读取规范（S16 / DEC-007）

### 2.1 禁止原地打开红线
`old/chouchou/docs/operations/sqlite-upgrade.md`（L19）证实：对 WAL 模式 SQLite 直接使用 `mode=ro` 打开，SQLite 仍可能在原目录创建或修改 `-shm` 文件。因此 MokkiNote 迁移器必须严格执行以下流程：

1. **三件套原子快照复制（本地路径模式）**：
   - 校验用户提供的源路径：拒绝 `file:` URI、拒绝 Windows UNC 路径（`\\server\share`）、使用 `filepath.EvalSymlinks` 校验为常规文件。
   - 计算源 `.db`（及同目录若存在的 `<db>-wal`、`<db>-shm`）的 **迁移前 SHA-256**，持久化至 `import_jobs.source_hashes_json`。
   - 将 `.db`、`<db>-wal`（若存在）、`<db>-shm`（若存在）按顺序完整复制到隔离工作目录 `<mokkinote_data>/tmp/import_<jobId>/snapshot/`。
   - **仅对隔离快照副本**执行只读打开（标准非加密 SQLite 连接，严禁向原路径发起任何 `sql.Open`）。
   - 作业结束（无论成功、失败或取消）后，再次计算原路径三件套的 **迁移后 SHA-256**，断言与迁移前 100% 字节一致，并记入完整性报告（满足 `MIG-07-01`）。

2. **Web 分片上传模式与 SQLite 文件头 WAL 强检测**：
   - Web 向导允许分片上传主 `.db` 文件、可选伴随的 `-wal` 与 `-shm` 文件，以及可选 `assets.zip` 附件包。
   - 收到主 `.db` 文件后，先校验前 16 字节魔数等于 `"SQLite format 3\x00"`（非合法 SQLite 立即在预检返回 `preflight_failed`，满足 `MIG-03-01`）。
   - 读取 SQLite 文件头第 18、19 字节（`File format write version` 与 `File format read version`）：
     - 若任一字节为 `2`（表示数据库处于 **WAL 日志模式**），而本次任务**未同时提供 `-wal` 文件**，预检响应必须返回 `walMissingWarning: true` 及告警码 **`WAL_SIDECAR_MISSING_WARNING`**（“检测到源库为 WAL 模式但未提供 `-wal` 文件，可能缺失最近未 checkpoint 的写入记录”）；管理员在 UI 显式确认 `acknowledgeWalWarning: true` 或补充上传 `-wal` 后方可执行（满足 `TC-MIG-07-MISSING-WAL` / `MIG-07-02`）。
   - 在隔离快照副本上打开连接后，第一时间执行 `PRAGMA quick_check` 与 `PRAGMA integrity_check`；任一结果非 `ok` 即标记物理损坏并阻断迁移（满足 `MIG-05-02`）。

---

## 3. 列级动态自省与未知数据无损保底机制

为彻底避免 `old/mymemos` `protojsonUnmarshaler{DiscardUnknown: true}` 静默丢字段与 `old/chouchou` `ValidateSQLite` 死板 DDL 文本比对拒绝真实旧库的缺陷，迁移器采用**动态自省 + 差集无损归档**：

1. **Schema 元数据自省**：
   - 查询 `SELECT type, name, tbl_name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'` 枚举全部物理表。
   - 对每张表执行 `PRAGMA table_xinfo("<escaped_table_name>")` 获取实际列名、类型与顺序（标识符使用双引号严格转义，满足 `SEC-01`）。
   - 版本识别优先级：读取 `system_setting(name='BASIC')` 的 `schemaVersion`；若不存在该表或键，则根据物理表特征（如是否存在 `resource` / `memo_organizer` / `webhook` / `tag` / `migration_history`）自动判定兼容分支（支持 `v0.22` ~ `v0.28.5`）。
2. **三类未知数据的无损保底存储（`legacy_import_extensions`）**：
   - **未知表**（非 `mymemos` 标准表且非需直接迁移的实体表，包括 `chouchou` 的 15 张扩展表及用户手工自定义表）：逐行脱敏序列化为 JSON 归档至 `legacy_import_extensions(id, import_job_id, source_kind, source_table, source_key, target_entity_type=NULL, target_entity_id=NULL, extension_kind='unknown_table'|'deferred_feature', raw_payload_json, created_at_ms)`。
   - **已知表中的未知列**（例如用户手工在 `memo` 表新增 `custom_mood TEXT` 列）：解析标准列的同时，将所有不在标准列白名单中的列名与值捕获进 `raw_payload_json`（`extension_kind='unknown_column'`）并绑定到 `target_entity_type` / `target_entity_id`。
   - **JSON 载荷中的未知键**：解析 `memo.payload`、`attachment.payload`、`inbox.message`、`user_setting.value`、`system_setting.value` 时，一律先解入 `map[string]json.RawMessage`，逐个 `delete()` 已消费的标准键；若剩余非空 map，则脱敏后原样序列化存入 `raw_payload_json`（`extension_kind='unknown_json_keys'`，满足 `MIG-06-01`）。

---

## 4. 全量逐表逐字段映射表（0 遗漏，与 `DATABASE_SPEC.md` 29 表 100% 对齐）

### 4.1 `old/mymemos`（Schema `0.28.1`）核心 11 表完整映射

#### 表 1：`user` → `users`（经由显式账号安全映射）
| 源列 (`user`) | 目标表与列 (`DATABASE_SPEC.md`) | 转换与安全规则 |
| :--- | :--- | :--- |
| `id` (INTEGER PK) | `import_entity_map(source_table='user', source_key=id)` | 记录旧整型 ID 供全表外键重写；不复用自增 ID |
| `username` | `users.username` / `legacy_import_extensions` | **合并归属模式**：归集到新管理员，保留原创建者信息在 `legacy_import_extensions`；**受限用户模式**：冲突时自动后缀去重 |
| `role` (`ADMIN`/`USER`/`HOST`) | `users.role` | v0.26 前 `HOST` 等价识别为 `ADMIN`；创建受限新账号时默认降级为 `USER`，绝不自动授予管理员权限 |
| `row_status` (`NORMAL`/`ARCHIVED`) | `users.status` | `NORMAL`→受限新账号设 `'LOCKED'` 待管理员激活；`ARCHIVED`→`'ARCHIVED'` |
| `email`, `nickname`, `description` | `users.email`, `display_name`, `bio` | 单用户归集模式可按需补全空资料；多用户受限模式完整保留 |
| `password_hash` | **严禁迁移**（新受限账号 `password_algo='locked'`, `password_hash='!'`） | **安全红线**：不复用旧 bcrypt 哈希，防止旧弱密码带入新系统（满足 `MIG-10-01`） |
| `avatar_url` | `users.avatar_mime`, `users.avatar_blob` | 若为 `data:<mime>;base64,...` 内联 Data URI 且 MIME 在白名单内，解码写入 `avatar_mime` + `avatar_blob`；外链保留至扩展元数据；非法格式记入告警跳过 |
| `created_ts`, `updated_ts` | `users.created_at_ms`, `updated_at_ms` | Unix 秒级整数 `× 1000` 转为 UTC Unix 毫秒整数 |

#### 表 2：`memo` → `notes` 或 `note_comments`（先分离评论树！）
> **关键前置规则（`MIG-01-04`）**：导入 `memo` 前，先扫描 `memo_relation WHERE type = 'COMMENT'` 构建评论集合与父子关系图。任何作为 `memo_relation.memo_id`（且其 `related_memo_id` 在源 `memo` 中存在）的记录，归类为**评论**写入 `note_comments`，**绝不混入顶层 `notes` 流**。若评论的父笔记不存在（孤儿评论），归档至 `legacy_import_extensions(extension_kind='quarantined_orphan')` 并写入对账报告。

| 源列 / 载荷 (`memo`) | 目标表与列 (`DATABASE_SPEC.md`) | 转换与容错规则 |
| :--- | :--- | :--- |
| `id` & `uid` | `import_entity_map(source_table='memo', source_key=uid)` | `uid` 作为主幂等键 `source_key`（若极老库 `uid` 为空则回退 `"id:" + id`）；内存同时建 `oldMemoID -> newNoteID/newCommentID` 映射 |
| `creator_id` | `notes.owner_id` / `note_comments.author_id` | 按管理员提交的 `userMappings` 映射目标用户 ID；若 `creator_id` 在 `user` 表不存在（孤儿创建者），归属当前执行迁移的管理员并在 `legacy_import_extensions` 记录原 `creator_id` |
| `created_ts`, `updated_ts` | `display_time_ms`, `created_at_ms`, `updated_at_ms` | `created_ts * 1000` 同时写入 `display_time_ms` 与 `created_at_ms`（完整保留历史补记时间线与热力图） |
| `row_status` (`NORMAL`/`ARCHIVED`) | `notes.archived` | `NORMAL`→`0`；`ARCHIVED`→`1` |
| `content` | `notes.content_md` / `note_comments.content_md` | 原始 Markdown 文本 100% 字节无损保留并同步写入 `notes_fts`；计算内容 SHA-256 供对账报告抽样/全量校验 |
| `visibility` (`PUBLIC`/`PROTECTED`/`PRIVATE`) | `notes.visibility` | `PUBLIC` / `PROTECTED` / `PRIVATE` 直接对应（缺省或非法值安全回退 `'PRIVATE'`） |
| `pinned` (`0`/`1`) | `notes.pinned` | `0` / `1`；v0.24 前库若无此列，从 `memo_organizer.pinned` 合并读取 |
| `payload.property.title` | `notes.title` | 保留；若为空则由服务端 Markdown 解析器按首个 H1 计算填充 |
| `payload.property.{has_link, has_task_list, has_code, has_incomplete_tasks}` | `notes.has_links`, `has_tasks`, `has_code`, `has_incomplete_tasks` | 从 `payload` 读取并与正文重算交叉核验 |
| `payload.location.{placeholder, latitude, longitude}` | `notes.location_json` | 完整保留规范化 JSON（无损保留经纬度与地点名） |
| `payload.tags[]` | `tags` + `note_tags` | 规范化去重后写入 `tags(owner_id, name)` 与 `note_tags(note_id, tag_id)`；兼容历史 `0.22` 前独立 `tag` 表；若 `payload` 损坏（坏 JSON），从正文提取 `#tag` 并把坏串原样存入 `legacy_import_extensions`（满足 `MIG-05-01`） |
| `payload` 未知 JSON 键 & `memo` 未知列 | `legacy_import_extensions` | 差集键与未知列 100% 原样 JSON 归档 |
| （新系统字段） | `notes.revision = 1`, `sync_change_log` | 初始版本号 `1`，导入完成后按顺序写入同步基准水位 |

#### 表 3：`memo_relation` → `note_links` / `note_comments.parent_comment_id`
| 源列 (`memo_relation`) | 目标表与列 (`DATABASE_SPEC.md`) | 转换与孤儿规则 |
| :--- | :--- | :--- |
| `type = 'REFERENCE'` (`memo_id`, `related_memo_id`) | `note_links(source_note_id, target_note_id, link_type='REFERENCE')` | 两端均为不同且有效的 `notes` 时写入（自引用或任一端缺失/指向评论时记入 `quarantinedOrphans.memoRelations` 并归档至 `legacy_import_extensions`） |
| `type = 'COMMENT'` (`memo_id`, `related_memo_id`) | `note_comments.note_id` & `parent_comment_id` | 递归追踪评论树找到顶层主笔记 `rootNoteId` 写入 `note_comments.note_id`；若直接父级也是评论则写入 `parent_comment_id`；存在环路或父级缺失时阻断循环并隔离归档 |

#### 表 4：`attachment`（v0.26 前为 `resource`）→ `attachments` + `note_attachments` + 托管文件
| 源列 / 载荷 (`attachment`) | 目标表与列 (`DATABASE_SPEC.md`) | 转换与路径/存储规则 |
| :--- | :--- | :--- |
| `uid` | `import_entity_map(source_table='attachment', source_key=uid)` | 作为主幂等键 `source_key` |
| `creator_id` | `attachments.owner_id` | 经 `userMappings` 映射 |
| `filename` | `attachments.filename` | 清洗危险路径字符（`filepath.Base`、去空字节与控制符），磁盘 `storage_path` 一律使用服务端生成 `<2-char-shard>/<attachment_id>.bin|.enc`，展示名保留安全原名（满足 `SEC-05`） |
| `type` | `attachments.mime_type` | 规范化 MIME（为空时按内容魔数检测回退 `application/octet-stream`） |
| `size` | `attachments.plain_size_bytes`, `attachments.blob_status` | 实际读取到字节后以真实长度为准、计算 `plain_sha256` 并置 `blob_status='ready'`；若与源 `size` 不一致记录 `sizeMismatchCount` 告警；缺失文件保留源 `size` 并置显式列 **`attachments.blob_status='missing_blob'`** |
| `memo_id` | `note_attachments(note_id, attachment_id)` | 若 `memo_id` 对应主笔记→写入 `note_attachments`；若对应评论→在 `legacy_import_extensions` 记录原评论附件归属并保持隔离（不越权暴露给主笔记分享链接）；若 `memo_id` 为 NULL 或指向**不存在的孤儿笔记**→**自动降级为独立附件**（`note_attachments` 无记录，保留文件本身，满足 `MIG-05-01`） |
| `storage_type = ''` (DB Blob) + `blob` | `storage_backend='LOCAL'`, `blob_status='ready'` | 直接提取 `blob` 写入 `<staging>/<jobId>/<newId>`，计算 `plain_sha256`；若当前 MokkiNote 全局附件加密已开启，则直接按 64 KiB 分块 AEAD 加密落盘（`encryption_state='encrypted'`） |
| `storage_type = 'LOCAL'` + `reference` | `storage_backend='LOCAL'`, `blob_status='ready'\|'missing_blob'` | **路径解析四级安全回退**：<br>1) 统一替换 `\` 为 `/`，严禁 `..`、空字节与 UNC 路径；<br>2) 若 `reference` 为相对路径（如 `assets/1712...png`），在 `assetsRoot` 与 `filepath.Dir(assetsRoot)` 下解析；<br>3) **适配 `old/mymemos` 绝对路径源码缺陷**（`attachment_service.go:458-470`）：若 `reference` 为旧服务器绝对路径（如 `/var/opt/memos/assets/xxx` 或 `C:/ProgramData/memos/assets/xxx`），安全截取 `/assets/` 之后的相对后缀在受管 `assetsRoot` 中查找（严禁读取 `assetsRoot` 外部宿主机文件！）；<br>4) 每步解析后强制 `filepath.EvalSymlinks` 验证目标严格落在受管 `assetsRoot` 内部（满足 `SEC-05`）。文件不存在时设 `storage_path=''`、`plain_sha256=''`、**`blob_status='missing_blob'`**、写入报告 `missingAttachments`、**不中断其他记录导入**（满足 `MIG-04-01`） |
| `storage_type = 'S3'` + `reference` + `payload.s3_object` | `storage_backend='S3'`, `blob_status='external'`, `storage_path=s3_object.key`, `external_meta_json` | 保留 `s3_object.key`、`bucket`、`endpoint`、`region` 元数据；**强制剥离并丢弃 `s3_config.access_key_secret` 与 `access_key_id`**，绝不写入数据库或报告 |
| `storage_type = 'EXTERNAL'` + `reference` | `storage_backend='EXTERNAL'`, `blob_status='external'`, `storage_path=reference` | 仅保留 `http://` / `https://` 合法外链元数据 |
| `payload.motion_media` | `attachments.motion_meta_json` | 完整保留 Apple Live Photo（`group_id`/`STILL`/`VIDEO`）与 Android Motion Photo 元数据 |
| （`chouchou` 扩展标记）`payload.theme_image` / `payload.niannian_session_id` | 过滤并归档至 `legacy_import_extensions` | 若 `theme_image == true` 或属于未确认的 `niannian_session_id` 临时会话图，归档而不污染普通媒体库（已确认并绑定到正式 `memo_id` 的念念图片按普通笔记附件正常导入） |
| 衍生缓存目录 `.thumbnail_cache/`、`.motion_cache/` | **跳过不导入** | 属于可再生缓存，不计入附件实体 |

#### 表 5 ~ 表 11：其余 7 张标准表映射
| 源表 | 关键源字段 | 目标表与处理规则 (`DATABASE_SPEC.md`) |
| :--- | :--- | :--- |
| **`reaction`** | `creator_id`, `content_id` (`"memos/" + uid`), `reaction_type`, `created_ts` | 解析 `"memos/"` 前缀查找目标 `note_id`（`target_type='NOTE'`）或 `comment_id`（`target_type='COMMENT'`）；映射 `creator_id`；写入 `note_reactions(target_type, target_id, user_id, emoji, created_at_ms)`。无效前缀或目标缺失归档至 `legacy_import_extensions(extension_kind='quarantined_orphan')` |
| **`memo_share`** | `uid`, `memo_id`, `creator_id`, `created_ts`, `expires_ts` | 写入 `note_shares(token=uid, note_id, creator_id, enabled, created_at_ms, expires_at_ms)`。依据 **DEC-009 Q7**：默认 `enabled = 0`（禁用态），仅当管理员在向导显式勾选 `sharePolicy = "preserve_active"` 且 `expires_ts` 未过期时置 `enabled = 1`；孤儿分享归档 |
| **`user_setting`** | `user_id`, `key`, `value` (protojson) | - `GENERAL` (`locale`, `memo_visibility`, `theme`) → 映射至 `user_preferences(locale, default_visibility, palette)`（其中 `ocean`/`forest`/`sakura`/`sunset`/`lavender`/`midnight` 1:1 映射至 `palette`，`zh-Hans`/`en` 映射至 `locale`）<br>- `SHORTCUTS` (`shortcuts[].{id,title,filter}`) → 写入 `saved_filters(owner_id, title, filter_expr)`<br>- `WEBHOOKS` → 默认禁用态归档至 `legacy_import_extensions(extension_kind='deferred_feature')`<br>- `LEDGER`（`chouchou`） → 归档至 `legacy_import_extensions(extension_kind='deferred_feature')`<br>- **`REFRESH_TOKENS`、`PERSONAL_ACCESS_TOKENS`、`TWO_FACTOR`** → **严格丢弃不迁移**（`TWO_FACTOR` 仅在报告中计数提示“原账号曾启用 2FA，请在新系统重新绑定”，绝不输出 `secretCiphertext` 或恢复码哈希） |
| **`system_setting`** | `name`, `value` (protojson) | - `BASIC` → 仅读取 `schemaVersion` 写入报告；**严禁迁移或回显 `secretKey`**<br>- `TAGS` (`tags[pattern].{backgroundColor, blurContent}`) → 1:1 写入 `tag_styles(owner_id, pattern, is_regex=1, bg_color, blur_content)`（保留防窥模糊规则）<br>- `GENERAL` → `customProfile.{title,description}`、`weekStartDayOffset` 可选导入至 `instance_settings`；**永久丢弃 `additionalScript`（DEC-009 Q2 高危 XSS 移除项）**，在报告中记录“已按安全策略移除旧 `additionalScript`”<br>- `MEMO_RELATED` → `contentLengthLimit`, `reactions` 导入至 `instance_settings['note_policy']`<br>- `STORAGE`、`NOTIFICATION`、`AI` → **强制脱敏剥离所有 `accessKeySecret`、`smtpPassword`、`apiKey`**，仅将非密钥配置概要记入 `legacy_import_extensions` 并在报告提醒管理员重新配置 |
| **`inbox`** | `sender_id`, `receiver_id`, `status`, `message` (`MEMO_COMMENT`/`MEMO_MENTION` 内嵌整型 `memo_id`, `related_memo_id`) | 重写 `sender_id`、`receiver_id` 与 JSON 内嵌整型 `memo_id`/`related_memo_id` 为新 UUID 引用后归档至 `legacy_import_extensions(extension_kind='deferred_feature')` |
| **`idp`** & **`user_identity`** | `uid`, `name`, `type`, `identifier_filter`, `config`, `user_id`, `provider`, `extern_uid` | **强制剥离 `config.oauth2Config.clientSecret`**，脱敏归档至 `legacy_import_extensions(extension_kind='deferred_feature')` |

### 4.2 历史旧表（`< v0.28`）与 `old/chouchou`（`0.28.5`）15 张扩展表兼容规则

| 源表类别 | 具体表名 | 迁移器处理策略 |
| :--- | :--- | :--- |
| **`mymemos` `<0.28` 历史表** | `resource`（<0.26） | 等价视作 `attachment` 表走标准附件管线（兼容旧 `internal_path` / `external_link` 列名映射至 `reference`） |
| | `memo_organizer`（<0.26） | 若 `memo` 表缺少 `pinned` 列或值为 0，关联读取 `memo_organizer(pinned=1)` 合并置顶态 |
| | `webhook`（<0.25） | 脱敏归档至 `legacy_import_extensions` |
| | `tag`（<0.22） | 合并补全标签字典至 `tags` |
| | `activity`（<0.27）、`migration_history`（<0.22） | 归档至 `legacy_import_extensions` 并在报告记录版本来源 |
| **`chouchou` `0.28.5` 15 张扩展表** | `niannian_session`, `niannian_message`, `niannian_draft`, `niannian_session_image`, `niannian_confirmation`, `niannian_confirmation_image`, `ledger_record`, `ledger_tag`, `ledger_request`, `ledger_tombstone`, `user_theme`, `theme_asset`, `crypto_key`, `crypto_key_slot`, `ai_credential` | **无报错识别 + 分类无损归档**：<br>1) 业务扩展表（`niannian_*`, `ledger_*`, `user_theme`, `theme_asset`）按行完整归档至 `legacy_import_extensions`（`ledger_*` 密文 BLOB 以 Base64 原样保留，在报告提示“若需解密还原请使用原 `.chouchou-ledger` 备份”）；<br>2) 密钥与密文凭证表（`crypto_key`, `crypto_key_slot`, `ai_credential`）仅在报告中记录行数提示存在加密扩展表，**严禁将任何密文密钥材料打印到日志或报告** |

---

## 5. 拓扑导入顺序、幂等防重与原子回滚协议

### 5.1 严格拓扑执行顺序
为满足 MokkiNote 开启 `PRAGMA foreign_keys = ON` 后的强参照完整性，迁移按以下拓扑顺序执行：
1. **Stage 1（快照与自省）**：复制三件套 → 核验源 SHA-256 → 文件头 WAL 检测 → `PRAGMA integrity_check` → 动态表/列自省。
2. **Stage 2（附件 Staging 落盘）**：在 DB 写事务之外，先提取所有 DB Blob 与 `LOCAL` 文件至 `<mokkinote_data>/attachments_staging/<jobId>/<newAttachmentId>`（若全局开启附件加密则直接分块 AEAD 加密落盘），逐文件计算明文 SHA-256 并 `fsync`。
3. **Stage 3（单事务原子入库）**：在 MokkiNote SQLCipher 主库开启 `BEGIN IMMEDIATE` 写事务，按序写入：
   `users`（仅新受限用户） → `tags` & `tag_styles` → `notes`（仅顶层主笔记） → `note_tags` → `note_comments`（递归父子序） → `note_links` → `attachments` & `note_attachments` → `note_reactions` → `note_shares` → `saved_filters` & `user_preferences` & `instance_settings` → `legacy_import_extensions` → `import_entity_map` → 推进 `sync_change_log` → 更新 `import_jobs(status='completed')`。
4. **Stage 4（附件原子切入与清理）**：DB 事务 `COMMIT` 成功后，将 `<attachments_staging>/<jobId>/*` 原子 `rename` 移入正式附件目录（同文件系统零拷贝）；随后校验原源库三件套 SHA-256 未变更，并删除 `<tmp>/import_<jobId>/` 快照目录。
5. **失败/取消回滚保障（`MIG-09-01`）**：
   - 若 Stage 2/3 任一步发生 IO 错、磁盘满、约束失败或用户取消：DB 事务立即 `ROLLBACK`，并彻底删除 `<attachments_staging>/<jobId>/` 与临时快照目录；目标库与正式附件目录保持 100% 迁移前原貌。
   - 若 Stage 3 已提交但 Stage 4 切入中途崩溃：重启恢复器扫描 `import_jobs` 与 `attachments_staging/`，继续完成剩余文件的幂等 `rename` 并验证 `plain_sha256`。

### 5.2 幂等防重机制（`MIG-08-01`）与作业互斥（M5）
- **全局作业互斥（M5）**：执行 `import_jobs`（`status = 'running'`）期间与 `attachment_encryption_jobs`（`status = 'running'`）全局互斥；若存在正在进行的附件加解密切换任务，触发迁移执行立即返回 `409 OPERATION_IN_PROGRESS`。
- **源库指纹 `source_fingerprint`**：由源库逻辑标识构成（优先 `SHA-256(sorted_earliest_10_memo_uids + earliest_user_created_ts + basic_schema_version)`，空库回退源 `.db` 文件 SHA-256），避免因两次快照时间不同导致 WAL 合并后文件哈希变化而无法识别为同一源库。
- **实体映射表 `import_entity_map`**：唯一键 `UNIQUE(source_fingerprint, source_table, source_key)`，外加在 `notes(owner_id, legacy_uid)` 与 `attachments(owner_id, legacy_uid)` 建立兜底查询索引。
- **二次导入行为**：默认 `duplicatePolicy = "skip_existing"`——命中已导入记录时跳过写入并累加 `skippedIdempotent` 计数，同时比对源内容哈希与目标当前内容是否不同，若用户在 MokkiNote 已编辑过该笔记，绝不静默覆盖，仅在报告记录 `modifiedInTargetCount`。

---

## 6. 脱敏完整性对账报告 JSON Schema（`MIG-12-01`）

### 6.1 计数恒等式（自动化测试强断言）
对每类业务实体 `E`（`notes`, `comments`, `links`, `attachments`, `reactions`, `shares`, `tags`, `savedFilters`），报告必须严格满足：
$$\text{sourceCount}(E) = \text{imported}(E) + \text{skippedIdempotent}(E) + \text{quarantinedOrphan}(E) + \text{skippedByPolicy}(E)$$

### 6.2 脱敏规则（零敏感信息泄露）
报告 JSON 与 Markdown 导出文件**严禁包含**：`password_hash`、`secretKey`、`secretCiphertext`、`secretNonce`、`api_key`/`apiKey`、`accessKeySecret`、`smtpPassword`、`clientSecret`、`token_hash`、`recovery_codes`、任何笔记正文明文或用户完整本地绝对路径。

### 6.3 标准 JSON Schema 结构
```json
{
  "reportVersion": "1.0",
  "jobId": "0195c300-...",
  "status": "completed",
  "verificationTier": "L1_SYNTHETIC_OR_L3_REAL_COPY",
  "startedAt": "2026-11-22T12:10:00.000Z",
  "completedAt": "2026-11-22T12:10:12.450Z",
  "source": {
    "detectedProduct": "mymemos",
    "detectedSchemaVersion": "0.28.1",
    "walModeDetected": true,
    "walFileProvided": true,
    "walMissingWarningAcknowledged": false,
    "sourceFilesVerifiedReadOnly": true,
    "sourceFileChecksums": {
      "dbSha256Before": "a1b2...",
      "dbSha256After": "a1b2...",
      "walSha256Before": "c3d4...",
      "walSha256After": "c3d4...",
      "unchanged": true
    }
  },
  "summary": {
    "notes": { "sourceCount": 500, "imported": 498, "skippedIdempotent": 0, "quarantinedOrphan": 2, "skippedByPolicy": 0 },
    "comments": { "sourceCount": 42, "imported": 40, "skippedIdempotent": 0, "quarantinedOrphan": 2, "skippedByPolicy": 0 },
    "links": { "sourceCount": 35, "imported": 34, "skippedIdempotent": 0, "quarantinedOrphan": 1, "skippedByPolicy": 0 },
    "attachments": {
      "sourceCount": 120,
      "imported": 118,
      "skippedIdempotent": 0,
      "quarantinedOrphan": 0,
      "skippedByPolicy": 2,
      "breakdown": { "databaseBlob": 40, "localReady": 70, "localMissingBlob": 3, "s3MetadataOnly": 4, "externalUrl": 1, "detachedOrphanMemo": 2 }
    },
    "reactions": { "sourceCount": 88, "imported": 87, "skippedIdempotent": 0, "quarantinedOrphan": 1, "skippedByPolicy": 0 },
    "shares": { "sourceCount": 5, "imported": 5, "skippedIdempotent": 0, "quarantinedOrphan": 0, "skippedByPolicy": 0, "importedDisabled": 5 },
    "tags": { "sourceCount": 64, "imported": 64, "skippedIdempotent": 0, "quarantinedOrphan": 0, "skippedByPolicy": 0 },
    "tagStyles": { "sourceCount": 6, "imported": 6, "skippedIdempotent": 0, "quarantinedOrphan": 0, "skippedByPolicy": 0 },
    "savedFilters": { "sourceCount": 4, "imported": 4, "skippedIdempotent": 0, "quarantinedOrphan": 0, "skippedByPolicy": 0 }
  },
  "integrityVerification": {
    "targetIntegrityCheck": "ok",
    "targetForeignKeyCheckViolations": 0,
    "contentHashSampleCount": 500,
    "contentHashMatchedCount": 500,
    "attachmentBytesVerifiedCount": 110,
    "attachmentBytesMismatchCount": 0
  },
  "extensionsArchived": {
    "unknownTables": [{ "tableName": "custom_bookmarks", "rowCount": 12 }],
    "unknownColumns": [{ "tableName": "memo", "columnName": "custom_mood", "nonNullRowCount": 8 }],
    "unknownPayloadKeys": [{ "tableName": "memo", "key": "customFlag", "rowCount": 5 }]
  },
  "securityActions": {
    "legacyTokensDiscarded": true,
    "legacyPasswordsDiscarded": true,
    "legacyTwoFactorRequiresRebindCount": 1,
    "legacyAdditionalScriptRemoved": true,
    "redactedExternalSecrets": ["STORAGE.s3Config", "AI.providers"]
  },
  "warnings": [
    { "code": "MISSING_LOCAL_ATTACHMENT", "entityRef": "attachment:uid_xyz", "detail": "Local file missing in assets archive; metadata preserved with blob_status=missing_blob" }
  ]
}
```
