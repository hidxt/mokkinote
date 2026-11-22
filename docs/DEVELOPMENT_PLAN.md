# MokkiNote（默栖）开发阶段、依赖与文档体系规划 (`DEVELOPMENT_PLAN.md`)

> 文档版本：v0.1（Phase 1 规划基线，待用户确认后进入 Phase 2 细化任务依赖图与里程碑）  
> 文档负责人：项目经理（综合 `@planner-advisor` 与五位专业 Agent 评审意见）

---

## 1. Phase 0 ~ Phase 6 执行蓝图与阶段门禁

| 阶段 | 目标 | 核心参与角色 | 关键交付物 | 硬性准出条件（Exit Criteria） |
| --- | --- | --- | --- | --- |
| **Phase 0：工作区与 Swarm 初始化** | 确认安全路径、只读隔离、`app.png` 核验与团队上线 | `coordinator` | 安全目录隔离、`AGENT_ROLES.md`、`PROGRESS.md`、`DECISIONS.md`、`.gitignore` | ① `old/mymemos` 与 `old/chouchou` 只读干净；② `app.png` 完整验真并记录 SHA-256；③ 5 固定 Agent + 临时 Claude 顾问按指定模型上线；④ `.gitignore` 拦截全部 DB/密钥文件 |
| **Phase 1：旧项目全面审计**（本阶段已完成，待用户确认） | 摸清 `mymemos` 与 `chouchou` 真实结构、功能与迁移陷阱 | 全体 6 位 Swarm 成员 | 6 份独立审计报告 + `PROJECT_SPEC.md` / `MIGRATION_SPEC.md` / `SECURITY.md` / `DEVELOPMENT_PLAN.md` / `ACCEPTANCE.md` v0.1 | ① 100% 源码实证审计（11+15 张表、全部前后端功能与差异）；② 诚实标明缺失真库 `.db` 验证范围；③ `old/*` 保持零写入；④ **待用户审批 Phase 1 关键决策项后方可进入 Phase 2** |
| **Phase 2：总体设计** | 冻结完全独立的技术架构、数据库模型、API、同步、迁移、安全、UI 与测试计划 | 全体（含 `planner-advisor` 参与总规划、安全与交付规范最终审查，**完成后结束 Claude 顾问协作**） | `ARCHITECTURE.md`、`DATABASE_SPEC.md`、`API_SPEC.md`、`MIGRATION_SPEC.md`(v1.0)、`SECURITY.md`(v1.0)、`UI_DESIGN_SPEC.md`、`TEST_PLAN.md`、`ACCEPTANCE.md`(v1.0) | ① SQLCipher 驱动与同进程读明文 SQLite 旧库在 Windows/Linux 验证可行；② `mymemos` 全字段映射 0 遗漏；③ 安全清单 S1–S17 逐项对应设计条款与测试 ID；④ 结束临时 Claude 规划顾问协作 |
| **Phase 3：方案交叉评审与用户批准** | 全体交叉审查核心方案、消除设计分歧与隐患 | `coordinator` 主持，5 位专业 Agent 交叉评审 | 评审记录更新至 `DECISIONS.md` 与各主文档 v1.0 | ① 无未解决的架构/安全/迁移阻断分歧；② **获得用户正式批准总体设计方案**（批准前严禁开始大规模开发） |
| **Phase 4：分阶段并行开发** | 按里程碑交付独立后端、迁移引擎、Markdown 编辑器、思维导图、同步与磨砂玻璃 Web UI | `architect`、`backend`、`frontend`、`ui-ux`、`qa` | M1 基础设施与 SQLCipher+初始化认证 → M2 笔记/标签/附件/可选加密 → M3 Markdown 编辑器与思维导图 → M4 多设备同步与冲突保护 → M5 `mymemos` Web 迁移引擎与向导 → M6 磨砂玻璃 UI 与 `app.png` 全套图标 | ① 严禁无协调并发修改同一文件；② 每里程碑含自动化单测/集成测试与文档同步；③ 每次提交前确认 `old/*` 零写入与零敏感数据入库 |
| **Phase 5：集成、迁移与安全专项验收** | 独立验证全部功能、迁移完整性、多设备同步、安全基线与响应式 | `qa` 主导，问题退回对应工程师修复并复测 | 自动化测试报告、`F1`~`F10` 迁移报告、真库副本演练报告（若有样本）、安全测试报告（`SEC-01`~`SEC-12`） | ① 0 Critical/High 安全缺陷；② `MIG-01`~`MIG-12` 全通过且源库只读 SHA-256 不变；③ 真实 `mymemos` 库演练通过（若无真库样本则严禁宣称真库验收完成） |
| **Phase 6：部署运维与最终交付** | 完成自托管部署、升级、密钥管理、备份恢复与发布说明 | `backend`、`architect`、`qa`、`coordinator` | `DEPLOYMENT.md`、`BACKUP_RESTORE.md`、`RELEASE_NOTES.md`、最终交付报告 | ① 完成裸机凭恢复密钥 + 加密备份恢复演练；② 全部 16 份文档齐备且与代码一致；③ 用户确认最终验收（未经许可不执行 `git push`） |

---

## 2. 项目 16 份核心文档体系与所有权矩阵（严格对应章程第十三条）

> 写入规则：每份主文档同一时间由主笔写入、评审方通过 Swarm 消息板提出修改意见、项目经理统筹审核合并；各 Agent 的独立工作日志与阶段交付统一维护在 `docs/reports/` 下。

| # | 文档路径（`mokkinote/docs/`） | 核心职责 | 主笔 | 评审方 | 目标冻结阶段 | 当前状态 |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | `PROJECT_SPEC.md` | 产品需求、完整功能清单（四类分类）与范围边界 | `coordinator` | `frontend`, `backend`, `ui-ux`, `qa` | Phase 2 | v0.1 草案 |
| 2 | `ARCHITECTURE.md` | 独立技术架构、技术选型报告与未来多端预留 | `architect` | `backend`, `frontend`, `qa` | Phase 2 | 待编写（Phase 2） |
| 3 | `SECURITY.md` | 安全约束、SQLCipher/附件加密、认证/2FA、零泄漏基线 | `architect` | `backend`, `qa`（双必审） | Phase 2 | v0.1 基线 |
| 4 | `AGENT_ROLES.md` | Swarm 团队职责、模型规则、QA 回退政策与协作红线 | `coordinator` | 全体 | Phase 0（持续更新） | 已生效 |
| 5 | `DEVELOPMENT_PLAN.md` | Phase 0–6 计划、里程碑、任务依赖与文档矩阵 | `coordinator` | `architect`, `qa` | Phase 2 | v0.1 草案 |
| 6 | `API_SPEC.md` | 统一版本化 API（`/api/v1`）、认证、错误码、同步协议 | `architect` + `backend` | `frontend`, `qa` | Phase 2 | 待编写（Phase 2） |
| 7 | `DATABASE_SPEC.md` | 独立 SQLite + SQLCipher 表结构、索引、PRAGMA、迁移与版本策略 | `architect` | `backend`, `qa` | Phase 2 | 待编写（Phase 2） |
| 8 | `MIGRATION_SPEC.md` | `mymemos` 完整兼容与迁移规范 + `chouchou` 兼容附录 | `backend` + `architect` | `qa`, `frontend` | Phase 2 | v0.1 基线 |
| 9 | `UI_DESIGN_SPEC.md` | 磨砂玻璃设计系统、色彩/排版/组件/响应式规范与 `app.png` 衍生清单 | `ui-ux` | `frontend`, `coordinator` | Phase 2 | 待编写（Phase 2） |
| 10 | `TEST_PLAN.md` | 测试策略、功能矩阵、迁移测试矩阵（`F1`~`F10`）、安全测试用例 | `qa` | `architect`, `backend`, `frontend` | Phase 2 | 待编写（Phase 2，已有 `qa-report.md` 基线） |
| 11 | `ACCEPTANCE.md` | 阶段准出标准与 16 项最终交付验收判定条件 | `coordinator` + `qa` | 全体 | Phase 2 | v0.1 基线 |
| 12 | `PROGRESS.md` | 项目进度、任务看板（负责人/交付/依赖/状态）与风险跟踪 | `coordinator` | 全体 | 持续维护 | 已更新至 Phase 1 末 |
| 13 | `DECISIONS.md` | 重要技术与产品治理决策记录（ADR / 用户审批日志） | `coordinator` | `architect` | 持续维护 | 已更新至 DEC-008 |
| 14 | `DEPLOYMENT.md` | 自托管部署、HTTPS、环境变量、首次初始化、版本升级与排障 | `backend` + `architect` | `qa` | Phase 6 | 待编写（Phase 6） |
| 15 | `BACKUP_RESTORE.md` | 数据库、附件、SQLCipher 密钥备份/轮换/灾难恢复与演练手册 | `backend` + `architect` | `qa` | Phase 6 | 待编写（Phase 6） |
| 16 | `RELEASE_NOTES.md` | 版本更新记录、迁移须知、已知问题与未验证范围诚实声明 | `coordinator` | `qa` | Phase 6 | 待编写（Phase 6） |
