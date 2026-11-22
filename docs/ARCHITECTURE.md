# MokkiNote（默栖）独立技术架构与选型报告 (`ARCHITECTURE.md`)

> 文档版本：v1.0 Cross-Reviewed（Phase 3 跨角色交叉评审收口版，已与 `DATABASE_SPEC.md`、`API_SPEC.md`、`MIGRATION_SPEC.md`、`SECURITY.md`、`UI_DESIGN_SPEC.md`、`TEST_PLAN.md` 及 `frontend-report.md` §7 对齐）  
> 文档负责人：技术架构师（`@architect`）主笔；后端工程师（`@backend`）、前端工程师（`@frontend`）、测试工程师（`@qa`）评审  
> 设计约束依据：`PROJECT_SPEC.md`、`DECISIONS.md`（DEC-001 ~ DEC-009）、`SECURITY.md`（S1–S17）

---

## 1. 架构原则与旧项目解耦宣言

1. **完全独立设计**：MokkiNote 不是 Memos 或 Chouchou 的代码分支。后端、数据库模型、API 契约与前端工程全部从零独立设计与实现，严禁复制 `old/mymemos` 或 `old/chouchou` 业务代码。
2. **唯一数据库底座**：全系统仅允许 **SQLite 3 + SQLCipher 4（页级静态加密）**，严禁引入 PostgreSQL、MySQL、MongoDB、Redis 等外部数据库服务。
3. **单一版本化 API 取代旧版三协议混杂**：彻底摒弃 Memos 遗留的 ConnectRPC + gRPC-Gateway + 手写 Echo REST 三套入口混存架构，收敛为**单一版本化 HTTP REST API（`/api/v1` + OpenAPI 3.1）+ SSE 事件流（`/api/v1/sync/events`）**，消除权限拦截与缓存策略分叉漏洞，并天然适配 Web 与未来 Windows / macOS / Android / iOS 多端。
4. **跨层命名边界冻结**：SQL 表名与列名统一 **`snake_case`**；HTTP API JSON 请求/响应字段统一 **`camelCase`**，HTTP Query 参数统一 **`snake_case`**，确保 `DATABASE_SPEC.md` 与 `API_SPEC.md`/`openapi.yaml` 零歧义转换。

---

## 2. 本地工具链实测与技术栈正式选型

### 2.1 当前 Windows 开发宿主机只读实测结果（2026-11-22）

| 工具 / 运行时 | 实测路径与输出 | 状态结论 |
|---|---|---|
| `go` | `C:\Program Files\Go\bin\go.exe` — `go version go1.27.4 windows/amd64`；`go env`: `CGO_ENABLED=0`, `CC=gcc` | ✅ Go 1.27.4 就绪（默认 `CGO_ENABLED=0`） |
| `gcc` / `clang` / `cl.exe` / `zig` | `where.exe` 均 `NOT FOUND`；`C:\msys64`、`C:\mingw64`、`C:\Program Files\LLVM` 均 `False`；`VS 2022 BuildTools` 目录存在但无 `cl.exe` | ⚠️ **Phase 4 M1 前置条件**：本机当前缺少 C 编译器，启用 SQLCipher CGO 前须先安装 `mingw-w64`（MSYS2 UCRT64 `gcc`）或在 Linux/Docker CI 编译 |
| `node` / `npm` / `npx` | `node v26.13.1`、`npm 11.20.0`、`npx` 可用 | ✅ Node 26 与 `npm 11.20.0` 就绪（前端包管理器统一锁定为 **`npm`**） |
| `pnpm` / `corepack` | `NOT FOUND` | ℹ️ 未安装；Phase 3 已确认不强制依赖 `pnpm`，统一使用 `npm` + `package-lock.json` |
| `python` | `Python 3.15.2`（内建 `sqlite3` `3.53.4`） | ✅ 可用于辅助脚本与图标衍生验证 |
| `rustc` / `cargo` | `rustc 1.100.0` (`x86_64-pc-windows-msvc`) | ℹ️ 已安装（MSVC ABI，当前缺少 `link.exe`/`cl.exe` 同样需补齐 C++ Build Tools） |
| `sqlite3` CLI / `docker` / `wsl` | `NOT FOUND` | ℹ️ 本机未装 Docker/WSL，自托管容器测试需在 CI 或目标 Linux 宿主机验证 |

### 2.2 核心技术栈选型与评估依据

| 层级 | 正式选型 | 备选方案与放弃原因 / 约束 |
|---|---|---|
| **后端语言与 HTTP 路由** | **Go 1.27** + **`github.com/go-chi/chi/v5`**（或标准库 `http.ServeMux`）+ 强类型 JSON/OpenAPI 3.1 契约 | 单静态二进制分发极简、内存占用低（百 MB 内）、原生支持高效并发与流式 IO（SSE / `http.ServeContent` 206 Range）。放弃 Echo+gRPC-Gateway+ConnectRPC 三重包装，避免契约与路由维护成本。 |
| **SQLite + SQLCipher 驱动** | **标准 SQLCipher 4 CGO 绑定**（`CGO_ENABLED=1`，如 `github.com/mutecomm/go-sqlcipher/v4` 或固定 SQLCipher 4.x amalgamation 的 CGO 封装） | **唯一能满足 DEC-009 Q5 的标准方案**：提供权威 SQLCipher 4 页级 AES-256-CBC + HMAC-SHA512 静态加密，且同一二进制在**不传 `PRAGMA key` 时可原生只读打开明文 `old/mymemos` 快照副本**，无需进程外调工具。<br>*备选兜底记录*：若目标构建机绝对禁止 CGO，可评估 `ncruces/go-sqlite3`（WASM SQLite3MultipleCiphers `SQLCIPHER` 兼容模式），但当前已获用户批准使用标准 CGO（Q5），首选标准 SQLCipher CGO。 |
| **密码哈希与加密原语** | Go `golang.org/x/crypto/argon2`（Argon2id）、标准库 `crypto/aes` + `crypto/cipher`（AES-256-GCM）、`golang.org/x/crypto/hkdf`、`github.com/pquerna/otp`（TOTP） | 全部来自 Go 官方/标准安全库与成熟 RFC 6238 实现，无自造密码学原语。 |
| **前端框架、包管理与构建** | **React 19 + TypeScript + Vite + Tailwind CSS v4 + TanStack Query v5 + Zustand v5**；包管理器统一锁定 **`npm`**（`package-lock.json`） | 兼顾现代生态与响应性能，支撑复杂编辑器、思维导图画布与磨砂玻璃 Token 体系；锁定本机现成的 `npm 11.20.0` 实现零前置工具安装开箱即用。 |
| **API SDK 生成** | **`openapi-typescript` + `openapi-fetch`**（由 `docs/API_SPEC.md` 对应 OpenAPI 3.1 YAML 单一真源自动生成 TS 类型） | 前后端共享强类型契约，消除手写 DTO 漂移；未来移动端/桌面端也可直接从同一 OpenAPI 契约生成 SDK。 |
| **Markdown 编辑器与渲染** | **CodeMirror 6**（源码编辑）+ 统一 **`remark`/`rehype`** 流水线（`rehype-sanitize` 白名单 + `mermaid` `strict` 模式 + `katex`） | 解决旧版纯 `<textarea>` 无实时分栏预览与 XSS 隐患（DEC-009 Q4）。 |
| **传统层级思维导图** | **权威 Tree JSON Schema v1 + 解耦适配器接口**（渲染内核于 Phase 4 M3 依据原型在 `d3-flextree + SVG` 与 `simple-mind-map` 间最终择优，接口层保持零耦合） | 持久化数据完全独立于第三方渲染库私有格式，确保未来替换渲染引擎时历史导图零迁移成本（DEC-009 Q3）。 |
| **Windows / Linux 交付与 Docker 构建** | - **Windows 开发/构建**：安装 MSYS2 UCRT64 `mingw-w64-ucrt-x86_64-gcc`（或 TDM-GCC），设置 `CGO_ENABLED=1 CC=gcc` 编译原生 `mokkinote.exe`。<br>- **Linux 自托管二进制**：`CGO_ENABLED=1` 静态或标准 glibc 链接 `libsqlcipher`/`libcrypto`。<br>- **Docker**：多阶段构建（Builder：`golang:1.27-bookworm` + `gcc` + `libssl-dev` + `node:26` 使用 `npm ci` 构建前端嵌入 `embed.FS`；Runtime：`debian:bookworm-slim` 或 `alpine` 非 root 用户运行）。 | 单二进制内嵌前端构建产物与 SQL 迁移脚本（`embed.FS`），开箱即用。 |

### 2.3 Phase 4 前置 Windows CGO 工具链准备与备选风险评估

针对本机 Windows 当前缺少 C 编译器（`gcc`/`clang`/`cl.exe`）与 `docker`/`wsl` 导致 `CGO_ENABLED=1` 暂无法直接编译的现实约束，明确如下可执行路径供用户拍板：

1. **首选主路径（完全遵循 DEC-009 Q5 标准 SQLCipher CGO）**：
   - 在本机安装 **MSYS2 UCRT64**（或 **TDM-GCC x86_64**）：
     1. 安装 MSYS2：`winget install MSYS2.MSYS2`（或从官方安装包安装至 `C:\msys64`）；
     2. 在 MSYS2 UCRT64 终端执行：`pacman -S --noconfirm mingw-w64-ucrt-x86_64-gcc mingw-w64-ucrt-x86_64-pkgconf`；
     3. 将 `C:\msys64\ucrt64\bin` 加入系统 `PATH`，随后执行 `gcc --version` 与 `go env -w CGO_ENABLED=1` 验证；
     4. Phase 4 M1 启动即运行一次最小 CGO + `go-sqlcipher/v4`（或选定 SQLCipher CGO 驱动）冒烟校验：**除验证 `PRAGMA cipher_version` 与 `CGO_ENABLED=1 go test -race` 外，还须实测选定 Go SQLCipher 驱动的维护状态与底层 SQLite/SQLCipher 版本，并完成与官方 SQLCipher 4 格式的双向互读验证**，任一项不通过则阻断进入后续业务开发。
   - **优势**：100% 原生标准 SQLCipher 4 格式、支持 `go test -race`（Go Windows `-race` 同样依赖 `CGO_ENABLED=1` 与 `gcc`）、性能最佳且与 Linux Docker 生产构建格式完全互通。
2. **备选兜底路径（仅在宿主机严格禁止安装 C 编译器时启用）**：
   - 采用纯 Go/WASM 驱动 `github.com/ncruces/go-sqlite3`（wazero 运行时内嵌 `SQLite3MultipleCiphers` 并锁定 `SQLCipher 4` 兼容参数），可在 `CGO_ENABLED=0` 下于当前 Windows 宿主机直接编译。
   - **风险与代价**：① WASM 解释/编译执行大量页加解密与 FTS 检索时吞吐低于原生 CGO；② Windows 下 `CGO_ENABLED=0` **无法运行 `go test -race`**（将失去本机并发竞态检测门禁 `GATE-05`，必须依赖 Linux CI 补齐）；③ 非官方 `sqlcipher` C 库原厂实现，必须额外做双向加密文件头与 `sqlcipher` CLI 互操作实测。因此架构上**强烈建议采用首选主路径**（安装约 200MB 的 MSYS2 UCRT64 `gcc`）。

---

## 3. 系统分层架构图（Mermaid）

### 3.1 总体分层与模块边界

```mermaid
flowchart TD
    subgraph Clients["客户端层 (Phase 1 Web/PWA · 未来 Multi-Client 预留)"]
        Web["Responsive Web / PWA\n(React 19 + CodeMirror 6 + Mindmap)"]
        Future["未来多端\n(Windows / macOS / Android / iOS)"]
    end

    subgraph Edge["传输与边缘层"]
        TLS["HTTPS / TLS 反向代理或直连"]
        Router["REST Router (/api/v1/*) + SSE (/api/v1/sync/events) + Static Assets"]
    end

    subgraph SecurityMW["安全与中间件层"]
        CORS["CORS & Security Headers\n(CSP, nosniff, private no-store)"]
        Auth["JWT Access + HttpOnly Refresh Cookie + PAT\n(2FA Challenge 拦截 & 持久化限流)"]
        Idem["Idempotency-Key / client_mutation_id 中间件"]
    end

    subgraph Domain["核心领域服务层 (Go 1.27)"]
        BootSvc["Bootstrap & Auth/2FA Service"]
        NoteSvc["Note / Comment / Tag / Share / FTS Service"]
        MindSvc["Mindmap Service (Tree JSON + 双向链接)"]
        SyncSvc["Server-First Sync Service (sync_seq + 409 冲突)"]
        AttachSvc["Attachment Service (Plain / Chunked AEAD Toggle)"]
        MigSvc["mymemos Isolation Migration Engine"]
    end

    subgraph Storage["持久化与加密层 (仅 SQLite 生态)"]
        WritePool["WritePool (MaxConns=1, BEGIN IMMEDIATE)"]
        ReadPool["ReadPool (RO WAL 并发读)"]
        LegacyPool["LegacyReadPool (无密钥只读隔离快照)"]
        SQLCipher[("mokkinote.db\nSQLCipher 4 页级加密 + WAL")]
        KeyManifest["库外 Key Manifest (KEK/DEK + RecoveryKey)"]
        DiskFiles["受管附件目录\n(plain 或 64KB Chunked AEAD .enc)"]
        SnapshotTmp["隔离迁移临时快照 (.db + -wal + -shm)"]
    end

    Web & Future --> TLS --> Router
    Router --> CORS --> Auth --> Idem
    Idem --> BootSvc & NoteSvc & MindSvc & SyncSvc & AttachSvc & MigSvc
    BootSvc & NoteSvc & MindSvc & SyncSvc & AttachSvc & MigSvc --> WritePool & ReadPool
    WritePool & ReadPool --> SQLCipher
    KeyManifest -. "启动解封 DEK (Fail-Closed)" .-> WritePool & ReadPool
    AttachSvc --> DiskFiles
    MigSvc --> LegacyPool --> SnapshotTmp
```

### 3.2 首次初始化防并发抢注与 TOTP 2FA 登录时序

```mermaid
sequenceDiagram
    autonumber
    actor Admin as 首位管理员
    participant CLI as 服务端控制台 / 本地受限文件
    participant API as /api/v1/bootstrap & /auth
    participant DB as SQLCipher WritePool

    Note over CLI,DB: 首次启动：instance_bootstrap(singleton=1, initialized=0)
    CLI-->>Admin: 一次性输出 Setup Token (明文不入库, 库内仅存 SHA-256)
    Admin->>API: POST /api/v1/bootstrap/init (Setup Token + 用户名 + 密码)
    API->>DB: BEGIN IMMEDIATE
    DB-->>API: 校验 setup_token_hash & initialized=0 (并发仅有1个胜出)
    API->>DB: Argon2id 哈希密码 + 写入 ADMIN + initialized=1 + 生成离线 RecoveryKey 确认标记
    DB-->>API: COMMIT (此后 /bootstrap/init 永久返回 410 Gone)
    API-->>Admin: 返回 RecoveryKey 强制确认展示 + 登录会话

    Note over Admin,DB: 后续启用 2FA 后的登录流程
    Admin->>API: POST /api/v1/auth/login (username + password)
    API->>DB: 核验 Argon2id + 查 auth_rate_limits
    API-->>Admin: 428 Precondition Required (返回短效单用途 2fa_challenge 令牌)
    Admin->>API: POST /api/v1/auth/2fa/verify (2fa_challenge + totp_code/recovery_code)
    API->>DB: BEGIN IMMEDIATE -> UPDATE user_totp SET last_used_step=? WHERE last_used_step < ? (防重放)
    API-->>Admin: 200 OK (Access Token + Set-Cookie HttpOnly Refresh Token)
```

---

## 4. 核心架构专题详细设计

### 4.1 服务端优先（Server-First）多设备同步协议

1. **权威定序源**：服务端 SQLite 数据库是唯一事实源（Source of Truth）。每次领域实体（笔记、评论、思维导图、附件元数据、标签样式、快捷筛选、分享、用户偏好）变更，必须在**同一写事务**内写入 `sync_change_log` 并分配全局严格递增的 `seq`（`INTEGER PRIMARY KEY AUTOINCREMENT`）。
2. **多端同步生命周期（JSON 字段统一 `camelCase`，Query 参数 `snake_case`）**：
   - **增量拉取（Delta Pull）**：客户端本地记录 `lastSyncedSeq`，调用 `GET /api/v1/sync/changes?since_seq=<N>&limit=200` 获取变更事件流（`upsert` 携带当前实体或摘要引用，`delete` 携带 `entityType + entityId + deletedAt` 墓碑）。若 `since_seq` 早于服务端保留窗口，服务端返回 `410 SYNC_CURSOR_EXPIRED`，客户端触发全量分页基线重建并重置游标。
   - **SSE 实时唤醒（Push Wakeup）**：已认证客户端建立 `GET /api/v1/sync/events` SSE 长连接（支持 `Last-Event-ID` 断线续传与 25 秒心跳 `: ping`）。服务端仅向当前认证用户作用域推送轻量通知事件 `{"seq": 1043, "entityType": "note", "entityId": "0195...", "op": "upsert", "revision": 6, "actorDeviceId": "dev_..."}`（**不推送明文敏感内容**），唤醒客户端拉取变更。
   - **乐观锁与 `409 Conflict` 冲突保护（永不静默 LWW 覆盖）**：所有 `PUT` / `PATCH` / `DELETE` 写请求必须携带 `expectedRevision`（同时支持 HTTP `If-Match` 请求头）。服务端在 `BEGIN IMMEDIATE` 内校验 `WHERE id = ? AND owner_id = ? AND revision = ?`：
     - 匹配：递增 `revision = revision + 1`，更新实体并写入 `sync_change_log`；
     - 不匹配：立即回滚并返回 **`409 Conflict`**，错误信封 `error.code = "REVISION_CONFLICT"`、`error.details` 包含 `{ "expectedRevision": 4, "serverRevision": 5, "serverSnapshot": { ... } }`，由客户端展示双栏 Diff（**保留本地覆盖服务端 / 采纳服务端覆盖本地 / 另存为冲突副本**）。
   - **离线写队列与网络幂等**：客户端对每笔变更生成全局唯一 UUID 作为 `Idempotency-Key` 请求头（或 `clientMutationId`），由 `idempotency_records` 表去重 7 天内的重复提交（同 Key 不同请求体摘要返回 `409 ALREADY_EXISTS`）。
3. **思维导图与 `mindmap_note_links` 同步契约**：
   - `MindmapDocumentV1`（`layout` 枚举 `mindmap_balanced | logic_right | logic_left | org_down`；硬上限 `depth <= 32`、`nodes <= 2000`、`<= 2 MiB`）每次保存时，服务端在同一写事务中重建该 `mindmap_id` 对应的 `mindmap_note_links` 索引行，并写入 `sync_change_log(entity_type='mindmap')`；当被引用的笔记被软删/永久删除时，保留导图结构不变，仅在查询关联摘要时返回 `targetStatus: "deleted" | "archived"` 供前端优雅降级。

### 4.2 附件存储与可选分块 AEAD 静态加密架构（S8–S11）

1. **默认行为**：遵循 DEC-009 Q6，新实例默认 `encryption_enabled = false`，附件以明文保存在 `<data_dir>/attachments/<2-char-shard>/<attachment_id>.bin`，支持原生的零拷贝 `http.ServeContent` 与 `206 Partial Content` 视频拖动。
2. **管理员开关切换状态机**：
   - 管理员在设置中切换“开启/关闭附件静态加密”后，立即更新 `instance_settings['attachment_policy']` 并在 `attachment_encryption_jobs` 创建作业，后台 Worker 按批逐个处理存量附件。
   - **单文件原子替换铁律（`S9`）**：
     - 明文 → 密文：`encryption_state` 置为 `encrypting` → 流式读取原文件并核对 `plain_sha256` → 按 64 KiB 分块加密写入 `.enc.tmp` → `fsync` → 试解密校验哈希与 `plain_sha256` 一致 → 单事务更新 `attachments`（`encryption_state='encrypted'`, `storage_path`, `nonce_prefix`, `key_version`, `enc_size_bytes`）→ 原子 `rename` 覆盖 → 安全清理明文旧文件与磁盘衍生缩略图。
     - 密文 → 明文：对称执行 `decrypting -> plain` 原子迁移。
     - **崩溃自愈**：服务启动时扫描 `encryption_state IN ('encrypting', 'decrypting')` 的未决行，依据临时文件/原文件哈希自动重跑或安全回滚；过渡期读取路由根据单行 `encryption_state` 透明分发明文/解密流。
3. **64 KiB 分块 AEAD 文件格式（支持 HTTP `206 Range`）**：
   - 文件头固定 32 字节：`Magic("MOKKIENC", 8B) | FormatVer(uint16=1) | Flags(uint16=0) | ChunkSize(uint32=65536) | KeyVer(uint32) | NoncePrefix(8B) | Reserved(4B)`。
   - 数据块 `i`（`i = 0, 1, ...`）：每个明文块长度最大 `65536` 字节，加密输出密文 + 16 字节 GCM Tag（每块固定开销 16B，总长可由 `plain_size_bytes` 精确反推任意字节区间 `[start, end]` 对应的 chunk 索引 `[start/65536, end/65536]`）。
   - **Per-Chunk Nonce（12B）**：`NoncePrefix(8B) || BigEndianUint32(chunk_index)`（禁止跨附件复用 `NoncePrefix`，单附件上限 `2^32 * 64KiB = 256 TiB` 绝不溢出）。
   - **Per-Chunk AAD**：`attachment_id || "|" || owner_id || "|" || key_version || "|" || chunk_index || "|" || is_final(0/1)`，彻底防篡改、防截断、防块重排与跨附件/跨用户文件替换攻击（`S10`）。
   - **衍生缓存防泄密（`S11`）**：开启加密后禁止写入明文 `.thumbnail_cache` 到磁盘；缩略图实时按需在内存生成并以 `Cache-Control: private, no-store` 返回。
4. **流式媒体短期票据（`media-ticket`）安全边界**：
   - 针对 `<video>` / `<audio>` / `<img>` 原生标签无法自定义 `Authorization` 请求头且不能把几十 MB 媒体全量拉入 JS `Blob`（防 OOM）的痛点，前端先以主会话调用 `POST /api/v1/attachments/{attachmentId}/media-ticket` 换取 **15 分钟有效期、单 `attachmentId` + 单 `sessionId` 作用域的只读签名票据**（支持长音视频播放期间自动续签），再通过 `/api/v1/attachments/{attachmentId}/content?media_ticket=...` 发起原生 HTTP `206 Range` 播放。
   - 服务端强制校验：`media_ticket` 必须绑定原始 `session_id`（用户登出/改密/吊销会话/`token_version` 递增时即便在 TTL 内亦即时失效）、仅允许访问被授权的单个附件、所有响应强制注入 `Cache-Control: private, no-store` 与 `Referrer-Policy: no-referrer`，且服务端 HTTP 访问日志/错误中间件强制脱敏 `media_ticket=[REDACTED]`，严禁将长期 Access Token 或 PAT 放入 URL Query。

### 4.3 `old/mymemos` 隔离迁移引擎架构

1. **三件套零副作用快照**：严禁原地打开用户 `.db`（防止 WAL 模式下生成 `-shm` 污染源库）。Web 分片上传或受限本地路径接入时，将 `.db` + `-wal` + `-shm` 复制到 `<data_dir>/import_snapshots/<job_id>/`，记录源文件 SHA-256 并在任务结束核对原件哈希未变（`S16`）。
2. **列级自省与无损兼容**：由同一 SQLCipher 二进制开启不带密钥的只读连接读取副本，使用 `PRAGMA table_xinfo()` 兼容 `mymemos` v0.22–v0.28.1（及 `chouchou` 0.28.5）各代字段变体：
   - 分离 `memo_relation(type='COMMENT')` 的评论与顶层笔记；
   - 降级保留孤儿附件（`note_attachments` 不建关联但保留附件实体）；
   - 未知表（含 `chouchou` 15 张扩展表）、未知列与未识别 JSON 键全部脱敏后归档至 `legacy_import_extensions`；
   - 通过 `import_entity_map` 保证同一源库重复导入 100% 幂等跳过。

### 4.4 品牌衍生资源目录规范（基于 `mokkinote/app.png`）

- **唯一只读原图**：[app.png](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/app.png)（1254×1254 PNG，SHA-256 `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A`），永不覆盖、不直接做圆形硬裁切。
- **工程化衍生目录**：
  - `assets/branding/`：构建期图标生成脚本与来源清单（记录各衍生图标参数：≤48px Favicon 紧致裁切、Apple Touch `#FAF7F4` 实底、PWA Maskable 68% 安全区）。
  - `web/public/icons/`：构建输出目录（`favicon.ico`、`favicon-16x16.png`、`favicon-32x32.png`、`apple-touch-icon.png`、`pwa-192x192.png`、`pwa-512x512.png`、`pwa-maskable-512x512.png`、`logo-128.webp`）。

### 4.5 未来多端扩展预留架构（Windows / macOS / Android / iOS）

1. **统一身份与设备会话**：`/api/v1/auth/login` 接收可选 `device_name` 与 `client_type`（`web`/`pwa`/`windows`/`macos`/`android`/`ios`/`cli`），支持移动/桌面客户端选择 JSON Body 传递 Refresh Token（受系统 Keychain/DPAPI 保护）或 Web 端使用 `HttpOnly` Cookie，共用 `sessions` 撤销与设备管理视图。
2. **统一契约与离线能力**：所有客户端消费同一份 `/api/v1` OpenAPI 3.1 规范；移动端/桌面端原生壳未来可在本地使用各自平台的 SQLite/SQLCipher 缓存并通过 `sync_change_log.seq` + `expected_revision` 实现完全一致的离线编辑与 `409 Conflict` 对齐，**服务端无需任何协议重构**。
