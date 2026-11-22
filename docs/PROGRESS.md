# MokkiNote（默栖）项目进度跟踪 (`PROGRESS.md`)

> 文档负责人：项目经理（Master Agent）  
> 最后更新：2026-11-22 22:27 (UTC+8)  
> 当前阶段：**Phase 4（M1 已验收完成 → M2 核心业务与编辑器/附件加密/同步并行开发中）**

## 1. 任务看板

状态定义：`待处理` | `进行中` | `待审查` | `测试中` | `已完成` | `阻塞`

| 任务 ID | 阶段 | 负责人 | 任务目标 | 交付文件 / 验证结果 | 状态 |
| --- | --- | --- | --- | --- | --- |
| T0-01~03 | Phase 0 | `coordinator` | 工作区核查、`chouchou` 安全隔离、`app.png` 验真、Swarm 建制 | `AGENT_ROLES.md`, `PROGRESS.md`, `DECISIONS.md` | 已完成 |
| T1-01~07 | Phase 1 | 全体 6 成员 + `coordinator` | `mymemos`/`chouchou` 全面只读审计、Q1–Q8 决策批准、本地提交 `1d2d39b` | 6 份审计报告 + v0.1 核心文档 + `.gitignore` | 已完成 |
| T2-01~05 & T3-01 | Phase 2–3 | 全体 6 成员 + `coordinator` | 7 份核心设计文档定稿、交叉评审闭合 B1–B4 & M1–M8、终止 Claude 顾问、本地提交 `967aaa6` | `ARCHITECTURE.md` / `DATABASE_SPEC.md` / `API_SPEC.md` / `MIGRATION_SPEC.md` / `SECURITY.md` / `UI_DESIGN_SPEC.md` / `TEST_PLAN.md` | 已完成 |
| T4-M1-ENV | Phase 4 (M1) | `coordinator` | 安装方案 A WinLibs MinGW-w64 UCRT64 GCC 16.2.0 | `gcc 16.2.0` 实测可用，CGO + `-race` 正常 | 已完成 |
| T4-M1-ARCH | Phase 4 (M1) | `architect` (`gemini-4-hydrogen-high`) | 权威 OpenAPI 3.1.0 契约与 29+1 表 `0001_init.sql` 迁移基线 | `docs/openapi.yaml` (78 paths/103 ops/151 schemas), `internal/db/migrations/0001_init.sql` + `embed.go` | 已完成 |
| T4-M1-UI | Phase 4 (M1) | `ui-ux` (`gemini-4-hydrogen-high`) | `app.png` 11 枚衍生图标生成脚本与全量 OKLCH 磨砂玻璃 `tokens.css` | `assets/branding/generate_icons.ps1`, `web/public/icons/*` (11 files), `web/src/styles/tokens.css` | 已完成 |
| T4-M1-BE | Phase 4 (M1) | `backend` (`gemini-4-neon-high`) | Go 1.27 + SQLCipher 4.4.2 CGO 双池、KEK/DEK/ChunkedAEAD、防抢注初始化、TOTP CAS、持久化限流、HTTP API 与 CLI | `go.mod`, `internal/{config,crypto,db,auth,httpapi}`, `cmd/mokkinote`；8/8 包 24/24 测试 `-race` 全绿 | 已完成 |
| T4-M1-FE | Phase 4 (M1) | `frontend` (`gemini-4-neon-high`) | React 19 + TS + Vite + Tailwind v4 Web 骨架、AppShell、3 步初始化向导、2FA 两步登录与 M1 单测 | `web/` (33 文件)；`typecheck` 0 错、`vitest` 10/10 全绿、`vite build` 正常 | 已完成 |
| T4-M1-QA | Phase 4 (M1) | `qa` (`gemini-4-argon-high`) | `F1`~`F10` 合成旧库夹具生成器、`GATE-00` 门禁与 M1 安全竞态测试 | `tests/{fixtures/mymemosgen,gate00,m1_security}`；`-race` 全绿，`old/*` 零改动 | 已完成 |
| T4-M2-BE | Phase 4 (M2) | `backend` (`gemini-4-neon-high`) | 笔记/评论/双链/标签/防窥模糊/分享/日历/FTS5 + 附件与分块 AEAD 加密开关状态机 + 思维导图 CRUD + 多设备 `sync_seq`/SSE/`409` | `internal/{sync,notes,attachments,mindmaps,httpapi}` | 进行中 |
| T4-M2-FE | Phase 4 (M2) | `frontend` (`gemini-4-neon-high`) | 笔记流/详情/评论/双链/标签树/日历 + CodeMirror 6 分栏 Markdown 编辑器 + 附件库与加密开关 + 2FA/偏好设置 + 同步与 409 冲突弹窗 | `web/src/**` | 进行中 |
| T4-M2-UI | Phase 4 (M2) | `ui-ux` (`gemini-4-hydrogen-high`) | 磨砂组件、Markdown 排版/代码/表格、防窥模糊动效、导图节点玻璃样式与冲突 Diff 样式 | `web/src/styles/components.css` | 进行中 |
| T4-M2-ARCH | Phase 4 (M2) | `architect` (`gemini-4-hydrogen-high`) | M1 架构合规抽检 + 生产级 SQLCipher CGO 多阶段 Dockerfile / Compose / `.env.example` | `Dockerfile`, `docker-compose.yml`, `.env.example`, `docs/reports/architect-report.md` | 进行中 |
| T4-M2-QA | Phase 4 (M2) | `qa` (`gemini-4-argon-high`) | M2 集成、故障注入（S9 附件加密切换）、同步冲突与安全测试套件 | `tests/m2_integration/` | 进行中 |
| T4-M3~M5 | Phase 4 (M3–M5) | 5 固定专业 Agent | 传统层级思维导图交互画布与手机大纲 + `mymemos` 全量迁移引擎与 Web 5 步向导 | 后续里程碑 | 待处理 |

## 2. 模型使用与合规状态

- 五个固定专业 Agent 严格保持章程模型；测试工程师 `qa` 全程运行于 `gemini-4-argon-high`（0 次回退）。
- 临时规划顾问 `planner-advisor`（`claude-opus-5-5-medium`）已于 Phase 3 结束协作（`killed`）。
- `old/mymemos` 与 `old/chouchou` 经自动化测试 `GATE-01` 确认 100% 原始干净；`mokkinote/app.png` SHA-256 恒定未变。
