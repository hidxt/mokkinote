# MokkiNote（默栖）安全约束与治理基线 (`SECURITY.md`)

> 文档版本：v0.1（Phase 1 安全治理基线，整合 `@planner-advisor`、`@architect`、`@backend`、`@qa` 审查成果；Phase 2 补充具体加密参数与威胁模型后冻结为 v1.0）  
> 文档负责人：技术架构师主笔，后端工程师与测试工程师双评审，项目经理把关

---

## 1. Phase 2 强制安全审查红线（带 ★ 为一票否决项）

### 1.1 SQLite + SQLCipher 静态加密与密钥管理
- **★ S1 密钥与数据分离**：数据库密钥严禁存于数据库内、同目录备份集、源码、Git 仓库、普通日志或错误回显中；支持通过环境变量、独立受限密钥文件（POSIX `0600` / Windows ACL）注入。
- **★ S2 信封结构与 KDF**：建议 KEK（库外主密钥）+ DEK（SQLCipher 页加密密钥）或受控参数化的 SQLCipher 4 配置；明确记录 `cipher_compatibility`、`page_size`、`kdf_iter` 于 `DATABASE_SPEC.md`。
- **★ S3 失败关闭（Fail-Closed）**：密钥错误或缺失时服务必须立即拒绝启动，绝不回退明文、绝不覆盖或新建空库。
- **S4 密钥轮换（Rekey）**：提供受控离线/维护态轮换流程（先校验加密备份 → 副本 rekey → `cipher_integrity_check` → 原子替换），中断可恢复。
- **S5 加密备份**：只产出仍为加密态的备份文件，禁止默认导出明文 dump；备份清单记录密钥版本而非密钥本体。
- **★ S6 丢失提示与恢复密钥**：明确告知用户“丢失密钥 = 数据永久不可恢复”；首次初始化或配置密钥时强制引导导出并二次确认保存恢复密钥，Phase 5 必须演练裸机凭恢复密钥 + 加密备份恢复。
- **S7 内存与临时文件**：设置 `temp_store = MEMORY`，评估 `PRAGMA cipher_memory_security`，验证 WAL/SHM 均处于加密态且日志零密钥泄漏。

### 1.2 可选附件静态加密开关（默认关闭，管理员可选开启）
> **严格遵循项目章程第十一条**：附件与图片**默认不加密**，管理员可在系统设置中显式开启/关闭静态加密，且开关必须真正驱动文件加解密迁移。

- **★ S8 细粒度状态机**：单附件记录 `encryption_state`（`plain` / `encrypting` / `encrypted` / `decrypting`）、`key_version`、`content_sha256`（明文校验和）、`nonce_prefix`、`chunk_size`；全局策略持久化在数据库中。
- **★ S9 单文件原子替换与故障恢复**：读源校验明文哈希 → 写临时文件 → `fsync` → 校验解密哈希 → 数据库事务更新单行状态 → 原子 `rename` → 清理旧文件。任一步骤断电/崩溃后重启可断点续跑或回滚，过渡期按单行状态透明读取，零数据损坏。
- **S10 分块 AEAD 与流式支持**：采用分块 AEAD（AES-256-GCM 或 XChaCha20-Poly1305，每块绑定 `attachment_uid || owner_id || chunk_index || is_final` 作为 AAD），防范块重排/截断/跨附件文件互换攻击，并支持音视频 HTTP `206 Range` 随机流式解密播放。
- **S11 衍生缓存防泄密**：开启附件静态加密后，禁止将明文缩略图或预览缓存落盘（如旧版 `.thumbnail_cache`）；PWA Service Worker 严禁缓存私有 API 与加密附件。

### 1.3 认证、首次管理员初始化与 TOTP 2FA
- **★ S12 首次初始化防并发抢注**：使用 SQLite `BEGIN IMMEDIATE` 写事务 + 单例表 `PRIMARY KEY CHECK (singleton = 1)` 硬约束，并配套首启一次性 `Setup Token`（输出至服务端控制台/受限本地文件，用后即废）；初始化完成后永久关闭公开注册与初始化接口（返回 `403`/`410`）。
- **S13 密码与会话安全**：密码采用 **Argon2id** 哈希；Refresh Token 使用 `HttpOnly; Secure(HTTPS); SameSite` Cookie，Access Token 短效可撤销；修改密码/重置 2FA/禁用账号时立即作废所有存量会话与 PAT。
- **S14 TOTP 2FA 强化**：RFC 6238（30s, ±1 窗口），数据库条件更新（`WHERE last_used_step < ?`）实现**事务级防并发重放**；一次性恢复码仅存安全哈希且常量时间比对；持久化账号 + IP 双维度防爆破限流（服务重启不重置）；两步验证中间态仅发短期单用途 `2fa_challenge` 令牌。
- **★ S15 单管理员锁死兜底**：提供**仅限服务器本地执行的离线 CLI 恢复命令**（需服务器本地权限与数据库密钥），并记录审计日志，严禁任何远程绕过通道。

### 1.4 旧库只读保护与 Git 零敏感数据泄漏
- **★ S16 永不原地打开旧库**：必须先将 `.db` / `-wal` / `-shm` 作为三件套完整复制到隔离临时目录再只读打开，迁移前后校验源文件 SHA-256 100% 一致。
- **★ S17 Git 零泄漏**：`.gitignore` 强制拦截 `*.db`、`*.sqlite*`、`*-wal`、`*-shm`、`*.key`、`*.pem`、`.env*`、`data/`、`staging/`、`backups/`、`fixtures/real/`；后续 CI 集成密钥扫描；测试夹具全部合成生成，真实用户库绝不入仓。

### 1.5 通用 Web 与 API 安全基线
- **SQL 注入**：100% 参数化查询，动态排序白名单，迁移器标识符严格转义。
- **XSS 与 CSP**：Markdown 渲染严格 `rehype-sanitize` 白名单 + Mermaid `strict` 模式；思维导图纯文本 DOM 绑定；附件直链对 SVG/HTML 强制 `Content-Security-Policy: default-src 'none'` 与 `X-Content-Type-Options: nosniff`；**建议移除旧版管理员任意 `<script>` 注入（待用户确认）**。
- **私有缓存隔离**：所有认证 API 与私有附件强制响应 `Cache-Control: private, no-store`。
- **路径穿越与 Zip Slip**：上传文件名服务端重写为 UUID；迁移器解压与读取 `LOCAL` 附件时校验 `EvalSymlinks` + `Clean` 严格落于受管目录内，拒绝 UNC 与符号链接越界。
- **SSRF 防护**：任何服务端外部请求（链接预览、Webhook、可选 AI）均在拨号阶段拦截私网/环回/云元数据 IP。
- **正式部署强制 HTTPS**，生产用户数据与备份不得用于未经授权的测试。
