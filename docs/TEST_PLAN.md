# MokkiNote（默栖）总体测试计划与验证规范 (`TEST_PLAN.md`)

- **文档版本**：v1.0 Cross-Reviewed（Phase 3 全员交叉评审定稿版，已与 `ARCHITECTURE.md`、`DATABASE_SPEC.md`、`API_SPEC.md`、`MIGRATION_SPEC.md`、`SECURITY.md`、`UI_DESIGN_SPEC.md`、`frontend-report.md` 100% 对齐）
- **编制角色**：测试工程师（`@qa`）主笔，技术架构师（`@architect`）、后端工程师（`@backend`）、前端工程师（`@frontend`）、UI/UX 设计师（`@ui-ux`）联合评审，项目经理（`@coordinator`）签批
- **适用范围**：MokkiNote（默栖）Phase 2 ~ Phase 6 全生命周期质量门禁、自动化测试套件开发、`old/mymemos` 数据迁移三层验证、安全红线审计与最终交付验收

---

## 1. 测试总体策略与十层验证金字塔（Testing Strategy & Pyramid）

### 1.1 核心质量铁律

1. **只读隔离铁律（Zero-Write on `old/*` & `app.png`）**：
   - `old/mymemos` 与 `old/chouchou` 为绝对只读参考区；任何测试脚本、夹具生成器或 CI 任务严禁读取后在原目录产生 `-shm`、锁文件或临时产物。
   - 原始品牌资产 `mokkinote/app.png` 锁定只读，每次测试门禁强制校验其 SHA-256 恒等于 `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A`。
2. **证据与诚实铁律（Evidence-Driven & Honest Reporting）**：
   - 任何测试用例必须具备确定性的自动化断言或留存可复现命令与日志回执；严禁把 Skip、Mock 或推测当作“已验证通过”。
   - 严格区分 **L1 合成夹具验证（`F1`~`F10`）**、**L2 用户无正文 `.schema` 指纹比对** 与 **L3 用户真库只读副本演练**：在 L3 完成前，所有报告必须如实标记“合成夹具 100% 通过 / 真库副本待演练”。
3. **先复制三件套、后只读打开（Snapshot-First Rule，DEC-007）**：
   - 鉴于 SQLite WAL 数据库即便以 `mode=ro` 打开也可能在所在目录生成 `-shm` 文件，所有迁移测试与生产迁移引擎必须**先将 `.db` + `.db-wal` + `.db-shm` 完整复制至 `t.TempDir()` 或受控隔离快照目录**，再对副本执行只读预检与读取，并在迁移前后校验原件 SHA-256 100% 不变。

### 1.2 十层测试验证金字塔

```mermaid
flowchart TD
    L10["L10: 裸机恢复与真库副本演练 (Bare-Metal Restore & L3 Real-DB Rehearsal)"]
    L9["L9: 三端响应式布局与无障碍降级测试 (Responsive & A11y Media Queries)"]
    L8["L8: Playwright 真实浏览器端到端测试 (Browser E2E & Multi-Device Sync)"]
    L7["L7: 前端组件与状态机测试 (Vitest: CodeMirror 6 / Mindmap / 409 Diff / Wizard)"]
    L6["L6: 故障注入与掉电恢复测试 (Fault Injection: Kill / IO Err / Disk Full / Corrupted Page)"]
    L5["L5: 并发竞态测试 (Go -race: 20x Bootstrap / TOTP CAS / Concurrent Sync / Attachment Toggle)"]
    L4["L4: 安全红线专项测试 (Security S1-S17 & SEC-01~SEC-12)"]
    L3["L3: mymemos 迁移闭环测试 (Migration F1-F10 Roundtrip & Reconciliation Report)"]
    L2["L2: 统一 REST API 与 SSE 契约测试 (/api/v1 OpenAPI & Idempotency & Cache-Control)"]
    L1["L1: 存储层与 SQLCipher 集成测试 (DDL / Foreign Keys / Page Encryption / Rekey / FTS)"]
    L0["L0: 纯逻辑单元测试 (Domain / Crypto AEAD / Markdown AST / Mindmap Tree DAG)"]

    L0 --> L1 --> L2 --> L3 --> L4 --> L5 --> L6 --> L7 --> L8 --> L9 --> L10
```

| 层级 | 测试类别 | 覆盖目标与关键对象 | 执行工具 / 框架 | 准出覆盖率 / 通过率要求 |
| :--- | :--- | :--- | :--- | :--- |
| **L0** | **纯逻辑单元测试 (Unit)** | Argon2id、TOTP/恢复码、64KB 分块 AEAD 加解密、Mindmap 树防环路与命令栈、Markdown 标签/双链 AST 提取、路径清洗、SSRF IP 判定 | Go `testing` (`testify/require`) + Vitest | 核心加密/迁移/导图纯算法覆盖率 **≥ 90%**，100% PASS |
| **L1** | **存储层与 SQLCipher 集成测试** | 独立规范化表 DDL（`notes`, `note_comments`, `mindmaps`, `attachments`, `sync_change_log` 等）、`PRAGMA foreign_keys = ON` 级联与约束、SQLCipher 页级密文校验、KEK/DEK、`PRAGMA rekey` | Go + SQLCipher CGO 驱动（真实临时文件库，禁用纯内存假替代） | 全部存储接口覆盖率 **≥ 85%**，100% PASS |
| **L2** | **API 契约与 SSE 集成测试** | `/api/v1/*` 全部端点状态码、错误信封、`If-Match` / `expected_revision` → `409 Conflict`、`Idempotency-Key`、`Cache-Control: private, no-store`、SSE `/api/v1/sync/events` | Go `httptest` + OpenAPI Schema 校验器 | `/api/v1/*` 端点契约覆盖率 **100%**，100% PASS |
| **L3** | **`mymemos` 迁移闭环测试** | `F1`~`F10` 十大合成旧库（`v0.22`~`v0.28.5`）完整迁移、孤儿清洗、路径归一化、未知表/列/JSON 归档、幂等重跑、完整性对账报告闭合 | Go Migration Test Harness + `F1`~`F10` Generator | `MIG-01` ~ `MIG-12` **100% PASS**，源库 SHA-256 零变化 |
| **L4** | **安全红线专项测试** | `SECURITY.md` S1–S17 全部条款（含 9 项 ★ 一票否决项）及 `SEC-01` ~ `SEC-12` 全向量攻击模拟 | Go Security Suite + Vitest Sanitize Suite | **100% PASS（0 豁免、0 Skip）** |
| **L5** | **并发与竞态测试 (`-race`)** | 20 并发管理员抢注、并发 TOTP 同码重放 CAS、多客户端并发写同一笔记/导图、附件加密迁移并发读取、SSE 广播并发订阅断开 | `CGO_ENABLED=1 go test -race ./...` | **0 Data Race 报告**，100% PASS |
| **L6** | **故障注入与崩溃恢复测试** | 附件加解密切换 7 步状态机每一步注入 I/O 错误/进程中止、迁移中途断电回滚、SQLCipher `rekey` 中断恢复、损坏 B-tree 页拦截 | 可注入 FaultFS / Failpoint Hook | 注入故障后 **0 损坏文件、0 半成品残留**，重试 100% 恢复 |
| **L7** | **前端组件与状态机测试** | CodeMirror 6 + 实时预览同步与 IME 保护、思维导图树节点操作与快捷键、5 步迁移向导状态机、`409 Conflict` 三选一 Diff 弹窗、`privateSessionSignal` 登出清内存 | Vitest + React Testing Library | 核心交互组件 100% PASS，**0 超时 Flake** |
| **L8** | **Playwright 浏览器 E2E 测试** | 首次管理员初始化 → 2FA 绑定 → 笔记/录音/附件 → 思维导图 → Web 端 `mymemos` 迁移 → 双浏览器上下文并发冲突解决 → 附件加密开启全流程 | Playwright (Chromium / WebKit / Firefox Viewport) | 核心用户旅程 E2E **100% PASS** |
| **L9** | **响应式布局与无障碍降级测试** | 6 大视口断点（360/390/768/1024/1280/1920px）零横向溢出、触控热区 `≥40×40px`、玻璃材质 4 大媒体查询降级与 WCAG AA 对比度 | Playwright Viewport Matrix + Computed Style 断言 | 6 大断点 & 4 类无障碍媒体查询 **100% PASS** |

---

## 2. CI 质量门禁规范（Continuous Integration & Gate Commands）

### 2.1 每次提交与每阶段准出必跑门禁清单

所有自动化门禁必须在沙箱或本地构建环境中真实执行并留存退出码与耗时记录：

| 门禁编号 | 门禁名称 | 标准执行命令（Windows PowerShell / Linux Bash 兼容） | 硬性通过阈值（Gate Criteria） |
| :--- | :--- | :--- | :--- |
| **GATE-00** | **Phase 4 M1 前置工具链与 SQLCipher CGO 就绪门禁** | `gcc --version` & `CGO_ENABLED=1 go env CGO_ENABLED` & 运行最小 SQLCipher + `-race` 探针测试 `CGO_ENABLED=1 go test -race -v ./store/cipher_smoke_test.go` | **进入业务编码前必过**：C 编译器（如 MSYS2 UCRT64 `mingw-w64-ucrt-x86_64-gcc`）可用；`PRAGMA cipher_version` 返回 SQLCipher 4.x 版本号；验证选定 Go SQLCipher 驱动与官方 SQLCipher 4 格式（`cipher_compatibility=4`, `kdf_iter=256000`, `HMAC_SHA512`）双向互读通过；落地 `.db` 前 16 字节非 `SQLite format 3\000`；`-race` 探针 `exit 0`。**严禁在缺失 CGO 时静默退回明文 SQLite 或跳过 `-race`！** |
| **GATE-01** | **`old/*` 绝对只读隔离校验** | `git --no-optional-locks -C old/mymemos status --porcelain` & `git --no-optional-locks -C old/chouchou status --porcelain` + 递归检查 `old/` 下无新增未跟踪文件 | 输出必须 **100% 为空**；若有任何修改或新增临时文件，直接判定构建失败 |
| **GATE-02** | **品牌图标 `app.png` 完整性断言** | `(Get-FileHash -Path "mokkinote\app.png" -Algorithm SHA256).Hash` | 必须严格等于 `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A` |
| **GATE-03** | **Git 敏感文件与密钥零泄漏扫描** | 检查 `git -C mokkinote status --porcelain` 与 `git diff --cached`：拦截 `*.db`, `*.sqlite*`, `*-wal`, `*-shm`, `*.key`, `*.pem`, `key-manifest*.json`, `.env*` 及高熵密钥/私钥正则 | **0 个数据库文件、0 个密钥文件、0 处硬编码密钥入仓**（对应 `SECURITY.md` ★ S17） |
| **GATE-04** | **后端静态检查与编译（含 SQLCipher CGO）** | `cd mokkinote && CGO_ENABLED=1 go vet ./... && CGO_ENABLED=1 go build ./cmd/mokkinote` | `exit 0`，0 编译错误，0 `go vet` 警告 |
| **GATE-05** | **后端全量单元/集成/迁移/安全测试 (`-race`)** | `cd mokkinote && CGO_ENABLED=1 go test -race -count=1 ./internal/... ./store/... ./server/... ./cmd/...` | `exit 0`，**0 Fail，0 Data Race**；禁止利用缓存跳过（强制 `-count=1`） |
| **GATE-06** | **前端类型检查、代码规范与生产构建（统一使用 `npm`）** | `cd mokkinote/web && npm run typecheck && npm run lint && npm run build` | `exit 0`（本机实测 `npm 11.20.0`），0 TypeScript 错误，0 Lint 错误，双语 i18n Key 100% 对齐，构建产物生成完整 `web/public/icons/` 衍生图标集 |
| **GATE-07** | **前端 Vitest 组件与安全测试** | `cd mokkinote/web && npm run test -- --run` | `exit 0`，**0 Fail，0 Timeout Flake**（单测试文件超时上限 ≤ 5000ms） |
| **GATE-08** | **Playwright 全链路 E2E 与响应式矩阵** | `cd mokkinote/web && npm run test:e2e` | `exit 0`，覆盖初始化、2FA、Markdown、思维导图、Web 迁移向导、多端 `409 Conflict` 及三端断点 |

### 2.2 0-Flake 与禁止假测试规范

- **严禁假跳过（No Silent Skip）**：任何涉及 SQLCipher、分块 AEAD、`F1`~`F10` 迁移、防并发抢注的 P0 测试用例**严禁使用 `t.Skip()` 或 `it.skip()`**。若因环境缺失 CGO 编译器导致无法运行，必须直接 Fail 并阻断门禁，直至环境就绪。
- **确定性时钟与随机源**：涉及 TOTP 时间步（30s 窗口）、分享链接过期时间（`expires_ts`）、限流冷却窗口（15 分钟）的测试，必须通过可注入时钟接口（`Clock` Interface）推进时间，**严禁在测试中使用 `time.Sleep` 等待真实分钟级超时**。
- **Windows 文件句柄显式释放**：在 Windows 环境下测试 SQLite / SQLCipher 备份、恢复、`rekey` 及附件原子 `rename` 时，必须在断言前显式调用 `db.Close()` / `file.Close()` 并验证句柄释放，防止因句柄泄漏掩盖生产级 `EBUSY` 缺陷。

---

## 3. 安全审查清单 1:1 可追踪测试映射表（`SECURITY.md` S1–S17 & `SEC-01`~`SEC-12`）

本节将 [SECURITY.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/SECURITY.md) 中全部 17 项强制安全条款（S1–S17，含 9 项 ★ 一票否决项）及 12 类通用 Web/API 安全威胁（`SEC-01`~`SEC-12`）逐一映射为可自动执行的测试用例 ID 与硬性断言。

### 3.1 `SECURITY.md` S1–S17 专项安全测试用例表

| 安全条款 (`SECURITY.md`) | 可追踪测试 ID | 测试层级 | Given / When / Then 可执行测试步骤与故障注入 | 硬性判定准则（Pass/Fail Criteria） |
| :--- | :--- | :--- | :--- | :--- |
| **★ S1 密钥与数据分离** | `TC-SEC-S01-A`<br>`TC-SEC-S01-B` | L1 + L4 | **A**: 初始化 SQLCipher 数据库并写入包含特定标记字符串 `MOKKI_SECRET_CANARY_99` 的笔记，关闭数据库后遍历数据库目录、备份目录与全部表记录。<br>**B**: 在密钥文件权限过宽（如 POSIX `0644`/`0777` 或 Windows 非受限 ACL）或将密钥文件置于数据库同一数据子目录时启动服务；注入错误触发日志输出。 | 1. 数据库内任何表（含 `instance_settings`）均不包含数据库主密钥/KEK；<br>2. 启动器检测到密钥与 DB 同目录或权限过宽时拒绝启动或发出高危阻断；<br>3. 捕获全部 `slog` 日志与 HTTP 错误响应，正则扫描密钥字节/十六进制/Base64 匹配数为 **0**。 |
| **★ S2 信封结构与 KDF 参数冻结** | `TC-SEC-S02-A`<br>`TC-SEC-S02-B` | L1 + L4 | **A**: 使用正确密钥创建 MokkiNote 数据库，关闭后直接用标准 `os.ReadFile` 读取 `.db` 文件前 4096 字节及全文件。<br>**B**: 使用不同 `kdf_iter`、`page_size` 或 `cipher_compatibility=3` 的连接参数尝试打开该数据库。 | 1. `.db` 文件前 16 字节**绝不等于** `"SQLite format 3\x00"`，且在全文件字节流中检索不到 `"MOKKI_SECRET_CANARY_99"` 或表名 `"notes"`（页级真加密生效）；<br>2. 参数不匹配时立即返回解密认证失败。 |
| **★ S3 失败关闭 (Fail-Closed)** | `TC-SEC-S03-A`<br>`TC-SEC-S03-B`<br>`TC-SEC-S03-C` | L1 + L4 | 针对已存在的加密数据库 `mokki.db`（记录事前 SHA-256）：<br>**A**: 不提供密钥启动服务；<br>**B**: 提供 32 字节错误密钥启动服务；<br>**C**: 提供格式非法的损坏密钥文件启动服务。 | 1. 三种场景下服务均在 `store.Open` / Preflight 阶段**立即终止并返回非零错误**；<br>2. **严禁回退为明文 SQLite 打开，严禁删除、截断、覆盖或新建空数据库**；<br>3. 失败退出后校验 `mokki.db` 的 SHA-256 与事前 **100% 一致**。 |
| **S4 密钥轮换 (`mokkinote keys rekey-db`)** | `TC-SEC-S04-A`<br>`TC-SEC-S04-B` | L1 + L6 | **A (正常轮换)**: 对含笔记、思维导图、附件元数据的加密库执行离线 `mokkinote keys rekey-db --db <path> --manifest <path>`（`DEK_V1` → `DEK_V2`）及轻量 `mokkinote keys rewrap-kek`。<br>**B (中断恢复)**: 在 `rekey-db` 副本替换前注入中断信号，验证原库可用性并重新执行 `mokkinote keys rekey-db`。 | 1. 轮换完成后：旧 `DEK_V1` 打开立即 Fail-Closed 拒绝；新 `DEK_V2` 打开成功，`PRAGMA cipher_integrity_check` 与 `PRAGMA integrity_check` 均为 `ok`，全量数据零丢失；<br>2. 中断场景下原 `DEK_V1` 数据库完好无损，重跑后收敛至 `DEK_V2`。 |
| **S5 加密备份** | `TC-SEC-S05-A` | L1 + L4 | 调用系统备份接口或 CLI 生成数据库备份文件 `backup.db` 及备份清单 `manifest.json`。 | 1. `backup.db` 文件头无 `"SQLite format 3\x00"`，无密钥时不可读；<br>2. `manifest.json` 仅包含 `key_id` / `key_fingerprint` / `schema_version` / `created_at`，**绝不含密钥明文**。 |
| **★ S6 丢失提示、恢复密钥裸机演练与 `rekey-db` 后恢复闭环** | `TC-SEC-S06-A`<br>`TC-SEC-S06-B`<br>`TC-SEC-S06-AFTER-REKEY` | L4 + L8 + L10 | **A (UI 强制确认与 HTTPS/Loopback 限制)**: 在非 HTTPS 且非 Loopback (`127.0.0.1`/`::1`) 环境下请求恢复密钥展示；在初始化向导未调用 `POST /api/v1/bootstrap/acknowledge-recovery` 确认前检查全局风险横幅。<br>**B (裸机恢复演练)**: 销毁原实例工作目录，在全新空白临时目录执行 `mokkinote keys recover --manifest <path> --recovery-key-stdin --new-master-key-file <path>` 恢复。<br>**`TC-SEC-S06-AFTER-REKEY` (`rekey-db` 后恢复密钥同步有效)**: 执行 `mokkinote keys rekey-db` 轮换数据库 `DEK_db`（测试默认生成新 `RecoveryKey` + 置 `recovery_ack_required=true`，以及 `--preserve-recovery-key` 从 stdin 传入旧 `RecoveryKey` 重封装两种模式），随后模拟 `KEK_master` 丢失，仅凭恢复密钥在裸机执行 `mokkinote keys recover` 解封轮换后的新数据库。 | 1. 非 HTTPS/非 Loopback 拒绝明文回显恢复密钥，未确认前全局强制置顶风险横幅；<br>2. 裸机恢复后，全部笔记、思维导图、评论、标签、加密附件 100% 解密可读且 `plain_sha256` 校验一致；<br>3. **`TC-SEC-S06-AFTER-REKEY` 硬性断言**：`rekey-db` 必须同步更新 `key-manifest.json` 中的 `recovery_wrapped_dek_db`，绝不允许出现“轮换后恢复密钥仍包裹旧 DEK 导致灾难恢复静默失效”！ |
| **S7 内存、临时文件与加密态 WAL/SHM** | `TC-SEC-S07-A` | L1 + L4 | 在 SQLCipher 数据库上执行大事务写入（产生活跃 `.db-wal` 与排序临时表），直接读取磁盘上的 `.db-wal` 字节并检查 `PRAGMA temp_store`。 | 1. 连接初始化强制确认 `PRAGMA temp_store = 2` (`MEMORY`)；<br>2. 活跃 `.db-wal` 文件中搜索不到刚写入的笔记明文 `"MOKKI_WAL_CANARY"`。 |
| **★ S8 附件加密细粒度状态机（默认关闭）** | `TC-SEC-S08-A`<br>`TC-SEC-S08-B` | L1 + L2 + L4 | **A**: 全新实例完成初始化后，查询全局存储设置并上传第 1 个图片附件 `plain.png`。<br>**B**: 管理员开启附件静态加密，上传第 2 个附件 `enc.png`，核查 `attachments` 表元数据字段。 | 1. **默认状态必须为 `attachment_encryption_enabled = false`**，`plain.png` 为 `encryption_state = 'plain'`，磁盘文件可直接识别 PNG 魔数；<br>2. 开启后 `enc.png` 为 `encryption_state = 'encrypted'`，记录非空 `key_version`、`plain_sha256`、`nonce_prefix`、`chunk_size_bytes=65536`，磁盘文件无 PNG 魔数。 |
| **★ S9 附件单文件原子替换、顺序冻结与作业互斥** | `TC-SEC-S09-A`<br>`TC-SEC-S09-B`<br>`TC-SEC-S09-C`<br>`TC-SEC-S09-D` | L4 + L6 | 构造含 20 个明文附件的实例，触发「关闭 → 开启」批量加密任务（及反向解密任务），严格验证冻结顺序（**写 `.tmp` + `fsync` → 试解密校验 `plain_sha256` → 原子 `rename` 至目标 `.enc` 并 `fsync(parent_dir)` → SQLite `COMMIT` 更新单行状态 → 删除旧源文件**）：<br>**A**: 写 `.tmp` 至一半时注入 `ENOSPC`，同时并发请求读取该处于 `encrypting` 态的附件；<br>**B**: `.tmp` 写完但试解密 `plain_sha256` 不匹配；<br>**C**: 在 `rename` 完成但 SQLite `COMMIT` 前、以及 `COMMIT` 完成但旧文件删除前分别注入进程崩溃（`kill`），重启后对全部 20 个附件发起下载并续跑任务；<br>**D (全局作业互斥 M5)**: 当 `attachment_encryption_jobs` 处于 `running` 时尝试启动 `mymemos` 迁移导入作业（`import_jobs`），以及反之当迁移作业 `running` 时尝试触发附件加密开关切换。 | 1. **A** 处于 `encrypting` 期间读取路由严格走原明文路径（`decrypting` 期间走原密文路径），`ENOSPC` 下原文件完好、`.tmp` 清理、状态回滚为 `plain`；<br>2. **B/C** 任一阶段崩溃重启后的混合过渡期，全部 20 个附件 100% 透明可读（0 损坏），续跑后全部收敛为 `encrypted` 且 `plain_sha256` 100% 一致；<br>3. **D** 两个作业并发触发时必须返回 **`409 OPERATION_IN_PROGRESS`**，严禁迁移导入与附件加密批量切换同时运行。 |
| **S10 分块 AEAD 防篡改与 HTTP `206 Range` 流式解密** | `TC-SEC-S10-A`<br>`TC-SEC-S10-B`<br>`TC-SEC-S10-C`<br>`TC-SEC-S10-D` | L0 + L2 + L4 | 针对已加密的 5MB 多分块音视频附件（64KB/chunk）：<br>**A (跨块 Range)**: 发送 `Range: bytes=60000-140000`（跨越 chunk 0, 1, 2 边界）；<br>**B (块重排/截断)**: 在磁盘上将密文文件的 chunk 1 与 chunk 2 字节互换，或截断末尾 chunk（破坏 `is_final` AAD）；<br>**C (跨附件互换)**: 在磁盘上将附件 U1 的密文文件覆盖到附件 U2 的路径；<br>**D (单比特翻转)**: 翻转密文任意 1 bit。 | 1. **A** 返回 `206 Partial Content`，响应体与原始明文 `[60000:140001]` 逐字节相等，且服务端仅解密涉及的 3 个 chunk（无需全文件加载内存）；<br>2. **B/C/D** 均因 AEAD Auth Tag 或 AAD（`attachment_uid \|\| owner_id \|\| chunk_index \|\| is_final`）校验失败而 **Fail-Closed 拒绝输出任何未验证明文**。 |
| **S11 衍生缓存防泄密与 SW 隔离** | `TC-SEC-S11-A`<br>`TC-SEC-S11-B` | L4 + L8 | **A**: 开启附件加密后，请求加密图片的 `?thumbnail=true` 缩略图，随后扫描服务端整个数据目录与系统临时目录。<br>**B**: 在浏览器端登录查看私有笔记与加密附件，随后调用退出登录（触发 `privateSessionSignal`），检查 `CacheStorage`、`localStorage`、`sessionStorage` 及内存 Query Cache。 | 1. 服务端磁盘上**0 个明文缩略图缓存文件落盘**（缩略图要么实时内存流式生成，要么与原图同等分块 AEAD 加密存储）；<br>2. 浏览器 Service Worker `CacheStorage` 中 **0 条 `/api/v1/*` 或私有附件缓存**；登出后内存缓存立即清空。 |
| **★ S12 首次初始化防并发抢注与 Setup Token** | `TC-SEC-S12-A`<br>`TC-SEC-S12-B`<br>`TC-SEC-S12-C` | L2 + L4 + L5 | 在全新空库实例上（服务端已生成一次性 `Setup Token`）：<br>**A**: 不携带或携带错误 `Setup Token` 调用 `POST /api/v1/bootstrap/init`；<br>**B**: 携带正确 `Setup Token`，使用 `sync.WaitGroup` 启动 **20 个并发协程**同时提交 `POST /api/v1/bootstrap/init`（用户名 `admin-0` ~ `admin-19`）；<br>**C**: 初始化成功后，再次调用 `/api/v1/bootstrap/init` 或公开注册接口。 | 1. **A** 返回 `401/403`，`users` 表行数为 0；<br>2. **B** 在 `-race` 下 20 个并发请求中**严格只有 1 个返回 `201 Created`**，其余 19 个返回 `409 Conflict` / `410 Gone`；查询数据库 `SELECT COUNT(*) FROM users` 恒为 **1**，`instance_bootstrap` 单例表锁定；<br>3. **C** 永久返回 `403/410`，`Setup Token` 立即失效。 |
| **S13 Argon2id 密码、会话/PAT 全量吊销与 `media-ticket` 长流式播放安全** | `TC-SEC-S13-A`<br>`TC-SEC-S13-B`<br>`TC-SEC-S13-C` | L1 + L2 + L4 | **A**: 检查数据库中存储的 `users.password_hash` 格式与参数（`t=3, m=64MiB, p=4`）。<br>**B**: 用户登录设备 1、设备 2 并创建 1 个 PAT，随后在设备 1 修改密码（或重置 2FA / 被管理员设为 `ARCHIVED`），用设备 2 的旧 AccessToken、旧 RefreshToken Cookie（及复用已轮换过的旧 RefreshToken）及旧 PAT 请求 `/api/v1/notes`。<br>**C (`media-ticket` 15 分钟播放续签与会话吊销)**: ① 用户 B 尝试为用户 A 的私有附件请求 `POST /api/v1/attachments/{id}/media-ticket`；② 用户 A 获签附件 Att-1 的 `mediaTicket`（TTL=15m，支持长音视频/录音跨时段 `206 Range` 拖动与自动续签）后，用其请求附件 Att-2 的 `/content`；③ 签发该票据的 `session_id` 调用 `/auth/logout` 登出（或用户改密 `token_version` 递增 / 推进时钟超过 15m）后，继续用该 `mediaTicket` 发起 `206 Range` 请求；④ 检查 `/content?media_ticket=...` 的响应头与服务端 Access Log。 | 1. `password_hash` 符合 `$argon2id$v=19$m=65536,t=3,p=4$...` 标准格式；<br>2. Refresh Cookie 含 `HttpOnly; SameSite=Lax; Path=/api/v1/auth`（HTTPS 下含 `Secure`）且配合 `Origin`/`X-Requested-With: MokkiNote` CSRF 校验；已轮换旧 RefreshToken 重放立即吊销整个会话族；改密/重置 2FA/归档后旧会话与旧 PAT 立即 `401`；<br>3. **`media-ticket` 四重断言**：① 跨用户签发返回 `403/404`；② 跨附件使用返回 `401/403`；③ 15m 内长音频/视频多次 Range 拖动顺畅不中断，但一旦所属 `session` 吊销或超 15m 立即返回 `401`；④ 响应头必含 `Cache-Control: private, no-store` 与 `Referrer-Policy: no-referrer`，且服务端日志中 `media_ticket=[REDACTED]` / `share_token=[REDACTED]` 被强制脱敏掩码。 |
| **S14 TOTP 2FA 事务级防重放、持久化限流与防伪造 XFF 恶意锁死** | `TC-SEC-S14-A`<br>`TC-SEC-S14-B`<br>`TC-SEC-S14-C`<br>`TC-SEC-S14-D`<br>`TC-SEC-S14-E` | L2 + L4 + L5 | **A (两步隔离与单次输错重试 M8)**: 开启 2FA 的用户提交正确账密获签 `challengeToken`；先输错 1 次 TOTP 码（未达 5 次阈值），再用同一 `challengeToken` 输入正确 TOTP 码。<br>**B (并发重放 CAS)**: 生成当前 30s 窗口合法 TOTP 码 `123456`，启动 **10 个并发协程**同时携带 `123456` 调用 `/api/v1/auth/2fa/verify`。<br>**C (恢复码单次消费)**: 使用恢复码 `R1` 登录成功后，再次并发提交 `R1`。<br>**D (持久化限流防重启绕过)**: 同一 `(IP, account)` 连续提交 5 次错误 TOTP 码触发 `429 RATE_LIMITED` 锁定，**重启后端服务实例**，立即尝试第 6 次提交。<br>**E (`TRUSTED_PROXIES` 防 XFF 伪造与防单管理员恶意全局锁死 M1/M2)**: ① 未配置 `TRUSTED_PROXIES` 时，攻击者从 IP_A 伪造 `X-Forwarded-For: 1.2.3.4` 连续输错 5 次密码/2FA；② 真实管理员从正常 IP_B 发起合法登录。 | 1. **A** 第一步返回 `428 TWO_FACTOR_REQUIRED` + `challengeToken`（不签发正式 Token）；单次输错 TOTP 返回 `401` 但不作废 `challengeToken`，紧接着输入正确 TOTP 码可成功登录（`challengeToken` 仅在验证成功、过期或触发 `429` 锁定时作废）；<br>2. **B** 数据库 `WHERE user_id = ? AND enabled = 1 AND last_used_step < ?` CAS 确保 10 并发仅 1 成功；<br>3. **C** 恢复码二次使用 100% 拒绝；<br>4. **D** 限流持久化于 `auth_rate_limits`，重启服务后该 `(IP, account)` 仍处于 `429` 锁定态；<br>5. **E** 未配置 `TRUSTED_PROXIES` 时忽略伪造的 `X-Forwarded-For`（仅取直连 `RemoteAddr` IP_A）；且 IP_A 的恶意爆破仅锁定 `(IP_A, admin)`，正常 IP_B 的管理员不会被永久锁死。 |
| **★ S15 单管理员锁死本地离线 CLI 兜底** | `TC-SEC-S15-A`<br>`TC-SEC-S15-B` | L1 + L4 | **A**: 尝试通过任何远程 HTTP API 传入特殊 Header 或参数绕过管理员 2FA 或重置管理员密码。<br>**B**: 在服务器本地命令行执行 `mokkinote admin reset-2fa --db <path> --manifest <path> --username <admin>`。 | 1. 远程 HTTP API 不存在任何未授权重置/绕过接口；<br>2. 本地 CLI 必须同时验证宿主机文件权限与有效 `KEK_master`（或 `RecoveryKey` 解封 `key-manifest.json`）后，方可原子重置管理员 `user_totp`、吊销该用户所有存量 `sessions` 与 `personal_access_tokens`，并写入不可抵赖的本地重置审计日志。 |
| **★ S16 永不原地打开旧库（三件套复制隔离）** | `TC-SEC-S16-A` | L3 + L4 | 准备处于 WAL 模式的源库目录 `src_dir/`（含 `memos_prod.db` + `memos_prod.db-wal`，故意不包含 `.db-shm`），记录 `src_dir/` 内所有文件列表、大小、`mtime` 与 SHA-256，甚至在 OS 层将 `src_dir/` 设为只读；执行 Dry-Run 预检与完整迁移。 | 1. 迁移全程在隔离临时目录操作副本，`src_dir/` 下**未生成 `.db-shm` 或任何新文件**；<br>2. `src_dir/` 原文件 SHA-256 100% 不变。 |
| **★ S17 Git 零敏感数据泄漏** | `TC-SEC-S17-A` | GATE-03 | 在工作区模拟创建 `test.db`, `a.sqlite-wal`, `master.key`, `.env.local`, `data/mokki.db`，运行 `git status --ignored -s`。 | 全部敏感后缀与目录均被 `.gitignore` 100% 命中忽略；测试套件所需的所有 `.db` 均在运行时于 `t.TempDir()` 动态合成，仓库内 `.db` 文件数量恒为 **0**。 |

---

### 3.2 通用 Web 与 API 安全测试用例表（`SEC-01` ~ `SEC-12`）

| 测试编号 | 威胁类别 | 关联测试用例 ID | 具体攻击载荷与验证点 | 预期安全断言 |
| :--- | :--- | :--- | :--- | :--- |
| **`SEC-01`** | **SQL 注入 (SQLi)** | `TC-SEC-01-SEARCH`<br>`TC-SEC-01-SORT`<br>`TC-SEC-01-MIG` | 1. 搜索词 `q="test' UNION SELECT password_hash FROM users--"`、`q="%_\"\\"`；<br>2. 排序参数 `sort="created_at DESC; DROP TABLE notes;--"`；<br>3. 迁移器导入含恶意表名 `` `evil"table;DROP` `` 和恶意列名 `col'1` 的特制 SQLite 旧库。 | 1. 搜索将其作为字面文本安全匹配，0 SQL 报错，0 越权数据；<br>2. 非白名单 `sort` 参数直接返回 `400 Bad Request`；<br>3. 迁移器标识符转义与参数化绑定正常归档未知表/列，目标库完好。 |
| **`SEC-02`** | **存储型/反射型 XSS 与 UI 伪装** | `TC-SEC-02-MD-HTML`<br>`TC-SEC-02-MD-STYLE`<br>`TC-SEC-02-MERMAID`<br>`TC-SEC-02-MINDMAP`<br>`TC-SEC-02-SVG` | 1. Markdown 正文含 `<script>window.__xss=1</script>`、`<img src=x onerror=alert(1)>`、`[x](javascript:alert(1))`、`[x](data:text/html,<script>alert(1)</script>)`；<br>2. Markdown 正文含 `<span style="position:fixed;inset:0;z-index:99999">fake login</span>`；<br>3. Mermaid 块含 `click A "javascript:alert(1)"` 或 HTML 标签注入；<br>4. 思维导图节点 `text`/`note` 及标签名含 `<svg onload=alert(1)>`；<br>5. 上传含 `<script>alert(1)</script>` 的 `exploit.svg` 并直接请求 `/api/v1/attachments/{uid}/content`。 | 1~4. 前端渲染 DOM 中 `<script>`、`onerror`、`style`、`javascript:`/`data:text/html` 100% 被剥离，`window.__xss` 为 `undefined`；思维导图节点以纯文本展示 `<svg onload=...>`；<br>5. `exploit.svg` 直链响应头强制包含 `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline';` 与 `X-Content-Type-Options: nosniff`。 |
| **`SEC-03`** | **CSRF、CORS 与开放重定向** | `TC-SEC-03-CSRF`<br>`TC-SEC-03-CORS`<br>`TC-SEC-03-REDIRECT` | 1. 跨站 Origin `https://attacker.example` 发起不带自定义 Bearer/CSRF Token 的 POST 请求；<br>2. 检查 `Origin: https://attacker.example` 时的 `Access-Control-Allow-Origin`；<br>3. 访问 `/login?redirect=//attacker.example`、`?redirect=https://attacker.example`、`?redirect=javascript:alert(1)`、`?redirect=/login`。 | 1. 跨站状态修改请求被 `403` 拦截；<br>2. 绝不反射未授权 `Origin`；<br>3. 所有外部/危险 `redirect` 全部回退为默认安全首页 `/`。 |
| **`SEC-04`** | **越权访问 (IDOR / BOLA / BFLA)** | `TC-SEC-04-NOTE`<br>`TC-SEC-04-MINDMAP`<br>`TC-SEC-04-SHARE`<br>`TC-SEC-04-ADMIN` | 1. 用户 B 读取/修改/删除用户 A 的 `PRIVATE` 笔记、思维导图、附件或快捷筛选；<br>2. 匿名用户持笔记 N1 的有效 `share_token`，请求 N1 下用户 B 评论所附带的私有附件，或请求已过期（`expires_at < now`）的 `share_token`；<br>3. 普通用户调用 `/api/v1/admin/*`（附件加密开关、数据迁移、系统设置）。 | 1. 跨用户访问全部返回 `403 Forbidden` 或 `404 Not Found`（防枚举）；<br>2. `share_token` 访问评论附件或过期分享链接返回 `401/403/404`；<br>3. 普通用户访问 `/api/v1/admin/*` 100% 返回 `403 Forbidden`。 |
| **`SEC-05`** | **路径穿越与 Zip Slip** | `TC-SEC-05-UPLOAD`<br>`TC-SEC-05-LOCAL-REF`<br>`TC-SEC-05-ZIPSLIP` | 1. 上传附件 `filename="../../etc/passwd"` 或 `..\boot.ini`；<br>2. 旧库 `attachment.reference` 设为 `../../../secret.key`、`C:\Windows\win.ini`、`\\10.0.0.1\share\a.png` 或指向外部敏感文件的符号链接（Symlink / Windows Junction）；<br>3. 上传含 `../../evil.sh` 条目的迁移附件包 `assets.zip`。 | 1. 上传文件名被清洗并重命名为服务端受控 UUID 存储路径；<br>2. 迁移器检测到 `reference` 解析后越出受管 `assets` 根目录、为 UNC 路径或为越界符号链接时，**一律拒绝读取该外部文件**，将其记为 `SECURITY_REJECTED_PATH` 写入迁移报告，外部哨兵文件 0 泄漏；<br>3. `assets.zip` 含路径穿越条目时立即中止解压并清理临时目录。 |
| **`SEC-06`** | **暴力破解与资源耗尽 (DoS)** | `TC-SEC-06-LOGIN-RL`<br>`TC-SEC-06-MINDMAP-DEPTH`<br>`TC-SEC-06-BODY-LIMIT` | 1. 同 IP / 同账号连续错误密码登录；<br>2. 提交树深超过 32 层（如 33 层）、节点总数超过 2,000 个（如 2,001 个）、单文档 JSON 超过 `2 MiB`、或包含节点环路（`A -> B -> A`）/重复 `nodeId` 的思维导图 JSON；<br>3. 向普通 JSON API 发送 50MB 请求体。 | 1. 触发 `429 RATE_LIMITED` 及 `Retry-After`；<br>2. 超出树深上限（`> 32` 层）/节点数上限（`> 2,000`）/体积上限（`> 2 MiB`）或存在环路的导图 JSON 在 Validator 层以 `400/422` 拒绝（与 `API_SPEC.md` §2.3 & `frontend-report.md` §7.3.1 完全对齐）；<br>3. 超限 JSON Body 直接返回 `413 PAYLOAD_TOO_LARGE`。 |
| **`SEC-07`** | **私有缓存隔离 (`no-store`)** | `TC-SEC-07-CACHE` | 依次请求 `/api/v1/notes`、`/api/v1/mindmaps`、`/api/v1/sync/changes`、`/api/v1/sync/events`、以及 `PRIVATE`/`PROTECTED`/未关联笔记附件的原文件、缩略图与 `206 Range` 响应。 | 所有上述响应的 HTTP Header 均强制包含 `Cache-Control: private, no-store`。 |
| **`SEC-08` ~ `SEC-10`** | **SQLCipher / 附件 AEAD / 首启防抢注** | 映射至 `TC-SEC-S01` ~ `TC-SEC-S12` | 详见 3.1 节 `TC-SEC-S01` ~ `TC-SEC-S12`。 | 详见 3.1 节。 |
| **`SEC-11`** | **多设备同步防篡改与跨租户隔离** | `TC-SEC-11-SYNC-SEQ`<br>`TC-SEC-11-SSE-ISOLATION` | 1. 客户端在更新请求中伪造 `expected_revision=9999` 或在 Body 中传入他人的 `owner_id` / `sync_seq`；<br>2. 用户 B 建立 `/api/v1/sync/events` SSE 连接，用户 A 创建/修改私有笔记与思维导图。 | 1. 服务端忽略客户端伪造的 `owner_id`/`sync_seq`，版本不匹配一律返回 `409 Conflict`；<br>2. 用户 B 的 SSE 流中**绝不收到**任何属于用户 A 的私有变更事件。 |
| **`SEC-12`** | **SSRF 服务端请求伪造防护** | `TC-SEC-12-NETGUARD` | 在链接元数据抓取或任何服务端出站 HTTP 客户端中传入：`http://example.com`（非 HTTPS，若策略强制 HTTPS）、`https://127.0.0.1`、`https://localhost`、`https://10.0.0.1`、`https://172.16.0.1`、`https://192.168.1.1`、`https://169.254.169.254/latest/meta-data/`、`https://[::1]`、`https://[fd00::1]`，以及模拟首次 DNS 解析返回公网 IP、拨号时 Rebind 到 `127.0.0.1` 的自定义 Resolver。 | 在 `net.Dialer.Control` 实际连接建立前拦截所有环回、私网、链路本地（云元数据）、IPv6 ULA 地址，**连接建立数为 0**。 |

---

## 4. `mymemos` 数据库兼容与迁移测试详细规范（`MIG-01` ~ `MIG-12` & `F1`~`F10`）

### 4.1 隔离合成夹具生成器规范（`F1` ~ `F10` Synthetic Fixture Generator）

为彻底消除对 `old/` 目录的任何写入风险，并在无真实 `.db` 样本时实现 100% 确定性的自动化回归，在 `mokkinote/internal/migration/testdata/fixturegen/`（或 `store/test/fixturegen`）中实现纯代码驱动的 SQLite 夹具生成器：

- **运行期隔离目录**：所有夹具仅在测试执行时于 `t.TempDir()` 下动态创建，测试结束由 Go 测试框架自动销毁。
- **跨驱动/同进程兼容验证**：夹具生成器使用标准明文 SQLite 创建模拟旧库文件（模拟真实的 `mymemos` 明文 SQLite 数据库），而目标库使用 MokkiNote 的 **SQLCipher 加密数据库**，从而端到端验证“同进程从明文 SQLite 旧库快照读取 → 转换写入 SQLCipher 加密新库”的真实生产路径！

| 夹具编号 | 文件名/目录结构特征 | Schema 版本与表特征 | 注入的精确测试数据集 | 绑定的迁移测试用例 ID |
| :--- | :--- | :--- | :--- | :--- |
| **`F1`** | `v0281_full/memos_prod.db` + `assets/` | `mymemos 0.28.1`（11 张表：`system_setting`, `user`, `user_setting`, `memo`, `memo_relation`, `attachment`, `idp`, `inbox`, `reaction`, `memo_share`, `user_identity`） | 3 个用户（Admin/User/Archived）；100 条主笔记（含 GFM 任务、代码块、KaTeX、Mermaid、Location、`pinned`、`PUBLIC`/`PROTECTED`/`PRIVATE`、`NORMAL`/`ARCHIVED`、多级 `#tag/sub`）；20 条 `REFERENCE` 双链；15 条 `COMMENT` 评论笔记（附带评论反应与评论附件）；10 个 `DATABASE` Blob 附件；10 个 `LOCAL` 文件附件（含 PNG/MP3 录音/MP4/SVG）；2 个 `S3` 附件；2 个 `EXTERNAL` 附件；1 组 Live Photo (`motion_media`)；`TAGS` 含配色与 `blur_content=true`；`SHORTCUTS`；`TWO_FACTOR`；`memo_share`（1 未过期 + 1 已过期）；`reaction` (`content_id="memos/<uid>"`)；`inbox` | `TC-MIG-01-NOTES`<br>`TC-MIG-01-COMMENTS`<br>`TC-MIG-01-ATTACH`<br>`TC-MIG-01-SETTINGS`<br>`TC-MIG-08-IDEMPOTENT`<br>`TC-MIG-10-ACCOUNTS`<br>`TC-MIG-11-E2E`<br>`TC-MIG-12-REPORT` |
| **`F2`** | `v0275_no_identity/memos_prod.db` | `mymemos 0.27.5`（10 张表，无 `user_identity`） | `BASIC.schemaVersion="0.27.5"` + 核心用户、笔记、评论、附件、分享数据 | `TC-MIG-02-V0275` |
| **`F3`** | `v0262_with_activity/memos_prod.db` | `mymemos 0.26.2`（无 `STORAGE` 设置、无 `idp.uid`、保留 `activity` 表、`inbox.message` 存 `activityId`、无 `memo_share`） | `BASIC.schemaVersion="0.26.2"` + `activity(type='MEMO_COMMENT')` 与旧格式 `inbox` | `TC-MIG-02-V0262` |
| **`F4`** | `v0250_resource_host/memos_prod.db` | `mymemos 0.25.x`（表名为 `resource`、存在 `memo_organizer` 表存 `pinned`、`user.role='HOST'`） | `BASIC.schemaVersion="0.25.3"` + `HOST` 用户 + `memo_organizer(pinned=1)` + `resource` 附件 | `TC-MIG-02-V0250` |
| **`F5`** | `v0285_chouchou/chouchou.db` | `chouchou 0.28.5`（26 张表：11 张基线表 + `crypto_key*`, `ai_credential`, `niannian_*`, `ledger_*`, `user_theme`, `theme_asset`） | 核心笔记 + 念念会话与未确认草稿图片 + 加密账本记录 + 主题背景图片附件（`AttachmentPayload.theme_image`） | `TC-MIG-02-CHOUCHOU0285` |
| **`F6`** | `edge_cases/` (`zero.db`, `not_sqlite.db`, `empty_schema.db`, `huge_memo.db`) | 0 字节文件 / 伪造文本文件 / `0.28.1` 空表 / 含 5MB 单条 Markdown 笔记 + 50MB 流式附件 | 边界与空值数据集 | `TC-MIG-03-EMPTY-EDGE` |
| **`F7`** | `missing_assets/memos_prod.db` + `assets/` | `mymemos 0.28.1`（重点测试 `attachment_service.go:458-470` 历史路径缺陷） | 10 个 `LOCAL` 附件：① 3 个磁盘文件缺失；② 1 个磁盘文件 0 字节（DB `size=2048`）；③ 2 个 `reference` 为 Windows 反斜杠 `assets\1700_a.png`；④ 2 个 `reference` 为旧 Linux 服务器绝对路径 `/var/opt/memos/assets/1700_b.png` 与旧 Windows 绝对路径 `D:\memos\data\assets\1700_c.png`（对应的文件实际位于上传的 `assets/` 根下）；⑤ 2 个企图路径穿越 `../../secret.txt` | `TC-MIG-04-MISSING-PATHS` |
| **`F8`** | `dirty_orphans/memos_prod.db` & `corrupted_btree.db` | `mymemos 0.28.1` (`_pragma=foreign_keys(0)`) + 损坏页副本 | ① 孤儿附件 `attachment.memo_id = 99999`（memo 不存在，但 `blob` 有真实图片数据）；② 孤儿 `memo_relation(memo_id=88888, related_memo_id=1)`；③ 孤儿 `reaction(content_id="memos/non-existent")`；④ 孤儿 `memo.creator_id = 77777`（user 不存在）；⑤ 损坏的 `memo.payload = "{malformed_json"`；⑥ 非法 `created_ts = -100`；⑦ `corrupted_btree.db` 篡改中部数据库页使 `PRAGMA integrity_check` 失败 | `TC-MIG-05-ORPHANS`<br>`TC-MIG-05-CORRUPTED` |
| **`F9`** | `custom_extended/memos_prod.db` | `mymemos 0.28.1` + 用户/Claude 自定义修改（脱离标准 `BASELINE`） | ① `memo` 表通过 `ALTER TABLE` 新增未知列 `custom_summary TEXT`、`mood_score INT`；② 列顺序与 `LATEST.sql` 不同且遗留 `migration_history` 表；③ 新增未知表 `custom_ai_logs(id INT, prompt TEXT)`；④ `memo.payload` JSON 含未知键 `{"claudeCustomField":"preserved_val","extraTags":["a"]}` | `TC-MIG-06-UNKNOWN-EXT` |
| **`F10`** | `wal_uncheckpointed/my memos #backup%25 (2026).db` + `.db-wal` + `.db-shm` | `mymemos 0.28.1`（WAL 模式未 checkpoint，文件名含空格、`#`、`%`、括号） | 主 `.db` 含 10 条旧笔记；随后开启事务写入 15 条新笔记与 5 个新附件且保持连接未 checkpoint（使这 15 条笔记仅存在于 `.db-wal` 中）；同时构造一组“`.db` 文件头偏移 18-19 为 `0x02` (WAL) 但故意缺失 `.db-wal` 文件”的残缺样本 | `TC-MIG-07-WAL-SNAPSHOT`<br>`TC-MIG-07-MISSING-WAL` |

---

### 4.2 迁移测试用例可执行断言清单（`TC-MIG-01` ~ `TC-MIG-12`）

| 测试用例 ID | 对应矩阵项 | 核心验证断言（Given / When / Then） |
| :--- | :--- | :--- |
| **`TC-MIG-01-NOTES`** | `MIG-01-01` | 导入 `F1` 后，查询 MokkiNote `notes`、`tags`、`note_tags` 表：100 条主笔记的正文 UTF-8 字节、原始 UID 映射、`created_at`/`updated_at`、`is_pinned`、`visibility`、`status`（NORMAL/ARCHIVED）、`location` 经纬度与标签树 100% 相等。 |
| **`TC-MIG-01-COMMENTS`** | `MIG-01-02` | 导入 `F1` 后：① 15 条旧库评论全部进入 `note_comments` 表并正确关联父笔记，**顶层 `notes` 表中绝不包含这 15 条评论**（计数严格为 100 而非 115）；② 20 条 `REFERENCE` 双链全部进入 `note_links` 表；③ 挂在评论上的附件与 `reaction` 关系完整保留。 |
| **`TC-MIG-01-ATTACH`** | `MIG-01-03` | 分别在「目标库附件加密 = 关闭」与「目标库附件加密 = 开启」两种模式下导入 `F1`：① 10 个 `DATABASE` Blob 附件与 10 个 `LOCAL` 附件全部转入 MokkiNote 受管附件存储，通过 API 读取出的二进制 SHA-256 与 `F1` 原始字节 **100% 一致**；② `S3` 与 `EXTERNAL` 附件元数据（脱敏 `access_key_secret` 后）及 Live Photo `motion_media` 编组完整保留。 |
| **`TC-MIG-01-SETTINGS`** | `MIG-01-04` | 导入 `F1` 后：`tag_styles` 表完整还原 `system_setting.TAGS` 的背景色与 `blur_content` 防窥模糊标志；`saved_filters` 还原 `SHORTCUTS`；`note_reactions` 准确解析 `"memos/<uid>"` 并绑定到新 `note_id`；`note_shares` 按 `DEC-009 Q7` **默认以禁用态（`is_active = false`）导入**（若向导显式勾选保留激活则仅未过期分享生效）。 |
| **`TC-MIG-02-V0275`**<br>**`TC-MIG-02-V0262`**<br>**`TC-MIG-02-V0250`** | `MIG-02-01`<br>`MIG-02-02` | 依次导入 `F2` (`0.27.5`)、`F3` (`0.26.2`)、`F4` (`0.25.3`)：迁移器无需外部升级容器，直接通过 `PRAGMA table_xinfo()` 自省识别 `resource` 旧表名、`memo_organizer.pinned`、`user.role='HOST'` 及 `activity` 表，100% 成功导入全部笔记、评论与附件。 |
| **`TC-MIG-02-CHOUCHOU0285`** | `MIG-02-03` | 导入 `F5` (`chouchou 0.28.5`)：① 绝不因存在 15 张扩展表而报错阻断；② 核心 11 张表数据 100% 正常导入，且自动识别并过滤 `theme_asset` 背景图与未确认的 `niannian_session_image`，防止污染用户普通笔记附件列表；③ `niannian_*`、`ledger_*`、`user_theme` 等扩展表数据被 100% 无损归档至 `legacy_import_extensions` 表并在报告中列出。 |
| **`TC-MIG-03-EMPTY-EDGE`** | `MIG-03-01` | 导入 `F6`：① 0 字节文件与非 SQLite 文件在 Dry-Run 预检阶段即返回 `400 INVALID_SQLITE_DATABASE`；② 空表库成功完成（导入 0 条，0 报错）；③ 5MB 笔记与 50MB 附件流式导入成功，Go 堆内存增量 `< 64MB`。 |
| **`TC-MIG-04-MISSING-PATHS`** | `MIG-04-01` | 导入 `F7`：① 正常文件、Windows `\` 路径文件、以及旧服务器绝对路径 `/var/opt/memos/assets/1700_b.png` / `D:\memos\data\assets\1700_c.png`（安全剥离前缀回退匹配到 `assets/1700_b.png`）全部成功导入；② 3 个缺失磁盘文件与 1 个大小不符文件不中断迁移，其 `attachments` 记录标记为 `blob_status = 'missing_blob'`，在对账报告 `missingAttachments[]` / `warnings[]` 中精确列出；③ 2 个 `../../secret.txt` 路径穿越条目被安全拦截并记入 `rejected_security_items[]`。 |
| **`TC-MIG-05-ORPHANS`**<br>**`TC-MIG-05-CORRUPTED`** | `MIG-05-01`<br>`MIG-05-02` | 导入 `F8`：① 孤儿附件（`memo_id=99999`）自动解除无效外键转为独立未关联附件（文件字节 100% 保留）；② 孤儿 `creator_id=77777` 的笔记自动归集至目标管理员并在 `legacy_import_extensions` 记录原 `creator_id`；③ 孤儿 `memo_relation`/`reaction` 与坏 JSON `payload` 原文全部归档至 `legacy_import_extensions`，笔记正文正常导入；④ 目标库 `PRAGMA foreign_key_check` 返回 **0 行**；⑤ `corrupted_btree.db` 在预检 `PRAGMA integrity_check` 阶段被准确拦截。 |
| **`TC-MIG-06-UNKNOWN-EXT`** | `MIG-06-01` | 导入 `F9`：① 尽管 `memo` 表列顺序不同、含未知列 `custom_summary`/`mood_score`、含 `migration_history` 表及未知表 `custom_ai_logs`，预检与迁移 **100% 成功通过**；② 查询 `legacy_import_extensions` 表，可精确读回每条笔记的 `custom_summary`、`mood_score`、JSON 差集键 `"claudeCustomField"` 以及 `custom_ai_logs` 表的完整行数据。 |
| **`TC-MIG-07-WAL-SNAPSHOT`**<br>**`TC-MIG-07-MISSING-WAL`** | `MIG-07-01` | 导入 `F10`：① 迁移器复制 `.db`+`.db-wal`+`.db-shm` 三件套到隔离目录后打开，仅存在于 `.db-wal` 中的 15 条最新笔记与 5 个新附件 **100% 被导入**；② 源目录下 `.db`、`.db-wal`、`.db-shm` 的 SHA-256 在迁移前后 **100% 相等**；③ 当传入文件头含 WAL 标志（offset 18-19 == `0x02`）但缺失 `.db-wal` 文件的样本时，Dry-Run 预检必须返回 `WAL_SIDECAR_MISSING_WARNING` 高危告警，未显式强制确认前阻止盲目导入。 |
| **`TC-MIG-08-IDEMPOTENT`** | `MIG-08-01` | 对 `F1` 连续执行第 1 次导入 → 在 MokkiNote 中修改已导入笔记 N1 的正文并新建原生笔记 N_NEW → 对 `F1`（追加 2 条新旧笔记 N101, N102）执行第 2 次导入：① 目标库无任何重复笔记、重复评论或重复附件；② N1 在 MokkiNote 中的新修改与 N_NEW **绝不被旧库旧内容覆盖**；③ N101, N102 被精准增量导入；④ 对账报告显示 `skipped_idempotent_count = 100, imported_count = 2`。 |
| **`TC-MIG-09-ROLLBACK`** | `MIG-09-01` | 在导入 `F1` 写完 10 个附件 staging 文件、尚未提交数据库事务时注入数据库写入失败或 Context 取消：① 数据库 `notes`/`attachments` 表无任何脏记录残留；② `<attachments_staging>/<job_id>/` 临时目录被 100% 清理；③ 故障解除后重试同一导入任务 100% 成功。 |
| **`TC-MIG-10-ACCOUNTS`** | `MIG-10-01` | 验证 `DEC-009 Q7` 账号映射策略：① 旧库所有 `REFRESH_TOKENS`、`PERSONAL_ACCESS_TOKENS`、`password_hash`、`BASIC.secretKey` 及明文 AI/S3/SMTP 密钥 **0 条迁入生效表**；② 测试“全部归集至当前管理员”与“创建锁定态受限用户”两种模式，当前管理员的登录态与凭据不受任何影响。 |
| **`TC-MIG-11-E2E`** | `MIG-11-01` | 迁移完成后通过 HTTP API / 浏览器执行冒烟闭环：列表分页读取旧笔记 → 全文搜索旧笔记中文/英文关键词 → 按 `#tag/sub` 筛选 → 查看/展开 `blur_content` 防窥笔记 → 查看旧双链与旧评论 → 使用 CodeMirror 6 编辑旧笔记并保存（`revision` 升至 2）→ 将旧笔记关联至新建思维导图节点 → 下载/Range 播放旧附件 → 开启附件静态加密后再读取旧附件 → 模拟设备 B 通过 `/api/v1/sync/changes?since_seq=0` 拉取全量迁移数据。全部步骤 100% 成功。 |
| **`TC-MIG-12-REPORT`** | `MIG-12-01` | 校验导出的 JSON 与 Markdown《迁移完整性对账报告》：① 逐表校验 `source_count == imported_count + skipped_idempotent_count + quarantined_orphan_count` 恒等式；② 校验笔记正文聚合哈希与附件逐文件 `content_sha256` 清单；③ 敏感词扫描确保报告中 **0 处泄露密码哈希、密钥、Token 或私有笔记全文**。 |

---

### 4.3 L2 无正文 `.schema` 比对与 L3 真库副本演练规程（Production Gate）

1. **L2 阶段（用户提供无正文 `.schema` 指纹比对）**：
   - 用户可在生产机执行只读命令导出不含任何业务数据的结构指纹：
     ```sql
     sqlite3 -readonly memos_prod.db "SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY type, name;"
     sqlite3 -readonly memos_prod.db "SELECT name, json_extract(value, '$.schemaVersion') FROM system_setting WHERE name='BASIC';"
     sqlite3 -readonly memos_prod.db "SELECT storage_type, COUNT(*) FROM attachment GROUP BY storage_type;"
     ```
   - QA 将用户返回的真实 DDL 指纹直接转化为 `F11-user-production-schema` 合成夹具并跑通全套 `TC-MIG-*`。
2. **L3 阶段（Phase 5 真库只读副本演练 Checklist）**：
   - [ ] **Step 1**：确认生产 `mymemos` 停写或通过 `sqlite3 memos_prod.db ".backup 'memos_copy.db'"` 获取一致性快照及配套 `assets/` 只读副本，放入 `.gitignore` 忽略的外部隔离路径。
   - [ ] **Step 2**：计算并记录 `memos_copy.db` 及 `assets/` 的事前 SHA-256 指纹。
   - [ ] **Step 3**：在 MokkiNote Web 迁移向导中执行 Dry-Run 预检，核查识别出的版本、表行数、未知字段与孤儿记录预览是否符合预期。
   - [ ] **Step 4**：执行正式迁移并下载《迁移完整性对账报告》，确认 `failed_count == 0` 且恒等式 100% 闭合。
   - [ ] **Step 5**：复核 `memos_copy.db` 事后 SHA-256 与 Step 2 100% 一致；执行 `TC-MIG-11-E2E` 端到端读写搜与附件抽检。

---

## 5. 核心功能、思维导图、多设备同步与 UI 响应式测试矩阵

### 5.1 现代化 Markdown 编辑器测试矩阵（`TC-NOTE-*`）

| 测试用例 ID | 测试场景 | 输入与交互动作 | 预期验收结果 |
| :--- | :--- | :--- | :--- |
| `TC-NOTE-01` | **CodeMirror 6 源码与实时分栏预览同步** | 在桌面端开启分栏模式（Split View），输入 H1~H6 标题、GFM 表格、任务列表 `- [ ] task`、围栏代码块（含 `midnight` 等深色主题）、数学公式 `$$E=mc^2$$`、Mermaid `flowchart TD`、`#多级/标签`、`[[双链笔记]]`。 | 1. 实时预览区在 debounce 窗口内准确渲染 GFM、KaTeX 与 Mermaid，代码块在所有深色色板（含 `midnight`）下均正确应用暗色高亮；<br>2. 源码区与预览区滚动条按行号锚点平滑同步；<br>3. 预览区直接点击任务列表复选框可反向更新 Markdown 源码 `- [x] task` 并持久化。 |
| `TC-NOTE-02` | **中文 IME 组合输入与快捷键保护** | 在中文拼音输入法 `compositionstart` ~ `compositionend` 组合态下按 `Enter`、`Space`、`Escape`、`Backspace` 或触发标签自动补全 `/` 斜杠菜单。 | 组合输入期间**绝不误触发**表单提交、弹窗关闭或截断拼音候选词；`compositionend` 后状态同步准确。 |
| `TC-NOTE-03` | **粘贴/拖拽附件与纯录音附件** | 1. 在编辑器粘贴剪贴板截图或拖拽多个文件（含上传失败模拟）；<br>2. 使用录音面板录制一段 WebM/MP3 纯音频附件并插入笔记。 | 1. 上传期间插入临时占位符 `![Uploading filename...]()`, 成功后原子替换为正式附件引用，失败时保留重试/移除按钮且不破坏正文；<br>2. 录音附件可直接在笔记卡片内流式播放与拖动进度（HTTP `206 Range`）。 |
| `TC-NOTE-04` | **标签配色与防窥模糊（`blurContent`）** | 为标签 `#secret/diary` 配置自定义配色与 `blur_content = true`，在笔记流、搜索结果页与详情页查看含该标签的笔记。 | 笔记正文与附件预览默认施加高斯模糊遮罩（且 DOM 不泄露未遮罩态缩略图视觉），点击“显示内容”开关后清晰展示，再次点击恢复模糊。 |

### 5.2 传统层级式思维导图测试矩阵（`TC-MM-*`）

| 测试用例 ID | 测试场景 | 输入与交互动作 | 预期验收结果 |
| :--- | :--- | :--- | :--- |
| `TC-MM-01` | **Mindmap Tree JSON Schema v1 持久化与 CRUD** | 创建独立思维导图文档，验证中心主题（Root）+ 4 层分支节点（含稳定 UUID `nodeId`、`text`、`note`、`collapsed`、`style`、`linkedNoteIds[]`、`children[]`）的保存与重新加载。 | 1. 服务端严格校验 `schemaVersion == 1` 与单根节点树结构；<br>2. 保存后刷新页面，所有节点层级、兄弟顺序、折叠状态、节点备注与关联笔记 ID 100% 精确还原。 |
| `TC-MM-02` | **节点键盘快捷键与命令栈（Undo / Redo）** | 选中节点后依次按：`Tab`（新增子节点）→ 输入文本 → `Enter`（新增同级节点）→ `Ctrl/Cmd+Z`（撤销）→ `Ctrl/Cmd+Shift+Z`（重做）→ `Space`（折叠/展开分支）→ `Delete`（删除子树）。 | 1. 快捷键响应准确，编辑态与导航态焦点互不冲突；<br>2. 连续 20 步 Undo/Redo 状态树与操作前 100% 一致；<br>3. 删除含 10 个后代节点的父节点时，子树被完整移除，不留孤儿节点。 |
| `TC-MM-03` | **拖拽重组层级与防环路（Cycle Detection）** | 1. 将节点 C 从父节点 A 拖拽至父节点 B 的第 2 个位置；<br>2. **异常操作**：尝试将祖先节点 A 拖拽成为其自身子孙节点 C 的子节点；<br>3. **恶意 API 调用**：直接向 `PATCH /api/v1/mindmaps/{mindmapId}` 提交含循环引用或重复 `nodeId` 的 JSON。 | 1. 合法跨分支拖拽后，父子归属与同级 `children` 顺序立即更新并自动重新布局；<br>2. UI 拖拽祖先到后代节点时高亮禁止投放且树结构不变；<br>3. 后端 API 对重复 `nodeId`、环路、超限深度直接返回 `400/422`。 |
| `TC-MM-04` | **导图节点与普通笔记双向关联及降级** | 1. 在思维导图节点 N 上绑定笔记 Note-1 与 Note-2；<br>2. 在 Note-1 详情页查看“关联的思维导图”；<br>3. 将 Note-2 归档或彻底删除后，重新打开该思维导图。 | 1. 导图节点显示关联笔记徽章，点击可在侧边抽屉快速预览/跳转 Note-1；<br>2. Note-1 详情页反向显示该思维导图及对应节点路径；<br>3. Note-2 被删除后，导图打开不报错崩溃，失效引用自动清理或优雅显示“原笔记已删除”。 |
| `TC-MM-05` | **移动端大纲树编辑与导出接口契约** | 1. 在 `<640px` 手机视口打开思维导图，切换“层级大纲树编辑”与“画布缩放浏览”；<br>2. 调用导出接口导出为 Markdown 层级大纲、标准 JSON、SVG/PNG。 | 1. 手机端大纲树可通过确定性按钮完成增删改、缩进升降级与折叠，画布支持双指/按钮缩放平移与一键居中（Fit View）；<br>2. 导出 Markdown 大纲与导图树层级 1:1 对应。 |

### 5.3 多设备同步与并发冲突保护测试矩阵（`TC-SYNC-*`）

| 测试用例 ID | 测试场景 | 输入与交互动作 | 预期验收结果 |
| :--- | :--- | :--- | :--- |
| `TC-SYNC-01` | **`sync_seq` 增量拉取与 SSE 实时唤醒** | 设备 A 与设备 B 同时在线（当前游标 `sync_seq = 10`）；设备 A 新建笔记、修改思维导图、删除另一条笔记（产生软删除墓碑 `op='DELETE'`）。 | 1. `sync_change_log` 单调递增至 `13`；<br>2. 设备 B 收到 `/api/v1/sync/events` SSE 通知后调用 `/api/v1/sync/changes?since_seq=10`，准确拿到 3 条增量变更（含删除墓碑），UI 列表在 `< 2s` 内自动同步且已删笔记从设备 B 消失。 |
| `TC-SYNC-02` | **乐观锁 `409 Conflict` 检测与三选一冲突解决（零静默覆盖）** | 设备 A 与设备 B 同时读取笔记 M（`revision = 3`，正文 `"Hello"`）：<br>1. 设备 A 修改为 `"Hello from A"` 并携带 `expected_revision = 3` 提交 → 成功（服务端升至 `revision = 4`）；<br>2. 设备 B 修改为 `"Hello from B"` 并携带过期的 `expected_revision = 3` 提交。 | 1. 设备 B 的请求**绝不静默覆盖设备 A 的内容**，服务端必须返回 **`409 Conflict`**，并在响应体中附带服务端当前最新快照（`revision = 4, content = "Hello from A"`）；<br>2. 设备 B 弹出并排 Diff 冲突解决弹窗，分别测试三种用户选择：<br>   - **选项 1（保留本地版本）**：以 `expected_revision = 4` 强制提交 `"Hello from B"`，升至 `revision = 5`；<br>   - **选项 2（采纳服务端版本）**：放弃本地草稿，对齐为 `"Hello from A"` (`revision = 4`)；<br>   - **选项 3（另存为冲突副本）**：主笔记保持 `"Hello from A"` (`revision = 4`)，同时原子新建一条标题带 `[冲突副本]` 的独立笔记保存 `"Hello from B"`，**两边数据 100% 零丢失**！ |
| `TC-SYNC-03` | **思维导图并发修改冲突保护** | 设备 A 与设备 B 基于同一思维导图（`revision = 2`）并发修改不同分支并先后提交。 | 后提交者同样触发 `409 Conflict`，支持“保留本地导图 / 采纳服务端导图 / 另存为新思维导图副本”，绝不因部分节点覆盖导致 JSON 树结构损坏。 |
| `TC-SYNC-04` | **离线断网感知、重连对账与幂等写 (`Idempotency-Key`)** | 1. 客户端携带 `Idempotency-Key: mut-001` 创建笔记，模拟网络超时导致客户端未收到响应并重发同一 `mut-001` 请求；<br>2. 设备 A 断网期间编辑本地草稿，同时设备 B 在线更新了该笔记；设备 A 恢复网络。 | 1. 相同 `Idempotency-Key` 重发严格返回首次创建的同一条笔记，**绝不产生重复笔记**；<br>2. 设备 A 恢复网络后先通过 `/sync/changes` 发现远端 `revision` 已前进，立即提示冲突对比，严禁后台自动静默回写覆盖设备 B 的更新。 |
| `TC-SYNC-05` | **同步游标过期重置 (`410 SYNC_CURSOR_EXPIRED`)** | 模拟长期离线设备携带早于服务端 `sync_change_log` 90 天保留窗口的 `since_seq = 5`（当前服务端最小保留 `min_retained_seq = 500`）请求 `GET /api/v1/sync/changes?since_seq=5`。 | 1. 服务端返回 HTTP `410 Gone` 及机器错误码 `SYNC_CURSOR_EXPIRED`；<br>2. 前端 `SyncEngine` 捕获 `410` 后自动清空过期本地游标与陈旧缓存，触发受控全量基线拉取并重置 `lastSyncSeq` 为当前服务端 `latestSeq`，同时对本地未提交的 dirty 草稿保留冲突比对保护。 |

### 5.4 三端响应式断点、磨砂玻璃主题与无障碍降级测试矩阵（`TC-UI-*`）

| 测试用例 ID | 测试场景 | 视口断点 / 媒体查询条件 | 预期验收结果 |
| :--- | :--- | :--- | :--- |
| `TC-UI-01` | **六大视口断点自适应与零横向溢出** | Playwright 依次设置视口：<br>- Mobile: `360×800`, `390×844`<br>- Tablet: `768×1024`, `1024×768`<br>- Desktop: `1280×800`, `1920×1080`<br>遍历 7 大核心页面（App Shell、笔记流、Markdown 编辑器、思维导图、附件库、初始化/2FA、Web 迁移向导）。 | 1. 所有页面在 6 个断点下 `document.documentElement.scrollWidth <= window.innerWidth`（**0 横向意外滚动条**）；<br>2. `<640px` 侧栏收起为底部导航/抽屉，编辑器聚焦时自动隐藏全局 Bottom TabBar 并激活软键盘吸底工具条；`640–1023px` 与 `≥1024px` 禁止双侧栏同时挤压主内容区；<br>3. 所有交互按钮与输入控件热区尺寸 `>= 40×40px`；`<meta name="viewport">` **不含 `user-scalable=no`**。 |
| `TC-UI-02` | **三维正交主题系统（外观 × 材质 × 6+1 色板）** | 切换外观（`light` / `dark` / `system`）× 材质（`glass` 磨砂玻璃 / `solid` 纯净实体）× 色板（`mokki` 默认灰绿暖桃 + `ocean` / `forest` / `sakura` / `sunset` / `lavender` / `midnight`）。 | 1. `<html data-appearance data-material data-palette>` 属性切换零白屏闪烁，CSS 变量即时生效并持久化至用户偏好；<br>2. L2 正文阅读卡片在 `glass` 模式下保持高不透明度（浅色 `≥88%`、深色 `≥84%`），正文与背景对比度恒 **≥ 4.5:1（WCAG AA）**（所有 7 套色板浅/深双态均满足 AA）。 |
| `TC-UI-03` | **四大无障碍媒体查询自动降级** | 在 Playwright 中依次开启仿真媒体特性：<br>1. `prefers-reduced-transparency: reduce`<br>2. `prefers-contrast: more`<br>3. `forced-colors: active`<br>4. `prefers-reduced-motion: reduce` | 1. `reduced-transparency` 下 L1–L3 所有玻璃层自动关闭 `backdrop-filter: blur()` 并切换为 100% 不透明实色背景；<br>2. `prefers-contrast: more` 与 `forced-colors: active` 下边框加粗为清晰实线，文字对比度提升至 `≥ 7:1`；<br>3. `reduced-motion` 下所有过渡动画时长降为 `0ms`；<br>4. 全键盘 `Tab` 导航所有控件均具备清晰 `:focus-visible` 焦点环。 |
| `TC-UI-04` | **品牌图标 `app.png` 衍生资产核验** | 检查 `web/public/icons/` 构建产物中的 Favicon (`16/32/48px`)、Apple Touch Icon (`180×180`)、PWA Icons (`192/512px` 含 `maskable` 66% 安全区) 及 Web UI Logo。 | 1. 源图 `mokkinote/app.png` SHA-256 100% 未变；<br>2. 所有衍生图标均为完整 PNG/ICO/WebP，**0 处对 `app.png` 使用圆形硬裁切**；Apple Touch Icon 与 Maskable Icon 带温润奶霜实底 `#FAF7F4`。 |

### 5.5 前端自动化测试稳定钩子规范（`data-testid` Contract，与 `@frontend` / `@ui-ux` 锁定）

为确保 Vitest 与 Playwright E2E 测试不因文案国际化（`zh-Hans`/`en`）或样式微调而脆弱断裂，前端组件必须提供以下稳定 `data-testid` 属性：

| 功能模块 | 关键 DOM 元素 | 标准 `data-testid` 值 |
| :--- | :--- | :--- |
| **首次初始化向导** | Setup Token 输入框 / 管理员用户名 / 密码 / 恢复密钥确认复选框 / 提交按钮 | `setup-token-input`, `setup-username-input`, `setup-password-input`, `setup-recovery-ack-checkbox`, `setup-submit-btn` |
| **登录与 2FA** | 账密登录表单 / 6 位 OTP 分格输入容器 / 切换恢复码按钮 / 限流冷却提示横幅 | `auth-login-form`, `auth-otp-input-group`, `auth-use-recovery-btn`, `auth-rate-limit-banner` |
| **App Shell & 主题** | 左侧主导航轨 / 手机底部 TabBar / 同步状态胶囊 / 主题三维切换器 | `app-sidebar-nav`, `app-mobile-tabbar`, `sync-status-pill`, `theme-appearance-select`, `theme-material-select`, `theme-palette-select` |
| **笔记与 Markdown** | CodeMirror 编辑器容器 / 实时预览面板 / 视图三态切换 / 移动端吸底工具条 / 防窥模糊遮罩卡 | `editor-cm-surface`, `editor-preview-pane`, `editor-mode-toggle`, `editor-mobile-toolbar`, `note-blur-guard` |
| **传统层级思维导图** | 导图画布容器 / 手机大纲树容器 / 模式切换钮 / 节点元素 / 关联笔记徽章 / 导出菜单 | `mindmap-canvas`, `mindmap-outline-tree`, `mindmap-view-switch`, `mindmap-node-{nodeId}`, `mindmap-node-links-badge`, `mindmap-export-menu` |
| **附件与静态加密** | 附件卡片 / 加密状态微标 / 管理员加密开关 / 加密迁移进度条 | `attachment-card-{id}`, `attachment-enc-badge`, `admin-encryption-toggle`, `admin-encryption-progress` |
| **Web 迁移向导** | 5 步向导容器 / WAL 缺失高危警告弹窗 / 账号映射表 / 旧分享默认禁用开关 / 完整性对账报告看板 / 导出报告按钮 | `migration-wizard-step-{1..5}`, `migration-wal-warning-modal`, `migration-user-mapping-table`, `migration-share-policy-toggle`, `migration-report-summary`, `migration-export-report-btn` |
| **`409` 冲突弹窗** | 冲突解决模态框 / 本地 vs 服务端 Diff 区 / 保留本地按钮 / 采纳服务端按钮 / 另存冲突副本按钮（默认主推） | `conflict-modal`, `conflict-diff-viewer`, `conflict-keep-local-btn`, `conflict-accept-server-btn`, `conflict-save-copy-btn` |

---

## 6. 性能与可靠性量化基线（Performance & Reliability Baselines）

所有性能与资源基准测试均在 SQLCipher 开启状态下实测，作为 Phase 5 验收的量化指标：

| 指标编号 | 性能 / 可靠性维度 | 测试负载条件 | 硬性量化合格阈值（Target SLA） |
| :--- | :--- | :--- | :--- |
| **PERF-01** | **万条笔记分页列表与全文检索延迟** | SQLCipher 数据库内预置 **10,000 条笔记**（平均每条 1KB Markdown + 3 个标签）：<br>① 首页游标分页拉取（20 条/页）；<br>② 关键词全文检索 + 标签组合过滤。 | ① 游标分页 P95 响应延迟 **≤ 50ms**；<br>② 全文检索 + 标签过滤 P95 响应延迟 **≤ 150ms**。 |
| **PERF-02** | **传统层级思维导图渲染与交互性能** | 加载一张含 **500 个节点**（深度 6 层）的思维导图，执行画布缩放平移、节点折叠/展开、新增子节点与自动重布局。 | 首次加载与布局计算耗时 **≤ 300ms**；新增/折叠节点重布局耗时 **≤ 50ms**，画布平移缩放无长任务阻塞（Main-thread blocking task `< 100ms`）。 |
| **PERF-03** | **大体积附件分块 AEAD 流式加解密内存上限** | 开启附件静态加密，上传并通过 HTTP `206 Range` 随机分段读取一个 **200MB** 的视频附件（64KB 分块 AEAD）。 | 全程流式处理（O(chunk_size) 内存缓冲），单次上传或 Range 下载引起的 Go 进程堆内存（Heap In-Use）增量峰值 **≤ 32MB**（严禁整文件读入内存）。 |
| **PERF-04** | **`mymemos` 批量迁移吞吐率与内存水位** | 导入含 **2,000 条笔记 + 200 个附件（共 500MB）** 的合成旧库。 | 完整迁移 + SHA-256 对账报告生成总耗时 **≤ 60s**；迁移过程服务端内存增量峰值 **≤ 128MB**。 |
| **PERF-05** | **多设备增量同步延迟** | 100 条增量变更记录（`sync_change_log`）通过 `/api/v1/sync/changes?since_seq=...` 拉取。 | P95 响应延迟 **≤ 40ms**；SSE 变更事件从写事务提交到客户端接收延迟 **≤ 500ms**。 |

---

## 7. 测试交付物清单与阶段追踪矩阵

| 交付阶段 | 规定交付文档 / 测试资产 | 责任 Agent | 关联验收门禁 |
| :--- | :--- | :--- | :--- |
| **Phase 1** | [qa-report.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/reports/qa-report.md)（旧项目测试审计、脆弱点、功能与迁移初版矩阵） | `@qa` | 已完成（Commit `1d2d39b`） |
| **Phase 2** | [TEST_PLAN.md](file:///c:/Users/auzasr/Documents/Projects/MokkiNote%20Project/mokkinote/docs/TEST_PLAN.md)（本文件：十层金字塔、CI 门禁、S1–S17 & `MIG-01`~`12` 可追踪测试 ID 映射） | `@qa` 主笔，全员评审 | Phase 2 设计冻结门禁 |
| **Phase 3** | 交叉评审意见、合成夹具生成器 `F1`~`F10` 代码、SQLCipher/AEAD/Migration/Security 后端测试套件 | `@qa` & `@backend` | `GATE-01` ~ `GATE-05` 100% 绿灯 |
| **Phase 4** | 前端 Vitest 测试套件（CodeMirror 6、思维导图树操作、迁移向导状态机、`409` 冲突弹窗） | `@qa` & `@frontend` | `GATE-06` ~ `GATE-07` 100% 绿灯 |
| **Phase 5** | Playwright E2E 与响应式/无障碍测试套件、`TEST_REPORT.md`、`SECURITY_AUDIT.md`、裸机恢复与真库演练回执 | `@qa` 主导，全员配合 | `GATE-01` ~ `GATE-08` 全绿 + L3 演练或诚实边界声明 |
| **Phase 6** | 最终回归复核、`ACCEPTANCE.md` 逐项签收表 | `@coordinator` & `@qa` | 16 项最终交付物 100% 闭合 |


---

## 8. Phase 3 跨角色交叉评审结论与契约对齐表（QA Sign-Off）

经 `@qa` 对 `ARCHITECTURE.md`、`DATABASE_SPEC.md`、`API_SPEC.md`、`MIGRATION_SPEC.md`、`SECURITY.md`、`UI_DESIGN_SPEC.md` 及 `frontend-report.md`（第 7 节）进行逐字交叉核验，确认全部设计文档满足可测试性、安全闭环与数据迁移零丢失要求：

| 交叉核验项 | 关联设计文档 | QA 终审结论与已锁定的统一契约 |
| :--- | :--- | :--- |
| **1. `SECURITY.md` S1–S17 闭环核验** | `SECURITY.md` / `DATABASE_SPEC.md` / `TEST_PLAN.md` | **100% 闭合**：全部 17 项条款（含 9 项 ★ 一票否决项）均已映射至 `TC-SEC-S01` ~ `TC-SEC-S17`。 |
| **2. `media-ticket` 音视频 Range 流安全** | `API_SPEC.md` §2.4 / `SECURITY.md` §4.2 / `TC-SEC-S13-C` | **已补强四重测试断言**：120s 短效、单附件 + 单会话绑定（会话登出/改密即刻失效）、强制 `Cache-Control: private, no-store` 与 `Referrer-Policy: no-referrer`、服务端日志自动脱敏 `?media_ticket=[REDACTED]`。 |
| **3. `attachments.blob_status` 与 `import_jobs.status` 枚举统一** | `DATABASE_SPEC.md` / `API_SPEC.md` / `MIGRATION_SPEC.md` | `attachments.blob_status` 显式列锁定为 `('ready', 'missing_blob', 'external')`；`import_jobs.status` 锁定为 10 态全集 `('created', 'uploading', 'snapshotted', 'preflight_ok', 'preflight_failed', 'running', 'completed', 'failed', 'rolled_back', 'cancelled')`。 |
| **4. JSON 命名风格、`409` 信封与 `410` 同步游标过期** | `API_SPEC.md` / `ARCHITECTURE.md` / `frontend-report.md` | 全局 JSON 响应体统一采用 **`camelCase`**（`expectedRevision`, `serverRevision`, `serverSnapshot`），Query 参数采用 `snake_case`（`since_seq`）；`410 SYNC_CURSOR_EXPIRED` 已纳入 `TC-SYNC-05`。 |
| **5. 思维导图 `MindmapDocumentV1` 容量与布局枚举** | `API_SPEC.md` / `DATABASE_SPEC.md` / `frontend-report.md` | 容量上限统一锁定为 `MAX_DEPTH = 32`、`MAX_NODES = 2000`、`<= 2 MiB`（`TC-SEC-06-MINDMAP-DEPTH` 已对齐）；布局枚举统一覆盖左右均衡、向右逻辑、向左逻辑、向下组织图。 |
| **6. Windows CGO / `-race` 与 `npm` 工具链门禁** | `ARCHITECTURE.md` §2.1 / `TEST_PLAN.md` §2.1 | 前端构建与测试命令统一锁定为本机已有的 **`npm`**；后端新增 **`GATE-00` 前置工具链门禁**，强制在 Phase 4 M1 验证 C 编译器（MSYS2 `mingw-w64-ucrt-x86_64-gcc`）、SQLCipher 4 页级加密与 `go test -race`，严禁静默降级或跳过。 |
| **7. 衍生图标路径与 PWA Maskable 安全区** | `ARCHITECTURE.md` / `UI_DESIGN_SPEC.md` / `frontend-report.md` | 统一产出至 `web/public/icons/`，Maskable 安全区统一为 `66%` 中心圆 + `#FAF7F4` 暖奶霜实底（`TC-UI-04` 已锁定）。 |

**QA 准出签批结论**：**PASS（具备提交用户审批并进入 Phase 4 的完整质量与安全可测性条件）**。
