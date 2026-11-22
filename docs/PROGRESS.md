# MokkiNote（默栖）项目进度跟踪 (`PROGRESS.md`)

> 文档负责人：项目经理（Master Agent）  
> 最后更新：2026-11-22 23:12 (UTC+8)  
> 当前阶段：**Phase 4（M1 + M2 均已独立验收完成并本地提交 → 下一里程碑 M3：`mymemos` 迁移引擎与 Web 5 步向导 + 传统层级思维导图交互画布）**

## 1. 任务看板

状态定义：`待处理` | `进行中` | `待审查` | `测试中` | `已完成` | `阻塞`

| 任务 ID | 阶段 | 负责人 | 任务目标 | 交付文件 / 实测验证结果 | 状态 |
| --- | --- | --- | --- | --- | --- |
| T0-01~03 | Phase 0 | `coordinator` | 工作区核查、`chouchou` 安全隔离、`app.png` 验真、Swarm 建制 | `AGENT_ROLES.md`, `PROGRESS.md`, `DECISIONS.md` | 已完成 |
| T1-01~07 | Phase 1 | 全体 6 成员 + `coordinator` | `mymemos`/`chouchou` 全面只读审计、Q1–Q8 审批、本地提交 `1d2d39b` | 6 份审计报告 + v0.1 核心文档 + `.gitignore` | 已完成 |
| T2-01~05 & T3-01 | Phase 2–3 | 全体 6 成员 + `coordinator` | 7 份设计文档定稿、闭合 B1–B4 & M1–M8、终止 Claude 顾问、本地提交 `967aaa6` | `ARCHITECTURE` / `DATABASE` / `API` / `MIGRATION` / `SECURITY` / `UI_DESIGN` / `TEST_PLAN` | 已完成 |
| T4-M1 | Phase 4 (M1) | 全体 5 固定成员 + `coordinator` | WinLibs GCC 16.2.0、OpenAPI 3.1 + 29+1 DDL、11 衍生图标 + `tokens.css`、SQLCipher 4.4.2 CGO + 认证/2FA/CLI、Web 骨架、`F1`~`F10` 夹具、本地提交 `c94cbc8` | Go 8/8 包 `-race` 全绿；Web 4/4 文件 10/10 全绿 | 已完成 |
| T4-M2-UI | Phase 4 (M2) | `ui-ux` (`gemini-4-hydrogen-high`) | 磨砂组件、Markdown 排版/代码/表格、防窥模糊、日历热力图、导图与 Diff 样式 | `web/src/styles/components.css`（102/102 括号校验通过） | 已完成 |
| T4-M2-ARCH | Phase 4 (M2) | `architect` (`gemini-4-hydrogen-high`) | M1 架构合规抽检（发现并闭环 `2fa/verify` 契约修复）+ 自托管容器化基线 | `Dockerfile`, `docker-compose.yml`, `.env.example`, `docs/reports/architect-report.md` | 已完成 |
| T4-M2-BE | Phase 4 (M2) | `backend` (`gemini-4-neon-high`) | 笔记/评论/双链/标签/防窥/分享/FTS5/日历、附件与 S9 分块 AEAD 加密开关、思维导图 CRUD、多设备 `sync_seq`/SSE/`409`、SPA 托管 | `internal/{sync,notes,attachments,mindmaps,httpapi}`；11/11 包 `-race` 全绿 | 已完成 |
| T4-M2-FE | Phase 4 (M2) | `frontend` (`gemini-4-neon-high`) | CodeMirror 6 分栏编辑器、笔记/详情/标签树/日历/分享、附件库/录音/加密开关、2FA/偏好设置、SyncEngine + `409 Conflict` 三选一弹窗 | `web/src/**`；`tsc` 0 错、`vitest` 8/8 文件 21/21 全绿、`vite build` 通过 | 已完成 |
| T4-M2-QA | Phase 4 (M2) | `qa` (`gemini-4-argon-high`) | M2 独立集成、安全、S9 故障注入与多设备同步冲突测试 + `compliance_test.go` 更新 | `tests/m2_integration/` + `tests/gate00/` `-race` 全绿 | 已完成 |
| T4-M3 | Phase 4 (M3) | 5 固定专业 Agent | **最高优先级**：`mymemos` 无损迁移引擎（`MIG-01`~`MIG-12` + `F1`~`F10` 实测）+ Web 5 步迁移向导 + 传统层级思维导图交互画布与手机大纲 | 待启动 | 待处理 |
| T5-01 | Phase 5 | `qa` 主导 + 全体 | 全链路 E2E、迁移与安全专项验收报告 | 待启动 | 待处理 |
| T6-01 | Phase 6 | `backend`, `architect`, `qa`, `coordinator` | `DEPLOYMENT.md`、`BACKUP_RESTORE.md`、`RELEASE_NOTES.md`、裸机恢复演练与最终交付 | 待启动 | 待处理 |

## 2. 模型使用与合规状态

- 五个固定专业 Agent 严格保持章程模型；测试工程师 `qa` 全程运行于 `gemini-4-argon-high`（**0 次回退**）。
- 临时规划顾问 `planner-advisor`（`claude-opus-5-5-medium`）已于 Phase 3 结束协作（`killed`）。
- 风险提醒：`gemini-4-neon-high` 当前剩余额度约 10%（预计于次日 02:25 UTC+8 重置），严禁擅自切换模型，已向用户如实通报。
- `old/mymemos` 与 `old/chouchou` 经 `GATE-01` 确认 100% 原始干净；`mokkinote/app.png` SHA-256 恒定未变。
