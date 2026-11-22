# MokkiNote（默栖）独立数据库架构与 DDL 规范 (`DATABASE_SPEC.md`)

> 文档版本：v1.0 Cross-Reviewed（Phase 3 跨角色交叉评审收口版，已与 `ARCHITECTURE.md`、`API_SPEC.md`、`MIGRATION_SPEC.md`、`SECURITY.md`、`TEST_PLAN.md` 及 `frontend-report.md` §7 对齐）  
> 文档负责人：技术架构师（`@architect`）主笔；后端工程师（`@backend`）、测试工程师（`@qa`）评审  
> 设计约束依据：`DECISIONS.md`（DEC-001 ~ DEC-009）、`SECURITY.md`（S1–S17）、`MIGRATION_SPEC.md`

---

## 1. 数据库设计总则（完全独立于 Memos）

1. **禁止沿用 Memos 表结构**：MokkiNote 采用全新设计的规范化领域模型，不使用 Memos 的 `memo`/`memo_organizer`/`user_setting` 大 JSON 混存模式，不保留对 PostgreSQL / MySQL / MongoDB / Redis 的多方言妥协。
2. **唯一数据库引擎**：全系统仅使用 **SQLite 3 + SQLCipher 4（全库页级静态加密）**。
3. **强制数据完整性**：
   - 所有表均有显式 `PRIMARY KEY`（领域实体使用全局唯一 UUIDv7/随机 ID `TEXT`；同步日志与整型序号使用 `INTEGER PRIMARY KEY AUTOINCREMENT`）。
   - **跨层命名契约**：SQLite 表名与列名统一 **`snake_case`**；HTTP API JSON 字段统一 **`camelCase`**，查询参数统一 **`snake_case`**（由 Go Struct Tag 与 OpenAPI 3.1 显式映射）。
   - 所有连接强制开启 `PRAGMA foreign_keys = ON`（彻底消除旧版 `mymemos` `foreign_keys(0)` 导致的孤儿记录隐患）。
   - 所有时间戳统一采用 **UTC Unix 毫秒整数（`INTEGER`，字段后缀 `_ms`）**，避免时区字符串歧义与浮点精度损失。
   - 所有可变核心实体（笔记、评论、思维导图、标签样式、快捷筛选）均配备单调递增整数 `revision` 实现乐观并发控制，并配合 `deleted_at_ms` 软删除墓碑支持多设备增量同步。

---

## 2. SQLCipher 4 与 SQLite 运行时参数冻结

### 2.1 连接初始化固定序列（Fail-Closed）

每次打开主数据库或从连接池初始化连接时，**必须在执行任何业务 SQL 之前**按以下顺序执行 PRAGMA：

```sql
-- 1. 注入由外部 KEK 解封出的 256-bit 原始数据库密钥（64 位十六进制，避免每次建连重复执行高开销 PBKDF2）
PRAGMA key = "x'<64-hex-chars>'";

-- 2. 冻结 SQLCipher 4 加密套件参数（确保全库包括第 1 页文件头均密文落盘，绝不出现 "SQLite format 3\000"）
PRAGMA cipher_compatibility = 4;
PRAGMA cipher_page_size = 4096;
PRAGMA cipher_plaintext_header_size = 0;
PRAGMA cipher_memory_security = ON;

-- 3. 强制立即解密验真（S3 Fail-Closed：错误或缺失密钥在此立即报错并终止服务启动，绝不新建空库或回退明文）
SELECT count(*) FROM sqlite_master;

-- 4. SQLite 运行时安全性与并发参数
PRAGMA foreign_keys = ON;
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;       -- 初始化引导与迁移事务期间可临时提升为 FULL
PRAGMA busy_timeout = 10000;
PRAGMA temp_store = MEMORY;        -- S7：临时表与排序树不落盘明文
PRAGMA mmap_size = 0;              -- 强制页读写经过 SQLCipher Pager，防止内存映射绕过或 OOM
PRAGMA wal_autocheckpoint = 1000;
```

> **若直接使用口令模式（如本地 CLI 工具打开备份或派生测试）**：冻结标准 SQLCipher 4 默认 KDF 参数为 `kdf_iter = 256000`、`cipher_hmac_algorithm = HMAC_SHA512`、`cipher_kdf_algorithm = PBKDF2_HMAC_SHA512`。

### 2.2 双连接池隔离模型

为避免 SQLite 单写锁引发并发 `SQLITE_BUSY`：
- **WritePool（`SetMaxOpenConns(1)`）**：全进程唯一写连接池，所有写事务统一通过 `BEGIN IMMEDIATE` 获取写锁，保证顺序串行提交与 `sync_change_log.seq` 严格单调。
- **ReadPool（`SetMaxOpenConns(4)` 或 `min(CPU核数, 8)`）**：在 DSN/初始化中设 `mode=ro`（仍需执行相同 `PRAGMA key` 与 `cipher_*` 序列），专供高频只读查询与检索，在 WAL 模式下与单写池无锁并发。
- **LegacyImportPool（临时只读明文池）**：由同一 SQLCipher 二进制**不传 `PRAGMA key`**、以只读模式打开**已复制到隔离目录的 `mymemos` 快照副本**，原生读取明文 SQLite 3 数据（S16）。

---

## 3. 密钥分离、备份、恢复密钥与 `rekey` 轮换架构

### 3.1 KEK / DEK 分离设计（S1, S2, S6）

```
[外部受限密钥文件 / 环境变量: KEK_master (32B)]        [离线恢复密钥: RecoveryKey (256-bit)]
                   │                                                    │
         AES-256-GCM 解封                                    Argon2id / HKDF-SHA256 解封
                   ▼                                                    ▼
         [key-manifest.json (库外)] ── 存储两份加密封装的 ──▶ [DEK_db (32B)] + [KEK_attach (32B)]
                                                                │                    │
                                                       PRAGMA key = x'...'    HKDF-SHA256 派生每个附件
                                                                ▼              的分块 AEAD 加密密钥
                                                       [mokkinote.db 整库加密]   [attachments/*.enc]
```

- **库外存储**：`key-manifest.json`（POSIX 强制 `0600` / Windows 严格当前用户 ACL）与主密钥均存放在数据库之外，严禁存入 `mokkinote.db`、`backups/` 或源码仓。
- **双路径解封**：日常启动通过环境变量 `MOKKINOTE_MASTER_KEY` 或主密钥文件解封 `DEK_db`；当主密钥文件丢失或管理员灾难恢复时，通过首次初始化强制引导用户抄录并二次确认的**离线恢复密钥（Recovery Key）**解封 `key-manifest.json` 中的恢复封装副本（`recovery_wrapped_dek`）。
- **无口令/环境变量丢失处理**：主密钥或恢复密钥缺失时，服务执行 **Fail-Closed（`S3`）** 直接退出。

### 3.2 在线加密备份与离线 `PRAGMA rekey` 轮换（S4, S5）

1. **加密备份**：
   - 使用 SQLite `VACUUM INTO '<backup_tmp_path>'`（SQLCipher 下 `VACUUM INTO` 会保留源库相同的加密密钥与页格式生成完整一致快照，**不产出明文**；在阶段 4 M1 启动测试中实测核验备份文件头非 `SQLite format 3\000`）。
   - 配套生成 `backup-manifest.json`（仅记录 `schema_version`、`key_id`、`db_sha256`、`attachment_encryption_enabled`、`created_at_ms`，**不含任何密钥本体**）。
2. **离线密钥轮换（`mokkinote keys rekey-db` CLI）**：
   - 要求服务已停止运行 → 先执行加密备份并校验 `cipher_integrity_check` → 复制主库至临时副本 → 对副本执行 `PRAGMA rekey = "x'<new_dek_hex>'"` → 关闭后用新密钥重新打开验证 `PRAGMA cipher_integrity_check` 与 `PRAGMA integrity_check` → 重新生成新 `RecoveryKey`（或通过 stdin 输入现有 `RecoveryKey` 重新封装 `recovery_wrapped_dek_db`）→ 写入新 `key-manifest.json` 并 `fsync` → 原子替换原数据库文件（若开启了附件静态加密，支持按 `key_version` 惰性/离线轮换附件 DEK）。
   - 轻量的主密钥换包（仅换 `KEK_master` 而不重写全库页）使用 `mokkinote keys rewrap-kek` CLI。

---

## 4. 完整独立 SQLite + SQLCipher 表结构清单（共 29 张表 + 1 FTS5 虚表）

> **说明**：在任务简报列出的 27 张核心表基础上，架构评估**新增 2 张运维/一致性必备表 + 1 张 FTS5 全文检索虚表**并在本文明确标出：
> - **`idempotency_records`**（第 27 项）：承载多设备离线重试与同步请求的 `Idempotency-Key` / `client_mutation_id` 幂等结果缓存，避免网络重传产生重复笔记或误报 `409`。
> - **`attachment_encryption_jobs`**（第 23 项）：持久化管理员切换“附件静态加密开关”时的全局任务进度与断点恢复状态（满足 `SECURITY.md` S8/S9）。
> - **`notes_fts`**（第 12 项，FTS5 虚表）：基于 SQLCipher 内置 FTS5 对笔记正文做本地高性能全文检索（页级同样受 SQLCipher 加密）。

### 4.1 实例引导、迁移与系统配置域（3 张表）

#### 1. `schema_migrations` — 架构版本与迁移校验台账
```sql
CREATE TABLE schema_migrations (
  version         INTEGER PRIMARY KEY,
  name            TEXT    NOT NULL,
  checksum_sha256 TEXT    NOT NULL,
  applied_at_ms   INTEGER NOT NULL
);
```

#### 2. `instance_bootstrap` — 首次管理员防并发抢注单例锁（S12）
```sql
CREATE TABLE instance_bootstrap (
  singleton               INTEGER PRIMARY KEY CHECK (singleton = 1),
  initialized             INTEGER NOT NULL CHECK (initialized IN (0, 1)) DEFAULT 0,
  setup_token_hash        TEXT    NOT NULL DEFAULT '',
  setup_token_expires_ms  INTEGER NOT NULL DEFAULT 0,
  recovery_key_confirmed  INTEGER NOT NULL CHECK (recovery_key_confirmed IN (0, 1)) DEFAULT 0,
  initialized_by_user_id  TEXT    DEFAULT NULL,
  initialized_at_ms       INTEGER DEFAULT NULL
);
```
> **并发防抢注机制**：首次启动写入单行 `singleton = 1, initialized = 0` 与一次性 `setup_token_hash`；初始化接口在 `BEGIN IMMEDIATE` 事务内执行 `UPDATE instance_bootstrap SET initialized = 1, ... WHERE singleton = 1 AND initialized = 0`，受 `changes() == 1` 与单例主键双重保护，20 并发抢注绝对有且仅有 1 次成功。

#### 3. `instance_settings` — 全局系统设置（键值独立、严禁存密钥明文）
```sql
CREATE TABLE instance_settings (
  key           TEXT    PRIMARY KEY,
  value_json    TEXT    NOT NULL,
  updated_by    TEXT    DEFAULT NULL,
  updated_at_ms INTEGER NOT NULL
);
-- 典型 key：
-- 'site_profile'       : {"title","description","locale"}
-- 'timezone'           : {"iana":"Asia/Shanghai","configured":true}
-- 'attachment_policy'  : {"encryption_enabled":false,"active_key_version":1,"upload_limit_bytes":31457280,"chunk_size_bytes":65536}
-- 'note_policy'        : {"max_content_bytes":65536,"default_visibility":"PRIVATE","reactions":["👍","👎","❤️","🎉","😄","😕","😢","😡"]}
-- 'registration'       : {"public_registration_enabled":false}
```

---

### 4.2 用户、认证、会话与 2FA 安全域（6 张表）

#### 4. `users` — 用户主表
```sql
CREATE TABLE users (
  id             TEXT    PRIMARY KEY, -- UUIDv7
  username       TEXT    NOT NULL UNIQUE COLLATE NOCASE,
  role           TEXT    NOT NULL CHECK (role IN ('ADMIN', 'USER')) DEFAULT 'USER',
  status         TEXT    NOT NULL CHECK (status IN ('ACTIVE', 'LOCKED', 'ARCHIVED')) DEFAULT 'ACTIVE',
  display_name   TEXT    NOT NULL DEFAULT '',
  email          TEXT    NOT NULL DEFAULT '',
  bio            TEXT    NOT NULL DEFAULT '',
  avatar_mime    TEXT    NOT NULL DEFAULT '',
  avatar_blob    BLOB    DEFAULT NULL,
  password_hash  TEXT    NOT NULL, -- Argon2id PHC 字符串；被锁定导入账号设为不可登录占位符 '!'
  password_algo  TEXT    NOT NULL CHECK (password_algo IN ('argon2id', 'locked')) DEFAULT 'argon2id',
  token_version  INTEGER NOT NULL DEFAULT 1, -- 改密/重置2FA/全端登出时原子递增，立即失效旧 Access Token
  created_at_ms  INTEGER NOT NULL,
  updated_at_ms  INTEGER NOT NULL
);
```

#### 5. `sessions` — 多端登录会话与 Refresh Token 轮换表（S13）
```sql
CREATE TABLE sessions (
  id                  TEXT    PRIMARY KEY, -- sid
  user_id             TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  refresh_token_hash  TEXT    NOT NULL UNIQUE, -- SHA-256(refresh_token)
  device_name         TEXT    NOT NULL DEFAULT '',
  client_type         TEXT    NOT NULL CHECK (client_type IN ('web', 'pwa', 'windows', 'macos', 'android', 'ios', 'cli')) DEFAULT 'web',
  user_agent          TEXT    NOT NULL DEFAULT '',
  ip_address          TEXT    NOT NULL DEFAULT '',
  created_at_ms       INTEGER NOT NULL,
  last_seen_at_ms     INTEGER NOT NULL,
  expires_at_ms       INTEGER NOT NULL,
  revoked_at_ms       INTEGER DEFAULT NULL
);
CREATE INDEX idx_sessions_user_active ON sessions(user_id, revoked_at_ms, expires_at_ms);
```

#### 6. `personal_access_tokens` — 个人访问令牌（PAT）
```sql
CREATE TABLE personal_access_tokens (
  id            TEXT    PRIMARY KEY,
  user_id       TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name          TEXT    NOT NULL,
  token_prefix  TEXT    NOT NULL, -- 前缀用于 UI 识别，如 "mokki_pat_xxxx"
  token_hash    TEXT    NOT NULL UNIQUE, -- SHA-256(token)
  scopes_json   TEXT    NOT NULL DEFAULT '["*"]',
  last_used_ms  INTEGER DEFAULT NULL,
  expires_at_ms INTEGER DEFAULT NULL,
  revoked_at_ms INTEGER DEFAULT NULL,
  created_at_ms INTEGER NOT NULL
);
CREATE INDEX idx_pat_user ON personal_access_tokens(user_id, revoked_at_ms);
```

#### 7. `user_totp` — TOTP 2FA 凭据与事务级防重放状态（S14）
```sql
CREATE TABLE user_totp (
  user_id                TEXT    PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  enabled                INTEGER NOT NULL CHECK (enabled IN (0, 1)) DEFAULT 0,
  key_version            INTEGER NOT NULL DEFAULT 1,
  secret_nonce           BLOB    NOT NULL, -- AES-256-GCM nonce (12B)
  secret_ciphertext      BLOB    NOT NULL, -- 使用 HKDF(KEK_master, user_id || "totp-v1") 加密（不再耦合 JWT secret）
  last_used_step         INTEGER NOT NULL DEFAULT 0, -- 原子条件更新: WHERE user_id = ? AND enabled = 1 AND last_used_step < ?
  pending_challenge_hash TEXT    DEFAULT NULL,
  enrolled_at_ms         INTEGER DEFAULT NULL,
  updated_at_ms          INTEGER NOT NULL
);
```

#### 8. `user_recovery_codes` — 2FA 一次性恢复码
```sql
CREATE TABLE user_recovery_codes (
  id          TEXT    PRIMARY KEY,
  user_id     TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code_hash   TEXT    NOT NULL, -- SHA-256 hex 或 Argon2id/HMAC 哈希
  used_at_ms  INTEGER DEFAULT NULL,
  created_at_ms INTEGER NOT NULL,
  UNIQUE (user_id, code_hash)
);
CREATE INDEX idx_recovery_codes_user_unused ON user_recovery_codes(user_id, used_at_ms);
```

#### 9. `auth_rate_limits` — 持久化防爆破限流表（重启不重置，S14）
```sql
CREATE TABLE auth_rate_limits (
  scope_key        TEXT    PRIMARY KEY, -- e.g. "login:ip:1.2.3.4" | "2fa:user:<id>" | "2fa:ip:1.2.3.4"
  failed_count     INTEGER NOT NULL DEFAULT 0,
  window_start_ms  INTEGER NOT NULL,
  locked_until_ms  INTEGER NOT NULL DEFAULT 0,
  updated_at_ms    INTEGER NOT NULL
);
CREATE INDEX idx_auth_rate_limits_lock ON auth_rate_limits(locked_until_ms);
```

#### 10. `user_preferences` — 用户个性化设置（外观/材质/色板/语言/默认可见性）
```sql
CREATE TABLE user_preferences (
  user_id           TEXT    PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  locale            TEXT    NOT NULL DEFAULT 'zh-Hans',
  appearance        TEXT    NOT NULL CHECK (appearance IN ('system', 'light', 'dark')) DEFAULT 'system',
  material          TEXT    NOT NULL CHECK (material IN ('glass', 'solid')) DEFAULT 'glass',
  palette           TEXT    NOT NULL CHECK (palette IN ('mokki', 'ocean', 'forest', 'sakura', 'sunset', 'lavender', 'midnight')) DEFAULT 'mokki',
  default_visibility TEXT   NOT NULL CHECK (default_visibility IN ('PRIVATE', 'PROTECTED', 'PUBLIC')) DEFAULT 'PRIVATE',
  week_start_day    INTEGER NOT NULL CHECK (week_start_day BETWEEN 0 AND 6) DEFAULT 1, -- 0=Sun..6=Sat
  editor_mode       TEXT    NOT NULL CHECK (editor_mode IN ('split', 'source', 'preview')) DEFAULT 'split',
  extra_json        TEXT    NOT NULL DEFAULT '{}',
  revision          INTEGER NOT NULL DEFAULT 1,
  updated_at_ms     INTEGER NOT NULL
);
```

---

### 4.3 笔记、评论、双链、标签、反应与分享域（9 张表 + 1 FTS5 虚表）

#### 11. `notes` — 核心笔记表（评论已独立拆表，不再混存）
```sql
CREATE TABLE notes (
  id                  TEXT    PRIMARY KEY, -- UUIDv7
  legacy_uid          TEXT    DEFAULT NULL, -- 仅记录从 old/mymemos 迁移保留的原 memo.uid
  owner_id            TEXT    NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  content_md          TEXT    NOT NULL DEFAULT '',
  title               TEXT    NOT NULL DEFAULT '', -- 服务端由首行 H1 自动提取，供检索/预览
  visibility          TEXT    NOT NULL CHECK (visibility IN ('PRIVATE', 'PROTECTED', 'PUBLIC')) DEFAULT 'PRIVATE',
  pinned              INTEGER NOT NULL CHECK (pinned IN (0, 1)) DEFAULT 0,
  archived            INTEGER NOT NULL CHECK (archived IN (0, 1)) DEFAULT 0,
  has_tasks           INTEGER NOT NULL CHECK (has_tasks IN (0, 1)) DEFAULT 0,
  has_incomplete_tasks INTEGER NOT NULL CHECK (has_incomplete_tasks IN (0, 1)) DEFAULT 0,
  has_code            INTEGER NOT NULL CHECK (has_code IN (0, 1)) DEFAULT 0,
  has_links           INTEGER NOT NULL CHECK (has_links IN (0, 1)) DEFAULT 0,
  location_json       TEXT    DEFAULT NULL, -- {"placeholder":"","latitude":0,"longitude":0}；迁移无损保留
  revision            INTEGER NOT NULL DEFAULT 1, -- 乐观锁版本号
  display_time_ms     INTEGER NOT NULL, -- 日历热力图与时间线排序基准（支持按日补记与迁移保留 created_ts）
  created_at_ms       INTEGER NOT NULL,
  updated_at_ms       INTEGER NOT NULL,
  deleted_at_ms       INTEGER DEFAULT NULL -- 非空即软删除墓碑
);
CREATE INDEX idx_notes_feed ON notes(owner_id, deleted_at_ms, archived, pinned DESC, display_time_ms DESC, id DESC);
CREATE INDEX idx_notes_updated ON notes(owner_id, deleted_at_ms, updated_at_ms DESC);
CREATE INDEX idx_notes_visibility ON notes(visibility, deleted_at_ms, archived, display_time_ms DESC);
CREATE INDEX idx_notes_legacy_uid ON notes(owner_id, legacy_uid) WHERE legacy_uid IS NOT NULL;
```

#### 12. `notes_fts` — 全文检索虚表（由应用写事务/触发器同步维护）
```sql
CREATE VIRTUAL TABLE notes_fts USING fts5(
  note_id UNINDEXED,
  title,
  content_md,
  tokenize = 'unicode61'
);
```

#### 13. `note_comments` — 独立笔记评论表（彻底解决旧库评论混入笔记流问题）
```sql
CREATE TABLE note_comments (
  id             TEXT    PRIMARY KEY,
  note_id        TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  author_id      TEXT    NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  parent_comment_id TEXT DEFAULT NULL REFERENCES note_comments(id) ON DELETE SET NULL,
  content_md     TEXT    NOT NULL,
  revision       INTEGER NOT NULL DEFAULT 1,
  created_at_ms  INTEGER NOT NULL,
  updated_at_ms  INTEGER NOT NULL,
  deleted_at_ms  INTEGER DEFAULT NULL
);
CREATE INDEX idx_note_comments_note ON note_comments(note_id, deleted_at_ms, created_at_ms ASC);
```

#### 14. `note_links` — 笔记间双链引用关系
```sql
CREATE TABLE note_links (
  source_note_id TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  target_note_id TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  link_type      TEXT    NOT NULL CHECK (link_type IN ('REFERENCE', 'EMBED')) DEFAULT 'REFERENCE',
  created_at_ms  INTEGER NOT NULL,
  PRIMARY KEY (source_note_id, target_note_id, link_type),
  CHECK (source_note_id <> target_note_id)
);
CREATE INDEX idx_note_links_target ON note_links(target_note_id);
```

#### 15. `tags` 与 16. `note_tags` — 规范化多级标签表
```sql
CREATE TABLE tags (
  id            TEXT    PRIMARY KEY,
  owner_id      TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name          TEXT    NOT NULL, -- 如 "project/mokkinote/v1"
  created_at_ms INTEGER NOT NULL,
  UNIQUE (owner_id, name)
);
CREATE INDEX idx_tags_owner_name ON tags(owner_id, name);

CREATE TABLE note_tags (
  note_id TEXT NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  tag_id  TEXT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
  PRIMARY KEY (note_id, tag_id)
);
CREATE INDEX idx_note_tags_tag ON note_tags(tag_id);
```

#### 17. `tag_styles` — 标签配色与防窥模糊规则（兼容 `InstanceTagsSetting` 正则/前缀匹配）
```sql
CREATE TABLE tag_styles (
  id            TEXT    PRIMARY KEY,
  owner_id      TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  pattern       TEXT    NOT NULL, -- 精确标签或正则模式，如 "journal/.*"
  is_regex      INTEGER NOT NULL CHECK (is_regex IN (0, 1)) DEFAULT 0,
  bg_color      TEXT    NOT NULL DEFAULT '', -- Hex 或 OKLCH 字符串
  blur_content  INTEGER NOT NULL CHECK (blur_content IN (0, 1)) DEFAULT 0,
  revision      INTEGER NOT NULL DEFAULT 1,
  created_at_ms INTEGER NOT NULL,
  updated_at_ms INTEGER NOT NULL,
  deleted_at_ms INTEGER DEFAULT NULL,
  UNIQUE (owner_id, pattern)
);
```

#### 18. `note_reactions` — 笔记/评论表情反应
```sql
CREATE TABLE note_reactions (
  id            TEXT    PRIMARY KEY,
  target_type   TEXT    NOT NULL CHECK (target_type IN ('NOTE', 'COMMENT')) DEFAULT 'NOTE',
  target_id     TEXT    NOT NULL,
  user_id       TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  emoji         TEXT    NOT NULL,
  created_at_ms INTEGER NOT NULL,
  deleted_at_ms INTEGER DEFAULT NULL,
  UNIQUE (target_type, target_id, user_id, emoji)
);
CREATE INDEX idx_note_reactions_target ON note_reactions(target_type, target_id, deleted_at_ms);
```

#### 19. `note_shares` — 分享链接授权表
```sql
CREATE TABLE note_shares (
  id            TEXT    PRIMARY KEY,
  token         TEXT    NOT NULL UNIQUE, -- URL 中使用的不透明 Bearer Token（迁移旧 share 时沿用或重生成）
  note_id       TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  creator_id    TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  enabled       INTEGER NOT NULL CHECK (enabled IN (0, 1)) DEFAULT 1, -- DEC-009 Q7：旧库分享默认 disabled=0 导入
  expires_at_ms INTEGER DEFAULT NULL,
  created_at_ms INTEGER NOT NULL,
  updated_at_ms INTEGER NOT NULL,
  revoked_at_ms INTEGER DEFAULT NULL
);
CREATE INDEX idx_note_shares_note ON note_shares(note_id, enabled, revoked_at_ms);
```

#### 20. `saved_filters` — 快捷筛选视图（替代原 `user_setting.SHORTCUTS`）
```sql
CREATE TABLE saved_filters (
  id            TEXT    PRIMARY KEY,
  owner_id      TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title         TEXT    NOT NULL,
  filter_expr   TEXT    NOT NULL, -- 结构化筛选 JSON 或安全查询表达式
  sort_order    INTEGER NOT NULL DEFAULT 0,
  revision      INTEGER NOT NULL DEFAULT 1,
  created_at_ms INTEGER NOT NULL,
  updated_at_ms INTEGER NOT NULL,
  deleted_at_ms INTEGER DEFAULT NULL
);
CREATE INDEX idx_saved_filters_owner ON saved_filters(owner_id, deleted_at_ms, sort_order);
```

---

### 4.4 附件管理与可选静态加密域（3 张表）

#### 21. `attachments` — 附件元数据与单文件加解密状态机（S8, S9, S10）
```sql
CREATE TABLE attachments (
  id               TEXT    PRIMARY KEY, -- UUIDv7 (也用作 AAD 中的 attachment_uid)
  legacy_uid       TEXT    DEFAULT NULL, -- 仅记录从 old/mymemos 迁移保留的原 attachment.uid
  owner_id         TEXT    NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  filename         TEXT    NOT NULL, -- 原始展示文件名（磁盘落盘统一使用 UUID 路径，防路径穿越）
  mime_type        TEXT    NOT NULL,
  plain_size_bytes INTEGER NOT NULL CHECK (plain_size_bytes >= 0),
  plain_sha256     TEXT    NOT NULL, -- 明文内容校验和（加解密切换与迁移验真铁证）
  storage_backend  TEXT    NOT NULL CHECK (storage_backend IN ('LOCAL', 'S3', 'EXTERNAL')) DEFAULT 'LOCAL',
  storage_path     TEXT    NOT NULL DEFAULT '', -- LOCAL 相对受管附件目录路径；EXTERNAL/S3 存外部/对象引用
  blob_status      TEXT    NOT NULL CHECK (blob_status IN ('ready', 'missing_blob', 'external')) DEFAULT 'ready', -- 显式标识本地二进制就绪/缺失/外链状态
  encryption_state TEXT    NOT NULL CHECK (encryption_state IN ('plain', 'encrypting', 'encrypted', 'decrypting')) DEFAULT 'plain',
  key_version      INTEGER NOT NULL DEFAULT 0, -- 0 表示明文；>=1 表示对应 KEK_attach 派生版本
  nonce_prefix     BLOB    DEFAULT NULL,       -- 8 bytes 随机前缀（与 uint32 chunk_index 组成 12B GCM nonce）
  chunk_size_bytes INTEGER NOT NULL DEFAULT 65536, -- 64 KiB 分块 AEAD
  enc_size_bytes   INTEGER DEFAULT NULL,
  motion_meta_json TEXT    DEFAULT NULL,       -- Live Photo / Motion Photo 元数据
  external_meta_json TEXT  DEFAULT NULL,       -- 兼容迁移 S3 等外部元信息（脱敏）
  revision         INTEGER NOT NULL DEFAULT 1,
  created_at_ms    INTEGER NOT NULL,
  updated_at_ms    INTEGER NOT NULL,
  deleted_at_ms    INTEGER DEFAULT NULL
);
CREATE INDEX idx_attachments_owner ON attachments(owner_id, deleted_at_ms, created_at_ms DESC);
CREATE INDEX idx_attachments_enc_state ON attachments(encryption_state) WHERE encryption_state IN ('encrypting', 'decrypting');
CREATE INDEX idx_attachments_blob_status ON attachments(owner_id, blob_status, deleted_at_ms);
CREATE INDEX idx_attachments_legacy_uid ON attachments(owner_id, legacy_uid) WHERE legacy_uid IS NOT NULL;
```

#### 22. `note_attachments` — 笔记与附件的多对多关联（兼容孤儿附件不丢失）
```sql
CREATE TABLE note_attachments (
  note_id       TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  attachment_id TEXT    NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
  sort_order    INTEGER NOT NULL DEFAULT 0,
  created_at_ms INTEGER NOT NULL,
  PRIMARY KEY (note_id, attachment_id)
);
CREATE INDEX idx_note_attachments_att ON note_attachments(attachment_id);
```
> **注**：评论若带附件，也可在 `note_comment_attachments` 或明确边界；在 `DEC-009` 规范下，旧库评论附件既可归入对应笔记或记录至 `legacy_import_extensions`。

#### 23. `attachment_encryption_jobs`（架构评估新增）— 附件静态加密开关迁移作业表
```sql
CREATE TABLE attachment_encryption_jobs (
  id              TEXT    PRIMARY KEY,
  target_state    TEXT    NOT NULL CHECK (target_state IN ('encrypted', 'plain')),
  target_key_ver  INTEGER NOT NULL,
  status          TEXT    NOT NULL CHECK (status IN ('running', 'paused', 'completed', 'failed')) DEFAULT 'running',
  total_files     INTEGER NOT NULL DEFAULT 0,
  processed_files INTEGER NOT NULL DEFAULT 0,
  failed_files    INTEGER NOT NULL DEFAULT 0,
  last_error      TEXT    NOT NULL DEFAULT '',
  started_by      TEXT    NOT NULL REFERENCES users(id),
  started_at_ms   INTEGER NOT NULL,
  updated_at_ms   INTEGER NOT NULL,
  finished_at_ms  INTEGER DEFAULT NULL
);
```
> **作业全局互斥约束（M5）**：`attachment_encryption_jobs(status='running')` 与 `import_jobs(status='running')` 在应用层/写事务层**全局严格互斥**，禁止并发执行；任意时刻若检测到另一类作业正处于 `'running'`，新发起请求必须立即在 `BEGIN IMMEDIATE` 内拒绝并返回 `409 OPERATION_IN_PROGRESS`。

---

### 4.5 传统层级思维导图域（2 张表）

#### 24. `mindmaps` — 独立文档型传统层级思维导图（DEC-009 Q3）
```sql
CREATE TABLE mindmaps (
  id             TEXT    PRIMARY KEY,
  owner_id       TEXT    NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  title          TEXT    NOT NULL DEFAULT '未命名思维导图',
  schema_version INTEGER NOT NULL DEFAULT 1,
  layout_mode    TEXT    NOT NULL CHECK (layout_mode IN ('mindmap_balanced', 'logic_right', 'logic_left', 'org_down')) DEFAULT 'mindmap_balanced',
  tree_json      TEXT    NOT NULL CHECK (length(CAST(tree_json AS BLOB)) <= 2097152), -- 权威层级树 JSON（<=2 MiB，含 root、稳定 UUID node_id、text、note、collapsed、style、linkedNoteIds、children[]；服务层另校验 depth<=32 与无环路）
  node_count     INTEGER NOT NULL CHECK (node_count BETWEEN 1 AND 2000) DEFAULT 1,
  search_text    TEXT    NOT NULL DEFAULT '', -- 服务端提取节点纯文本拼接，便于快速搜索
  archived       INTEGER NOT NULL CHECK (archived IN (0, 1)) DEFAULT 0,
  pinned         INTEGER NOT NULL CHECK (pinned IN (0, 1)) DEFAULT 0,
  revision       INTEGER NOT NULL DEFAULT 1, -- 乐观并发锁版本
  created_at_ms  INTEGER NOT NULL,
  updated_at_ms  INTEGER NOT NULL,
  deleted_at_ms  INTEGER DEFAULT NULL
);
CREATE INDEX idx_mindmaps_owner ON mindmaps(owner_id, deleted_at_ms, archived, pinned DESC, updated_at_ms DESC);
```

#### 25. `mindmap_note_links` — 思维导图节点与笔记双向关联索引
```sql
CREATE TABLE mindmap_note_links (
  mindmap_id    TEXT    NOT NULL REFERENCES mindmaps(id) ON DELETE CASCADE,
  node_id       TEXT    NOT NULL, -- 对应 tree_json 内稳定节点 UUID
  note_id       TEXT    NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  created_at_ms INTEGER NOT NULL,
  PRIMARY KEY (mindmap_id, node_id, note_id)
);
CREATE INDEX idx_mindmap_note_links_note ON mindmap_note_links(note_id);
```
> **双向关联保障**：当某个被引用的 `note_id` 发生软删除或永久删除时，前端和后端通过 `mindmap_note_links`（或结合 `notes.deleted_at_ms`）可即时展示“关联笔记已删除/归档”降级态，而不会损坏导图 `tree_json` 本体。

---

### 4.6 多设备服务端优先同步与幂等域（2 张表）

#### 26. `sync_change_log` — 单调递增全局同步变更日志
```sql
CREATE TABLE sync_change_log (
  seq           INTEGER PRIMARY KEY AUTOINCREMENT,
  owner_id      TEXT    NOT NULL, -- 用户维度过滤增量拉取
  entity_type   TEXT    NOT NULL CHECK (entity_type IN ('note', 'note_comment', 'mindmap', 'attachment', 'tag', 'tag_style', 'saved_filter', 'note_share', 'user_preference')),
  entity_id     TEXT    NOT NULL,
  op            TEXT    NOT NULL CHECK (op IN ('UPSERT', 'DELETE')),
  revision      INTEGER NOT NULL DEFAULT 1,
  occurred_at_ms INTEGER NOT NULL
);
CREATE INDEX idx_sync_change_log_owner_seq ON sync_change_log(owner_id, seq ASC);
CREATE INDEX idx_sync_change_log_entity ON sync_change_log(entity_type, entity_id, seq DESC);
```
> **设计要点**：任何领域实体（`notes` / `mindmaps` / `attachments` 等）在写事务提交前，必须在**同一 SQLite 事务**内追加一行 `sync_change_log`，确保 `seq` 与业务状态绝对原子一致，无幻读或漏推。

#### 27. `idempotency_records`（架构评估新增）— 离线写幂等与 `client_mutation_id` 去重表
```sql
CREATE TABLE idempotency_records (
  owner_id        TEXT    NOT NULL,
  idempotency_key TEXT    NOT NULL,
  method_path     TEXT    NOT NULL,
  request_hash    TEXT    NOT NULL, -- SHA-256(canonical_body)
  status_code     INTEGER NOT NULL,
  response_json   TEXT    NOT NULL,
  created_at_ms   INTEGER NOT NULL,
  expires_at_ms   INTEGER NOT NULL,
  PRIMARY KEY (owner_id, idempotency_key, method_path)
);
CREATE INDEX idx_idempotency_expires ON idempotency_records(expires_at_ms);
```

---

### 4.7 `mymemos` / `chouchou` 兼容迁移与无损归档域（3 张表）

#### 28. `import_jobs` — 迁移任务状态机与脱敏对账报告存档
```sql
CREATE TABLE import_jobs (
  id                   TEXT    PRIMARY KEY,
  source_kind          TEXT    NOT NULL CHECK (source_kind IN ('mymemos', 'chouchou')),
  source_schema_ver    TEXT    NOT NULL DEFAULT '',
  source_db_sha256     TEXT    NOT NULL DEFAULT '',
  source_hashes_json   TEXT    NOT NULL DEFAULT '{}', -- 记录源三件套 (.db / -wal / -shm) 迁移前后 SHA-256 核验值
  source_wal_present   INTEGER NOT NULL CHECK (source_wal_present IN (0, 1)) DEFAULT 0,
  source_fingerprint   TEXT    NOT NULL DEFAULT '', -- 源自源库标识，用于跨任务幂等去重
  status               TEXT    NOT NULL CHECK (status IN ('created', 'uploading', 'snapshotted', 'preflight_ok', 'preflight_failed', 'running', 'completed', 'failed', 'rolled_back', 'cancelled')) DEFAULT 'created',
  account_policy_json  TEXT    NOT NULL DEFAULT '{}',
  share_policy         TEXT    NOT NULL CHECK (share_policy IN ('disable_all', 'preserve_active')) DEFAULT 'disable_all',
  dry_run_summary_json TEXT    NOT NULL DEFAULT '{}',
  report_json          TEXT    NOT NULL DEFAULT '{}', -- 脱敏后的结构化完整性对账报告
  error_message        TEXT    NOT NULL DEFAULT '',
  initiated_by         TEXT    NOT NULL REFERENCES users(id),
  created_at_ms        INTEGER NOT NULL,
  updated_at_ms        INTEGER NOT NULL,
  finished_at_ms       INTEGER DEFAULT NULL
);
```
> **互斥提示**：同 `attachment_encryption_jobs`，`import_jobs(status='running')` 执行期间全局互斥锁定附件加密切换作业。

#### 29. `import_entity_map` — 幂等防重与旧 ID/UID 映射表
```sql
CREATE TABLE import_entity_map (
  source_fingerprint TEXT    NOT NULL,
  source_table       TEXT    NOT NULL,
  source_key         TEXT    NOT NULL, -- 如 memo.id / memo.uid / attachment.uid
  target_table       TEXT    NOT NULL,
  target_id          TEXT    NOT NULL,
  import_job_id      TEXT    NOT NULL REFERENCES import_jobs(id) ON DELETE CASCADE,
  created_at_ms      INTEGER NOT NULL,
  PRIMARY KEY (source_fingerprint, source_table, source_key)
);
CREATE INDEX idx_import_entity_map_target ON import_entity_map(target_table, target_id);
```

#### 30. `legacy_import_extensions` — 未知表/列/JSON 差集与未启用扩展域无损归档表
```sql
CREATE TABLE legacy_import_extensions (
  id                 TEXT    PRIMARY KEY,
  import_job_id      TEXT    NOT NULL REFERENCES import_jobs(id) ON DELETE CASCADE,
  source_kind        TEXT    NOT NULL,
  source_table       TEXT    NOT NULL,
  source_key         TEXT    NOT NULL,
  target_entity_type TEXT    DEFAULT NULL, -- 若归属某个目标实体（如 'note', 'user', 'instance'）
  target_entity_id   TEXT    DEFAULT NULL,
  extension_kind     TEXT    NOT NULL CHECK (extension_kind IN ('unknown_table', 'unknown_column', 'unknown_json_keys', 'deferred_feature', 'quarantined_orphan')),
  raw_payload_json   TEXT    NOT NULL, -- **仅存脱敏后非密钥字段，旧 secretKey/apiKey/PAT/passwordHash 一律脱敏或剥离**
  created_at_ms      INTEGER NOT NULL
);
CREATE INDEX idx_legacy_ext_target ON legacy_import_extensions(target_entity_type, target_entity_id);
CREATE INDEX idx_legacy_ext_job ON legacy_import_extensions(import_job_id, extension_kind);
```

---

## 5. 数据库版本升级与平滑迁移协议

1. **启动升级流程**：
   - 使用密钥打开 SQLCipher 库并完成 `SELECT count(*) FROM sqlite_master;` 验证；
   - 查询 `schema_migrations` 已应用的最高版本号；若低于当前二进制内嵌迁移脚本最高版本：
     1. 自动执行加密热备份至 `<data_dir>/backups/pre_upgrade_v<old>_<ts>.db.enc`；
     2. 在 `BEGIN IMMEDIATE` 事务中按序执行增量 SQL（校验文件 SHA-256，防止历史脚本被篡改）；
     3. 若某次升级涉及大量数据重整失败，事务完整回滚并保留加密备份文件，服务拒绝降级启动（防止旧二进制误读新库）。
2. **数据清理与压缩**：
   - `sync_change_log` 与软删除墓碑（`deleted_at_ms`）默认至少保留 **90 天**（支持管理员配置）。超出窗口的终端设备在拉取 `since_seq < min_retained_seq` 时，服务端返回 `410 SYNC_CURSOR_EXPIRED` 指示客户端执行一次全量基线拉取重置游标。
   - `idempotency_records` 定期清理过期记录（默认保留 7 天）。
