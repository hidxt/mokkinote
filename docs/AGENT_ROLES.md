# MokkiNote（默栖）Swarm 团队职责与协作规范 (`AGENT_ROLES.md`)

> 文档负责人：项目经理（Master Agent）  
> 最后更新：2026-11-22  
> 状态：Phase 0 已生效（将在 Phase 2 结合初期顾问审查修订）

## 1. 团队架构与模型配置

| 角色 | Swarm 名称 | 指定模型 | 职责范围 | 阶段权限 |
| --- | --- | --- | --- | --- |
| 项目经理（Master Agent） | `coordinator` | `gemini-4-neon-high` | 总体规划、任务拆解、Swarm 调度、技术协调、方案评审、进度跟踪、文档汇总、质量把关、最终交付 | 全阶段（不直接替代前端/后端/UI/测试编写专业实现代码） |
| UI/UX 设计师 | `ui-ux` | `gemini-4-hydrogen-high` | 品牌视觉审计（基于 `app.png`）、现代磨砂玻璃（Glassmorphism）统一设计系统、页面布局、交互规范与多端响应式设计 | Phase 1 ~ Phase 6 |
| 技术架构师 | `architect` | `gemini-4-hydrogen-high` | 独立技术选型、系统架构、SQLite + SQLCipher 数据模型、统一版本化 API 规范、多设备同步协议、迁移架构与安全方案 | Phase 1 ~ Phase 6 |
| 前端工程师 | `frontend` | `gemini-4-neon-high` | Web 前端实现、统一设计系统落地、Markdown 编辑器、传统层级思维导图、Web 数据迁移向导、性能优化 | Phase 1 ~ Phase 6 |
| 后端工程师 | `backend` | `gemini-4-neon-high` | 后端 API 实现、首次管理员初始化与 TOTP 2FA、SQLite + SQLCipher 访问层、mymemos 完整兼容与迁移引擎、附件管理与可选加密、多设备同步与安全实现 | Phase 1 ~ Phase 6 |
| 测试工程师 | `qa` | `gemini-4-carbon-high`（用户于 DEC-014 更新限定） | 测试策略、功能覆盖矩阵、mymemos 迁移测试矩阵、自动化测试、多设备同步与冲突验证、安全测试、念念验收与阶段签核 | Phase 1 ~ Phase 6 & v1.1.0 |
| 初期规划顾问（临时） | `planner-advisor` | `claude-opus-5-5-medium` | 仅限初期规划阶段：总规划、产品需求框架、安全约束、文档体系、交付规范与验收标准审查 | 仅限 Phase 0 ~ Phase 2 初期规划；完成后立即终止协作 |

## 2. 测试工程师模型回退规则

1. `qa` 默认必须运行在 `gemini-4-argon-high`（当前可用额度 100%）。
2. **仅当明确确认 `gemini-4-argon-high` 达到额度上限且无法继续调用时**，才允许临时切换为 `gemini-4-hydrogen-high`。
3. 切换时必须向用户书面报告：切换原因、切换时间及受影响任务，并记入 `DECISIONS.md` 与 `PROGRESS.md`。
4. 原模型恢复可用后应优先切回 `gemini-4-argon-high`。严禁因速度、成本或偏好提前切换。

## 3. 协作红线与文件所有权

1. **严格只读隔离**：`old/mymemos/` 与 `old/chouchou/` 为只读参考目录，任何 Agent 禁止修改、删除、格式化、提交或运行会写入原目录的命令。
2. **文件所有权**：
   - 每个专业 Agent 在 `docs/reports/` 下维护独立报告文件（`architect-report.md`、`backend-report.md`、`frontend-report.md`、`ui-ux-report.md`、`qa-report.md`、`claude-advisor-report.md`）。
   - 严禁多个 Agent 未经协调并发修改同一源码或文档文件。
   - `docs/` 核心主文档由对应专业 Agent 起草或提供章节、项目经理统筹审核并统一维护。
3. **真实可验证**：严禁虚构任务执行、测试通过或兼容性结论。所有交付必须附带修改文件清单、实际执行命令、核查证据与遗留风险。
4. **品牌图标保护**：`mokkinote/app.png` 为正式原图，严禁修改、覆盖或替换，仅允许基于原图在架构师指定的资源目录生成衍生尺寸/格式文件。
5. **重大决策审批**：涉及删除旧项目功能、降低 `mymemos` 兼容性、改变已确认核心需求或执行不可逆操作前，必须先经用户批准。
