# MokkiNote（默栖）重要技术与治理决策记录 (`DECISIONS.md`)

> 文档负责人：项目经理（Master Agent）  
> 最后更新：2026-11-22

---

## DEC-001：原项目 `chouchou` 安全隔离目录选址为 `old/chouchou/`

- **日期**：2026-11-22（Phase 0）
- **决策人**：项目经理（依据项目章程第四条安全规则）
- **背景**：工作目录下 `old/` 已存在，并非 Git 仓库，且内部已包含用户提前放置的重要兼容性参考目录 `old/mymemos/`。
- **决策**：保持 `old/mymemos/` 原位完全不动，在验证 `git ls-remote git@github.com:hidxt/chouchou.git` 通过后，将 `chouchou` 仓库安全 Clone 至 `old/chouchou/`。
- **影响**：`OLD_PROJECT_DIR` = `old/chouchou`，`MYMEMOS_DIR` = `old/mymemos`，两者均设为严格只读参考目录。

## DEC-002：正式品牌图标 `mokkinote/app.png` 核验与保护

- **日期**：2026-11-22（Phase 0）
- **事实依据**：`mokkinote/app.png` 为有效 PNG 文件，`1254 × 1254`、`Format32bppArgb`、四角全透明（A=0）、707,927 字节，SHA-256 = `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A`；非透明主体包围盒 `L=204, T=264, R=1048, B=1012`（四周自带约 16%–21% 呼吸留白）。
- **决策**：锁定为只读原始品牌资产；严禁修改或替换原文件；禁止对其做圆形硬裁切；衍生图标（含 `≤48px` 紧致裁切 Favicon、Apple Touch 实底、PWA maskable 安全区等）于 Phase 2/4 在独立资源目录生成。

## DEC-003：`old/mymemos/` 缺少真实 SQLite 样本数据库的诚实声明策略

- **日期**：2026-11-22（Phase 0 / Phase 1 复核）
- **事实依据**：递归排查 `old/mymemos/` 与 `old/chouchou/` 均无任何 `.db`/`.sqlite`/`.sqlite3`/`.db-wal`/`.db-shm` 文件，且 `old/chouchou/docs/operations/sqlite-upgrade.md` 明确记录生产库尚未检视。
- **决策**：建立三层验证策略（L1 合成夹具 `F1`~`F10` → L2 无正文 `.schema` 指纹比对 → L3 真库只读副本演练）；在 L3 实测通过前，绝不宣称完成真实 `mymemos` 库完整兼容验收。

## DEC-004：Swarm 团队初始模型与工作区模式配置

- **日期**：2026-11-22（Phase 0）
- **决策**：5 固定专业 Agent 严格按章程模型创建；临时顾问 `planner-advisor` 使用 `claude-opus-5-5-medium`，保留至 Phase 2 总体设计与安全审查完成后即终止协作；Phase 1 使用 `workspace: "inherit"` + 独占报告文件路径防冲突。

## DEC-005：确认 `old/chouchou` 为 `old/mymemos` 直系后代，重构功能对比模型

- **日期**：2026-11-22（Phase 1）
- **事实依据**：`git -C old/chouchou merge-base --is-ancestor dd55dba4 HEAD` 返回 `0`；`old/chouchou` 在 `old/mymemos`（`0.28.1`，11 表）之上追加 54 提交与 15 张表（`0.28.5`，26 表）并删减 31 个语言包。
- **决策**：功能规划不再按“二选一平行分叉”处理，而是按 **“`mymemos` 基线 + `chouchou` 增量清单 + MokkiNote 核心新增”** 结构化提交用户逐项决策；数据迁移以 `mymemos` 11 表为核心兼容基线，同时对 `chouchou` 额外 15 表做到无报错识别与无损归档。

## DEC-006：首次 Git 提交前先行建立零泄漏 `.gitignore`

- **日期**：2026-11-22（Phase 1）
- **决策**：采纳 `@planner-advisor` 建议，在 `mokkinote/` 落地严格 `.gitignore`，拦截 `*.db`、`*.sqlite*`、`*-wal`、`*-shm`、`*.key`、`*.pem`、`.env*`、`data/`、`staging/`、`backups/`、`fixtures/real/` 等敏感路径。

## DEC-007：旧库只读迁移强制“先复制三件套、后只读打开副本”

- **日期**：2026-11-22（Phase 1）
- **事实依据**：`old/chouchou/docs/operations/sqlite-upgrade.md` 证实，对 WAL 模式 SQLite 数据库直接使用 `mode=ro` 打开仍可能在原目录创建 `-shm` 文件，不满足字节级零副作用。
- **决策**：严禁任何工具或迁移器原地打开用户原始数据库文件，必须先将 `.db` + `-wal` + `-shm` 作为整体复制到受控隔离临时目录后再打开校验，迁移前后核验源文件 SHA-256 100% 不变。

## DEC-008：附件静态加密默认策略校正为“默认关闭、管理员可选开启”

- **日期**：2026-11-22（Phase 1）
- **背景**：`@planner-advisor` 在其报告 D9 中曾建议新实例默认开启附件加密。
- **决策**：经项目经理对照项目章程第十一条原文（“附件、图片默认不加密，管理员可以在设置中选择开启静态加密”），予以校正：**附件与图片默认不加密（明文存储），管理员可在系统设置中显式开启/关闭静态加密，开关驱动完整的单文件原子加解密迁移与故障恢复流程**。

## DEC-009：用户正式批准 Phase 1 全部决策项（Q1–Q8）并授权本地提交

- **日期**：2026-11-22（Phase 1 出口 → Phase 2 启动）
- **审批人**：用户（书面确认）
- **已锁定决策内容**：
  - **Q1（真库来源与验证策略）**：用户确认当前生产实际运行的是 **`mymemos`**；采纳团队三层验证方案（合成夹具 `F1`~`F10` + 无正文 `.schema` 采样 + 真库副本演练，未完成真库演练前如实标注“真库待验”）。
  - **Q2（旧功能首期取舍）**：首期聚焦核心笔记、传统层级思维导图、附件媒体库（含纯录音附件）、标签树与配色/防窥模糊、6 套扩展配色主题、TOTP 2FA、多设备同步与 `mymemos` 无损迁移；`chouchou` 增量（念念/账本/私人背景图）与 `mymemos` 边缘功能（AI 助手/STT/Leaflet 地图/Webhook/SSO/Explore）在迁移时 **100% 识别并无损归档**，活跃 UI 延后；**用户正式批准移除高危 `additionalScript` 任意 JS 注入及首阶段不沿用 `desktop/windows` C# 在线薄壳**。
  - **Q3（思维导图边界）**：传统层级式思维导图作为独立文档类型持久化（权威树 JSON + `schema_version` + `revision` 乐观锁），支持与笔记双向关联、手机端大纲编辑+画布缩放预览、预留 PNG/SVG/Markdown/JSON 导出接口；首期不含多人实时协作与 `.xmind` 原生文件解析。
  - **Q4（Markdown 编辑器）**：采用 **CodeMirror 6 源码编辑 + 统一 `remark/rehype` 实时分栏预览**（桌面三态切换，移动端编辑/预览双 Tab + 键盘吸底工具条）。
  - **Q5（SQLCipher 与构建约束）**：接受采用**标准 SQLCipher CGO / 原生绑定**实现真全库页级静态加密；密钥管理采用独立密钥文件/环境变量 + 首次强制备份离线恢复密钥。
  - **Q6（附件加密与流式播放）**：附件默认不加密、管理员可选开启；开启后采用**分块 AEAD** 支持 HTTP `206 Range` 拖动播放，禁止明文缩略图落盘。
  - **Q7（初始化、旧账号与旧分享）**：首启启用数据库级防并发抢注 + 一次性 `Setup Token`；单用户旧库默认归属新管理员并保留原创建者元数据，多用户可在向导选择“归集”或“锁定态受限用户”；旧 `memo_share` 默认禁用态导入（向导可勾选保持生效）；旧会话/PAT/密码/明文外部 Key 一律不迁移。
  - **Q8（UI 色板与 Git 本地提交）**：① 默认采用源自 `app.png` 的灰绿嫩芽（`#5F745B`）+ 暖桃书签（`#D68D78`）温润磨砂玻璃风，支持“外观 × 材质 × 色板”切换；② 授权在 `mokkinote` 仓库执行 Phase 0-1 本地 Git 提交（纳入 `.gitignore`、`app.png`、`docs/`），**不执行 `git push`**。

## DEC-010：Phase 2-3 总体设计交叉评审收口与临时规划顾问协作终止

- **日期**：2026-11-22（Phase 3 出口）
- **参与方**：`architect`、`backend`、`frontend`、`ui-ux`、`qa`、`planner-advisor`、`coordinator`
- **关键评审与收口决策**：
  1. **独立技术栈锁定**：后端采用 Go 1.27 + `chi/v5` + 标准 SQLCipher 4 CGO 绑定（双池 + 同进程无密钥只读旧库快照）；前端采用 React 19 + TypeScript + Vite + Tailwind v4 + CodeMirror 6 + `remark/rehype` + 独立 `d3-flextree/SVG` 适配层思维导图；前端包管理器锁定为本机预装的 **`npm`**（`npm 11.20.0`）。
  2. **独立数据库与契约冻结**：确定 29 张规范化表 + 1 张 `notes_fts` 虚表；统一 SQL 列名 `snake_case`、HTTP JSON `camelCase`、查询参数 `snake_case`；提升 `attachments.blob_status` 为显式列、统一 `import_jobs.status` 10 态枚举、锁定 `409 REVISION_CONFLICT`（`serverRevision`/`serverSnapshot`）与 `410 SYNC_CURSOR_EXPIRED`、锁定衍生图标目录 `web/public/icons/` 与 `assets/branding/`。
  3. **全部安全 Blocker（B1–B4）与 Major（M1–M8）闭合**：
     - `mokkinote keys rekey-db` 轮换同步重生成或 stdin 重封装 `RecoveryKey`（附 `TC-SEC-S06-AFTER-REKEY`）；
     - S9 附件切换顺序冻结为 `写.tmp+fsync → 校验plain_sha256 → rename+fsync(parent_dir) → COMMIT → unlink`，`encrypting` 期间读原明文；
     - `media-ticket` 设为 15 分钟有效单附件会话绑定票据（长音视频自动续签、会话吊销/`token_version` 递增即时失效、`Referrer-Policy: no-referrer`、日志 `media_ticket=[REDACTED]`）；
     - 统一离线 CLI 命令名（`mokkinote admin reset-2fa`、`mokkinote keys rekey-db`）；
     - 补充 `MOKKINOTE_TRUSTED_PROXIES`、`import_jobs` ↔ `attachment_encryption_jobs` 全局互斥（`409 OPERATION_IN_PROGRESS`）、`RecoveryKey` 仅限 HTTPS/loopback 展示、SSD/CoW 无法保证物理安全擦除的诚实声明。
  4. **临时规划顾问结束协作**：`planner-advisor`（`claude-opus-5-5-medium`）已完成初期规划与 Phase 3 安全/交付终审，按项目章程于 2026-11-22 20:13 正式终止协作（`killed`），其完整报告保留于 `docs/reports/claude-advisor-report.md`。
  5. **待用户批准项（进入 Phase 4 前置门禁）**：① 本机 Windows 缺少 C 编译器，需用户确认是否授权安装 MSYS2 `mingw-w64-ucrt-x86_64-gcc`（以启用官方 SQLCipher 4 CGO 与 `go test -race` 门禁 `GATE-00`）；② 批准总体设计方案与 Phase 2-3 本地文档提交后启动 Phase 4 分阶段开发。

## DEC-011：用户正式批准 Phase 2–3 总体设计并授权启动 Phase 4（含方案 A 工具链）

- **日期**：2026-11-22（Phase 3 出口 → Phase 4 M1 启动）
- **审批人**：用户（书面确认）
- **批准内容**：
  1. **批准 Phase 2–3 总体设计方案**，并授权执行 Phase 2–3 本地文档 Git 提交（不执行 `git push`），进入 Phase 4 分阶段开发。
  2. **批准方案 A（Windows GCC / SQLCipher CGO 工具链）**：授权在本机准备 Windows GCC（MinGW-w64 UCRT64）以原生编译官方 SQLCipher 4 CGO 与运行 `CGO_ENABLED=1 go test -race`（门禁 `GATE-00`）。
  3. **确认知悉安全运维边界**：① 开启附件静态加密不回溯清理历史备份，SSD/CoW 下无法保证旧明文物理覆写擦除；② `rekey-db` 前的历史加密备份需保留对应版本密钥/恢复包；③ 完成 L3 真库只读副本演练前禁止对生产数据执行迁移。
  4. **真库采样状态**：用户当前暂不便提供 `.schema` 样本；严格遵循诚实原则，以 `F1`~`F10` 十大合成夹具推进研发与自动化验收，在取得真库样本完成 L3 演练前持续如实标注“合成通过 / 真库待验”。

## DEC-012：用户授权 M3 后端与本地 Codex CLI (`gpt-6.2-sol` `high`) 受约束协同

- **日期**：2026-11-23（Phase 4 M3 启动）
- **审批人**：用户（书面授权）
- **核验事实**：本地 `OpenAI Codex v0.171.0` 实测确认 `-m gpt-6.2-sol -c model_reasoning_effort="high"` 可用且生效（`model: gpt-6.2-sol`, `reasoning effort: high`）。
- **严格约束边界**：
  1. 仅允许用于协助 `@backend` 实现 `mokkinote/internal/migration/`（`mymemos` 只读迁移核心引擎），通过 `-s workspace-write -C mokkinote --ephemeral` 物理隔离在 `mokkinote/` 内；
  2. 严禁触碰 `old/mymemos`、`old/chouchou`、`mokkinote/app.png`、`web/`、`tests/`、`docs/` 及其他已交付后端包；严禁执行 `git commit`/`git push` 或复制任何旧项目代码；
  3. 全部产出必须由 `@backend` 审核、接入 `internal/httpapi/` 并由 `@qa`（`gemini-4-argon-high`）基于 `F1`~`F10` 夹具以 `-race` 独立验收。

## DEC-013：测试工程师（`qa`）依据章程回退规则临时切换至 `gemini-4-hydrogen-high`

- **切换时间**：2026-11-23 19:04 (UTC+8)
- **切换原因**：在执行 `T5-REAL-DRILL` 时，系统明确返回默认模型 `gemini-4-argon-high` 达到额度上限不可调用：`RESOURCE_EXHAUSTED (code 429): Individual quota reached. Resets in 144h3m21s`。
- **受影响任务**：`T5-REAL-DRILL`（使用隔离 `old/mymemos` 真实二进制生成 SQLite 数据库并执行端到端真库迁移演练与签核）。
- **执行操作**：严格遵守章程第二条“测试工程师模型回退规则”，将 `qa` 临时切换为指定回退模型 `gemini-4-hydrogen-high`（并即时纠正平台异常状态，绝不采用其他非允许模型）；待 `gemini-4-argon-high` 额度恢复后优先切回。

## DEC-014：用户立项 MokkiNote v1.1.0「念念」3D 照片粒子 AI 日记并更新团队模型配置

- **日期**：2026-11-24（v1.1.0 启动）
- **审批人**：用户（书面确认）
- **已锁定决策**：
  - **N1（多模态 AI 接入）**：在管理员设置新增 BYOK 多模态 AI 供应商配置（支持 OpenAI 兼容 / Anthropic / Gemini，API Key 经 `KEK_attach` 做 AES-256-GCM 静态加密存库，绝不明文落盘，外部请求强制拨号级 SSRF `netguard` 防护；未启用时不产生外发）。
  - **N2（语音输入方案 A）**：前端 Web Audio API 实时绘制声波曲线 + 优先调用管理员配置的 OpenAI Whisper 兼容语音转写接口；未配置转写时自动回退至浏览器原生 `Web Speech API`，并支持随时切换打字模式。
  - **N3（视觉风格边界）**：`/niannian` 采用参考视频同款沉浸式暗夜琥珀星尘剧场（WebGL/Three.js 3D 照片粒子点云 +「长廊/叠影/网格」三视图画廊 +「对话/日记」双态切换 +「小念记得」暗金磨砂记忆面板 + 电影感衬线体日记），左上角提供轻盈磨砂返回 MokkiNote 主站入口，不改变主站既有灰绿+暖桃磨砂玻璃风格。
  - **N4（团队模型与协同规则更新）**：
    - 测试工程师 `qa` 现严格限定使用 **`gemini-4-carbon-high`**（不再使用 Argon/Hydrogen）；
    - 后端工程师 `backend` 继续获授权与本地 Codex CLI（确认 `gpt-6.2-sol` `high`）在严格文件约束下协同；
    - 其余成员模型保持不变（`coordinator`/`frontend`/`backend`: `gemini-4-neon-high`；`architect`/`ui-ux`: `gemini-4-hydrogen-high`）。






