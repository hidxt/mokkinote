# MokkiNote（默栖）项目进度跟踪 (`PROGRESS.md`)

> 文档负责人：项目经理（Master Agent）  
> 最后更新：2026-11-24 15:43 (UTC+8)  
> 当前阶段：**v1.0.0 已推送远端 + v1.1.0「念念」3D 照片粒子 AI 日记已全部开发并由 QA (`Gemini 4 Carbon (High)`) 独立验收通过（19/19 Go 包 `-race` 全绿 + 15/15 Web 套件 38/38 全绿）**

## 1. 全项目任务看板

| 任务 ID | 阶段 | 负责人 | 任务目标 | 最终交付与实测状态 | 状态 |
| --- | --- | --- | --- | --- | --- |
| T0-01~03 | Phase 0 | `coordinator` | 工作区核查、`chouchou` 安全隔离、`app.png` 验真、Swarm 建制 | 路径/图标/隔离确认，6 Agent 按指定模型建制 | 已完成 |
| T1-01~07 | Phase 1 | 全体 6 成员 + `coordinator` | `mymemos`/`chouchou` 只读审计、Q1–Q8 审批、本地提交 `1d2d39b` | 6 份审计报告 + v0.1 核心文档 + `.gitignore` | 已完成 |
| T2-01~05 & T3-01 | Phase 2–3 | 全体 6 成员 + `coordinator` | 7 份设计文档定稿、闭合 B1–B4 & M1–M8、终止 Claude 顾问、本地提交 `967aaa6` | 全部核心设计文档达到 `v1.0 Cross-Reviewed` | 已完成 |
| T4-M1 | Phase 4 (M1) | 5 固定成员 + `coordinator` | WinLibs GCC 16.2.0、OpenAPI 3.1 + 29+1 DDL、11 衍生图标 + `tokens.css`、SQLCipher 4.4.2 CGO + 认证/2FA、Web 骨架、`F1`~`F10` 夹具、提交 `c94cbc8` | Go 8/8 包 `-race` 全绿；Web 10/10 全绿 | 已完成 |
| T4-M2 | Phase 4 (M2) | 5 固定成员 + `coordinator` | 笔记/评论/双链/标签/防窥/分享/FTS5/日历、CodeMirror 6 分栏编辑器、附件与 S9 加密开关、思维导图 API、多设备同步与 `409`、容器化基线、提交 `7c182d4` | Go 13/13 包 `-race` 全绿；Web 21/21 全绿 | 已完成 |
| T4-M3 | Phase 4 (M3) | 5 固定成员 + Codex (`gpt-6.2-sol` `high`) | `mymemos` 无损迁移引擎与 HTTP API（DEC-012 授权协同）、Web 5 步向导、传统层级思维导图画布/手机大纲、`MIG-01`~`MIG-12` × `F1`~`F10`、提交 `0699117` | Go 15/15 包 `-race` 全绿；Web 31/31 全绿 | 已完成 |
| T5-QA | Phase 5 | `qa` (`gemini-4-argon-high`) | 回环 HTTP 全链路 E2E + 裸机灾难恢复演练（`tests/phase5_e2e`）+ 全仓无缓存 `-race` 与 Web 回归 | **16/16 Go 包 `-race` 全绿**；**11/11 Web 文件（31/31 用例）全绿**；`vite build` 通过 | 已完成 |
| T5-REAL-DRILL | Phase 5 (真库演练) | `qa`（依据 DEC-013 回退至 `gemini-4-hydrogen-high`） | 隔离运行真实 `old/mymemos 0.28.1` 二进制生成 `memos_prod.db` + `assets/` 并执行 HTTP 5 步迁移、S9 加密切换与重复导入幂等签核 | `tests/m3_migration/real_mymemos_binary_drill_test.go` + `qa-report.md` §13；10/10 `-race` 0 Skip 全绿 | 已完成 |
| T6-BE & T6-ARCH | Phase 6 | `backend`, `architect`, `coordinator` | 版本号升至 `1.0.0`、`DEPLOYMENT.md`、`BACKUP_RESTORE.md`、`RELEASE_NOTES.md`、Docker 卷路径修复、最终签核与推送 `origin/main` | 全部 16 份核心文档 + 6 份 Agent 报告齐备，`old/*` 与 `app.png` 零变动 | 已完成 |
| T-NN-ARCH & UI | v1.1.0 Phase A | `architect`, `ui-ux` (`gemini-4-hydrogen-high`) | `0002_niannian.sql`（5 表）、`openapi.yaml` 1.1.0（90 路径/122 操作）、参考视频逐帧视觉规范与独立命名空间 `niannian.css` | SQLite 35 表 `fk_check=[]`；OpenAPI 210 `$ref` 通过；`niannian.css` 118/118 括号通过 | 已完成 |
| T-NN-BE & FE | v1.1.0 Phase B | `backend` + Codex (`gpt-6.2-sol` `high`) & `frontend` | `internal/ai`（SSRF+AES-GCM+3 供应商+Whisper）、`internal/niannian`、`handlers_v11_niannian.go`、`AppVersion=1.1.0`；Three.js 3D 照片粒子 + 三视图画廊 + 方案 A 声波语音 +「小念记得」+ 衬线体日记 + BYOK AI 设置 | Go 12/12 `internal/*` `-race` 全绿；Web 15 文件 38 用例全绿、`vite build` 3,827 模块通过 | 已完成 |
| T-NN-QA | v1.1.0 Phase C | `qa` (`gemini-4-carbon-high`) | 独立安全/隐私/SSRF/AAD 篡改/S9 加密照片搭话/8 并发幂等存笔记/多设备同步套件 `tests/v11_niannian/` 与全仓无缓存回归 | **19/19 Go 测试包 `-race` 0 失败 0 跳过全绿**；`qa-report.md` §14 签核 APPROVED FOR RELEASE | 已完成 |

## 2. 模型使用与合规记录（全程零违规）

- 项目经理 `coordinator`：Gemini 4 Neon (High)
- UI/UX 设计师 `ui-ux`：Gemini 4 Hydrogen (High)
- 技术架构师 `architect`：Gemini 4 Hydrogen (High)
- 前端工程师 `frontend`：Gemini 4 Neon (High)
- 后端工程师 `backend`：Gemini 4 Neon (High)（M3 经用户书面授权 DEC-012 与本地 Codex CLI `gpt-6.2-sol` `high` 在 `internal/migration/` 受约束协同）
- 测试工程师 `qa`：v1.0.0 阶段全程使用默认 **Gemini 4 Argon (High)**（`T5-REAL-DRILL` 期间因 `429` 依章程回退至 Hydrogen High，见 DEC-013）；自 v1.1.0 起按用户指令（DEC-014）严格限定使用 **Gemini 4 Carbon (High)** 并已独立完成 v1.1.0 Phase C 全部验收。
- 初期规划顾问 `planner-advisor`：Claude Opus 5.5 (Medium)（仅用于 Phase 0–3 初期规划与安全终审，已按章程终止协作）

## 3. 诚实未验证边界（需用户知悉）

1. **真实生产 `mymemos` 库 L3 只读副本演练**：待用户后续提供真实/脱敏副本后在隔离环境执行，演练通过前请勿直接覆盖或切换生产。
2. **Docker 容器实机构建与运行烟测**：本机无 `docker` CLI，需在配备 Docker Engine 的 Linux/CI 环境执行 `docker compose up --build` 验证。
