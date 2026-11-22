# MokkiNote（默栖）项目进度跟踪 (`PROGRESS.md`)

> 文档负责人：项目经理（Master Agent）  
> 最后更新：2026-11-22 21:26 (UTC+8)  
> 当前阶段：**Phase 0–3（已全部获用户批准 DEC-011） → Phase 4（M1 启动：工具链就绪 `GATE-00` + 仓库骨架 + SQLCipher 加密库 + 首次管理员认证底座）**

## 1. 任务看板

状态定义：`待处理` | `进行中` | `待审查` | `测试中` | `已完成` | `阻塞`

| 任务 ID | 阶段 | 负责人 | 任务目标 | 交付文件 | 状态 |
| --- | --- | --- | --- | --- | --- |
| T0-01~03 | Phase 0 | `coordinator` | 工作区核查、`chouchou` 安全隔离、`app.png` 验真、Swarm 建制 | `AGENT_ROLES.md`, `PROGRESS.md`, `DECISIONS.md` | 已完成 |
| T1-01~07 | Phase 1 | 全体 6 成员 + `coordinator` | `mymemos`/`chouchou` 全面只读审计、Q1–Q8 决策批准、本地提交 `1d2d39b` | 6 份审计报告 + v0.1 核心文档 + `.gitignore` | 已完成 |
| T2-01 | Phase 2 | `architect` (`gemini-4-hydrogen-high`) | 本机工具链实测、独立技术架构与 29+1 表 SQLCipher 数据库设计 | `docs/ARCHITECTURE.md`, `docs/DATABASE_SPEC.md`, `docs/reports/architect-report.md` | 已完成 |
| T2-02 | Phase 2 | `backend` (`gemini-4-neon-high`) | 统一 `/api/v1` API、`mymemos` 字段级迁移规范、S1–S17 安全方案 | `docs/API_SPEC.md`, `docs/MIGRATION_SPEC.md`, `docs/SECURITY.md`, `docs/reports/backend-report.md` | 已完成 |
| T2-03 | Phase 2 | `ui-ux` (`gemini-4-hydrogen-high`) | 磨砂玻璃统一设计系统、OKLCH 令牌、`app.png` 衍生规范与 7 页面线框 | `docs/UI_DESIGN_SPEC.md`, `docs/reports/ui-ux-report.md` | 已完成 |
| T2-04 | Phase 2 | `frontend` (`gemini-4-neon-high`) | 前端架构、CodeMirror 6、思维导图 Tree Schema、5 步迁移向导、409 冲突客户端 | `docs/reports/frontend-report.md`（§7） | 已完成 |
| T2-05 | Phase 2 | `qa` (`gemini-4-argon-high`) | 10 层测试金字塔、8 大 CI 门禁、S1–S17 / `MIG-01~12` / `F1~F10` 测试计划 | `docs/TEST_PLAN.md`, `docs/reports/qa-report.md` | 已完成 |
| T3-01 | Phase 3 | 全体 6 成员 + `coordinator` | 全文档交叉评审、闭合全部 B1–B4 & M1–M8、**终止临时 Claude 规划顾问协作** | 全部核心设计文档升级至 `v1.0 Cross-Reviewed`、`DECISIONS.md` DEC-010/011 | 已完成 |
| T4-M1 | Phase 4 (M1) | `architect`, `backend`, `frontend`, `ui-ux`, `qa` | `GATE-00` CGO/SQLCipher 工具链实测 + 前后端工程骨架 + `app.png` 品牌资产管线 + SQLCipher 加密层/29+1表迁移 + 首次初始化防抢注/认证/TOTP 2FA + `F1`~`F10` 夹具生成器 | 独立可构建后端/前端骨架与 M1 自动化测试 | 进行中 |

## 2. 模型使用与 Swarm 状态记录

- 五个固定专业 Agent（`architect`、`ui-ux`、`frontend`、`backend`、`qa`）全部按章程模型配置运行，处于 `waiting` 休眠待命状态。
- 测试工程师 `qa` 全程运行于默认指定模型 `gemini-4-argon-high`（**0 次回退切换**）。
- 临时规划顾问 `planner-advisor`（`claude-opus-5-5-medium`）已于 2026-11-22 20:13 完成 Phase 3 终审后**正式终止协作（`killed`）**，严格遵守“仅限初期规划阶段”约束。

## 3. 进入 Phase 4 前的唯一外部环境前置依赖

- **本机 Windows 缺少 C 编译器**：实测已安装 `go1.27.4`（默认 `CGO_ENABLED=0`）、`node v26.13.1`、`npm 11.20.0`、`Python 3.15.2`、`rustc 1.100.0`，但**未安装 `gcc`/`clang`/`cl.exe`/`docker`/`wsl`**。Phase 4 M1 执行 `GATE-00`（真 SQLCipher 4 CGO 编译 + `go test -race`）前需用户确认并授权安装 MSYS2 `mingw-w64-ucrt-x86_64-gcc`（或选择备选构建路径）。
