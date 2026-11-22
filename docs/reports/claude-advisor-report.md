# MokkiNote（默栖）初期治理、总规划与验收标准审查报告

- 作者：planner-advisor（初期规划顾问，临时协作，仅限 Phase 0–1 规划审查）
- 日期：2026-11-22
- 状态：v0.1 草案，待 @coordinator 汇总进 Phase 1 用户确认包
- 写入范围：仅本文件。对 `old/mymemos`、`old/chouchou` 只做了只读查阅（`git log`、`git merge-base --is-ancestor`、目录列表、读取 README/AGENTS/SECURITY/`docs/operations/sqlite-upgrade.md`）。

---

## 0. 核查事实与对规划有影响的新发现

| # | 事实 | 证据（实际执行/读取） | 规划影响 |
|---|------|------|------|
| F1 | **chouchou 是 mymemos 的直系后代**：mymemos HEAD `dd55dba4`（品牌图标）及 `9ca7c0e1`（2FA 修复）都是 chouchou HEAD `94404d06` 的祖先。两者提交数分别为 4559 和 4610 | `git -C old/chouchou merge-base --is-ancestor dd55dba4 HEAD` → exit 0；`git log --oneline \| Measure-Object` | 两者"分歧"实为**单向超集**：chouchou = mymemos + 后续增量。功能对比应按"mymemos 基线 + chouchou 增量"来做，不要当成两个平行产品 |
| F2 | 两个仓库的 `store/migration/sqlite/` 都有 0.2–0.28 共 27 个版本目录；chouchou 的 `0.28/` 下新增 `00__user_identity`、`01__crypto_keys`、`02__niannian`、`03__ledger`、`04__theme_assets` | `Get-ChildItem …\store\migration\sqlite` | 真实部署库应位于 mymemos 的 schema 线上；chouchou 的 0.28 增量**有可能从未在生产落地**（见 F3） |
| F3 | chouchou 文档自己承认："The owner's deployed Claude-modified database and its attachment files have not been inspected or tested"，生产 copy 门禁仍为 **pending** | `old/chouchou/docs/operations/sqlite-upgrade.md` | 用户真实数据 = 一份**定制过、schema 未知**的 mymemos 线 SQLite 库。这正是本项目最大的风险（R1） |
| F4 | chouchou 已经有一套成熟的只读预检思路：`mode=ro` 预检、精确结构匹配 BASIC marker、拒绝自定义表/半迁移、WAL/SHM 警示、"先备份→副本升级→独立恢复"三段门禁 | 同上 | 可作为**需求参考**（不复制代码），直接转化为 MokkiNote 迁移验收条款 |
| F5 | `mode=ro` 打开 WAL 库**仍可能创建 `-shm` 文件**，不是字节级零副作用 | 同上，原文明确说明 | 旧库只读快照**必须先复制到隔离目录再打开**，不能直接对用户原始文件执行 `mode=ro` |
| F6 | chouchou 的账本（ledger）、AI 凭据采用"库外 master key + 库内 wrapped DEK"信封加密，支持 rewrap 轮换 | `old/chouchou/SECURITY.md`、提交 `794d425a`、`ce2fe84b` | 如果用户要求保留账本数据，迁移时**必须持有对应 master 配置**，否则密文不可恢复（R4） |
| F7 | chouchou 的 Windows 客户端是**仅在线**模式（不存离线私有数据、不排队写入） | `old/chouchou/SECURITY.md`、提交 `e18b4c5f` | 与 MokkiNote "多设备同步与冲突保护"有本质区别，必须明确 MokkiNote 是否支持离线编辑（D6） |
| F8 | mymemos 定制项：2FA（TOTP + 恢复码，默认关闭）、AI 写作助手（SSE 流式、netguard SSRF 防护、管理员配置）、6 套主题、品牌图标；它移除了 MCP server | `git -C old/mymemos log --oneline -n 40` | 2FA 恢复码的哈希格式、AI 配置的存储位置都属于迁移映射范围 |
| F9 | chouchou 增量：Niannian AI 日记（多模态会话/草稿/图片）、加密账本、SSO 身份关联、提及 @memo、快速语音输入、标签模糊、私有背景图主题、Windows 在线客户端、密钥轮换 | `git log` 及 `old/chouchou/docs/plans/*` 目录名 | 这些都要用户逐项决策是否保留（D3） |
| F10 | `mokkinote/` 目前只有 `LICENSE`、未提交的 `app.png`，没有 `docs/`、`.gitignore` | 目录列表 | Phase 0 准出前必须先建好 `.gitignore`，并加上敏感文件拦截（见 §3.6） |

> [!IMPORTANT]
> F1 和 F3 一起改变了"chouchou 与 mymemos 分歧取舍"这个问题的性质：要回答的不是"二选一"，而是"**在 mymemos 基线之上，chouchou 的哪些增量进入 MokkiNote 范围**"。数据兼容的第一目标仍然是 mymemos 线的真实部署库。

---

## 1. 阶段门禁与执行蓝图（Phase 0 ~ Phase 6）

### 1.1 总原则
1. **先审计、后设计、再开发、最后验收**。上一阶段的准出条件没有全部满足，下一阶段不得开始写入性工作（只读调研不受此限）。
2. **门禁由 coordinator 判定，用户批准**。涉及数据、安全或删减功能的门禁，必须拿到用户明确确认（留下书面记录：写进 `DECISIONS.md`）。
3. **证据优先**：每一项准出条件都要附可复现的命令、测试报告路径或评审记录，"应该没问题"不算证据。
4. **双人原则**：每份交付物都必须有"主笔 ≠ 评审"，安全与迁移相关的交付物至少需要 2 个评审方（其中一个必须是 qa）。

### 1.2 阶段总表

| 阶段 | 目标 | 输入 | 核心交付 | 交叉评审 | 硬性准出条件（全部满足） |
|---|---|---|---|---|---|
| **P0 环境与隔离** | 建立工作区与红线 | 用户需求、`app.png`、两个旧仓库 | 目录布局、`.gitignore`、只读隔离约定 | qa 复核隔离 | ① `old/*` 的 `git status` 干净，且记录 HEAD（mymemos `dd55dba4`、chouchou `94404d06`）；② `mokkinote/.gitignore` 已拦截 `*.db *.sqlite* *-wal *-shm *.key .env* fixtures/real/ data/`；③ `app.png` 的 SHA-256 已记录，作为品牌基线；④ 首次提交前用 `git status` 人工核对，确认不含任何旧库或数据文件 |
| **P1 审计与需求框架** | 摸清旧系统与用户真实需求 | P0 产物、旧源码 | 5 份 Agent 审计报告 + 本报告；功能对照表；初版风险登记册；**用户决策包** | 各报告交叉阅读：architect↔backend（schema）、frontend↔ui-ux（功能/IA）、qa 审查全部"未验证范围"标注 | ① mymemos 全部表/字段/迁移版本已清点，并附源码路径；② 功能清单覆盖率 100%，每项都有分类（保留/重构/删除建议/待确认）；③ "已从源码确认"和"需真库验证"两类内容分开列；④ **§4.2 决策项 D1–D10 全部得到用户书面答复**；⑤ 真库样例的获取方式已确定（D1） |
| **P2 设计** | 冻结可实现的设计 | P1 决策 | 16 份核心文档中的设计类文档（见 §2）达到 v1.0；ADR；**安全审查清单 §3 全部勾选** | architect 主审，backend/frontend 实现可行性评审，qa 可测性评审，ui-ux 体验评审 | ① 数据模型、API、同步协议、迁移方案、安全设计均冻结为 v1.0；② §3 清单每一项都有"设计条款 + 测试 ID"；③ 迁移映射覆盖 mymemos 每一个字段（包括 `payload`/`setting` JSON 内部键），无法映射的字段一律无损归档；④ 用户批准设计稿（UI 关键页 + 迁移向导流程） |
| **P3 基础设施与骨架** | 可构建、可测试的空壳 | P2 文档 | 仓库骨架、CI、SQLCipher 集成冒烟、密钥加载、首次管理员初始化、审计日志框架 | qa 验证 CI 门禁；architect 审查依赖 | ① CI 包含 lint、单元测试、密钥/敏感文件扫描（gitleaks 或同类工具）、依赖许可证检查；② 用错误的密钥打开数据库时**失败关闭**（fail closed），有测试证明；③ 首次初始化的并发抢注测试通过（§3.3） |
| **P4 功能开发** | 按里程碑交付功能 | P3 骨架 | 笔记/标签/附件/搜索 → Markdown 编辑器 → 思维导图 → 2FA → 同步 → 附件加密开关 → 迁移引擎与向导 | 每个 PR：主笔以外 1 名 Agent 评审；安全/迁移 PR 需要 qa + architect 双评审 | 每个里程碑：① 对应 `ACCEPTANCE_CRITERIA` 条目通过；② 新增代码有测试；③ 未修改 `old/*`；④ 文档同步更新（§2.3） |
| **P5 集成验收与迁移演练** | 用真实数据证明兼容 | P4 成品 + 真库副本 | 迁移演练报告、安全测试报告、性能与响应式报告 | qa 主导，全体 Agent 参与，用户 UAT | ① **真库副本**完成"备份→迁移→值级比对→独立恢复"全流程（§4 R1）；② `PRAGMA integrity_check=ok`，`cipher_integrity_check` 无输出，`foreign_key_check` 无行；③ 附件逐个比对 SHA-256，全部一致；④ 重复导入是幂等的，中断后可以恢复或回滚；⑤ 不存在 Critical/High 级别的安全缺陷 |
| **P6 发布** | 可运维地交付 | P5 报告 | `RELEASE_NOTES.md`、部署/备份/恢复手册、密钥托管确认单 | coordinator + qa 签核，用户最终批准 | ① 用户已经完成密钥备份确认（双份离线保存）；② 在发布产物上回归测试通过；③ 回滚方案演练成功；④ 发布产物与 Git 历史中零敏感数据（扫描报告附后） |

### 1.3 阶段间强制回退规则
- P2 设计阶段发现 P1 结论有误（例如真库中出现未知表）→ 回到 P1 补审计，相应设计门禁重新开启。
- P5 真库演练失败 → 只阻塞**生产迁移**，不阻塞本地功能开发（参考 chouchou 的做法）；但 P6 不得开始。

---

## 2. 16 份核心文档体系与所有权矩阵

> [!WARNING]
> 简报只给了首尾两份文档（`PROJECT_SPEC.md` 至 `RELEASE_NOTES.md`），我没有看到用户规定的完整清单。下表是按职责完整覆盖提出的**建议清单**。如果用户原始清单的文件名不同，请 coordinator 按"职责列"一一对应替换，所有权规则保持不变。

### 2.1 矩阵

| # | 文件 | 职责 | 主笔 | 评审 | 冻结阶段 |
|---|---|---|---|---|---|
| 1 | `PROJECT_SPEC.md` | 愿景、范围（In/Out）、术语、阶段计划、约束（仅 SQLite+SQLCipher，非 Memos 分支） | coordinator | architect, qa | P1 末 |
| 2 | `REQUIREMENTS.md` | 功能/非功能需求，带唯一 ID（`REQ-xxx`），标注来源（mymemos/chouchou/新增）与优先级 | coordinator | frontend, backend, qa | P1 末 |
| 3 | `FEATURE_INVENTORY.md` | 旧功能对照表及处置（保留/重构/删除/待确认），每次删除都要关联用户批准记录 | frontend | backend, ui-ux, coordinator | P1 末 |
| 4 | `ARCHITECTURE.md` | 组件、部署拓扑、技术选型（附 ADR 链接）、多端预留 | architect | backend, frontend | P2 |
| 5 | `DATA_MODEL.md` | 表结构、约束、索引、迁移版本策略、扩展字段（`extra_json`）规范 | architect | backend, qa | P2 |
| 6 | `API_SPEC.md` | 版本化 API（`/api/v1`）、鉴权、错误码、分页、幂等键 | backend | frontend, architect | P2 |
| 7 | `SECURITY.md` | 威胁模型、§3 全部条款、密钥生命周期、漏洞上报 | architect | backend, qa（必须两人都评审） | P2 |
| 8 | `MIGRATION_MYMEMOS.md` | 只读快照流程、字段映射、未知字段保留、幂等、断点续传与回滚、完整性报告格式；chouchou 兼容附录 | backend | architect, qa | P2 |
| 9 | `SYNC_PROTOCOL.md` | 多设备同步模型、版本向量/修订号、冲突检测与保护、离线边界 | architect | backend, frontend, qa | P2 |
| 10 | `DESIGN_SYSTEM.md` | 品牌（基于 `app.png`）、令牌、玻璃层级、亮/暗主题、无障碍对比度 | ui-ux | frontend | P2 |
| 11 | `UI_SPEC.md` | 信息架构、关键页线框（编辑器、思维导图、迁移向导、2FA、冲突弹窗）、响应式断点 | ui-ux | frontend, coordinator | P2 |
| 12 | `MINDMAP_SPEC.md` | 思维导图范围、数据结构、布局算法、交互、与笔记的关联、导出预留 | frontend | architect, ui-ux, backend | P2 |
| 13 | `TEST_PLAN.md` | 测试策略、功能覆盖矩阵、迁移测试矩阵、安全用例、夹具清单 | qa | 全体 | P2（P4 持续更新） |
| 14 | `ACCEPTANCE_CRITERIA.md` | 每个 REQ 的可判定验收条件（Given/When/Then）及各阶段准出清单 | qa | coordinator, 各主笔 | P2 |
| 15 | `OPERATIONS.md` | 部署、配置、密钥托管/备份/轮换/恢复、数据库备份与恢复演练、升级与回滚 | backend | architect, qa | P5 |
| 16 | `RELEASE_NOTES.md` | 版本说明、迁移须知、已知问题、破坏性变更、未验证范围 | coordinator | qa | P6 |

辅助（不计入 16 份）：`docs/reports/*`（阶段报告，只追加）、`docs/adr/ADR-NNN-*.md`、`DECISIONS.md`（用户决策日志，也可以作为第 2 份文档的附录）。

### 2.2 统一结构模板（每份文档都必须有）
```markdown
# <标题>
- 文档 ID / 版本：vMAJOR.MINOR   - 状态：Draft | In Review | Frozen | Superseded
- 主笔：<agent>   - 评审：<agent 列表 + 结论 + 日期>
- 关联：REQ-ID / ADR-ID / 测试 ID
## 1. 目的与范围（含 Out of Scope）
## 2. 正文（按文档类型）
## 3. 未决问题 / 待用户确认（必须列出，不能为空，没有就写"无"）
## 4. 已验证 vs 未验证（证据路径）
## 5. 变更记录（日期 | 版本 | 作者 | 摘要 | 触发原因）
```

### 2.3 版本同步规则
1. **单一事实来源**：需求 ID 只在 `REQUIREMENTS.md` 中定义，其他文档只引用不复述；schema 只在 `DATA_MODEL.md` 中定义。
2. **冻结后变更**：Frozen 状态的文档只能通过"变更请求 → 主笔修改 → 原评审方复审 → MINOR 版本 +1"的流程修改；影响安全、数据或范围的变更需升 MAJOR 版本并经用户确认。
3. **连带更新**：同一个变更必须在同一提交里更新所有受影响文档。例如 `DATA_MODEL` 改动 → `MIGRATION_MYMEMOS`、`TEST_PLAN`、`API_SPEC` 要一起检查，PR 描述中列出"已检查的文档"。
4. **代码与文档一致**：P3 之后，CI 检查 `API_SPEC`（OpenAPI/proto）与实现生成物是否一致；迁移脚本版本号必须与 `DATA_MODEL` 中的版本表一致。
5. **文件独占写入**：同一时间每份文档只能由主笔写入，评审意见通过消息板或评审记录提交，避免多个 Agent 同时改一个文件。

---

## 3. 安全与合规治理红线：Phase 2 强制审查清单

> 每一项在 P2 准出时都必须给出"设计条款位置 + 对应测试 ID"。标 ★ 的为**一票否决**项。

### 3.1 SQLCipher 静态加密与密钥管理
- ★ S1 **密钥与数据分离**：数据库密钥不得存放在数据库文件里，也不得和数据库位于同一备份集；同时禁止硬编码、禁止进入 Git、禁止写入日志或错误信息。
- ★ S2 **信封结构**：建议 KEK（库外，来源可选：环境变量/密钥文件/OS 密钥库/用户口令派生）+ DEK（SQLCipher raw key）。轮换 KEK 只需重新包装（rewrap），不重加密整库。设计时须选定 KDF 参数（如 Argon2id 或 SQLCipher 4 默认 PBKDF2-HMAC-SHA512 256k 次迭代），并记入 ADR。
- ★ S3 **失败关闭**：密钥错误或缺失时服务拒绝启动，**绝不**回退到明文库，也不自动新建空库覆盖原库。
- S4 **轮换**：DEK 轮换使用 `PRAGMA rekey`，流程为：先备份 → 在副本上 rekey → 校验（`cipher_integrity_check`、业务读校验）→ 原子替换 → 保留旧备份 N 天。轮换过程中断时必须能恢复到其中一个完整状态。
- S5 **备份**：只允许在线备份 API 或 `sqlcipher_export` 产出**仍然加密**的备份；禁止导出明文 dump。备份清单记录密钥版本号（不记录密钥本身）。
- ★ S6 **丢失处理**：明确告知用户"丢失密钥 = 数据不可恢复"。首次初始化时强制展示恢复密钥，并要求二次确认已保存（例如让用户输入恢复密钥中的若干位）；`OPERATIONS.md` 中写明恢复流程，并在 P5 演练"仅凭恢复密钥 + 加密备份在新机器上恢复"。
- S7 **内存与临时文件**：设置 `PRAGMA cipher_memory_security`，评估性能影响；`temp_store=MEMORY`；崩溃转储/日志中不得出现密钥；WAL/SHM 文件同样处于加密状态，需验证。
- S8 **兼容参数固定**：`cipher_compatibility`、`page_size`、`kdf_iter` 写入 DATA_MODEL，跨版本升级时有迁移测试覆盖。

### 3.2 可选附件静态加密开关（原子迁移与回滚）
- ★ S9 **状态机**：`plaintext → encrypting → encrypted → decrypting → plaintext`。每个附件单独记录 `enc_state`、`key_version`、`content_sha256`（明文哈希）、`nonce`；全局开关状态和进度一并持久化到数据库。
- ★ S10 **单附件原子性**：写临时文件 → `fsync` → 校验（解密后哈希 = 原明文哈希）→ 数据库事务内更新元数据 → `rename` 替换 → 删除旧文件。任意一步崩溃，重启后都能根据状态"继续"或"回滚"，**不允许出现元数据与文件不一致的中间态**。
- S11 **可中断与可恢复**：批量任务支持断点续传；后台任务运行期间新上传的附件按目标状态写入；切换过程中下载仍可用（按每个附件自身状态解密或直出）。
- S12 **回滚**：关闭开关时执行对称的解密流程；在旧明文文件被确认删除之前，保留一份可回滚副本或加密备份。
- S13 **算法**：AEAD（AES-256-GCM 或 XChaCha20-Poly1305），大文件采用分块流式加密，防止 nonce 重用；附件密钥与数据库 DEK 隔离，或从同一 KEK 下派生出独立的子密钥。
- S14 **缩略图/预览/缓存**：加密开启后，衍生物同样加密或不落盘；Service Worker 缓存不得保存私有附件明文（参考 chouchou 的 PWA 约束）。

### 3.3 首次管理员初始化（防并发抢注）
- ★ S15 **原子占位**：在单个 `BEGIN IMMEDIATE` 事务中执行"检查是否已初始化 + 写入管理员 + 写入 `instance_initialized` 标志"，并对 `role='owner'` 施加唯一约束或部分唯一索引作为兜底。
- ★ S16 **初始化令牌**：首次启动时生成一次性 setup token，只输出到服务器控制台或本地文件（权限 0600），初始化接口必须携带该令牌。这样可以防止公网部署后被陌生人抢先注册。令牌用后立即失效。
- S17 初始化完成后，初始化端点永久返回 404/409；有并发 N 请求的测试证明只有 1 个成功。
- S18 迁移场景：旧 mymemos 用户**不能**自动获得新实例的管理员身份；旧 HOST 用户映射为新 owner 须由已认证的初始化管理员显式确认（D7）。

### 3.4 TOTP 2FA 与恢复
- S19 TOTP 秘钥静态加密存储（数据库已有 SQLCipher 加密，在此基础上再做应用层加密，或至少保证不出现在 API 响应中）；参数为 RFC 6238，30s 步长，允许 ±1 窗口；**已用验证码不可重放**（记录最后使用的步数）。
- S20 恢复码：一次性使用，只存哈希（Argon2id/bcrypt），生成时只显示一次，支持重新生成（旧码全部作废），使用后通知用户。
- S21 暴力破解：按账户和 IP 分别限速，渐进延迟/锁定；2FA 第二步使用短期的半认证令牌，不签发完整会话（mymemos 的 `9ca7c0e1` 提交说明此处曾出过客户端自动刷新的问题，需专门测试）。
- ★ S22 **单管理员锁死兜底**：如果唯一管理员同时丢失 TOTP 和恢复码，必须有一条**只能在服务器本地执行**的 CLI 恢复途径（需要服务器 shell 和数据库密钥），并写入审计日志；不得提供任何远程绕过方式。
- S23 迁移：mymemos 的 2FA 设置（TOTP 秘钥与恢复码哈希）能否迁移，取决于其哈希/加密格式是否可读，结论由 backend 审计确定。不可迁移时，迁移后强制重新绑定，并在迁移报告中注明。

### 3.5 旧库只读快照
- ★ S24 **永不打开原件**：先停服务（或用在线备份 API）→ 将 `.db` 与可能存在的 `-wal`/`-shm` **作为一组**复制到隔离的 `staging/` 目录 → 记录 SHA-256 → 只在副本上执行 `mode=ro&immutable=1`（或者对副本执行 checkpoint 后再只读打开）。依据 F5：直接以 `mode=ro` 打开原件仍可能产生 `-shm`。
- S25 快照预检：`integrity_check`、`foreign_key_check`、schema 指纹（表/列/索引/触发器的哈希）、迁移版本记录；遇到未知结构时**停止并报告**，不得强行映射。
- S26 迁移只读取快照，写入全新的 MokkiNote 加密库；迁移任务使用幂等键（来源库指纹 + 来源行主键），重复导入时跳过或更新，不产生重复数据。
- S27 迁移报告不得包含笔记正文、密码哈希、令牌等敏感值，只记录计数、ID 映射和哈希比对结果。

### 3.6 Git 零敏感数据泄漏
- ★ S28 `.gitignore` 在第一次提交前就要拦截：`*.db *.sqlite *.sqlite3 *-wal *-shm *.key *.pem .env* staging/ data/ fixtures/real/ backups/`。
- ★ S29 CI 与 pre-commit 运行密钥扫描（gitleaks/trufflehog），并检查大于 1 MB 的二进制文件（`app.png` 及其派生图标加入白名单）。
- S30 测试夹具只使用**合成数据**；用户真实库只放在仓库外的路径（例如 `WORKSPACE_ROOT/private-fixtures/`），由环境变量指定。
- S31 日志脱敏：用测试覆盖"日志中不出现密钥、TOTP 秘钥、恢复码、会话令牌、笔记正文"。
- S32 `old/` 不得被纳入 `mokkinote` 仓库（`old/` 位于仓库外，目前满足，应保持）。

### 3.7 通用 Web 安全（P2 必须给出设计条款）
- 鉴权：会话 Cookie 设置 HttpOnly + Secure + SameSite；CSRF 防护；访问令牌可撤销并只存哈希。
- 授权：每个资源都做所有者校验（附件、思维导图、分享链接），越权测试覆盖每个 API。
- Markdown/思维导图节点文本：服务端不信任客户端渲染结果，前端 HTML 经过消毒，并配置严格 CSP。
- 上传：类型/大小白名单，存储路径由服务端生成（防路径穿越），下载时设置 `Content-Disposition` 与 `X-Content-Type-Options: nosniff`。
- 如果保留 AI 或链接预览：所有外部请求经过 SSRF 防护（参考 mymemos 的 `netguard` 思路），凭据只存在服务端。

---

## 4. 风险登记册与 Phase 1 末用户决策项

### 4.1 最高优先级风险登记册

| ID | 风险 | 可能性 | 影响 | 等级 | 缓解措施 | 负责人 | 触发/关闭条件 |
|---|---|---|---|---|---|---|---|
| R1 | **没有真实 mymemos `.db`**，迁移兼容性无法验证；且真库是"被 Claude 修改过、schema 未知"的定制库（F3） | 高 | 致命 | **极高** | 分三层验收：L1 合成夹具（按 mymemos 每个迁移版本用其 `LATEST.sql` 在隔离目录构造；不得在 `old/` 内执行）；L2 schema 指纹比对（用户只需提供 `sqlite3 x.db .schema` 的输出与 `migration_history`/`system_setting` 中的版本记录，**不含内容**）；L3 真库副本演练（P5 必需）。没有 L3 时，**不得**宣称"兼容"，也不得进入 P6 | backend / qa | 拿到 L2 时缩小风险；L3 演练通过后关闭 |
| R2 | 真库包含源码中没有的自定义表/列 | 中 | 高 | 高 | 迁移引擎在遇到未知结构时停止；无法映射的数据整行以 JSON 无损归档到 `legacy_extra` 表，并可以从 UI 导出 | backend | L2 schema 指纹 |
| R3 | 附件存储形态混合（数据库 blob / 本地路径 / S3），本地附件路径失效 | 高 | 高 | 高 | 迁移向导要求同时上传附件根目录；缺失附件逐条列入报告，不阻塞其他数据迁移 | backend / frontend | 完整性报告中缺失数为 0，或已获用户确认 |
| R4 | 若生产曾运行 chouchou，账本/AI 凭据为信封加密密文，没有 master key 就无法迁移 | 低-中 | 高 | 中-高 | D2/D3 确认生产究竟跑的是哪个版本；如需迁移账本，须用户提供 master 配置，并在隔离环境中解密 | backend | D2 答复 |
| R5 | SQLCipher 密钥丢失，导致全部数据不可恢复 | 中 | 致命 | 高 | S6 强制恢复密钥确认，P5 演练恢复 | architect | 恢复演练通过 |
| R6 | 附件加密开关迁移中途崩溃，造成数据损坏 | 中 | 高 | 高 | S9–S12 状态机 + 故障注入测试（在每一步 kill -9） | backend / qa | 故障注入测试全部通过 |
| R7 | 多设备同步冲突导致静默覆盖、丢失数据 | 中 | 高 | 高 | 乐观并发（修订号），冲突时保留双方版本并提示，**永不**静默按最后写入覆盖（LWW） | architect | 冲突测试矩阵通过 |
| R8 | 思维导图范围膨胀（协作、富样式、XMind 文件互通） | 高 | 中 | 中-高 | 由 D4 冻结 MVP 边界 | frontend | D4 答复 |
| R9 | 范围膨胀：chouchou 全部增量 + 新功能 + 多端同时推进 | 高 | 中 | 中-高 | D3/D5 明确首阶段只做 Web，其余进入 backlog | coordinator | P1 末决策 |
| R10 | 无意中沿用 Memos 架构或代码（违反"独立架构"与许可证约束） | 中 | 中 | 中 | 评审清单加入"无复制"检查项；如确需参考上游 MIT 代码，按许可证保留署名 | architect | 每个 PR |
| R11 | Agent 对 `old/` 执行了写入（如 `pnpm install`、`go build`、`mode=ro` 打开产生 `-shm`） | 中 | 中 | 中 | 每个阶段结束都检查 `git -C old/* status --ignored`，保持干净；构建只在复制出来的副本上进行 | qa | 每个阶段的准出检查 |

### 4.2 Phase 1 末必须向用户确认的关键决策项

| ID | 问题 | 顾问建议（默认值） |
|---|---|---|
| **D1** | 真实 mymemos 数据库的验收策略：能否提供 (a) schema 与版本记录（无内容）；(b) 脱敏副本；(c) 在用户本机由用户执行迁移演练？ | 建议 P2 前至少提供 (a)，P5 前必须完成 (b) 或 (c)。没有真库验证时，发布说明标注"未验证"，并禁止在生产环境执行迁移 |
| **D2** | 生产环境实际运行的是哪个版本：mymemos（`dd55dba4` 或更早）、chouchou，还是其他？附件采用哪种存储方式？ | 按 F3 推断为 mymemos 线，请用户确认，并提供部署时的启动参数和存储配置（隐去敏感值） |
| **D3** | chouchou 增量逐项取舍：Niannian AI 日记、加密账本、SSO、@提及、语音输入、标签模糊、私有背景图、Windows 在线客户端、6 套主题、AI 写作助手 | 首阶段**保留数据、延后功能**：迁移时把这些数据无损归档或导入，UI 功能进入 backlog。只有用户确认"删除"的才可以丢弃。2FA 已列为核心需求，必须保留 |
| **D4** | 思维导图 MVP 边界 | 包含：单中心主题树、多级分支、增删改、拖拽重排或改父节点、折叠、自动布局（左右/右侧）、缩放平移、节点关联笔记、撤销/重做、JSON 持久化、导出 PNG/Markdown 大纲。**不包含**：多人实时协作、自由连线/关系线/概要框、`.xmind` 导入导出（仅预留接口）、富样式主题 |
| **D5** | Web 首阶段与多端边界 | 首阶段只做响应式 Web + PWA（可安装、无离线私有数据缓存）；API 版本化，为桌面/移动端预留，但不实现原生客户端 |
| **D6** | 是否支持离线编辑？（chouchou 明确只支持在线） | 首阶段"服务端优先 + 短时离线草稿"（草稿只保存在本地，且加密或可选择不保存），完整离线同步留到多端阶段 |
| **D7** | 旧账号如何映射：旧 HOST 用户 → 新 owner？旧密码能否沿用？其他旧用户是否迁移？ | 新管理员由初始化流程创建；旧用户作为"待认领"账户导入，首次登录必须重置密码并重新绑定 2FA |
| **D8** | SQLCipher 密钥来源与托管责任：服务器环境变量/密钥文件 vs 管理员口令派生（重启时需人工解锁） | 推荐"密钥文件（0600）+ 离线恢复密钥"；口令解锁模式作为可选的高安全模式 |
| **D9** | 附件加密开关的默认值 | 新实例默认**开启**；迁移进来的附件默认保持明文，由管理员在 UI 中手动开启批量加密 |
| **D10** | AI 功能：是否保留？若保留，允许哪些外部提供商、哪些数据可以外发？ | 首阶段不包含 AI（减少外发面）；旧 AI 配置归档，但**不迁移明文 API 密钥** |

---

## 5. 交付规范与验收标准审查（对其他 Agent 报告的统一要求）

1. **每份报告必备**：核查命令原文、源码路径证据、"已验证/未验证"两栏、待用户确认问题、修改文件清单（应当只有自己的报告文件）。
2. **验收条件写法**：使用 Given/When/Then 格式，并且可以由机器或人工明确判定。禁止"体验良好""基本兼容"这类表述。
3. **迁移验收不得只看计数**：必须做值级比对（逐行逐字段哈希），附件做字节哈希比对，关系（标签、关联、评论）都要校验；计数只能作为辅助证据（与 chouchou 文档中的要求一致）。
4. **完成定义（DoD）**：代码合并 + 测试通过 + 文档同步 + 评审记录 + 无新增 High 级别安全问题 + `old/` 保持干净。
5. **性能与响应式基线**（P2 中细化具体数值）：1 万条笔记时列表首屏与搜索延迟需定义 P95 上限；500 个节点的思维导图交互保持流畅；断点覆盖 ≤640 / 641–1024 / >1024px；WCAG AA 对比度。

## 6. 给 coordinator 的核心建议（摘要）
1. 依据 F1，把"chouchou vs mymemos 取舍"重构为"mymemos 基线 + chouchou 增量清单"，在 P1 末让用户逐项勾选（D3）。
2. 把 R1 作为 P1 的头号阻塞项：尽快向用户索取**不含内容的 schema 指纹**（D1-a），它成本最低，却能消除大部分未知。
3. 在第一次提交 `app.png` 之前，先落地 `.gitignore` 与密钥扫描（S28/S29）。
4. 旧库快照一律"复制后再打开"（S24），所有 Agent 均不得以任何模式直接打开用户原始数据库文件。
5. 16 份文档的清单请对照用户原始规定确认文件名（§2 警示）。


---

# 附录 A：Phase 3 最终交叉评审（planner-advisor 最后一轮）

- 评审时间：2026-11-22 20:08–20:12（+08:00）
- 评审基线：`docs/` 下各文件在 20:10:37 时的版本。评审期间 architect/backend/qa 仍在修订 `ARCHITECTURE`、`DATABASE_SPEC`、`API_SPEC`、`MIGRATION_SPEC`、`SECURITY`、`TEST_PLAN`。我已在 20:11 重新 grep 一次，凡是已经修好的项都单独列出，不再算作问题。
- 审查方式：只读。读取了 `SECURITY.md` 全文、`DECISIONS.md` 全文、`DATABASE_SPEC.md` §1–§3 与 §4.4–§5、`MIGRATION_SPEC.md` §2–§5，以及 `TEST_PLAN.md` 中的 S13/S15 行；其余文档通过关键字 grep 核对（`import_jobs`、`blob_status`、`serverRevision`、`media_ticket`、CLI 命令名、`legacy_uid`、`content_sha256`、`rename`、`X-Forwarded`、CREATE TABLE 计数）。`UI_DESIGN_SPEC`、`frontend-report` 第 7 节、`DEVELOPMENT_PLAN` **没有逐行审阅**。

## A.1 已闭合项（20:11 复核时已修复，不再是问题）

| 项 | 现状证据 |
|---|---|
| `import_jobs.status` 枚举 | `DATABASE_SPEC.md:565` 的 10 个状态（`created…cancelled`）与 `API_SPEC.md:360` 完全一致 ✅ |
| `attachments.blob_status` 显式列 | `DATABASE_SPEC.md:427`（CHECK 约束 + `idx_attachments_blob_status` 索引）；`MIGRATION_SPEC.md:108-113` 已改为使用该列 ✅ |
| JSON 命名风格 | `API_SPEC.md:16-18` 规定 JSON 用 camelCase、查询参数用 snake_case；`ARCHITECTURE.md:153` 已改为 `serverRevision/serverSnapshot` ✅ |
| `source_hashes_json`、`attachments.legacy_uid` | `DATABASE_SPEC.md:562`、`:419/:443` 已补上，与 MIGRATION 对齐 ✅ |
| 表数量 | 29 条 `CREATE TABLE` + 1 条 `CREATE VIRTUAL TABLE`（`notes_fts`），与"29 表 + 1 FTS5"一致。编号写到 #30，是因为 FTS 占用了 #12，属于正常情况 ✅ |
| media-ticket 测试 | `TEST_PLAN.md:102` 的 `TC-SEC-S13-C` 覆盖跨用户、跨附件、会话吊销/过期、`no-store` + `Referrer-Policy` + 日志脱敏四类断言 ✅ |
| 安全基线 | S1–S17 在 `SECURITY.md §1` 中均能 1:1 对应到落地位置和测试 ID；失败关闭、`BEGIN IMMEDIATE` + `RowsAffected==1` 防抢注、TOTP 的 `last_used_step` CAS、持久化限流、恢复码原子消费、三件套先复制、`additionalScript` 移除，设计都扎实 ✅ |

## A.2 安全红线终审：本轮必须修正的 Blocker（全部只需改文档，预计 < 1 小时）

**B1 ★S6 与 S4 冲突：执行 `rekey-db` 后，恢复密钥路径会静默失效。**
`SECURITY.md §2.2/§2.5` 规定服务端只保存 RecoveryKey 的 SHA-256 指纹，不保存明文。但 `§2.4` 的 `keys rekey-db` 会生成新的 DEK_db，并且只"原子替换 key-manifest"，没有说明 `recovery_wrapped_dek_db` 怎么处理。服务端手里没有 RecoveryKey，就无法用它去封装新 DEK。结果是：rekey 之后 manifest 里的恢复副本要么还是旧 DEK（无法解开新库），要么被删掉。不论哪种，★S6 的"仅凭 RecoveryKey 即可在新主机恢复"都会**在不报错的情况下失效**。
→ 修正：`rekey-db`（以及将来轮换 `KEK_attach` 的命令）必须二选一：(a) 强制从 stdin 读入现有 RecoveryKey，校验其指纹后用它重新封装新 DEK；(b) 生成新的 RecoveryKey，强制管理员重新完成"抄录 + 二次确认"，并把 `recovery_key_confirmed` 置回 0。`DATABASE_SPEC §3.2` 的 `keys rekey` 同步修改，`TEST_PLAN` 增加 `TC-SEC-S06-AFTER-REKEY`：rekey 后只用 RecoveryKey 在新目录恢复，必须成功。

**B2 ★S9 第 6 步的顺序写成了二选一，造成崩溃自愈语义不确定。**
`SECURITY.md:125` 原文是"在事务提交后（或提交前写好新路径 rename）"。两种顺序对应的崩溃窗口完全不同：先 COMMIT 后 rename，崩溃时数据库已经指向一个**还不存在**的 `.enc` 路径，读请求会失败。
→ 冻结为"**先 rename `.enc.tmp`→`.enc` 并 fsync 父目录 → 再 COMMIT 元数据 → 最后删除明文**"。自愈规则：状态为 `encrypting` 时，如果 `.enc` 存在且试解密哈希等于 `plain_sha256`，就补完元数据；否则删除 `.enc`/`.enc.tmp` 并回到 `plain`。同时写明：处于 `encrypting` 期间，读取一律走明文源文件。`ARCHITECTURE.md:164` 同步修改。

**B3 media-ticket 的 120 秒 TTL 会打断长音视频播放（功能性缺陷）。**
`<video>`/`<audio>` 在播放和拖动过程中会持续发起新的 Range 请求。如果每次请求都检查"签发后 120 秒内"，超过 2 分钟的录音或视频就会在中途返回 401。旧系统支持纯录音附件（DEC-009 Q2），这个场景一定会遇到。
→ 二选一写入 `API_SPEC §2.4` 与 `SECURITY §4.2`：(a) TTL 只约束"开始播放"的时间点，之后的 Range 请求只校验会话是否有效、附件是否绑定（推荐，安全边界依然由会话吊销保证）；(b) 前端在收到 401 时自动续签并恢复 `currentTime`。补充测试：播放 5 分钟音频并在第 3 分钟拖动，不得中断。另外，`SECURITY §4.2` 需要补上 TEST_PLAN 已经断言的 `Referrer-Policy: no-referrer` 与日志脱敏条款，否则测试依据的条款不存在于规范里。

**B4 ★S15 的测试执行的命令和规范规定的命令不是同一个。**
规范 `SECURITY.md:181` 写的是 `mokkinote admin reset-2fa --db --manifest --username`，测试 `TEST_PLAN.md:104` 写的是 `mokkinote admin recovery --db --key-file --reset-2fa --user`。同样，`DATABASE_SPEC.md:87` 写 `keys rekey`，`SECURITY.md:75` 写 `keys rekey-db`。一票否决项的测试如果针对一个不存在的命令，就等于没有测试。
→ 以 `SECURITY.md` 为唯一事实来源，统一 CLI 命令名和参数；建议在 `API_SPEC` 或 `OPERATIONS` 中补一张 CLI 命令总表。

## A.3 Major（建议本轮一并修正；最迟在对应 Phase 4 里程碑开工前必须关闭）

| ID | 问题 | 建议 |
|---|---|---|
| M1 | **单管理员被锁死的 DoS 风险**：`login_user:<username>` 连续失败 5 次就硬锁 15 分钟、指数退避到 60 分钟。攻击者知道管理员用户名后，可以持续把唯一管理员锁在门外 | 账号维度改为渐进延迟（或只限制来自未知 IP 的请求），IP 维度才使用硬锁；`admin reset-2fa` 之外再提供本地 `admin unlock` |
| M2 | **反向代理下的客户端 IP 来源没有规定**：全文没有可信代理配置。直接读 `X-Forwarded-For` 可被伪造（绕过 IP 限流）；完全不读，则所有用户共用代理的 IP（一人触发，全员被锁） | 增加 `MOKKINOTE_TRUSTED_PROXIES`（CIDR 列表），只有来源属于可信代理时才解析 XFF；附测试 |
| M3 | **rekey 之后旧加密备份无法恢复**：`backup-manifest` 记录了 `key_id`，但 `key-manifest` 没有规定保留历史 DEK 的封装 | key-manifest 按 `key_id` 保留历史封装（可设保留期），或者在 rekey 之后强制生成新的完整备份，并明示旧备份需要配套的旧 manifest |
| M4 | **RecoveryKey 和 Setup Token 的传输与生命周期**：RecoveryKey 通过 `/bootstrap/init` 的 HTTP 响应返回；Setup Token 输出到 stderr，`MOKKINOTE_SETUP_TOKEN` 可能残留在 compose/env 文件里；没有规定在管理员确认之前（`recovery_key_confirmed=0`）系统怎么表现 | 初始化只允许走 HTTPS 或回环地址，响应加 `no-store`；确认之前强制显示阻断式横幅，并提供"重新生成恢复密钥"（需要再次认证）；初始化完成后忽略并提示删除 `MOKKINOTE_SETUP_TOKEN`；文档提醒 stderr 不要接入持久化日志 |
| M5 | **重型作业之间互斥**：导入作业 Stage 2 会按"当前全局加密开关"写入暂存区，如果此时附件加密切换作业同时在跑，状态会混乱 | `import_jobs` 运行中禁止启动 `attachment_encryption_jobs`，反之亦然（全局重型作业锁），附测试 |
| M6 | **迁移规范与 DDL 的命名残留差异** | `MIGRATION_SPEC.md:156` 写的 `UNIQUE(source_fingerprint, entity_type, source_key)` 应改为 DDL 中的 `source_table`；`MIGRATION_SPEC.md:152` 的 `content_sha256` 应改为 `plain_sha256`（TEST_PLAN:170 同样需要改） |
| M7 | **明文残留的诚实声明**：S9 第 7 步写"安全删除旧明文"，但在 SSD/写时复制（CoW）文件系统上做不到；迁移快照 `tmp/import_<jobId>/snapshot/` 是旧库**明文**副本 | 规范改写为"删除"，并声明开启加密不会清理历史备份或磁盘残留；同时要求启动时清理残留的快照和暂存目录，且备份排除 `tmp/` |
| M8 | **2FA 挑战令牌的消费语义**："消费即作废"会让用户输错一次验证码就得重新输密码 | 只有验证成功才作废；单个挑战令牌最多尝试 5 次，失败计入 `totp_*` 限流 |

## A.4 工程阻塞：Windows CGO 工具链（提交用户决策）

当前事实（引自 architect 的实测，`ARCHITECTURE.md:24-27`）：已有 go1.27.4（`CGO_ENABLED=0`）、node 26、npm 11.20；没有 gcc/clang/cl/zig/pnpm/docker/wsl。

| 方案 | 内容 | 优点 | 风险/代价 | 结论 |
|---|---|---|---|---|
| **A（推荐）** | 安装 MSYS2 UCRT64：`mingw-w64-ucrt-x86_64-gcc`，按驱动需要再装 `pkgconf`/`openssl`；设置 `CGO_ENABLED=1` | 完全符合 DEC-009 Q5 的"标准 SQLCipher"；Windows 本机可以跑 `go test -race`（GATE-05）；和 Linux 生产格式一致 | 需要用户授权联网安装（约几百 MB，需要改 PATH）；MinGW 编译出的 exe 默认依赖 libgcc/libwinpthread，发布时要加 `-ldflags "-extldflags -static"` 并验证单文件可运行 | **采用** |
| B | `zig cc` 作为 CGO 编译器（解压即用，不需要安装器） | 体积小，不改系统 | Windows 下 `-race` 和部分 cgo 链接的兼容性**未经验证**，需要实测 | 作为 A 无法安装时的备选 |
| C | 纯 Go/WASM（`ncruces/go-sqlite3` + SQLite3MultipleCiphers，SQLCipher 兼容模式） | 无需任何 C 工具链 | **偏离 Q5，需要用户重新批准**；Windows 上没有 `-race`；需要与官方 `sqlcipher` CLI 做双向互读实测；性能较低 | 只作为最后手段 |
| D | WSL2 / Docker Desktop | 和 Linux 生产环境一致 | 需要管理员权限，可能需要重启，安装更重 | 不推荐作为首选 |

**驱动选型补充风险（M1 冒烟测试必须核实，目前没有证据）**：architect 列出的 `mutecomm/go-sqlcipher/v4` 内置的 SQLCipher 版本、加密后端和维护活跃度，我**没有核实过**。M1 应该实测 `PRAGMA cipher_version`，要求 ≥ 4.x 当前维护线，检查已知 CVE，并与官方 `sqlcipher` CLI 做双向互读。不达标时，改用"SQLCipher 官方 amalgamation + MSYS2 OpenSSL"的自维护 CGO 封装。
**包管理**：统一使用 `npm` + `package-lock.json` 是合理的。请注意平台规则：在 Windows 沙箱里如果以后改用 pnpm，安装类命令必须由用户授权在沙箱外执行，这是使用 npm 的另一个理由。
**Linux CI 是发布基准**：无论选哪个方案，release 产物和 `-race` 门禁都以 Linux CI 为准，Windows 本机只作为开发便利。

## A.5 交付与验收准出结论

**结论：有条件通过（Conditional Go）。** 设计文档的完整度和安全深度已经达到进入"Phase 3 用户最终审批"的水平，但需要满足以下条件：

1. **B1–B4 必须在提交用户审批前修正**（主笔：B1/B2/B3 归 backend，对应 SECURITY/API_SPEC，并同步给 architect 修改 DATABASE_SPEC/ARCHITECTURE；B4 由 backend 与 qa 对齐）。修正后由 qa 复核 TEST_PLAN 的对应用例。
2. M1–M8 由 coordinator 决定是本轮修正，还是登记进 `DECISIONS.md`，作为"相应 Phase 4 里程碑的开工门禁"。其中 M1/M2/M4 涉及公网部署安全，建议本轮修正。
3. 文档冻结时，每份文档头部的状态从 `v1.0 Draft` 改为 `v1.0 Frozen`，并在变更记录中写入评审人和日期（符合原报告 §2.2/§2.3）。

**需要交给用户拍板的事项：**
- U1：CGO 工具链方案 A/B/C/D（推荐 A，需要用户授权联网安装 MSYS2）。
- U2：media-ticket 的长播放策略（推荐"TTL 只约束开始播放 + 由会话吊销兜底"）。
- U3：rekey 时 RecoveryKey 的处理方式：要求提供现有恢复密钥（推荐），或强制生成新的恢复密钥并重新确认。
- U4：知悉并接受"在 L3 真库演练通过之前，生产迁移被禁止，发布说明须标注'真库待验'"（DEC-003 已定，这里请用户再次确认）。
- U5：知悉"开启附件加密不会追溯清理历史备份和磁盘上的明文残留"。

**未审范围（如实声明）**：`UI_DESIGN_SPEC.md`、`frontend-report.md` 第 7 节、`DEVELOPMENT_PLAN.md`、`ACCEPTANCE.md` 只做了关键字级抽查，没有逐行评审；同步协议（`SYNC_PROTOCOL` 的语义部分位于 ARCHITECTURE §同步）只核对了 `410 SYNC_CURSOR_EXPIRED` 与 `409 REVISION_CONFLICT` 的契约一致性。

—— planner-advisor 本轮评审结束，临时顾问协作按章程终止。
