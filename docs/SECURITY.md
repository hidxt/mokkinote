# MokkiNote（默栖）安全架构与可测试技术规范 (`SECURITY.md`)

> 文档版本：v1.0 Cross-Reviewed（Phase 3 跨角色交叉评审定稿，等待用户审批后冻结为 v1.0）  
> 文档负责人：后端工程师（Backend Engineer），已与技术架构师、前端工程师、测试工程师完成交叉对齐  
> 适用范围：全面落地 S1–S17 强制安全红线，并与 `ARCHITECTURE.md`、`DATABASE_SPEC.md`、`API_SPEC.md`、`MIGRATION_SPEC.md` 及 `TEST_PLAN.md`（`TC-SEC-S01` ~ `TC-SEC-S17`、`TC-SEC-01` ~ `TC-SEC-12`、`TC-MIG-07` ~ `TC-MIG-12`）实现 1:1 可追踪映射。

---

## 1. 安全红线总览与 1:1 追踪矩阵（S1–S17）

> 标注 **★** 者为一票否决项（Blocker）：存在任何未通过项禁止进入发布或下一阶段。

| 条款 | 红线标题 | 架构/实现落地点 | 对应测试 ID |
| :--- | :--- | :--- | :--- |
| **★ S1** | 密钥与数据物理分离 | `DATABASE_SPEC.md` §3.1；本文 §2.2（环境变量/独立 `0600` 密钥文件，零入库/零入仓/零日志） | `SEC-08` |
| **★ S2** | SQLCipher 4 加密套件与 KEK/DEK 信封 | `DATABASE_SPEC.md` §2.1 & §3.1；本文 §2.1–§2.2 | `SEC-08` |
| **★ S3** | 失败关闭（Fail-Closed） | `DATABASE_SPEC.md` §2.1；本文 §2.3（错/缺密钥立即退出，绝不建空库或退回明文） | `SEC-08` |
| **S4** | 受控离线密钥轮换（`PRAGMA rekey`） | `DATABASE_SPEC.md` §3.2；本文 §2.4（停写 → 备份校验 → 副本 rekey → 验真 → 原子替换） | `SEC-08` |
| **S5** | 仅产出加密备份 | `DATABASE_SPEC.md` §3.2；本文 §2.4（`VACUUM INTO` 密文快照 + 无密钥 `backup-manifest.json`） | `SEC-08` |
| **★ S6** | 丢失风险告知与离线恢复密钥 | `DATABASE_SPEC.md` §3.1；`API_SPEC.md` `/bootstrap/init`；本文 §2.5（256-bit 恢复密钥强制确认） | `SEC-08` |
| **S7** | 内存临时表与加密 WAL 防泄密 | `DATABASE_SPEC.md` §2.1（`temp_store=MEMORY`、`cipher_memory_security=ON`、`mmap_size=0`） | `SEC-08` |
| **★ S8** | 附件静态加密默认关闭 + 细粒度状态机 | `DECISIONS.md` DEC-008/DEC-009 Q6；`DATABASE_SPEC.md` `attachments` & `attachment_encryption_jobs`；本文 §3.1 | `SEC-09` |
| **★ S9** | 附件加密切换单文件原子替换与崩溃自愈 | `ARCHITECTURE.md` §4.2；本文 §3.3（`plain_sha256` 核对 → `.tmp` + `fsync` → 试解密校验 → DB 事务 → `rename`） | `SEC-09` |
| **S10** | 64 KiB 分块 AEAD 格式与 `206 Range` 防篡改 | `ARCHITECTURE.md` §4.2；本文 §3.2（32B `MOKKIENC` 头 + 每块严格 AAD，防截断/重排/跨附件互换） | `SEC-09` |
| **S11** | 加密态衍生缓存禁明文落盘 & SW 隔离 | `ARCHITECTURE.md` §4.2；`API_SPEC.md` §2.4；本文 §3.4 | `SEC-07`, `SEC-09` |
| **★ S12** | 首次管理员初始化防并发抢注 + Setup Token | `DATABASE_SPEC.md` `instance_bootstrap`；`API_SPEC.md` §2.1；本文 §4.1 | `SEC-10` |
| **S13** | Argon2id 密码哈希、会话安全与改密全撤销 | `DATABASE_SPEC.md` `users`/`sessions`；`API_SPEC.md` §1.3 & §2.1；本文 §4.2 | `SEC-03`, `SEC-07` |
| **S14** | TOTP 2FA 事务级防重放 + 持久化限流 + 挑战令牌 | `DATABASE_SPEC.md` `user_totp`/`auth_rate_limits`；本文 §4.3 | `SEC-06` |
| **★ S15** | 单管理员锁死本地离线 CLI 兜底 | 本文 §4.4（`mokkinote admin reset-2fa`，仅限服务器本地权 + 密钥 + 审计日志） | `SEC-06` |
| **★ S16** | 永不原地打开旧库（三件套先复制后只读） | `MIGRATION_SPEC.md` §2；本文 §5.1（迁移前后源文件 SHA-256 100% 一致） | `MIG-07-01`, `MIG-07-02` |
| **★ S17** | Git 零敏感数据泄漏与 CI 密钥扫描 | `DECISIONS.md` DEC-006；`.gitignore`；本文 §5.2 | `MIG-12-01` |

---

## 2. SQLite + SQLCipher 4 静态加密与密钥生命周期规范（S1–S7）

### 2.1 SQLCipher 4 冻结加密参数（对齐 `DATABASE_SPEC.md` §2.1）
- **驱动基线**：标准 SQLCipher 4 原生 CGO 绑定（`CGO_ENABLED=1`），确保文件第 1 页至尾页及 WAL 帧全量页级加密，文件头前 16 字节为高熵随机盐，**严禁出现明文 `"SQLite format 3\x00"`**。
- **固定连接初始化序列**（写池 `WritePool` 与只读池 `ReadPool` 均须在执行任何业务 SQL 前执行）：
  ```sql
  PRAGMA key = "x'<64-hex-dek-db>'";
  PRAGMA cipher_compatibility = 4;
  PRAGMA cipher_page_size = 4096;
  PRAGMA cipher_plaintext_header_size = 0;
  PRAGMA cipher_memory_security = ON;
  SELECT count(*) FROM sqlite_master; -- 立即触发解密与 HMAC 校验
  PRAGMA foreign_keys = ON;
  PRAGMA journal_mode = WAL;
  PRAGMA busy_timeout = 10000;
  PRAGMA temp_store = MEMORY;
  PRAGMA mmap_size = 0;
  ```
- 若 CLI 工具使用口令模式（如应急解密校验），冻结标准 SQLCipher 4 KDF 参数：`kdf_iter = 256000`、`cipher_kdf_algorithm = PBKDF2_HMAC_SHA512`、`cipher_hmac_algorithm = HMAC_SHA512`。

### 2.2 KEK / DEK 分离与 `key-manifest.json` 规范（S1, S2）
1. **外部主密钥（`KEK_master`）注入方式**（二选一，按优先级）：
   - 独立受限密钥文件（环境变量 `MOKKINOTE_MASTER_KEY_FILE` 指定，含 32 字节 Base64/Hex 密钥）；启动前服务端强制校验文件权限：Linux/macOS 拒绝 group/other 可读（`(mode & 0077) != 0` 时拒绝启动）；Windows 校验文件归属当前运行账户且非全员可读。
   - 环境变量 `MOKKINOTE_MASTER_KEY`（32 字节 64 位 Hex 或 Base64，仅驻留进程内存，启动读取后严禁写入日志、配置文件或子进程环境）。
2. **库外信封文件 `key-manifest.json`**（置于与 `mokkinote.db` 分离的配置目录，权限 `0600`）：
   - 存储由 `KEK_master` 以 AES-256-GCM 封装的 `wrapped_dek_db`（SQLCipher 数据库原始 32B 密钥）与 `wrapped_kek_attach`（附件分块加密根密钥 32B），AAD 绑定 `"mokkinote:key-manifest:v1|" || key_id || "|" || purpose`。
   - 同时存储由离线恢复密钥（`RecoveryKey`）经 HKDF-SHA256 派生密钥封装的第二份副本 `recovery_wrapped_dek_db` 与 `recovery_wrapped_kek_attach`。
3. **零泄漏要求**：`mokkinote.db` 内部表、前端构建产物、HTTP 响应、错误堆栈、slog 日志与 Git 仓库均**绝对不得**出现 `KEK_master`、`DEK_db`、`KEK_attach` 或 `RecoveryKey`。

### 2.3 失败关闭（Fail-Closed，S3）
- 启动探测流程：
  1. 若 `mokkinote.db` 已存在且文件长度 `> 0`，而未配置主密钥、或 `key-manifest.json` 损坏/验签失败、或 `SELECT count(*) FROM sqlite_master;` 返回非零错误（如 `SQLITE_NOTADB`）：**立即记录脱敏错误码并以非零退出码终止进程**。
  2. 严禁自动备份重命名后新建空库、严禁降级以明文 SQLite 打开、严禁重写任何字节到原数据库文件。

### 2.4 加密备份与离线密钥轮换（S4, S5）
1. **加密备份**：
   - 使用 SQLCipher 连接执行 `VACUUM INTO '<backup_dir>/mokkinote_<ts>.db.tmp'` 生成一致性密文快照 → 校验快照前 16 字节非 `"SQLite format 3\x00"` → 校验 `PRAGMA cipher_integrity_check` 与 `PRAGMA integrity_check` → `fsync` 后原子重命名为 `.db` 并生成不含任何密钥材料的 `backup-manifest.json`。
   - 严禁提供“一键导出明文 SQL dump”默认接口。
2. **离线密钥轮换 CLI（B1 & M3 闭合）**：
   - **主密钥换包（轻量，无需重写全库页）**：`mokkinote keys rewrap-kek --manifest ... --old-key-file ... --new-key-file ...`（重新以新 `KEK_master` 封装 `DEK_db` / `KEK_attach` 并原子替换 `key-manifest.json`）。
   - **数据库 DEK 全页重加密**：`mokkinote keys rekey-db --db ... --manifest ... [--preserve-recovery-key]`（强制要求服务停机 → 先做加密备份 → 复制至工作副本 → 在副本执行 `PRAGMA rekey = "x'<new_dek_hex>'"` → 新密钥复验 `cipher_integrity_check` 与 `integrity_check` → 原子替换主库与 `key-manifest.json`）。
   - **轮换后恢复密钥一致性（S4 ↔ S6 强绑定，闭合 B1）**：由于服务端绝不留存旧 `RecoveryKey` 明文，执行 `mokkinote keys rekey-db` 时二选一强制闭环：
     - **默认模式**：重新生成全新的 256-bit `RecoveryKey`，封装新 `DEK_db` 写入新 `key-manifest.json`，并同步将 `instance_bootstrap.recovery_key_confirmed` 重置为 `0`（触发管理员下次登录在 HTTPS/回环下强制再次抄录确认）；
     - **保留模式（`--preserve-recovery-key`）**：强制从 `stdin` 读取并验真现有 `RecoveryKey`，使用其重新封装新 `DEK_db` 后落盘；若校验失败立即中止轮换。
   - **历史备份版本边界（M3 诚实声明）**：执行 `rekey-db` 之前的历史加密备份仍由旧版本 `DEK_db` 加密，无法通过新版本 `DEK_db` 解开；管理员归档历史备份时必须保留当时对应版本的 `key-manifest.json` 与对应主密钥/恢复密钥（或轮换后立即生成新版加密基线备份）。

### 2.5 离线恢复密钥机制（S6 & M4）
- 首次初始化系统（或 `rekey-db` 生成新恢复密钥）时产出 256-bit 随机 `RecoveryKey`（展示为分组 Base32 字符，如 `MKN1-XXXX-XXXX-...`），服务端仅持久化其 SHA-256 指纹用于核对，绝不保存明文。
- **传输安全门禁（M4）**：`RecoveryKey` 明文响应**仅允许在 HTTPS 连接（或确认来自 `TRUSTED_PROXIES` 的 `X-Forwarded-Proto: https`）或本机回环地址（`127.0.0.1` / `::1`）下下发**；在普通非加密公网 HTTP 下拒绝展示并提示启用 HTTPS 或改用本机初始化。
- Web 初始化向导（及 `rekey-db` 后再次登录）强制显示不可关闭的顶部风险横幅（“**丢失主密钥与恢复密钥将导致数据永久不可解密**”），管理员必须完成“下载/抄录 + 提交校验片段至 `POST /api/v1/bootstrap/acknowledge-recovery`”将 `instance_bootstrap.recovery_key_confirmed` 置为 `1` 后方可解除横幅。
- 灾难恢复 CLI：`mokkinote keys recover --manifest ... --recovery-key-stdin --new-master-key-file ...` 可仅凭加密备份 + 对应版本 `key-manifest.json` + 离线 `RecoveryKey` 在全新主机完整恢复全部数据。

---

## 3. 可选附件静态加密与 64 KiB 分块 AEAD 规范（S8–S11）

### 3.1 默认策略与状态机（DEC-008 & DEC-009 Q6 / S8）
- 新建实例默认 `instance_settings['attachment_policy'].encryption_enabled = false`（明文存储，最大化本地媒体吞吐与零拷贝 `http.ServeContent`）。
- 单附件级状态列 `attachments.encryption_state ∈ {'plain', 'encrypting', 'encrypted', 'decrypting'}`；全局作业持久化于 `attachment_encryption_jobs`（同一时刻仅允许 1 个活跃切换作业）。
- 切换开启后，新上传附件立即以 `encrypted` 落盘，历史 `plain` 附件由后台 Worker 分批迁移；切换关闭时对称执行。过渡期内读取路由严格按每行自身的 `encryption_state` 解码，保证混合态 100% 无缝可用。

### 3.2 64 KiB 分块 AEAD 二进制格式与 `206 Range` 随机解密（S10）
- **加密算法**：AES-256-GCM（每块明文上限 `C = 65536` 字节，Tag 长度 `T = 16` 字节，单块密文最大 `65552` 字节）。
- **每附件独立子密钥派生**：
  $$\text{DEK}_{\text{att}} = \text{HKDF-SHA256}(\text{IKM} = \text{KEK}_{\text{attach}}[key\_version],\ \text{Salt} = \text{NoncePrefix}(8\text{B}),\ \text{Info} = \text{"mokkinote:att-key:v1|"} \| \text{attachment\_id})$$
- **固定 32 字节文件头（Big-Endian）**：

| 偏移 | 长度 | 字段名 | 值 / 说明 |
| :--- | :--- | :--- | :--- |
| `0` | `8B` | `Magic` | ASCII `"MOKKIENC"` |
| `8` | `2B` | `FormatVersion` | `uint16(1)` |
| `10` | `2B` | `Flags` | `uint16(0)`（保留位，非 0 拒绝解析） |
| `12` | `4B` | `ChunkSize` | `uint32(65536)`（64 KiB） |
| `16` | `4B` | `KeyVersion` | `uint32`，与 `attachments.key_version` 严格一致 |
| `20` | `8B` | `NoncePrefix` | `crypto/rand` 生成的 8 字节全局唯一前缀，与 DB 列核验一致 |
| `28` | `4B` | `Reserved` | `0x00000000` |

- **每块 Nonce（12 字节）**：`Nonce(i) = NoncePrefix(8B) || BigEndianUint32(i)`（`i = 0, 1, 2, ...`）。
- **每块 AAD（防篡改、防截断、防重排、防跨附件/跨用户互换）**：
  $$\text{AAD}(i) = \text{"mokkinote:att:v1|"} \| \text{attachment\_id} \| \text{"|"} \| \text{owner\_id} \| \text{"|"} \| \text{key\_version} \| \text{"|"} \| \text{chunk\_index}(i) \| \text{"|"} \| \text{is\_final}(0/1)$$
  其中 `is_final = 1` 当且仅当 `i == ceil(plain_size / 65536) - 1`（空文件仅含 1 个空明文块 `i=0, is_final=1`，输出 16B Tag）。
- **HTTP `206 Partial Content` 精确随机定位算法**：
  - 给定明文请求区间 `[start, end]`（`0 <= start <= end < plain_size`）：
  - 起始块 `firstChunk = start / 65536`，结束块 `lastChunk = end / 65536`。
  - 第 `i` 块在加密文件中的字节偏移为：`offset(i) = 32 + i * (65536 + 16)`。
  - 服务端只需 `Seek` 至 `offset(firstChunk)`，顺序流式解密 `[firstChunk .. lastChunk]` 并裁剪首块前 `start % 65536` 字节与尾块多余字节输出，单请求内存占用恒定为 $O(64\text{ KiB})$（满足 `SEC-09` 与性能基线）。
  - 任一块 GCM Tag 校验失败立即中止流并返回内部安全错误，**绝不输出损坏或伪造明文**。

### 3.3 单文件原子切换与崩溃自愈（S9 / B2 & M5 & M7 闭合）
- **全局作业互斥（M5）**：`attachment_encryption_jobs`（`status = 'running'`）与 `import_jobs`（`status = 'running'`）在数据库写事务与应用层全局互斥，任一作业运行中触发另一作业立即返回 `409 OPERATION_IN_PROGRESS`。
- **过渡期读取路径冻结（B2）**：
  - 当单行 `encryption_state = 'encrypting'` 时，原明文源文件尚未删除，所有读取请求**继续读取原明文路径**；
  - 当单行 `encryption_state = 'decrypting'` 时，原密文源文件尚未删除，所有读取请求**继续读取原密文路径**。
- **冻结 7 步唯一执行顺序（`plain → encrypted`，反向对称）**，全程持有该 `attachment_id` 的行级处理锁（防并发删除）：
  1. 写事务将单行 `encryption_state` 从 `plain` 置为 `encrypting`（`storage_path` 仍指向原明文路径）。
  2. 流式读取明文源文件，边读边计算明文 SHA-256 并与 `attachments.plain_sha256` 比对（不匹配即中止报错并回滚状态）。
  3. 边读边写入同目录临时文件 `<attachment_id>.enc.tmp`（写入 32B 头 + 分块密文），完成后执行 `file.Sync()`。
  4. 重新打开 `<attachment_id>.enc.tmp` 全量流式试解密，验证解密后的明文 SHA-256 与 `plain_sha256` 100% 相等。
  5. **先原子 `os.Rename`** 将 `<attachment_id>.enc.tmp` 重命名为正式目标文件 `<attachment_id>.enc`，并立即对父目录执行 **`fsync(parent_dir)`**（此时旧明文文件与新密文文件短暂共存，零数据丢失窗口）。
  6. **再执行 SQLite `BEGIN IMMEDIATE` + `COMMIT`** 更新单行：`encryption_state = 'encrypted'`、`storage_path = <new_enc_path>`、`nonce_prefix`、`key_version`、`enc_size_bytes`。
  7. **最后清理旧文件**：删除旧明文 `.bin` 文件及该附件对应的磁盘 `.thumbnail_cache` 文件（若此步崩溃仅残留可清理的孤立旧文件，绝不影响已提交的新密文可读性）。
- **崩溃自愈**：服务启动时自动扫描 `encryption_state IN ('encrypting', 'decrypting')` 的残留行与 `*.tmp` 文件：因第 6 步提交前始终保留完整原文件，崩溃于第 1–5 步之间时只需清理 `.tmp` / 未引用新文件并将状态安全回滚至切换前状态（原文件零损坏）；若已在第 6 步提交而崩溃于第 7 步，扫描器清理未被 `storage_path` 引用的孤立旧文件即可。
- **介质擦除诚实声明（M7）**：服务端通过常规文件 `unlink` 删除明文旧文件与缩略图缓存。在现代 SSD（磨损均衡）、CoW 文件系统（Btrfs/ZFS/APFS）、虚拟化存储或文件系统快照环境下，**应用层无法保证对底层物理块执行不可恢复的安全擦除**；且管理员在已运行实例上中途开启附件加密**不会回溯清理历史备份集或磁盘已有的历史明文残留**。若对物理介质零明文残留有极高合规要求，应在全盘加密卷（LUKS / FileVault / BitLocker）上部署并从首次初始化即开启附件加密。

### 3.4 衍生缓存与前端缓存防泄密（S11）
- 当单附件为 `encrypted` 或全局策略开启加密时，**严格禁止将任何缩略图、预览图或视频帧写入磁盘**；`?thumbnail=true` 仅在内存中受并发信号量保护实时解码缩放后直接返回，并强制响应 `Cache-Control: private, no-store`。
- PWA Service Worker 对 `/api/*` 与 `/api/v1/attachments/*/content` 强制 `NetworkOnly`，永不写入浏览器 Cache Storage。

---

## 4. 认证、首次初始化防抢注与 TOTP 2FA 强化规范（S12–S15）

### 4.1 首次管理员初始化防并发抢注（S12 / `SEC-10`）
1. **一次性 `Setup Token`**：
   - 全新数据库启动并检测到 `instance_bootstrap.initialized == 0` 时，若尚未生成或已过期，服务端使用 `crypto/rand` 生成 256-bit 高熵 `Setup Token`（可通过环境变量 `MOKKINOTE_SETUP_TOKEN` 预设以便自动化/容器编排），仅将 **SHA-256 哈希**写入 `instance_bootstrap.setup_token_hash`（默认 24 小时有效，重启未初始化可刷新），明文仅输出一次至服务端 stderr 日志（严禁落入前端代码或公开 API）。
2. **数据库级强原子单例事务**：
   - `POST /api/v1/bootstrap/init` 校验 `Setup Token` 常量时间匹配后，在 `WritePool` 开启 `BEGIN IMMEDIATE` 事务：
     ```sql
     UPDATE instance_bootstrap
     SET initialized = 1, setup_token_hash = '', initialized_by_user_id = ?, initialized_at_ms = ?
     WHERE singleton = 1 AND initialized = 0;
     ```
   - 仅当 `RowsAffected() == 1` 时同事务插入 `users(role='ADMIN')` 与默认 `instance_settings` 并 `COMMIT`；任何并发抢注请求均因 `RowsAffected() == 0` 立即回滚并返回 `410 BOOTSTRAP_LOCKED`。
3. **永久关闭公开注册**：初始化完成后 `/bootstrap/init` 永久返回 `410 BOOTSTRAP_LOCKED`，`registration.public_registration_enabled` 锁定为 `false`。

### 4.2 密码哈希与会话安全（S13 / `SEC-03`, `SEC-07`）
- **密码哈希**：严格使用 **Argon2id**（RFC 9106 推荐参数：`time = 3`、`memory = 65536 KiB (64 MiB)`、`threads = 4`、`saltLen = 16B`、`keyLen = 32B`，以标准 PHC 字符串格式存储）；最小密码长度 ≥ 10 位（禁止常见弱口令/空密码）。
- **令牌与 Cookie 策略**：
  - Access Token：Ed25519 或 HS256（独立于 `DEK_db` 的派生签名密钥）签发，有效期 **15 分钟**，声明包含 `sub`, `role`, `tv`（`token_version`）, `sid`（`session_id`）。认证中间件核对用户实时状态（内存短 TTL 缓存 + 改密/禁用/登出时同步失效），归档或锁定用户立即 `401`。
  - Refresh Token：30 天滑动轮换，仅存 SHA-256 哈希于 `sessions` 表；Web 端置入 `HttpOnly; SameSite=Lax; Path=/api/v1/auth`（HTTPS 下强制 `Secure`）。检测到已轮换的旧 Refresh Token 被再次提交（重放/被盗征兆）时，立即吊销该会话族全部令牌。
  - 改密、禁用/重置 2FA、调用 `/auth/logout-all` 或管理员归档用户时，强制原子递增 `users.token_version` 并清除对应 `sessions`（及按场景清除 `personal_access_tokens`）。
- **Cookie 端点 CSRF 纵深防护（`SEC-03`）**：
  - Refresh Cookie 名称固定为 **`mokki_refresh`**，属性 **`HttpOnly; SameSite=Lax; Path=/api/v1/auth`**（HTTPS / `X-Forwarded-Proto: https` 下强制 `Secure`）。
  - Cookie 鉴权端点（`POST /api/v1/auth/refresh`、`POST /api/v1/auth/logout`）强制同时验证：① 自定义请求头 **`X-Requested-With: MokkiNote`**；② `Origin`（回退 `Referer`）与服务端实例精确同源匹配。其余全部写接口仅接受 `Authorization: Bearer` 头。
- **媒体流短期票据（`media_ticket`，防 OOM、支持长音视频播放且防 URL 令牌泄漏，闭合 B3）**：
  - `POST /api/v1/attachments/{id}/media-ticket` 仅限通过 Bearer 认证且具备目标附件读权限的用户调用，签发 **15 分钟有效** 的 HMAC-SHA256 / Ed25519 签名票据，严格声明 `(jti, user_id, session_id, attachment_id, scope="media_read", exp)`；前端长音视频播放跨越有效期或拖动遇到 `401` 时，自动凭活跃会话静默续签新票据无缝恢复播放。
  - **强制安全边界**：
    1) 仅可用于 `GET /api/v1/attachments/{attachmentId}/content`（支持多次 `206 Range` 拖动请求），提交至其他任何路由或不同 `attachmentId` 一律返回 `403 FORBIDDEN`；
    2) 服务端校验时必须实时核验绑定 `session_id` 未被吊销且 `users.token_version` 未递增、目标附件仍属于 `user_id`（登出/改密/删附件后**即便在 15 分钟 TTL 内亦立即失效**）；
    3) 响应强制携带 `Cache-Control: private, no-store`、`Referrer-Policy: no-referrer`、`X-Content-Type-Options: nosniff`；
    4) 服务端 HTTP 访问日志与错误中间件强制脱敏 URL 查询参数中的 `media_ticket` 与 `share_token`（替换为 `media_ticket=[REDACTED]`、`share_token=[REDACTED]`），杜绝敏感票据写入日志或监控系统。

### 4.3 TOTP 2FA 防重放与持久化限流（S14 / `SEC-06`）
1. **TOTP 协议与密钥存储**：
   - RFC 6238：SHA-1、6 位数字、30 秒周期、允许时钟偏移 `±1`（3 个相邻时间步），Issuer 为 `"MokkiNote"`。
   - TOTP Secret 使用 AES-256-GCM 密文存于 `user_totp(secret_ciphertext, secret_nonce)`，密钥由独立 `KEK_totp = HKDF-SHA256(KEK_master, info="mokkinote:totp-v1")` 派生，AAD 绑定 `"mokkinote:totp:v1|" || user_id`。
2. **事务级原子防重放（CAS）**：
   - 验证合法验证码得出时间步 `step = floor(now_unix / 30)`（含匹配到的 skew 步长），在 `BEGIN IMMEDIATE` 事务内执行：
     ```sql
     UPDATE user_totp
     SET last_used_step = ?, updated_at_ms = ?
     WHERE user_id = ? AND enabled = 1 AND last_used_step < ?;
     ```
   - 仅当 `RowsAffected() == 1` 时放行，彻底杜绝同一 30 秒窗口内并发重放攻击。
3. **一次性恢复码**：
   - 启用或重置时生成 10 个 80-bit 随机码（格式 `xxxxx-xxxxx-xxxxx-xxxxx`），仅以 SHA-256 哈希存入 `user_recovery_codes`；校验时采用 `subtle.ConstantTimeCompare` 并在事务中原子执行 `UPDATE user_recovery_codes SET used_at_ms = ? WHERE id = ? AND used_at_ms IS NULL` 检查 `RowsAffected() == 1`。
4. **持久化限流、防单管理员恶意锁死与可信代理边界（S14 / M1 & M2 闭合）**：
   - **可信代理显式白名单（M2）**：服务端通过环境变量 `MOKKINOTE_TRUSTED_PROXIES`（CIDR/IP 列表，默认为空）声明受信任的反向代理。**当未配置 `TRUSTED_PROXIES` 或直连对端不在白名单内时，强制忽略 `X-Forwarded-For` / `X-Real-IP` / `X-Forwarded-Proto`，一律取直连 `RemoteAddr`**，杜绝客户端伪造 XFF 绕过限流或导致全部用户共享同一伪造 IP 被锁。
   - **防恶意锁死分层限流（M1）**：所有登录与 2FA 失败计数持久化于 `auth_rate_limits`（服务重启不重置），采用分层隔离而非永久全局锁死：
     - 主阻断维度为 **`(client_ip, account)` 组合桶**（如 `login_ip_user:<ip>:<username>`、`totp_ip_user:<ip>:<user_id>`）：15 分钟内连续失败 **5 次**即对该来源 IP + 账号触发锁定（15 → 30 → 60 分钟指数退避），攻击者无法仅凭已知管理员用户名从外部 IP 锁死管理员本人的合法来源 IP；
     - 辅助维度为 **`client_ip` 桶**（阻断单源撞库）与 **全局 `account` 软退避桶**（如跨 IP 高频分布式攻击时，仅施加有上限的渐进延迟/短期冷却，如上限 5 分钟，绝不永久锁死，且保留本地离线 CLI 兜底）；登录/2FA 成功即清零对应 `(client_ip, account)` 计数。
5. **两步验证挑战令牌（M8 闭合）**：
   - 密码校验通过但启用 2FA 时返回 `428 TWO_FACTOR_REQUIRED` + 5 分钟单用途 `challengeToken`（签名并绑定 `user_id` + `client_fingerprint` + `jti`），期间严禁下发正式 Access Token 或 Refresh Cookie。
   - **作废时机（M8）**：`challengeToken` 仅在 **2FA 验证成功、超时过期（5 分钟）或触发 `totp_*` 限流锁定时**作废；单次输错 TOTP 验证码在未达到限流阈值前允许用户使用同一 `challengeToken` 重试，无需退回重新输入密码。

### 4.4 单管理员锁死本地离线 CLI 兜底（S15）
- 当自托管管理员同时遗失 TOTP 设备与全部恢复码时，提供仅可在服务器本机 Shell 执行的离线恢复命令：
  ```bash
  mokkinote admin reset-2fa --db /path/to/mokkinote.db --manifest /path/to/key-manifest.json --username <admin>
  ```
- 安全约束：
  1. 必须拥有宿主机本地文件权限及有效 `KEK_master`（或先通过 `RecoveryKey` 解封），**严禁任何 HTTP 远程触发入口**。
  2. 执行后原子关闭该用户 `user_totp`、清零全部旧恢复码、**立即吊销该用户所有存量 `sessions` 与 `personal_access_tokens`**，并向安全审计日志写入不可抵赖的本地重置记录。

---

## 5. 旧库只读隔离、Git 零泄漏与通用 Web/API 防护（S16–S17 & `SEC-01` ~ `SEC-12`）

### 5.1 旧库只读隔离（S16）
- 详见 `MIGRATION_SPEC.md` §2：任何导入/自省流程严禁原地打开用户 `.db`；强制先复制 `.db`+`-wal`+`-shm` 三件套至隔离临时目录后再只读打开副本，迁移前后核验源文件 SHA-256 100% 不变。

### 5.2 Git 零敏感数据泄漏（S17）
- 仓库根目录 `.gitignore` 严格拦截 `*.db`、`*.sqlite*`、`*-wal`、`*-shm`、`*.key`、`*.pem`、`key-manifest*.json`、`.env*`、`data/`、`staging/`、`backups/`、`fixtures/real/`。
- CI 阶段强制运行密钥与敏感文件扫描（阻断任何真实数据库、私钥、API Key 入仓）及 `git -C old/* status --short` 零改动检查、`mokkinote/app.png` SHA-256 完整性断言。

### 5.3 通用 Web 与 API 安全基线汇总

| 威胁类别 | 测试 ID | 强制实现规范 |
| :--- | :--- | :--- |
| **SQL 注入** | `SEC-01` | 100% 参数化查询；排序字段仅接受枚举白名单；迁移器动态查询旧表/列时所有标识符使用双引号转义（`"` → `""`）并限定只读连接 |
| **XSS & CSP** | `SEC-02` | **永久移除旧版 `additionalScript` 任意 JS 注入**（DEC-009 Q2）；Markdown 渲染强制 `rehype-sanitize` 白名单 + Mermaid `securityLevel: 'strict'`；思维导图节点纯文本绑定禁止 `dangerouslySetInnerHTML`；附件内容端点强制 `Content-Security-Policy: default-src 'none'; sandbox`、`X-Content-Type-Options: nosniff`，对 SVG/HTML/XML 强制 `Content-Disposition: attachment` |
| **CSRF / CORS / 开放重定向** | `SEC-03` | Cookie 端点（`/auth/refresh`、`/auth/logout`）校验 `Origin`/`Referer` 同源 + `X-Requested-With`；CORS 禁止在 `Allow-Credentials: true` 时反射任意 `Origin`；前端登录 `redirect` 仅允许单斜杠 `/` 开头且非 `//`、非 `/auth*` 的内部路径 |
| **越权（IDOR/BOLA/BFLA）** | `SEC-04` | 所有 Repository 查询强制带 `owner_id` / 可见性条件；`/admin/*` 统一由 `RequireAdmin` 中间件拦截；`share_token` 仅允许读取目标未归档、未过期分享主笔记及其直接附件，严禁跨笔记或读取评论附件 |
| **路径穿越 & Zip Slip** | `SEC-05` | 上传文件物理名一律服务端重命名为 UUID；迁移器读取 `LOCAL` 附件与解压 `assets.zip` 强制 `filepath.Clean` + `filepath.EvalSymlinks` 校验目标严格落在受管根目录内，拒绝 `..`、空字节、UNC 路径与符号链接/Reparse Point |
| **多设备防篡改** | `SEC-11` | `revision` 与 `sync_change_log.seq` 完全由服务端写事务单调生成，客户端提交的 `expectedRevision != currentRevision` 100% 返回 `409 REVISION_CONFLICT`；SSE 事件流严格按认证会话的 `user_id` 隔离通道 |
| **SSRF 防护** | `SEC-12` | 所有服务端出站 HTTP 请求（如可选链接元数据抓取、未来 Webhook/外部集成）强制通过独立 `internal/netguard`：仅允许 `https://`（可选显式配置 `http://` 外网），在自定义 `net.Dialer.Control` 拨号阶段拦截环回（`127.0.0.0/8`, `::1`）、RFC1918 私网、链路本地与云元数据（`169.254.0.0/16`, `fe80::/10`）、IPv6 ULA（`fc00::/7`）与未指定地址，彻底阻断 DNS Rebinding |
