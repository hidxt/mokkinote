# MokkiNote（默栖）项目进度跟踪 (`PROGRESS.md`)

> 文档负责人：项目经理（Master Agent）  
> 最后更新：2026-11-22 19:56 (UTC+8)  
> 当前阶段：**Phase 0（已完成） → Phase 1（已完成并获用户批准 Q1–Q8） → Phase 2（总体设计进行中）**

## 1. 工作区与基础资产核查结果

| 资产标识 | 实际安全路径 | 核查状态 | 说明 |
| --- | --- | --- | --- |
| `WORKSPACE_ROOT` | `c:\Users\auzasr\Documents\Projects\MokkiNote Project` | 已确认 | 工作目录 |
| `NEW_REPO_DIR` | `c:\Users\auzasr\Documents\Projects\MokkiNote Project\mokkinote` | 已确认 | `main` 分支，已获授权进行 Phase 0-1 本地提交（未 Push） |
| `ICON_ASSET` | `c:\Users\auzasr\Documents\Projects\MokkiNote Project\mokkinote\app.png` | 已验证（只读保护） | 1254×1254 PNG，32bpp ARGB 透明底，SHA-256 `0448579F991D3D06DB92A13C7CEEAA1275CE1336958760B2D1D9E02254A4DA6A` |
| `MYMEMOS_DIR` | `c:\Users\auzasr\Documents\Projects\MokkiNote Project\old\mymemos` | 已确认（生产现行版本，只读干净） | HEAD `dd55dba4`（Schema `0.28.1` 11 表）；无真实 `.db` 样本 |
| `OLD_PROJECT_DIR` | `c:\Users\auzasr\Documents\Projects\MokkiNote Project\old\chouchou` | 已安全隔离（只读干净） | HEAD `94404d06`（Schema `0.28.5` 26 表）；无真实 `.db` 样本 |

## 2. 任务看板

状态定义：`待处理` | `进行中` | `待审查` | `测试中` | `已完成` | `阻塞`

| 任务 ID | 阶段 | 负责人 | 任务目标 | 输入资料 | 交付文件 | 依赖 | 验收条件 | 状态 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| T0-01~03 | Phase 0 | `coordinator` | 工作区核查、`chouchou` 安全隔离 Clone、Swarm 团队建制 | 项目章程 | `AGENT_ROLES.md`, `PROGRESS.md`, `DECISIONS.md` | 无 | 路径/图标/隔离与 6 Agent 模型配置达标 | 已完成 |
| T1-01~07 | Phase 1 | 全体 6 成员 + `coordinator` | `mymemos` 与 `chouchou` 全面只读审计、报告汇总与 Q1–Q8 决策审批 | `old/*`, `app.png` | 6 份独立审计报告 + v0.1 核心文档 + `.gitignore` | T0-03 | 用户书面批准 Q1–Q8（DEC-009）；`old/*` 零写入 | 已完成 |
| T2-01 | Phase 2 | `architect` (`gemini-4-hydrogen-high`) | 编写独立技术架构与选型报告、完整独立 SQLite+SQLCipher 数据模型 | DEC-009, 6 份 Phase 1 报告, 本地工具链实测 | `docs/ARCHITECTURE.md`, `docs/DATABASE_SPEC.md`, `docs/reports/architect-report.md` | T1-07 | 技术选型有本地工具链依据；DDL 完整含外键/索引/SQLCipher/同步表/迁移台账 | 进行中 |
| T2-02 | Phase 2 | `backend` (`gemini-4-neon-high`) | 编写统一版本化 API 规范、升级迁移规范与安全实施方案至 v1.0 草案 | DEC-009, `DATABASE_SPEC.md` 对齐 | `docs/API_SPEC.md`, `docs/MIGRATION_SPEC.md`, `docs/SECURITY.md`, `docs/reports/backend-report.md` | T1-07 | `/api/v1` 全覆盖；`mymemos` 11 表+历史变体字段级 0 遗漏；S1–S17 全部落地 | 进行中 |
| T2-03 | Phase 2 | `ui-ux` (`gemini-4-hydrogen-high`) | 编写现代磨砂玻璃统一 UI 设计系统与 7 大核心页面三端交互规范 | DEC-009(Q8), `app.png` | `docs/UI_DESIGN_SPEC.md`, `docs/reports/ui-ux-report.md` | T1-07 | 完整 OKLCH 令牌、4 级玻璃+无障碍降级、`app.png` 衍生规范、7 大页面三端规范 | 进行中 |
| T2-04 | Phase 2 | `frontend` (`gemini-4-neon-high`) | 编写前端架构、CodeMirror 6 编辑器、传统层级思维导图、迁移向导与同步客户端详细设计 | DEC-009(Q3,Q4), `API_SPEC.md`/`UI_DESIGN_SPEC.md` 对齐 | `docs/reports/frontend-report.md`（Phase 2 章节） | T1-07 | 思维导图独立 Tree JSON Schema、编辑器预览与 XSS/IME 方案、5 步迁移向导、409 冲突 UI | 进行中 |
| T2-05 | Phase 2 | `qa` (`gemini-4-argon-high`) | 编写完整测试策略、用例编号与安全/迁移/并发/响应式测试计划 | DEC-009, Phase 1 测试矩阵 | `docs/TEST_PLAN.md`, `docs/reports/qa-report.md` | T1-07 | S1–S17 / `MIG-01`~`12` / `F1`~`F10` / `SEC-01`~`12` 与故障注入用例全量映射 | 进行中 |
| T3-01 | Phase 3 | 全体 + `planner-advisor` | 交叉评审全部 Phase 2 核心设计文档；**评审完毕后终止临时 Claude 顾问协作** | T2-01~T2-05 交付 | 评审结论、v1.0 冻结设计包 | T2-01~T2-05 | 无未决高危分歧；提交用户批准总体设计后方可进入 Phase 4 开发 | 待处理 |

## 3. 模型使用与状态记录

- 测试工程师 `qa` 全程运行在默认模型 `gemini-4-argon-high`（无回退）。
- 临时规划顾问 `planner-advisor`（`claude-opus-5-5-medium`）当前休眠，待 Phase 2 文档完成后参与 Phase 3 总规划/安全/交付规范最终交叉评审，完成后即结束协作。
